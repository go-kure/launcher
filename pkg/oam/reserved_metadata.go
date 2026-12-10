package oam

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	cnpgv1 "github.com/cloudnative-pg/cloudnative-pg/api/v1"
	helmv2 "github.com/fluxcd/helm-controller/api/v2"
	kustv1 "github.com/fluxcd/kustomize-controller/api/v1"
	swv1beta1 "github.com/fluxcd/source-watcher/api/v2/v1beta1"
	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// Reserved metadata keys (go-kure/launcher#790). A consumer that keeps label and
// annotation keys to itself names them in TransformContext.ReservedMetadataKeys.
// One check holds every application to the list, and it sits in the ownership
// wrapper (ownedConfig): the transform's last step wraps every application's
// config in one, so the check reads each object as its config generated it,
// whatever wrote the key there: a passthrough or manifests object, a rendered
// chart, a trait's annotations, a component's own property.
//
// It runs before the wrapper's own component label goes on, and before the
// bundle's labels and annotations do (GenerateApplications), so neither stamp is
// ever read. The two labels a config writes itself are exempt as keys:
// appLabelKey and the component label key, which a consumer may well configure
// under a prefix it reserves. The component label's value is held to the
// component's by the wrapper's other check (checkComponentLabel), which reads
// the same places (metadataHolders) but those that reach no pods. An annotation
// launcher wrote from the platform's own input is exempt as a key and value
// pair, which the config states (platformAnnotated), also from under a wrapper
// (platformAnnotationsUnder).

// appLabelKey is the label launcher's own configs put on what they generate,
// valued ComponentLabelValue(component).
const appLabelKey = "app"

// cnpgGroup and cnpgClusterKind name the CloudNativePG Cluster, whose
// spec.inheritedMetadata the operator copies onto every object it creates for
// the cluster.
const (
	cnpgGroup       = "postgresql.cnpg.io"
	cnpgClusterKind = "Cluster"
)

// platformAnnotated is implemented by a config that writes annotations launcher
// took from the platform's own input, not from the document: the ones the
// `expose` rule derives from a ClusterProfile capability, which the `ingress`
// trait carries apart from the authored ones. The reserved-key check passes an
// annotation of the config's objects whose key and value are both in the answer.
// It vouches for a pair, not for a key: the same key with another value is
// checked as authored.
type platformAnnotated interface {
	// PlatformAnnotations returns the annotations the config writes from the
	// platform's input, nil when it writes none.
	PlatformAnnotations() map[string]string
}

// platformAnnotationLayers is how many configs, one under the other, the check
// asks for the platform's annotations (platformAnnotationsUnder). Launcher's own
// configs make one layer: the bound is there to end a chain that has no end, and
// it cuts a finite chain that is longer as well.
const platformAnnotationLayers = 32

// reservedMetadataKeys is TransformContext.ReservedMetadataKeys as the check
// reads it. A nil one reserves nothing.
type reservedMetadataKeys struct {
	exact map[string]struct{}
	// prefixes each end in "/", in sorted order.
	prefixes []string
}

// parseReservedMetadataKeys validates entries and returns them as the check
// reads them, nil for an empty list. An entry is a label or annotation key (a
// Kubernetes qualified name), or a key prefix followed by "/" (a DNS-1123
// subdomain), which reserves every key under that prefix. A repeated entry, or a
// key that a prefix entry already covers, reserves nothing more and is accepted.
func parseReservedMetadataKeys(entries []string) (*reservedMetadataKeys, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	reserved := &reservedMetadataKeys{exact: map[string]struct{}{}}
	for i, entry := range entries {
		if prefix, isPrefix := strings.CutSuffix(entry, "/"); isPrefix {
			if errs := validation.IsDNS1123Subdomain(prefix); len(errs) > 0 {
				return nil, errors.Errorf("invalid TransformContext.ReservedMetadataKeys[%d] %q: the prefix before \"/\": %s", i, entry, strings.Join(errs, "; "))
			}
			if !slices.Contains(reserved.prefixes, entry) {
				reserved.prefixes = append(reserved.prefixes, entry)
			}
			continue
		}
		if errs := validation.IsQualifiedName(entry); len(errs) > 0 {
			return nil, errors.Errorf("invalid TransformContext.ReservedMetadataKeys[%d] %q: neither a key nor a prefix ending in \"/\": %s", i, entry, strings.Join(errs, "; "))
		}
		reserved.exact[entry] = struct{}{}
	}
	slices.Sort(reserved.prefixes)
	return reserved, nil
}

