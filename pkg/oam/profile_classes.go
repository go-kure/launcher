package oam

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/internal/hostname"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// The parts of a Cluster Profile that state what the cluster serves
// (docs/kurel/design.md §5.1, go-kure/launcher#2074). ParseClusterProfile
// checks them. A transform resolves every class (class.go). `apis`, `classes`
// and `networkPolicies` are also read by the library calls CheckPackageObjects
// (package_build.go) and CanFill (canfill.go, not `networkPolicies`), and
// `apis`, `classes` and `facts` by the `platform.` functions of a package
// (pkg/kurel). `kurel build` and `kurel validate` run the package build, which
// makes all of these calls but CanFill; no command calls that one. A transform
// takes `metrics` as TransformContext.Metrics, which the package build passes, and
// writes <component>-allow-metrics from it.

// The API kinds a class of a Cluster Profile may have.
const (
	storageClassKind       = "storage.k8s.io/v1/StorageClass"
	gatewayKind            = "gateway.networking.k8s.io/v1/Gateway"
	ingressClassKind       = "networking.k8s.io/v1/IngressClass"
	clusterIssuerKind      = "cert-manager.io/v1/ClusterIssuer"
	clusterSecretStoreKind = "external-secrets.io/v1/ClusterSecretStore"
	volumeSnapshotKind     = "snapshot.storage.k8s.io/v1/VolumeSnapshotClass"
)

// networkPolicyKind counts as served only when `apis` names it: an API server
// stores a NetworkPolicy whether or not anything enforces it.
const networkPolicyKind = "networking.k8s.io/v1/NetworkPolicy"

// ciliumNetworkPolicyKind is the API of the policy that lets a Cilium entity in.
const ciliumNetworkPolicyKind = "cilium.io/v2/CiliumNetworkPolicy"

// IngressControllerNginx is the word of the Kubernetes project ingress-nginx in
// the `controller` of an IngressClass class.
const IngressControllerNginx = "ingress-nginx"

// ingressControllers are the words a class's `controller` may be.
var ingressControllers = []string{IngressControllerNginx}

// classType is what one API kind allows a class to state.
type classType struct {
	kind string
	// propertySet groups the types one class property accepts: within a set at
	// most one class is the default. An alias is served by at most one class of
	// each type, so both types of the route set may serve it (resolveClassAlias).
	propertySet string
	settings    []string
}

func classTypes() []classType {
	return []classType{
		{storageClassKind, "storage", []string{"driver"}},
		{gatewayKind, "route", []string{"namespace", "tls", "hostnames", "preferred", "trafficFrom"}},
		{ingressClassKind, "route", []string{"hostnames", "preferred", "certificateHostnames", "trafficFrom", "auth", "controller"}},
		{clusterIssuerKind, "issuer", []string{"zones"}},
		{clusterSecretStoreKind, "store", []string{"keyPattern"}},
		{volumeSnapshotKind, "snapshot", []string{"copyStorageClass", "driver"}},
	}
}

// ServesAPI reports whether the cluster serves the API of one object, given as
// group/version/Kind. An entry of `apis` covers it at its own precision (group,
// group/version or the kind), and so does a class whose type has the same group
// and version. A NetworkPolicy is served only by its exact entry.
func (s ClusterProfileSpec) ServesAPI(api string) bool {
	parts := strings.Split(api, "/")
	if len(parts) != 3 || slices.Contains(parts, "") {
		return false
	}
	if slices.Contains(s.APIs, api) {
		return true
	}
	if api == networkPolicyKind {
		return false
	}
	groupVersion := parts[0] + "/" + parts[1]
	return slices.Contains(s.APIs, parts[0]) || slices.Contains(s.APIs, groupVersion) ||
		slices.ContainsFunc(s.Classes, func(c ClusterClass) bool { return strings.HasPrefix(c.Type, groupVersion+"/") })
}

