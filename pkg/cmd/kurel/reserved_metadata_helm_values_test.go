package kurel

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A reserved metadata key in a Helm values tree (go-kure/launcher#1857). Flux
// renders a HelmRelease's chart in the cluster, so launcher never sees the pods
// a key in the values reaches: the key is refused in the values themselves,
// wherever it is a map key, but in a map right under nodeSelector or
// matchLabels, which select by a label and set none. Held on every route a
// values tree takes to a HelmRelease: the helmrelease component's values, the
// helm component's values inline and under valuesMode: configMap, its
// secretValues, and a passthrough HelmRelease's spec.values.

const helmValuesReason = ` may not be set: the prefix "platform.example/" is reserved for the platform: oam: metadata key is reserved`

// reservedValuesComponent is a component of type typ named web with properties.
func reservedValuesComponent(typ string, props map[string]any) oam.Component {
	return oam.Component{Name: "web", Type: typ, Properties: props}
}

// helmComponentWith is a helm component under delivery: flux on an existing
// HelmRepository, with the given values properties set.
func helmComponentWith(set map[string]any) oam.Component {
	props := map[string]any{
		"chart":  "podinfo",
		"source": map[string]any{"kind": "HelmRepository", "name": "podinfo"},
	}
	for k, v := range set {
		props[k] = v
	}
	return reservedValuesComponent("helm", props)
}

// helmReleaseComponentWith is a helmrelease component on an existing
// HelmRepository with values.
func helmReleaseComponentWith(values map[string]any) oam.Component {
	return reservedValuesComponent("helmrelease", map[string]any{
		"chart": map[string]any{"spec": map[string]any{
			"chart":     "podinfo",
			"sourceRef": map[string]any{"kind": "HelmRepository", "name": "podinfo"},
		}},
		"values": values,
	})
}

// passthroughHelmReleaseWith is a passthrough HelmRelease with values.
func passthroughHelmReleaseWith(values map[string]any) oam.Component {
	return reservedValuesComponent("passthrough", map[string]any{"object": map[string]any{
		"apiVersion": "helm.toolkit.fluxcd.io/v2",
		"kind":       "HelmRelease",
		"metadata":   map[string]any{"name": "web"},
		"spec": map[string]any{
			"interval": "10m",
			"chart": map[string]any{"spec": map[string]any{
				"chart":     "podinfo",
				"sourceRef": map[string]any{"kind": "HelmRepository", "name": "podinfo"},
			}},
			"values": values,
		},
	}})
}

// generateHelmValues transforms one component with platform.example/ reserved
// and generates every application once.
func generateHelmValues(t *testing.T, comp oam.Component) error {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "shop", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: []oam.Component{comp}},
	}
	cluster, err := newBuiltinTransformer().Transform(app, oam.TransformContext{
		Domain:               kurelDomain,
		ReservedMetadataKeys: []string{"platform.example/"},
	})
	if err != nil {
		return err
	}
	_, err = oam.GenerateApplications(cluster)
	return err
}

// podLabels is a values tree that puts key on the chart's pods.
func podLabels(key string) map[string]any {
	return map[string]any{"replicaCount": 2, "podLabels": map[string]any{key: "a"}}
}