// entryFor returns the entry that reserves key: the key itself, else the prefix
// entry the key starts with.
func (r *reservedMetadataKeys) entryFor(key string) (string, bool) {
	if r == nil {
		return "", false
	}
	if _, ok := r.exact[key]; ok {
		return key, true
	}
	for _, prefix := range r.prefixes {
		if strings.HasPrefix(key, prefix) {
			return prefix, true
		}
	}
	return "", false
}

// checkReserved refuses g when it carries a reserved key the config's owner may
// not set, with ErrReservedMetadataKey. The wrapper runs it on every object its
// config generates and on every object such an object stands for when Flux
// applies it (ownedConfig.check). It reads every place the object holds
// metadata in (metadataHolders):
//
//   - the object's own labels and annotations;
//   - the pod template's, on a kind that has one (podTemplateKinds): they become
//     the metadata of the pods;
//   - a CronJob's job template's: they become the metadata of its Jobs;
//   - what an operator hands on (operatorMetadataKinds), which is not metadata
//     of an object launcher writes: a CloudNativePG Cluster's
//     spec.inheritedMetadata, a Pooler's pod template, spec.podMetadata of the
//     Prometheus operator's pod-running kinds, the moverPodLabels of a VolSync
//     mover, the pod template of a cert-manager issuer's HTTP01 solvers, a
//     Gateway's spec.infrastructure, and spec.commonMetadata of a Flux
//     Kustomization, HelmRelease and ResourceSet;
//   - what an operator copies onto objects it creates that are no pods
//     (operatorMetadataKinds, noPods): a solver's Ingress template and HTTPRoute
//     labels, a Certificate's and an ExternalSecret's Secret template, the
//     Service, ServiceAccount and VolumeSnapshot templates of a CloudNativePG
//     Cluster and a Pooler, the metadata of a ClusterExternalSecret's
//     ExternalSecrets, a HelmRelease's chart template, spec.commonMetadata of an
//     ArtifactGenerator and a FluxInstance, the Service annotations of a VolSync
//     mover, a StatefulSet's volume claim templates.
//
// A key that is a string map's key is read whatever its value. On a HelmRelease
// it also reads spec.values, the values Flux hands to the chart it renders
// (inHelmValues, go-kure/launcher#1857): any map key in the tree but those of a
// selector map. Nothing else is read: not values an authored valuesFrom entry
// reads, whatever object it names, a ConfigMap or a Secret a trait of the
// document generates included (the helm component's own values ConfigMap and
// Secret are read before they move, LoweringContext.CheckHelmValues), and not
// what a chart that Flux installs renders in the cluster from its own templates.
func (o *ownedConfig) checkReserved(g generatedObject) error {
	platform := platformAnnotationsUnder(o.inner)
	// What a refusal says of the object, whichever of its metadata holds the key.
	refusal := ReservedMetadataKeyError{
		Component: o.component,
		Kind:      schema.GroupKind{Group: g.group, Kind: g.kind},
		Namespace: g.obj.GetNamespace(),
		Name:      g.obj.GetName(),
		Object:    g.where,
	}
	for _, h := range metadataHolders(g.group, g.kind) {
		all, err := h.held(g.content)
		if err != nil {
			return errors.Errorf("reserved metadata keys: %s: %w", g.where, err)
		}
		// The platform's own annotations are exempt on the object's metadata only.
		var exempt []map[string]string
		if h.in == ReservedKeyInObjectMetadata {
			exempt = platform
		}
		for _, held := range all {
			if err := o.checkReservedHolder(held, refusal, h.in, exempt); err != nil {
				return err
			}
		}
	}
	if g.group == helmGroup && g.kind == helmv2.HelmReleaseKind {
		spec, _, err := objectField(g.content, "spec")
		if err != nil {
			return errors.Errorf("reserved metadata keys: %s: %w", g.where, err)
		}
		if path, key, entry, found := o.reserved.inHelmValues(spec["values"], "spec.values"); found {
			refusal.Holder, refusal.Path, refusal.Key, refusal.Entry = ReservedKeyInHelmValues, path, key, entry
			return &refusal
		}
	}
	return nil
}

