package tokenkey_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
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
		"nil":            nil,
		"no module":      {TokenLabel: "t"},
		"no token/slot":  {Path: "/m.so"},
		"serial":         {Path: "/m.so", TokenLabel: "t", TokenSerial: "123"},
		"negative slot":  {Path: "/m.so", SlotNumber: &neg},
		"label and slot": {Path: "/m.so", TokenLabel: "t", SlotNumber: &slot},
		"no login":       {Path: "/m.so", TokenLabel: "t", LoginNotSupported: true},
		"crypto user":    {Path: "/m.so", TokenLabel: "t", UserType: crypto11.CryptoUser},
		"wait timeout":   {Path: "/m.so", TokenLabel: "t", PoolWaitTimeout: time.Second},
		"bare name":      {Path: "m.so", TokenLabel: "t"},
	} {
		_, err := tokenkey.PoolConfig(c)
		assert.Error(t, err, name)
	}
	pc, err := tokenkey.PoolConfig(&crypto11.Config{Path: "/m.so", SlotNumber: &slot, Pin: "1"})
	require.NoError(t, err)
	assert.Equal(t, uint(3), pc.SlotID)
	pc, err = tokenkey.PoolConfig(&crypto11.Config{Path: "/m.so", TokenLabel: "t", UserType: crypto11.DefaultUserType})
	require.NoError(t, err)
	assert.Equal(t, "t", pc.TokenLabel)
}

// token sets up a SoftHSM token holding a P-256 key pair with ID 0x07 and
// label "k", plus a certificate labelled "match" over that key and one
// labelled "other" over an unrelated key, both filed under the key's ID.
func token(t *testing.T) (*crypto11.Config, *ecdsa.PublicKey) {
	cfg, pub, _ := tokenWithHelper(t)
	return cfg, pub
}

