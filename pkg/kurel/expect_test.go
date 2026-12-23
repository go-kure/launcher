package kurel

// The expected results of the two reference packages (go-kure/launcher#2080) and the checker that
// compares a set of Kubernetes objects with them by behaviour. testdata/reference/README.md says what
// is compared. The checker names no launcher label key: it matches each selector against pod labels.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	esv1 "github.com/external-secrets/external-secrets/apis/externalsecrets/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	"sigs.k8s.io/yaml"
)

// referenceExpectation is both the content of an expect.yaml and what the checker reads from a set of
// objects.
type referenceExpectation struct {
	// Uncounted and DefaultStorageClass are inputs of the comparison, not results.
	Uncounted           []string `json:"uncounted,omitempty"`
	DefaultStorageClass string   `json:"defaultStorageClass,omitempty"`

	Objects         map[string]int                        `json:"objects,omitempty"`
	Workloads       map[string]*referenceWorkload         `json:"workloads,omitempty"`
	Services        []referenceService                    `json:"services,omitempty"`
	Routes          []referenceRoute                      `json:"routes,omitempty"`
	Network         map[string]map[string][]referencePeer `json:"network,omitempty"`
	Scrapes         []referenceScrape                     `json:"scrapes,omitempty"`
	ExternalSecrets map[string]referenceExternalSecret    `json:"externalSecrets,omitempty"`
	Report          referenceReport                       `json:"report"`
}

type referenceWorkload struct {
	Kind                  string            `json:"kind"`
	Images                []string          `json:"images,omitempty"`
	Replicas              int               `json:"replicas"`
	Ports                 []int32           `json:"ports,omitempty"`
	Env                   map[string]string `json:"env,omitempty"`
	Mounts                map[string]string `json:"mounts,omitempty"`
	Storage               string            `json:"storage,omitempty"`
	Secrets               []string          `json:"secrets,omitempty"`
	ConfigMaps            []string          `json:"configMaps,omitempty"`
	MissingServiceAccount string            `json:"missingServiceAccount,omitempty"`
}

type referenceService struct {
	Type    string           `json:"type,omitempty"`
	Selects []string         `json:"selects,omitempty"`
	Ports   map[string]int32 `json:"ports,omitempty"`
}

type referenceRoute struct {
	Kind         string   `json:"kind"`
	Parent       string   `json:"parent,omitempty"`
	IngressClass string   `json:"ingressClass,omitempty"`
	Hosts        []string `json:"hosts,omitempty"`
	TLSHosts     []string `json:"tlsHosts,omitempty"`
	Issuer       string   `json:"issuer,omitempty"`
	Backends     []string `json:"backends,omitempty"`
}

// referencePeer is one source that may reach a port. A nil Namespace is the pod's own namespace and
// an empty one is every namespace, so neither map omits an empty value.
type referencePeer struct {
	Anyone    bool              `json:"anyone,omitempty"`
	Namespace map[string]string `json:"namespace"`
	Pods      map[string]string `json:"pods"`
	Other     string            `json:"other,omitempty"`
}

type referenceScrape struct {
	Workload string `json:"workload"`
	Port     int32  `json:"port"`
	Path     string `json:"path"`
}

type referenceExternalSecret struct {
	Store string            `json:"store"`
	Data  map[string]string `json:"data,omitempty"`
}

// referenceReport holds report lines. Only SecretsToCreate follows from objects; the step that adds
// Build compares the other two with its report.
type referenceReport struct {
	SecretsToCreate map[string][]string `json:"secretsToCreate,omitempty"`
	OmittedPolicies []string            `json:"omittedPolicies,omitempty"`
	UnreadInputs    []string            `json:"unreadInputs,omitempty"`
}

type referenceObject struct {
	kind  string
	value any
}

type referenceVMServiceScrape struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              struct {
		Selector  metav1.LabelSelector `json:"selector"`
		Endpoints []struct {
			Port       string              `json:"port,omitempty"`
			TargetPort *intstr.IntOrString `json:"targetPort,omitempty"`
			Path       string              `json:"path,omitempty"`
		} `json:"endpoints"`
	} `json:"spec"`
}

