package shipped

import (
	"maps"
	"slices"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// A datastore is lowered into these parts, and no component keeps its name
// (go-kure/launcher#2080).
func storeParts(name string) []string {
	return []string{name + "-headless", name + "-client", name + "-store"}
}

func store(name string) oam.Component {
	return oam.Component{Name: name, Type: "datastore@v1", Properties: datastoreProps("reg.example/db:1", "10Gi", 1)}
}

func web(name string) oam.Component {
	return oam.Component{Name: name, Type: "webservice", Properties: map[string]any{"image": "reg.example/api:1", "port": 8080}}
}

func dependsOn(component string, on ...string) oam.ApplicationPolicy {
	list := make([]any, len(on))
	for i, name := range on {
		list[i] = name
	}
	return oam.ApplicationPolicy{Name: component + "-after-" + on[0], Type: "dependency", Properties: map[string]any{
		"rules": []any{map[string]any{"component": component, "dependsOn": list}},
	}}
}

func placed(component, tier string) oam.ApplicationPolicy {
	return oam.ApplicationPolicy{Name: component + "-in-" + tier, Type: "placement", Properties: map[string]any{
		"component": component, "tier": tier,
	}}
}

// sourceRule lowers a component into a Flux source, and with consumed also into a
// component ordered after it, which makes the source a generated one.
type sourceRule struct {
	typeName string
	consumed bool
}

func (r sourceRule) ComponentType() string { return r.typeName }

// PropertySchema declares no property; with a schema the engine counts what the
// rule emits as generated.
func (sourceRule) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{}
}

func (r sourceRule) LowerComponent(comp *oam.Component, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	repo, err := lctx.Namer.Name(comp.Name, "repo", lctx.Origin)
	if err != nil {
		return oam.LoweringResult{}, err
	}
	out := []oam.Component{{Name: repo, Type: "helmrepository", Properties: map[string]any{"url": "https://charts.example/stable"}}}
	if r.consumed {
		name, err := lctx.Namer.Name(comp.Name, "app", lctx.Origin)
		if err != nil {
			return oam.LoweringResult{}, err
		}
		app := web(name)
		app.OrderAfter(repo)
		out = append(out, app)
	}
	return oam.LoweringResult{Components: out}, nil
}

// deliveryPolicy stands for a caller's own policy handler: it records an effect
// under the component name its document writes. It declares no schema.
type deliveryPolicy struct{}

func (deliveryPolicy) CanHandle(policyType string) bool {
	return policyType == "delivery" || policyType == "unmarked-delivery"
}

func (deliveryPolicy) Apply(policy *oam.ApplicationPolicy, components []string, result *oam.PolicyResult) error {
	of, _ := policy.Properties["of"].(string)
	if byKey, ok := policy.Properties["ofByKey"].(map[string]any); ok {
		of, _ = byKey["main"].(string)
	}
	if !slices.Contains(components, of) {
		return errors.Errorf("references unknown component %q", of)
	}
	result.TierOverrides[of] = oam.TierInfra
	result.Dependencies[of] = []string{"api"}
	return nil
}

// markedDelivery is that handler with a schema that says which of its strings
// name a component.
type markedDelivery struct{ deliveryPolicy }

func (markedDelivery) PropertySchema() map[string]oam.PropertySchema {
	name := oam.PropertySchema{Type: oam.PropertyTypeString, ComponentRef: true}
	return map[string]oam.PropertySchema{
		"of":      name,
		"ofByKey": {Type: oam.PropertyTypeObject, AdditionalPropertiesSchema: &name},
	}
}

// everyPolicy acts on every name it is told: each waits on the component its
// "on" property names.
type everyPolicy struct{}

func (everyPolicy) CanHandle(policyType string) bool { return policyType == "every" }

func (everyPolicy) PropertySchema() map[string]oam.PropertySchema {
	return map[string]oam.PropertySchema{
		"on":   {Type: oam.PropertyTypeString, ComponentRef: true},
		"note": {Type: oam.PropertyTypeString},
	}
}

