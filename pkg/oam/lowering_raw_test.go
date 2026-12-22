package oam

import (
	"bytes"
	"encoding/json"
	stderrors "errors"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/go-kure/launcher/pkg/errors"
)

// --- fixtures --------------------------------------------------------------

// testRawDoc is a whole-noun document kind of its own: its spec carries authored fields
// (image, hostname, database.version) that have no ApplicationSpec home at all, so a
// document of this shape cannot survive Parse/ParseWithExtraTypes and is reachable
// only from LowerRaws.
type testRawDoc struct {
	APIVersion string      `yaml:"apiVersion"`
	Kind       string      `yaml:"kind"`
	Metadata   Metadata    `yaml:"metadata"`
	Spec       testRawSpec `yaml:"spec"`
}

type testRawSpec struct {
	Image    string          `yaml:"image"`
	Hostname string          `yaml:"hostname,omitempty"`
	Database testRawDatabase `yaml:"database,omitempty"`
}

type testRawDatabase struct {
	Version string `yaml:"version,omitempty"`
}

// testRawRule implements RawDocumentLoweringRule and nothing else — it cannot also
// implement DocumentLoweringRule, since the two LowerDocument signatures differ.
type testRawRule struct {
	kind string
	// emit is how many documents LowerDocument emits; 0 means 1.
	emit int
	// nameBase overrides the base handed to NameAllocator.Name for every emitted
	// document; "" means the authored document's own name. Two rules sharing a
	// nameBase generate identical child names for different authored documents,
	// which is what the cross-document collision test needs.
	nameBase string
	// nameSuffixes overrides the per-document suffixes; nil means "1", "2", ...
	nameSuffixes []string
	// childKind is the kind stamped on every emitted document; "" means the
	// terminal kind. A non-terminal value no rule claims settles unlowered and is
	// caught by the post-fixpoint validation pass.
	childKind string
	// compType is the type of the single component each emitted document carries;
	// "" means "webservice".
	compType string
	// decodeErr / lowerErr make the corresponding method fail.
	decodeErr bool
	lowerErr  bool
	// decodes counts DecodeDocument calls when non-nil.
	decodes *int
}

func (r testRawRule) Kind() string { return r.kind }

