package oam

import (
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The object kind check reads the scope a component handler declares for the
// kind its type emits (KindScopeDeclarer, go-kure/launcher#1744).

// declaringHandler is a component handler that declares the scope of one kind.
type declaringHandler struct {
	*stubComponentHandler
	gk    schema.GroupKind
	scope apiextv1.ResourceScope
}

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
func generateUnderScopes(t *testing.T, p Policy, handlers []ComponentHandler, obj client.Object) error {
	t.Helper()
	tr := NewTransformer(nil, nil)
	for _, h := range handlers {
		switch d := h.(type) {
		case *declaringHandler:
			tr.RegisterComponent(d.typ, d)
		case *stubComponentHandler:
			tr.RegisterComponent(d.typ, d)
		}
	}
	rules := mustKindRules(t, p)
	rules.crdScopes = tr.declaredKindScopes()
	cfg := wrapOwnedEntryConfigKinds(&ownershipObjectsConfig{objects: []client.Object{obj}}, "web", "web", ownershipKey, nil, rules)
	_, err := stack.NewApplication("web", "ns", cfg).Generate()
	return err
}

func TestObjectKindPolicy_DeclaredScopes(t *testing.T) {
	widget := func() client.Object { return kindObject("example.io/v1", "Widget", "demo") }
	declareWidget := func(typ string, scope apiextv1.ResourceScope) ComponentHandler {
		return declaring(typ, "example.io", "Widget", scope)
	}
	cases := []struct {
		name     string
		policy   *kindPolicy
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
		{name: "a declaration never redefines a built-in kind", policy: &kindPolicy{},
			handlers: []ComponentHandler{declaring("dep", "apps", "Deployment", apiextv1.ClusterScoped)},
			object:   kindObject("apps/v1", "Deployment", "demo")},
		{name: "a declared cluster-scoped kind where cluster scope is allowed", policy: &kindPolicy{allowCluster: true},
			handlers: []ComponentHandler{declareWidget("widget", apiextv1.ClusterScoped)}, object: widget()},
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
