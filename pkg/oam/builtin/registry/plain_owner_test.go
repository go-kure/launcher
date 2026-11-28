package registry_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// plainOwnerShape is one document of a keyed component type, lowered through
// its rule alone.
type plainOwnerShape struct {
	name  string
	props map[string]any
}

// plainOwnerShapes holds, per keyed component type, the documents the plain
// owner is read from: one for each way the rule emits a different set of
// members under the component's name. A type's owner is the member that carries
// the component's name in all of them where it is live.
func plainOwnerShapes() map[string][]plainOwnerShape {
	repo := map[string]any{"url": "https://charts.example.org/base"}
	ociBase := func(source map[string]any) map[string]any {
		return map[string]any{"source": source, "version": "1.0.0"}
	}
	store := map[string]any{"destinationPath": "s3://bucket/a", "s3Credentials": map[string]any{"inheritFromIAMRole": true}}
	return map[string][]plainOwnerShape{
		"helm": {
			{"flux", map[string]any{"source": repo, "chart": "web"}},
			{"template", map[string]any{"source": repo, "chart": "web", "delivery": "template"}},
		},
		"oci": {
			{"own source", ociBase(map[string]any{"url": "oci://registry.example.org/base"})},
			{"named source", ociBase(map[string]any{"url": "oci://registry.example.org/base", "name": "src"})},
		},
		"postgresql": {
			{"no backup", map[string]any{}},
			{"backup", map[string]any{"backup": map[string]any{"objectStore": store}}},
			{"pooler", map[string]any{"pooler": map[string]any{"enabled": true}}},
		},
		"webservice": {
			{"default", map[string]any{"image": "ghcr.io/org/app:v1"}},
			{"existing account", map[string]any{"image": "ghcr.io/org/app:v1", "serviceAccountName": "existing"}},
		},
		"worker": {
			{"default", map[string]any{"image": "ghcr.io/org/app:v1"}},
			{"existing account", map[string]any{"image": "ghcr.io/org/app:v1", "serviceAccountName": "existing"}},
		},
	}
}

// namedMembers lowers a document of type typ through its rule and returns the
// types of the members that carry the component's own name, sorted.
func namedMembers(t *testing.T, typ string, props map[string]any) []string {
	t.Helper()
	comp := oam.Component{Name: "app", Type: typ, Properties: props}
	res, err := registry.ComponentLoweringRules()[typ].LowerComponent(&comp, lowerContext())
	if err != nil {
		t.Fatalf("LowerComponent(%s): %v", typ, err)
	}
	var named []string
	for _, c := range res.Components {
		if c.Name == comp.Name {
			named = append(named, c.Type)
		}
	}
	slices.Sort(named)
	return named
}

// neverAlone names the types in which no document emits the plain owner alone
// under the component's name, each with the reason. The report of such a type
// always names its members, so its plain owner is never read for an entry with no
// member; it is published for the one the key map's places sit at.
var neverAlone = map[string]string{
	"webservice": "its service member carries the name in every document, so the report always names members",
}

// Every type that publishes a key map publishes its plain owner, and no other.
func TestPlainOwners_EveryKeyedTypeHasOne(t *testing.T) {
	tr := newTransformer()
	keyed, owners := tr.ComponentLoweringKeys(), tr.ComponentPlainOwners()
	for typ := range keyed {
		if len(owners[typ]) == 0 {
			t.Errorf("type %q publishes a key map and no plain owner", typ)
		}
	}
	for typ := range owners {
		if _, ok := keyed[typ]; !ok {
			t.Errorf("type %q publishes a plain owner and no key map", typ)
		}
	}
}

// The issue's case: the Cluster keeps a postgresql component's name.
func TestPlainOwners_PostgresqlIsTheCluster(t *testing.T) {
	want := []oam.PlainOwner{{Member: "cnpg-cluster"}}
	if got := newTransformer().ComponentPlainOwners()["postgresql"]; !reflect.DeepEqual(got, want) {
		t.Errorf("ComponentPlainOwners()[postgresql] = %#v, want %#v", got, want)
	}
}

// The published owner is read against what the rules build, never against the
// key map: for every document of a type, the one owner live for it carries the
// component's name in the lowered members, and some document has it alone
// under that name (the types in neverAlone have none; there it carries the
// name in every document).
func TestPlainOwners_AreTheMembersThatKeepTheName(t *testing.T) {
	owners := newTransformer().ComponentPlainOwners()
	shapes := plainOwnerShapes()
	for typ := range owners {
		if len(shapes[typ]) == 0 {
			t.Errorf("type %q publishes a plain owner and has no shape here", typ)
		}
	}
	for typ, docs := range shapes {
		alone := false
		for _, s := range docs {
			t.Run(typ+"/"+s.name, func(t *testing.T) {
				var live []string
				for _, o := range owners[typ] {
					if o.LiveFor(s.props) {
						live = append(live, o.Member)
					}
				}
				if len(live) != 1 {
					t.Fatalf("plain owners live for the document = %q, want exactly one", live)
				}
				named := namedMembers(t, typ, s.props)
				if !slices.Contains(named, live[0]) {
					t.Errorf("plain owner %q does not carry the component's name; the members that do are %q", live[0], named)
				}
				if slices.Equal(named, live) {
					alone = true
				}
			})
		}
		if _, exempt := neverAlone[typ]; !alone && !exempt {
			t.Errorf("type %q: no document has its plain owner alone under the component's name, so the owner is not what a report with no member speaks under", typ)
		}
		if _, exempt := neverAlone[typ]; alone && exempt {
			t.Errorf("type %q is in neverAlone and a document has its owner alone: remove the entry", typ)
		}
	}
}
