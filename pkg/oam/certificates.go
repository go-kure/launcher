package oam

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/kure/pkg/stack"
)

// IngressCertificate is the TLS entry launcher manages on an Ingress: what asks
// cert-manager for a certificate, and whose Secret another Ingress of the same
// host names can name instead of asking for its own.
type IngressCertificate struct {
	// Component is the component whose Ingress it is.
	Component string
	// Ingress is the name of the Ingress object.
	Ingress string
	// Issuer is the ClusterIssuer the Ingress asks.
	Issuer string
	// SecretName is the Secret the entry names.
	SecretName string
	// Hosts are the host names of the entry.
	Hosts []string
	// Written says that the author wrote SecretName. The Ingress then asks for it
	// itself.
	Written bool
	// OtherEntries says that the Ingress has TLS entries beside this one. It then
	// asks for its own, since they ask the same issuer by the same annotation.
	OtherEntries bool
	// OwnAnnotations says that the Ingress carries cert-manager annotations beside
	// the platform's issuer: its certificate is its own, and nobody joins it.
	OwnAnnotations bool
	// Canary says that the Ingress is marked canary. It asks last, so that
	// removing it moves no certificate.
	Canary bool
	// Root says that the Ingress takes "/".
	Root bool
}

// CertificateSharer is implemented by a config that generates an Ingress with a
// managed TLS entry. A config that wraps another one and is no ConfigWrapper
// forwards both methods, or its Ingress keeps its certificate.
type CertificateSharer interface {
	// ManagedCertificate returns the entry, and false where the Ingress has none
	// that asks an issuer of the platform.
	ManagedCertificate() (IngressCertificate, bool)
	// ShareCertificate has the entry name secretName and the Ingress ask for no
	// certificate. Transform calls it after the traits have applied, so what the
	// config generates can change until Transform returns.
	ShareCertificate(secretName string)
}

// certificateSharerOf returns cfg, or the config a ConfigWrapper around it
// holds, as a CertificateSharer.
func certificateSharerOf(cfg stack.ApplicationConfig) (CertificateSharer, bool) {
	if s, ok := cfg.(CertificateSharer); ok {
		return s, true
	}
	if w, ok := cfg.(ConfigWrapper); ok {
		if inner := w.WrappedApplicationConfig(); inner != nil {
			return certificateSharerOf(inner)
		}
	}
	return nil, false
}

// fixed says that the Ingress can name no other Secret than its own.
func (c IngressCertificate) fixed() bool { return c.Written || c.OtherEntries }

// covers says that the certificate of c serves every host name of other.
func (c IngressCertificate) covers(other IngressCertificate) bool {
	return !c.OwnAnnotations && c.Issuer == other.Issuer &&
		!slices.ContainsFunc(other.Hosts, func(h string) bool { return !slices.Contains(c.Hosts, h) })
}

// askingOrder sorts the Ingresses: the one that asks a certificate the others
// can name comes first. Ingress names are unique, so the order of the document
// plays no part.
func askingOrder(a, b IngressCertificate) int {
	first := func(x, y bool) int {
		switch {
		case x == y:
			return 0
		case x:
			return -1
		default:
			return 1
		}
	}
	return cmp.Or(
		first(a.fixed(), b.fixed()),
		first(!a.Canary, !b.Canary),
		cmp.Compare(len(distinct(b.Hosts)), len(distinct(a.Hosts))),
		first(a.Root, b.Root),
		cmp.Compare(a.Component, b.Component),
		cmp.Compare(a.Ingress, b.Ingress),
	)
}

// distinct returns the values once each, sorted.
func distinct(values []string) []string {
	return slices.Compact(slices.Sorted(slices.Values(values)))
}

// shareCertificates has each Ingress whose host names another certificate of
// its issuer covers name that one's Secret and ask for none, and returns a line
// for each host name that is still asked for more than once.
func shareCertificates(cluster *stack.Cluster, componentMap map[string]componentEntry) []string {
	type ingress struct {
		IngressCertificate
		sharer CertificateSharer
	}
	var all []ingress
	walkRoutes(cluster, func(app *stack.Application) {
		sharer, ok := certificateSharerOf(app.Config)
		if !ok {
			return
		}
		cert, ok := sharer.ManagedCertificate()
		if !ok {
			return
		}
		cert.Component = authoredName(componentMap, cert.Component)
		all = append(all, ingress{cert, sharer})
	})
	// A transform with no such Ingress allocates nothing here.
	if len(all) == 0 {
		return nil
	}
	slices.SortFunc(all, func(a, b ingress) int { return askingOrder(a.IngressCertificate, b.IngressCertificate) })

	var asked []IngressCertificate
	for _, i := range all {
		if !i.fixed() && !i.OwnAnnotations {
			if at := slices.IndexFunc(asked, func(c IngressCertificate) bool { return c.covers(i.IngressCertificate) }); at >= 0 {
				i.sharer.ShareCertificate(asked[at].SecretName)
				continue
			}
		}
		asked = append(asked, i.IngressCertificate)
	}

	byHost := map[string][]IngressCertificate{}
	for _, c := range asked {
		for _, host := range distinct(c.Hosts) {
			byHost[host] = append(byHost[host], c)
		}
	}
	var lines []string
	for _, host := range slices.Sorted(maps.Keys(byHost)) {
		if certs := byHost[host]; len(certs) > 1 {
			lines = append(lines, askedTwice(host, certs))
		}
	}
	return lines
}

// askedTwice says that host gets the certificates certs, and what would make
// them one.
func askedTwice(host string, certs []IngressCertificate) string {
	number := "two"
	if len(certs) > 2 {
		number = strconv.Itoa(len(certs))
	}
	ofComponent := map[string]int{}
	for _, c := range certs {
		ofComponent[c.Component]++
	}
	var names, own, entries, hosts []string
	issuers := map[string]bool{}
	written, canaries := false, 0
	for _, c := range certs {
		name := "component " + strconv.Quote(c.Component)
		if c.OwnAnnotations {
			own = append(own, name)
		}
		if c.OtherEntries {
			entries = append(entries, name)
		}
		if ofComponent[c.Component] > 1 {
			name += " (Ingress " + strconv.Quote(c.Ingress) + ")"
		}
		names = append(names, name)
		issuers[c.Issuer] = true
		hosts = append(hosts, c.Hosts...)
		written = written || c.Written
		if c.Canary {
			canaries++
		}
	}
	// One that lists every host name and can be the one asked.
	all := len(distinct(hosts))
	listed := slices.ContainsFunc(certs, func(c IngressCertificate) bool {
		return len(distinct(c.Hosts)) == all && (!c.Canary || canaries == len(certs))
	})

	var steps []string
	if len(own) > 0 {
		steps = append(steps, "remove the other cert-manager annotations of "+strings.Join(distinct(own), " and "))
	}
	if len(issuers) > 1 {
		steps = append(steps, "sign them with one ClusterIssuer")
	}
	if len(entries) > 0 {
		steps = append(steps, "remove the other tls entries of "+strings.Join(distinct(entries), " and "))
	}
	switch {
	case written:
		steps = append(steps, "leave secretName out on all but one of them, and give that one all their hostnames")
	case len(steps) > 0 && listed:
	case canaries > 0 && canaries < len(certs):
		steps = append(steps, "give one that is no canary all their hostnames")
	default:
		steps = append(steps, "give one of them all their hostnames")
	}
	return "hostname " + strconv.Quote(host) + " gets " + number + " certificates (" +
		strings.Join(names, ", ") + "); to make them one, " + strings.Join(steps, ", and ")
}
