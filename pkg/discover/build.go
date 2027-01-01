package discover

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	cmv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	storagev1 "k8s.io/api/storage/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	apiregistrationv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
	gwv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/hostname"
	"github.com/go-kure/launcher/pkg/oam"
)

const (
	// IsDefaultStorageClassAnnotation in k8s.io/kubernetes,
	// pkg/apis/storage/util/helpers.go.
	defaultStorageClass = "storageclass.kubernetes.io/is-default-class"
	// BetaIsDefaultStorageClassAnnotation in the same file: Kubernetes still
	// takes it.
	betaDefaultStorageClass = "storageclass.beta.kubernetes.io/is-default-class"
	// IsDefaultSnapshotClassAnnotation in
	// github.com/kubernetes-csi/external-snapshotter, pkg/utils/util.go.
	defaultSnapshotClass = "snapshot.storage.kubernetes.io/is-default-class"
	// DefaultControllerName in github.com/kubernetes/ingress-nginx,
	// internal/ingress/controller/ingressclass/ingressclass.go.
	ingressNginxController = "k8s.io/ingress-nginx"
	// The image of deployments/kubernetes/chart/reloader/values.yaml in
	// github.com/stakater/Reloader, without its registry.
	reloaderImage = "stakater/reloader"
)

// found collects what the classes and facts of a draft are decided from.
type found struct {
	// marked are the classes the cluster shows as the default, by kind: the
	// annotated ones, and every issuer and store, which have no annotation.
	marked  map[string][]int
	regions map[string]bool
}

// version writes the server's minor release.
func (d *Draft) version(server string) {
	// A distribution adds a suffix: "v1.31.4+k3s1".
	release := server
	if i := strings.IndexAny(release, "+-"); i >= 0 {
		release = release[:i]
	}
	v, err := oam.ParseKubernetesVersion(release)
	if err != nil {
		d.note(NoteSkipped, "spec.kubernetesVersion", "",
			fmt.Sprintf("spec.kubernetesVersion is left out: %q is not a server version launcher reads", server))
		return
	}
	d.Profile.Spec.KubernetesVersion = fmt.Sprintf("%d.%d", v.Major, v.Minor)
}

// unread notes what could not be read.
func (d *Draft) unread(unread []Unread) error {
	sorted := slices.Clone(unread)
	slices.SortFunc(sorted, func(a, b Unread) int {
		return cmp.Or(strings.Compare(a.Group, b.Group), strings.Compare(a.Resource, b.Resource), strings.Compare(a.Reason, b.Reason))
	})
	for _, u := range sorted {
		if err := checkText("an unread entry", u.Group, u.Resource); err != nil {
			return err
		}
		what := strings.Trim(u.Group+"/"+u.Resource, "/")
		// The draft then cannot say that no Ingress names a host.
		if what == "networking.k8s.io/ingresses" {
			d.noIngresses = true
		}
		// A client's error text may have several lines; a note has one.
		reason := strings.Join(strings.FieldsFunc(strings.ToValidUTF8(u.Reason, "\ufffd"), unwritable), " ")
		d.note(NoteUnread, "", what, fmt.Sprintf("%s could not be read (%s): the draft lacks what it would show", what, reason))
	}
	return nil
}