// validateClusterServes checks what the profile states about the cluster's APIs,
// classes and metrics collector.
func validateClusterServes(spec ClusterProfileSpec) error {
	for i, api := range spec.APIs {
		if parts := strings.Split(api, "/"); len(parts) > 3 || slices.Contains(parts, "") {
			field := fmt.Sprintf("spec.apis[%d]", i)
			return profileValidationError(field, fmt.Sprintf("%s: %q is not a group, group/version or group/version/Kind", field, api))
		}
	}
	if err := validateClusterClasses(spec.Classes); err != nil {
		return err
	}
	if !spec.ServesAPI(ciliumNetworkPolicyKind) {
		for i, c := range spec.Classes {
			for j, s := range c.TrafficFrom {
				if s.CiliumEntity == "" {
					continue
				}
				field := fmt.Sprintf("spec.classes[%d].trafficFrom[%d].ciliumEntity", i, j)
				return profileValidationError(field, fmt.Sprintf(
					"%s: an entity is let in by a CiliumNetworkPolicy: add %q to spec.apis", field, ciliumNetworkPolicyKind))
			}
		}
	}
	switch spec.NetworkPolicies {
	case "":
	case "unenforced":
		if spec.ServesAPI(networkPolicyKind) {
			return profileValidationError("spec.networkPolicies", fmt.Sprintf(
				"spec.networkPolicies: unenforced and the %s entry of spec.apis contradict each other", networkPolicyKind))
		}
	default:
		return profileValidationError("spec.networkPolicies", fmt.Sprintf(
			"spec.networkPolicies: unsupported value %q; the only value is \"unenforced\"", spec.NetworkPolicies))
	}
	if spec.Metrics != nil {
		if len(spec.Metrics.TrafficFrom) == 0 {
			return profileValidationError("spec.metrics.trafficFrom", "spec.metrics.trafficFrom needs at least one source")
		}
		return validateTrafficSources("spec.metrics.trafficFrom", spec.Metrics.TrafficFrom, false)
	}
	return nil
}