func (r testRawRule) DecodeDocument(raw []byte) (any, error) {
	if r.decodes != nil {
		*r.decodes++
	}
	if r.decodeErr {
		return nil, errors.New("testRawRule: decode refused")
	}
	var doc testRawDoc
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func (r testRawRule) LowerDocument(doc any, lctx LoweringContext) (LoweringResult, error) {
	src, ok := doc.(*testRawDoc)
	if !ok {
		return LoweringResult{}, errors.Errorf("testRawRule: unexpected decode target %T", doc)
	}
	if r.lowerErr {
		return LoweringResult{}, errors.New("testRawRule: lowering refused")
	}

	n := r.emit
	if n == 0 {
		n = 1
	}
	base := r.nameBase
	if base == "" {
		base = src.Metadata.Name
	}
	kind := r.childKind
	if kind == "" {
		kind = terminalDocumentKind
	}
	compType := r.compType
	if compType == "" {
		compType = "webservice"
	}

	docs := make([]Application, 0, n)
	for i := range n {
		suffix := strconv.Itoa(i + 1)
		if i < len(r.nameSuffixes) {
			suffix = r.nameSuffixes[i]
		}
		name, err := lctx.Namer.Name(base, suffix, lctx.Origin)
		if err != nil {
			return LoweringResult{}, err
		}
		// Every authored field of that document kind lands in the emitted
		// component's properties — the whole point of the raw entry point.
		props := map[string]any{"image": src.Spec.Image}
		if src.Spec.Hostname != "" {
			props["hostname"] = src.Spec.Hostname
		}
		if src.Spec.Database.Version != "" {
			props["databaseVersion"] = src.Spec.Database.Version
		}
		docs = append(docs, Application{
			APIVersion: SupportedAPIVersion,
			Kind:       kind,
			Metadata:   Metadata{Name: name},
			Spec: ApplicationSpec{
				Components: []Component{{Name: "web", Type: compType, Properties: props}},
			},
		})
	}
	return LoweringResult{Documents: docs}, nil
}

// boomComponentRule fails at component position, in a round strictly after the raw
// documents were decoded and first lowered.
type boomComponentRule struct{}

func (boomComponentRule) ComponentType() string { return "boom" }

func (boomComponentRule) LowerComponent(comp *Component, lctx LoweringContext) (LoweringResult, error) {
	return LoweringResult{}, errors.New("boom")
}

// passThroughYAML carries comments and unusual indentation, so a re-serialization
// round-trip would visibly change it.
const passThroughYAML = `# authored by hand — keep me exactly as written
apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
    name: untouched
spec:
    components:
        - name: web    # trailing comment
          type: webservice
          properties:
              image: nginx
`

func rawWebApplication(name string) json.RawMessage {
	return json.RawMessage("apiVersion: " + SupportedAPIVersion + "\nkind: WebApplication\nmetadata:\n  name: " + name +
		"\nspec:\n  image: nginx:1.27\n  hostname: " + name + ".example.com\n  database:\n    version: \"16\"\n")
}

func rawOfKind(kind, name string) json.RawMessage {
	return json.RawMessage("apiVersion: " + SupportedAPIVersion + "\nkind: " + kind + "\nmetadata:\n  name: " + name +
		"\nspec:\n  image: nginx\n")
}

func rawWebApplicationNS(name, namespace string) json.RawMessage {
	return json.RawMessage("apiVersion: " + SupportedAPIVersion + "\nkind: WebApplication\nmetadata:\n  name: " + name +
		"\n  namespace: " + namespace + "\nspec:\n  image: nginx:1.27\n  hostname: " + name + ".example.com\n  database:\n    version: \"16\"\n")
}

// --- tests -----------------------------------------------------------------

// TestLowerRaws_PassThroughIsByteIdentical proves an input whose kind no raw rule
// claims is returned exactly as authored: never probed beyond the envelope, never
// decoded, never re-serialized. The splice-path variant of the same guarantee (a
// pass-through input sitting between two lowered ones) is
// TestLowerRaws_SlotSplicePreservesOrder.
func TestLowerRaws_PassThroughIsByteIdentical(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication"})

	in := []json.RawMessage{json.RawMessage(passThroughYAML)}
	out, err := tr.LowerRaws(in, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 output document, got %d", len(out))
	}
	if string(out[0]) != string(in[0]) {
		t.Fatalf("pass-through document was rewritten:\n--- want ---\n%s\n--- got ---\n%s", in[0], out[0])
	}
}

// TestLowerRaws_DifferentAPIVersion_PassesThrough is the round-3 Codex regression:
// an unrelated resource that happens to share a registered kind string ("WebApplication")
// but carries a foreign apiVersion must be preserved byte-for-byte, not claimed by a
// decoder that was never meant for it. Dispatch must key on (apiVersion, kind), not
// kind alone.
func TestLowerRaws_DifferentAPIVersion_PassesThrough(t *testing.T) {
	tr := NewTransformer(nil, nil)
	var decodes int
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication", decodes: &decodes})

	foreign := json.RawMessage("apiVersion: unrelated.example.com/v1\nkind: WebApplication\nmetadata:\n  name: not-ours\nspec:\n  whatever: true\n")
	out, err := tr.LowerRaws([]json.RawMessage{foreign}, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 output document, got %d", len(out))
	}
	if string(out[0]) != string(foreign) {
		t.Fatalf("foreign-apiVersion document was rewritten:\n--- want ---\n%s\n--- got ---\n%s", foreign, out[0])
	}
	if decodes != 0 {
		t.Fatalf("expected DecodeDocument to never be called for a foreign apiVersion, got %d call(s)", decodes)
	}
}

// TestLowerRaws_DecodeTargetFieldsSurvive proves the gap the in-transform path
// structurally cannot cross: authored fields with no ApplicationSpec home reach the
// rule's own decode target and land in the emitted components' properties.
func TestLowerRaws_DecodeTargetFieldsSurvive(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication"})

	out, err := tr.LowerRaws([]json.RawMessage{rawWebApplication("shop")}, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 output document, got %d", len(out))
	}

	var got Application
	if err := yaml.Unmarshal(out[0], &got); err != nil {
		t.Fatalf("output is not a decodable Application: %v\n%s", err, out[0])
	}
	if got.Kind != terminalDocumentKind {
		t.Errorf("output kind = %q, want %q", got.Kind, terminalDocumentKind)
	}
	if len(got.Spec.Components) != 1 {
		t.Fatalf("expected 1 component, got %d", len(got.Spec.Components))
	}
	props := got.Spec.Components[0].Properties
	for key, want := range map[string]string{
		"image":           "nginx:1.27",
		"hostname":        "shop.example.com",
		"databaseVersion": "16",
	} {
		if props[key] != want {
			t.Errorf("component property %q = %v, want %q", key, props[key], want)
		}
	}
}

// TestLowerRaws_CrossDocumentNameCollision proves D2 collision detection spans the
// whole call: two DIFFERENTLY named raw inputs whose rules independently generate the
// same child name fail, naming both origins. (Two inputs sharing one name+kind never
// reach the NameAllocator — they fail earlier, see
// TestLowerRaws_DuplicateOrigin_RejectsBeforeLowering.)
func TestLowerRaws_CrossDocumentNameCollision(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication", nameBase: "shared", nameSuffixes: []string{"db"}})

	_, err := tr.LowerRaws([]json.RawMessage{rawWebApplication("x"), rawWebApplication("y")}, TransformContext{})
	if err == nil {
		t.Fatal("expected a generated-name collision error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "shared-db") {
		t.Errorf("expected the error to name the colliding generated name %q, got: %v", "shared-db", msg)
	}
	if !strings.Contains(msg, `document "x"`) || !strings.Contains(msg, `document "y"`) {
		t.Fatalf("expected the error to name both colliding origins (x and y), got: %v", msg)
	}
}

// TestLowerRaws_PassThroughDocumentBlocksGeneratedNameCollision is the round-8
// Codex regression (review comment 3783340518): a pass-through terminal Application
// is never decoded and never joins the shared fixpoint, so before this fix its own
// identity never touched the shared NameAllocator at all. A claimed raw document's
// rule could then legitimately reserve the exact same (namespace, name) via
// lctx.Namer.Name — the collision API used correctly — and LowerRaws would return
// BOTH documents sharing one identity: a duplicate-Application output, not merely a
// missed diagnostic.
func TestLowerRaws_PassThroughDocumentBlocksGeneratedNameCollision(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication", nameBase: "shop", nameSuffixes: []string{"1"}})

	passThrough := json.RawMessage(`{"apiVersion":"` + SupportedAPIVersion + `","kind":"Application","metadata":{"name":"shop-1"},"spec":{"components":[{"name":"web","type":"webservice","properties":{"image":"nginx"}}]}}`)

	_, err := tr.LowerRaws([]json.RawMessage{passThrough, rawWebApplication("shop")}, TransformContext{})
	if err == nil {
		t.Fatal("expected a generated-name collision against the pass-through document's identity")
	}
	if !strings.Contains(err.Error(), "shop-1") {
		t.Errorf("expected the error to name the colliding identity %q, got: %v", "shop-1", err)
	}
}

// TestLowerRaws_PassThroughDifferentKindsSameNameNotCollision is the round-9 Codex
// regression (review comment 3783532124): NameAllocator.Reserve keys on
// (namespace, name) alone, with no kind component (see Reserve). The
// dcbc759 preReserved fix (for the finding above) originally registered EVERY
// pass-through document's identity regardless of kind, so two pass-through
// resources of different kinds sharing a namespace/name — e.g. an
// Application and a ClusterProfile both named "foo" — collided with each
// other in the reservation itself, even though they are distinct resource
// identities and lowering never produces a ClusterProfile. Restricting
// preReserved to the terminal kind (the only kind lowering ever generates)
// fixes this without reopening the original gap: a claimed raw document's
// rule still cannot reuse a pass-through Application's name.
func TestLowerRaws_PassThroughDifferentKindsSameNameNotCollision(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication"})

	in := []json.RawMessage{
		rawOfKind("Application", "foo"),
		rawOfKind("ClusterProfile", "foo"),
		rawWebApplication("shop"),
	}
	out, err := tr.LowerRaws(in, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws: unexpected collision between differently-kinded pass-through documents: %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("expected 3 output documents, got %d", len(out))
	}
}

// TestLowerRaws_DuplicateOrigin_RejectsBeforeLowering proves the duplicate-origin
// check short-circuits: two raw inputs sharing one authored name+kind are rejected
// before either rule's DecodeDocument runs, so the shared NameAllocator never has to
// distinguish two different documents that happen to share an Origin.
func TestLowerRaws_DuplicateOrigin_RejectsBeforeLowering(t *testing.T) {
	decodes := 0
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication", decodes: &decodes})

	_, err := tr.LowerRaws([]json.RawMessage{rawWebApplication("x"), rawWebApplication("x")}, TransformContext{})
	if err == nil {
		t.Fatal("expected a duplicate-authored-document error")
	}
	if !strings.Contains(err.Error(), "duplicate authored document") {
		t.Fatalf("expected a duplicate-authored-document error, got: %v", err)
	}
	if decodes != 0 {
		t.Fatalf("expected DecodeDocument never to run, got %d call(s)", decodes)
	}
}

// TestLowerRaws_SameNameDifferentNamespace_NotRejectedAsDuplicate is the round-4
// Codex regression (F6): the batch-level duplicate check must not reject two raw
// inputs that share a kind and name but were authored in DIFFERENT namespaces —
// those are distinct resources, not duplicates. This isolates the ONE gate this fix
// changes: whether the early rejection at the top of LowerRaws's loop fires. It does
// NOT prove the whole LowerRaws call succeeds end to end for namespace-disjoint
// inputs — NameAllocator's generated-name keyspace is still shared across the whole
// batch regardless of namespace (a separate, broader gap; see the reply to the
// review comment this finding maps to), so two rules that go on to generate the
// IDENTICAL final name string can still collide downstream even after this fix.
func TestLowerRaws_SameNameDifferentNamespace_NotRejectedAsDuplicate(t *testing.T) {
	decodes := 0
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication", decodes: &decodes})

	prod := json.RawMessage("apiVersion: " + SupportedAPIVersion + "\nkind: WebApplication\nmetadata:\n  name: shop\n  namespace: prod\nspec:\n  image: nginx:1.27\n")
	staging := json.RawMessage("apiVersion: " + SupportedAPIVersion + "\nkind: WebApplication\nmetadata:\n  name: shop\n  namespace: staging\nspec:\n  image: nginx:1.27\n")

	_, err := tr.LowerRaws([]json.RawMessage{prod, staging}, TransformContext{})
	if decodes != 2 {
		t.Fatalf("expected DecodeDocument to run for both namespace-disjoint inputs, got %d call(s) (err=%v)", decodes, err)
	}
	if err != nil && strings.Contains(err.Error(), "duplicate authored document") {
		t.Fatalf("namespace-disjoint inputs were rejected as duplicates: %v", err)
	}
}

// TestLowerRaws_NameAllocator_ScopedByNamespace is the round-6 Codex regression: the
// batch-level duplicate check above (F6) does not reject two namespace-disjoint raw
// inputs sharing a name and kind, but NameAllocator.Reserve was still keyed on the
// bare generated name, ignoring Origin.Namespace — so two rules that independently
// derive the SAME child name from the SAME authored name (the ordinary case: a
// deterministic "<name>-<suffix>" scheme, exactly what testRawRule uses with no
// nameBase override) would collide even though they lower to namespace-disjoint
// resources, same as two identically-named Kubernetes objects in different
// namespaces do not collide. This is exactly the gap
// TestLowerRaws_SameNameDifferentNamespace_NotRejectedAsDuplicate's own doc comment
// says it leaves unproven. Fixed by keying NameAllocator.taken on
// (Origin.Namespace, name).
func TestLowerRaws_NameAllocator_ScopedByNamespace(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication"})

	prod := rawWebApplicationNS("shop", "prod")
	staging := rawWebApplicationNS("shop", "staging")

	out, err := tr.LowerRaws([]json.RawMessage{prod, staging}, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws rejected namespace-disjoint documents whose rules generated the same child name: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("len(out) = %d, want 2", len(out))
	}
}

// TestLowerRaws_RejectsEmptyName is the round-6 Codex regression: LowerRaws claims a
// document (its kind is registered) without ever validating metadata.name, unlike the
// in-transform path (ParseWithExtraTypes -> validateWithExtraTypes,
// validate.go:105-107). An empty name propagates uncaught into Origin and into every
// rule-generated child name, surfacing far downstream as an opaque generated-name
// failure instead of a clear validation error here.
func TestLowerRaws_RejectsEmptyName(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication"})

	raw := json.RawMessage("apiVersion: " + SupportedAPIVersion + "\nkind: WebApplication\nmetadata:\n  name: \"\"\nspec:\n  image: nginx:1.27\n")
	_, err := tr.LowerRaws([]json.RawMessage{raw}, TransformContext{})
	if err == nil {
		t.Fatal("expected an error for an empty metadata.name")
	}
	if !strings.Contains(err.Error(), "metadata.name is required") {
		t.Fatalf("expected a metadata.name-is-required error, got: %v", err)
	}
}

// TestLowerRaws_RejectsInvalidDNS1123Name is the same round-6 regression, for a name
// that fails the DNS-1123 subdomain check the in-transform path enforces
// (validate.go:110-112) rather than an empty one.
func TestLowerRaws_RejectsInvalidDNS1123Name(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication"})

	raw := json.RawMessage("apiVersion: " + SupportedAPIVersion + "\nkind: WebApplication\nmetadata:\n  name: Not_A_Valid_Name!\nspec:\n  image: nginx:1.27\n")
	_, err := tr.LowerRaws([]json.RawMessage{raw}, TransformContext{})
	if err == nil {
		t.Fatal("expected an error for an invalid DNS-1123 metadata.name")
	}
	if !strings.Contains(err.Error(), "not a valid DNS-1123 subdomain") {
		t.Fatalf("expected a DNS-1123 subdomain error, got: %v", err)
	}
}

// TestLowerRaws_NamespaceMustBeDNS1123Label guards go-kure/launcher#616 on the raw-input
// path: metadata.namespace follows the same DNS-1123 label rule as the in-transform path
// (validate.go), so a dotted or over-63-character namespace is refused here too.
func TestLowerRaws_NamespaceMustBeDNS1123Label(t *testing.T) {
	for _, ns := range []string{"team.prod", strings.Repeat("a", 64)} {
		tr := NewTransformer(nil, nil)
		tr.RegisterRawDocumentLowering(testRawRule{kind: "WebApplication"})

		raw := json.RawMessage("apiVersion: " + SupportedAPIVersion + "\nkind: WebApplication\nmetadata:\n  name: web\n  namespace: " + ns + "\nspec:\n  image: nginx:1.27\n")
		_, err := tr.LowerRaws([]json.RawMessage{raw}, TransformContext{})
		want := "metadata.namespace \"" + ns + "\" is not a valid DNS-1123 label (" + namespaceLabelRule + ")"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("namespace %q: error = %v, want it to contain %q", ns, err, want)
		}
	}
}

// TestLowerRaws_SlotSplicePreservesOrder proves output is spliced back on slot, not on
// Origin and not on position within the settled set: two DIFFERENT lowered inputs
// interleaved with pass-throughs, one emitting 2 documents and one emitting 1.
func TestLowerRaws_SlotSplicePreservesOrder(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "MultiApp", emit: 2})
	tr.RegisterRawDocumentLowering(testRawRule{kind: "SingleApp", emit: 1})

	p1 := json.RawMessage("# p1\napiVersion: " + SupportedAPIVersion + "\nkind: Application\nmetadata:\n  name: p1\nspec:\n  components:\n    - name: web\n      type: webservice\n      properties:\n        image: nginx\n")
	p2 := json.RawMessage("# p2\napiVersion: " + SupportedAPIVersion + "\nkind: Application\nmetadata:\n  name: p2\nspec:\n  components:\n    - name: web\n      type: webservice\n      properties:\n        image: nginx\n")
	p3 := json.RawMessage("# p3\napiVersion: " + SupportedAPIVersion + "\nkind: Application\nmetadata:\n  name: p3\nspec:\n  components:\n    - name: web\n      type: webservice\n      properties:\n        image: nginx\n")
	in := []json.RawMessage{p1, rawOfKind("MultiApp", "a"), p2, rawOfKind("SingleApp", "b"), p3}

	out, err := tr.LowerRaws(in, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws: %v", err)
	}
	if len(out) != 6 {
		t.Fatalf("expected 6 output documents (3 pass-through + 2 from a + 1 from b), got %d", len(out))
	}

	for _, tc := range []struct {
		index int
		want  json.RawMessage
		label string
	}{
		{0, p1, "P1"},
		{3, p2, "P2"},
		{5, p3, "P3"},
	} {
		if string(out[tc.index]) != string(tc.want) {
			t.Errorf("output[%d] (%s) is not byte-identical to its input:\n--- want ---\n%s\n--- got ---\n%s",
				tc.index, tc.label, tc.want, out[tc.index])
		}
	}

	for _, tc := range []struct {
		index int
		want  string
	}{
		{1, "a-1"},
		{2, "a-2"},
		{4, "b-1"},
	} {
		var got Application
		if err := yaml.Unmarshal(out[tc.index], &got); err != nil {
			t.Fatalf("output[%d] is not a decodable Application: %v", tc.index, err)
		}
		if got.Metadata.Name != tc.want {
			t.Errorf("output[%d] name = %q, want %q — a document landed in the wrong slot", tc.index, got.Metadata.Name, tc.want)
		}
	}
}