// classes writes one class for each instance, the facts the objects show and a
// note for each object that is not read.
func (d *Draft) classes(objects []object) error {
	f := found{marked: map[string][]int{}, regions: map[string]bool{}}
	skipped := map[[2]string]bool{}
	var ingresses []object
	for _, o := range objects {
		var err error
		switch {
		case o.resource < 0:
			skipped[[2]string{o.apiVersion, o.kind}] = true
		case o.kind == storageClass:
			err = d.storageClass(o, &f)
		case o.kind == gateway:
			err = d.gateway(o)
		case o.kind == ingressClass:
			err = d.ingressClass(o, &f)
		case o.kind == clusterIssuer:
			err = d.clusterIssuer(o, &f)
		case o.kind == clusterSecretStore:
			f.marked[o.kind] = append(f.marked[o.kind], d.class(oam.ClusterClass{Name: o.name, Type: o.apiVersion + "/" + o.kind}))
		case o.kind == volumeSnapshotClass:
			err = d.snapshotClass(o, &f)
		case o.kind == deployment:
			err = d.deployment(o)
		case o.kind == ingress:
			ingresses = append(ingresses, o)
		case o.kind == node:
			var n *corev1.Node
			if n, err = decode[corev1.Node](o); err == nil {
				if region := n.Labels[corev1.LabelTopologyRegion]; region != "" {
					f.regions[region] = true
				}
			}
		}
		if err != nil {
			return err
		}
	}
	for _, k := range slices.SortedFunc(maps.Keys(skipped), func(a, b [2]string) int {
		return cmp.Or(strings.Compare(a[0], b[0]), strings.Compare(a[1], b[1]))
	}) {
		what := k[0] + " " + k[1]
		d.note(NoteSkipped, "", what, what+" objects are not read")
	}
	d.defaults(f.marked)
	// After the defaults: an Ingress that names no class is the default's.
	if err := d.ingressHosts(ingresses); err != nil {
		return err
	}
	return d.facts(f.regions)
}

// class appends a class and returns its index.
func (d *Draft) class(c oam.ClusterClass) int {
	d.Profile.Spec.Classes = append(d.Profile.Spec.Classes, c)
	return len(d.Profile.Spec.Classes) - 1
}

func classField(i int, field string) string { return fmt.Sprintf("spec.classes[%d].%s", i, field) }

func (d *Draft) storageClass(o object, f *found) error {
	sc, err := decode[storagev1.StorageClass](o)
	if err != nil {
		return err
	}
	i := d.class(oam.ClusterClass{Name: o.name, Type: o.apiVersion + "/" + o.kind})
	d.driver(i, o.name, sc.Provisioner)
	if sc.Annotations[defaultStorageClass] == "true" || sc.Annotations[betaDefaultStorageClass] == "true" {
		f.marked[o.kind] = append(f.marked[o.kind], i)
	}
	return nil
}

// driver states the storage driver of the class at i, and leaves out one that a
// platform file cannot hold.
func (d *Draft) driver(i int, object, driver string) {
	if driver == "" {
		return
	}
	if err := oam.CheckDriverName(driver); err != nil {
		d.note(NoteSkipped, classField(i, "driver"), object, fmt.Sprintf("the driver of %s is left out: %v", object, err))
		return
	}
	d.Profile.Spec.Classes[i].Driver = driver
}

func (d *Draft) ingressClass(o object, f *found) error {
	ic, err := decode[networkingv1.IngressClass](o)
	if err != nil {
		return err
	}
	c := oam.ClusterClass{Name: o.name, Type: o.apiVersion + "/" + o.kind}
	if ic.Spec.Controller == ingressNginxController {
		c.Controller = oam.IngressControllerNginx
	}
	i := d.class(c)
	// A second ingress-nginx in one cluster runs under a value that starts the
	// same; what it is, a person has to say.
	if c.Controller == "" && strings.HasPrefix(ic.Spec.Controller, ingressNginxController) {
		d.propose(c).controller = true
		d.note(NoteGuess, classField(i, "controller"), o.name,
			"the class's controller value only starts like this program's: check it")
	}
	if ic.Annotations[networkingv1.AnnotationIsDefaultIngressClass] == "true" {
		f.marked[o.kind] = append(f.marked[o.kind], i)
	}
	return nil
}

