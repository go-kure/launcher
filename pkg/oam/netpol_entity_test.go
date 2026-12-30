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

// A source that names both forms is merged with neither, so dropping it takes no
// valid rule with it.
func TestTrafficRuleKey_KeepsAMixedSourceApart(t *testing.T) {
	ports := []intstr.IntOrString{intstr.FromInt32(80)}
	key := func(source netpol.TrafficSource) string {
		return trafficRuleKey([]netpol.TrafficSource{source}, ports)
	}
	mixed := key(netpol.TrafficSource{CiliumEntity: netpol.CiliumEntityIngress, Namespace: "edge"})
	for name, source := range map[string]netpol.TrafficSource{
		"the entity":    {CiliumEntity: netpol.CiliumEntityIngress},
		"the namespace": {Namespace: "edge"},
	} {
		if key(source) == mixed {
			t.Errorf("%s: key = %q, the same as the mixed source's", name, mixed)
		}
	}
}

// A source that names an entity and also pods is no form: it opens nothing.
func TestSplitBySourceForm_DropsAMixedSource(t *testing.T) {
	ports := []intstr.IntOrString{intstr.FromInt32(80)}
	for name, source := range map[string]netpol.TrafficSource{
		"a namespace":    {CiliumEntity: netpol.CiliumEntityIngress, Namespace: "edge"},
		"a pod selector": {CiliumEntity: netpol.CiliumEntityIngress, PodSelector: &metav1.LabelSelector{}},
		"another entity": {CiliumEntity: "world"},
	} {
		named, entity := splitBySourceForm([]trafficRule{{Sources: []netpol.TrafficSource{source}, Ports: ports}})
		if len(named) != 0 || len(entity) != 0 {
			t.Errorf("%s: named = %v, entity = %v, want no rule", name, named, entity)
		}
	}
}
