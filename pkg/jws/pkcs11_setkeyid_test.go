package jws

import (
	"testing"

	"github.com/ThalesGroup/crypto11"
	"github.com/sirosfoundation/g119612/pkg/utils/tokenkey"
	"github.com/stretchr/testify/assert"
)

// Changing the key ID drops the key opened under the old one, so the next
// Sign opens the new key instead of signing with the old.
func TestSetKeyIDDropsOpenKey(t *testing.T) {
	s := NewPKCS11Signer(&crypto11.Config{}, "k", "c")
	s.key = &tokenkey.Key{}
	s.SetKeyID("01")
	assert.NotNil(t, s.key, "same ID keeps the open key")
	s.SetKeyID("02")
	assert.Nil(t, s.key)
}