func (d *Draft) snapshotClass(o object, f *found) error {
	meta, err := decode[metav1.PartialObjectMetadata](o)
	if err != nil {
		return err
	}
	i := d.class(oam.ClusterClass{Name: o.name, Type: o.apiVersion + "/" + o.kind})
	// The driver is a top-level field, which the metadata does not hold.
	if driver, written := o.content["driver"].(string); written && driver == "" {
		d.note(NoteSkipped, classField(i, "driver"), o.name, fmt.Sprintf("the driver of %s is left out: it is empty", o.name))
	} else {
		d.driver(i, o.name, driver)
	}
	if meta.Annotations[defaultSnapshotClass] == "true" {
		f.marked[o.kind] = append(f.marked[o.kind], i)
	}
	return nil
}

func (d *Draft) gateway(o object) error {
	gw, err := decode[gwv1.Gateway](o)
	if err != nil {
		return err
	}
	var hostnames []string
	for _, l := range gw.Spec.Listeners {
		if l.Protocol != gwv1.HTTPProtocolType && l.Protocol != gwv1.HTTPSProtocolType {
			continue
		}
		name := "*"
		if l.Hostname != nil && *l.Hostname != "" {
			name = string(*l.Hostname)
		}
		hostnames = append(hostnames, name)
	}
	if hostnames == nil {
		d.note(NoteSkipped, "", o.ref(), "Gateway "+o.ref()+" has no HTTP or HTTPS listener: no class is written for it")
		return nil
	}
	// A class without hostnames takes every name, the opposite of this Gateway.
	if hostnames = d.hostNames("Gateway "+o.ref(), o.ref(), true, hostnames); len(hostnames) == 0 {
		d.note(NoteSkipped, "", o.ref(), "Gateway "+o.ref()+": a platform file takes no host name of its listeners, so no class is written for it")
		return nil
	}
	c := oam.ClusterClass{
		Name: o.name, Type: o.apiVersion + "/" + o.kind, Namespace: o.namespace, TLS: "gateway",
		Hostnames: hostnames,
	}
	i := d.class(c)
	d.propose(c).trafficFrom = []oam.ClusterTrafficSource{{Namespace: o.namespace}}
	d.note(NoteGuess, classField(i, "trafficFrom"), o.ref(),
		"the Gateway's own namespace: check it, the program that forwards the traffic may run elsewhere")
	if a := gw.Spec.AllowedListeners; a != nil && a.Namespaces != nil && a.Namespaces.From != nil {
		admits := map[gwv1.FromNamespaces]string{
			gwv1.NamespacesFromAll:      "admits other namespaces",
			gwv1.NamespacesFromSelector: "selects namespaces by label and may admit other namespaces",
		}[*a.Namespaces.From]
		if admits != "" {
			d.note(NoteGuess, classField(i, "tls"), o.ref(),
				"allowedListeners "+admits+"; launcher has no tls: listenerSet yet, so tls: gateway is written")
		}
	}
	return nil
}