// validateClusterClasses checks each class by itself, then the classes against
// each other.
func validateClusterClasses(classes []ClusterClass) error {
	types := classTypes()
	aliases := ClassAliases()
	names := map[[3]string]bool{}
	served := map[[2]string]string{} // class type and alias -> who serves it
	defaults := map[string]string{}  // property set -> its default
	for i, c := range classes {
		at := fmt.Sprintf("spec.classes[%d]", i)
		refuse := func(field, format string, args ...any) error {
			return profileValidationError(at+"."+field, at+"."+field+": "+fmt.Sprintf(format, args...))
		}
		if c.Name == "" {
			return refuse("name", "a class needs a name")
		}
		// An application names a class, and the name goes into the object.
		if err := checkName(c.Name, validation.IsDNS1123Subdomain); err != nil {
			return refuse("name", "%v", err)
		}
		t := slices.IndexFunc(types, func(t classType) bool { return t.kind == c.Type })
		if t < 0 {
			known := make([]string, len(types))
			for k := range types {
				known[k] = types[k].kind
			}
			return refuse("type", "launcher has no class type %q; a class is one of %s", c.Type, strings.Join(known, ", "))
		}
		kind := types[t]
		for _, setting := range c.settings() {
			if !slices.Contains(kind.settings, setting) {
				return refuse(setting, "a class of type %s takes no %s", c.Type, setting)
			}
		}
		if c.Type == gatewayKind {
			if c.Namespace == "" {
				return refuse("namespace", "a Gateway class needs a namespace")
			}
			if err := checkName(c.Namespace, validation.IsDNS1123Label); err != nil {
				return refuse("namespace", "%v", err)
			}
			switch c.TLS {
			case "gateway":
			case "listenerSet":
				return refuse("tls", "listenerSet is not built yet (design §14); write \"tls: gateway\"")
			default:
				return refuse("tls", "a Gateway class needs \"tls: gateway\", got %q", c.TLS)
			}
		}
		for j, host := range c.Hostnames {
			// "*" alone says any host; it is written into no object.
			if host == "*" {
				continue
			}
			if err := hostname.Check(host, true, false); err != nil {
				return refuse(fmt.Sprintf("hostnames[%d]", j), "%v", err)
			}
		}
		for j, host := range c.CertificateHostnames {
			field := fmt.Sprintf("certificateHostnames[%d]", j)
			if host == "*" {
				return refuse(field, "no certificate covers every host: write each host name, or a \"*.\" wildcard")
			}
			if err := hostname.Check(host, true, false); err != nil {
				return refuse(field, "%v", err)
			}
		}
		for j, zone := range c.Zones {
			field := fmt.Sprintf("zones[%d]", j)
			if strings.HasPrefix(zone, "*.") {
				return refuse(field, "a zone holds every name below it: write it without the leading \"*.\"")
			}
			if err := hostname.Check(zone, false, false); err != nil {
				return refuse(field, "%v", err)
			}
		}
		if c.Preferred != "" && (!strings.HasPrefix(c.Preferred, "*.") || !slices.Contains(c.Hostnames, c.Preferred)) {
			return refuse("preferred", "%q is not a wildcard of the class's hostnames", c.Preferred)
		}
		if err := validateTrafficSources(at+".trafficFrom", c.TrafficFrom, true); err != nil {
			return err
		}
		if err := validateClusterAuth(at+".auth", c.Auth); err != nil {
			return err
		}
		if c.Controller != "" && !slices.Contains(ingressControllers, c.Controller) {
			if c.Controller == "nginx" {
				return refuse("controller", "%q is not one launcher knows: write %q for the Kubernetes project of that name; "+
					"the NGINX Ingress Controller of F5 is another program with other settings", c.Controller, IngressControllerNginx)
			}
			return refuse("controller", "%q is not one launcher knows: write %q, or leave the key out (a class with auth needs it)",
				c.Controller, IngressControllerNginx)
		}
		// Only ingress-nginx reads the sign-in annotations: under another
		// controller the application would stay open.
		if c.Auth != nil && c.Controller == "" {
			return refuse("auth", "the class %q names no controller that launcher can sign in with; "+
				"if it runs %s, state controller: %s, else leave auth out", c.Name, IngressControllerNginx, IngressControllerNginx)
		}
		if c.Driver != "" {
			if err := CheckDriverName(c.Driver); err != nil {
				return refuse("driver", "%v", err)
			}
		}
		if err := checkKeyPattern(c.KeyPattern); err != nil {
			return refuse("keyPattern", "%v", err)
		}
		id := [3]string{c.Type, c.Namespace, c.Name}
		if names[id] {
			return refuse("name", "the %s %q is listed twice", c.Type, c.Name)
		}
		names[id] = true

		who := at + " (" + c.Name + ")"
		for _, alias := range c.Serves {
			if !slices.ContainsFunc(aliases, func(a ClassAlias) bool {
				return a.Name == alias && slices.Contains(a.APIKinds, c.Type)
			}) {
				return refuse("serves", "unknown alias %q: %s", alias, aliasesOf(aliases, c.Type))
			}
			key := [2]string{c.Type, alias}
			if other := served[key]; other != "" {
				return refuse("serves", "alias %q is served twice, by %s and %s", alias, other, who)
			}
			served[key] = who
		}
		if c.Default {
			if other := defaults[kind.propertySet]; other != "" {
				return refuse("default", "%s is already the default, and there is one default among the %s classes",
					other, kind.propertySet)
			}
			defaults[kind.propertySet] = who
		}
	}
	// Once every class is read: the StorageClass may stand after the entry.
	for i, c := range classes {
		if c.CopyStorageClass == "" {
			continue
		}
		field := fmt.Sprintf("spec.classes[%d].copyStorageClass", i)
		if !names[[3]string{storageClassKind, "", c.CopyStorageClass}] {
			return profileValidationError(field, fmt.Sprintf("%s: the profile lists no StorageClass %q", field, c.CopyStorageClass))
		}
		// A copy is made from the snapshot, by the snapshot's driver.
		for _, sc := range classes {
			if sc.Type == storageClassKind && sc.Name == c.CopyStorageClass && c.Driver != "" && otherDriver(sc.Driver, c.Driver) {
				return profileValidationError(field, fmt.Sprintf("%s: the StorageClass %q is of driver %s, and this class of driver %s",
					field, sc.Name, sc.Driver, c.Driver))
			}
		}
	}
	return nil
}

