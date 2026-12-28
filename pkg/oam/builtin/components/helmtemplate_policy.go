package components

import (
	"fmt"
	"math"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// ApplyPolicy enforces environment policy on a chart rendered at build time,
// in two steps. A nil policy checks nothing and fetches nothing.
//
// First the host the chart is fetched from is held to the policy's allowed
// registries, as the oci, crd and manifests components hold their own URLs
// (enforceFluxSourceHost). A refused source fails here, before any request:
// only an allowed source is rendered. The Helm registry client that pulls an
// oci:// chart always takes the URL's first segment as the registry, so that
// segment is the host checked.
//
// Then the chart is rendered — the one render Generate and AugmentLayout
// return (chartRender.render) — and every object it emits is checked
// (enforceRenderedObjectPolicy). A violation names the rendered object and the
// path of what it refuses; the transform adds the component's name. A hook the
// render does not keep (by default a test, delete or rollback hook; with
// HookPhases set, one it does not list) is never emitted and is not checked.
//
// Every request of the render, the archive a Helm repository's index names and
// any redirect included, is held to two checks whatever the policy holds
// (chartSource.renderOptions, go-kure/launcher#1994): no connection to a
// non-public address and no plain http://, except to a host the policy names in
// InternalSourcePolicy. The allowed registries are not asked about those
// requests. Not covered: that archive's or redirect's host against the allowed
// registries, which kure's renderer follows to whatever public host they point
// at; and a pod a custom resource's controller creates.
//
// Before either step, a config that sets SecretValues is refused under a policy
// that forbids explicit secrets (oam.ExplicitSecretPolicy); a policy that does
// not implement that interface allows it. A violation on a rendered object
// names the object and quotes what the policy refuses in it (an image
// reference, a quantity), which the chart may have rendered from a sensitive
// value, so with SecretValues set it is withheld unless the render without them
// is refused the same way (checkRenderedObjects).
func (c *HelmTemplateConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	if p == nil {
		return nil
	}
	if len(c.SecretValues) > 0 && !oam.ExplicitSecretsAllowed(p) {
		return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, fmt.Sprintf("%s: %s is set and the environment policy forbids explicit secrets; have the chart read a Secret created out of band instead", helmTemplateType, helmSecretValuesKey))
	}
	c.internalHosts = oam.InternalSourceHostsOf(p)
	src, err := c.source()
	if err != nil {
		return err
	}
	if err := enforceFluxSourceHost(helmTemplateType, "source.url", src.URL, p); err != nil {
		return err
	}
	// The caller's source of chart bytes is asked only now, after the one host
	// check a chart fetch has: a stored chart is held to what a fetched one is.
	src.Content = oam.ContentSourceOf(p)
	if err := c.render(c.renderChart, helmTemplateType, c.Name, src); err != nil {
		return err
	}
	return checkRenderedObjects(c.renderChart, helmTemplateType, c.Name, src, c.hookGroups, helmTemplateType, []renderedCheck{
		{"policy", func(obj client.Object) error { return enforceRenderedObjectPolicy(obj, p) }},
		{"policy", func(obj client.Object) error { return enforceTypedHostAccess(obj, p) }},
	})
}

// renderedObjectRef names a rendered object in an error: its kind and its
// name, namespace-qualified when it carries one.
func renderedObjectRef(obj client.Object) string {
	name := obj.GetName()
	if ns := obj.GetNamespace(); ns != "" {
		name = ns + "/" + name
	}
	return fmt.Sprintf("%s %q", obj.GetObjectKind().GroupVersionKind().Kind, name)
}

