package components_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// nullMapSeeds are what a map's document needs beside the fixture of its kind,
// by a substring of the map's path: without them it is refused with no null in
// it, and the case would tell nothing.
var nullMapSeeds = []struct {
	kind, under, at string
	value           any
}{
	{"horizontalpodautoscaler", "external/", "metrics[]/type", "External"},
	{"horizontalpodautoscaler", "external/", "metrics[]/external/metric/name", "queue"},
	{"horizontalpodautoscaler", "external/", "metrics[]/external/target/type", "Value"},
	{"horizontalpodautoscaler", "external/", "metrics[]/external/target/value", "1"},
	{"horizontalpodautoscaler", "object/", "metrics[]/type", "Object"},
	{"horizontalpodautoscaler", "object/", "metrics[]/object/describedObject/kind", "Service"},
	{"horizontalpodautoscaler", "object/", "metrics[]/object/describedObject/name", "web"},
	{"horizontalpodautoscaler", "object/", "metrics[]/object/metric/name", "requests"},
	{"horizontalpodautoscaler", "object/", "metrics[]/object/target/type", "Value"},
	{"horizontalpodautoscaler", "object/", "metrics[]/object/target/value", "1"},
	{"horizontalpodautoscaler", "pods/", "metrics[]/type", "Pods"},
	{"horizontalpodautoscaler", "pods/", "metrics[]/pods/metric/name", "requests"},
	{"horizontalpodautoscaler", "pods/", "metrics[]/pods/target/type", "AverageValue"},
	{"horizontalpodautoscaler", "pods/", "metrics[]/pods/target/averageValue", "1"},
	{"persistentvolume", "csi/", "csi/driver", "csi.example.com"},
	{"persistentvolume", "csi/", "csi/volumeHandle", "volume-1"},
	{"persistentvolume", "flexVolume/", "flexVolume/driver", "example.com/driver"},
	{"endpointslice", "endpoints[]", "endpoints[]/addresses", []any{"10.0.0.1"}},
	{"limitrange", "limits[]", "limits[]/type", "Container"},
	{"mutatingadmissionpolicybinding", "paramRef/selector", "paramRef/selector/matchExpressions", []any{map[string]any{"key": "tier", "operator": "Exists"}}},
	{"validatingadmissionpolicybinding", "paramRef/selector", "paramRef/selector/matchExpressions", []any{map[string]any{"key": "tier", "operator": "Exists"}}},
	// The fixture of a binding names its parameter; a selector stands instead.
	{"mutatingadmissionpolicybinding", "paramRef/selector", "paramRef/name", nil},
	{"validatingadmissionpolicybinding", "paramRef/selector", "paramRef/name", nil},
	{"persistentvolumeclaim", "selector", "selector/matchExpressions", []any{map[string]any{"key": "tier", "operator": "Exists"}}},
	{"persistentvolumeclaim", "selector", "size", "1Gi"},
	// A chart template stands instead of the fixture's chartRef.
	{"helmrelease", "chart/metadata", "chartRef", nil},
	{"helmrelease", "chart/metadata", "chart/spec/chart", "podinfo"},
	{"helmrelease", "chart/metadata", "chart/spec/sourceRef", map[string]any{"kind": "HelmRepository", "name": "podinfo"}},
	{"imageupdateautomation", "git/", "git/commit/author/email", "bot@example.com"},
	{"volumeattributesclass", "parameters", "driverName", "csi.example.com"},
	// A selector is allowed with CiliumPodIPPool, not with the fixture's PodCIDR.
	{"cilium-bgpadvertisement", "selector", "advertisements[]/advertisementType", "CiliumPodIPPool"},
	{"cilium-nodeconfig", "defaults", "nodeSelector", map[string]any{}},
	{"cilium-nodeconfig", "nodeSelector", "defaults", map[string]any{}},
	{"garage-bucket", "websiteExposure/", "website/enabled", true},
	{"garage-bucket", "websiteExposure/gateway", "websiteExposure/gateway/parentRefs", []any{map[string]any{"name": "web"}}},
	{"metallb-ipaddresspool", "serviceAllocation", "addresses", []any{"192.0.2.0/24"}},
	{"metallb-l2advertisement", "preferredNodeSelectors", "preferredNodeSelectors[]/weight", 1},
	// A cluster-wide rule takes one selector: a nodeSelector's map stands
	// without the fixture's endpointSelector.
	{"cilium-clusterwidenetworkpolicy", "spec/nodeSelector", "spec/endpointSelector", nil},
	{"cilium-clusterwidenetworkpolicy", "specs[]/nodeSelector", "specs[]/endpointSelector", nil},
}

