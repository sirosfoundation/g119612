package dsig

import (
	"testing"

	"github.com/ThalesGroup/crypto11"
	"github.com/sirosfoundation/g119612/pkg/utils/tokenkey"
	"github.com/stretchr/testify/assert"
)

// Changing the key ID drops the key opened under the old one, so the next
// Sign opens the new key instead of signing with the old.
func TestSetKeyIDDropsOpenKey(t *testing.T) {
	ps := NewPKCS11Signer(&crypto11.Config{}, "k", "c")
	ps.key = &tokenkey.Key{}
	ps.SetKeyID("01")
	assert.NotNil(t, ps.key, "same ID keeps the open key")
	ps.SetKeyID("02")
	assert.Nil(t, ps.key)
}