func decodeReference(t *testing.T, manifests []byte) []referenceObject {
	t.Helper()
	var objects []referenceObject
	reader := k8syaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(manifests)))
	for {
		document, err := reader.Read()
		if errors.Is(err, io.EOF) {
			return objects
		}
		if err != nil {
			t.Fatalf("read manifests: %v", err)
		}
		var meta metav1.TypeMeta
		if err := yaml.Unmarshal(document, &meta); err != nil {
			t.Fatalf("decode kind: %v", err)
		}
		if meta.Kind == "" {
			continue
		}
		kinds := map[string]any{
			"Cluster":               &cnpgv1.Cluster{},
			"ConfigMap":             &corev1.ConfigMap{},
			"Deployment":            &appsv1.Deployment{},
			"ExternalSecret":        &esv1.ExternalSecret{},
			"HTTPRoute":             &gatewayv1.HTTPRoute{},
			"Ingress":               &networkingv1.Ingress{},
			"NetworkPolicy":         &networkingv1.NetworkPolicy{},
			"PersistentVolumeClaim": &corev1.PersistentVolumeClaim{},
			"Service":               &corev1.Service{},
			"ServiceAccount":        &corev1.ServiceAccount{},
			"VMServiceScrape":       &referenceVMServiceScrape{},
		}
		// A kind the checker does not know is only counted, which makes it a difference.
		value, known := kinds[meta.Kind]
		if known {
			if err := yaml.UnmarshalStrict(document, value); err != nil {
				t.Fatalf("decode %s: %v", meta.Kind, err)
			}
		}
		objects = append(objects, referenceObject{kind: meta.Kind, value: value})
	}
}

// referencePod is the pods of one workload, as selectors see them.
type referencePod struct {
	key    string
	labels labels.Set
	named  map[string]int32
	facts  *referenceWorkload
}

func (p referencePod) port(target intstr.IntOrString) (int32, bool) {
	if target.Type == intstr.Int {
		return target.IntVal, true
	}
	number, ok := p.named[target.StrVal]
	return number, ok
}

// referenceIndex is what one object of the set says about another.
type referenceIndex struct {
	configMaps map[string]string
	claims     map[string]*corev1.PersistentVolumeClaim
	accounts   map[string]bool
	services   map[string]*corev1.Service
}

func indexReference(objects []referenceObject) referenceIndex {
	index := referenceIndex{
		configMaps: map[string]string{},
		claims:     map[string]*corev1.PersistentVolumeClaim{},
		accounts:   map[string]bool{},
		services:   map[string]*corev1.Service{},
	}
	for _, object := range objects {
		switch v := object.value.(type) {
		case *corev1.ConfigMap:
			keys := slices.Concat(slices.Collect(maps.Keys(v.Data)), slices.Collect(maps.Keys(v.BinaryData)))
			slices.Sort(keys)
			index.configMaps[v.Name] = strings.Join(keys, ",")
		case *corev1.PersistentVolumeClaim:
			index.claims[v.Name] = v
		case *corev1.ServiceAccount:
			index.accounts[v.Name] = true
		case *corev1.Service:
			index.services[v.Name] = v
		}
	}
	return index
}

func (index referenceIndex) configMap(name string) string {
	if keys, ok := index.configMaps[name]; ok {
		return keys
	}
	return "missing " + name
}

func storageClass(name *string, fallback string) string {
	if name == nil {
		return fallback
	}
	return *name
}

func (index referenceIndex) volume(volume corev1.Volume, facts *referenceWorkload, fallback string) string {
	switch {
	case volume.ConfigMap != nil:
		facts.ConfigMaps = append(facts.ConfigMaps, index.configMap(volume.ConfigMap.Name))
		return "configMap " + index.configMap(volume.ConfigMap.Name)
	case volume.Secret != nil:
		facts.Secrets = append(facts.Secrets, volume.Secret.SecretName)
		return "secret " + volume.Secret.SecretName
	case volume.PersistentVolumeClaim != nil:
		claim, ok := index.claims[volume.PersistentVolumeClaim.ClaimName]
		if !ok {
			return "claim that is not in the set"
		}
		var modes []string
		for _, mode := range claim.Spec.AccessModes {
			modes = append(modes, string(mode))
		}
		return fmt.Sprintf("claim %s %s %s", strings.Join(modes, ","),
			storageClass(claim.Spec.StorageClassName, fallback), claim.Spec.Resources.Requests.Storage())
	default:
		return "another volume type"
	}
}

