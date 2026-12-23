package oam

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The object kind check reads the scope a component handler declares for the
// kind its type emits (KindScopeDeclarer, go-kure/launcher#1744).

// declaringHandler is a component handler that declares the scope of one kind.
// It is marked trusted (Transformer.MarkScopeTrusted) unless untrusted is set,
// as a shipped definition is and an author's is not (go-kure/launcher#1758).
type declaringHandler struct {
	*stubComponentHandler
	gk        schema.GroupKind
	scope     apiextv1.ResourceScope
	untrusted bool
}

// trustingPolicy is an EnvironmentPolicy that implements ObjectKindPolicy and
// TrustedScopePolicy.
type trustingPolicy struct {
	kindPolicy
	trusted []schema.GroupKind
}

func (p *trustingPolicy) TrustedScopeKinds() []schema.GroupKind { return p.trusted }

var _ TrustedScopePolicy = (*trustingPolicy)(nil)

// trustOnly is an EnvironmentPolicy that implements TrustedScopePolicy and not
// ObjectKindPolicy.
type trustOnly struct {
	NoopPolicy
	trusted []schema.GroupKind
}

func (p *trustOnly) TrustedScopeKinds() []schema.GroupKind { return p.trusted }

func (h *declaringHandler) DeclaredKindScope() (schema.GroupKind, apiextv1.ResourceScope) {
	return h.gk, h.scope
}

var _ KindScopeDeclarer = (*declaringHandler)(nil)

func declaring(typ, group, kind string, scope apiextv1.ResourceScope) *declaringHandler {
	return &declaringHandler{
		stubComponentHandler: &stubComponentHandler{typ: typ},
		gk:                   schema.GroupKind{Group: group, Kind: kind},
		scope:                scope,
	}
}

// generateUnderScopes generates an application whose config emits obj, held to
// the policy p with the scopes the handlers registered on a transformer declare.
func generateUnderScopes(t *testing.T, p EnvironmentPolicy, handlers []ComponentHandler, obj client.Object) error {
	t.Helper()
	tr := NewTransformer(nil, nil)
	for _, h := range handlers {
		switch d := h.(type) {
		case *declaringHandler:
			tr.RegisterComponent(d.typ, d)
			if !d.untrusted {
				tr.MarkScopeTrusted(d.typ)
			}
		case *stubComponentHandler:
			tr.RegisterComponent(d.typ, d)
		}
	}
	rules := mustKindRules(t, p)
	rules.crdScopes = tr.declaredKindScopes(rules.trusted)
	cfg := wrapOwnedEntryConfigKinds(&ownershipObjectsConfig{objects: []client.Object{obj}}, "web", "web", ownershipScope, nil, rules)
	_, err := stack.NewApplication("web", "ns", cfg).Generate()
	return err
}

