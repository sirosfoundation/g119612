package pipeline

import (
	"fmt"
	"io"
	"strings"

	"github.com/sirosfoundation/g119612/pkg/validation"
)

// pkcs11CertFilePrefix marks a PKCS#11 cert-label argument that names a PEM
// certificate file instead of a certificate object in the token, as in
// "file:/etc/signer/list-signer.pem". The file holds the signing certificate
// and optionally the rest of its chain, leaf first.
const pkcs11CertFilePrefix = "file:"

// closeSigner releases a signer's resources, such as a PKCS#11 session, when
// it has any.
func closeSigner(signer any) {
	if c, ok := signer.(io.Closer); ok && c != nil {
		_ = c.Close()
	}
}

// parsePKCS11CertArg splits a PKCS#11 cert-label argument into a token
// certificate label or a certificate file path; exactly one is non-empty.
func parsePKCS11CertArg(arg string) (label, certFile string, err error) {
	if !strings.HasPrefix(arg, pkcs11CertFilePrefix) {
		return arg, "", nil
	}
	certFile = strings.TrimPrefix(arg, pkcs11CertFilePrefix)
	if err := validation.ValidateFilePath(certFile); err != nil {
		return "", "", fmt.Errorf("invalid PKCS#11 certificate file %q: %w", certFile, err)
	}
	return "", certFile, nil
}