func (index referenceIndex) deployment(deployment *appsv1.Deployment, fallback string, secretKeys map[string][]string) referencePod {
	spec := deployment.Spec.Template.Spec
	facts := &referenceWorkload{Kind: "Deployment", Replicas: 1, Env: map[string]string{}, Mounts: map[string]string{}}
	pod := referencePod{labels: deployment.Spec.Template.Labels, named: map[string]int32{}, facts: facts}
	if deployment.Spec.Replicas != nil {
		facts.Replicas = int(*deployment.Spec.Replicas)
	}
	if name := spec.ServiceAccountName; name != "" && !index.accounts[name] {
		facts.MissingServiceAccount = name
	}
	volumes := map[string]corev1.Volume{}
	for _, volume := range spec.Volumes {
		volumes[volume.Name] = volume
	}
	containers := slices.Clone(spec.Containers)
	for _, container := range spec.InitContainers {
		container.Image = "init:" + container.Image
		containers = append(containers, container)
	}
	for _, container := range containers {
		facts.Images = append(facts.Images, container.Image)
		for _, port := range container.Ports {
			facts.Ports = append(facts.Ports, port.ContainerPort)
			pod.named[port.Name] = port.ContainerPort
		}
		for _, env := range container.Env {
			value := env.Value
			switch from := env.ValueFrom; {
			case from == nil:
			case from.SecretKeyRef != nil:
				name, key := from.SecretKeyRef.Name, from.SecretKeyRef.Key
				value = "secret " + name + "/" + key
				facts.Secrets = append(facts.Secrets, name)
				secretKeys[name] = append(secretKeys[name], key)
			case from.ConfigMapKeyRef != nil:
				keys := index.configMap(from.ConfigMapKeyRef.Name)
				value = "configMap " + keys + "/" + from.ConfigMapKeyRef.Key
				facts.ConfigMaps = append(facts.ConfigMaps, keys)
			default:
				value = "another source"
			}
			facts.Env[env.Name] = value
		}
		for _, source := range container.EnvFrom {
			if ref := source.SecretRef; ref != nil {
				facts.Secrets = append(facts.Secrets, ref.Name)
				facts.Env["envFrom secret "+ref.Name] = source.Prefix
			}
			if ref := source.ConfigMapRef; ref != nil {
				keys := index.configMap(ref.Name)
				facts.ConfigMaps = append(facts.ConfigMaps, keys)
				facts.Env["envFrom configMap "+keys] = source.Prefix
			}
		}
		for _, mount := range container.VolumeMounts {
			facts.Mounts[mount.MountPath] = index.volume(volumes[mount.Name], facts, fallback)
		}
	}
	return pod
}

// databasePod is the pods CloudNativePG runs for a Cluster: they carry the inherited labels and
// listen on the PostgreSQL port.
func databasePod(cluster *cnpgv1.Cluster, fallback string) referencePod {
	facts := &referenceWorkload{
		Kind:     "Cluster",
		Images:   []string{cluster.Spec.ImageName},
		Replicas: cluster.Spec.Instances,
		Ports:    []int32{5432},
		Storage: storageClass(cluster.Spec.StorageConfiguration.StorageClass, fallback) + " " +
			cluster.Spec.StorageConfiguration.Size,
	}
	if bootstrap := cluster.Spec.Bootstrap; bootstrap != nil && bootstrap.InitDB != nil && bootstrap.InitDB.Secret != nil {
		facts.Secrets = []string{bootstrap.InitDB.Secret.Name}
	}
	pod := referencePod{labels: labels.Set{}, named: map[string]int32{}, facts: facts}
	if inherited := cluster.Spec.InheritedMetadata; inherited != nil {
		pod.labels = inherited.Labels
	}
	return pod
}

func sortedUnique[T interface{ ~string | ~int32 }](values []T) []T {
	slices.Sort(values)
	return slices.Compact(values)
}

func selects(selector *metav1.LabelSelector, set labels.Set) bool {
	matcher, err := metav1.LabelSelectorAsSelector(selector)
	return err == nil && matcher.Matches(set)
}

func servicePods(service *corev1.Service, pods []referencePod) []referencePod {
	if len(service.Spec.Selector) == 0 {
		return nil
	}
	var selected []referencePod
	for _, pod := range pods {
		if labels.SelectorFromSet(service.Spec.Selector).Matches(pod.labels) {
			selected = append(selected, pod)
		}
	}
	return selected
}

func targetPort(port corev1.ServicePort) intstr.IntOrString {
	if port.TargetPort == (intstr.IntOrString{}) {
		return intstr.FromInt32(port.Port)
	}
	return port.TargetPort
}