// podSpecAt is where the kinds that carry a pod spec write it.
var podSpecAt = map[string]string{
	"cnpg-pooler":           "template/spec/",
	"cronjob":               "jobTemplate/spec/template/spec/",
	"daemonset":             "template/spec/",
	"deployment":            "template/spec/",
	"job":                   "template/spec/",
	"pod":                   "",
	"podtemplate":           "template/spec/",
	"replicaset":            "template/spec/",
	"replicationcontroller": "template/spec/",
	"statefulset":           "template/spec/",
}

// podSpecSeeds are nullMapSeeds below a pod spec, the same for every kind of
// podSpecAt: the fields the API requires beside the map.
var podSpecSeeds = []struct {
	under, at string
	value     any
}{
	{"preferredDuringSchedulingIgnoredDuringExecution", "affinity/podAffinity/preferredDuringSchedulingIgnoredDuringExecution[]/podAffinityTerm/topologyKey", "kubernetes.io/hostname"},
	{"preferredDuringSchedulingIgnoredDuringExecution", "affinity/podAffinity/preferredDuringSchedulingIgnoredDuringExecution[]/weight", 1},
	{"preferredDuringSchedulingIgnoredDuringExecution", "affinity/podAntiAffinity/preferredDuringSchedulingIgnoredDuringExecution[]/podAffinityTerm/topologyKey", "kubernetes.io/hostname"},
	{"preferredDuringSchedulingIgnoredDuringExecution", "affinity/podAntiAffinity/preferredDuringSchedulingIgnoredDuringExecution[]/weight", 1},
	{"requiredDuringSchedulingIgnoredDuringExecution", "affinity/podAffinity/requiredDuringSchedulingIgnoredDuringExecution[]/topologyKey", "kubernetes.io/hostname"},
	{"requiredDuringSchedulingIgnoredDuringExecution", "affinity/podAntiAffinity/requiredDuringSchedulingIgnoredDuringExecution[]/topologyKey", "kubernetes.io/hostname"},
	{"topologySpreadConstraints", "topologySpreadConstraints[]/maxSkew", 1},
	{"topologySpreadConstraints", "topologySpreadConstraints[]/topologyKey", "kubernetes.io/hostname"},
	{"topologySpreadConstraints", "topologySpreadConstraints[]/whenUnsatisfiable", "DoNotSchedule"},
	{"volumes[]", "volumes[]/name", "data"},
	{"csi/", "volumes[]/csi/driver", "csi.example.com"},
	{"flexVolume/", "volumes[]/flexVolume/driver", "example.com/driver"},
	{"ephemeral/volumeClaimTemplate/metadata", "volumes[]/ephemeral/volumeClaimTemplate/spec/accessModes", []any{"ReadWriteOnce"}},
	{"ephemeral/volumeClaimTemplate/metadata", "volumes[]/ephemeral/volumeClaimTemplate/spec/resources/requests/storage", "1Gi"},
	{"clusterTrustBundle", "volumes[]/projected/sources[]/clusterTrustBundle/name", "bundle"},
	{"clusterTrustBundle", "volumes[]/projected/sources[]/clusterTrustBundle/path", "ca.pem"},
	{"podCertificate", "volumes[]/projected/sources[]/podCertificate/signerName", "example.com/signer"},
	{"podCertificate", "volumes[]/projected/sources[]/podCertificate/keyType", "ED25519"},
	{"podCertificate", "volumes[]/projected/sources[]/podCertificate/credentialBundlePath", "cert.pem"},
}

// nullMapSiblings are the maps a kind refuses empty, with the one entry each
// keeps beside the null.
var nullMapSiblings = map[string]map[string]string{
	"service selector":                 {"app": "web"},
	"volumeattributesclass parameters": {"iops": "100"},
}

// nullMapDocument is the properties of kind with value at the map path.
func nullMapDocument(kind, path string, value map[string]any) map[string]any {
	props := enumBase(kind)
	for _, seed := range nullMapSeeds {
		if seed.kind == kind && strings.Contains(path, seed.under) {
			setAtPath(props, strings.Split(seed.at, "/"), seed.value)
		}
	}
	if spec, ok := podSpecAt[kind]; ok && strings.HasPrefix(path, spec) {
		for _, seed := range podSpecSeeds {
			if strings.Contains(path, seed.under) {
				setAtPath(props, strings.Split(spec+seed.at, "/"), seed.value)
			}
		}
	}
	value = maps.Clone(value)
	for key, entry := range nullMapSiblings[kind+" "+path] {
		value[key] = entry
	}
	setAtPath(props, strings.Split(path, "/"), value)
	return props
}

// typedMapPaths appends the path of every map at or below node that declares a
// value schema, "/" between keys and "[]" after the key of a list.
func typedMapPaths(path []string, node oam.PropertySchema, out *[]string) {
	if node.AdditionalPropertiesSchema != nil {
		*out = append(*out, strings.Join(path, "/"))
	}
	for _, key := range slices.Sorted(maps.Keys(node.Properties)) {
		typedMapPaths(append(slices.Clone(path), key), node.Properties[key], out)
	}
	if node.Items != nil {
		listPath := slices.Clone(path)
		listPath[len(listPath)-1] += "[]"
		typedMapPaths(listPath, *node.Items, out)
	}
}