func (d *Draft) clusterIssuer(o object, f *found) error {
	issuer, err := decode[cmv1.ClusterIssuer](o)
	if err != nil {
		return err
	}
	limits, exact, ok := zones(issuer)
	labels := solverLabels(issuer)
	if err := checkText("a solver's matchLabels", labels...); err != nil {
		return err
	}
	labelled := ""
	if labels != nil {
		labelled = "a solver takes only Certificates with these labels, which zones do not show: " + strings.Join(labels, "; ")
	}
	leftOut := false
	// A class without zones takes every name, the opposite of this issuer.
	if !ok {
		text := "ClusterIssuer " + o.name + ": no dnsNames entry of its solvers lies in their dnsZones, so no class is written for it"
		if labelled != "" {
			text += "; " + labelled
		}
		d.note(NoteSkipped, "", "ClusterIssuer "+o.name, text)
		return nil
	}
	if limits != nil {
		skipped := len(d.Notes)
		if limits = d.hostNames("ClusterIssuer "+o.name, "ClusterIssuer "+o.name, false, limits); len(limits) == 0 {
			d.note(NoteSkipped, "", "ClusterIssuer "+o.name,
				"ClusterIssuer "+o.name+": a platform file takes none of its zones, so no class is written for it")
			return nil
		}
		// hostNames notes each name it left out.
		leftOut = len(d.Notes) > skipped
		// The note on exact names speaks of the zones that are written.
		exact = slices.DeleteFunc(exact, func(name string) bool {
			return !slices.Contains(limits, strings.ToLower(strings.TrimPrefix(name, "*.")))
		})
	}
	c := oam.ClusterClass{Name: o.name, Type: o.apiVersion + "/" + o.kind, Zones: limits}
	// A list that lacks a name the issuer proves would refuse hosts it serves,
	// so it is a person's to switch on. A wider list is stated, with its note:
	// no list at all would be wider still.
	if leftOut {
		c.Zones = nil
	}
	i := d.class(c)
	d.propose(c).signs = signsOf(issuer)
	if leftOut {
		d.propose(c).zones = limits
	}
	f.marked[o.kind] = append(f.marked[o.kind], i)
	if limits != nil {
		text := "zones are taken from the ACME solvers' selectors"
		if len(exact) > 0 {
			text += ". A zone also holds every name below it, " +
				"and these dnsNames entries are one name only: " + strings.Join(exact, ", ")
		}
		if leftOut {
			text += ". A name the platform file does not take is missing, so they are only suggested. " +
				"Without them the class takes every name"
		}
		d.note(NoteGuess, classField(i, "zones"), o.name, text+": check them")
	}
	if labelled != "" {
		d.note(NoteGuess, classField(i, "zones"), o.name, labelled)
	}
	if issuer.Spec.ACME != nil && len(issuer.Spec.ACME.Solvers) == 0 {
		d.note(NoteGuess, classField(i, "zones"), o.name,
			"this ACME issuer has no solver: it serves only names authorized beforehand, and the class takes every name: check it")
	}
	return nil
}

// hostNames are those of names, a Gateway's host names or with wildcard false an
// issuer's zones, that a platform file takes: in lower case, which names the
// same host, sorted and each once. Each other one is left out and noted.
func (d *Draft) hostNames(what, object string, wildcard bool, names []string) []string {
	var kept []string
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		lower := strings.ToLower(name)
		// "*" alone is a listener for any host.
		if (wildcard && name == "*") || hostname.Check(lower, wildcard, false) == nil {
			kept = append(kept, lower)
			continue
		}
		// The name is a cluster object's, not text an author wrote: the note names it.
		d.note(NoteSkipped, "", object, fmt.Sprintf("%s %q: left out, a platform file does not take it: %v",
			what, name, hostname.Check(name, wildcard, false)))
	}
	slices.Sort(kept)
	return slices.Compact(kept)
}

// solverLabels are the matchLabels of the issuer's solvers, one "key=value, ..."
// for each set a Certificate can meet.
func solverLabels(issuer *cmv1.ClusterIssuer) (sets []string) {
	if issuer.Spec.ACME == nil {
		return nil
	}
	for _, solver := range issuer.Spec.ACME.Solvers {
		if solver.Selector == nil || len(solver.Selector.MatchLabels) == 0 {
			continue
		}
		var labels []string
		for key, value := range solver.Selector.MatchLabels {
			labels = append(labels, key+"="+value)
		}
		slices.Sort(labels)
		sets = append(sets, strings.Join(labels, ", "))
	}
	slices.Sort(sets)
	return slices.Compact(sets)
}