// behind names the pods that answer on a service port, given by number or by name.
func (index referenceIndex) behind(name string, wanted intstr.IntOrString, pods []referencePod) (string, int32) {
	service, ok := index.services[name]
	if !ok {
		return "no such service", 0
	}
	for _, port := range service.Spec.Ports {
		if (wanted.Type == intstr.Int && port.Port != wanted.IntVal) || (wanted.Type == intstr.String && port.Name != wanted.StrVal) {
			continue
		}
		var keys []string
		var number int32
		for _, pod := range servicePods(service, pods) {
			if resolved, ok := pod.port(targetPort(port)); ok {
				keys, number = append(keys, pod.key), resolved
			}
		}
		if len(keys) == 0 {
			return "no pod behind port " + strconv.Itoa(int(port.Port)), 0
		}
		return strings.Join(keys, "+"), number
	}
	return "no service port " + wanted.String(), 0
}

func (index referenceIndex) backend(name string, wanted intstr.IntOrString, path string, pods []referencePod) string {
	key, number := index.behind(name, wanted, pods)
	if number != 0 {
		key += ":" + strconv.Itoa(int(number))
	}
	if path != "" && path != "/" {
		key += " at " + path
	}
	return key
}

func (index referenceIndex) httpRoute(route *gatewayv1.HTTPRoute, pods []referencePod) referenceRoute {
	facts := referenceRoute{Kind: "HTTPRoute"}
	for _, parent := range route.Spec.ParentRefs {
		namespace := route.Namespace
		if parent.Namespace != nil {
			namespace = string(*parent.Namespace)
		}
		facts.Parent += namespace + "/" + string(parent.Name)
	}
	for _, host := range route.Spec.Hostnames {
		facts.Hosts = append(facts.Hosts, string(host))
	}
	for _, rule := range route.Spec.Rules {
		var paths []string
		for _, match := range rule.Matches {
			if match.Path != nil && match.Path.Value != nil {
				paths = append(paths, *match.Path.Value)
			}
		}
		for _, backend := range rule.BackendRefs {
			var port int32
			if backend.Port != nil {
				port = *backend.Port
			}
			facts.Backends = append(facts.Backends,
				index.backend(string(backend.Name), intstr.FromInt32(port), strings.Join(paths, ","), pods))
		}
		if len(rule.Filters) > 0 {
			facts.Backends = append(facts.Backends, "filtered")
		}
	}
	return facts
}

func (index referenceIndex) ingress(ingress *networkingv1.Ingress, pods []referencePod) referenceRoute {
	facts := referenceRoute{Kind: "Ingress", Issuer: ingress.Annotations["cert-manager.io/cluster-issuer"]}
	if ingress.Spec.IngressClassName != nil {
		facts.IngressClass = *ingress.Spec.IngressClassName
	}
	for _, tls := range ingress.Spec.TLS {
		facts.TLSHosts = append(facts.TLSHosts, tls.Hosts...)
	}
	for _, rule := range ingress.Spec.Rules {
		facts.Hosts = append(facts.Hosts, rule.Host)
		if rule.HTTP == nil {
			continue
		}
		for _, path := range rule.HTTP.Paths {
			if path.Backend.Service == nil {
				facts.Backends = append(facts.Backends, "not a service")
				continue
			}
			wanted := intstr.FromInt32(path.Backend.Service.Port.Number)
			if name := path.Backend.Service.Port.Name; name != "" {
				wanted = intstr.FromString(name)
			}
			facts.Backends = append(facts.Backends, index.backend(path.Backend.Service.Name, wanted, path.Path, pods))
		}
	}
	return facts
}

func referenceSource(peer networkingv1.NetworkPolicyPeer) referencePeer {
	var source referencePeer
	matchLabels := func(selector *metav1.LabelSelector) map[string]string {
		if selector == nil {
			return nil
		}
		if len(selector.MatchExpressions) > 0 {
			source.Other = "matchExpressions"
		}
		if selector.MatchLabels == nil {
			return map[string]string{}
		}
		return selector.MatchLabels
	}
	source.Namespace = matchLabels(peer.NamespaceSelector)
	source.Pods = matchLabels(peer.PodSelector)
	if peer.IPBlock != nil {
		source.Other = "ipBlock " + peer.IPBlock.CIDR
	}
	return source
}

