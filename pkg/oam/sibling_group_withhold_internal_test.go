package oam

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A sibling group's members are not wrapped by the ownership wrapper, so the group
// withholds what a member's generation or its objects can repeat of a sensitive
// value itself (go-kure/launcher#2025): the error of a member's own generation, and
// the two refusals that name a member's object.

// refusingDecorator stands for a trait decorator that refuses over what it generated
// and quotes it.
type refusingDecorator struct{ err error }

func (d refusingDecorator) Generate(*stack.Application) ([]*client.Object, error) {
	return nil, d.err
}

// withheldGeneration is the text of a member's generation error the group may not report.
const withheldGeneration = `component "web": a trait refuses the manifests rendered with secretValues; ` +
	`the cause is withheld because it can quote a rendered object, which can repeat a sensitive value; ` +
	`render with placeholder values in values to read it`

// decoratedMember is a member of a group whose own config sensitive was replaced by
// decorator, as a trait replaces it: the layer holds the config before the trait.
func decoratedMember(sensitive SensitiveRenderer, decorator stack.ApplicationConfig) (*stack.Application, *podLayers) {
	m := stack.NewApplication("web", "shop", decorator)
	l := &podLayers{layers: []podLayer{{before: sensitive.(stack.ApplicationConfig), component: Component{Name: "web"}}}}
	return m, l
}

func TestSiblingGroup_WithholdsAMembersGenerationError(t *testing.T) {
	refusal := errors.New("trait refuses object " + wrToken)
	for _, tc := range []struct {
		name      string
		sensitive bool
		want      string
	}{
		{"a member that renders sensitive values", true, withheldGeneration},
		{"a member that renders none", false, refusal.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			own := &sensitiveObjects{build: func(v string) client.Object { return wrConfigMap(v, nil) }, token: wrToken, plain: "plain", sensitive: tc.sensitive}
			first, layers := decoratedMember(own, refusingDecorator{err: refusal})
			other := stack.NewApplication("web", "shop", &ownershipObjectsConfig{objects: []client.Object{wrService("api")}})
			g := &siblingGroupConfig{
				members: []*stack.Application{first, other},
				types:   []string{"a", "b"},
				pods:    podLayerSet{first: layers},
			}
			_, err := g.Generate(nil)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if tc.sensitive && strings.Contains(err.Error(), wrToken) {
				t.Fatalf("the error repeats the value: %v", err)
			}
		})
	}
}

// The member's own failure in the refusal's words is the member's to report, as the
// wrapper reports an application's own.
func TestSiblingGroup_KeepsAMembersOwnFailure(t *testing.T) {
	own := errors.New("component failed with " + wrToken)
	cfg := &failingSensitive{err: own}
	member, layers := decoratedMember(cfg, refusingDecorator{err: errors.New(own.Error())})
	g := &siblingGroupConfig{members: []*stack.Application{member}, types: []string{"a"}, pods: podLayerSet{member: layers}}
	if _, err := g.Generate(nil); !errors.Is(err, own) {
		t.Fatalf("err = %v, want the component's own failure", err)
	}
}

// A member no trait replaced the config of has no layer, and its error is its own
// config's, which that config withholds itself where it has to.
func TestSiblingGroup_ReportsTheErrorOfAMemberNoTraitDecorated(t *testing.T) {
	own := errors.New("component failed with " + wrToken)
	member := stack.NewApplication("web", "shop", &failingSensitive{err: own})
	g := &siblingGroupConfig{members: []*stack.Application{member}, types: []string{"a"}, pods: podLayerSet{}}
	if _, err := g.Generate(nil); !errors.Is(err, own) {
		t.Fatalf("err = %v, want the member's own failure as it came", err)
	}
}

// sensitiveMember is a member whose objects are built from the value wrToken.
func sensitiveMember(build func(string) client.Object, sensitive bool) *stack.Application {
	return stack.NewApplication("web", "shop", &sensitiveObjects{build: build, token: wrToken, plain: "plain", sensitive: sensitive})
}

func plainMember(objects ...client.Object) *stack.Application {
	return stack.NewApplication("web", "shop", &ownershipObjectsConfig{objects: objects})
}

func kindless(v string) client.Object {
	return &unstructured.Unstructured{Object: map[string]any{"metadata": map[string]any{"namespace": "shop", "name": v}}}
}

