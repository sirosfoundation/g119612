package tokenkey_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"

	"github.com/ThalesGroup/crypto11"
	"github.com/sirosfoundation/g119612/pkg/dsig"
	"github.com/sirosfoundation/g119612/pkg/dsig/test"
	"github.com/sirosfoundation/g119612/pkg/utils/tokenkey"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPoolConfigRefusesDefaultToken(t *testing.T) {
	slot, neg := 3, -1
	for name, c := range map[string]*crypto11.Config{
		"nil":           nil,
		"no module":     {TokenLabel: "t"},
		"no token/slot": {Path: "/m.so"},
		"serial":        {Path: "/m.so", TokenLabel: "t", TokenSerial: "123"},
		"negative slot": {Path: "/m.so", SlotNumber: &neg},
	} {
		_, err := tokenkey.PoolConfig(c)
		assert.Error(t, err, name)
	}
	pc, err := tokenkey.PoolConfig(&crypto11.Config{Path: "/m.so", SlotNumber: &slot, Pin: "1"})
	require.NoError(t, err)
	assert.Equal(t, uint(3), pc.SlotID)
	pc, err = tokenkey.PoolConfig(&crypto11.Config{Path: "/m.so", TokenLabel: "t"})
	require.NoError(t, err)
	assert.Equal(t, "t", pc.TokenLabel)
}

// token sets up a SoftHSM token holding a P-256 key pair with ID 0x07 and
// label "k", plus a certificate labelled "match" over that key and one
// labelled "other" over an unrelated key, both filed under the key's ID.
func token(t *testing.T) (*crypto11.Config, *ecdsa.PublicKey) {
	t.Helper()
	helper := test.SkipIfSoftHSMUnavailable(t)
	if helper == nil {
		return nil, nil
	}
	if err := helper.Setup(); err != nil {
		t.Skipf("Could not set up SoftHSM token: %v", err)
	}
	t.Cleanup(func() { _ = helper.Cleanup() })
	cfg := dsig.ExtractPKCS11Config(helper.GetPKCS11URI())
	require.NotNil(t, cfg)

	p11, err := crypto11.Configure(cfg)
	require.NoError(t, err)
	defer func() { require.NoError(t, p11.Close()) }()
	key, err := p11.GenerateECDSAKeyPairWithLabel([]byte{0x07}, []byte("k"), elliptic.P256())
	require.NoError(t, err)
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	for label, pub := range map[string]any{"match": key.Public(), "other": &other.PublicKey} {
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: label},
			NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
		require.NoError(t, err)
		cert, err := x509.ParseCertificate(der)
		require.NoError(t, err)
		require.NoError(t, p11.ImportCertificateWithLabel([]byte{0x07}, []byte(label), cert))
	}
	return cfg, key.Public().(*ecdsa.PublicKey)
}

// The token certificate must certify the signing key: one filed under the
// key's ID but over another key is refused (#92).
func TestChainRefusesCertificateForAnotherKey(t *testing.T) {
	cfg, pub := token(t)
	if cfg == nil {
		return
	}
	k, err := tokenkey.Open(cfg, "k", []byte{0x07})
	require.NoError(t, err)
	defer func() { _ = k.Close() }()

	chain, err := k.Chain("", "match")
	require.NoError(t, err)
	assert.True(t, pub.Equal(chain[0].PublicKey))

	_, err = k.Chain("", "other")
	assert.ErrorContains(t, err, "does not certify")
}

// Two keys open on one module share it: closing one leaves the other able to
// sign, and the module is initialized again after the last one closes.
func TestKeysShareModule(t *testing.T) {
	cfg, pub := token(t)
	if cfg == nil {
		return
	}
	a, err := tokenkey.Open(cfg, "k", []byte{0x07})
	require.NoError(t, err)
	b, err := tokenkey.Open(cfg, "k", []byte{0x07})
	require.NoError(t, err)
	require.NoError(t, a.Close())
	require.NoError(t, a.Close())

	digest := sha256.Sum256([]byte("payload"))
	sig, err := b.Signer.Sign(rand.Reader, digest[:], nil)
	require.NoError(t, err)
	assert.True(t, ecdsa.VerifyASN1(pub, digest[:], sig))
	require.NoError(t, b.Close())

	c, err := tokenkey.Open(cfg, "k", []byte{0x07})
	require.NoError(t, err)
	require.NoError(t, c.Close())
}