func ruleCovers(rule networkingv1.NetworkPolicyIngressRule, pod referencePod, number int32) bool {
	if len(rule.Ports) == 0 {
		return true
	}
	for _, port := range rule.Ports {
		if port.Protocol != nil && *port.Protocol != corev1.ProtocolTCP {
			continue
		}
		if port.Port == nil {
			return true
		}
		first, ok := pod.port(*port.Port)
		last := first
		if port.EndPort != nil {
			last = *port.EndPort
		}
		if ok && first <= number && number <= last {
			return true
		}
	}
	return false
}

// sources lists who may reach a port of a pod under Kubernetes NetworkPolicy semantics.
func sources(policies []*networkingv1.NetworkPolicy, pod referencePod, number int32) []referencePeer {
	anyone := []referencePeer{{Anyone: true}}
	restricted := false
	found := map[string]referencePeer{}
	for _, policy := range policies {
		ingress := len(policy.Spec.PolicyTypes) == 0 || slices.Contains(policy.Spec.PolicyTypes, networkingv1.PolicyTypeIngress)
		if !ingress || !selects(&policy.Spec.PodSelector, pod.labels) {
			continue
		}
		restricted = true
		for _, rule := range policy.Spec.Ingress {
			if !ruleCovers(rule, pod, number) {
				continue
			}
			if len(rule.From) == 0 {
				return anyone
			}
			for _, peer := range rule.From {
				source := referenceSource(peer)
				found[fmt.Sprint(source)] = source
			}
		}
	}
	if !restricted {
		return anyone
	}
	list := []referencePeer{}
	for _, key := range slices.Sorted(maps.Keys(found)) {
		list = append(list, found[key])
	}
	return list
}

func (index referenceIndex) scrapes(scrape *referenceVMServiceScrape, pods []referencePod) []referenceScrape {
	var list []referenceScrape
	for _, name := range slices.Sorted(maps.Keys(index.services)) {
		if !selects(&scrape.Spec.Selector, index.services[name].Labels) {
			continue
		}
		for _, endpoint := range scrape.Spec.Endpoints {
			path := endpoint.Path
			if path == "" {
				path = "/metrics"
			}
			key, number := index.behind(name, intstr.FromString(endpoint.Port), pods)
			list = append(list, referenceScrape{Workload: key, Port: number, Path: path})
		}
	}
	if len(list) == 0 {
		return []referenceScrape{{Workload: "no such service"}}
	}
	return list
}

func externalSecretFacts(secret *esv1.ExternalSecret) (string, referenceExternalSecret) {
	target := secret.Spec.Target.Name
	if target == "" {
		target = secret.Name
	}
	kind := secret.Spec.SecretStoreRef.Kind
	if kind == "" {
		kind = "SecretStore"
	}
	facts := referenceExternalSecret{Store: kind + "/" + secret.Spec.SecretStoreRef.Name, Data: map[string]string{}}
	for _, data := range secret.Spec.Data {
		facts.Data[data.SecretKey] = data.RemoteRef.Key + "#" + data.RemoteRef.Property
	}
	if len(secret.Spec.DataFrom) > 0 {
		facts.Data["dataFrom"] = "not modelled"
	}
	return target, facts
}

