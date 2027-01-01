package components

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	schedulingv1alpha3 "k8s.io/api/scheduling/v1alpha3"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// apiAccepted lists, by type, the candidates that are no row of apiRequired,
// each with why the API server's answer does not require it.
var apiAccepted = map[reflect.Type]map[string]string{
	reflect.TypeFor[batchv1.PodFailurePolicy]():                         {"rules": "a policy without a rule is accepted"},
	reflect.TypeFor[corev1.EvictionResponder]():                         {"name": behindGate, "priority": behindGate},
	reflect.TypeFor[corev1.HTTPHeader]():                                {"value": "only the header's name is checked"},
	reflect.TypeFor[corev1.ISCSIPersistentVolumeSource]():               {"lun": "0 is a valid LUN"},
	reflect.TypeFor[corev1.ISCSIVolumeSource]():                         {"lun": "0 is a valid LUN"},
	reflect.TypeFor[corev1.PreferredSchedulingTerm]():                   {"preference": "an empty term is accepted"},
	reflect.TypeFor[corev1.ScaleIOPersistentVolumeSource]():             {"secretRef": notRead},
	reflect.TypeFor[corev1.ScaleIOVolumeSource]():                       {"secretRef": notRead},
	reflect.TypeFor[corev1.SleepAction]():                               {"seconds": "0 is a valid sleep"},
	reflect.TypeFor[corev1.Sysctl]():                                    {"value": "an empty value is accepted"},
	reflect.TypeFor[discoveryv1.ForZone]():                              {"name": notRead},
	reflect.TypeFor[schedulingv1alpha3.TopologyConstraint]():            {"key": behindGate},
	reflect.TypeFor[schedulingv1alpha3.WorkloadPodGroupResourceClaim](): {"name": behindGate},
	reflect.TypeFor[storagev1.TokenRequest]():                           {"audience": "an empty audience is the API server's own"},
}

const (
	behindGate = "its parent is behind a feature gate that is off by default"
	notRead    = "the server accepts the object without it"
)

// apiMarkers returns, by Type.Field, the marker lines of the fields of the
// package at path.
func apiMarkers(t *testing.T, path string) map[string][]string {
	t.Helper()
	loaded, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedFiles}, path)
	if err != nil || len(loaded) != 1 || len(loaded[0].GoFiles) == 0 {
		t.Fatalf("load the source of %s: %v", path, err)
	}
	out := map[string][]string{}
	for _, name := range loaded[0].GoFiles {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return false
			}
			for _, field := range st.Fields.List {
				if field.Doc == nil {
					continue
				}
				for _, line := range field.Doc.List {
					marker := strings.TrimSpace(strings.TrimPrefix(line.Text, "//"))
					for _, id := range field.Names {
						if strings.HasPrefix(marker, "+") {
							key := spec.Name.Name + "." + id.Name
							out[key] = append(out[key], marker)
						}
					}
				}
			}
			return false
		})
	}
	return out
}

// declaredRequired says the declaration of a field calls it required: it is
// marked so, or it is written when unauthored and neither marked optional nor
// given a default.
func declaredRequired(tag string, markers []string) bool {
	has := func(prefixes ...string) bool {
		return slices.ContainsFunc(markers, func(m string) bool {
			return slices.ContainsFunc(prefixes, func(p string) bool { return m == p || strings.HasPrefix(m, p+"=") })
		})
	}
	if has("+required", "+k8s:required") {
		return true
	}
	_, options, _ := strings.Cut(tag, ",")
	return !strings.Contains(options, "omitempty") && !has("+optional", "+k8s:optional", "+default", "+k8s:default")
}

// apiCandidates returns, by type and sorted, the fields below a top-level
// property of the core kinds of apiDepthKinds that their declaration calls
// required.
func apiCandidates(t *testing.T) map[reflect.Type][]string {
	t.Helper()
	markers := map[string]map[string][]string{}
	out := map[reflect.Type][]string{}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(typ reflect.Type) {
		for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice || typ.Kind() == reflect.Map {
			typ = typ.Elem()
		}
		// An ObjectMeta publishes its two maps only, and a claim's status
		// nothing (apiSchema, apiFields).
		if typ.Kind() != reflect.Struct || seen[typ] || typ == reflect.TypeFor[metav1.ObjectMeta]() || typ == reflect.TypeFor[corev1.PersistentVolumeClaimStatus]() {
			return
		}
		seen[typ] = true
		eachJSONField(typ, func(owner reflect.Type, name string, f reflect.StructField) {
			if markers[owner.PkgPath()] == nil {
				markers[owner.PkgPath()] = apiMarkers(t, owner.PkgPath())
			}
			if declaredRequired(f.Tag.Get("json"), markers[owner.PkgPath()][owner.Name()+"."+f.Name]) && !slices.Contains(out[owner], name) {
				out[owner] = append(out[owner], name)
			}
			walk(f.Type)
		})
	}
	for _, kind := range slices.Sorted(maps.Keys(apiDepthKinds)) {
		if _, fromCRD := kindRequiredAPI[kind]; fromCRD {
			continue
		}
		// The network policy kinds' list is their CRD's too: kept by hand, and
		// held to the CRD by ciliumRuleRequiredMatchesCRD.
		if kind == "cilium-networkpolicy" || kind == "cilium-clusterwidenetworkpolicy" {
			continue
		}
		eachJSONField(apiDepthKinds[kind], func(_ reflect.Type, name string, f reflect.StructField) {
			if name != "metadata" && name != "status" {
				walk(f.Type)
			}
		})
	}
	for _, names := range out {
		slices.Sort(names)
	}
	return out
}

// TestAPIRequired_EveryCandidateIsClassified holds apiRequired and apiAccepted
// to the candidates, both ways: a candidate is in exactly one of them, and each
// row is a candidate. A bump of a module that adds such a field fails here until
// it is classified.
func TestAPIRequired_EveryCandidateIsClassified(t *testing.T) {
	t.Parallel()
	candidates := apiCandidates(t)
	count, required := 0, 0
	for _, typ := range slices.SortedFunc(maps.Keys(candidates), func(a, b reflect.Type) int {
		return strings.Compare(a.PkgPath()+a.Name(), b.PkgPath()+b.Name())
	}) {
		for _, name := range candidates[typ] {
			count++
			isRequired := slices.Contains(apiRequired[typ], name)
			_, isAccepted := apiAccepted[typ][name]
			if isRequired {
				required++
			}
			if isRequired == isAccepted {
				t.Errorf("%s.%s %s: in apiRequired %v, in apiAccepted %v; want exactly one", typ.PkgPath(), typ.Name(), name, isRequired, isAccepted)
			}
		}
	}
	for typ, names := range apiRequired {
		for _, name := range names {
			if !slices.Contains(candidates[typ], name) {
				t.Errorf("apiRequired lists %s.%s, which is no candidate", typ, name)
			}
		}
	}
	for typ, rows := range apiAccepted {
		for name := range rows {
			if !slices.Contains(candidates[typ], name) {
				t.Errorf("apiAccepted lists %s.%s, which is no candidate", typ, name)
			}
		}
	}
	// Vacuity guard: the walk reaches a field of a pod, of an ingress path and
	// of a type of another group.
	for typ, name := range map[reflect.Type]string{
		reflect.TypeFor[corev1.Container]():                "name",
		reflect.TypeFor[metav1.LabelSelectorRequirement](): "key",
	} {
		if !slices.Contains(candidates[typ], name) {
			t.Errorf("the walk does not hold %s of %s", name, typ)
		}
	}
	t.Logf("%d candidates, %d required", count, required)
}