// helmValuesSelectors name the maps of a Helm values tree the reserved keys are
// not read in. By the Kubernetes field each is named after, a map right under
// one selects by labels (of nodes, of pods) and sets none, and a chart that
// selects by a label the platform reserves is no chart that sets it.
var helmValuesSelectors = []string{"nodeSelector", "matchLabels"}

// inHelmValues returns the first reserved key in values, a Helm values tree as
// JSON decodes it, read depth first in key order: at is where values is, and
// path where the map that holds the key is (at, its map keys and its list
// indexes: "spec.values.extraDeploy[0].metadata.labels"). A values tree has no
// schema, so any map key in it is read, wherever it is, but the keys of a map
// right under a key helmValuesSelectors names; what that map holds below its
// keys is read like the rest. A value is not read: a reserved key that is a
// string in the tree sets nothing. Every key of a map is read before any map
// below it, the keys of one map and the elements of a list in order, so the
// key a refusal names is the same on every run.
//
// It serves both checks of a values tree: the ownership wrapper's of a
// HelmRelease's spec.values (checkReserved), and the helm component's of its
// authored values and secretValues before they move out of the HelmRelease
// (LoweringContext.CheckHelmValues). Neither prints a value it reads.
func (r *reservedMetadataKeys) inHelmValues(values any, at string) (path, key, entry string, found bool) {
	if r == nil {
		return "", "", "", false
	}
	return r.inHelmValuesBelow(values, at, false)
}

// inHelmValuesBelow is inHelmValues of values at at, where selector says values
// is the map right under a selector key, whose own keys are not read.
func (r *reservedMetadataKeys) inHelmValuesBelow(values any, at string, selector bool) (path, key, entry string, found bool) {
	switch v := values.(type) {
	case map[string]any:
		keys := slices.Sorted(maps.Keys(v))
		if !selector {
			for _, k := range keys {
				if entry, reserved := r.entryFor(k); reserved {
					return at, k, entry, true
				}
			}
		}
		for _, k := range keys {
			_, isMap := v[k].(map[string]any)
			below := isMap && slices.Contains(helmValuesSelectors, k)
			if path, key, entry, found = r.inHelmValuesBelow(v[k], at+"."+k, below); found {
				return path, key, entry, true
			}
		}
	case []any:
		for i, element := range v {
			if path, key, entry, found = r.inHelmValuesBelow(element, fmt.Sprintf("%s[%d]", at, i), false); found {
				return path, key, entry, true
			}
		}
	}
	return "", "", "", false
}