// observeReference reads from objects what an expectation states. want gives the two inputs, the name
// of each workload (matched by its first image, never by an object name) and the report lines no
// object shows.
func observeReference(objects []referenceObject, want referenceExpectation) referenceExpectation {
	got := referenceExpectation{
		Uncounted:           want.Uncounted,
		DefaultStorageClass: want.DefaultStorageClass,
		Objects:             map[string]int{},
		Workloads:           map[string]*referenceWorkload{},
		Network:             map[string]map[string][]referencePeer{},
		ExternalSecrets:     map[string]referenceExternalSecret{},
		Report: referenceReport{
			SecretsToCreate: map[string][]string{},
			OmittedPolicies: want.Report.OmittedPolicies,
			UnreadInputs:    want.Report.UnreadInputs,
		},
	}
	index := indexReference(objects)
	secretKeys := map[string][]string{}
	var pods []referencePod
	var policies []*networkingv1.NetworkPolicy
	for _, object := range objects {
		if !slices.Contains(want.Uncounted, object.kind) {
			got.Objects[object.kind]++
		}
		switch v := object.value.(type) {
		case *appsv1.Deployment:
			pods = append(pods, index.deployment(v, want.DefaultStorageClass, secretKeys))
		case *cnpgv1.Cluster:
			pods = append(pods, databasePod(v, want.DefaultStorageClass))
		case *networkingv1.NetworkPolicy:
			policies = append(policies, v)
			if len(v.Spec.Egress) > 0 || slices.Contains(v.Spec.PolicyTypes, networkingv1.PolicyTypeEgress) {
				got.Network["egress"] = map[string][]referencePeer{}
			}
		}
	}

	for i := range pods {
		facts := pods[i].facts
		pods[i].key = strings.Join(facts.Images, "+")
		for key, expected := range want.Workloads {
			if len(facts.Images) > 0 && len(expected.Images) > 0 && expected.Images[0] == facts.Images[0] {
				pods[i].key = key
			}
		}
		for got.Workloads[pods[i].key] != nil {
			pods[i].key += " again"
		}
		facts.Ports = sortedUnique(facts.Ports)
		facts.Secrets = sortedUnique(facts.Secrets)
		facts.ConfigMaps = sortedUnique(facts.ConfigMaps)
		got.Workloads[pods[i].key] = facts
	}
	slices.SortFunc(pods, func(a, b referencePod) int { return strings.Compare(a.key, b.key) })
	for _, pod := range pods {
		got.Network[pod.key] = map[string][]referencePeer{}
		for _, number := range pod.facts.Ports {
			got.Network[pod.key][strconv.Itoa(int(number))] = sources(policies, pod, number)
		}
	}

	for _, object := range objects {
		switch v := object.value.(type) {
		case *corev1.Service:
			facts := referenceService{Ports: map[string]int32{}}
			if v.Spec.Type != corev1.ServiceTypeClusterIP {
				facts.Type = string(v.Spec.Type)
			}
			selected := servicePods(v, pods)
			for _, pod := range selected {
				facts.Selects = append(facts.Selects, pod.key)
			}
			for _, port := range v.Spec.Ports {
				_, number := index.behind(v.Name, intstr.FromInt32(port.Port), pods)
				facts.Ports[strconv.Itoa(int(port.Port))] = number
			}
			got.Services = append(got.Services, facts)
		case *gatewayv1.HTTPRoute:
			got.Routes = append(got.Routes, index.httpRoute(v, pods))
		case *networkingv1.Ingress:
			got.Routes = append(got.Routes, index.ingress(v, pods))
		case *referenceVMServiceScrape:
			got.Scrapes = append(got.Scrapes, index.scrapes(v, pods)...)
		case *esv1.ExternalSecret:
			target, facts := externalSecretFacts(v)
			got.ExternalSecrets[target] = facts
		}
	}

	for _, pod := range pods {
		for _, name := range pod.facts.Secrets {
			if _, stored := got.ExternalSecrets[name]; !stored {
				got.Report.SecretsToCreate[name] = sortedUnique(slices.Clone(secretKeys[name]))
			}
		}
	}
	return got
}

// compareReference reports every difference between the expectation and the objects, each with its
// path.
func compareReference(t *testing.T, want referenceExpectation, objects []referenceObject) []string {
	t.Helper()
	generic := func(value referenceExpectation) any {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("encode expectation: %v", err)
		}
		var out any
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatalf("decode expectation: %v", err)
		}
		return out
	}
	var differences []string
	referenceDiff("", generic(want), generic(observeReference(objects, want)), &differences)
	return differences
}

// referenceDiff walks maps by key and the top-level lists by position; every other value is compared
// whole.
func referenceDiff(path string, want, got any, differences *[]string) {
	show := func(value any) string {
		if value == nil {
			return "nothing"
		}
		data, err := json.Marshal(value)
		if err != nil {
			return err.Error()
		}
		return string(data)
	}
	wantMap, wantIsMap := want.(map[string]any)
	gotMap, gotIsMap := got.(map[string]any)
	wantList, wantIsList := want.([]any)
	gotList, gotIsList := got.([]any)
	switch {
	case wantIsMap && gotIsMap:
		keys := slices.Concat(slices.Collect(maps.Keys(wantMap)), slices.Collect(maps.Keys(gotMap)))
		slices.Sort(keys)
		for _, key := range slices.Compact(keys) {
			child := strings.TrimPrefix(path+"."+key, ".")
			wantValue, inWant := wantMap[key]
			gotValue, inGot := gotMap[key]
			if inWant && inGot {
				referenceDiff(child, wantValue, gotValue, differences)
				continue
			}
			*differences = append(*differences, fmt.Sprintf("%s: want %s, got %s", child, show(wantValue), show(gotValue)))
		}
	case wantIsList && gotIsList && !strings.Contains(path, ".") && len(wantList) == len(gotList):
		for i := range wantList {
			referenceDiff(path+"."+strconv.Itoa(i), wantList[i], gotList[i], differences)
		}
	case show(want) != show(got):
		*differences = append(*differences, fmt.Sprintf("%s: want %s, got %s", path, show(want), show(got)))
	}
}

