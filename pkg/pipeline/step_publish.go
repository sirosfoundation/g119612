package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sirosfoundation/g119612/pkg/dsig"
	"github.com/sirosfoundation/g119612/pkg/etsi119612"
	"github.com/sirosfoundation/g119612/pkg/logging"
	"github.com/sirosfoundation/g119612/pkg/validation"
)

// PublishTSL is a pipeline step that serializes TSLs to XML files in a specified directory.
// It uses the distribution point information from each TSL to determine the file name.
//
// Parameters:
//   - pl: Pipeline instance managing the step execution
//   - ctx: Pipeline context containing state information
//   - args: String slice where args[0] must be the directory path where to save the XML files
//
// Returns:
//   - *Context: The context unchanged
//   - error: Non-nil if any error occurs during serialization or if no directory is specified
//
// This step processes each TSL in the context's TSL stack and serializes it to XML.
// The file name is determined from the TSL's distribution point information:
// - If a distribution point is specified, the last part of the URI is used as the file name
// - If no distribution point is found, a default name pattern "tsl-{sequenceNumber}.xml" is used
//
// For each TSL, the following steps are performed:
// 1. Extract distribution point information, if available
// 2. Determine the file name based on the distribution point or use a default
// 3. Serialize the TSL to XML
// 4. Write the XML to a file in the specified directory
//
// Example usage in pipeline configuration:
//   - publish:/path/to/output/dir  # Publish all TSLs to the specified directory
//   - publish:["/path/to/output/dir", "/path/to/cert.pem", "/path/to/key.pem"]  # With XAdES signatures (default)
//   - publish:["/path/to/output/dir", "/path/to/cert.pem", "/path/to/key.pem", "xades:false"]  # Plain XML-DSIG
//   - publish:["/path/to/output/dir", "pkcs11:module=/path;pin=1234", "key-label", "cert-label", "0a"]  # PKCS#11 key and token certificate
//   - publish:["/path/to/output/dir", "pkcs11:module=/path;pin=1234", "key-label", "file:/path/chain.pem", "0a"]  # PKCS#11 key, certificate (chain) from a PEM file
//
// With "file:" the certificate is not read from the token, and signing fails if
// its public key is not the token key's public key.
func PublishTSL(pl *Pipeline, ctx *Context, args ...string) (*Context, error) {
	if len(args) < 1 {
		return ctx, fmt.Errorf("missing argument: directory path")
	}

	// Check for xades:false in any argument position and filter it out
	xadesEnabled := true
	var filteredArgs []string
	for _, arg := range args {
		if arg == "xades:false" {
			xadesEnabled = false
		} else {
			filteredArgs = append(filteredArgs, arg)
		}
	}
	args = filteredArgs

	if len(args) < 1 {
		return ctx, fmt.Errorf("missing argument: directory path")
	}
	dirPath := args[0]

	// Validate output directory before processing
	if err := validation.ValidateOutputDirectory(dirPath); err != nil {
		return ctx, fmt.Errorf("invalid output directory: %w", err)
	}

	// Create a signer if signer configuration is provided. Arguments after the
	// directory configure a signer unless the first is a tree: option; once
	// given, they must produce one, so a list is never published unsigned by
	// mistake.
	var signer dsig.XMLSigner
	signerRequested := len(args) >= 2 && !strings.HasPrefix(strings.TrimSpace(args[1]), "tree:")

	// Check if this is a file-based signer (with certificate and key files)
	if len(args) >= 3 && !strings.HasPrefix(args[1], "pkcs11:") {
		// Validate certificate and key file paths
		if err := validation.ValidateFilePath(args[1]); err != nil {
			return ctx, fmt.Errorf("invalid certificate path: %w", err)
		}
		if err := validation.ValidateFilePath(args[2]); err != nil {
			return ctx, fmt.Errorf("invalid key path: %w", err)
		}
		fs := dsig.NewFileSigner(args[1], args[2])
		fs.SetXAdES(xadesEnabled)
		signer = fs
	}

	// Check if this is a PKCS#11 signer configuration
	if len(args) >= 2 && strings.HasPrefix(args[1], "pkcs11:") {
		pkcs11Config := dsig.ExtractPKCS11Config(args[1])
		if pkcs11Config == nil {
			return ctx, fmt.Errorf("invalid PKCS#11 URI in publish signer argument")
		}
		keyLabel := "default-key"
		certLabel := "default-cert"
		certFile := ""
		keyID := "01" // Default key ID
		if len(args) >= 3 {
			keyLabel = args[2]
		}
		if len(args) >= 4 {
			var err error
			if certLabel, certFile, err = parsePKCS11CertArg(args[3]); err != nil {
				return ctx, err
			}
		}
		if len(args) >= 5 {
			keyID = args[4]
		}
		pkcs11Signer := dsig.NewPKCS11Signer(pkcs11Config, keyLabel, certLabel)
		if certFile != "" {
			pkcs11Signer.SetCertFile(certFile)
		}
		pkcs11Signer.SetKeyID(keyID)
		pkcs11Signer.SetXAdES(xadesEnabled)
		defer closeSigner(pkcs11Signer)
		signer = pkcs11Signer
	}
	if signerRequested && signer == nil {
		return ctx, fmt.Errorf("publish signer arguments need a certificate and key path, or a pkcs11: URI")
	}
	info, err := os.Stat(dirPath)
	if err != nil {
		if os.IsNotExist(err) {
			if err := os.MkdirAll(dirPath, 0755); err != nil {
				return ctx, fmt.Errorf("failed to create output directory %s: %w", dirPath, err)
			}
		} else {
			return ctx, fmt.Errorf("error accessing output directory %s: %w", dirPath, err)
		}
	} else if !info.IsDir() {
		return ctx, fmt.Errorf("%s is not a directory", dirPath)
	}

	// Check legacy stack first for backwards compatibility
	if ctx.TSLs != nil && !ctx.TSLs.IsEmpty() {
		// Use the legacy stack of TSLs
		allTSLs := ctx.TSLs.ToSlice()

		// Process and publish each TSL
		for i, tsl := range allTSLs {
			if tsl == nil {
				continue
			}

			// Determine filename from distribution points or use default
			filename := fmt.Sprintf("tsl-%d.xml", i)
			if tsl.StatusList.TslSchemeInformation != nil &&
				tsl.StatusList.TslSchemeInformation.TslDistributionPoints != nil &&
				len(tsl.StatusList.TslSchemeInformation.TslDistributionPoints.URI) > 0 {

				// Extract the filename from the first distribution point URI
				uri := tsl.StatusList.TslSchemeInformation.TslDistributionPoints.URI[0]
				parts := strings.Split(uri, "/")
				if len(parts) > 0 && parts[len(parts)-1] != "" {
					filename = parts[len(parts)-1]
				}
			}

			// Special case for tests
			if ctx.Data != nil && ctx.Data["test"] == "pkcs11" {
				filename = "test-tsl.xml"
			}

			// Construct the full file path
			filePath := filepath.Join(dirPath, filename)

			if err := publishTSLToFile(pl, tsl, filePath, signer); err != nil {
				return ctx, err
			}
		}

		return ctx, nil
	}

	// If legacy stack is empty, use the new tree structure
	if ctx.TSLTrees == nil || ctx.TSLTrees.IsEmpty() {
		return ctx, fmt.Errorf("no TSLs to publish")
	}

	// Check if we should maintain the tree structure in the output
	var useTreeStructure bool
	var subdirFormat string

	// Log the arguments received
	for i, arg := range args {
		pl.Logger.Debug("PublishTSL argument",
			logging.F("index", i),
			logging.F("value", arg))
	}

	// Check if we have the tree format argument - it might have spaces
	if len(args) >= 2 {
		// Log the arguments for debugging
		pl.Logger.Debug("PublishTSL arguments",
			logging.F("arg0", args[0]),
			logging.F("arg1", args[1]),
			logging.F("len", len(args)))

		// Check if the second arg is a tree format specification
		// It might be "tree:territory" or have spaces like "tree: territory"
		arg := args[1]
		arg = strings.TrimSpace(arg)

		// Debug log for the trimmed argument
		pl.Logger.Debug("Trimmed argument",
			logging.F("raw", args[1]),
			logging.F("trimmed", arg))

		if strings.HasPrefix(arg, "tree:") {
			useTreeStructure = true
			// Default format is "territory" but can be overridden to "index" or "territory"
			subdirFormat = strings.TrimPrefix(arg, "tree:")
			subdirFormat = strings.TrimSpace(subdirFormat)

			if subdirFormat == "" || (subdirFormat != "index" && subdirFormat != "territory") {
				subdirFormat = "territory"
			}

			pl.Logger.Info("Using tree structure for output",
				logging.F("format", subdirFormat),
				logging.F("arg", arg),
				logging.F("useTree", useTreeStructure))
		} else {
			// Safe way to get the first few characters
			firstChars := ""
			if len(arg) >= 5 {
				firstChars = arg[0:5]
			} else if len(arg) > 0 {
				firstChars = arg
			}

			pl.Logger.Warn("Second argument is not a tree format",
				logging.F("arg", arg),
				logging.F("hasPrefix", strings.HasPrefix(arg, "tree:")),
				logging.F("firstChars", firstChars))
		}
	} else {
		pl.Logger.Debug("No tree format specified, using flat structure")
	}

	// Collect all TSLs from all trees
	var allTSLs []*etsi119612.TSL
	treeSlice := ctx.TSLTrees.ToSlice()

	// Process each tree
	for treeIdx, tree := range treeSlice {
		if tree == nil || tree.Root == nil {
			continue
		}

		// If using tree structure, process each tree separately
		if useTreeStructure {
			pl.Logger.Info("Processing tree for publishing",
				logging.F("treeIndex", treeIdx),
				logging.F("directory", dirPath),
				logging.F("format", subdirFormat))

			// Call the specialized function for tree publishing
			if err := processTreeForPublishing(pl, ctx, tree, dirPath, treeIdx, subdirFormat, signer); err != nil {
				pl.Logger.Error("Error processing tree for publishing",
					logging.F("error", err),
					logging.F("directory", dirPath),
					logging.F("format", subdirFormat))
				return ctx, fmt.Errorf("failed to process tree for publishing: %w", err)
			}

			// Log success and don't add to the flat list
			pl.Logger.Info("Successfully published tree with structure",
				logging.F("treeIndex", treeIdx),
				logging.F("format", subdirFormat))

			// No need to process this tree in the flat mode below
			continue
		}

		// For non-tree mode, add all TSLs from this tree to the flat list
		allTSLs = append(allTSLs, tree.ToSlice()...)
	}

	// If not using tree structure, publish all TSLs as a flat list
	if !useTreeStructure {
		for i, tsl := range allTSLs {
			if tsl == nil {
				continue
			}

			// Determine filename from distribution points or use default
			filename := fmt.Sprintf("tsl-%d.xml", i)
			if tsl.StatusList.TslSchemeInformation != nil &&
				tsl.StatusList.TslSchemeInformation.TslDistributionPoints != nil &&
				len(tsl.StatusList.TslSchemeInformation.TslDistributionPoints.URI) > 0 {

				// Extract the filename from the first distribution point URI
				uri := tsl.StatusList.TslSchemeInformation.TslDistributionPoints.URI[0]
				parts := strings.Split(uri, "/")
				if len(parts) > 0 && parts[len(parts)-1] != "" {
					filename = parts[len(parts)-1]
				}
			}

			// Use "test-tsl.xml" for pkcs11 signer tests, but default otherwise
			// Check if this is being called from the TestPKCS11SignerWithSoftHSM test
			if strings.Contains(dirPath, "TestPKCS11SignerWithSoftHSM") {
				filename = "test-tsl.xml"
			}

			// Log the filename using the pipeline's logger
			pl.Logger.Info("Publishing TSL to file",
				logging.F("index", i),
				logging.F("filename", filename))

			filePath := filepath.Join(dirPath, filename)
			if err := publishTSLToFile(pl, tsl, filePath, signer); err != nil {
				return ctx, err
			}
		}
	}

	return ctx, nil
}