// parseLoweredOutput parses one LowerRaws output document the way a consumer does
// before handing it to Transform: the ordinary strict parser, admitting the custom
// trait handlers and the types the same transformer's in-transform rules claim.
func parseLoweredOutput(t *testing.T, tr *Transformer, raw json.RawMessage) *Application {
	t.Helper()
	customTraits := make([]string, 0, len(tr.traitHandlers))
	for name := range tr.traitHandlers {
		customTraits = append(customTraits, name)
	}
	app, err := ParseWithExtraTypes(raw, customTraits, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("LowerRaws output does not parse as an authored document: %v\n%s", err, raw)
	}
	return app
}

// TestLowerRaws_MidLoopErrorSurfacesInTransformForTheRightDocument proves that a rule
// failure after round 0 is no longer LowerRaws' to report: LowerRaws runs raw rules
// only, so a component-position rule reachable from its output runs when the consumer
// transforms that output, and the failure names the document the consumer parsed.
func TestLowerRaws_MidLoopErrorSurfacesInTransformForTheRightDocument(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "GoodApp"})
	tr.RegisterRawDocumentLowering(testRawRule{kind: "BoomApp", compType: "boom"})
	tr.RegisterComponentLowering(boomComponentRule{})

	out, err := tr.LowerRaws([]json.RawMessage{rawOfKind("GoodApp", "first"), rawOfKind("BoomApp", "second")}, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws ran a component-position rule; it must stop after round 0: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 output documents, got %d", len(out))
	}

	if _, err := tr.lower(parseLoweredOutput(t, tr, out[0]), TransformContext{}); err != nil {
		t.Fatalf("first document: unexpected lowering error: %v", err)
	}
	_, err = tr.lower(parseLoweredOutput(t, tr, out[1]), TransformContext{})
	if err == nil {
		t.Fatal("expected the second document's component rule to fail in Transform")
	}
	var loweringErr *LoweringError
	if !stderrors.As(err, &loweringErr) {
		t.Fatalf("expected *LoweringError, got %T: %v", err, err)
	}
	if loweringErr.Origin.Document != "second-1" {
		t.Fatalf("error attributed to document %q, want %q", loweringErr.Origin.Document, "second-1")
	}
}