// CheckHelmValues refuses a key the consumer reserved
// (TransformContext.ReservedMetadataKeys) in values, a Helm values tree the
// component being lowered authored under property (`values`, `secretValues`),
// with a *ReservedMetadataKeyError (go-kure/launcher#1857). A lowering rule
// that moves the tree out of the HelmRelease it emits, into a ConfigMap or a
// Secret the HelmRelease reads through valuesFrom, calls it first: the
// ownership wrapper reads only the HelmRelease's own spec.values.
//
// The refusal names the component and the HelmRelease's kind, and no object
// name, which a rule resolves after its last refusal; Path is the authored one
// ("values.podLabels"). It holds no value of the tree. A context the transform
// did not build carries no list, and nothing is refused there.
//
// The tree is read in its JSON form, as the ConfigMap, the Secret and the
// HelmRelease carry it, so a map of another type a Go caller hands over
// (map[string]string) is read too. A tree that does not encode as JSON is
// refused, without the encoder's error, which could quote a value.
func (l LoweringContext) CheckHelmValues(property string, values any) error {
	if l.reserved == nil {
		return nil
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return errors.Errorf("%s: the tree does not encode as JSON", property)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return errors.Errorf("%s: the tree does not read back as JSON", property)
	}
	path, key, entry, found := l.reserved.inHelmValues(tree, property)
	if !found {
		return nil
	}
	refusal := &ReservedMetadataKeyError{
		Kind:   schema.GroupKind{Group: helmGroup, Kind: helmv2.HelmReleaseKind},
		Object: helmv2.HelmReleaseKind,
		Holder: ReservedKeyInHelmValues,
		Path:   path,
		Key:    key,
		Entry:  entry,
	}
	if l.Component != nil {
		refusal.Component = l.Component.Name
	}
	return refusal
}

// platformAnnotationsUnder returns what cfg and every config under it vouch for
// (platformAnnotated), one answer per layer that has any. It looks under each
// wrapper that says it wraps (ConfigWrapper), down to the config UnwrapConfig
// returns, so a wrapper around the config that writes the platform's annotations
// does not hide them, and needs no method of its own to hand them on. A wrapper
// that is no ConfigWrapper ends the walk: what it wraps is not read.
//
// The walk runs inside Generate on configs a caller wrote, so it ends on any
// chain: at a layer that is nil, a typed nil included, which it calls no method
// of, and after platformAnnotationLayers layers, whatever the chain: wrappers
// that say they wrap themselves or each other, and a finite chain that is longer.
// What it has read by then counts, and a pair stated below is checked as authored.
func platformAnnotationsUnder(cfg stack.ApplicationConfig) []map[string]string {
	var platform []map[string]string
	for range platformAnnotationLayers {
		if isNullValue(cfg) {
			break
		}
		if p, ok := cfg.(platformAnnotated); ok {
			if pairs := p.PlatformAnnotations(); len(pairs) > 0 {
				platform = append(platform, pairs)
			}
		}
		w, ok := cfg.(ConfigWrapper)
		if !ok {
			break
		}
		cfg = w.WrappedApplicationConfig()
	}
	return platform
}

// checkReservedHolder checks the labels and annotations held holds, which is
// an object's metadata, a pod template's, or metadata an operator hands on: in
// says which. refusal says the owner and the object, and is returned with the
// key, where it is and the entry that reserves it filled in (a
// *ReservedMetadataKeyError). platform holds the annotation pairs that are
// exempt, on an object's own metadata only: a pair any of its layers states.
func (o *ownedConfig) checkReservedHolder(held heldMetadata, refusal ReservedMetadataKeyError, in ReservedKeyHolder, platform []map[string]string) error {
	refusal.Holder = in
	labels, _, err := objectField(held.metadata, "labels")
	if err != nil {
		return errors.Errorf("reserved metadata keys: %s: %s%w", refusal.Object, in.prefix(), err)
	}
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		if key == appLabelKey || key == o.labelKey {
			continue
		}
		if entry, ok := o.reserved.entryFor(key); ok {
			refusal.Path, refusal.Key, refusal.Entry = held.labels, key, entry
			return &refusal
		}
	}
	annotations, _, err := objectField(held.metadata, "annotations")
	if err != nil {
		return errors.Errorf("reserved metadata keys: %s: %s%w", refusal.Object, in.prefix(), err)
	}
	for _, key := range slices.Sorted(maps.Keys(annotations)) {
		if got, isString := annotations[key].(string); isString && slices.ContainsFunc(platform, func(pairs map[string]string) bool {
			want, isPlatform := pairs[key]
			return isPlatform && got == want
		}) {
			continue
		}
		if entry, ok := o.reserved.entryFor(key); ok {
			refusal.Annotation, refusal.Path, refusal.Key, refusal.Entry = true, held.annotations, key, entry
			return &refusal
		}
	}
	return nil
}

