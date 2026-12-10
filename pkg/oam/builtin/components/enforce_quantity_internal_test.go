package components

import (
	"strings"
	"testing"
)

// TestEnforceMaximum_QuantityTextBound: the policy maximum comparison refuses a
// quantity text the upstream parser cannot take before it parses it, and still
// reads a number past int64 as over the maximum (go-kure/launcher#1967).
func TestEnforceMaximum_QuantityTextBound(t *testing.T) {
	for _, tc := range []struct{ current, want string }{
		{"1e2147483647", "decimal exponent beyond 1000"},
		{"1e-2147483647", "decimal exponent beyond 1000"},
		{"0." + strings.Repeat("1", 1001), "digits after the decimal point"},
		{"20Ei", "exceeds enforced maximum"},
		{"100000000000000000000", "exceeds enforced maximum"},
	} {
		err := enforceMaxStorageAt(tc.current, "10Gi", "size")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%.40s: got %.200v, want %q", tc.current, err, tc.want)
		}
	}
}