func TestSiblingGroup_WithholdsTheNameOfAKindlessObject(t *testing.T) {
	const (
		asItCame = `sibling group "web": member "a" generates object "shop/` + wrToken + `" with no kind; set its apiVersion and kind so the group can compare its members' objects`
		withheld = `sibling group "web": member "a" generates an object with no kind (its name is withheld: the member renders sensitive values); set its apiVersion and kind so the group can compare its members' objects`
	)
	for _, tc := range []struct {
		name      string
		sensitive bool
		want      string
	}{
		{"a member that renders sensitive values", true, withheld},
		{"a member that renders none", false, asItCame},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &siblingGroupConfig{
				members: []*stack.Application{sensitiveMember(kindless, tc.sensitive), plainMember(wrService("api"))},
				types:   []string{"a", "b"},
			}
			_, err := g.Generate(nil)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// Only a member the refusal names is read: a sensitive member that generates no
// kindless object leaves the refusal of another as it is.
func TestSiblingGroup_KindlessRefusalOfAPlainMemberStaysAsItCame(t *testing.T) {
	g := &siblingGroupConfig{
		members: []*stack.Application{
			sensitiveMember(func(string) client.Object { return wrService("api") }, true),
			plainMember(kindless(wrToken)),
		},
		types: []string{"a", "b"},
	}
	_, err := g.Generate(nil)
	want := `sibling group "web": member "b" generates object "shop/` + wrToken + `" with no kind; set its apiVersion and kind so the group can compare its members' objects`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestSiblingGroup_WithholdsTheNameOfADoubleGeneratedObject(t *testing.T) {
	const (
		asItCame = `sibling group "web": members "a" and "b" both generate ConfigMap "` + wrToken + `"; exactly one member may`
		withheld = `sibling group "web": members "a" and "b" both generate the same ConfigMap object (name withheld: a member renders sensitive values); exactly one member may`
	)
	build := func(v string) client.Object { return wrConfigMap(v, nil) }
	for _, tc := range []struct {
		name         string
		first, other bool
		want         string
	}{
		{"the first member renders sensitive values", true, false, withheld},
		{"the second member renders sensitive values", false, true, withheld},
		{"both do", true, true, withheld},
		{"neither does", false, false, asItCame},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &siblingGroupConfig{
				members: []*stack.Application{sensitiveMember(build, tc.first), sensitiveMember(build, tc.other)},
				types:   []string{"a", "b"},
			}
			_, err := g.Generate(nil)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// The kind and the API group of an untyped object are whatever was rendered, so a
// refusal that leaves the name out names neither.
func TestSiblingGroup_DoubleGeneratedUntypedObjectNamesNoKind(t *testing.T) {
	build := func(v string) client.Object {
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": v + ".example/v1", "kind": "K" + v,
			"metadata": map[string]any{"name": "x"},
		}}
	}
	g := &siblingGroupConfig{
		members: []*stack.Application{sensitiveMember(build, true), sensitiveMember(build, true)},
		types:   []string{"a", "b"},
	}
	_, err := g.Generate(nil)
	want := `sibling group "web": members "a" and "b" both generate the same object (name withheld: a member renders sensitive values); exactly one member may`
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// A member whose own config a trait replaced is read through the config before the
// trait, as the pod check reads it.
func TestSiblingGroup_ReadsASensitiveMemberBehindADecorator(t *testing.T) {
	build := func(v string) client.Object { return wrConfigMap(v, nil) }
	own := &sensitiveObjects{build: build, token: wrToken, plain: "plain", sensitive: true}
	// The decorator hands out the same objects the own config builds.
	first := stack.NewApplication("web", "shop", &ownershipObjectsConfig{objects: []client.Object{build(wrToken)}})
	layers := &podLayers{layers: []podLayer{{before: own, component: Component{Name: "web"}}}}
	g := &siblingGroupConfig{
		members: []*stack.Application{first, plainMember(build(wrToken))},
		types:   []string{"a", "b"},
		pods:    podLayerSet{first: layers},
	}
	_, err := g.Generate(nil)
	if err == nil || strings.Contains(err.Error(), wrToken) || !strings.Contains(err.Error(), "name withheld") {
		t.Fatalf("err = %v, want a refusal that repeats nothing", err)
	}
}