// ReservedMetadataKeyError is the refusal of one label or annotation key the
// consumer reserved (TransformContext.ReservedMetadataKeys), on an object an
// application generated (go-kure/launcher#790). It says whose object it is,
// which object, where on it the key is, and the entry that reserves it.
//
// Generation returns it, on its own or wrapped, so it is found with errors.As.
// It answers to ErrReservedMetadataKey under errors.Is, which it unwraps to.
//
// One refusal is withheld: of an object that can repeat a sensitive value, when
// the render without those values is not refused in the same words
// (SensitiveRenderer, go-kure/launcher#1784). It holds Component, Entry and,
// for an object of a type the decode knows, Kind. Every other field is zero and
// says nothing of the object, Holder and Annotation included, and Error returns
// a text that names neither the object nor the key.
type ReservedMetadataKeyError struct {
	// Component is the component that owns the object. It is empty for an object
	// of an application the document as a whole owns (a generated source several
	// components share), which the text calls "the document".
	Component string
	// Kind is the object's group and kind: the ones it states, else, for a typed
	// object of a kind the check reads more than the metadata of, its Go type's.
	// It is zero for any other typed object that states no kind.
	Kind schema.GroupKind
	// Namespace is the object's namespace as it was generated, empty when the
	// object states none. The text does not print it.
	Namespace string
	// Name is the object's name. For a key on a member of a list envelope, Kind,
	// Namespace and Name are the member's.
	Name string
	// Object is the object as the text names it: `Ingress "web-ingress"`, with
	// the Go type in place of the kind when Kind is zero.
	Object string
	// Holder says which metadata of the object holds the key.
	Holder ReservedKeyHolder
	// Path is where the labels or the annotations that hold the key are on the
	// object ("metadata.labels", "spec.template.metadata.annotations"), with
	// the element's index where they are in a list
	// ("spec.acme.solvers[1].http01.ingress.podTemplate.metadata.labels"). The
	// text prints it only there, where Holder alone does not say which.
	Path string
	// Annotation says the key is an annotation's. It is a label's otherwise.
	Annotation bool
	// Key is the key that may not be set.
	Key string
	// Entry is the entry of the consumer's list that reserves Key: Key itself,
	// or a prefix ending in "/" that Key is under.
	Entry string
	// withheld is the text of a refusal that is withheld, empty otherwise.
	withheld string
}

// ReservedKeyHolder says which metadata of an object holds the key a
// ReservedMetadataKeyError refuses. Its value is what the text prints before
// "label" or "annotation".
type ReservedKeyHolder string

