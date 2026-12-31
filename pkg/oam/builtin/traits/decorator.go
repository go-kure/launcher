package traits

import (
	"fmt"
	"path"

	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/layout"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// fluxNamespaceSettable mirrors oam.fluxNamespaceSettable locally because
// oam.fluxNamespaceSettable is unexported and cannot be referenced cross-package.
type fluxNamespaceSettable interface {
	SetFluxNamespace(string)
}

// fluxNamespaceReader mirrors oam.fluxNamespaceReader locally (unexported
// cross-package). Decorators forward it so a wrapped Flux config's inputs (a
// helmrelease's valuesFrom) still follow it to the Flux namespace.
type fluxNamespaceReader interface {
	FluxNamespaceReads() (configMaps, secrets []string)
}

// serviceRoutingTargeter mirrors oam.serviceRoutingTargeter locally (unexported
// cross-package). Decorators forward it so a wrapped `service` component's routed
// traffic still lands on its selector's pods in the inbound NetworkPolicy synthesis.
type serviceRoutingTargeter interface {
	ServiceRoutingTarget(servicePorts []intstr.IntOrString) (*metav1.LabelSelector, []intstr.IntOrString)
}

// podTemplateLabeler and identityPortMapper mirror the oam contracts of the same
// names locally (unexported cross-package). Decorators forward them so a sibling
// group still tells a member routing to its own sibling's pods when a trait wraps
// either member.
type podTemplateLabeler interface {
	PodTemplateLabels() map[string]string
}

// networkPolicyWriter is oam's contract of the same name.
type networkPolicyWriter interface {
	WritesNetworkPolicy() bool
}

type identityPortMapper interface {
	IdentityTargetPorts() bool
}

// decoratorBase holds the wrapped ApplicationConfig and forwards every optional
// interface a component config may satisfy. Trait decorators embed it so that an
// N-deep wrap chain never hides an interface from a later trait or a post-build
// phase.
//
// Sixteen interfaces are forwarded. The sixteenth, oam.RouteClaimer, is read by the
// check that no address is claimed twice (oam/route_claims.go). The first twelve are exactly those type-asserted on
// app.Config AFTER traits run; the thirteenth, envWriterReporter, is asserted by the Generate
// of a later env or envFrom trait on the config it wraps, to name who wrote a variable
// first (env.go), the fourteenth, oam.ObjectRenderer, by the Generate of the
// networkpolicy, rbac, ingress and httproute traits (reach.go), and the fifteenth,
// networkPolicyWriter, by the metrics allowance (oam/netpol_metrics.go). The twelve:
// stack.Validator (kure stack.Application.Generate),
// fluxNamespaceSettable (oam/transform.go postProcessFluxNamespace),
// fluxNamespaceReader (oam/flux_namespace_inputs.go moveFluxNamespaceInputs),
// servicePortProvider and serviceBackendNamer
// (traits/ingress.go:41,53,62 and oam/netpol_synthesis.go:68,71),
// servicePortNamer (traits/ingress.go:77), oam.ServiceAccountNamer
// (traits/rbac.go:88), nonRWXClaimer (traits/scaler.go:60),
// serviceRoutingTargeter (oam/netpol_synthesis.go:257), and podTemplateLabeler
// and identityPortMapper (oam/sibling_group.go ServiceRoutingTarget), and
// oam.ComponentNamed (oam/in_document_collisions.go generateBundle), which a
// decorated config must keep naming its component. Enforceable is deliberately
// absent: it is asserted only on trait sub-apps as their trait creates them
// (Transformer.applyEntryTraits), and no decorator wraps a sub-application,
// so it cannot see a decorator. So are the
// NetworkPolicy synthesis collectors (trafficSourceCollector,
// backendRefTargetCollector): they are trait sub-application contracts, and
// forwarding them would make every decorated component a router. One more,
// kure's layout.LayoutAugmenter, is forwarded separately — see wrapIfAugmenter
// below — because unlike these it must NOT be present unconditionally;
// so is its extension layout.LayoutIntentAugmenter, for the same reason.
//
// Every method is defined unconditionally, so an embedding decorator ALWAYS
// satisfies all sixteen. Call sites must therefore test the returned VALUE, not the
// interface's presence. Nine already do this correctly and must stay that way:
// the metrics allowance reads WritesNetworkPolicy's answer,
// resolveServiceName (ingress.go) checks for a non-empty name,
// checkImplicitPortName (ingress.go) checks the known flag, rbac.go's
// binding subject reads the runsPods flag beside the name, the scaler treats
// an empty claim name as "no claim limits the replicas",
// the NetworkPolicy synthesis treats a nil routing
// selector as "not a routing targeter", a sibling group's ServiceRoutingTarget
// treats nil pod template labels as "runs no pods" and false as "remaps a port",
// and generateBundle falls back to the application name on an empty component
// name, and an env trait reads an empty writer list as "no earlier env trait".
type decoratorBase struct {
	Inner stack.ApplicationConfig
}

// Validate forwards to the inner config's stack.Validator. kure's
// stack.Application.Generate calls Validate only on the OUTERMOST config, so
// without this a wrapped config is never validated at all.
func (d decoratorBase) Validate() error {
	if v, ok := d.Inner.(stack.Validator); ok {
		return v.Validate()
	}
	return nil
}

// SetFluxNamespace forwards the per-request Flux namespace to the inner config
// when it satisfies fluxNamespaceSettable (e.g. HelmReleaseConfig).
func (d decoratorBase) SetFluxNamespace(ns string) {
	if setter, ok := d.Inner.(fluxNamespaceSettable); ok {
		setter.SetFluxNamespace(ns)
	}
}

// FluxNamespaceReads forwards the ConfigMaps and Secrets the inner config's Flux
// object reads from its own namespace (fluxNamespaceReader), or none when the
// inner config does not implement it.
func (d decoratorBase) FluxNamespaceReads() (configMaps, secrets []string) {
	if r, ok := d.Inner.(fluxNamespaceReader); ok {
		return r.FluxNamespaceReads()
	}
	return nil, nil
}

// ServicePort forwards the inner config's Service port, or 0 when it exposes none.
// Callers already treat 0 as "no service port", so an unconditional method is safe.
func (d decoratorBase) ServicePort() int32 {
	if p, ok := d.Inner.(servicePortProvider); ok {
		return p.ServicePort()
	}
	return 0
}

// BackendServiceName forwards the inner config's Service name, or "" when it does
// not override it. Callers must treat "" as "fall back to the component name".
func (d decoratorBase) BackendServiceName() string {
	if n, ok := d.Inner.(serviceBackendNamer); ok {
		return n.BackendServiceName()
	}
	return ""
}

// ServicePortName forwards the inner config's service port name
// (servicePortNamer), or "" and false when the inner config does not know its
// port names. Without this forward, a decorating trait declared before a
// routing trait hides the port names, and an implicit backend addressed by a
// name the component's Service port does not carry slips past the check.
func (d decoratorBase) ServicePortName() (string, bool) {
	if n, ok := d.Inner.(servicePortNamer); ok {
		return n.ServicePortName()
	}
	return "", false
}

// ServiceAccountName forwards the inner config's ServiceAccount name and
// runsPods flag (oam.ServiceAccountNamer), or "" and false when the inner
// config does not implement it. Without this forward, a decorating trait
// declared before `rbac` (security-context, configmap, external-secret)
// hides the workload's authored serviceAccountName, and
// rbac.go could no longer tell a pod without one (refused) from a config that
// runs no pods.
func (d decoratorBase) ServiceAccountName() (string, bool) {
	if n, ok := d.Inner.(oam.ServiceAccountNamer); ok {
		return n.ServiceAccountName()
	}
	return "", false
}

// RenderedObjects forwards the inner config's rendered objects
// (oam.ObjectRenderer), or ok false when the inner config is not one. Without
// this forward, a decorating trait declared before `networkpolicy`, `rbac`,
// `ingress` or `httproute` hides what the component renders, and the trait
// builds beside a workload or Service it cannot reach (go-kure/launcher#2125).
func (d decoratorBase) RenderedObjects() (oam.RenderedObjects, bool, error) {
	if r, ok := d.Inner.(oam.ObjectRenderer); ok {
		return r.RenderedObjects()
	}
	return oam.RenderedObjects{}, false, nil
}

// WritesNetworkPolicy forwards the inner config's answer (oam's
// networkPolicyWriter), or false when the inner config is not one. Without this
// forward, a decorating trait on a policy component (metadata) hides the policy
// from the metrics allowance.
func (d decoratorBase) WritesNetworkPolicy() bool {
	w, ok := d.Inner.(networkPolicyWriter)
	return ok && w.WritesNetworkPolicy()
}

// NonRWXClaim forwards the inner config's single-pod claim (nonRWXClaimer), or
// "" when the inner config names none. Without this forward, a decorating
// trait declared before `scaler` (configmap with a mountPath, security-context,
// external-secret) hides the claim and the scaler's maxReplicas check silently
// passes.
func (d decoratorBase) NonRWXClaim() string {
	if n, ok := d.Inner.(nonRWXClaimer); ok {
		return n.NonRWXClaim()
	}
	return ""
}

// ServiceRoutingTarget forwards the inner config's routing target
// (serviceRoutingTargeter), or a nil selector and no ports when the inner
// config is not one. Without this forward, a decorating trait on a `service`
// component hides its selector and the synthesized ingress allow selects the
// component label, which no pod carries.
func (d decoratorBase) ServiceRoutingTarget(servicePorts []intstr.IntOrString) (*metav1.LabelSelector, []intstr.IntOrString) {
	if t, ok := d.Inner.(serviceRoutingTargeter); ok {
		return t.ServiceRoutingTarget(servicePorts)
	}
	return nil, nil
}

// PodTemplateLabels forwards the inner config's pod template labels
// (podTemplateLabeler), or nil when the inner config runs no pods. Only the
// `metadata` trait writes pod template labels, and it answers for itself
// (metadataConfig.PodTemplateLabels), so for every other trait the inner answer
// stays true of the decorated output.
func (d decoratorBase) PodTemplateLabels() map[string]string {
	if l, ok := d.Inner.(podTemplateLabeler); ok {
		return l.PodTemplateLabels()
	}
	return nil
}

// IdentityTargetPorts forwards the inner config's answer (identityPortMapper), or
// false when the inner config is not one, which keeps a sibling group forwarding
// the routing target as before.
func (d decoratorBase) IdentityTargetPorts() bool {
	if m, ok := d.Inner.(identityPortMapper); ok {
		return m.IdentityTargetPorts()
	}
	return false
}

// ComponentName forwards the inner config's component (oam.ComponentNamed), or
// "" when the inner config does not name one. Callers must treat "" as "fall
// back to the application name" — generateBundle does. Without this forward, a
// decorated config that names its component loses it, and a caller reading
// ComponentNamed attributes its objects to the application's own name.
func (d decoratorBase) ComponentName() string {
	if n, ok := d.Inner.(oam.ComponentNamed); ok {
		return n.ComponentName()
	}
	return ""
}

// RouteClaims forwards the addresses of the route the inner config generates
// (oam.RouteClaimer), or none when it generates no route. Without this forward,
// a decorating trait on a route component (metadata) hides the route from the
// check that no address is claimed twice.
func (d decoratorBase) RouteClaims() []oam.RouteClaim { return oam.RouteClaimsOf(d.Inner) }

// StrippedHosts forwards the hosts the inner route strips a path of
// (oam.PathPatternRoute), none where it is no such route.
func (d decoratorBase) StrippedHosts() (string, []string) {
	if r, ok := oam.PathPatternRouteOf(d.Inner); ok {
		return r.StrippedHosts()
	}
	return "", nil
}

// RewritePaths forwards the writer of a host name's patterns to the inner route.
// Where that is none, write is not called, and the engine judges the route by
// its claims.
func (d decoratorBase) RewritePaths(class, host string, write oam.PathWriter) error {
	if r, ok := oam.PathPatternRouteOf(d.Inner); ok {
		return r.RewritePaths(class, host, write)
	}
	return nil
}

// EnvWriters forwards the env variables the env traits wrapped inside this config
// write (envWriterReporter), or none when the inner config carries no env trait. An env
// trait adds its own entry on top of what this returns.
func (d decoratorBase) EnvWriters() []envWriter {
	if r, ok := d.Inner.(envWriterReporter); ok {
		return r.EnvWriters()
	}
	return nil
}

// ruleMetadataTraits forwards the names of the traits whose rules wrote a
// `metadata` trait that a decorator inside this config stamps (metadataConfig),
// or none.
func (d decoratorBase) ruleMetadataTraits() []string {
	if m, ok := d.Inner.(interface{ ruleMetadataTraits() []string }); ok {
		return m.ruleMetadataTraits()
	}
	return nil
}

// checkPodNamespace refuses to write into a pod a reference to an object of
// another namespace: a pod reads a claim, a ConfigMap or a Secret of its own
// namespace only, so the reference would leave it pending or give it another
// object of that name. A workload that writes no namespace, as one of a
// manifests source may, takes appNamespace. source names the trait and its
// properties, verb and object say what the pod does with what, and remedy is
// what the author does instead.
func checkPodNamespace(t resolvedTarget, appNamespace, objectNamespace, source, verb, object, name, remedy string) error {
	return checkNamespace(t.workload.kind, t.workload.name, t.workload.namespace, appNamespace, objectNamespace,
		source, fmt.Sprintf("%s %q", object, name), fmt.Sprintf("a pod %s a %s of its own namespace only; %s", verb, object, remedy))
}

// checkVolumeCollision returns an error if podSpec already has a Volume named
// name. Both ExternalSecretDecorator and ConfigMapDecorator add a Volume named
// after their target resource (the Secret or ConfigMap), and decorators can
// wrap in either order depending on trait declaration order — so each must
// check for an existing same-named Volume before appending its own, not just
// one of them, or a component naming both the same collides silently into an
// invalid duplicate-volume PodSpec instead of a clear error. hint names the
// property the caller can change to resolve the collision (e.g. "rename the
// secret via targetSecretName").
//
// The container lists are checked by name too (go-kure/launcher#385), because
// the launcher does not check that the pod has a volume for every entry (the
// API server does), so a raw workload can mount or attach a name no entry of
// podSpec.Volumes carries. A decorator volume of that name would back it
// silently. Devices: any container or init container, since neither trait adds
// a Block volume and a same-named filesystem mount beside a device is refused
// by ValidateVolumeDevices. Mounts: the main container only, as before: a
// sidecar or init container may mount the volume a trait adds, which is the
// reason an undeclared mount name stays accepted there.
func checkVolumeCollision(podSpec *corev1.PodSpec, name, source, hint string) error {
	for _, v := range podSpec.Volumes {
		if v.Name == name {
			return errors.Errorf(
				"%s: volume %q already exists on the workload; %s",
				source, name, hint)
		}
	}
	for _, cs := range [][]corev1.Container{podSpec.InitContainers, podSpec.Containers} {
		for _, c := range cs {
			for _, vd := range c.VolumeDevices {
				if vd.Name == name {
					return errors.Errorf(
						"%s: volume %q already exists on the workload as a raw block device; %s",
						source, name, hint)
				}
			}
		}
	}
	if len(podSpec.Containers) > 0 {
		for _, vm := range podSpec.Containers[0].VolumeMounts {
			if vm.Name == name {
				return errors.Errorf(
					"%s: volume %q already exists on the workload as a volume mount; %s",
					source, name, hint)
			}
		}
	}
	return nil
}

// checkStatefulSetClaimTemplate returns an error if obj is a StatefulSet with a claim template
// named name (go-kure/launcher#385), and passes any other object. A claim template
// (spec.volumeClaimTemplates) has no entry in the pod's volumes, so checkVolumeCollision cannot
// see it, and the StatefulSet controller replaces a pod volume named like a claim template with
// the claim: the trait's ConfigMap or Secret would never be mounted, whichever container mounts
// the claim and even when none does. A trait that writes one workload's pod asks it about that
// workload alone, so a StatefulSet it does not target never blocks it.
func checkStatefulSetClaimTemplate(obj client.Object, name, source, hint string) error {
	sts, ok := obj.(*appsv1.StatefulSet)
	if !ok {
		return nil
	}
	for _, vct := range sts.Spec.VolumeClaimTemplates {
		if vct.Name == name {
			return errors.Errorf(
				"%s: volume %q already exists on the workload as a claim template of StatefulSet %q; %s",
				source, name, sts.Name, hint)
		}
	}
	return nil
}

// decoratedConfig is the method set every decoratorBase-embedding decorator
// satisfies unconditionally: Generate, plus decoratorBase's sixteen forwards
// (Validate, SetFluxNamespace, FluxNamespaceReads, ServicePort,
// BackendServiceName, ServicePortName, ServiceAccountName, RenderedObjects,
// NonRWXClaim, ServiceRoutingTarget, PodTemplateLabels, IdentityTargetPorts,
// ComponentName, EnvWriters, WritesNetworkPolicy).
// augmentingDecorator embeds this — not the narrower
// stack.ApplicationConfig — because embedding an interface-typed field
// promotes only that interface's own declared method set, not the full
// method set of the dynamic value stored in it: a field typed as plain
// stack.ApplicationConfig would silently drop the sixteen decoratorBase forwards
// the moment wrapIfAugmenter actually wraps, reintroducing Task 1's bug for
// every future component whose inner config implements LayoutAugmenter.
type decoratedConfig interface {
	stack.ApplicationConfig
	stack.Validator
	fluxNamespaceSettable
	fluxNamespaceReader
	servicePortProvider
	serviceBackendNamer
	servicePortNamer
	oam.ServiceAccountNamer
	oam.ObjectRenderer
	nonRWXClaimer
	serviceRoutingTargeter
	podTemplateLabeler
	identityPortMapper
	oam.ComponentNamed
	envWriterReporter
	networkPolicyWriter
	oam.RouteClaimer
	oam.PathPatternRoute
	// Not a forward to the world: this package's own read (metadataConfig), which
	// the wrapper has to keep too.
	ruleMetadataTraits() []string
}

// augmentingDecorator adds AugmentLayout to an outer decorator only when the
// wrapped inner config implements layout.LayoutAugmenter. See wrapIfAugmenter
// for why this must be conditional rather than an unconditional forward like
// decoratorBase's other methods, and see decoratedConfig for why this
// embeds that instead of stack.ApplicationConfig.
type augmentingDecorator struct {
	decoratedConfig
	augmenter layout.LayoutAugmenter
}

// BuiltinDefaults forwards to the decorator it wraps, which is the one that
// fills: the wrapper hides every method decoratedConfig does not name, and the
// runtime reads oam.BuiltinDefaultReporter on the config the trait put in place.
func (a augmentingDecorator) BuiltinDefaults() []oam.BuiltinDefault {
	if r, ok := a.decoratedConfig.(oam.BuiltinDefaultReporter); ok {
		return r.BuiltinDefaults()
	}
	return nil
}

// CheckFinishedPods forwards to the decorator it wraps, as BuiltinDefaults does.
func (a augmentingDecorator) CheckFinishedPods(objs []*client.Object) error {
	if c, ok := a.decoratedConfig.(oam.FinishedPodCheck); ok {
		return c.CheckFinishedPods(objs)
	}
	return nil
}

// AugmentLayout forwards to the inner config's LayoutAugmenter implementation.
// No decorator processes the augmented layout: every one rewrites only what its
// inner Generate returns (security-context patching a PodSpec, for one). What
// must reach the objects an augmenter adds is stated as a delivery intent on
// the application instead (prune-protection, force-replace), which the
// delivering workflow applies to the whole layout (go-kure/launcher#782).
func (a augmentingDecorator) AugmentLayout(l *layout.ManifestLayout) error {
	return a.augmenter.AugmentLayout(l)
}

// GenerateCoversAugmentLayout forwards to the inner augmenter's
// oam.LayoutAugmentationCoverage, false if it doesn't implement one. Unlike
// AugmentLayout above, this forward is UNCONDITIONAL: its presence carries no
// structural meaning to kure's layout walker (unlike LayoutAugmenter's
// presence, which augmentingDecorator's own construction already gates via
// wrapIfAugmenter below), and pkg/cmd/kurel's build guard already treats
// "absent" and "false" identically, so decorating an inner that doesn't
// implement it is exactly as fail-closed as not implementing this method at
// all. Defined directly on augmentingDecorator rather than as a tenth
// decoratorBase forward: that would also require adding it to decoratedConfig
// (the embedding hazard decoratedConfig's own doc comment describes) and
// would grant a meaningless method to every non-augmenting decorator.
func (a augmentingDecorator) GenerateCoversAugmentLayout() bool {
	cov, ok := a.augmenter.(oam.LayoutAugmentationCoverage)
	return ok && cov.GenerateCoversAugmentLayout()
}

var _ oam.LayoutAugmentationCoverage = augmentingDecorator{}

// intentAugmentingDecorator is an augmentingDecorator that also forwards
// kure's layout.LayoutIntentAugmenter, for an inner config that implements it.
// The layout walker reads WantsOwnLayout by assertion and treats an absent
// method as "wants its own layout" (pkg/stack/layout/walker.go:454-469), so an
// inner augmenter answering false would lose its placement the moment a trait
// decorated it. Like AugmentLayout, the method is present only when the inner
// has it; wrapIfAugmenter picks this type then, and augmentingDecorator
// otherwise. A wrap chain keeps the intent by induction: each level's inner is
// the previous level's wrapper.
type intentAugmentingDecorator struct {
	augmentingDecorator
	intent layout.LayoutIntentAugmenter
}

// WantsOwnLayout forwards to the inner config's LayoutIntentAugmenter.
func (a intentAugmentingDecorator) WantsOwnLayout() bool {
	return a.intent.WantsOwnLayout()
}

var _ layout.LayoutIntentAugmenter = intentAugmentingDecorator{}

// wrapIfAugmenter returns outer unchanged when inner does not implement
// layout.LayoutAugmenter, or an augmentingDecorator embedding outer (so outer's
// own Generate and its decoratorBase forwards still promote through via
// decoratedConfig) when it does — an intentAugmentingDecorator when inner also
// implements layout.LayoutIntentAugmenter. kure's layout walker
// (pkg/stack/layout/walker.go:454-459) type-asserts LayoutAugmenter by
// PRESENCE, and that presence decides whether the app gets a per-app
// sub-layout or merges into the parent's flat Resources (walker.go:473-505) —
// a structural decision, not a side effect with a safe no-op default. So
// unlike decoratorBase's other thirteen forwards, this one cannot be defined
// unconditionally: doing so would force every decorated component into
// per-app sub-layout placement regardless of what its inner config wants.
// Every trait decorator constructor must route its return value through this.
func wrapIfAugmenter(outer decoratedConfig, inner stack.ApplicationConfig) stack.ApplicationConfig {
	a, ok := inner.(layout.LayoutAugmenter)
	if !ok {
		return outer
	}
	wrapped := augmentingDecorator{decoratedConfig: outer, augmenter: a}
	if intent, ok := inner.(layout.LayoutIntentAugmenter); ok {
		return intentAugmentingDecorator{augmentingDecorator: wrapped, intent: intent}
	}
	return wrapped
}

// checkContainerMountPath returns an error if the container already has a VolumeMount at
// mountPath. Two decorators can mount DIFFERENTLY NAMED volumes at the same path —
// checkVolumeCollision (which compares Volume.Name) does not catch that — yet Kubernetes requires
// every VolumeMount.MountPath in a container to be unique and rejects the PodSpec otherwise. A raw
// block device's devicePath is checked too (go-kure/launcher#385): ValidateVolumeDevices refuses a
// devicePath that is also a mountPath in the same container. hint names the property the caller
// can change to resolve the collision. A trait that mounts into the containers its properties
// name checks each of them.
//
// Paths are compared cleaned, a relative one from the root as the kubelet takes it
// (go-kure/launcher#2131): the API takes "/etc/app" beside "/etc/app/", but one mount then hides
// the other, and the trait says its files are there. The other mount may be the component
// author's. A component kind's own mounts are not judged so (go-kure/launcher#1050).
func checkContainerMountPath(c *corev1.Container, mountPath, source, hint string) error {
	at := path.Clean("/" + mountPath)
	for _, vm := range c.VolumeMounts {
		if path.Clean("/"+vm.MountPath) == at {
			return errors.Errorf(
				"%s: mountPath %q is already used by volume %q on the workload%s; %s",
				source, mountPath, vm.Name, otherSpelling(", which mounts it as %q", vm.MountPath, mountPath), hint)
		}
	}
	for _, vd := range c.VolumeDevices {
		if path.Clean("/"+vd.DevicePath) == at {
			return errors.Errorf(
				"%s: mountPath %q is already the devicePath of block volume %q on the workload%s; %s",
				source, mountPath, vd.Name, otherSpelling(", written %q", vd.DevicePath, mountPath), hint)
		}
	}
	return nil
}

// otherSpelling is format with other, "" where other is written as own is.
func otherSpelling(format, other, own string) string {
	if other == own {
		return ""
	}
	return fmt.Sprintf(format, other)
}