func (everyPolicy) Apply(policy *oam.ApplicationPolicy, components []string, result *oam.PolicyResult) error {
	on, _ := policy.Properties["on"].(string)
	for _, name := range components {
		if name != on {
			result.Dependencies[name] = []string{on}
		}
	}
	result.Extensions["example.org/names"] = slices.Clone(components)
	return nil
}

// sharedPolicy records lists that share their memory, and an empty one.
type sharedPolicy struct{}

func (sharedPolicy) CanHandle(policyType string) bool { return policyType == "shared" }

func (sharedPolicy) PropertySchema() map[string]oam.PropertySchema {
	name := oam.PropertySchema{Type: oam.PropertyTypeString, ComponentRef: true}
	return map[string]oam.PropertySchema{"of": name, "idle": name}
}

func (sharedPolicy) Apply(policy *oam.ApplicationPolicy, _ []string, result *oam.PolicyResult) error {
	list := []string{"db", "cache"}
	result.Dependencies["web"] = list
	result.Dependencies["orders-client"] = list[:1]
	result.Dependencies[policy.Properties["of"].(string)] = []string{"api"}
	result.Dependencies[policy.Properties["idle"].(string)] = []string{}
	return nil
}

func TestExpansionKeepsWhatAHandlerRecorded(t *testing.T) {
	comps := []oam.Component{store("orders"), store("jobs"), web("web"), web("db"), web("cache"), web("api")}
	_, result, err := transformNamed(t, comps,
		[]oam.ApplicationPolicy{{Name: "shared", Type: "shared", Properties: map[string]any{"of": "orders", "idle": "jobs"}}})
	if err != nil {
		t.Fatal(err)
	}
	deps := each(storeParts("orders"), "api")
	deps["orders-client"] = []string{"db", "api"}
	deps["web"] = []string{"db", "cache"}
	maps.Copy(deps, each(storeParts("jobs")))
	if !maps.EqualFunc(result.Dependencies, deps, slices.Equal) {
		t.Errorf("Dependencies = %v, want %v", result.Dependencies, deps)
	}
}