const (
	// ReservedKeyInObjectMetadata is the object's own metadata.labels or
	// metadata.annotations.
	ReservedKeyInObjectMetadata ReservedKeyHolder = ""
	// ReservedKeyInPodTemplate is the metadata of the object's pod template,
	// which becomes the metadata of its pods: a workload's, a PodTemplate's, a
	// CloudNativePG Pooler's.
	ReservedKeyInPodTemplate ReservedKeyHolder = "pod template"
	// ReservedKeyInJobTemplate is spec.jobTemplate.metadata of a CronJob, which
	// becomes the metadata of every Job the CronJob creates.
	ReservedKeyInJobTemplate ReservedKeyHolder = "job template"
	// ReservedKeyInInheritedMetadata is spec.inheritedMetadata of a
	// CloudNativePG Cluster, which the operator copies onto every object it
	// creates for the cluster.
	ReservedKeyInInheritedMetadata ReservedKeyHolder = "spec.inheritedMetadata"
	// ReservedKeyInPodMetadata is spec.podMetadata of a Prometheus, a
	// PrometheusAgent, an Alertmanager or a ThanosRuler, which the operator
	// puts on the pods it creates for the object.
	ReservedKeyInPodMetadata ReservedKeyHolder = "spec.podMetadata"
	// ReservedKeyInMoverPodLabels is moverPodLabels of a mover of a VolSync
	// ReplicationSource or ReplicationDestination (spec.restic.moverPodLabels
	// and its like), which the operator puts on the pods that move the data.
	// It holds labels only.
	ReservedKeyInMoverPodLabels ReservedKeyHolder = "mover pod"
	// ReservedKeyInSolverPodTemplate is podTemplate.metadata of an HTTP01
	// solver of a cert-manager Issuer or ClusterIssuer
	// (spec.acme.solvers[].http01.ingress.podTemplate.metadata, and the same
	// under gatewayHTTPRoute), which cert-manager puts on the pods that answer
	// the challenge.
	ReservedKeyInSolverPodTemplate ReservedKeyHolder = "solver pod template"
	// ReservedKeyInInfrastructure is spec.infrastructure of a Gateway, whose
	// labels and annotations the controller applies to what it creates for the
	// Gateway, which may be pods.
	ReservedKeyInInfrastructure ReservedKeyHolder = "spec.infrastructure"
	// ReservedKeyInCommonMetadata is spec.commonMetadata of a Flux
	// Kustomization or HelmRelease, whose labels and annotations the controller
	// puts on every object it applies or renders, and of a ResourceSet, which
	// the Flux Operator puts on every object it generates; and of an
	// ArtifactGenerator and a FluxInstance, whose labels and annotations go onto
	// the ExternalArtifacts it generates and the objects of the Flux
	// installation, which are no pods.
	ReservedKeyInCommonMetadata ReservedKeyHolder = "spec.commonMetadata"

	// The holders below reach objects an operator creates that are no pods.

	// ReservedKeyInSolverIngressTemplate is ingressTemplate.metadata of an
	// HTTP01 solver by Ingress of a cert-manager Issuer or ClusterIssuer
	// (spec.acme.solvers[].http01.ingress.ingressTemplate.metadata), which
	// cert-manager puts on the Ingress that answers the challenge.
	ReservedKeyInSolverIngressTemplate ReservedKeyHolder = "solver ingress template"
	// ReservedKeyInSolverHTTPRoute is the labels of an HTTP01 solver on a
	// Gateway of a cert-manager Issuer or ClusterIssuer
	// (spec.acme.solvers[].http01.gatewayHTTPRoute.labels), which cert-manager
	// puts on the HTTPRoute that answers the challenge. It holds labels only.
	ReservedKeyInSolverHTTPRoute ReservedKeyHolder = "solver HTTPRoute"
	// ReservedKeyInSecretTemplate is the template of the Secret an operator
	// creates: a cert-manager Certificate's spec.secretTemplate, an
	// ExternalSecret's spec.target.template.metadata, a
	// ClusterExternalSecret's spec.externalSecretSpec.target.template.metadata
	// and a GarageKey's spec.secretTemplate.
	ReservedKeyInSecretTemplate ReservedKeyHolder = "secret template"
	// ReservedKeyInWebsiteIngress is spec.websiteExposure.ingress of a
	// GarageBucket, whose labels and annotations the Garage operator puts on
	// the Ingress of the bucket's website.
	ReservedKeyInWebsiteIngress ReservedKeyHolder = "website ingress"
	// ReservedKeyInWebsiteHTTPRoute is spec.websiteExposure.gateway of a
	// GarageBucket, whose labels and annotations the Garage operator puts on
	// the HTTPRoute of the bucket's website.
	ReservedKeyInWebsiteHTTPRoute ReservedKeyHolder = "website HTTPRoute"
	// ReservedKeyInServiceTemplate is serviceTemplate.metadata of a
	// CloudNativePG Cluster's additional Service
	// (spec.managed.services.additional[].serviceTemplate.metadata) or of a
	// Pooler (spec.serviceTemplate.metadata), which the operator puts on the
	// Service it creates.
	ReservedKeyInServiceTemplate ReservedKeyHolder = "service template"
	// ReservedKeyInServiceAccountTemplate is
	// spec.serviceAccountTemplate.metadata of a CloudNativePG Cluster, which
	// the operator puts on the cluster's ServiceAccount.
	ReservedKeyInServiceAccountTemplate ReservedKeyHolder = "service account template"
	// ReservedKeyInVolumeSnapshot is spec.backup.volumeSnapshot of a
	// CloudNativePG Cluster, whose labels and annotations the operator puts on
	// the VolumeSnapshots it takes.
	ReservedKeyInVolumeSnapshot ReservedKeyHolder = "volume snapshot"
	// ReservedKeyInExternalSecretMetadata is spec.externalSecretMetadata of a
	// ClusterExternalSecret, which the operator puts on the ExternalSecrets it
	// creates.
	ReservedKeyInExternalSecretMetadata ReservedKeyHolder = "spec.externalSecretMetadata"
	// ReservedKeyInChartTemplate is spec.chart.metadata of a Flux HelmRelease,
	// which the controller puts on the HelmChart it creates for the release.
	ReservedKeyInChartTemplate ReservedKeyHolder = "chart template"
	// ReservedKeyInMoverService is serviceAnnotations of the rsync or rsyncTLS
	// mover of a VolSync ReplicationDestination (spec.rsync.serviceAnnotations
	// and spec.rsyncTLS.serviceAnnotations), which the operator puts on the
	// Service of the mover. It holds annotations only.
	ReservedKeyInMoverService ReservedKeyHolder = "mover service"
	// ReservedKeyInVolumeClaimTemplate is the metadata of a volume claim
	// template of a StatefulSet (spec.volumeClaimTemplates[].metadata), which
	// the StatefulSet controller copies onto each PersistentVolumeClaim it
	// creates from the template, and of the claim template of a Prometheus
	// operator kind (spec.storage.volumeClaimTemplate.metadata), which the
	// operator copies onto the volume claim template of its StatefulSet where
	// neither spec.storage.emptyDir nor spec.storage.ephemeral is set.
	ReservedKeyInVolumeClaimTemplate ReservedKeyHolder = "volume claim template"

	// ReservedKeyInHelmValues is a Helm values tree: a HelmRelease's
	// spec.values, or the values or secretValues of a helm component, which
	// Flux hands to the chart it renders in the cluster (go-kure/launcher#1857).
	// The tree has no schema, so the key is any map key in it, read as neither a
	// label nor an annotation: Annotation is false, and the text calls it a key.
	ReservedKeyInHelmValues ReservedKeyHolder = "Helm values"
)

