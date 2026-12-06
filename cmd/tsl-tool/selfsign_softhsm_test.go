//go:build softhsm

package main

import (
	"crypto"
	"os"
	"path/filepath"
	"testing"

	"github.com/ThalesGroup/crypto11"
	"github.com/sirosfoundation/g119612/pkg/dsig"
	"github.com/sirosfoundation/g119612/pkg/dsig/test"
	"github.com/sirosfoundation/g119612/pkg/utils/x509util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// -selfsign-cert without -cert-label writes the certificate to -output only;
// with -cert-label it also stores it in the token. One token for both cases:
// the PKCS#11 module is initialized once per process.
func TestRunSelfSignCert(t *testing.T) {
	helper := test.SkipIfSoftHSMUnavailable(t)
	require.NoError(t, helper.Setup())
	t.Cleanup(func() { _ = helper.Cleanup() })
	require.NoError(t, helper.GenerateKeyPair("list-key", "0a", "EC:prime256v1"))
	uri := helper.GetPKCS11URI()

	p11, err := crypto11.Configure(dsig.ExtractPKCS11Config(uri))
	require.NoError(t, err)
	defer func() { _ = p11.Close() }()
	id := []byte{0x0a}
	pair, err := p11.FindKeyPair(id, []byte("list-key"))
	require.NoError(t, err)
	require.NotNil(t, pair)
	tokenKey := pair.Public().(interface{ Equal(crypto.PublicKey) bool })

	t.Run("without cert label", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "list-signer.pem")
		require.NoError(t, runSelfSignCert(uri, "list-key", "0a", "", "List Signer", 30, out))

		certs, err := x509util.LoadCertificateChainFile(out)
		require.NoError(t, err)
		require.Len(t, certs, 1)
		assert.True(t, tokenKey.Equal(certs[0].PublicKey), "certificate must describe the token key")
		assert.NoError(t, certs[0].CheckSignatureFrom(certs[0]))

		stored, err := p11.FindCertificate(id, nil, nil)
		require.NoError(t, err)
		assert.Nil(t, stored, "no certificate object may be written without -cert-label")
	})

	t.Run("with cert label", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "list-signer.pem")
		require.NoError(t, runSelfSignCert(uri, "list-key", "0a", "list-cert", "List Signer", 30, out))

		pemBytes, err := os.ReadFile(out)
		require.NoError(t, err)
		require.NotEmpty(t, pemBytes)
		certs, err := x509util.LoadCertificateChainFile(out)
		require.NoError(t, err)

		stored, err := p11.FindCertificate(id, []byte("list-cert"), nil)
		require.NoError(t, err)
		require.NotNil(t, stored)
		assert.Equal(t, certs[0].Raw, stored.Raw)
	})
}