// settings names the type settings the class states. A list counts when it is
// written, also when it is empty.
func (c ClusterClass) settings() []string {
	var stated []string
	for _, s := range []struct {
		name    string
		written bool
	}{
		{"namespace", c.Namespace != ""},
		{"tls", c.TLS != ""},
		{"hostnames", c.Hostnames != nil},
		{"preferred", c.Preferred != ""},
		{"certificateHostnames", c.CertificateHostnames != nil},
		{"trafficFrom", c.TrafficFrom != nil},
		{"zones", c.Zones != nil},
		{"keyPattern", c.KeyPattern != ""},
		{"auth", c.Auth != nil},
		{"controller", c.Controller != ""},
		{"copyStorageClass", c.CopyStorageClass != ""},
		{"driver", c.Driver != ""},
	} {
		if s.written {
			stated = append(stated, s.name)
		}
	}
	return stated
}

// aliasesOf says which aliases a class of the type may serve.
func aliasesOf(aliases []ClassAlias, kind string) string {
	var names []string
	for _, a := range aliases {
		if slices.Contains(a.APIKinds, kind) {
			names = append(names, a.Name)
		}
	}
	if len(names) == 0 {
		return kind + " takes no alias"
	}
	return kind + " takes the aliases " + strings.Join(names, ", ")
}

// checkName refuses a value in which problems, one of apimachinery's name rules,
// finds a fault, with the spelling to write where only upper case is at fault.
func checkName(value string, problems func(string) []string) error {
	faults := problems(value)
	if len(faults) == 0 {
		return nil
	}
	if lower := strings.ToLower(value); lower != value && len(problems(lower)) == 0 {
		return errors.Errorf("%q has upper case, which Kubernetes refuses: write %q", value, lower)
	}
	return errors.Errorf("%q is not a name Kubernetes takes: %s", value, strings.Join(faults, "; "))
}

// validateTrafficSources holds a source to the rule the trait setting
// networkPolicy.trafficSources has, a namespace and matchLabels in a
// podSelector, or a Cilium entity alone, and to names and labels that Kubernetes
// takes. entities says whether an entry may name a Cilium entity: a class's
// router may be one, the metrics collector is pods.
func validateTrafficSources(path string, sources []ClusterTrafficSource, entities bool) error {
	for i, s := range sources {
		at := fmt.Sprintf("%s[%d]", path, i)
		refuse := func(field, format string, args ...any) error {
			return profileValidationError(at+"."+field, at+"."+field+": "+fmt.Sprintf(format, args...))
		}
		if s.CiliumEntity != "" {
			switch {
			case !entities:
				return refuse("ciliumEntity", "the metrics collector is pods: name their namespace")
			case s.CiliumEntity != netpol.CiliumEntityIngress:
				return refuse("ciliumEntity", "%q is not an entity launcher takes: the only one is %q", s.CiliumEntity, netpol.CiliumEntityIngress)
			case s.Namespace != "":
				return refuse("ciliumEntity", "an entry names a namespace or a ciliumEntity, not both")
			case s.PodSelector != nil:
				return refuse("podSelector", "a ciliumEntity takes no podSelector")
			}
			continue
		}
		if s.Namespace == "" {
			if entities {
				return refuse("namespace", "a traffic source needs a namespace or a ciliumEntity")
			}
			return refuse("namespace", "a traffic source needs a namespace")
		}
		if err := checkName(s.Namespace, validation.IsDNS1123Label); err != nil {
			return refuse("namespace", "%v", err)
		}
		if s.PodSelector == nil {
			continue
		}
		if s.PodSelector.MatchLabels == nil {
			return refuse("podSelector", "a podSelector needs matchLabels")
		}
		for _, key := range slices.Sorted(maps.Keys(s.PodSelector.MatchLabels)) {
			if faults := validation.IsQualifiedName(key); len(faults) > 0 {
				// Only the prefix of a label key must be in lower case.
				if prefix, name, found := strings.Cut(key, "/"); found {
					if lower := strings.ToLower(prefix) + "/" + name; lower != key && len(validation.IsQualifiedName(lower)) == 0 {
						return refuse("podSelector.matchLabels", "%q has upper case, which Kubernetes refuses: write %q", key, lower)
					}
				}
				return refuse("podSelector.matchLabels", "%q is not a label key Kubernetes takes: %s", key, strings.Join(faults, "; "))
			}
			value := s.PodSelector.MatchLabels[key]
			if faults := validation.IsValidLabelValue(value); len(faults) > 0 {
				return refuse("podSelector.matchLabels", "the value of %q is not a label value Kubernetes takes: %s", key, strings.Join(faults, "; "))
			}
		}
	}
	return nil
}