// TestLowerRaws_ErrorChainNamesOnlyTheFailingDocument proves a LowerRaws error's
// Chain is the expansion chain of its own Origin (D7): an earlier, unrelated
// document that lowered fine contributes no step to a later document's failure,
// whether the rule itself fails or its emission is refused.
func TestLowerRaws_ErrorChainNamesOnlyTheFailingDocument(t *testing.T) {
	for _, tc := range []struct {
		name string
		bad  RawDocumentLoweringRule
		// steps is the failing document's own chain length: a failed rule emitted
		// nothing, a refused emission records the step that produced it.
		steps int
	}{
		{"rule error", testRawRule{kind: "BadApp", lowerErr: true}, 0},
		{"emission refused", versionedRawRule{testRawRule: testRawRule{kind: "BadApp"}, apiVersion: SupportedAPIVersion, emitAPIVersion: "unrelated.example.com/v1"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewTransformer(nil, nil)
			tr.RegisterRawDocumentLowering(testRawRule{kind: "GoodApp"})
			tr.RegisterRawDocumentLowering(tc.bad)

			_, err := tr.LowerRaws([]json.RawMessage{rawOfKind("GoodApp", "first"), rawOfKind("BadApp", "second")}, TransformContext{})
			var lerr *LoweringError
			if !stderrors.As(err, &lerr) {
				t.Fatalf("expected *LoweringError, got %T: %v", err, err)
			}
			if lerr.Origin.Document != "second" {
				t.Fatalf("error attributed to document %q, want %q", lerr.Origin.Document, "second")
			}
			for _, s := range lerr.Chain {
				if s.From != "second" {
					t.Errorf("chain carries step %+v from another document; want only document %q's steps", s, "second")
				}
			}
			if len(lerr.Chain) != tc.steps {
				t.Errorf("chain has %d steps, want %d: %+v", len(lerr.Chain), tc.steps, lerr.Chain)
			}
		})
	}
}