// prefix is the holder as a text puts it before what it holds: "" for the
// object's own metadata, else the holder and a space.
func (h ReservedKeyHolder) prefix() string {
	if h == ReservedKeyInObjectMetadata {
		return ""
	}
	return string(h) + " "
}

// Error returns the refusal's text. It names the owner (the component, or the
// document), the object, the key and the entry that reserves it. The text is
// read by the document's author, who does not know the list or who wrote it: it
// says the key is reserved for the platform, as ErrPlatformReserved says of a
// property.
func (e *ReservedMetadataKeyError) Error() string {
	if e.withheld != "" {
		return e.withheld
	}
	owner := "the document"
	if e.Component != "" {
		owner = fmt.Sprintf("component %q", e.Component)
	}
	what := "label"
	if e.Annotation {
		what = "annotation"
	}
	reason := "the key is reserved for the platform"
	if e.Entry != e.Key {
		reason = fmt.Sprintf("the prefix %q is reserved for the platform", e.Entry)
	}
	at := ""
	if strings.Contains(e.Path, "[") {
		at = " (" + e.Path + ")"
	}
	// A values tree has no fixed shape, so the holder alone never says where
	// the key is, and the key is neither a label nor an annotation.
	if e.Holder == ReservedKeyInHelmValues {
		what, at = "key", " ("+e.Path+")"
	}
	return fmt.Sprintf("%s: %s: %s%s %q%s may not be set: %s: %s",
		owner, e.Object, e.Holder.prefix(), what, e.Key, at, reason, ErrReservedMetadataKey)
}

