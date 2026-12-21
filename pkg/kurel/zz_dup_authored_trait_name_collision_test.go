package kurel

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

const (
	scalerTrait = `        - type: scaler
          properties:
            minReplicas: 2
            maxReplicas: 4
            enablePDB: true
`
	rbacTrait = `        - type: rbac
          properties:
            clusterWide: true
            rules:
              - apiGroups: [""]
                resources: [pods]
                verbs: [get]
`
	networkPolicyTrait = `        - type: networkpolicy
          properties:
            ingress: []
`
)

// transformErr transforms appYAML with kurel's builtin transformer and ctx, and
// returns Transform's own verdict.
func transformErr(t *testing.T, appYAML string, ctx oam.TransformContext) error {
	t.Helper()
	transformer := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(appYAML), nil, transformer.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	validated, err := transformer.ValidateAuthoredProperties(app)
	if err != nil {
		t.Fatalf("validating: %v", err)
	}
	ctx.Domain = kurelDomain
	_, err = transformer.Transform(validated, ctx)
	return err
}