const referenceDir = "testdata/reference"

func loadReference(t *testing.T, name string) (referenceExpectation, []referenceObject) {
	t.Helper()
	var want referenceExpectation
	data, err := os.ReadFile(filepath.Join(referenceDir, name, "expect.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalStrict(data, &want); err != nil {
		t.Fatalf("%s: decode expect.yaml: %v", name, err)
	}
	manifests, err := os.ReadFile(filepath.Join(referenceDir, name, "helm.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return want, decodeReference(t, manifests)
}

// The notes chart gives its database pods the labels its Service and NetworkPolicy select on. The
// Helm renders differ from the expectation by exactly this; a kurel build must give no difference.
const (
	helmSelectsDatabase = `services.0.selects: want ["app"], got ["app","db"]`
	helmBlocksDatabase  = `network.db.5432: want [{"anyone":true,"namespace":null,"pods":null}], got []`
)

var referenceCases = map[string][]string{
	"hello-web-dev":  nil,
	"hello-web-prod": nil,
	"notes-dev":      {helmSelectsDatabase},
	"notes-prod":     {helmBlocksDatabase, helmSelectsDatabase},
}

func TestReferenceExpectations(t *testing.T) {
	for name, baseline := range referenceCases {
		t.Run(name, func(t *testing.T) {
			want, objects := loadReference(t, name)
			if got := compareReference(t, want, objects); !slices.Equal(got, baseline) {
				t.Errorf("differences:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(baseline, "\n"))
			}
		})
	}
}

// onlyObject returns the one object of a type in the set.
func onlyObject[T any](t *testing.T, objects []referenceObject) T {
	t.Helper()
	var found []T
	for _, object := range objects {
		if value, ok := object.value.(T); ok {
			found = append(found, value)
		}
	}
	if len(found) != 1 {
		t.Fatalf("set holds %d objects of type %T, want 1", len(found), *new(T))
	}
	return found[0]
}

func dropEnv(t *testing.T, objects []referenceObject, name string) {
	t.Helper()
	container := &onlyObject[*appsv1.Deployment](t, objects).Spec.Template.Spec.Containers[0]
	before := len(container.Env)
	container.Env = slices.DeleteFunc(container.Env, func(env corev1.EnvVar) bool { return env.Name == name })
	if len(container.Env) != before-1 {
		t.Fatalf("no env %s to drop", name)
	}
}

func TestReferenceMutations(t *testing.T) {
	mutations := []struct {
		name   string
		in     string
		mutate func(*testing.T, []referenceObject) []referenceObject
		want   []string
	}{
		{
			name: "wrong port", in: "hello-web-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				*onlyObject[*gatewayv1.HTTPRoute](t, objects).Spec.Rules[0].BackendRefs[0].Port = 9090
				return objects
			},
			want: []string{`routes.0.backends: want ["app:8080"], got ["no service port 9090"]`},
		},
		{
			name: "missing env name", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				dropEnv(t, objects, "DATABASE_NAME")
				return objects
			},
			want: []string{`workloads.app.env.DATABASE_NAME: want "app", got nothing`},
		},
		{
			name: "service selecting no pod", in: "hello-web-dev",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				onlyObject[*corev1.Service](t, objects).Spec.Selector = map[string]string{"app": "nobody"}
				return objects
			},
			want: []string{
				`routes.0.backends: want ["app:8080"], got ["no pod behind port 8080"]`,
				`services.0.ports.8080: want 8080, got 0`,
				`services.0.selects: want ["app"], got nothing`,
			},
		},
		{
			name: "policy blocking the metrics collector", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				policy := onlyObject[*networkingv1.NetworkPolicy](t, objects)
				policy.Spec.Ingress = policy.Spec.Ingress[:1]
				return objects
			},
			want: []string{`network.app.8080: want [{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}},{"namespace":{"kubernetes.io/metadata.name":"monitoring"},"pods":{"app.kubernetes.io/name":"vmagent"}}], got [{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}}]`},
		},
		{
			name: "missing Secret read", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				dropEnv(t, objects, "SESSION_SECRET")
				return objects
			},
			want: []string{
				`workloads.app.env.SESSION_SECRET: want "secret notes-app/sessionKey", got nothing`,
				`workloads.app.secrets: want ["notes-app","notes-db"], got ["notes-db"]`,
			},
		},
		{
			name: "rule open to anyone", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				policy := onlyObject[*networkingv1.NetworkPolicy](t, objects)
				policy.Spec.Ingress = append(policy.Spec.Ingress, networkingv1.NetworkPolicyIngressRule{
					Ports: policy.Spec.Ingress[0].Ports,
				})
				return objects
			},
			want: []string{`network.app.8080: want [{"namespace":{"kubernetes.io/metadata.name":"gateway-system"},"pods":{"app.kubernetes.io/name":"envoy"}},{"namespace":{"kubernetes.io/metadata.name":"monitoring"},"pods":{"app.kubernetes.io/name":"vmagent"}}], got [{"anyone":true,"namespace":null,"pods":null}]`},
		},
		{
			name: "claim for one node", in: "notes-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				claim := onlyObject[*corev1.PersistentVolumeClaim](t, objects)
				claim.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}
				return objects
			},
			want: []string{`workloads.app.mounts./var/lib/notes: want "claim ReadWriteMany cephfs 100Gi", got "claim ReadWriteOnce cephfs 100Gi"`},
		},
		{
			name: "a Certificate in the set", in: "hello-web-dev",
			mutate: func(_ *testing.T, objects []referenceObject) []referenceObject {
				return append(objects, referenceObject{kind: "Certificate"})
			},
			want: []string{`objects.Certificate: want nothing, got 1`},
		},
		{
			name: "an egress policy", in: "hello-web-prod",
			mutate: func(t *testing.T, objects []referenceObject) []referenceObject {
				policy := onlyObject[*networkingv1.NetworkPolicy](t, objects)
				policy.Spec.PolicyTypes = append(policy.Spec.PolicyTypes, networkingv1.PolicyTypeEgress)
				return objects
			},
			want: []string{`network.egress: want nothing, got {}`},
		},
	}
	for _, mutation := range mutations {
		t.Run(mutation.name, func(t *testing.T) {
			want, objects := loadReference(t, mutation.in)
			expected := slices.Concat(referenceCases[mutation.in], mutation.want)
			slices.Sort(expected)
			got := compareReference(t, want, mutation.mutate(t, objects))
			slices.Sort(got)
			if !slices.Equal(got, expected) {
				t.Errorf("differences:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(expected, "\n"))
			}
		})
	}
}

