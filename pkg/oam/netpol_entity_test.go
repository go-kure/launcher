package oam

import (
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// Cilium reads port "0" as every port, so a port that is none is refused.
func TestEntityIngressPolicy_RefusesAPortThatIsNone(t *testing.T) {
	for _, port := range []intstr.IntOrString{
		intstr.FromString("0"), intstr.FromString("00"), intstr.FromString("8080"),
		intstr.FromInt32(0), intstr.FromInt32(70000),
	} {
		config := &entityIngressPolicyConfig{
			PolicyName:  "web-allow-ingress-entity",
			PodSelector: metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}},
			Rules:       []trafficRule{{Ports: []intstr.IntOrString{intstr.FromInt32(8080), port}}},
		}
		objects, err := config.Generate(stack.NewApplication("web", "shop", config))
		if err == nil || !strings.Contains(err.Error(), "web-allow-ingress-entity") {
			t.Errorf("port %q: objects = %d, err = %v, want a refusal naming the policy", port.String(), len(objects), err)
		}
	}
}

// sourceCollector is a Go caller's collector of one component.
type sourceCollector []netpol.TrafficSource

func (c sourceCollector) TrafficSources() []netpol.TrafficSource { return c }
func (sourceCollector) TargetComponentName() string              { return "web" }
func (sourceCollector) BackendPorts() []intstr.IntOrString {
	return []intstr.IntOrString{intstr.FromInt32(80)}
}

// A source that names an entity and also pods is no form: it opens nothing, and
// takes no valid source's rule with it.
func TestBuildTrafficRules_AMixedSourceTakesNoValidRule(t *testing.T) {
	valid := netpol.TrafficSource{CiliumEntity: netpol.CiliumEntityIngress}
	for name, source := range map[string]netpol.TrafficSource{
		"a namespace":           {CiliumEntity: netpol.CiliumEntityIngress, Namespace: "edge"},
		"a pod selector":        {CiliumEntity: netpol.CiliumEntityIngress, PodSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"a": "b"}}},
		"an empty pod selector": {CiliumEntity: netpol.CiliumEntityIngress, PodSelector: &metav1.LabelSelector{}},
		"another entity":        {CiliumEntity: "world"},
	} {
		rules := buildTrafficRules([]trafficSourceCollector{sourceCollector{source}, sourceCollector{valid}})
		named, entity := splitBySourceForm(rules)
		if len(named) != 0 || len(entity) != 1 || len(entity[0].Sources) != 1 || entity[0].Sources[0] != valid {
			t.Errorf("%s: named = %v, entity = %v, want the valid rule alone", name, named, entity)
		}
	}
}
