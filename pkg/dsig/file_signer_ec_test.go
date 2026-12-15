package dsig

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/beevik/etree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const ecTestXML = `<?xml version="1.0" encoding="UTF-8"?><TrustServiceStatusList xmlns="http://uri.etsi.org/02231/v2#" Id="tsl"><SchemeInformation><TSLVersionIdentifier>5</TSLVersionIdentifier></SchemeInformation></TrustServiceStatusList>`

// writeKeyPair writes a self-signed certificate for pub and the private key
// (marshalled by keyPEM) to dir, and returns their paths and the certificate.
func writeKeyPair(t *testing.T, dir string, pub crypto.PublicKey, priv crypto.Signer, keyPEM func() *pem.Block) (string, string, *x509.Certificate) {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "trust list signer"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")
	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))
	require.NoError(t, os.WriteFile(keyPath, pem.EncodeToMemory(keyPEM()), 0o600))
	return certPath, keyPath, cert
}

func pkcs8PEM(t *testing.T, k any) func() *pem.Block {
	return func() *pem.Block {
		b, err := x509.MarshalPKCS8PrivateKey(k)
		require.NoError(t, err)
		return &pem.Block{Type: "PRIVATE KEY", Bytes: b}
	}
}

func sec1PEM(t *testing.T, k *ecdsa.PrivateKey) func() *pem.Block {
	return func() *pem.Block {
		b, err := x509.MarshalECPrivateKey(k)
		require.NoError(t, err)
		return &pem.Block{Type: "EC PRIVATE KEY", Bytes: b}
	}
}

// signatureParts returns the SignatureMethod URI and the decoded
// SignatureValue of a signed document.
func signatureParts(t *testing.T, signed []byte) (string, []byte) {
	t.Helper()
	doc := etree.NewDocument()
	require.NoError(t, doc.ReadFromBytes(signed))
	m := doc.FindElement("//SignatureMethod")
	require.NotNil(t, m)
	v := doc.FindElement("//SignatureValue")
	require.NotNil(t, v)
	raw, err := base64.StdEncoding.DecodeString(v.Text())
	require.NoError(t, err)
	return m.SelectAttrValue("Algorithm", ""), raw
}

// An ECDSA key file signs a trust list with the method and digest that
// follow the curve and a raw r||s signature value, with and without XAdES,
// and the signature verifies (#88).
func TestFileSigner_ECDSA(t *testing.T) {
	for _, c := range []struct {
		curve  elliptic.Curve
		method string
		sigLen int
	}{
		{elliptic.P256(), "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha256", 64},
		{elliptic.P384(), "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha384", 96},
		{elliptic.P521(), "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha512", 132},
	} {
		key, err := ecdsa.GenerateKey(c.curve, rand.Reader)
		require.NoError(t, err)
		for format, keyPEM := range map[string]func() *pem.Block{"pkcs8": pkcs8PEM(t, key), "sec1": sec1PEM(t, key)} {
			for _, xades := range []bool{true, false} {
				name := c.curve.Params().Name + "/" + format
				if !xades {
					name += "/plain"
				}
				t.Run(name, func(t *testing.T) {
					certPath, keyPath, cert := writeKeyPair(t, t.TempDir(), &key.PublicKey, key, keyPEM)
					fs := NewFileSigner(certPath, keyPath)
					fs.SetXAdES(xades)
					signed, err := fs.Sign([]byte(ecTestXML))
					require.NoError(t, err)
					method, sig := signatureParts(t, signed)
					assert.Equal(t, c.method, method)
					assert.Len(t, sig, c.sigLen)
					_, err = VerifyXMLSignature(signed, []*x509.Certificate{cert})
					assert.NoError(t, err)
				})
			}
		}
	}
}

func TestFileSigner_RefusesUnusableKeys(t *testing.T) {
	t.Run("key does not match certificate", func(t *testing.T) {
		key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		require.NoError(t, err)
		other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
		require.NoError(t, err)
		certPath, keyPath, _ := writeKeyPair(t, t.TempDir(), &key.PublicKey, key, pkcs8PEM(t, other))
		_, err = NewFileSigner(certPath, keyPath).Sign([]byte(ecTestXML))
		assert.ErrorContains(t, err, "does not match")
	})
	t.Run("Ed25519", func(t *testing.T) {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		require.NoError(t, err)
		certPath, keyPath, _ := writeKeyPair(t, t.TempDir(), pub, priv, pkcs8PEM(t, priv))
		_, err = NewFileSigner(certPath, keyPath).Sign([]byte(ecTestXML))
		assert.ErrorContains(t, err, "not supported")
	})
	t.Run("P-224", func(t *testing.T) {
		key, err := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
		require.NoError(t, err)
		certPath, keyPath, _ := writeKeyPair(t, t.TempDir(), &key.PublicKey, key, pkcs8PEM(t, key))
		_, err = NewFileSigner(certPath, keyPath).Sign([]byte(ecTestXML))
		assert.ErrorContains(t, err, "P-224")
	})
}