// TestReferenceRefusals holds the refusal cases against the hand-written report until a build can run
// them.
func TestReferenceRefusals(t *testing.T) {
	var refusals []struct {
		Name           string   `json:"name"`
		Package        string   `json:"package"`
		Profile        string   `json:"profile"`
		ProfileWithout string   `json:"profileWithout,omitempty"`
		Values         string   `json:"values,omitempty"`
		Set            []string `json:"set,omitempty"`
		Error          string   `json:"error"`
	}
	data, err := os.ReadFile(filepath.Join(referenceDir, "refusals.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.UnmarshalStrict(data, &refusals); err != nil {
		t.Fatalf("decode refusals.yaml: %v", err)
	}
	if len(refusals) != 3 {
		t.Fatalf("refusals.yaml holds %d cases, want 3", len(refusals))
	}
	examples := filepath.Join("..", "..", "docs", "kurel", "examples")
	for _, refusal := range refusals {
		t.Run(refusal.Name, func(t *testing.T) {
			report, err := os.ReadFile(filepath.Join(examples, refusal.Package, "build-report.txt"))
			if err != nil {
				t.Fatal(err)
			}
			flat := strings.Join(strings.Fields(string(report)), " ")
			if refusal.Error == "" || !strings.Contains(flat, refusal.Error) {
				t.Errorf("the report carries no refusal %q", refusal.Error)
			}
			for _, set := range refusal.Set {
				if !strings.Contains(flat, "--set "+set) {
					t.Errorf("the report runs no build with --set %s", set)
				}
			}
			for _, file := range []string{refusal.Profile, refusal.Values} {
				if file == "" {
					continue
				}
				if _, err := os.Stat(filepath.Join(examples, file)); err != nil {
					t.Error(err)
				}
			}
		})
	}
}
