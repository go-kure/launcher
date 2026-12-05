package components_test

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
)

// A raw VMSingle, VMAgent or VLAgent for which the operator creates a
// ClusterRole is refused where no cluster-scoped object is allowed, as its typed
// component refuses it (go-kure/launcher#1820).

// rawScopePolicy limits nothing but cluster-scoped objects.
type rawScopePolicy struct {
	oam.NoopPolicy
	cluster bool
}

func (p *rawScopePolicy) AllowedObjectKinds() []schema.GroupKind   { return nil }
func (p *rawScopePolicy) ForbiddenObjectKinds() []schema.GroupKind { return nil }
func (p *rawScopePolicy) AllowClusterScopedObjects() bool          { return p.cluster }

func TestRawObjects_OperatorClusterRole(t *testing.T) {
	remoteWrite := []any{map[string]any{"url": "http://metrics.example.com/api/v1/write"}}
	for _, tc := range []struct {
		name, apiVersion, kind string
		spec                   map[string]any
		// want is a part of the refusal, empty where the object builds.
		want string
	}{
		{"a scraping VMSingle", "operator.victoriametrics.com/v1beta1", "VMSingle",
			map[string]any{"ingestOnlyMode": false}, "ClusterRole"},
		{"a default VMSingle", "operator.victoriametrics.com/v1beta1", "VMSingle", map[string]any{}, ""},
		{"a default VMAgent", "operator.victoriametrics.com/v1beta1", "VMAgent",
			map[string]any{"remoteWrite": remoteWrite}, "ClusterRole"},
		{"a VMAgent with a service account", "operator.victoriametrics.com/v1beta1", "VMAgent",
			map[string]any{"remoteWrite": remoteWrite, "serviceAccountName": "agent"}, ""},
		{"a collecting VLAgent", "operator.victoriametrics.com/v1", "VLAgent",
			map[string]any{"remoteWrite": remoteWrite, "k8sCollector": map[string]any{"enabled": true}}, "ClusterRole"},
		{"a VLAgent with no collector", "operator.victoriametrics.com/v1", "VLAgent",
			map[string]any{"remoteWrite": remoteWrite}, ""},
	} {
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				object := rawObject(tc.apiVersion, tc.kind, tc.spec)
				objs, err := route.build(t, object, &rawScopePolicy{})
				if tc.want == "" {
					rawWantBuilt(t, objs, err)
				} else if err == nil || !strings.Contains(policyRefusalText(t, err), tc.want) {
					t.Errorf("err = %v, want a refusal naming the %s", err, tc.want)
				}
				objs, err = route.build(t, object, &rawScopePolicy{cluster: true})
				rawWantBuilt(t, objs, err)
			})
		}
	}
	// A version the typed component does not read cannot be checked.
	object := rawObject("operator.victoriametrics.com/v2", "VMAgent", map[string]any{"remoteWrite": remoteWrite})
	for _, route := range rawRoutes {
		if _, err := route.build(t, object, &rawScopePolicy{}); err == nil || !strings.Contains(err.Error(), "cannot be told") {
			t.Errorf("%s, another version: err = %v, want a refusal that the ClusterRole cannot be told", route.name, err)
		}
	}
}