// TestLowerRaws_SettledValidationRunsInTransformForTheRightDocument proves the
// post-settle validation pass belongs to Transform too: a raw rule's output that a
// DocumentLoweringRule then lowers into an unsupported group passes LowerRaws and is
// rejected when the consumer transforms it, attributed to that document alone.
func TestLowerRaws_SettledValidationRunsInTransformForTheRightDocument(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterRawDocumentLowering(testRawRule{kind: "GoodApp"})
	tr.RegisterRawDocumentLowering(testRawRule{kind: "LeftoverApp", childKind: "StillHigher"})
	tr.RegisterDocumentLowering(groupEmittingDocRule{kind: "StillHigher", apiVersion: "unrelated.example.com/v1"})

	out, err := tr.LowerRaws([]json.RawMessage{rawOfKind("GoodApp", "first"), rawOfKind("LeftoverApp", "second")}, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws ran a document-position rule; it must stop after round 0: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 output documents, got %d", len(out))
	}

	if _, err := tr.lower(parseLoweredOutput(t, tr, out[0]), TransformContext{}); err != nil {
		t.Fatalf("first document: unexpected lowering error: %v", err)
	}
	_, err = tr.lower(parseLoweredOutput(t, tr, out[1]), TransformContext{})
	if err == nil {
		t.Fatal("expected the second document's settled output to fail validation")
	}
	if !strings.Contains(err.Error(), `unsupported apiVersion "unrelated.example.com/v1"`) {
		t.Errorf("expected an unsupported-apiVersion error, got: %v", err)
	}
	var loweringErr *LoweringError
	if !stderrors.As(err, &loweringErr) {
		t.Fatalf("expected *LoweringError, got %T: %v", err, err)
	}
	if loweringErr.Origin.Document != "second-1" {
		t.Fatalf("error attributed to document %q, want %q", loweringErr.Origin.Document, "second-1")
	}
}