// enforceRenderedObjectPolicy holds one rendered object to the policy an
// authored workload is held to. An object of a kind not named here passes.
//
// A HelmRepository, OCIRepository, GitRepository, Bucket, HelmRelease or
// ResourceSetInputProvider has its address held to the allowed registries by
// the check of the component of its kind, and is refused in an API version that
// component does not read while the policy lists a registry
// (enforceRenderedFluxSource).
//
// A workload — a Pod, a PodTemplate, a ReplicationController, a Deployment,
// StatefulSet, DaemonSet or ReplicaSet, a Job or CronJob — has its pod spec
// checked by enforcePodGates (host namespaces, hostPath volumes, the
// storage and resource maxima, the registry allowlist on an image volume's
// reference, and per init and regular container the registry
// allowlist, the cpu and memory maxima, and the privileged, hostProcess and
// capability gates), and every init and regular container's image and every
// image volume's reference by ValidateImageRef: no untagged image and no
// :latest. Ephemeral containers are
// refused as the workload kinds refuse them: the API server accepts none on a
// created pod. The storage a claim requests — a PersistentVolumeClaim's, and
// each of a StatefulSet's claim templates' — is held to the storage maximum,
// as the persistentvolumeclaim and statefulset kinds hold theirs, and the
// replica count a controller or a HorizontalPodAutoscaler asks for to the
// replica maximum (enforceRenderedReplicas). A PersistentVolume is held to
// what the persistentvolume kind holds its own to
// (enforcePersistentVolumePolicy): a hostPath or local source needs the policy
// to allow hostPath volumes, and spec.capacity.storage is held to the storage
// maximum.
//
// What reached the check untyped and may hold a workload is refused, since
// nothing in it can be read: a checked kind in an API version kure's scheme
// does not register (apps/v1beta2, batch/v1beta1), and an object with a
// top-level items array, which is a list to what applies it, as apimachinery
// tells one, whatever its kind. The decode of a chart's render and of a
// manifests source returns no such object: it replaces a list by its items,
// each read as a document of its own, and refuses an items array on a kind
// that is no list (refuseItemsOnNoList). The arm holds an object that reaches
// the check any other way.
func enforceRenderedObjectPolicy(obj client.Object, p oam.EnvironmentPolicy) error {
	if err := enforceRenderedFluxSource(obj, p); err != nil {
		return err
	}
	if err := enforceRenderedClaims(obj, p); err != nil {
		return err
	}
	if err := enforceRenderedReplicas(obj, p); err != nil {
		return err
	}
	if pv, ok := obj.(*corev1.PersistentVolume); ok {
		return enforcePersistentVolumePolicy("spec.", &pv.Spec, p)
	}
	path, ps := renderedPodSpec(obj)
	if ps == nil {
		u, ok := obj.(*unstructured.Unstructured)
		switch {
		case !ok:
			return nil
		case u.IsList():
			return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, "the object has a top-level items list, so what applies it reads it as a list, whose objects cannot be checked against environment policy")
		case isWorkloadGVK(u.GroupVersionKind()):
			return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf("apiVersion %q is not one whose pod spec this build can read, so the object cannot be checked against environment policy", u.GetAPIVersion()))
		}
		return nil
	}
	if len(ps.EphemeralContainers) > 0 {
		return errors.New(path + "." + podSpecRejectedKeys["ephemeralContainers"])
	}
	// The gates alone: a credential header in a probe or lifecycle hook is the
	// document check's (enforceExplicitSecretObject), which a chart's render is
	// not held to, as a Secret it renders is not.
	if err := enforcePodGates(path, ps, p); err != nil {
		return err
	}
	// The rendered images are held to the policy's own level
	// (go-kure/launcher#1644): a chart's render has no component to carry one.
	level := oam.ImageReferenceLevelOf(p)
	for i, ctr := range ps.InitContainers {
		if err := ValidateImageRefAt(ctr.Image, level); err != nil {
			return errors.Wrapf(err, "%s.initContainers[%d] %q", path, i, ctr.Name)
		}
	}
	for i, ctr := range ps.Containers {
		if err := ValidateImageRefAt(ctr.Image, level); err != nil {
			return errors.Wrapf(err, "%s.containers[%d] %q", path, i, ctr.Name)
		}
	}
	return validateImageVolumeRefsAt(path+".", ps, level)
}

// enforceRenderedClaims holds the storage a rendered claim requests to the
// policy's storage maximum: a PersistentVolumeClaim's own request, and that of
// each claim template of a StatefulSet. Any other object passes.
func enforceRenderedClaims(obj client.Object, p oam.EnvironmentPolicy) error {
	check := func(where string, spec *corev1.PersistentVolumeClaimSpec) error {
		q, ok := spec.Resources.Requests[corev1.ResourceStorage]
		if !ok {
			return nil
		}
		return enforceMaxStorageAt(q.String(), p.MaxStorageSize(), where+".resources.requests.storage")
	}
	switch o := obj.(type) {
	case *corev1.PersistentVolumeClaim:
		return check("spec", &o.Spec)
	case *appsv1.StatefulSet:
		for i := range o.Spec.VolumeClaimTemplates {
			vct := &o.Spec.VolumeClaimTemplates[i]
			if err := check(fmt.Sprintf("spec.volumeClaimTemplates[%d] %q spec", i, vct.Name), &vct.Spec); err != nil {
				return err
			}
		}
	}
	return nil
}

