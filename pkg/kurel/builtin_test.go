package kurel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/layout"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

func TestNewBuiltinTransformer_Registered(t *testing.T) {
	transformer := NewBuiltinTransformer()
	if transformer == nil {
		t.Fatal("expected non-nil transformer")
	}
}

// TestBuiltinComponentHandlers_AcceptedByParser closes the gap that let the
// "deployment" type ship registered-but-unusable (go-kure/launcher#343):
// registering a handler in builtinComponentHandlers() does NOT admit its type
// name through the parser. oam.Parse* validates c.Type against pkg/oam's own
// validComponentTypes allowlist, and rejects the document before any handler is
// consulted; the transformer's LowerableTypes() does not widen it either,
// because a terminal handler-backed type is not a lowerable one. Every other
// test in this file calls the handler directly and so cannot see it.
//
// This drives the same entry point build.go does (build.go:134), on the
// smallest document each type can appear in — properties are deliberately
// omitted, since Parse* performs identity validation only and property schemas
// are applied later, at emission.
func TestBuiltinComponentHandlers_AcceptedByParser(t *testing.T) {
	transformer := NewBuiltinTransformer()
	names := make([]string, 0, len(builtinComponentHandlers())+len(builtinComponentLoweringRules()))
	for name := range builtinComponentHandlers() {
		names = append(names, name)
	}
	// A type claimed by a component lowering rule (e.g. "worker") must be admitted
	// just the same: the parser sees the authored document, before any rule runs.
	for name := range builtinComponentLoweringRules() {
		names = append(names, name)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			doc := fmt.Sprintf(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: parity
spec:
  components:
    - name: c1
      type: %s
`, name)
			_, err := oam.ParseWithExtraTypes([]byte(doc), nil, transformer.LowerableTypes())
			if loweringOnlyTypes[name] {
				// A lowering target no document authors: the parser refuses it
				// on purpose (go-kure/launcher#1629).
				if err == nil {
					t.Errorf("component type %q is lowering-only, but the parser admits it", name)
				}
				return
			}
			if err != nil {
				t.Errorf("component type %q is registered as a built-in handler but the parser rejects it: %v", name, err)
			}
		})
	}
}

// TestBuiltinComponentHandlers_RegisteredTypes pins the set of component type
// strings the CLI accepts, split by the registry that claims each: a terminal
// handler, or a component-position lowering rule. The schema-parity and
// description tests below iterate these maps, so they say nothing about which
// entries they contain: a type dropped from both leaves them iterating one fewer
// entry and still green, while every document using that type stops building.
// Each name is also the user-facing contract published in the component docs, so
// a rename is a document-format change, not an internal one — moving a type from
// one registry to the other (worker and webservice, go-kure/launcher#280; oci,
// go-kure/launcher#784) is not.
func TestBuiltinComponentHandlers_RegisteredTypes(t *testing.T) {
	// One type to a line, in the order sort.Strings gives; a new type goes at
	// its position (TestKindLists_InOrder).
	wantHandlers := []string{
		"alertmanager",
		"apiservice",
		"artifactgenerator",
		"backendtlspolicy",
		"bucket",
		"certificate",
		"cilium-bgpadvertisement",
		"cilium-bgpclusterconfig",
		"cilium-bgpnodeconfigoverride",
		"cilium-bgppeerconfig",
		"cilium-cidrgroup",
		"cilium-clusterwidenetworkpolicy",
		"cilium-egressgatewaypolicy",
		"cilium-loadbalancerippool",
		"cilium-localredirectpolicy",
		"cilium-networkpolicy",
		"cilium-nodeconfig",
		"clusterexternalsecret",
		"clusterissuer",
		"clusterrole",
		"clusterrolebinding",
		"clustersecretstore",
		"cnpg-backup",
		"cnpg-cluster",
		"cnpg-clusterimagecatalog",
		"cnpg-database",
		"cnpg-databaserole",
		"cnpg-imagecatalog",
		"cnpg-objectstore",
		"cnpg-pooler",
		"cnpg-publication",
		"cnpg-scheduledbackup",
		"cnpg-subscription",
		"configmap",
		"crd",
		"cronjob",
		"csidriver",
		"daemonset",
		"deployment",
		"endpointslice",
		"externalsecret",
		"fluxcd-alert",
		"fluxcd-kustomization",
		"fluxcd-provider",
		"fluxcd-receiver",
		"garage-bucket",
		"garage-key",
		"gateway",
		"gatewayclass",
		"gitrepository",
		"grpcroute",
		"helmchart",
		"helmrelease",
		"helmrepository",
		"helmtemplate",
		"horizontalpodautoscaler",
		"httproute",
		"imagepolicy",
		"imagerepository",
		"imageupdateautomation",
		"ingress",
		"ingressclass",
		"issuer",
		"job",
		"limitrange",
		"listenerset",
		"manifests",
		"mariadb",
		"mariadb-backup",
		"mariadb-physicalbackup",
		"mariadb-restore",
		"mariadb-sqljob",
		"metallb-bfdprofile",
		"metallb-bgpadvertisement",
		"metallb-bgppeer",
		"metallb-community",
		"metallb-ipaddresspool",
		"metallb-l2advertisement",
		"mutatingadmissionpolicy",
		"mutatingadmissionpolicybinding",
		"mutatingwebhookconfiguration",
		"namespace",
		"networkpolicy",
		"ocirepository",
		"passthrough",
		"persistentvolume",
		"persistentvolumeclaim",
		"pod",
		"poddisruptionbudget",
		"podmonitor",
		"podtemplate",
		"priorityclass",
		"prometheus",
		"prometheus-probe",
		"prometheusrule",
		"referencegrant",
		"replicaset",
		"replicationcontroller",
		"replicationdestination",
		"replicationsource",
		"resourcequota",
		"resourcesetinputprovider",
		"role",
		"role-deployment",
		"rolebinding",
		"runtimeclass",
		"secret",
		"secretstore",
		"service",
		"serviceaccount",
		"servicecidr",
		"servicemonitor",
		"statefulset",
		"storageclass",
		"tcproute",
		"thanosruler",
		"tlsroute",
		"udproute",
		"validatingadmissionpolicy",
		"validatingadmissionpolicybinding",
		"validatingwebhookconfiguration",
		"vl-agent",
		"vl-cluster",
		"vl-distributed",
		"vl-single",
		"vm-agent",
		"vm-alert",
		"vm-alertmanager",
		"vm-alertmanager-config",
		"vm-anomaly",
		"vm-auth",
		"vm-cluster",
		"vm-distributed",
		"vm-estimator",
		"vm-single",
		"volumeattributesclass",
		"vt-agent",
		"vt-cluster",
		"vt-single",
	}
	sort.Strings(wantHandlers)
	wantRules := []string{
		"hardened-cronjob", "hardened-daemonset", "hardened-deployment", "hardened-job", "hardened-statefulset",
		"helm", "oci", "postgresql", "tls-certificate", "webservice", "worker",
	}

	got := make([]string, 0, len(builtinComponentHandlers()))
	for name, h := range builtinComponentHandlers() {
		got = append(got, name)
		if !h.CanHandle(name) {
			t.Errorf("handler registered under %q does not report CanHandle(%q)", name, name)
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(wantHandlers, ",") {
		t.Errorf("builtinComponentHandlers() registers %v, want %v", got, wantHandlers)
	}

	got = got[:0]
	for name, r := range builtinComponentLoweringRules() {
		got = append(got, name)
		if r.ComponentType() != name {
			t.Errorf("lowering rule registered under %q claims ComponentType() %q", name, r.ComponentType())
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(wantRules, ",") {
		t.Errorf("builtinComponentLoweringRules() registers %v, want %v", got, wantRules)
	}
}

// TestNewBuiltinTransformer_PublishesWorkerSchemaUnchanged pins the schema
// HandlerSchemas publishes for "worker" byte for byte against the one the former
// WorkerHandler published, captured before worker became a lowering rule
// (pkg/oam/builtin/components/testdata/worker-property-schema.json). The
// components package pins the rule's own PropertySchema against the same file;
// this pins what a consumer of the transformer actually reads.
func TestNewBuiltinTransformer_PublishesWorkerSchemaUnchanged(t *testing.T) {
	want, err := os.ReadFile("../oam/builtin/components/testdata/worker-property-schema.json")
	if err != nil {
		t.Fatalf("reading the captured schema: %v", err)
	}
	published, ok := NewBuiltinTransformer().HandlerSchemas().Components["worker"]
	if !ok {
		t.Fatal("HandlerSchemas() publishes no schema for worker")
	}
	got, err := json.MarshalIndent(published, "", "  ")
	if err != nil {
		t.Fatalf("encoding the schema: %v", err)
	}
	if !bytes.Equal(append(got, '\n'), want) {
		t.Error("the schema published for worker differs from the one the former handler published")
	}
}

// TestNewBuiltinTransformer_PublishesPostgresqlSchemaUnchanged is
// TestNewBuiltinTransformer_PublishesWorkerSchemaUnchanged for "postgresql",
// against the schema the former PostgresqlHandler published
// (pkg/oam/builtin/components/testdata/postgresql-property-schema.json).
func TestNewBuiltinTransformer_PublishesPostgresqlSchemaUnchanged(t *testing.T) {
	want, err := os.ReadFile("../oam/builtin/components/testdata/postgresql-property-schema.json")
	if err != nil {
		t.Fatalf("reading the captured schema: %v", err)
	}
	published, ok := NewBuiltinTransformer().HandlerSchemas().Components["postgresql"]
	if !ok {
		t.Fatal("HandlerSchemas() publishes no schema for postgresql")
	}
	got, err := json.MarshalIndent(published, "", "  ")
	if err != nil {
		t.Fatalf("encoding the schema: %v", err)
	}
	if !bytes.Equal(append(got, '\n'), want) {
		t.Error("the schema published for postgresql differs from the one the former handler published")
	}
}

// TestNewBuiltinTransformer_PublishesPolicySchemas: every built-in policy handler's
// schema is discoverable through HandlerSchemas().Policies, the same place a caller
// finds component and trait schemas, and equals what the handler itself declares.
func TestNewBuiltinTransformer_PublishesPolicySchemas(t *testing.T) {
	published := NewBuiltinTransformer().HandlerSchemas().Policies
	for name, h := range builtinPolicyHandlers() {
		got, ok := published[name]
		if !ok {
			t.Errorf("HandlerSchemas() publishes no schema for policy %q", name)
			continue
		}
		want := h.(oam.PropertySchemaProvider).PropertySchema()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("HandlerSchemas().Policies[%q] differs from the handler's PropertySchema()", name)
		}
	}
	if len(published) != len(builtinPolicyHandlers()) {
		t.Errorf("HandlerSchemas().Policies has %d entries, want %d", len(published), len(builtinPolicyHandlers()))
	}
}

// TestNewBuiltinTransformer_HandlerSchemaParity asserts that every registered
// built-in component, trait and policy handler exposes a PropertySchema (via the optional
// oam.PropertySchemaProvider interface). It iterates the registration maps
// directly — the same source NewBuiltinTransformer registers from — so a handler
// added without a schema is caught by the type assertion below rather than being
// silently dropped by HandlerSchemas(). This is the launcher-side guard for the
// downstream parity gate. Also covers builtinTraitLoweringRules() (e.g. "expose")
// and builtinComponentLoweringRules() (e.g. "worker"), which are lowering rules
// rather than dispatchable handlers — HandlerSchemas() folds each into the same
// Traits/Components map as the handlers (transform.go), so this test does too, or
// a rule-only type's schema regression would go undetected.
func TestNewBuiltinTransformer_HandlerSchemaParity(t *testing.T) {
	for name, h := range builtinComponentHandlers() {
		assertExposesSchema(t, "component", name, h)
	}
	for name, h := range builtinTraitHandlers() {
		assertExposesSchema(t, "trait", name, h)
	}
	for name, r := range builtinTraitLoweringRules() {
		assertExposesSchema(t, "trait", name, r)
	}
	for name, r := range builtinComponentLoweringRules() {
		assertExposesSchema(t, "component", name, r)
	}
	for name, h := range builtinPolicyHandlers() {
		assertExposesSchema(t, "policy", name, h)
	}
}

// assertExposesSchema fails if h does not implement oam.PropertySchemaProvider or
// returns a nil schema map. An empty (non-nil) map is allowed — e.g.
// prune-protection accepts no user-facing properties.
func assertExposesSchema(t *testing.T, kind, name string, h any) {
	t.Helper()
	p, ok := h.(oam.PropertySchemaProvider)
	if !ok {
		t.Errorf("%s handler %q does not implement oam.PropertySchemaProvider", kind, name)
		return
	}
	if p.PropertySchema() == nil {
		t.Errorf("%s handler %q returns a nil PropertySchema map", kind, name)
	}
}

// TestBuiltinHandlerSchemaDescriptions asserts that every built-in handler's
// PropertySchema carries a non-empty Description on every node at every depth —
// each top-level property, each nested Properties field, and each array Items
// schema, recursively. The downstream runtime renders these in its Handler API
// Reference; a blank description shows as an empty table row, including on the
// deepest nested tables. It iterates the same registration maps as the parity test
// above so it covers exactly the set the downstream runtime renders.
func TestBuiltinHandlerSchemaDescriptions(t *testing.T) {
	for name, h := range builtinComponentHandlers() {
		assertSchemaDescribed(t, "component", name, h)
	}
	for name, h := range builtinTraitHandlers() {
		assertSchemaDescribed(t, "trait", name, h)
	}
	for name, r := range builtinTraitLoweringRules() {
		assertSchemaDescribed(t, "trait", name, r)
	}
	for name, r := range builtinComponentLoweringRules() {
		assertSchemaDescribed(t, "component", name, r)
	}
	for name, h := range builtinPolicyHandlers() {
		assertSchemaDescribed(t, "policy", name, h)
	}
}

// assertSchemaDescribed walks a handler's top-level PropertySchema entries. A
// handler that exposes no properties (e.g. prune-protection's empty map) has
// nothing to walk and passes.
func assertSchemaDescribed(t *testing.T, kind, name string, h any) {
	t.Helper()
	p, ok := h.(oam.PropertySchemaProvider)
	if !ok {
		return // TestNewBuiltinTransformer_HandlerSchemaParity already flags this.
	}
	schema := p.PropertySchema()
	for _, k := range sortedSchemaKeys(schema) {
		assertDescribed(t, fmt.Sprintf("%s %s.%s", kind, name, k), schema[k])
	}
}

// assertDescribed fails if node — or any nested Properties value or Items schema,
// recursively — has a blank (or whitespace-only) Description. Keys are sorted so
// failure output is deterministic.
func assertDescribed(t *testing.T, path string, node oam.PropertySchema) {
	t.Helper()
	if strings.TrimSpace(node.Description) == "" {
		t.Errorf("%s: PropertySchema node has empty Description", path)
	}
	// What a caller does with an unset field or a cross-namespace reference is the caller's to say.
	for _, claim := range []string{"backfill", "holds it to the application", "holds either to the application"} {
		if strings.Contains(node.Description, claim) {
			t.Errorf("%s: description states what a caller does: %q", path, claim)
		}
	}
	for _, k := range sortedSchemaKeys(node.Properties) {
		assertDescribed(t, path+"."+k, node.Properties[k])
	}
	if node.Items != nil {
		assertDescribed(t, path+"[]", *node.Items)
	}
}

func sortedSchemaKeys(m map[string]oam.PropertySchema) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestBuiltinHandlerSchemaEnumMembersHoldNoNull asserts that no built-in handler
// declares an Enum member holding a null, at any depth. It iterates the same four
// registration maps as the description test above, so it covers exactly the schemas
// that ship.
//
// This is the static half of the rule validatePropertyValue enforces at runtime
// ("schema declares Enum member N holding a null, which no validated value can
// match"). The runtime guard only fires when a document actually validates against the
// property carrying the Enum, so a defective member on a rarely-exercised nested field
// can ship unnoticed; this test reads every schema instead of waiting for a value to
// reach one.
//
// Why the rule: Enum members are compared against a value validatePropertyValue has
// already normalized (explicit nulls stripped, typed collections copied), while the
// declared members are not, so a member holding a null where the strip reaches can
// never match.
//
// The walk is pkg/oam's own CheckEnumMembersHoldNoNull, which reads every member
// through the validator's containsNullValue rather than a copy of it here
// (go-kure/launcher#464). It is deliberately STRICTER than the runtime arm: it does
// not read the schema around a member, so it also flags a null the runtime admits
// because normalization leaves it in place — under an AdditionalProperties key, inside
// an element of an array with no Items, below a schema with no Type
// (go-kure/launcher#481). No built-in schema declares a member holding a null
// anywhere, so the stricter reading costs nothing today; a built-in that needs one
// would have to stop using the stricter check here.
//
// Keyed per MEMBER, not per schema type, because that is what the validator does: an
// Enum declared on an array- or object-typed node is legal and keeps matching, as long
// as no member holds a null. This test previously asserted the per-type rule and said
// validatePropertyValue rejected it at runtime. It does not — see the Enum arm in
// pkg/oam/property_validate.go and the matching paragraph in site/content/api-reference/oam/schemas-and-contract.md, which
// record why the rule was narrowed — so that assertion would eventually have failed a
// legal schema for a reason that was not true.
func TestBuiltinHandlerSchemaEnumMembersHoldNoNull(t *testing.T) {
	for name, h := range builtinComponentHandlers() {
		assertSchemaEnumMembersNonNull(t, "component", name, h)
	}
	for name, h := range builtinTraitHandlers() {
		assertSchemaEnumMembersNonNull(t, "trait", name, h)
	}
	for name, r := range builtinTraitLoweringRules() {
		assertSchemaEnumMembersNonNull(t, "trait", name, r)
	}
	for name, r := range builtinComponentLoweringRules() {
		assertSchemaEnumMembersNonNull(t, "component", name, r)
	}
	for name, h := range builtinPolicyHandlers() {
		assertSchemaEnumMembersNonNull(t, "policy", name, h)
	}
}

// assertSchemaEnumMembersNonNull checks each of a handler's top-level PropertySchema
// entries with oam.CheckEnumMembersHoldNoNull, which walks its nested Properties and
// Items itself, mirroring assertSchemaDescribed.
func assertSchemaEnumMembersNonNull(t *testing.T, kind, name string, h any) {
	t.Helper()
	p, ok := h.(oam.PropertySchemaProvider)
	if !ok {
		return // TestNewBuiltinTransformer_HandlerSchemaParity already flags this.
	}
	schema := p.PropertySchema()
	for _, k := range sortedSchemaKeys(schema) {
		if err := oam.CheckEnumMembersHoldNoNull(schema[k]); err != nil {
			t.Errorf("%s %s.%s: no built-in schema may hold a null in an Enum member, even where validatePropertyValue would admit it: %v", kind, name, k, err)
		}
	}
}

// TestBuiltinHandlerSchemaEveryNodeDeclaresItsType asserts that every node of every
// built-in handler schema states its type exactly one way: a single Type, or a
// Types union (go-kure/launcher#383). An untyped node skips property validation's
// type check entirely, which is how the int-or-string and quantity leaves used to
// publish themselves before the union existed; a node declaring both is a schema
// error validatePropertyValue reports only once a value reaches it. Reading every
// schema catches either without waiting for a document to exercise the leaf.
func TestBuiltinHandlerSchemaEveryNodeDeclaresItsType(t *testing.T) {
	for name, h := range builtinComponentHandlers() {
		assertSchemaNodesTyped(t, "component", name, h)
	}
	for name, h := range builtinTraitHandlers() {
		assertSchemaNodesTyped(t, "trait", name, h)
	}
	for name, r := range builtinTraitLoweringRules() {
		assertSchemaNodesTyped(t, "trait", name, r)
	}
	for name, r := range builtinComponentLoweringRules() {
		assertSchemaNodesTyped(t, "component", name, r)
	}
	for name, h := range builtinPolicyHandlers() {
		assertSchemaNodesTyped(t, "policy", name, h)
	}
}

func assertSchemaNodesTyped(t *testing.T, kind, name string, h any) {
	t.Helper()
	p, ok := h.(oam.PropertySchemaProvider)
	if !ok {
		return // TestNewBuiltinTransformer_HandlerSchemaParity already flags this.
	}
	schema := p.PropertySchema()
	for _, k := range sortedSchemaKeys(schema) {
		assertSchemaNodeTyped(t, fmt.Sprintf("%s %s.%s", kind, name, k), schema[k])
	}
}

func assertSchemaNodeTyped(t *testing.T, path string, node oam.PropertySchema) {
	t.Helper()
	switch {
	case node.Type == "" && len(node.Types) == 0:
		t.Errorf("%s: declares neither Type nor Types, so property validation checks no type at all", path)
	case node.Type != "" && len(node.Types) > 0:
		t.Errorf("%s: declares both Type %q and Types %v", path, node.Type, node.Types)
	}
	for _, k := range sortedSchemaKeys(node.Properties) {
		assertSchemaNodeTyped(t, path+"."+k, node.Properties[k])
	}
	if node.Items != nil {
		assertSchemaNodeTyped(t, path+"[]", *node.Items)
	}
}

// augmenterOnlyStub implements layout.LayoutAugmenter but not
// oam.LayoutAugmentationCoverage — the fail-closed proof for every augmenter
// this repo doesn't yet know the coverage of.
type augmenterOnlyStub struct{}

func (augmenterOnlyStub) Generate(*stack.Application) ([]*client.Object, error) { return nil, nil }

func (augmenterOnlyStub) AugmentLayout(*layout.ManifestLayout) error { return nil }

// augmenterCoverageFalseStub implements both layout.LayoutAugmenter and
// oam.LayoutAugmentationCoverage, but the latter reports false — a sibling
// case to augmenterOnlyStub that must also be rejected.
type augmenterCoverageFalseStub struct{ augmenterOnlyStub }

func (augmenterCoverageFalseStub) GenerateCoversAugmentLayout() bool { return false }

// TestRejectLayoutAugmenters_FailsClosedForUnknownAugmenter calls
// rejectLayoutAugmenters directly on hand-built stack.Node/stack.Bundle
// fixtures. No built-in component needs the guard today, so these stubs are
// what pins its fail-closed default for any future LayoutAugmenter it doesn't
// yet know the coverage of, and the error text an author would then see.
func TestRejectLayoutAugmenters_FailsClosedForUnknownAugmenter(t *testing.T) {
	t.Run("NoCoverageInterface", func(t *testing.T) {
		node := &stack.Node{
			Bundle: &stack.Bundle{
				Applications: []*stack.Application{
					{Name: "app-no-coverage", Config: augmenterOnlyStub{}},
				},
			},
		}
		err := rejectLayoutAugmenters(node)
		if err == nil {
			t.Fatal("expected rejection for a LayoutAugmenter that does not implement LayoutAugmentationCoverage")
		}
		if !strings.Contains(err.Error(), `"app-no-coverage"`) || !strings.Contains(err.Error(), "layout") {
			t.Errorf("error should name the component and explain the layout gap, got: %v", err)
		}
	})

	t.Run("CoverageReturnsFalse", func(t *testing.T) {
		node := &stack.Node{
			Bundle: &stack.Bundle{
				Applications: []*stack.Application{
					{Name: "app-coverage-false", Config: augmenterCoverageFalseStub{}},
				},
			},
		}
		if err := rejectLayoutAugmenters(node); err == nil {
			t.Fatal("expected rejection for a LayoutAugmenter whose GenerateCoversAugmentLayout returns false")
		}
	})
}