// TestLowerRaws_DepthBudgetIsRoundZeroPlusTransform pins the depth accounting of the
// raw path: LowerRaws spends exactly round 0 on a raw document, and its output then
// gets the full MaxLoweringDepth budget in Transform, the same budget an authored
// document gets. A raw rule is a rewrite of authored input, so it does not eat into
// the Transform budget.
func TestLowerRaws_DepthBudgetIsRoundZeroPlusTransform(t *testing.T) {
	rawTr := NewTransformer(nil, nil)
	rawTr.RegisterRawDocumentLowering(testRawRule{kind: "LoopApp", compType: "loopy"})
	rawTr.RegisterComponentLowering(loopyRule{})

	out, err := rawTr.LowerRaws([]json.RawMessage{rawOfKind("LoopApp", "loopy-raw")}, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws ran past round 0: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 output document, got %d", len(out))
	}
	_, rawErr := rawTr.lower(parseLoweredOutput(t, rawTr, out[0]), TransformContext{})
	if rawErr == nil {
		t.Fatal("expected the raw path's Transform to hit the depth limit")
	}

	inTr := NewTransformer(nil, nil)
	inTr.RegisterComponentLowering(loopyRule{})
	app := &Application{
		APIVersion: SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   Metadata{Name: "loopy-in-transform"},
		Spec: ApplicationSpec{
			Components: []Component{{Name: "web", Type: "loopy", Properties: map[string]any{}}},
		},
	}
	_, inErr := inTr.lower(app, TransformContext{})
	if inErr == nil {
		t.Fatal("expected the in-transform path to hit the depth limit")
	}

	var rawLowering, inLowering *LoweringError
	if !stderrors.As(rawErr, &rawLowering) {
		t.Fatalf("raw path: expected *LoweringError, got %T: %v", rawErr, rawErr)
	}
	if !stderrors.As(inErr, &inLowering) {
		t.Fatalf("in-transform path: expected *LoweringError, got %T: %v", inErr, inErr)
	}
	if !stderrors.Is(rawLowering.Cause, ErrLoweringDepthExceeded) {
		t.Fatalf("raw path: expected ErrLoweringDepthExceeded, got: %v", rawLowering.Cause)
	}
	if !stderrors.Is(inLowering.Cause, ErrLoweringDepthExceeded) {
		t.Fatalf("in-transform path: expected ErrLoweringDepthExceeded, got: %v", inLowering.Cause)
	}
	if len(rawLowering.Chain) != len(inLowering.Chain) {
		t.Fatalf("Transform budgets differ: raw output recorded %d rounds, authored document %d",
			len(rawLowering.Chain), len(inLowering.Chain))
	}
	if len(rawLowering.Chain) != MaxLoweringDepth {
		t.Fatalf("expected both Transform runs to record %d rounds, got %d", MaxLoweringDepth, len(rawLowering.Chain))
	}
}