func schemaMapPaths(schema map[string]oam.PropertySchema) []string {
	var out []string
	for _, key := range slices.Sorted(maps.Keys(schema)) {
		typedMapPaths([]string{key}, schema[key], &out)
	}
	return out
}

// nullMapModules are the modules of the API types whose kinds
// TestFullDepth_NullMapEntries reads.
var nullMapModules = []string{
	"k8s.io/", "github.com/cilium/", "go.universe.tf/metallb/", "github.com/rajsinghtech/garage-operator/",
}

// TestFullDepth_NullMapEntries holds a null entry of a typed map to what the
// parser makes of it, on the component kinds that publish an API type of one of
// nullMapModules and on the configmap and pvc traits. The secret trait's one map
// needs a store class, which only a transform resolves:
// TestSecretTrait_StoreOverrides holds it. The schema check
// drops the entry, so a parser that refuses it would never see it, and one that
// writes it would lose it without a word. The objects of a component kind's map
// are compared; a trait's maps are held to refusals only.
func TestFullDepth_NullMapEntries(t *testing.T) {
	t.Parallel()
	null := map[string]any{"k": nil}
	compared := 0
	walked := map[string]bool{}

	handlers := registry.ComponentHandlers()
	for _, kind := range slices.Sorted(maps.Keys(enumKindTypes(t))) {
		provider, ok := handlers[kind].(oam.PropertySchemaProvider)
		pkg := enumKindTypes(t)[kind][0].PkgPath()
		if !ok || fullDepthOwnShape[kind] || !slices.ContainsFunc(nullMapModules, func(m string) bool { return strings.HasPrefix(pkg, m) }) {
			continue
		}
		parse := func(props map[string]any) ([]*client.Object, error) {
			config, err := handlers[kind].ToApplicationConfig(&oam.Component{Name: "web", Type: kind, Properties: props}, "data")
			if err != nil {
				return nil, err
			}
			return config.Generate(stack.NewApplication("web", "data", config))
		}
		for _, path := range schemaMapPaths(provider.PropertySchema()) {
			compared++
			for _, module := range nullMapModules {
				walked[module] = walked[module] || strings.HasPrefix(pkg, module)
			}
			if checkErr, buildErr := buildDocument(kind, nullMapDocument(kind, path, map[string]any{})); checkErr != nil || buildErr != nil {
				t.Errorf("%s %s: the case does not build without the null: %v %v", kind, path, checkErr, buildErr)
				continue
			}
			parsed, err := parse(nullMapDocument(kind, path, null))
			checked, checkErr, buildErr := buildObjects(kind, nullMapDocument(kind, path, null))
			switch {
			case err != nil:
				if checkErr == nil && buildErr == nil {
					t.Errorf("%s %s: the parser refuses a null entry and the document builds: %v", kind, path, err)
				}
			case checkErr != nil || buildErr != nil:
				t.Errorf("%s %s: the parser takes a null entry and the document is refused: %v %v", kind, path, checkErr, buildErr)
			case !reflect.DeepEqual(parsed, checked):
				t.Errorf("%s %s: the schema check changes what a null entry builds", kind, path)
			}
		}
	}

	traits := registry.TraitHandlers()
	for _, name := range []string{"configmap", "pvc"} {
		handler := traits[name]
		apply := func(props map[string]any) error {
			return handler.Apply(&oam.Trait{Type: name, Properties: props}, stack.NewApplication("web", "data", nil), &stack.Bundle{})
		}
		for _, path := range schemaMapPaths(handler.(oam.PropertySchemaProvider).PropertySchema()) {
			compared++
			document := func(value map[string]any) map[string]any {
				props := map[string]any{"name": "data", "size": "1Gi"}
				setAtPath(props, []string{"selector", "matchExpressions"}, []any{map[string]any{"key": "tier", "operator": "Exists"}})
				setAtPath(props, strings.Split(path, "/"), maps.Clone(value))
				return props
			}
			if err := apply(document(map[string]any{})); err != nil {
				t.Errorf("trait %s %s: the case does not apply without the null: %v", name, path, err)
				continue
			}
			if err := apply(document(null)); err != nil {
				checked, checkErr := oam.ValidateTraitProperties(handler, document(null))
				if checkErr == nil && apply(checked) == nil {
					t.Errorf("trait %s %s: the parser refuses a null entry and the trait applies: %v", name, path, err)
				}
			}
		}
	}

	// A walk that finds no map passes every case above.
	if compared < 100 {
		t.Errorf("compared %d typed maps, want the maps of the pod specs and more", compared)
	}
	for _, module := range nullMapModules {
		if !walked[module] {
			t.Errorf("no typed map of a kind of %s was compared", module)
		}
	}
}
