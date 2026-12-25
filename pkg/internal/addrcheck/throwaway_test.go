package addrcheck

import "testing"

// Fails on purpose: a throwaway run shows what the test check does with a red part.
func TestThrowawayFailure(t *testing.T) {
	t.Fatal("failing on purpose")
}