// authHeaderName is what ingress-nginx takes as a header of the check's answer.
var authHeaderName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// validateClusterAuth checks the sign-in of a class, where it states one. The
// url is an absolute http or https address and takes no query: the groups a
// route allows are added as one. signinURL may be relative and may have one.
func validateClusterAuth(path string, auth *ClusterAuth) error {
	if auth == nil {
		return nil
	}
	refuse := func(field, what string) error {
		return profileValidationError(path+field, path+field+": "+what)
	}
	if auth.URL == "" {
		return refuse(".url", "sign-in needs a url")
	}
	if strings.ContainsAny(auth.URL, " \t\r\n") {
		return refuse(".url", "write the url without spaces")
	}
	// The query the groups are added as would be part of the fragment.
	if strings.Contains(auth.URL, "#") {
		return refuse(".url", "write the url without a fragment")
	}
	if strings.Contains(auth.URL, "?") {
		return refuse(".url", "write the url without a query")
	}
	if u, err := url.Parse(auth.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || strings.Contains(u.Host, "..") {
		return refuse(".url", "write the url as an absolute http or https address")
	}
	if strings.ContainsAny(auth.SigninURL, " \t\r\n") {
		return refuse(".signinURL", "write the url without spaces")
	}
	signin, err := url.Parse(auth.SigninURL)
	if err != nil {
		return refuse(".signinURL", "the sign-in url does not parse")
	}
	// A relative address has no scheme and does not start with "//"; any other
	// address needs a host name.
	if (signin.Scheme != "" || strings.HasPrefix(auth.SigninURL, "//")) && signin.Hostname() == "" {
		return refuse(".signinURL", "the sign-in url has no host name")
	}
	for i, header := range auth.ResponseHeaders {
		field := fmt.Sprintf(".responseHeaders[%d]", i)
		if header == "" {
			return refuse(field, "a header name is not empty")
		}
		if strings.Contains(header, ",") {
			return refuse(field, "write one header in each entry")
		}
		if !authHeaderName.MatchString(header) {
			return refuse(field, fmt.Sprintf("%q is not a header name: write letters, digits, - and _", header))
		}
	}
	return nil
}

// AcceptsHost says whether the class's hostnames hold host, matched as Gateway
// API matches a listener's hostname: "*.example.com" holds every name below
// example.com, at any depth, and not example.com itself; "*" holds every host.
// Case does not count. A wildcard host is held where every name it stands for
// is. checked is false where the class lists no hostname, and accepted is then
// true. It reads the hostnames of a Gateway or an IngressClass class.
func (c ClusterClass) AcceptsHost(host string) (accepted, checked bool) {
	if len(c.Hostnames) == 0 {
		return true, false
	}
	host = strings.ToLower(host)
	for _, name := range c.Hostnames {
		name = strings.ToLower(name)
		if name == "*" || name == host {
			return true, true
		}
		// The wildcard is the whole leftmost label: "*example.com" is none.
		if suffix, wildcard := strings.CutPrefix(name, "*"); wildcard && strings.HasPrefix(suffix, ".") &&
			len(host) > len(suffix) && strings.HasSuffix(host, suffix) {
			return true, true
		}
	}
	return false, true
}

// ProvesHost says whether the class's zones hold host: a zone holds its own name
// and every name below it. Case does not count. A wildcard host is held where
// every name it stands for is. checked is false where the class lists no zone,
// and proved is then true. It reads the zones of a ClusterIssuer class.
func (c ClusterClass) ProvesHost(host string) (proved, checked bool) {
	if len(c.Zones) == 0 {
		return true, false
	}
	name := strings.TrimPrefix(strings.ToLower(host), "*.")
	for _, zone := range c.Zones {
		zone = strings.ToLower(zone)
		if name == zone || strings.HasSuffix(name, "."+zone) {
			return true, true
		}
	}
	return false, true
}

// Fact returns what f states for name, a name of WellKnownFacts or
// "custom.<name>", and false where it states nothing. f may be nil.
func (f *ClusterFacts) Fact(name string) (string, bool) {
	if f == nil {
		return "", false
	}
	if custom, ok := strings.CutPrefix(name, "custom."); ok {
		value, ok := f.Custom[custom]
		return value, ok && value != ""
	}
	value := map[string]string{
		"clusterName": f.ClusterName,
		"environment": f.Environment,
		"region":      f.Region,
		"baseDomain":  f.BaseDomain,
		"provider":    f.Provider,
	}[name]
	return value, value != ""
}

// keyPatternPlaceholders are what a ClusterSecretStore's keyPattern is filled
// with: the application's namespace and name, and the secret's name.
var keyPatternPlaceholders = []string{"{namespace}", "{name}", "{secret}"}

// checkKeyPattern returns what is wrong with a keyPattern: a brace that is no
// part of a placeholder would end up in the key of every secret.
func checkKeyPattern(pattern string) error {
	rest := pattern
	for _, p := range keyPatternPlaceholders {
		// A space, not nothing: the halves left around a placeholder must not
		// join into another one.
		rest = strings.ReplaceAll(rest, p, " ")
	}
	if strings.ContainsAny(rest, "{}") {
		return errors.Errorf("keyPattern %q holds a brace that is not one of the placeholders %s", pattern, strings.Join(keyPatternPlaceholders, ", "))
	}
	return nil
}

// writtenSource is a trafficFrom entry as written, where a value left out and
// one written empty differ.
type writtenSource struct {
	Namespace    *string `yaml:"namespace"`
	CiliumEntity *string `yaml:"ciliumEntity"`
}

// refuseEmptySources refuses a namespace or a ciliumEntity written empty beside
// the other: the entry would name two forms and be read as one.
func refuseEmptySources(path string, sources []writtenSource) error {
	for i, s := range sources {
		for _, setting := range []struct {
			name  string
			value *string
		}{{"namespace", s.Namespace}, {"ciliumEntity", s.CiliumEntity}} {
			if setting.value != nil && *setting.value == "" {
				field := fmt.Sprintf("%s[%d].%s", path, i, setting.name)
				return profileValidationError(field, field+": empty; write a value or leave the key out")
			}
		}
	}
	return nil
}

// refuseEmptySettings refuses a keyPattern, a copyStorageClass, a controller, a
// driver or a trafficFrom value written empty, which the typed decode reads as
// one left out.
func refuseEmptySettings(data []byte) error {
	var written struct {
		Spec struct {
			Classes []struct {
				KeyPattern       *string         `yaml:"keyPattern"`
				CopyStorageClass *string         `yaml:"copyStorageClass"`
				Controller       *string         `yaml:"controller"`
				Driver           *string         `yaml:"driver"`
				TrafficFrom      []writtenSource `yaml:"trafficFrom"`
			} `yaml:"classes"`
			Metrics struct {
				TrafficFrom []writtenSource `yaml:"trafficFrom"`
			} `yaml:"metrics"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(data, &written); err != nil {
		return errors.Wrap(err, "parsing ClusterProfile")
	}
	if err := refuseEmptySources("spec.metrics.trafficFrom", written.Spec.Metrics.TrafficFrom); err != nil {
		return err
	}
	for i, c := range written.Spec.Classes {
		if err := refuseEmptySources(fmt.Sprintf("spec.classes[%d].trafficFrom", i), c.TrafficFrom); err != nil {
			return err
		}
		for _, setting := range []struct {
			name, want string
			value      *string
		}{
			{"keyPattern", "a pattern", c.KeyPattern},
			{"copyStorageClass", "a StorageClass of the profile", c.CopyStorageClass},
			// The class type is not read here, so the hint says which takes it.
			{"controller", strconv.Quote(IngressControllerNginx) + " on an IngressClass", c.Controller},
			{"driver", "the storage driver of the class", c.Driver},
		} {
			if setting.value != nil && *setting.value == "" {
				field := fmt.Sprintf("spec.classes[%d].%s", i, setting.name)
				return profileValidationError(field, field+": empty; write "+setting.want+" or leave the key out")
			}
		}
	}
	return nil
}

// refuseNulls refuses a null value in the fields that state what the cluster
// serves and allows. The typed decode reads a null as a key left out, and drops
// a null list entry: a `podSelector:` with no value would then select every pod
// of the namespace. A null key is refused before this, as the document is read.
func refuseNulls(data []byte) error {
	var written struct {
		Spec struct {
			APIs            yaml.Node `yaml:"apis"`
			Classes         yaml.Node `yaml:"classes"`
			NetworkPolicies yaml.Node `yaml:"networkPolicies"`
			Metrics         yaml.Node `yaml:"metrics"`
			Facts           yaml.Node `yaml:"facts"`
			Policy          yaml.Node `yaml:"policy"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(data, &written); err != nil {
		return errors.Wrap(err, "parsing ClusterProfile")
	}
	spec, seen := &written.Spec, map[*yaml.Node]bool{}
	for _, n := range []*yaml.Node{&spec.APIs, &spec.Classes, &spec.NetworkPolicies, &spec.Metrics, &spec.Facts, &spec.Policy} {
		if null := findNull(n, seen); null != nil {
			return profileValidationError("spec",
				fmt.Sprintf("line %d: null; give it a value or leave the key out", null.Line))
		}
	}
	return nil
}

// findNull returns a null at or under n, or nil. seen ends a cycle of aliases.
func findNull(n *yaml.Node, seen map[*yaml.Node]bool) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if seen[n] {
		return nil
	}
	seen[n] = true
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" {
		return n
	}
	for _, child := range n.Content {
		if null := findNull(child, seen); null != nil {
			return null
		}
	}
	return nil
}

// ClusterClass is one real instance on the cluster: a StorageClass, a Gateway, an
// IngressClass, a ClusterIssuer, a ClusterSecretStore or a VolumeSnapshotClass. A
// field that its type does not take is refused.
type ClusterClass struct {
	// Name is the instance's name on the cluster.
	Name string `yaml:"name" json:"name"`
	// Type is the instance's API kind, as group/version/Kind.
	Type string `yaml:"type" json:"type"`
	// Serves lists the aliases of ClassAliases this class answers.
	Serves []string `yaml:"serves,omitempty" json:"serves,omitempty"`
	// Default marks the class used where a package names none.
	Default bool `yaml:"default,omitempty" json:"default,omitempty"`
	// Namespace is the namespace of a Gateway.
	Namespace string `yaml:"namespace,omitempty" json:"namespace,omitempty"`
	// TLS says who holds a Gateway's certificates: "gateway".
	TLS string `yaml:"tls,omitempty" json:"tls,omitempty"`
	// Hostnames are the host names a Gateway or an IngressClass accepts.
	Hostnames []string `yaml:"hostnames,omitempty" json:"hostnames,omitempty"`
	// Preferred is the wildcard of Hostnames that packages get as their domain.
	Preferred string `yaml:"preferred,omitempty" json:"preferred,omitempty"`
	// CertificateHostnames are the host names the controller of an IngressClass
	// holds a certificate for, which launcher believes. An expose trait whose
	// routed hosts they all cover, and that writes no certificateSecret, writes a
	// TLS entry without a Secret and asks no ClusterIssuer; a secretName or a
	// cert-manager annotation on it is refused. A wildcard covers one label, as
	// in a certificate. They bound no host: Hostnames does.
	CertificateHostnames []string `yaml:"certificateHostnames,omitempty" json:"certificateHostnames,omitempty"`
	// TrafficFrom is where the router of a Gateway or an IngressClass connects from.
	TrafficFrom []ClusterTrafficSource `yaml:"trafficFrom,omitempty" json:"trafficFrom,omitempty"`
	// Zones are the DNS zones a ClusterIssuer can prove.
	Zones []string `yaml:"zones,omitempty" json:"zones,omitempty"`
	// KeyPattern is how the keys of a ClusterSecretStore are named.
	KeyPattern string `yaml:"keyPattern,omitempty" json:"keyPattern,omitempty"`
	// Auth is the external sign-in of an IngressClass. It works only with the
	// ingress-nginx controller, so it needs Controller.
	Auth *ClusterAuth `yaml:"auth,omitempty" json:"auth,omitempty"`
	// Controller names the program behind an IngressClass:
	// IngressControllerNginx, or empty. Auth and the expose trait's redirectTo and
	// stripPath need it, and without it the trait writes no HTTPS redirect
	// annotation.
	Controller string `yaml:"controller,omitempty" json:"controller,omitempty"`
	// CopyStorageClass is the name of the StorageClass, listed in the same
	// profile, that a point-in-time copy takes beside this VolumeSnapshotClass.
	CopyStorageClass string `yaml:"copyStorageClass,omitempty" json:"copyStorageClass,omitempty"`
	// Driver is the storage driver of a StorageClass (its provisioner) or of a
	// VolumeSnapshotClass. A backup takes a snapshot class of the volume's.
	Driver string `yaml:"driver,omitempty" json:"driver,omitempty"`
}

// RemoteKey is the key in a secret store for secret of application in namespace,
// where no key is written: the class's keyPattern filled in, else
// "<application>/<secret>", which is also what the zero class gives.
func (c ClusterClass) RemoteKey(namespace, application, secret string) string {
	if c.KeyPattern == "" {
		return application + "/" + secret
	}
	return strings.NewReplacer("{namespace}", namespace, "{name}", application, "{secret}", secret).Replace(c.KeyPattern)
}

// ClusterAuth is the external sign-in (nginx external auth) of an IngressClass
// class. It works only with the ingress-nginx controller, which reads it from
// annotations, so the class states `controller: ingress-nginx`.
type ClusterAuth struct {
	// URL is the check the controller asks for every request, without a query.
	URL string `yaml:"url" json:"url"`
	// SigninURL is where a request that is not signed in is sent.
	SigninURL string `yaml:"signinURL,omitempty" json:"signinURL,omitempty"`
	// ResponseHeaders are the headers of the check's answer that reach the
	// application.
	ResponseHeaders []string `yaml:"responseHeaders,omitempty" json:"responseHeaders,omitempty"`
}

// ClusterTrafficSource is one source of traffic: a namespace and, optionally,
// pods in it, or, for the router of a class, a Cilium entity.
type ClusterTrafficSource struct {
	Namespace   string              `yaml:"namespace,omitempty" json:"namespace,omitempty"`
	PodSelector *ClusterPodSelector `yaml:"podSelector,omitempty" json:"podSelector,omitempty"`
	// CiliumEntity is Cilium's reserved entity `ingress`, for a router whose
	// traffic carries that identity and comes from no pods. It stands for every
	// Gateway and Ingress Cilium runs. The routes then get a CiliumNetworkPolicy,
	// so spec.apis must list cilium.io/v2/CiliumNetworkPolicy.
	CiliumEntity string `yaml:"ciliumEntity,omitempty" json:"ciliumEntity,omitempty"`
}

// ClusterPodSelector selects pods by their labels.
type ClusterPodSelector struct {
	// MatchLabels is written also when empty: a selector without it is refused.
	MatchLabels map[string]string `yaml:"matchLabels" json:"matchLabels"`
}

// ClusterMetrics says where the cluster's metrics collector connects from.
type ClusterMetrics struct {
	TrafficFrom []ClusterTrafficSource `yaml:"trafficFrom,omitempty" json:"trafficFrom,omitempty"`
}

// ClusterFacts are what is true of a cluster that no object can tell. The fields
// beside Custom are the names of WellKnownFacts.
type ClusterFacts struct {
	ClusterName string `yaml:"clusterName,omitempty" json:"clusterName,omitempty"`
	Environment string `yaml:"environment,omitempty" json:"environment,omitempty"`
	Region      string `yaml:"region,omitempty" json:"region,omitempty"`
	BaseDomain  string `yaml:"baseDomain,omitempty" json:"baseDomain,omitempty"`
	Provider    string `yaml:"provider,omitempty" json:"provider,omitempty"`
	// Custom holds the facts a package author defines.
	Custom map[string]string `yaml:"custom,omitempty" json:"custom,omitempty"`
}