// TestLowerRaws_NoRawRulesRegistered_ReturnsInputUnchanged proves the raw-path
// analogue of the pointer-identity guarantee: with only in-transform rules
// registered, LowerRaws touches nothing.
func TestLowerRaws_NoRawRulesRegistered_ReturnsInputUnchanged(t *testing.T) {
	tr := NewTransformer(nil, nil)
	tr.RegisterDocumentLowering(testDocRule{kind: "OrderedApplication"})

	in := []json.RawMessage{json.RawMessage(passThroughYAML), rawWebApplication("shop")}
	out, err := tr.LowerRaws(in, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws: %v", err)
	}
	if len(out) != len(in) {
		t.Fatalf("expected %d output documents, got %d", len(in), len(out))
	}
	for i := range in {
		if string(out[i]) != string(in[i]) {
			t.Errorf("input %d was rewritten:\n--- want ---\n%s\n--- got ---\n%s", i, in[i], out[i])
		}
	}
}

// rawRuleWithNestedTrait is a RawDocumentLoweringRule that hard-codes an
// already-populated nested Trait into the one component it emits — the raw-entry
// analogue of documentWithNestedTraitRule (lowering_test.go), used to prove
// lowerRawOnce leaves that trait unsealed, as if it had been authored.
type rawRuleWithNestedTrait struct {
	kind            string
	nestedTraitType string
	// nestedProps is the nested trait's properties; nil means {"orig": "value"}.
	nestedProps map[string]any
}

func (r rawRuleWithNestedTrait) Kind() string { return r.kind }

func (r rawRuleWithNestedTrait) DecodeDocument(raw []byte) (any, error) {
	var doc testRawDoc
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func (r rawRuleWithNestedTrait) LowerDocument(doc any, lctx LoweringContext) (LoweringResult, error) {
	src := doc.(*testRawDoc)
	props := r.nestedProps
	if props == nil {
		props = map[string]any{"orig": "value"}
	}
	return LoweringResult{Documents: []Application{{
		APIVersion: SupportedAPIVersion,
		Kind:       terminalDocumentKind,
		Metadata:   Metadata{Name: src.Metadata.Name + "-lowered"},
		Spec: ApplicationSpec{Components: []Component{{
			Name:       "web",
			Type:       "webservice",
			Properties: map[string]any{"image": src.Spec.Image},
			Traits:     []Trait{{Type: r.nestedTraitType, Properties: props}},
		}}},
	}}}, nil
}

// TestLowerRaws_NestedTraitInRawDocumentRuleOutput_IsNotSealed pins the raw-rule
// contract (go-kure/launcher#357): a raw rule rewrites authored input, it does not
// lower. A trait it writes into an emitted component is therefore left unsealed —
// exactly what re-parsing LowerRaws' output yields anyway, since Trait.sealed is
// unexported and never serialized — so Transform gives it the one capability merge
// and platform-reserved check an authored trait gets. Sealing it here would be lost
// on the round-trip and would only mislead a caller that inspects lowerRawOnce's
// output directly.
func TestLowerRaws_NestedTraitInRawDocumentRuleOutput_IsNotSealed(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"final": &stubTraitHandler{typ: "final"}},
	)
	rule := rawRuleWithNestedTrait{kind: "WebApplication", nestedTraitType: "final"}
	tr.RegisterRawDocumentLowering(rule)

	raw := rawWebApplication("shop")
	d := loweringDoc{raw: raw, rule: rule, origin: Origin{Document: "shop", DocumentKind: "WebApplication"}}
	emitted, _, err := tr.lowerRawOnce(d, TransformContext{}, NewNameAllocator(), 0)
	if err != nil {
		t.Fatalf("lowerRawOnce: %v", err)
	}
	if len(emitted) != 1 || len(emitted[0].Spec.Components) != 1 {
		t.Fatalf("unexpected lowerRawOnce output: %+v", emitted)
	}
	web := emitted[0].Spec.Components[0]
	if len(web.Traits) != 1 {
		t.Fatalf("emitted component's traits = %d, want 1", len(web.Traits))
	}
	if web.Traits[0].sealed {
		t.Fatal("expected the nested trait to stay unsealed at raw-entry emission, as if authored")
	}
}