// enforceRenderedReplicas holds the replica count a rendered object asks for
// to the policy's replica maximum, as the deployment and statefulset kinds and
// the scaler trait hold theirs: spec.replicas of a Deployment, StatefulSet,
// ReplicaSet or ReplicationController — one when unset, the API server's
// default — and spec.maxReplicas of a HorizontalPodAutoscaler. That field sits
// at the same path in every version of the kind, so one kure's scheme does not
// register (autoscaling/v1) is read as it arrived; a value there that is not
// an integer is refused, since it cannot be compared. Any other object passes,
// and so does every object under a policy with no maximum.
func enforceRenderedReplicas(obj client.Object, p oam.EnvironmentPolicy) error {
	limit := p.MaxReplicas()
	if limit == nil {
		return nil
	}
	check := func(field string, n int32) error {
		if err := enforceMaxReplicas(n, limit); err != nil {
			return errors.Wrap(err, field)
		}
		return nil
	}
	replicas := func(r *int32) error {
		if r == nil {
			return check("spec.replicas", 1)
		}
		return check("spec.replicas", *r)
	}
	switch o := obj.(type) {
	case *appsv1.Deployment:
		return replicas(o.Spec.Replicas)
	case *appsv1.StatefulSet:
		return replicas(o.Spec.Replicas)
	case *appsv1.ReplicaSet:
		return replicas(o.Spec.Replicas)
	case *corev1.ReplicationController:
		return replicas(o.Spec.Replicas)
	case *autoscalingv2.HorizontalPodAutoscaler:
		return check("spec.maxReplicas", o.Spec.MaxReplicas)
	case *unstructured.Unstructured:
		if !isAutoscalerGVK(o.GroupVersionKind()) {
			return nil
		}
		n, found, err := unstructured.NestedInt64(o.Object, "spec", "maxReplicas")
		if err != nil || !found || n > math.MaxInt32 || n < math.MinInt32 {
			return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, "spec.maxReplicas is not an integer this build can read, so the object cannot be checked against environment policy")
		}
		return check("spec.maxReplicas", int32(n))
	}
	return nil
}

// renderedPodSpec returns the pod spec a typed workload object runs and its
// path within the object, or a nil spec for any other object.
func renderedPodSpec(obj client.Object) (string, *corev1.PodSpec) {
	const template = "spec.template.spec"
	switch o := obj.(type) {
	case *corev1.Pod:
		return "spec", &o.Spec
	case *corev1.PodTemplate:
		return "template.spec", &o.Template.Spec
	case *corev1.ReplicationController:
		if o.Spec.Template == nil {
			return "", nil
		}
		return template, &o.Spec.Template.Spec
	case *appsv1.Deployment:
		return template, &o.Spec.Template.Spec
	case *appsv1.StatefulSet:
		return template, &o.Spec.Template.Spec
	case *appsv1.DaemonSet:
		return template, &o.Spec.Template.Spec
	case *appsv1.ReplicaSet:
		return template, &o.Spec.Template.Spec
	case *batchv1.Job:
		return template, &o.Spec.Template.Spec
	case *batchv1.CronJob:
		return "spec.jobTemplate.spec.template.spec", &o.Spec.JobTemplate.Spec.Template.Spec
	}
	return "", nil
}

// workloadGroups and workloadKinds are the API groups and kinds of the
// objects renderedPodSpec, enforceRenderedClaims and the PersistentVolume
// check read, in any version.
//
// They are also the kinds whose documents are refused when they set a field
// the Go type does not declare (undeclared_fields.go), since this check reads
// that type and cannot see such a field. A kind this check starts to read as
// its Go type belongs here; TestUndeclaredFields_RefuseSetIsWhatThePolicyReads
// holds the two together. A HorizontalPodAutoscaler is not one of them: its one
// checked field is read from the unstructured object too, so a document with
// an undeclared field is kept as written and still checked.
var (
	workloadGroups = map[string]bool{"": true, "apps": true, "batch": true, "extensions": true}
	workloadKinds  = map[string]bool{
		"Pod": true, "PodTemplate": true, "ReplicationController": true, "Deployment": true, "StatefulSet": true,
		"DaemonSet": true, "ReplicaSet": true, "Job": true, "CronJob": true, "PersistentVolumeClaim": true,
		"PersistentVolume": true,
	}
)

// isWorkloadGVK reports whether gvk is one of the checked kinds in one of the
// built-in workload groups, whatever its version.
func isWorkloadGVK(gvk schema.GroupVersionKind) bool {
	return workloadGroups[gvk.Group] && workloadKinds[gvk.Kind]
}

// isAutoscalerGVK reports whether gvk is a HorizontalPodAutoscaler, whatever
// its version: the one kind enforceRenderedReplicas reads from the object as
// it arrived.
func isAutoscalerGVK(gvk schema.GroupVersionKind) bool {
	return gvk.Group == "autoscaling" && gvk.Kind == "HorizontalPodAutoscaler"
}

// policyReadsKind reports whether enforceRenderedObjectPolicy reads anything
// from an object of gvk's group and kind, in any version: a workload, a claim
// or a PersistentVolume (isWorkloadGVK), or a HorizontalPodAutoscaler
// (isAutoscalerGVK). An object of any other kind passes that check unread,
// except the Flux source kinds it reads under a list of allowed registries
// alone (enforceRenderedFluxSource), which are not named here: the answer is the
// same under every policy. It
// is asked where an object of a kind is to be written and its content is not
// at hand (enforceTargetManifest), and is made of the two predicates the check
// itself uses; TestPolicyReadsKind_IsWhatTheRenderedObjectCheckReads holds it
// to the check.
func policyReadsKind(gvk schema.GroupVersionKind) bool {
	return isWorkloadGVK(gvk) || isAutoscalerGVK(gvk)
}