// zones are the names an ACME issuer's solvers are limited to, and exact the
// dnsNames among them, which a zone widens. A solver with no such limit takes
// any name, so the issuer then has none. A platform file has no entry for one
// exact name, and no zones at all would hold every name. ok is false where the
// solvers have limits that no name meets.
//
// As in cert-manager's pkg/util/solverpicker, a name must meet both selectors of
// a solver, and a dnsZones entry is compared as it is written, a "*" included.
func zones(issuer *cmv1.ClusterIssuer) (limits, exact []string, ok bool) {
	if issuer.Spec.ACME == nil || len(issuer.Spec.ACME.Solvers) == 0 {
		return nil, nil, true
	}
	for _, solver := range issuer.Spec.ACME.Solvers {
		s := solver.Selector
		if s == nil || len(s.DNSZones)+len(s.DNSNames) == 0 {
			return nil, nil, true
		}
		if len(s.DNSNames) == 0 {
			limits = append(limits, s.DNSZones...)
			continue
		}
		for _, name := range s.DNSNames {
			if len(s.DNSZones) == 0 || inZone(name, s.DNSZones) {
				limits = append(limits, strings.TrimPrefix(name, "*."))
				exact = append(exact, name)
			}
		}
	}
	slices.Sort(limits)
	slices.Sort(exact)
	return slices.Compact(limits), slices.Compact(exact), len(limits) > 0
}

// inZone reports whether name is one of the zones or below one, in any case of
// letters.
func inZone(name string, zones []string) bool {
	name = "." + strings.ToLower(name)
	return slices.ContainsFunc(zones, func(zone string) bool { return strings.HasSuffix(name, "."+strings.ToLower(zone)) })
}

func (d *Draft) deployment(o object) error {
	dep, err := decode[appsv1.Deployment](o)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(dep.Spec.Template.Spec.Containers, func(c corev1.Container) bool { return isReloader(c.Image) }) {
		d.note(NoteGuess, "", o.ref(),
			"Stakater Reloader seen in "+o.ref()+": a platform file has no reloader section yet, so nothing is written")
	}
	return nil
}

// isReloader reports whether image is Stakater Reloader's, from any registry.
func isReloader(image string) bool {
	name, _, _ := strings.Cut(image, "@")
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name = name[:i]
	}
	return name == reloaderImage || strings.HasSuffix(name, "/"+reloaderImage)
}

// defaults marks the default class of each kind where the cluster shows one and
// only one. IngressClasses share their default with Gateways, which mark none.
func (d *Draft) defaults(marked map[string][]int) {
	for _, r := range Resources() {
		at := marked[r.Kind]
		switch {
		case len(at) == 1:
			d.Profile.Spec.Classes[at[0]].Default = true
		case len(at) > 1 && r.Kind != clusterIssuer && r.Kind != clusterSecretStore:
			names := make([]string, len(at))
			for k, i := range at {
				names[k] = d.Profile.Spec.Classes[i].Name
			}
			d.note(NoteGuess, "spec.classes", "", fmt.Sprintf("%d objects of kind %s are marked default (%s): no default is written, state one",
				len(at), r.Kind, strings.Join(names, ", ")))
		}
	}
}

// facts keeps what the nodes and the host names suggest: neither is certain, so
// no fact is stated.
func (d *Draft) facts(regions map[string]bool) error {
	switch names := slices.Sorted(maps.Keys(regions)); len(names) {
	case 0:
	case 1:
		if err := checkText("a region label", names[0]); err != nil {
			return err
		}
		d.region = names[0]
		d.note(NoteGuess, "spec.facts.region", "", "the nodes' "+corev1.LabelTopologyRegion+" label: check it")
	default:
		if err := checkText("a region label", names...); err != nil {
			return err
		}
		d.note(NoteGuess, "spec.facts.region", "",
			"facts.region is left out, the nodes name several: "+strings.Join(names, ", "))
	}
	if domain := commonDomain(d.Profile.Spec.Classes); domain != "" {
		if err := hostname.Check(domain, false, false); err != nil {
			d.note(NoteSkipped, "spec.facts.baseDomain", "", fmt.Sprintf("facts.baseDomain %q is left out, a platform file does not take it: %v", domain, err))
		} else {
			d.baseDomain = domain
			d.note(NoteGuess, "spec.facts.baseDomain", "", "the longest suffix the Gateways' HTTP and HTTPS host names share: check it")
		}
	}
	return nil
}

