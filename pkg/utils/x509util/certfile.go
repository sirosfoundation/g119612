package x509util

import (
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
)

// LoadCertificateChainFile reads a PEM file holding a certificate and,
// optionally, the rest of its chain, leaf first. Blocks that are not
// CERTIFICATE blocks are skipped. At least one certificate is required.
func LoadCertificateChainFile(path string) ([]*x509.Certificate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read certificate file %s: %w", path, err)
	}
	var certs []*x509.Certificate
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("failed to parse certificate %d in %s: %w", len(certs)+1, path, err)
		}
		certs = append(certs, cert)
	}
	if len(certs) == 0 {
		return nil, fmt.Errorf("no PEM certificate found in %s", path)
	}
	return certs, nil
}

// PublicKeyMatches reports whether the certificate certifies pub.
func PublicKeyMatches(cert *x509.Certificate, pub crypto.PublicKey) bool {
	if cert == nil || pub == nil {
		return false
	}
	k, ok := cert.PublicKey.(interface{ Equal(crypto.PublicKey) bool })
	return ok && k.Equal(pub)
}

// LoadCertificateChainForKey loads a PEM certificate chain with
// LoadCertificateChainFile and refuses it unless the leaf certifies pub, the
// public key of the signing key. keyDesc names that key in the error.
func LoadCertificateChainForKey(path string, pub crypto.PublicKey, keyDesc string) ([]*x509.Certificate, error) {
	certs, err := LoadCertificateChainFile(path)
	if err != nil {
		return nil, err
	}
	if !PublicKeyMatches(certs[0], pub) {
		return nil, fmt.Errorf("certificate in %s does not match the public key of %s", path, keyDesc)
	}
	return certs, nil
}
