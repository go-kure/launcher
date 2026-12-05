package components_test

import (
	"maps"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/go-kure/launcher/pkg/oam"
)

// A raw VMSingle, VMAgent or VLAgent for which the operator creates a
// ClusterRole is refused where no cluster-scoped object is allowed, as its typed
// component refuses it (go-kure/launcher#1820).

// rawScopePolicy limits nothing but cluster-scoped objects and, where
// noHostPaths, host path volumes.
type rawScopePolicy struct {
	oam.NoopPolicy
	cluster     bool
	noHostPaths bool
}

func (p *rawScopePolicy) AllowHostPathVolumes() bool               { return !p.noHostPaths }
func (p *rawScopePolicy) AllowedObjectKinds() []schema.GroupKind   { return nil }
func (p *rawScopePolicy) ForbiddenObjectKinds() []schema.GroupKind { return nil }
func (p *rawScopePolicy) AllowClusterScopedObjects() bool          { return p.cluster }

// A raw VLAgent whose log collector gets directories of the node is refused where
// no host path volume is allowed, whether or not cluster-scoped objects are.
func TestRawObjects_CollectorHostPaths(t *testing.T) {
	spec := func(extra map[string]any, collector map[string]any) map[string]any {
		out := map[string]any{
			"remoteWrite":        []any{map[string]any{"url": "http://vl.example:9428/insert"}},
			"serviceAccountName": "collector",
			"k8sCollector":       collector,
		}
		maps.Copy(out, extra)
		return out
	}
	own := map[string]any{"tmpDataPath": "/buffer"}
	for _, tc := range []struct {
		name string
		spec map[string]any
		want string
	}{
		{"the default logs path", spec(own, map[string]any{"enabled": true}), "/var/log and /var/lib"},
		{"no tmpDataPath", spec(nil, map[string]any{"enabled": true, "logsPath": "/logs"}), "set tmpDataPath"},
		{"its own paths", spec(own, map[string]any{"enabled": true, "logsPath": "/logs"}), ""},
		{"no collector", spec(nil, map[string]any{}), ""},
	} {
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				object := rawObject("operator.victoriametrics.com/v1", "VLAgent", tc.spec)
				for _, cluster := range []bool{true, false} {
					objs, err := route.build(t, object, &rawScopePolicy{cluster: cluster, noHostPaths: true})
					if tc.want == "" {
						rawWantBuilt(t, objs, err)
					} else if err == nil || !strings.Contains(policyRefusalText(t, err), tc.want) {
						t.Errorf("cluster %v: err = %v, want a refusal naming %q", cluster, err, tc.want)
					}
				}
				objs, err := route.build(t, object, &rawScopePolicy{cluster: true})
				rawWantBuilt(t, objs, err)
			})
		}
	}
	// A VMSingle gets no mount from its operator: another version of one is not
	// the host path rule's to refuse.
	object := rawObject("operator.victoriametrics.com/v2", "VMSingle", map[string]any{})
	for _, route := range rawRoutes {
		objs, err := route.build(t, object, &rawScopePolicy{cluster: true, noHostPaths: true})
		rawWantBuilt(t, objs, err)
	}
}

// The API server matches field names exactly and drops the others, so the check
// reads a raw spec the same way: a name in another case sets nothing.
func TestRawObjects_FieldNamesAreExact(t *testing.T) {
	remoteWrite := []any{map[string]any{"url": "http://vl.example:9428/insert"}}
	for _, tc := range []struct {
		name   string
		spec   map[string]any
		policy *rawScopePolicy
		want   string
	}{
		{"a service account in another case",
			map[string]any{"remoteWrite": remoteWrite, "SERVICEACCOUNTNAME": "collector", "k8sCollector": map[string]any{"enabled": true}},
			&rawScopePolicy{}, "ClusterRole"},
		{"a logs path in another case",
			map[string]any{"remoteWrite": remoteWrite, "serviceAccountName": "collector", "tmpDataPath": "/buffer", "k8sCollector": map[string]any{"enabled": true, "LOGSPATH": "/logs"}},
			&rawScopePolicy{cluster: true, noHostPaths: true}, "/var/log and /var/lib"},
		{"a collector switched on in another case only",
			map[string]any{"remoteWrite": remoteWrite, "serviceAccountName": "collector", "k8sCollector": map[string]any{"ENABLED": true}},
			&rawScopePolicy{noHostPaths: true}, ""},
	} {
		for _, route := range rawRoutes {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				objs, err := route.build(t, rawObject("operator.victoriametrics.com/v1", "VLAgent", tc.spec), tc.policy)
				if tc.want == "" {
					rawWantBuilt(t, objs, err)
				} else if err == nil || !strings.Contains(policyRefusalText(t, err), tc.want) {
					t.Errorf("err = %v, want a refusal naming %q", err, tc.want)
				}
			})
		}
	}
}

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
