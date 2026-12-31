package discover

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	cmv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	networkingv1 "k8s.io/api/networking/v1"

	"github.com/go-kure/launcher/pkg/oam"
)

const (
	// The directory URLs of Let's Encrypt. Only an issuer that names one of
	// them exactly is taken for it.
	letsEncryptDirectory        = "https://acme-v02.api.letsencrypt.org/directory"
	letsEncryptStagingDirectory = "https://acme-staging-v02.api.letsencrypt.org/directory"
	// The annotation that named an Ingress's class before spec.ingressClassName;
	// controllers still read it.
	legacyIngressClass = "kubernetes.io/ingress.class"
	// The namespace ingress-nginx is installed in by its own manifests.
	ingressNginxNamespace = "ingress-nginx"

	ingressClassType = "networking.k8s.io/v1/IngressClass"
	gatewayType      = "gateway.networking.k8s.io/v1/Gateway"
)

// issuerSigns says who trusts what a ClusterIssuer signs, as far as its object
// shows.
type issuerSigns int

const (
	signsUnknown issuerSigns = iota
	signsPublic
	signsPrivate
	signsStaging
)

func signsOf(issuer *cmv1.ClusterIssuer) issuerSigns {
	switch s := issuer.Spec; {
	case s.ACME != nil && s.ACME.Server == letsEncryptDirectory:
		return signsPublic
	case s.ACME != nil && s.ACME.Server == letsEncryptStagingDirectory:
		return signsStaging
	case s.SelfSigned != nil || s.CA != nil:
		return signsPrivate
	}
	return signsUnknown
}

// classID is what makes two classes of a draft the same one.
type classID struct{ kind, namespace, name string }

// proposal is what the cluster suggests for one class and the draft does not
// state.
type proposal struct {
	signs issuerSigns
	// controller is set for an IngressClass whose controller may be
	// ingress-nginx under a value of its own.
	controller  bool
	trafficFrom []oam.ClusterTrafficSource
	hostnames   []string
	preferred   string
	zones       []string
}

// propose returns the proposal for c, made where there is none.
func (d *Draft) propose(c oam.ClusterClass) *proposal {
	id := classID{c.Type, c.Namespace, c.Name}
	if d.proposals == nil {
		d.proposals = map[classID]*proposal{}
	}
	if d.proposals[id] == nil {
		d.proposals[id] = &proposal{}
	}
	return d.proposals[id]
}

// parentWildcard is the wildcard that holds host, or "" where that would be the
// wildcard of a single label, which is nobody's domain.
func parentWildcard(host string) string {
	host = strings.ToLower(host)
	domain, wildcard := strings.CutPrefix(host, "*.")
	if !wildcard {
		_, domain, _ = strings.Cut(host, ".")
	}
	if !strings.Contains(domain, ".") {
		return ""
	}
	return "*." + domain
}

// ingressHosts suggests the hostnames of each IngressClass class from the hosts
// of the Ingresses that use it.
func (d *Draft) ingressHosts(ingresses []object) error {
	classes := map[string]int{} // IngressClass name -> class
	fallback := ""
	for i, c := range d.Profile.Spec.Classes {
		if c.Type != ingressClassType {
			continue
		}
		classes[c.Name] = i
		if c.Default {
			fallback = c.Name
		}
	}
	counts := map[int]map[string]int{} // class -> wildcard -> hosts
	for _, o := range ingresses {
		ing, err := decode[networkingv1.Ingress](o)
		if err != nil {
			return err
		}
		named := ""
		if ing.Spec.IngressClassName != nil {
			named = *ing.Spec.IngressClassName
		}
		i, ok := classes[cmp.Or(named, ing.Annotations[legacyIngressClass], fallback)]
		if !ok {
			continue
		}
		for _, rule := range ing.Spec.Rules {
			if wildcard := parentWildcard(rule.Host); wildcard != "" {
				if counts[i] == nil {
					counts[i] = map[string]int{}
				}
				counts[i][wildcard]++
			}
		}
	}
	for _, i := range slices.Sorted(maps.Keys(counts)) {
		c := d.Profile.Spec.Classes[i]
		names := d.hostNames("IngressClass "+c.Name, "IngressClass "+c.Name, true, slices.Collect(maps.Keys(counts[i])))
		if len(names) == 0 {
			continue
		}
		p := d.propose(c)
		p.hostnames = names
		if len(names) > 1 {
			// The one most hosts lie in; names is sorted, which settles a tie.
			p.preferred = slices.MaxFunc(names, func(a, b string) int { return cmp.Compare(counts[i][a], counts[i][b]) })
		}
		d.note(NoteGuess, classField(i, "hostnames"), c.Name,
			"hostnames are not stated: the Ingresses of this class suggest "+strings.Join(names, ", ")+
				": check them. A package makes its default host from one of them")
	}
	return nil
}