func tokenWithHelper(t *testing.T) (*crypto11.Config, *ecdsa.PublicKey, *test.SoftHSMTestHelper) {
	t.Helper()
	helper := test.SkipIfSoftHSMUnavailable(t)
	if helper == nil {
		return nil, nil, nil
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
	return cfg, key.Public().(*ecdsa.PublicKey), helper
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
	sig, err := b.Sign(rand.Reader, digest[:], nil)
	require.NoError(t, err)
	assert.True(t, ecdsa.VerifyASN1(pub, digest[:], sig))
	require.NoError(t, b.Close())

	c, err := tokenkey.Open(cfg, "k", []byte{0x07})
	require.NoError(t, err)
	require.NoError(t, c.Close())
}

// A symlink to the module and the module itself are one module: closing the
// key opened through one path leaves the key opened through the other able
// to sign.
func TestModuleAliasesShareModule(t *testing.T) {
	cfg, pub := token(t)
	if cfg == nil {
		return
	}
	link := filepath.Join(t.TempDir(), "module.so")
	require.NoError(t, os.Symlink(cfg.Path, link))
	aliased := *cfg
	aliased.Path = link

	// The key opened first initializes the module; closing it must not
	// finalize the module under the key opened through the other path.
	b, err := tokenkey.Open(&aliased, "k", []byte{0x07})
	require.NoError(t, err)
	a, err := tokenkey.Open(cfg, "k", []byte{0x07})
	require.NoError(t, err)
	require.NoError(t, b.Close())

	digest := sha256.Sum256([]byte("payload"))
	sig, err := a.Sign(rand.Reader, digest[:], nil)
	require.NoError(t, err)
	assert.True(t, ecdsa.VerifyASN1(pub, digest[:], sig))
	require.NoError(t, a.Close())
}

// A relative path to the module and its absolute path are one module.
func TestRelativeModulePathSharesModule(t *testing.T) {
	cfg, pub := token(t)
	if cfg == nil {
		return
	}
	wd, err := os.Getwd()
	require.NoError(t, err)
	rel, err := filepath.Rel(wd, cfg.Path)
	require.NoError(t, err)
	relative := *cfg
	relative.Path = "." + string(filepath.Separator) + rel

	b, err := tokenkey.Open(&relative, "k", []byte{0x07})
	require.NoError(t, err)
	a, err := tokenkey.Open(cfg, "k", []byte{0x07})
	require.NoError(t, err)
	require.NoError(t, b.Close())

	digest := sha256.Sum256([]byte("payload"))
	sig, err := a.Sign(rand.Reader, digest[:], nil)
	require.NoError(t, err)
	assert.True(t, ecdsa.VerifyASN1(pub, digest[:], sig))
	require.NoError(t, a.Close())
}

// Changing the caller's ID buffer after Open does not change the key.
func TestOpenCopiesKeyID(t *testing.T) {
	cfg, pub := token(t)
	if cfg == nil {
		return
	}
	id := []byte{0x07}
	k, err := tokenkey.Open(cfg, "k", id)
	require.NoError(t, err)
	defer func() { _ = k.Close() }()
	id[0] = 0x08

	digest := sha256.Sum256([]byte("payload"))
	sig, err := k.Sign(rand.Reader, digest[:], nil)
	require.NoError(t, err)
	assert.True(t, ecdsa.VerifyASN1(pub, digest[:], sig))
}

// An empty key ID selects the key by label alone.
func TestEmptyKeyIDSelectsByLabel(t *testing.T) {
	cfg, pub := token(t)
	if cfg == nil {
		return
	}
	k, err := tokenkey.Open(cfg, "k", []byte{})
	require.NoError(t, err)
	defer func() { _ = k.Close() }()
	assert.True(t, pub.Equal(k.Public()))
}

// A key needs a label or an ID: with neither, any key on the token matches.
func TestOpenRefusesEmptySelector(t *testing.T) {
	_, err := tokenkey.Open(&crypto11.Config{Path: "/m.so", TokenLabel: "t"}, "", nil)
	assert.ErrorContains(t, err, "label or an ID")
}

// When two keys share the label, an empty ID is refused rather than pairing
// the public key of one with the private key of the other, whether the
// private keys, the public keys or both are ambiguous; the ID still selects.
func TestOpenRefusesAmbiguousLabel(t *testing.T) {
	if _, err := exec.LookPath("pkcs11-tool"); err != nil {
		t.Skip("pkcs11-tool not found in PATH")
	}
	for name, drop := range map[string]string{"both": "", "private keys": "pubkey", "public keys": "privkey"} {
		t.Run(name, func(t *testing.T) {
			cfg, pub, helper := tokenWithHelper(t)
			if cfg == nil {
				return
			}
			p11, err := crypto11.Configure(cfg)
			require.NoError(t, err)
			_, err = p11.GenerateECDSAKeyPairWithLabel([]byte{0x08}, []byte("k"), elliptic.P256())
			require.NoError(t, err)
			require.NoError(t, p11.Close())
			if drop != "" {
				out, err := exec.Command("pkcs11-tool", "--module", helper.LibPath,
					"--token-label", helper.TokenName, "--login", "--pin", helper.UserPIN,
					"--delete-object", "--type", drop, "--id", "08").CombinedOutput()
				require.NoError(t, err, string(out))
			}

			_, err = tokenkey.Open(cfg, "k", nil)
			assert.ErrorContains(t, err, "more than one key pair")

			k, err := tokenkey.Open(cfg, "k", []byte{0x07})
			require.NoError(t, err)
			assert.True(t, pub.Equal(k.Public()))
			require.NoError(t, k.Close())
		})
	}
}

// A closed key refuses to sign or look up certificates.
func TestClosedKeyRefuses(t *testing.T) {
	cfg, _ := token(t)
	if cfg == nil {
		return
	}
	k, err := tokenkey.Open(cfg, "k", []byte{0x07})
	require.NoError(t, err)
	require.NoError(t, k.Close())
	digest := sha256.Sum256([]byte("payload"))
	_, err = k.Sign(rand.Reader, digest[:], nil)
	assert.ErrorIs(t, err, tokenkey.ErrClosed)
	_, err = k.Chain("", "match")
	assert.ErrorIs(t, err, tokenkey.ErrClosed)
}

// Exclusive refuses while a key has the module open, through any alias, and
// runs once the last key has closed.
func TestExclusiveRefusesWhileKeyOpen(t *testing.T) {
	cfg, _ := token(t)
	if cfg == nil {
		return
	}
	link := filepath.Join(t.TempDir(), "module.so")
	require.NoError(t, os.Symlink(cfg.Path, link))

	k, err := tokenkey.Open(cfg, "k", []byte{0x07})
	require.NoError(t, err)
	ran := false
	err = tokenkey.Exclusive(link, func() error { ran = true; return nil })
	assert.ErrorContains(t, err, "in use")
	assert.False(t, ran)

	require.NoError(t, k.Close())
	require.NoError(t, tokenkey.Exclusive(link, func() error { ran = true; return nil }))
	assert.True(t, ran)
}

// A token holding the private key without its public-key object is refused
// with an error that says so.
func TestOpenNamesMissingPublicKey(t *testing.T) {
	if _, err := exec.LookPath("pkcs11-tool"); err != nil {
		t.Skip("pkcs11-tool not found in PATH")
	}
	cfg, _, helper := tokenWithHelper(t)
	if cfg == nil {
		return
	}
	out, err := exec.Command("pkcs11-tool", "--module", helper.LibPath,
		"--token-label", helper.TokenName, "--login", "--pin", helper.UserPIN,
		"--delete-object", "--type", "pubkey", "--id", "07").CombinedOutput()
	require.NoError(t, err, string(out))

	_, err = tokenkey.Open(cfg, "k", []byte{0x07})
	assert.ErrorContains(t, err, "no public-key object")
}

// A token holding the public key without its private key is refused when
// the key is opened, not at the first signature.
func TestOpenRefusesMissingPrivateKey(t *testing.T) {
	if _, err := exec.LookPath("pkcs11-tool"); err != nil {
		t.Skip("pkcs11-tool not found in PATH")
	}
	cfg, _, helper := tokenWithHelper(t)
	if cfg == nil {
		return
	}
	out, err := exec.Command("pkcs11-tool", "--module", helper.LibPath,
		"--token-label", helper.TokenName, "--login", "--pin", helper.UserPIN,
		"--delete-object", "--type", "privkey", "--id", "07").CombinedOutput()
	require.NoError(t, err, string(out))

	_, err = tokenkey.Open(cfg, "k", []byte{0x07})
	assert.ErrorContains(t, err, "no private key")
}