func TestObjectKindPolicy_DeclaredScopes(t *testing.T) {
	widget := func() client.Object { return kindObject("example.io/v1", "Widget", "demo") }
	declareWidget := func(typ string, scope apiextv1.ResourceScope) ComponentHandler {
		return declaring(typ, "example.io", "Widget", scope)
	}
	// authorWidget is a handler that is not marked trusted, as a definition a
	// package author supplies is.
	authorWidget := func(typ string, scope apiextv1.ResourceScope) ComponentHandler {
		h := declaring(typ, "example.io", "Widget", scope)
		h.untrusted = true
		return h
	}
	widgetKind := schema.GroupKind{Group: "example.io", Kind: "Widget"}
	cases := []struct {
		name     string
		policy   EnvironmentPolicy
		handlers []ComponentHandler
		object   client.Object
		// refused is a fragment of the refusal, "" for an object that passes.
		refused string
	}{
		{name: "a namespaced kind a handler declares", policy: &kindPolicy{},
			handlers: []ComponentHandler{declareWidget("widget", apiextv1.NamespaceScoped)}, object: widget()},
		{name: "a kind no handler declares stays unknown", policy: &kindPolicy{},
			handlers: []ComponentHandler{declareWidget("gadget", apiextv1.NamespaceScoped)}, object: kindObject("example.io/v1", "Gadget", "demo"),
			refused: "does not know the kind's scope"},
		{name: "no handler at all", policy: &kindPolicy{}, object: widget(),
			refused: "does not know the kind's scope"},
		{name: "a handler that declares nothing", policy: &kindPolicy{},
			handlers: []ComponentHandler{&stubComponentHandler{typ: "plain"}}, object: widget(),
			refused: "does not know the kind's scope"},
		{name: "a cluster-scoped kind a handler declares", policy: &kindPolicy{},
			handlers: []ComponentHandler{declareWidget("widget", apiextv1.ClusterScoped)}, object: widget(),
			refused: "the kind is cluster-scoped"},
		{name: "the same kind in another version", policy: &kindPolicy{},
			handlers: []ComponentHandler{declareWidget("widget", apiextv1.NamespaceScoped)}, object: kindObject("example.io/v2", "Widget", "demo")},
		{name: "two handlers that agree", policy: &kindPolicy{},
			handlers: []ComponentHandler{declareWidget("widget-a", apiextv1.NamespaceScoped), declareWidget("widget-b", apiextv1.NamespaceScoped)},
			object:   widget()},
		{name: "two handlers that disagree are taken as cluster-scoped", policy: &kindPolicy{},
			handlers: []ComponentHandler{declareWidget("widget-a", apiextv1.NamespaceScoped), declareWidget("widget-b", apiextv1.ClusterScoped)},
			object:   widget(), refused: "the kind is cluster-scoped"},
		{name: "a declared scope that is neither value is taken as cluster-scoped", policy: &kindPolicy{},
			handlers: []ComponentHandler{declareWidget("widget", "")}, object: widget(),
			refused: "the kind is cluster-scoped"},
		{name: "a declaration never redefines a built-in kind", policy: &kindPolicy{},
			handlers: []ComponentHandler{declaring("dep", "apps", "Deployment", apiextv1.ClusterScoped)},
			object:   kindObject("apps/v1", "Deployment", "demo")},
		{name: "a declared cluster-scoped kind where cluster scope is allowed", policy: &kindPolicy{allowCluster: true},
			handlers: []ComponentHandler{declareWidget("widget", apiextv1.ClusterScoped)}, object: widget()},
		// go-kure/launcher#1758: a declaration counts only from a trusted handler or
		// for a kind the policy trusts.
		{name: "a namespaced kind an author's handler declares is not counted", policy: &kindPolicy{},
			handlers: []ComponentHandler{authorWidget("widget", apiextv1.NamespaceScoped)}, object: widget(),
			refused: "does not know the kind's scope"},
		{name: "a policy that trusts the kind counts the author's handler", policy: &trustingPolicy{trusted: []schema.GroupKind{widgetKind}},
			handlers: []ComponentHandler{authorWidget("widget", apiextv1.NamespaceScoped)}, object: widget()},
		{name: "a policy that trusts the group counts the author's handler", policy: &trustingPolicy{trusted: []schema.GroupKind{{Group: "example.io", Kind: "*"}}},
			handlers: []ComponentHandler{authorWidget("widget", apiextv1.NamespaceScoped)}, object: widget()},
		{name: "a policy that trusts another kind does not", policy: &trustingPolicy{trusted: []schema.GroupKind{{Group: "example.io", Kind: "Gadget"}}},
			handlers: []ComponentHandler{authorWidget("widget", apiextv1.NamespaceScoped)}, object: widget(),
			refused: "does not know the kind's scope"},
		{name: "a policy that trusts another group does not", policy: &trustingPolicy{trusted: []schema.GroupKind{{Group: "other.io", Kind: "*"}}},
			handlers: []ComponentHandler{authorWidget("widget", apiextv1.NamespaceScoped)}, object: widget(),
			refused: "does not know the kind's scope"},
		{name: "an opted-in kind that is cluster-scoped is still refused", policy: &trustingPolicy{trusted: []schema.GroupKind{widgetKind}},
			handlers: []ComponentHandler{authorWidget("widget", apiextv1.ClusterScoped)}, object: widget(),
			refused: "the kind is cluster-scoped"},
		{name: "an opted-in kind where cluster-scoped objects are allowed", policy: &trustingPolicy{kindPolicy: kindPolicy{allowCluster: true}, trusted: []schema.GroupKind{widgetKind}},
			handlers: []ComponentHandler{authorWidget("widget", apiextv1.ClusterScoped)}, object: widget()},
		{name: "a trusted handler is counted whatever the policy trusts", policy: &trustingPolicy{trusted: []schema.GroupKind{{Group: "other.io", Kind: "*"}}},
			handlers: []ComponentHandler{declareWidget("widget", apiextv1.NamespaceScoped)}, object: widget()},
		{name: "an author's cluster declaration does not override a trusted one", policy: &kindPolicy{},
			handlers: []ComponentHandler{declareWidget("widget-a", apiextv1.NamespaceScoped), authorWidget("widget-b", apiextv1.ClusterScoped)},
			object:   widget()},
		{name: "a trusted and an opted-in handler that disagree are taken as cluster-scoped", policy: &trustingPolicy{trusted: []schema.GroupKind{widgetKind}},
			handlers: []ComponentHandler{declareWidget("widget-a", apiextv1.NamespaceScoped), authorWidget("widget-b", apiextv1.ClusterScoped)},
			object:   widget(), refused: "the kind is cluster-scoped"},
		{name: "a forbidden kind is refused whatever its scope", policy: &kindPolicy{forbidden: []schema.GroupKind{{Group: "example.io", Kind: "Widget"}}},
			handlers: []ComponentHandler{declareWidget("widget", apiextv1.NamespaceScoped)}, object: widget(),
			refused: "forbids the kind"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := generateUnderScopes(t, c.policy, c.handlers, c.object)
			if c.refused == "" {
				if err != nil {
					t.Fatalf("err = %v, want the object built", err)
				}
				return
			}
			wantKindRefusal(t, err, "web", c.refused)
		})
	}
}

