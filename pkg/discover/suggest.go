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
	hosts       bool // an Ingress of the class names a host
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
	under := map[int]map[string]map[string]bool{} // class -> wildcard -> its hosts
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
			if rule.Host == "" {
				continue
			}
			d.propose(d.Profile.Spec.Classes[i]).hosts = true
			if wildcard := parentWildcard(rule.Host); wildcard != "" {
				if under[i] == nil {
					under[i] = map[string]map[string]bool{}
				}
				if under[i][wildcard] == nil {
					under[i][wildcard] = map[string]bool{}
				}
				under[i][wildcard][strings.ToLower(rule.Host)] = true
			}
		}
	}
	for _, i := range slices.Sorted(maps.Keys(under)) {
		c := d.Profile.Spec.Classes[i]
		names := d.hostNames("IngressClass "+c.Name, "IngressClass "+c.Name, true, slices.Collect(maps.Keys(under[i])))
		if len(names) == 0 {
			continue
		}
		p := d.propose(c)
		p.hostnames = names
		if len(names) > 1 {
			// The one most hosts lie in; names is sorted, which settles a tie.
			p.preferred = slices.MaxFunc(names, func(a, b string) int { return cmp.Compare(len(under[i][a]), len(under[i][b])) })
		}
		d.note(NoteGuess, classField(i, "hostnames"), c.Name,
			"hostnames are not stated: the Ingresses of this class suggest "+strings.Join(names, ", ")+
				": check them. A package makes its default host from one of them")
	}
	return nil
}