// commonDomain is the longest suffix of whole labels, two at least, that every
// host name of the classes has, or "".
func commonDomain(classes []oam.ClusterClass) string {
	var common []string
	for _, c := range classes {
		for _, host := range c.Hostnames {
			if host == "*" {
				continue
			}
			labels := strings.Split(strings.TrimPrefix(host, "*."), ".")
			if common == nil {
				common = labels
				continue
			}
			n := 0
			for n < len(common) && n < len(labels) && common[len(common)-1-n] == labels[len(labels)-1-n] {
				n++
			}
			common = common[len(common)-n:]
		}
	}
	if len(common) < 2 {
		return ""
	}
	return strings.Join(common, ".")
}

// apiServerScheme holds the groups a Kubernetes API server serves by itself.
var apiServerScheme = sync.OnceValues(func() (*runtime.Scheme, error) {
	scheme := runtime.NewScheme()
	builder := runtime.NewSchemeBuilder(clientgoscheme.AddToScheme, apiextv1.AddToScheme, apiregistrationv1.AddToScheme)
	return scheme, builder.AddToScheme(scheme)
})

// apis writes one entry for each served kind outside Kubernetes' own groups
// that no class covers, and notes a kind of Resources that is served in other
// versions only.
func (d *Draft) apis(lists []metav1.APIResourceList) error {
	own, err := apiServerScheme()
	if err != nil {
		return errors.Wrap(err, "listing the API server's own groups")
	}
	classes := oam.ClusterProfileSpec{Classes: d.Profile.Spec.Classes}
	entries := map[string]bool{}
	served := map[schema.GroupKind][]string{} // the versions of each kind
	for _, list := range lists {
		if err := checkText("a discovery entry", list.GroupVersion); err != nil {
			return err
		}
		gv, err := schema.ParseGroupVersion(list.GroupVersion)
		if err != nil || gv.Version == "" {
			return errors.Errorf("%q is not the group and version of a discovery entry", list.GroupVersion)
		}
		for _, r := range list.APIResources {
			if r.Kind == "" || strings.Contains(r.Kind+r.Group+r.Version, "/") {
				return errors.Errorf("a resource of %s has no kind, group or version that can be named: %q", list.GroupVersion, r.Name)
			}
			if err := checkText("a discovery entry", r.Kind, r.Name, r.Group, r.Version); err != nil {
				return err
			}
			// A subresource, such as deployments/status.
			if strings.Contains(r.Name, "/") {
				continue
			}
			// A resource names its own group and version where they differ from
			// the list's.
			group, version := cmp.Or(r.Group, gv.Group), cmp.Or(r.Version, gv.Version)
			gk := schema.GroupKind{Group: group, Kind: r.Kind}
			served[gk] = append(served[gk], version)
			entry := group + "/" + version + "/" + r.Kind
			if !own.IsGroupRegistered(group) && !classes.ServesAPI(entry) {
				entries[entry] = true
			}
		}
	}
	d.Profile.Spec.APIs = slices.Sorted(maps.Keys(entries))
	if len(d.Profile.Spec.APIs) == 0 {
		d.Profile.Spec.APIs = nil
	} else {
		d.note(NoteGuess, "spec.apis", "", "found, check: an installed API does not show that a controller acts on it")
	}
	for _, r := range Resources() {
		versions := served[schema.GroupKind{Group: r.Group, Kind: r.Kind}]
		if len(versions) == 0 || slices.Contains(versions, r.Version) {
			continue
		}
		slices.Sort(versions)
		what := r.Group + " " + r.Kind
		d.note(NoteSkipped, "", what, fmt.Sprintf("%s is served only as %s and a draft reads %s: its objects are not read",
			what, strings.Join(slices.Compact(versions), ", "), r.Version))
	}
	return nil
}
