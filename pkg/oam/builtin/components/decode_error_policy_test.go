package components_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// TestDecodeError_PassthroughQuotesNoValue: a passthrough object that does not
// decode is refused at the transform without its values, whichever policy the
// build has, and with none passed, since the transform then applies NoopPolicy
// (go-kure/launcher#1862).
func TestDecodeError_PassthroughQuotesNoValue(t *testing.T) {
	const doc = "apiVersion: notification.toolkit.fluxcd.io/v1\nkind: Provider\nmetadata:\n  name: p\n" +
		"spec:\n  type: generic\n  timeout: https://hooks.example/S3NTINEL\n"
	// A policy that forbids explicit secrets refuses it first, for the
	// provider's own check, whose refusal prints no decoder text.
	for name, tc := range map[string]struct {
		policy oam.EnvironmentPolicy
		want   string
	}{
		"none":                {nil, "a value is no duration"},
		"strict":              {rcStrict(), "a value is no duration"},
		"no explicit secrets": {rcNoSecrets(), "spec: does not decode as the fluxcd-provider component reads it"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ptTransform(ptObject(t, doc), tc.policy)
			rcWantClass(t, err, oam.RefusalUnreadableObject)
			if err == nil {
				return
			}
			if strings.Contains(err.Error(), "S3NTINEL") {
				t.Errorf("the refusal quotes the value: %v", err)
			}
			for _, want := range []string{`passthrough: object Provider "demo/p"`, tc.want} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error does not hold %q: %v", want, err)
				}
			}
		})
	}
}