// A handler is told the name of a lowered component only where its schema marks
// a property that holds it: a string that merely equals the name adds nothing.
func TestPolicyHandlerIsToldOnlyMarkedNames(t *testing.T) {
	_, result, err := transformNamed(t, []oam.Component{store("orders"), web("api")},
		[]oam.ApplicationPolicy{{Name: "every", Type: "every", Properties: map[string]any{"on": "orders-client", "note": "orders"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := append(storeParts("orders"), "api")
	if got := result.Extensions["example.org/names"]; !slices.Equal(got.([]string), want) {
		t.Errorf("the handler was told %v, want %v", got, want)
	}
	deps := each([]string{"orders-headless", "orders-store", "api"}, "orders-client")
	if !maps.EqualFunc(result.Dependencies, deps, slices.Equal) {
		t.Errorf("Dependencies = %v, want %v", result.Dependencies, deps)
	}
}

func transformNamed(t *testing.T, comps []oam.Component, policies []oam.ApplicationPolicy) (*stack.Cluster, *oam.PolicyResult, error) {
	t.Helper()
	tr := builtinTransformer(t)
	if _, err := Load(tr); err != nil {
		t.Fatal(err)
	}
	tr.RegisterComponentLowering(sourceRule{typeName: "charts"})
	tr.RegisterComponentLowering(sourceRule{typeName: "feed", consumed: true})
	tr.RegisterPolicy("delivery", markedDelivery{})
	tr.RegisterPolicy("unmarked-delivery", deliveryPolicy{})
	tr.RegisterPolicy("every", everyPolicy{})
	tr.RegisterPolicy("shared", sharedPolicy{})
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: comps, Policies: policies},
	}
	return tr.TransformWithPolicy(app, oam.TransformContext{Namespace: "demo"})
}

// orderedGroups lists the component names of each group of the application, in
// the order they are applied; a flat application is one group.
func orderedGroups(cluster *stack.Cluster) [][]string {
	bundles := cluster.Node.Bundle.Children
	if len(bundles) == 0 {
		bundles = []*stack.Bundle{cluster.Node.Bundle}
	}
	var out [][]string
	for _, b := range bundles {
		var names []string
		for _, a := range b.Applications {
			names = append(names, a.Name)
		}
		out = append(out, names)
	}
	return out
}

func each(names []string, on ...string) map[string][]string {
	out := map[string][]string{}
	for _, name := range names {
		out[name] = on
	}
	return out
}

func tiers(tier oam.Tier, names ...string) map[string]oam.Tier {
	out := map[string]oam.Tier{}
	for _, name := range names {
		out[name] = tier
	}
	return out
}

func TestPolicyNamesALoweredComponent(t *testing.T) {
	orders := storeParts("orders")
	shop := []oam.Component{store("orders"), web("api")}
	ordersAndAPI := tiers(oam.TierInfra, orders...)
	ordersAndAPI["api"] = oam.TierApps

	for _, tc := range []struct {
		name     string
		comps    []oam.Component
		policies []oam.ApplicationPolicy
		deps     map[string][]string
		tiers    map[string]oam.Tier
		groups   [][]string
	}{
		{
			name: "waiting on it is waiting on every part", comps: shop,
			policies: []oam.ApplicationPolicy{dependsOn("api", "orders")},
			deps:     map[string][]string{"api": orders},
			groups:   [][]string{orders, {"api"}},
		},
		{
			name: "every part waits", comps: shop,
			policies: []oam.ApplicationPolicy{dependsOn("orders", "api")},
			deps:     each(orders, "api"),
			groups:   [][]string{{"api"}, orders},
		},
		{
			name: "every part is placed", comps: shop,
			policies: []oam.ApplicationPolicy{placed("orders", "infra"), placed("api", "apps"), placed("orders-client", "infra")},
			tiers:    ordersAndAPI,
			groups:   [][]string{orders, {"api"}},
		},
		{
			name:     "one lowered component on another",
			comps:    []oam.Component{store("orders"), store("cache")},
			policies: []oam.ApplicationPolicy{dependsOn("cache", "orders")},
			deps:     each(storeParts("cache"), orders...),
			groups:   [][]string{orders, storeParts("cache")},
		},
		{
			name: "a part named again is named once", comps: shop,
			policies: []oam.ApplicationPolicy{dependsOn("api", "orders", "orders-client")},
			deps:     map[string][]string{"api": orders},
			groups:   [][]string{orders, {"api"}},
		},
		{
			name: "a part and its whole wait on one component once", comps: shop,
			policies: []oam.ApplicationPolicy{dependsOn("orders-client", "api"), dependsOn("orders", "api")},
			deps:     each(orders, "api"),
			groups:   [][]string{{"api"}, orders},
		},
		{
			name:     "a name a part has means that part",
			comps:    []oam.Component{store("orders"), store("orders-client"), web("api")},
			policies: []oam.ApplicationPolicy{dependsOn("api", "orders-client")},
			deps:     map[string][]string{"api": {"orders-client"}},
			groups:   [][]string{append(slices.Clone(orders), storeParts("orders-client")...), {"api"}},
		},
		{
			name:     "a source nothing is ordered after is a part like any other",
			comps:    []oam.Component{{Name: "charts", Type: "charts"}, web("api"), web("db")},
			policies: []oam.ApplicationPolicy{dependsOn("api", "charts"), dependsOn("charts", "db"), placed("charts", "infra")},
			deps:     map[string][]string{"api": {"charts-repo"}, "charts-repo": {"db"}},
			tiers:    tiers(oam.TierInfra, "charts-repo"),
			groups:   [][]string{{"db"}, {"charts-repo"}, {"api"}},
		},
		{
			name:     "a generated source is left out",
			comps:    []oam.Component{{Name: "feed", Type: "feed"}, web("api")},
			policies: []oam.ApplicationPolicy{dependsOn("feed", "api"), placed("feed", "apps")},
			deps:     map[string][]string{"feed-app": {"api"}},
			tiers:    tiers(oam.TierApps, "feed-app"),
			groups:   [][]string{{"api"}, {"feed-app"}},
		},
		{
			name: "what a caller's handler records is expanded", comps: shop,
			policies: []oam.ApplicationPolicy{{Name: "deliver", Type: "delivery", Properties: map[string]any{"of": "orders"}}},
			deps:     each(orders, "api"),
			tiers:    tiers(oam.TierInfra, orders...),
			groups:   [][]string{{"api"}, orders},
		},
		{
			name: "a name marked as a map value is one too", comps: shop,
			policies: []oam.ApplicationPolicy{{Name: "deliver", Type: "delivery", Properties: map[string]any{"ofByKey": map[string]any{"main": "orders"}}}},
			deps:     each(orders, "api"),
			tiers:    tiers(oam.TierInfra, orders...),
			groups:   [][]string{{"api"}, orders},
		},
		{
			name: "a name the author repeats on a part stays as written", comps: shop,
			policies: []oam.ApplicationPolicy{dependsOn("orders-client", "api", "api"), dependsOn("orders", "api")},
			deps:     map[string][]string{"orders-headless": {"api"}, "orders-client": {"api", "api"}, "orders-store": {"api"}},
			groups:   [][]string{{"api"}, orders},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cluster, result, err := transformNamed(t, tc.comps, tc.policies)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.EqualFunc(result.Dependencies, tc.deps, slices.Equal) {
				t.Errorf("Dependencies = %v, want %v", result.Dependencies, tc.deps)
			}
			if !maps.Equal(result.TierOverrides, tc.tiers) {
				t.Errorf("TierOverrides = %v, want %v", result.TierOverrides, tc.tiers)
			}
			got := orderedGroups(cluster)
			// A generated source is in no group: the application bundle holds it.
			if !slices.EqualFunc(got, tc.groups, slices.Equal) {
				t.Errorf("groups = %v, want %v", got, tc.groups)
			}
		})
	}
}

func TestPolicyNamingALoweredComponentRefusals(t *testing.T) {
	shop := []oam.Component{store("orders"), web("api")}
	for _, tc := range []struct {
		name     string
		policies []oam.ApplicationPolicy
		want     string
	}{
		{
			"itself", []oam.ApplicationPolicy{dependsOn("orders", "orders")},
			`component "orders" cannot depend on itself`,
		},
		{
			"its own part", []oam.ApplicationPolicy{dependsOn("orders", "orders-client")},
			`component "orders" cannot depend on "orders-client": both name the part "orders-client"`,
		},
		{
			"the whole it is a part of", []oam.ApplicationPolicy{dependsOn("orders-client", "orders")},
			`component "orders-client" cannot depend on "orders": both name the part "orders-client"`,
		},
		{
			"a cycle of written names", []oam.ApplicationPolicy{dependsOn("api", "orders"), dependsOn("orders", "api")},
			"circular dependency detected: api -> orders -> api",
		},
		{
			"a cycle through a part", []oam.ApplicationPolicy{dependsOn("api", "orders"), dependsOn("orders-client", "api")},
			"components cannot be ordered",
		},
		{
			"a part placed elsewhere", []oam.ApplicationPolicy{placed("orders", "infra"), placed("orders-client", "apps")},
			`component "orders-client" is placed in tier "apps", and "orders", which it is a part of, in tier "infra"`,
		},
		{
			"a part placed elsewhere first", []oam.ApplicationPolicy{placed("orders-client", "apps"), placed("orders", "infra")},
			`component "orders-client" is placed in tier "apps", and "orders", which it is a part of, in tier "infra"`,
		},
		{
			"a name nobody wrote", []oam.ApplicationPolicy{dependsOn("api", "order")},
			`component "api" depends on unknown component "order"`,
		},
		{
			"a part the model left out", []oam.ApplicationPolicy{dependsOn("orders-config", "api")},
			`references unknown component "orders-config"`,
		},
		{
			"a handler that marks no property",
			[]oam.ApplicationPolicy{{Name: "deliver", Type: "unmarked-delivery", Properties: map[string]any{"of": "orders"}}},
			`references unknown component "orders"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := transformNamed(t, shop, tc.policies)
			wantError(t, err, tc.want)
		})
	}
}
