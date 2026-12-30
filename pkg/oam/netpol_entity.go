package oam

import (
	ciliumapi "github.com/cilium/cilium/pkg/policy/api"
	kurecilium "github.com/go-kure/kure/pkg/kubernetes/cilium"
	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// The inbound allowance of a router whose traffic is Cilium's `ingress` entity.
// No NetworkPolicy can name it, so it is a CiliumNetworkPolicy beside the
// NetworkPolicy of the sources a namespace names (go-kure/launcher#2277).

const (
	ingressEntityPolicySuffix = "-allow-ingress-entity"
	// ciliumK8sSource prefixes a label key that names a Kubernetes label.
	ciliumK8sSource = "k8s:"
)

// isPolicyPort says whether port is a port number or a port name. Cilium reads
// "0" as every port, so nothing else may reach a policy.
func isPolicyPort(port intstr.IntOrString) bool {
	if port.Type == intstr.String {
		return len(validation.IsValidPortName(port.StrVal)) == 0
	}
	return len(validation.IsValidPortNum(port.IntValue())) == 0
}

// ingressEntityPolicyName names the entity policy synthesized for owner, a
// component or an external backend Service.
func ingressEntityPolicyName(owner string) string {
	return ShortenNameWithSuffix(owner, ingressEntityPolicySuffix, ShortenLimitSubdomain)
}

// splitBySourceForm divides inbound rules into what a NetworkPolicy can say
// (sources a namespace names) and what only a CiliumNetworkPolicy can (the
// entity). A rule with no source of a form is left out of that form: a
// NetworkPolicy rule with no peer admits everybody. A source naming any other
// entity, or an entity beside a namespace or a pod selector, is left out of
// both.
func splitBySourceForm(rules []trafficRule) (pods, entity []trafficRule) {
	for _, rule := range rules {
		var named, entities []netpol.TrafficSource
		for _, source := range rule.Sources {
			switch {
			case source.CiliumEntity == "":
				named = append(named, source)
			case source.CiliumEntity == netpol.CiliumEntityIngress && source.Namespace == "" && source.PodSelector == nil:
				entities = append(entities, source)
			}
		}
		pods = appendDedupTrafficRules(pods, []trafficRule{{Sources: named, Ports: rule.Ports}})
		entity = appendDedupTrafficRules(entity, []trafficRule{{Sources: entities, Ports: rule.Ports}})
	}
	return pods, entity
}

// entityIngressPolicyConfig is the ApplicationConfig of the generated
// CiliumNetworkPolicy that lets Cilium's `ingress` entity reach the pods of
// PodSelector on the ports of Rules.
type entityIngressPolicyConfig struct {
	// ComponentName and Service are those of backendIngressAllowPolicyConfig:
	// an external backend's policy has no component and names its Service.
	ComponentName string
	Service       string
	PolicyName    string
	PodSelector   metav1.LabelSelector // matchLabels only
	Rules         []trafficRule        // the ports of each; its sources are the entity
}

// ApplyPolicy is a no-op: a synthesized policy has no enforceable policy fields.
func (c *entityIngressPolicyConfig) ApplyPolicy(_ EnvironmentPolicy) error { return nil }

func (c *entityIngressPolicyConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	// Fail closed, as the NetworkPolicy of an external backend does: never a
	// policy that selects every pod of the namespace.
	if !matchLabelsSelectorValid(&c.PodSelector) {
		return nil, nil
	}
	// A key without a source matches a label of any source; a NetworkPolicy
	// selects on Kubernetes labels alone, and so does this.
	labels := make(map[string]string, len(c.PodSelector.MatchLabels))
	for key, value := range c.PodSelector.MatchLabels {
		labels[ciliumK8sSource+key] = value
	}
	spec := &ciliumapi.Rule{
		EndpointSelector: ciliumapi.NewESFromMatchRequirements(labels, nil),
	}
	for _, rule := range c.Rules {
		// One entry per port: a toPorts entry holds at most 40. A rule without
		// ports would open every one.
		var ports ciliumapi.PortRules
		for _, port := range rule.Ports {
			if !isPolicyPort(port) {
				return nil, errors.Errorf("%s: %q is not a port: a number from 1 to 65535 or a port name", c.PolicyName, port.String())
			}
			ports = append(ports, ciliumapi.PortRule{
				Ports: []ciliumapi.PortProtocol{{Port: port.String(), Protocol: ciliumapi.ProtoTCP}},
			})
		}
		if len(ports) == 0 {
			continue
		}
		spec.Ingress = append(spec.Ingress, ciliumapi.IngressRule{
			IngressCommonRule: ciliumapi.IngressCommonRule{
				FromEntities: ciliumapi.EntitySlice{ciliumapi.EntityIngress},
			},
			ToPorts: ports,
		})
	}
	cnp := kurecilium.CreateCiliumNetworkPolicy(c.PolicyName, app.Namespace)
	kurecilium.SetCiliumNetworkPolicySpec(cnp, spec)

	obj := client.Object(cnp)
	return []*client.Object{&obj}, nil
}

func (c *entityIngressPolicyConfig) synthesizedFor() string    { return c.ComponentName }
func (c *entityIngressPolicyConfig) policyName() string        { return c.PolicyName }
func (c *entityIngressPolicyConfig) setPolicyName(name string) { c.PolicyName = name }