func TestReservedMetadataKeys_HelmValues(t *testing.T) {
	const key = "platform.example/zone"
	for name, tc := range map[string]struct {
		component func(key string) oam.Component
		// want is the whole text of the refusal errors.As finds.
		want string
		// object and path are the refusal's Object and Path.
		object, path string
		// named says the refusal names the object: one the check reads after
		// generation, not the helm component's values at lowering.
		named bool
	}{
		"a helmrelease component's values": {
			component: func(key string) oam.Component { return helmReleaseComponentWith(podLabels(key)) },
			want:      `component "web": HelmRelease "web": Helm values key "platform.example/zone" (spec.values.podLabels)` + helmValuesReason,
			object:    `HelmRelease "web"`, path: "spec.values.podLabels", named: true,
		},
		"a passthrough HelmRelease's values, in a list element": {
			component: func(key string) oam.Component {
				return passthroughHelmReleaseWith(map[string]any{"extraDeploy": []any{
					map[string]any{"kind": "ConfigMap", "metadata": map[string]any{"name": "x", "labels": map[string]any{key: "a"}}},
				}})
			},
			want:   `component "web": HelmRelease "web": Helm values key "platform.example/zone" (spec.values.extraDeploy[0].metadata.labels)` + helmValuesReason,
			object: `HelmRelease "web"`, path: "spec.values.extraDeploy[0].metadata.labels", named: true,
		},
		"a manifests HelmRelease's values": {
			component: func(key string) oam.Component {
				return reservedValuesComponent("manifests", map[string]any{"inline": "apiVersion: helm.toolkit.fluxcd.io/v2\n" +
					"kind: HelmRelease\nmetadata:\n  name: web\n  namespace: default\nspec:\n  interval: 10m\n" +
					"  chart:\n    spec:\n      chart: podinfo\n      sourceRef:\n        kind: HelmRepository\n        name: podinfo\n" +
					"  values:\n    podLabels:\n      " + key + ": a\n"})
			},
			want:   `component "web": HelmRelease "web": Helm values key "platform.example/zone" (spec.values.podLabels)` + helmValuesReason,
			object: `HelmRelease "web"`, path: "spec.values.podLabels", named: true,
		},
		"a helm component's inline values": {
			component: func(key string) oam.Component { return helmComponentWith(map[string]any{"values": podLabels(key)}) },
			want:      `component "web": HelmRelease: Helm values key "platform.example/zone" (values.podLabels)` + helmValuesReason,
			object:    "HelmRelease", path: "values.podLabels",
		},
		"a helm component's values under valuesMode configMap": {
			component: func(key string) oam.Component {
				return helmComponentWith(map[string]any{"values": podLabels(key), "valuesMode": "configMap"})
			},
			want:   `component "web": HelmRelease: Helm values key "platform.example/zone" (values.podLabels)` + helmValuesReason,
			object: "HelmRelease", path: "values.podLabels",
		},
		"a helm component's secretValues": {
			component: func(key string) oam.Component {
				return helmComponentWith(map[string]any{
					"values":       map[string]any{"replicaCount": 2},
					"secretValues": map[string]any{"auth": map[string]any{"password": secretSentinel}, "podLabels": map[string]any{key: secretSentinel}},
				})
			},
			want:   `component "web": HelmRelease: Helm values key "platform.example/zone" (secretValues.podLabels)` + helmValuesReason,
			object: "HelmRelease", path: "secretValues.podLabels",
		},
		// A Go caller may hand a map of another type than a parsed document
		// holds; the trees are read as JSON, as the ConfigMap and the Secret
		// carry them.
		"a Go caller's map[string]string under valuesMode configMap": {
			component: func(key string) oam.Component {
				return helmComponentWith(map[string]any{
					"values":     map[string]any{"podLabels": map[string]string{key: "a"}},
					"valuesMode": "configMap",
				})
			},
			want:   `component "web": HelmRelease: Helm values key "platform.example/zone" (values.podLabels)` + helmValuesReason,
			object: "HelmRelease", path: "values.podLabels",
		},
		"a Go caller's map[string]string in secretValues": {
			component: func(key string) oam.Component {
				return helmComponentWith(map[string]any{
					"values":       map[string]any{"replicaCount": 2},
					"secretValues": map[string]any{"podLabels": map[string]string{key: secretSentinel}},
				})
			},
			want:   `component "web": HelmRelease: Helm values key "platform.example/zone" (secretValues.podLabels)` + helmValuesReason,
			object: "HelmRelease", path: "secretValues.podLabels",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := generateHelmValues(t, tc.component("example.com/owner")); err != nil {
				t.Fatalf("with a key that is not reserved: %v", err)
			}
			err := generateHelmValues(t, tc.component(key))
			if !errors.Is(err, oam.ErrReservedMetadataKey) {
				t.Fatalf("with %s: %v, want ErrReservedMetadataKey", key, err)
			}
			var got *oam.ReservedMetadataKeyError
			if !errors.As(err, &got) {
				t.Fatalf("with %s: %v, want a *oam.ReservedMetadataKeyError", key, err)
			}
			if got.Error() != tc.want {
				t.Errorf("refusal = %s\nwant      %s", got, tc.want)
			}
			if !strings.HasSuffix(err.Error(), got.Error()) {
				t.Errorf("refusal %q does not end with what errors.As finds: %s", err, got)
			}
			if got.Component != "web" || got.Holder != oam.ReservedKeyInHelmValues || got.Annotation ||
				got.Key != key || got.Entry != "platform.example/" || got.Object != tc.object || got.Path != tc.path ||
				got.Kind.Group != "helm.toolkit.fluxcd.io" || got.Kind.Kind != "HelmRelease" {
				t.Errorf("the refusal is %+v", *got)
			}
			if named := got.Name != ""; named != tc.named {
				t.Errorf("the refusal names the object %q, want named %v", got.Name, tc.named)
			}
			if strings.Contains(err.Error(), secretSentinel) {
				t.Errorf("refusal %q repeats a sensitive value", err)
			}
		})
	}
}

// TestReservedMetadataKeys_HelmValuesSelectorsAndValues: a reserved key in a
// map right under nodeSelector or matchLabels selects by a label and sets none,
// and a reserved key that is a value, not a map key, is no key at all: each
// builds, on the lowering check and on the HelmRelease check alike.
func TestReservedMetadataKeys_HelmValuesSelectorsAndValues(t *testing.T) {
	const key = "platform.example/pool"
	values := func() map[string]any {
		return map[string]any{
			"nodeSelector": map[string]any{key: "gpu"},
			"affinity": map[string]any{"podAntiAffinity": map[string]any{
				"requiredDuringSchedulingIgnoredDuringExecution": []any{map[string]any{
					"topologyKey":   "kubernetes.io/hostname",
					"labelSelector": map[string]any{"matchLabels": map[string]any{key: "web"}},
				}},
			}},
			"selectedBy": key,
		}
	}
	for name, comp := range map[string]oam.Component{
		"helm inline":             helmComponentWith(map[string]any{"values": values()}),
		"helm configMap":          helmComponentWith(map[string]any{"values": values(), "valuesMode": "configMap"}),
		"helm secretValues":       helmComponentWith(map[string]any{"values": map[string]any{"replicaCount": 2}, "secretValues": values()}),
		"helmrelease":             helmReleaseComponentWith(values()),
		"passthrough HelmRelease": passthroughHelmReleaseWith(values()),
	} {
		t.Run(name, func(t *testing.T) {
			if err := generateHelmValues(t, comp); err != nil {
				t.Errorf("selectors and a value refused: %v", err)
			}
		})
	}
}