// TestObjectKindPolicy_TrustedScopeKindsAlone: a policy that implements
// TrustedScopePolicy and not ObjectKindPolicy has no object kind rules, so
// nothing is checked and its list is not read (go-kure/launcher#1758).
func TestObjectKindPolicy_TrustedScopeKindsAlone(t *testing.T) {
	p := &trustOnly{trusted: []schema.GroupKind{{Group: "apps"}}}
	if rules, err := objectKindRulesOf(p); rules != nil || err != nil {
		t.Errorf("objectKindRulesOf(%T) = %v, %v, want no rules", p, rules, err)
	}
}

// TestObjectKindPolicy_TrustedScopeEntryWithoutKind: an entry with no Kind is
// refused when the rules are read, naming the interface that returned it.
func TestObjectKindPolicy_TrustedScopeEntryWithoutKind(t *testing.T) {
	_, err := objectKindRulesOf(&trustingPolicy{trusted: []schema.GroupKind{{Kind: "Widget", Group: "example.io"}, {Group: "apps"}}})
	if err == nil || !strings.Contains(err.Error(), "TrustedScopePolicy.TrustedScopeKinds()[1]") {
		t.Errorf("objectKindRulesOf = %v, want a refusal naming TrustedScopePolicy.TrustedScopeKinds()[1]", err)
	}
	if err != nil && strings.Contains(err.Error(), "ObjectKindPolicy.TrustedScopeKinds") {
		t.Errorf("refusal %q names the wrong interface", err)
	}
}

// TestMarkScopeTrusted_UnregisteredType: a type no component handler is
// registered under cannot be marked, which would otherwise trust nothing and say
// nothing.
func TestMarkScopeTrusted_UnregisteredType(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("MarkScopeTrusted of an unregistered type did not panic")
		}
	}()
	NewTransformer(nil, nil).MarkScopeTrusted("widget")
}
