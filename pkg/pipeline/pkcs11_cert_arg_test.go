package pipeline

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePKCS11CertArg(t *testing.T) {
	label, file, err := parsePKCS11CertArg("signing-cert")
	require.NoError(t, err)
	assert.Equal(t, "signing-cert", label)
	assert.Empty(t, file)

	label, file, err = parsePKCS11CertArg("file:/etc/signer/list-signer.pem")
	require.NoError(t, err)
	assert.Empty(t, label)
	assert.Equal(t, "/etc/signer/list-signer.pem", file)

	_, _, err = parsePKCS11CertArg("file:")
	require.Error(t, err)

	_, _, err = parsePKCS11CertArg("file:../../etc/shadow")
	require.Error(t, err)
}
