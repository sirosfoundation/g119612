package x509util

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newCert(t *testing.T, cn string) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return cert, key
}

func writePEM(t *testing.T, blocks ...*pem.Block) string {
	t.Helper()
	var data []byte
	for _, b := range blocks {
		data = append(data, pem.EncodeToMemory(b)...)
	}
	path := filepath.Join(t.TempDir(), "certs.pem")
	require.NoError(t, os.WriteFile(path, data, 0600))
	return path
}

func TestLoadCertificateChainFile(t *testing.T) {
	leaf, _ := newCert(t, "leaf")
	ca, _ := newCert(t, "ca")

	path := writePEM(t,
		&pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw},
		&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("ignored")},
		&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})
	certs, err := LoadCertificateChainFile(path)
	require.NoError(t, err)
	require.Len(t, certs, 2)
	assert.Equal(t, leaf.Raw, certs[0].Raw)
	assert.Equal(t, ca.Raw, certs[1].Raw)
}

func TestLoadCertificateChainFileErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.pem")
	_, err := LoadCertificateChainFile(missing)
	require.Error(t, err)
	assert.Contains(t, err.Error(), missing)

	empty := writePEM(t, &pem.Block{Type: "PRIVATE KEY", Bytes: []byte("x")})
	_, err = LoadCertificateChainFile(empty)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no PEM certificate found in "+empty)

	bad := writePEM(t, &pem.Block{Type: "CERTIFICATE", Bytes: []byte("not DER")})
	_, err = LoadCertificateChainFile(bad)
	require.Error(t, err)
	assert.Contains(t, err.Error(), bad)
}

func TestLoadCertificateChainForKey(t *testing.T) {
	leaf, key := newCert(t, "leaf")
	_, otherKey := newCert(t, "other")
	path := writePEM(t, &pem.Block{Type: "CERTIFICATE", Bytes: leaf.Raw})

	certs, err := LoadCertificateChainForKey(path, key.Public(), `token key "k"`)
	require.NoError(t, err)
	assert.Equal(t, leaf.Raw, certs[0].Raw)

	_, err = LoadCertificateChainForKey(path, otherKey.Public(), `token key "k"`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), path)
	assert.Contains(t, err.Error(), `token key "k"`)

	assert.False(t, PublicKeyMatches(nil, key.Public()))
	assert.False(t, PublicKeyMatches(leaf, nil))
}