// Unwrap makes the error answer to ErrReservedMetadataKey under errors.Is.
func (e *ReservedMetadataKeyError) Unwrap() error { return ErrReservedMetadataKey }

// objectContent returns obj as the object the cluster would be sent: an
// unstructured object's own content, a typed object's JSON form. A typed
// object is read through its JSON encoding with numbers kept exact
// (json.Number), not converted field by field: a free-form field, such as a
// HelmRelease's values, may hold a number no float64 holds, which a float64
// decode refuses (go-kure/launcher#1085). The checks only read it. A string
// field holds a string, so a json.Number there is refused as no string; a part
// a check decodes into a typed field, a workload's label selector, is decoded
// from its JSON form as the API server decodes it (decodeLabelSelector).
func objectContent(obj client.Object) (map[string]any, error) {
	if u, ok := obj.(*unstructured.Unstructured); ok {
		return u.Object, nil
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		return nil, errors.Wrap(err, "the object does not encode as JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var content map[string]any
	if err := dec.Decode(&content); err != nil {
		return nil, errors.Wrap(err, "the object does not read as a JSON object")
	}
	return content, nil
}

// nestedObject returns the object at path below m, each step read as
// objectField reads it: an absent or null step is not found, a step that is no
// object is an error.
func nestedObject(m map[string]any, path ...string) (map[string]any, bool, error) {
	for _, field := range path {
		next, found, err := objectField(m, field)
		if err != nil || !found {
			return nil, false, err
		}
		m = next
	}
	return m, true, nil
}

// statedOrTypedKind returns obj's API group and kind: the ones it states, else,
// for a typed object that states none and is of a kind the checks read more
// than the metadata of (a pod template, a Cluster's inheritedMetadata, a Flux
// object's commonMetadata), its Go type's, as stampComponentLabel tells the pod
// template kinds. The Prometheus operator's kinds, VolSync's, cert-manager's
// issuers and the Gateway are not among them: this package does not import
// their types, so a typed one is recognized only when it states its kind.
func statedOrTypedKind(obj client.Object) (group, kind string) {
	if gvk := obj.GetObjectKind().GroupVersionKind(); gvk.Kind != "" {
		return gvk.Group, gvk.Kind
	}
	switch obj.(type) {
	case *cnpgv1.Cluster:
		return cnpgGroup, cnpgClusterKind
	case *cnpgv1.Pooler:
		return cnpgGroup, cnpgPoolerKind
	case *appsv1.Deployment:
		return appsv1.GroupName, "Deployment"
	case *appsv1.StatefulSet:
		return appsv1.GroupName, "StatefulSet"
	case *appsv1.DaemonSet:
		return appsv1.GroupName, "DaemonSet"
	case *appsv1.ReplicaSet:
		return appsv1.GroupName, "ReplicaSet"
	case *batchv1.Job:
		return batchv1.GroupName, "Job"
	case *batchv1.CronJob:
		return batchv1.GroupName, "CronJob"
	case *corev1.ReplicationController:
		return corev1.GroupName, "ReplicationController"
	case *corev1.PodTemplate:
		return corev1.GroupName, "PodTemplate"
	case *kustv1.Kustomization:
		return fluxKustomizeGroup, kustv1.KustomizationKind
	case *helmv2.HelmRelease:
		return helmGroup, helmv2.HelmReleaseKind
	case *swv1beta1.ArtifactGenerator:
		return fluxSourceExtensionsGroup, swv1beta1.ArtifactGeneratorKind
	}
	return "", ""
}
