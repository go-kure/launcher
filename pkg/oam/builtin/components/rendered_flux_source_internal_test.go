package components

import (
	"testing"

	sourcev1 "github.com/fluxcd/source-controller/api/v1"
)

// Every kind of renderedFluxSourceChecks has a check for a credential in its
// address, and none is also a kind of rawExplicitSecretChecks, which the lookup
// reads first (go-kure/launcher#2235). Bucket has none: the bucket component
// does not refuse a user or password in `endpoint`.
func TestRenderedFluxSourceChecks_SecretRows(t *testing.T) {
	for gk, row := range renderedFluxSourceChecks {
		if _, both := rawExplicitSecretChecks[gk]; both {
			t.Errorf("%s is in both tables", gk)
		}
		if gk.Kind == sourcev1.BucketKind {
			if row.secret.check != nil {
				t.Errorf("%s has a secret check the bucket component does not", gk)
			}
			continue
		}
		if row.secret.check == nil {
			t.Errorf("%s has no secret check", gk)
			continue
		}
		if row.secret.component != row.component || row.secret.version != row.version || row.secret.kind != gk.Kind {
			t.Errorf("%s: secret check is for %s %s %s", gk, row.secret.component, row.secret.version, row.secret.kind)
		}
	}
}
