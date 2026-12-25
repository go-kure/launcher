package kurel

import (
	"reflect"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// A transformer may spell the built-in trait's version out: v1.0.0 is v1, so a
// package's ids are read on it all the same.
func TestNamedPeers_TraitVersionSpelledOut(t *testing.T) {
	tr := oam.NewTransformer(nil, map[string]oam.TraitHandler{networkPolicyType: &traits.NetworkPolicyHandler{}})
	id := oam.TypeID{Name: "networkpolicy.launcher.gokure.dev", Version: "v1.0.0"}
	if err := tr.DeclareTraitTypes(map[string]oam.TypeID{networkPolicyType: id}); err != nil {
		t.Fatalf("DeclareTraitTypes: %v", err)
	}
	pkg := &Package{Spec: PackageSpec{Components: []model.Component{{ID: "api"}, {ID: "web"}}}}
	peers := func(name string) map[string]any {
		return map[string]any{"ingress": []any{map[string]any{"from": []any{map[string]any{"component": name}}}}}
	}
	var components []oam.Component
	var ids []string
	for _, id := range []string{"api"} {
		components = append(components, oam.Component{Name: "shop-" + id, Traits: []oam.Trait{{Type: "networkpolicy@v1", Properties: peers("web")}}})
		ids = append(ids, id)
	}
	if _, err := namedPeers(tr, pkg, components, ids, map[string][]string{"web": {"shop-web"}}); err != nil {
		t.Fatalf("namedPeers: %v", err)
	}
	if got := components[0].Traits[0].Properties; !reflect.DeepEqual(got, peers("shop-web")) {
		t.Errorf("properties = %v, want the peer by name", got)
	}
}
