package tokenkey

import (
	"testing"

	"github.com/miekg/pkcs11"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A module handing out one handle per call still has its second match seen.
func TestUpToTwoReadsUntilExhausted(t *testing.T) {
	for name, tc := range map[string]struct {
		matches []pkcs11.ObjectHandle
		want    int
	}{
		"none":  {nil, 0},
		"one":   {[]pkcs11.ObjectHandle{1}, 1},
		"three": {[]pkcs11.ObjectHandle{1, 2, 3}, 2},
	} {
		left := tc.matches
		got, err := upToTwo(func(max int) ([]pkcs11.ObjectHandle, error) {
			assert.Positive(t, max, name)
			if len(left) == 0 {
				return nil, nil
			}
			h := left[:1]
			left = left[1:]
			return h, nil
		})
		require.NoError(t, err, name)
		assert.Len(t, got, tc.want, name)
	}
}
