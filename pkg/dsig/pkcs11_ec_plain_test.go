package dsig

import (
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

	"github.com/ThalesGroup/crypto11"
	"github.com/sirosfoundation/g119612/pkg/dsig/test"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A P-384 token key signs plain XML-DSIG (xades:false) with ecdsa-sha384 and
// a raw r||s value that verifies; it used to be declared rsa-sha256 with a
// DER signature.
func TestPKCS11Signer_ECDSAPlainXMLDSIG(t *testing.T) {
	helper := test.SkipIfSoftHSMUnavailable(t)
	if helper == nil {
		return
	}
	if err := helper.Setup(); err != nil {
		t.Skipf("Could not set up SoftHSM token: %v", err)
	}
	defer func() { _ = helper.Cleanup() }()

	cfg := ExtractPKCS11Config(helper.GetPKCS11URI())
	require.NotNil(t, cfg)
	p11, err := crypto11.Configure(cfg)
	require.NoError(t, err)
	key, err := p11.GenerateECDSAKeyPairWithLabel([]byte{0x02}, []byte("ec-key"), elliptic.P384())
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "token trust list signer"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	require.NoError(t, err)
	require.NoError(t, p11.Close())
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	certPath := filepath.Join(t.TempDir(), "cert.pem")
	require.NoError(t, os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600))

	signer := NewPKCS11Signer(cfg, "ec-key", "unused")
	signer.SetKeyID("02")
	signer.SetCertFile(certPath)
	signer.SetXAdES(false)
	defer func() { _ = signer.Close() }()
	signed, err := signer.Sign([]byte(ecTestXML))
	require.NoError(t, err)
	method, sig := signatureParts(t, signed)
	assert.Equal(t, "http://www.w3.org/2001/04/xmldsig-more#ecdsa-sha384", method)
	assert.Len(t, sig, 96)
	_, err = VerifyXMLSignature(signed, []*x509.Certificate{cert})
	assert.NoError(t, err)
}