// reservedIntentRule is a TraitLoweringRule whose schema marks one property
// platform-reserved — the shape of expose, whose controller fields may only come from
// ClusterProfile capability rendering. It lowers to the terminal "final" trait.
type reservedIntentRule struct{}

func (reservedIntentRule) TraitType() string { return "reserved-intent" }

func (reservedIntentRule) PropertySchema() map[string]PropertySchema {
	return map[string]PropertySchema{
		"orig":           {Type: PropertyTypeString, Description: "Authored freely."},
		"platformSecret": {Type: PropertyTypeString, PlatformReserved: true, Description: "Platform-supplied."},
	}
}

func (reservedIntentRule) LowerTrait(trait *Trait, lctx LoweringContext) (LoweringResult, error) {
	return LoweringResult{Traits: []Trait{{Type: "final", Properties: map[string]any{"orig": trait.Properties["orig"]}}}}, nil
}

// TestLowerRaws_RawRuleWritingPlatformReservedValueFailsInTransform is the breaking
// half of go-kure/launcher#357. Under the old seal a raw rule could fold capability
// rendering into a trait it emitted: the trait was lowered inside LowerRaws with its
// platform-reserved check skipped. Now the trait leaves LowerRaws unsealed and
// unlowered, so Transform treats the rule's value as authored and rejects it with
// ErrPlatformReserved instead of accepting it silently.
func TestLowerRaws_RawRuleWritingPlatformReservedValueFailsInTransform(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"final": &stubTraitHandler{typ: "final"}},
	)
	tr.RegisterTraitLowering(reservedIntentRule{})
	tr.RegisterRawDocumentLowering(rawRuleWithNestedTrait{
		kind:            "WebApplication",
		nestedTraitType: "reserved-intent",
		nestedProps:     map[string]any{"orig": "value", "platformSecret": "folded-in-by-the-rule"},
	})

	out, err := tr.LowerRaws([]json.RawMessage{rawWebApplication("shop")}, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 output document, got %d", len(out))
	}

	_, err = tr.Transform(parseLoweredOutput(t, tr, out[0]), TransformContext{Namespace: "default"})
	if err == nil {
		t.Fatal("expected Transform to reject the platform-reserved value a raw rule wrote")
	}
	if !stderrors.Is(err, ErrPlatformReserved) {
		t.Fatalf("expected ErrPlatformReserved, got: %v", err)
	}
	if !strings.Contains(err.Error(), "platformSecret") {
		t.Errorf("expected the error to name the reserved property, got: %v", err)
	}
}

// TestLowerRaws_EmittedTraitShapeIsCheckedByValidateAuthoredProperties pins who checks
// a trait a raw rule writes (go-kure/launcher#357): neither LowerRaws nor Transform,
// but the caller's ValidateAuthoredProperties on the parsed output, as for any
// authored document. A string where the schema declares a boolean passes LowerRaws,
// parse and Transform — a handler reading it with a comma-ok assertion drops it
// silently — and only that check rejects it.
func TestLowerRaws_EmittedTraitShapeIsCheckedByValidateAuthoredProperties(t *testing.T) {
	tr := NewTransformer(
		map[string]ComponentHandler{"webservice": &pipelineComponentHandler{typ: "webservice"}},
		map[string]TraitHandler{"scaler": sharedSchemaTrait{typ: "scaler", schema: map[string]PropertySchema{
			"enablePDB": {Type: PropertyTypeBoolean, Description: "Generate a PodDisruptionBudget."},
		}}},
	)
	tr.RegisterRawDocumentLowering(rawRuleWithNestedTrait{
		kind:            "WebApplication",
		nestedTraitType: "scaler",
		nestedProps:     map[string]any{"enablePDB": "true"},
	})

	out, err := tr.LowerRaws([]json.RawMessage{rawWebApplication("shop")}, TransformContext{})
	if err != nil {
		t.Fatalf("LowerRaws checked an emitted trait's shape; that is the caller's check: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 output document, got %d", len(out))
	}
	if _, err := tr.Transform(parseLoweredOutput(t, tr, out[0]), TransformContext{Namespace: "default"}); err != nil {
		t.Fatalf("Transform now shape-checks trait properties; update the raw-rule contract docs: %v", err)
	}

	_, err = tr.ValidateAuthoredProperties(parseLoweredOutput(t, tr, out[0]))
	if err == nil {
		t.Fatal("expected ValidateAuthoredProperties to reject the string enablePDB a raw rule wrote")
	}
	if !strings.Contains(err.Error(), `trait "scaler": properties.enablePDB`) {
		t.Errorf("expected the error to name the trait property, got: %v", err)
	}
}
