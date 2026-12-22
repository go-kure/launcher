package components

import (
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
)

// Every refusal by the environment policy in this package is built by
// oam.NewPolicyRefusal, with the class a consumer reads from the violation
// (go-kure/launcher#849). An error that is not such a refusal, a quantity or a
// policy value that does not parse among them, is a plain error and stays
// unclassified.

func enforceMaxReplicas(current int32, max *int32) error {
	if max == nil {
		return nil
	}
	if current > *max {
		return oam.NewPolicyRefusal(oam.RefusalReplicaMaximum, fmt.Sprintf("replicas %d exceeds enforced maximum %d", current, *max))
	}
	return nil
}

// enforceMaxResource holds a cpu or memory quantity to the policy's maximum.
func enforceMaxResource(current, max, label string) error {
	over, err := overMaximum(current, max, label)
	if err != nil || over == "" {
		return err
	}
	return oam.NewPolicyRefusal(oam.RefusalResourceMaximum, over)
}

// enforceMaxStorageAt holds a storage quantity to the policy's maximum; label
// names the field the quantity came from.
func enforceMaxStorageAt(current, max, label string) error {
	over, err := overMaximum(current, max, label)
	if err != nil || over == "" {
		return err
	}
	return oam.NewPolicyRefusal(oam.RefusalStorageMaximum, over)
}

// overMaximum is the one comparison of a quantity with a policy maximum. It
// returns the text of the refusal when current is over max, and "" when it is
// not or either is unset. The text is the same for every resource, so the
// class cannot be read from it: the caller gives it.
func overMaximum(current, max, label string) (string, error) {
	if max == "" || current == "" {
		return "", nil
	}
	// A text the upstream parser or the comparison would stall on is refused
	// first (go-kure/launcher#1967). A size past int64 is left to the
	// comparison, as the upstream parser reads it.
	if err := builtin.CheckQuantityText(current); err != nil {
		return "", errors.Wrapf(err, "invalid %s value %q", label, current)
	}
	currentQty, err := resource.ParseQuantity(current)
	if err != nil {
		return "", errors.Wrapf(err, "invalid %s value %q", label, current)
	}
	maxQty, err := resource.ParseQuantity(max)
	if err != nil {
		return "", errors.Wrapf(err, "invalid enforced max %s value %q", label, max)
	}
	if currentQty.Cmp(maxQty) > 0 {
		return fmt.Sprintf("%s %q exceeds enforced maximum %q", label, current, max), nil
	}
	return "", nil
}

func enforceAllowedRegistries(image string, allowed []string) error {
	if len(allowed) == 0 {
		return nil
	}
	imageHost := registryHost(image)
	for _, registry := range allowed {
		if imageHost == strings.TrimRight(registry, "/") {
			return nil
		}
	}
	return oam.NewPolicyRefusal(oam.RefusalRegistry, fmt.Sprintf("image %q is not from an allowed registry %v", image, allowed))
}

func registryHost(image string) string {
	ref := image
	if at := strings.IndexByte(ref, '@'); at != -1 {
		ref = ref[:at]
	}
	if colon := strings.LastIndexByte(ref, ':'); colon != -1 {
		if !strings.Contains(ref[colon:], "/") {
			ref = ref[:colon]
		}
	}
	before, _, ok := strings.Cut(ref, "/")
	if !ok {
		return "docker.io"
	}
	candidate := before
	if strings.ContainsAny(candidate, ".:") || candidate == "localhost" {
		return candidate
	}
	return "docker.io"
}

func enforceMaxStorageSize(current, max string) error {
	return enforceMaxStorageAt(current, max, "storageSize")
}

// enforcePrivileged rejects an authored `securityContext.privileged: true` when
// the environment policy does not allow it. This is the one securityContext
// field with a matching pre-existing EnvironmentPolicy hook (oam.EnvironmentPolicy.AllowPrivileged,
// declared but previously uncallable from this package since no property could
// ever produce a non-nil SecurityContext) — reusing it here, rather than adding
// a new mechanism, closes the gap the new `securityContext` property would
// otherwise open: an author could set privileged:true with nothing checking it.
// The pod-level fields (hostNetwork/hostPID/hostIPC — not part of this
// container-level property at all) have no existing EnvironmentPolicy hook and none is
// added here; see the go-kure/launcher#278 ledger. Of securityContext.capabilities,
// Add is enforced separately (enforceContainerCapabilities below); Drop is
// intentionally never checked against policy — dropping a capability is
// strictly hardening and can never violate one.
//
// NOTE on a naming collision: oam.EnvironmentPolicy already declares AllowedCapabilities/
// ForbiddenCapabilities/RequiredCapabilities, but those gate OAM trait-type
// usage (e.g. "ingress", "autoscaling"), not corev1 Linux capability strings
// (e.g. "NET_ADMIN") — their only call site is
// enforceCapabilityConstraints in transform.go, operating on the authored
// Component.Traits[].Type plus the traits a component-position rule emitted. Wiring securityContext.capabilities.
// add/drop through those three methods, as suggested in a go-kure/launcher#278 review
// round, would check container capability strings against a policy list of
// trait-type names — always-fail or always-no-op depending on the data, never
// correct. Container capabilities are enforced separately, by
// enforceContainerCapabilities below, against the dedicated
// AllowedContainerCapabilities/ForbiddenContainerCapabilities accessor pair
// (go-kure/launcher#305).
// It also covers windowsOptions.hostProcess, which is the Windows equivalent of
// privileged: a HostProcess container runs directly on the host with the
// node's own privileges (upstream requires the pod-level and container-level
// values to agree and forbids mixing HostProcess and non-HostProcess
// containers), so gating it behind AllowPrivileged keeps one policy switch for
// one privilege level rather than letting the Windows spelling through
// unchecked. The container-level field is authorable (parseSecurityContext in
// common.go); the pod-wide rules are validateHostProcessContainers' in podspec.go.
func enforcePrivileged(sc *corev1.SecurityContext, allowed bool) error {
	if sc == nil || allowed {
		return nil
	}
	if sc.Privileged != nil && *sc.Privileged {
		return oam.NewPolicyRefusal(oam.RefusalPrivileged, "securityContext.privileged is not allowed by environment policy")
	}
	if wo := sc.WindowsOptions; wo != nil && wo.HostProcess != nil && *wo.HostProcess {
		return oam.NewPolicyRefusal(oam.RefusalPrivileged, "securityContext.windowsOptions.hostProcess is not allowed by environment policy")
	}
	return nil
}

// enforcePodHostProcess is the pod-level half of the HostProcess gate above.
// podSecurityContext.windowsOptions.hostProcess is authorable (see
// parseWindowsOptions in podspec.go) and, per upstream validateWindows, it
// decides the privilege level of every container in the pod: a pod marked
// HostProcess may contain only HostProcess containers, which run with the
// node's privileges. Without this check the pod-level spelling would bypass
// AllowPrivileged entirely, since enforcePrivileged only ever sees container
// security contexts.
func enforcePodHostProcess(cfg PodSpecConfig, allowed bool) error {
	if allowed || cfg.SecurityContext == nil {
		return nil
	}
	wo := cfg.SecurityContext.WindowsOptions
	if wo != nil && wo.HostProcess != nil && *wo.HostProcess {
		return oam.NewPolicyRefusal(oam.RefusalPrivileged, "podSecurityContext.windowsOptions.hostProcess is not allowed by environment policy")
	}
	return nil
}

// enforceHostPathVolumes rejects an authored hostPath volume when the
// environment policy does not allow it. Same shape and same reused-not-new-
// mechanism rationale as enforcePrivileged above: oam.EnvironmentPolicy.AllowHostPathVolumes
// is a pre-existing method (default-deny even for NoopPolicy, see pkg/oam/policy.go)
// that had nothing to call it — parseVolumes could not produce a hostPath source
// before the shared pod/container schema landed. A hostPath volume mounts an
// arbitrary path from the node's own filesystem into the Pod, so an unenforced
// policy denial here is a container-escape-adjacent gap, not merely a style one.
func enforceHostPathVolumes(volumes []corev1.Volume, allowed bool) error {
	if allowed {
		return nil
	}
	for _, v := range volumes {
		if v.HostPath != nil {
			return oam.NewPolicyRefusal(oam.RefusalHostPath, fmt.Sprintf("volume %q: hostPath volumes are not allowed by environment policy", v.Name))
		}
	}
	return nil
}

// enforcePersistentVolumePolicy holds a PersistentVolume's spec to the
// environment policy. It is the one check for every path that can produce the
// object: the persistentvolume kind, and the shared rendered-object check
// (enforceRenderedObjectPolicy) that template delivery, passthrough and
// manifests run. prefix is the path of the spec within what is named in the
// refusal: empty for the kind's properties, "spec." for an object.
//
// A hostPath source is refused unless the policy allows hostPath volumes, as a
// pod's hostPath volume is (enforceHostPathVolumes), and so is a local source:
// both name a path on the node, and a pod that binds the volume through a
// claim reads and writes that path. capacity.storage is held to the storage
// maximum, as the storage a claim requests is.
//
// Not covered: a csi or flexVolume source. Each names a driver and options
// only the driver interprets, and no field says whether a node path is exposed;
// a pod's csi and flexVolume volumes are unchecked for the same reason
// (item 12 of go-kure/launcher#794). The other sources of
// corev1.PersistentVolumeSource each name a remote endpoint or disk, not a path
// on the node.
func enforcePersistentVolumePolicy(prefix string, spec *corev1.PersistentVolumeSpec, p oam.EnvironmentPolicy) error {
	if !p.AllowHostPathVolumes() {
		if spec.HostPath != nil {
			return oam.NewPolicyRefusal(oam.RefusalHostPath, fmt.Sprintf("%shostPath: hostPath volumes are not allowed by environment policy", prefix))
		}
		if spec.Local != nil {
			return oam.NewPolicyRefusal(oam.RefusalHostPath, fmt.Sprintf("%slocal: local volumes expose a path on the node, as hostPath volumes do, and are not allowed by environment policy", prefix))
		}
	}
	if q, ok := spec.Capacity[corev1.ResourceStorage]; ok {
		return enforceMaxStorageAt(q.String(), p.MaxStorageSize(), prefix+"capacity.storage")
	}
	return nil
}

// enforceExplicitSecretObject refuses a core Secret a document carries as an
// object, under a policy that forbids explicit secrets
// (oam.ExplicitSecretPolicy): the passthrough component's object, and each
// object a manifests source yields. It asks what the secret trait asks, and
// like the trait it does not look at what the Secret holds: one with no entry
// is refused too. The message quotes nothing of the object.
//
// A Secret is told by its group and kind, so one that stayed unstructured
// because it sets a field the vendored type does not declare is refused as
// well, and a custom resource of that kind in another group is not.
//
// An object that holds a pod spec (documentPodSpec) has its containers' probes
// and lifecycle hooks held to the same policy (enforcePodSpecHeaderCredentials):
// a credential header there is secret material the object carries too.
//
// Not covered: a Secret a chart renders under template delivery. Its content
// comes from the chart and its values, not from the document, and the
// document's own sensitive values are refused where they are set (secretValues).
// The same holds for a credential header in a pod a chart renders.
func enforceExplicitSecretObject(obj client.Object, p oam.EnvironmentPolicy) error {
	if oam.ExplicitSecretsAllowed(p) {
		return nil
	}
	_, typed := obj.(*corev1.Secret)
	if gvk := obj.GetObjectKind().GroupVersionKind(); !typed && (gvk.Group != "" || gvk.Kind != "Secret") {
		if path, ps := documentPodSpec(obj); ps != nil {
			return enforcePodSpecHeaderCredentials(path, ps, p)
		}
		return nil
	}
	return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, "the object is a Secret, and the environment policy forbids explicit secrets; reference a Secret created out of band instead")
}

// documentPodSpec is renderedPodSpec of an object a document carries, which
// passthrough hands over as it was authored: a workload kind still unstructured
// is decoded first (policyObject). One that does not decode has no spec read
// here; the rendered-object check refuses it as unreadable.
func documentPodSpec(obj client.Object) (string, *corev1.PodSpec) {
	if u, ok := obj.(*unstructured.Unstructured); ok && isWorkloadGVK(u.GroupVersionKind()) {
		typed, err := policyObject(u)
		if err != nil {
			return "", nil
		}
		obj = typed
	}
	return renderedPodSpec(obj)
}

// credentialHeaders are the request headers whose value is a credential.
var credentialHeaders = []string{"Authorization", "Proxy-Authorization"}

// credentialHeader reports whether name is a request header whose value is a
// credential, compared as HTTP compares header names: in any case.
func credentialHeader(name string) bool {
	for _, c := range credentialHeaders {
		if strings.EqualFold(strings.TrimSpace(name), c) {
			return true
		}
	}
	return false
}

// httpHandler is one httpGet handler a container's kubelet calls: a probe's or a
// lifecycle hook's, with at the path it is written at; empty where the caller's
// own path already names the handler.
type httpHandler struct {
	at  string
	get *corev1.HTTPGetAction
}

// enforceHeaderCredentials refuses, under a policy that forbids explicit secrets
// (go-kure/launcher#1860), the first header of the handlers that names a
// credential (credentialHeader): the kubelet sends its value from the pod spec,
// which holds it in the clear. The refusal names the header's path and its name,
// never its value. A handler with no httpGet passes.
func enforceHeaderCredentials(p oam.EnvironmentPolicy, handlers ...httpHandler) error {
	if oam.ExplicitSecretsAllowed(p) {
		return nil
	}
	for _, h := range handlers {
		if h.get == nil {
			continue
		}
		at := "httpGet.httpHeaders"
		if h.at != "" {
			at = h.at + "." + at
		}
		for i, header := range h.get.HTTPHeaders {
			if credentialHeader(header.Name) {
				return oam.NewPolicyRefusal(oam.RefusalExplicitSecret, fmt.Sprintf(
					"%s[%d]: names the %q header, whose value the kubelet sends from the pod spec, where it is held in the clear, and the environment policy forbids explicit secrets; probe an endpoint that needs no credential, or use an exec handler that reads the credential from a mounted Secret",
					at, i, header.Name))
			}
		}
	}
	return nil
}

// probeHandler is the httpHandler of a probe written at at; a nil probe has none.
func probeHandler(at string, probe *corev1.Probe) httpHandler {
	if probe == nil {
		return httpHandler{at: at}
	}
	return httpHandler{at: at, get: probe.HTTPGet}
}

// lifecycleHandlers are the httpHandlers of the two hooks of l, written below at.
func lifecycleHandlers(at string, l *corev1.Lifecycle) []httpHandler {
	if l == nil {
		return nil
	}
	var out []httpHandler
	for _, hook := range []struct {
		name    string
		handler *corev1.LifecycleHandler
	}{{"postStart", l.PostStart}, {"preStop", l.PreStop}} {
		if hook.handler != nil {
			out = append(out, httpHandler{at: at + "." + hook.name, get: hook.handler.HTTPGet})
		}
	}
	return out
}

// containerHandlers are the httpHandlers of a container as the API type writes
// them: its three probes and its two lifecycle hooks, each at its field's path
// below prefix.
func containerHandlers(prefix string, c *corev1.Container) []httpHandler {
	return append([]httpHandler{
		probeHandler(prefix+"livenessProbe", c.LivenessProbe),
		probeHandler(prefix+"readinessProbe", c.ReadinessProbe),
		probeHandler(prefix+"startupProbe", c.StartupProbe),
	}, lifecycleHandlers(prefix+"lifecycle", c.Lifecycle)...)
}

// roleHandlers are the httpHandlers of a container written in the shared
// container fragment: `probes.<readiness|liveness|startup>` and
// `lifecycle.<postStart|preStop>`, below prefix.
func roleHandlers(prefix string, probes ProbeConfig, l *corev1.Lifecycle) []httpHandler {
	return append([]httpHandler{
		probeHandler(prefix+"probes.readiness", probes.Readiness),
		probeHandler(prefix+"probes.liveness", probes.Liveness),
		probeHandler(prefix+"probes.startup", probes.Startup),
	}, lifecycleHandlers(prefix+"lifecycle", l)...)
}

// enforcePodSpecHeaderCredentials holds the probes and lifecycle hooks of every
// init and regular container of ps to enforceHeaderCredentials. label prefixes
// the path as enforcePodTemplatePolicy's errors are prefixed; each container is
// named by its list, position and name, as there.
func enforcePodSpecHeaderCredentials(label string, ps *corev1.PodSpec, p oam.EnvironmentPolicy) error {
	if ps == nil || oam.ExplicitSecretsAllowed(p) {
		return nil
	}
	under := func(field string) string {
		if label == "" {
			return field
		}
		return label + "." + field
	}
	for _, list := range []struct {
		name       string
		containers []corev1.Container
	}{{"initContainers", ps.InitContainers}, {"containers", ps.Containers}} {
		for i := range list.containers {
			c := &list.containers[i]
			if err := enforceHeaderCredentials(p, containerHandlers("", c)...); err != nil {
				return errors.Wrap(err, fmt.Sprintf("%s[%d] %q", under(list.name), i, c.Name))
			}
		}
	}
	return nil
}

// enforceExtraContainer checks one non-main container (an init container or
// sidecar) against the same four policy gates the main container gets.
// Errors are prefixed with the authored list position and name so the
// failing entry is identifiable.
func enforceExtraContainer(kind string, i int, name, image string,
	res ResourceRequirements, sc *corev1.SecurityContext, p oam.EnvironmentPolicy) error {
	if err := enforceMaxResources(res, p.MaxCPU(), p.MaxMemory()); err != nil {
		return errors.Wrapf(err, "%s[%d] %q", kind, i, name)
	}
	if err := enforceAllowedRegistries(image, p.AllowedRegistries()); err != nil {
		return errors.Wrapf(err, "%s[%d] %q", kind, i, name)
	}
	if err := enforcePrivileged(sc, p.AllowPrivileged()); err != nil {
		return errors.Wrapf(err, "%s[%d] %q", kind, i, name)
	}
	if err := enforceContainerCapabilities(sc, p.AllowedContainerCapabilities(), p.ForbiddenContainerCapabilities()); err != nil {
		return errors.Wrapf(err, "%s[%d] %q", kind, i, name)
	}
	return nil
}

// normalizeCapability upper-cases a Linux capability string and strips a
// leading "CAP_" prefix, so "NET_ADMIN", "CAP_NET_ADMIN" and "net_admin" all
// compare equal. parseCapabilityList (common.go) does no normalisation of its
// own, so authored values reach here in any of these spellings; this policy's
// own normalisation treats them as the same capability for allow/forbid
// matching. This is a deliberate, policy-defined aliasing, not a runtime
// equivalence Kubernetes itself enforces — contrast the exact-string
// CAP_SYS_ADMIN check in parseSecurityContext (common.go), which intentionally
// does not alias because it mirrors real Kubernetes admission's own
// exact-string scope. Applied to both authored values and policy-list entries:
// a forbidden-list entry spelled "NET_ADMIN" must still catch an authored
// "CAP_NET_ADMIN", and a policy list itself spelled non-canonically
// ("cap_net_admin") must still match a canonically-authored value.
func normalizeCapability(capability string) string {
	return strings.TrimPrefix(strings.ToUpper(capability), "CAP_")
}

// containsCapability reports whether normalizeCapability(capability) appears
// in list after normalising every entry of list the same way.
func containsCapability(list []string, capability string) bool {
	target := normalizeCapability(capability)
	for _, c := range list {
		if normalizeCapability(c) == target {
			return true
		}
	}
	return false
}

// enforceContainerCapabilities rejects an authored securityContext.capabilities.add
// entry that the environment policy does not permit. Default-allow,
// forbidden-list-first semantics (go-kure/launcher#305): nil/empty allowed
// means no restriction; nil/empty forbidden means no forbids; forbidden wins
// when an entry appears in both.
//
// Capabilities.Drop is never checked — dropping a capability is strictly
// hardening and can never violate a policy.
//
// "ALL" is special-cased symmetrically, on both sides. On the forbidden
// side: a forbidden entry that normalises to ALL (e.g. "ALL", "all" or
// "CAP_ALL") means "no capability may ever be added" — every entry in
// Capabilities.Add is rejected unconditionally, without even consulting
// allowed (forbidden always wins). On the authored side: ALL grants every
// Linux capability, so authoring it necessarily includes whatever is in
// forbidden — an authored entry that normalises to ALL is rejected whenever
// forbidden is non-empty, regardless of whether an entry that normalises to
// ALL literally appears in forbidden; checking only list membership there
// would let an author bypass a forbidden-list entry like NET_ADMIN simply by
// authoring ALL instead. When forbidden is empty (and contains no entry that
// normalises to ALL), an authored ALL is checked against allowed like any
// other entry — an opt-in allowlist that omits ALL already rejects it with
// no special-casing needed.
func enforceContainerCapabilities(sc *corev1.SecurityContext, allowed, forbidden []string) error {
	if sc == nil || sc.Capabilities == nil {
		return nil
	}
	if len(sc.Capabilities.Add) > 0 && containsCapability(forbidden, "ALL") {
		return oam.NewPolicyRefusal(oam.RefusalContainerCapability, fmt.Sprintf("securityContext.capabilities.add: %q is forbidden by environment policy (forbidden list contains ALL)", string(sc.Capabilities.Add[0])))
	}
	for _, raw := range sc.Capabilities.Add {
		capability := string(raw)
		normalized := normalizeCapability(capability)

		if normalized == "ALL" && len(forbidden) > 0 {
			return oam.NewPolicyRefusal(oam.RefusalContainerCapability, fmt.Sprintf("securityContext.capabilities.add: %q is forbidden by environment policy", capability))
		}
		if containsCapability(forbidden, capability) {
			return oam.NewPolicyRefusal(oam.RefusalContainerCapability, fmt.Sprintf("securityContext.capabilities.add: %q is forbidden by environment policy", capability))
		}
		if len(allowed) > 0 && !containsCapability(allowed, capability) {
			return oam.NewPolicyRefusal(oam.RefusalContainerCapability, fmt.Sprintf("securityContext.capabilities.add: %q is not allowed by environment policy", capability))
		}
	}
	return nil
}

func applyDefaultReplicas(current int32, explicit bool, dflt *int32) int32 {
	if explicit || dflt == nil {
		return current
	}
	return *dflt
}

// applyReportedReplicas is applyDefaultReplicas that also reports the default to
// log, as the value at path, when it applies (go-kure/launcher#1234).
func applyReportedReplicas(log *oam.PolicyDefaultLog, path string, current int32, explicit bool, dflt *int32) int32 {
	if !explicit && dflt != nil {
		log.ReportPolicyDefault(path, "DefaultReplicas", "")
	}
	return applyDefaultReplicas(current, explicit, dflt)
}

// applyReportedQuantity is applyDefaultQuantity that also reports the default to
// log, as the value at path from the EnvironmentPolicy accessor, when it fills the entry.
func applyReportedQuantity(log *oam.PolicyDefaultLog, path, accessor string, rl *corev1.ResourceList, name corev1.ResourceName, dflt string) error {
	_, authored := (*rl)[name]
	if err := applyDefaultQuantity(rl, name, dflt); err != nil {
		return err
	}
	if !authored && dflt != "" {
		log.ReportPolicyDefault(path, accessor, "")
	}
	return nil
}

// quantityString returns the string form of rl[name], or "" if rl is nil or
// name is absent — bridging corev1.ResourceList (the real
// map[ResourceName]resource.Quantity type ResourceRequirements now embeds) to
// enforceMaxResource's string-based comparison.
func quantityString(rl corev1.ResourceList, name corev1.ResourceName) string {
	if rl == nil {
		return ""
	}
	if q, ok := rl[name]; ok {
		return q.String()
	}
	return ""
}

// enforceMaxResources rejects a config whose *effective* cpu/memory requests or
// limits exceed the policy maxima. "Effective" is what Generate will emit:
// authored values, then the policy defaults ApplyPolicy just applied, then this
// package's intrinsic fallbacks (buildResourceRequirements — 100m cpu request,
// 128Mi memory request, memory limit mirroring the memory request). Enforcing
// against res directly let an omitted value ship above the cap, since the
// intrinsic fallback is injected after ApplyPolicy runs (go-kure/launcher#251).
//
// Read-only: buildResourceRequirements deep-copies its maps, so the caller's
// Resources are untouched and generated output is unchanged.
func enforceMaxResources(res ResourceRequirements, maxCPU, maxMemory string) error {
	if maxCPU == "" && maxMemory == "" {
		return nil
	}
	// An unlimited limit has no value to compare, and no value is not a bound:
	// where the policy sets a maximum for that resource the author's opt-out is
	// refused rather than read as under it (go-kure/launcher#1181).
	for _, u := range []struct {
		unlimited bool
		max, name string
	}{
		{res.NoCPULimit, maxCPU, "cpu"},
		{res.NoMemoryLimit, maxMemory, "memory"},
	} {
		if u.unlimited && u.max != "" {
			return oam.NewPolicyRefusal(oam.RefusalResourceMaximum, fmt.Sprintf(
				"%s limit %q exceeds enforced maximum %q: an unlimited limit has no upper bound, so it cannot stay under a maximum; give %s a quantity at or under it",
				u.name, unlimitedLimit, u.max, "limits."+u.name))
		}
	}
	eff := buildResourceRequirements(res)

	checks := []struct {
		effective corev1.ResourceList
		authored  corev1.ResourceList
		name      corev1.ResourceName
		max       string
		label     string
	}{
		{eff.Requests, res.Requests, corev1.ResourceCPU, maxCPU, "cpu request"},
		{eff.Limits, res.Limits, corev1.ResourceCPU, maxCPU, "cpu limit"},
		{eff.Requests, res.Requests, corev1.ResourceMemory, maxMemory, "memory request"},
		{eff.Limits, res.Limits, corev1.ResourceMemory, maxMemory, "memory limit"},
	}
	for _, c := range checks {
		effVal := quantityString(c.effective, c.name)
		label := c.label
		// Absent from the authored/policy-defaulted value but present in the
		// effective one: this package's intrinsic fallback produced it, and
		// the author has no idea where the number came from.
		if effVal != "" && quantityString(c.authored, c.name) == "" {
			label += " (generated default)"
		}
		if err := enforceMaxResource(effVal, c.max, label); err != nil {
			return err
		}
	}
	return nil
}

// applyPolicyLimitDefaults applies the policy's default cpu and memory limits
// (tier 2) to the limits the author left unmentioned, skipping a resource the
// author opted out of with `unlimited` (tier 1, go-kure/launcher#1181). The
// opt-out also stops buildResourceRequirements' memory-limit mirror. Each limit it
// fills is reported to log under the property path the author would have written:
// prefix, then "resources.limits.<name>".
func (r *ResourceRequirements) applyPolicyLimitDefaults(p oam.EnvironmentPolicy, log *oam.PolicyDefaultLog, prefix string) error {
	if !r.NoCPULimit {
		if err := applyReportedQuantity(log, prefix+"resources.limits.cpu", "DefaultCPULimit", &r.Limits, corev1.ResourceCPU, p.DefaultCPULimit()); err != nil {
			return err
		}
	}
	if !r.NoMemoryLimit {
		if err := applyReportedQuantity(log, prefix+"resources.limits.memory", "DefaultMemoryLimit", &r.Limits, corev1.ResourceMemory, p.DefaultMemoryLimit()); err != nil {
			return err
		}
	}
	return nil
}

// applyPolicyRequestDefaults applies the policy's default cpu and memory requests
// to the requests the author left unmentioned: first capPolicyRequestDefaults, then
// the defaults themselves. Each value it sets is reported to log under prefix, then
// "resources.requests.<name>".
func (r *ResourceRequirements) applyPolicyRequestDefaults(p oam.EnvironmentPolicy, log *oam.PolicyDefaultLog, prefix string) error {
	r.capPolicyRequestDefaults(p, log, prefix)
	if err := applyReportedQuantity(log, prefix+"resources.requests.cpu", "DefaultCPURequest", &r.Requests, corev1.ResourceCPU, p.DefaultCPURequest()); err != nil {
		return err
	}
	return applyReportedQuantity(log, prefix+"resources.requests.memory", "DefaultMemoryRequest", &r.Requests, corev1.ResourceMemory, p.DefaultMemoryRequest())
}

// applyContainerPolicyDefaults applies the policy's default requests, then its
// default limits, to the main container and to every init container and sidecar
// (go-kure/launcher#1581): each container takes them by the same rules. An entry
// is reported at its own path: the main container's, with "initContainers[<i>]."
// or "sidecars[<i>]." in front. The entries are written by index, so the defaults
// land in the config Generate reads. A kind without sidecars passes nil.
//
// A default limit that lands under the container's request is refused
// (go-kure/launcher#1582): see checkDefaultedLimits.
func applyContainerPolicyDefaults(p oam.EnvironmentPolicy, log *oam.PolicyDefaultLog, main *ResourceRequirements,
	inits []InitContainerConfig, sidecars []SidecarContainerConfig) error {
	apply := func(r *ResourceRequirements, prefix string) error {
		if err := r.applyPolicyRequestDefaults(p, log, prefix); err != nil {
			return err
		}
		if err := r.applyPolicyLimitDefaults(p, log, prefix); err != nil {
			return err
		}
		return r.checkDefaultedLimits(log, prefix)
	}
	if err := apply(main, ""); err != nil {
		return err
	}
	for i := range inits {
		if err := apply(&inits[i].Resources, fmt.Sprintf("initContainers[%d].", i)); err != nil {
			return err
		}
	}
	for i := range sidecars {
		if err := apply(&sidecars[i].Resources, fmt.Sprintf("sidecars[%d].", i)); err != nil {
			return err
		}
	}
	return nil
}

// checkDefaultedLimits refuses a request above its limit once the policy's
// defaults are applied (go-kure/launcher#1582): the apiserver refuses such a
// container. For a document, only a policy default limit can produce one here:
// an authored pair is checked when it is parsed (validateResourceRequestLimit),
// and a default request is held to an authored limit (capPolicyRequestDefaults).
//
// What the policy filled is read from log, at the paths the defaults are
// reported under, so a second ApplyPolicy answers as the first did. Where the
// policy filled the limit, the error says whose the request is: the author's,
// who then has a remedy, or the policy's own default. A pair the policy did not
// fill the limit of (a config built through the Go API, which the parser never
// saw) gets the parser's own check and words. prefix names the container, as in
// applyContainerPolicyDefaults.
//
// Only the author's request is a policy refusal with a class,
// oam.RefusalResourceDefaultLimit (go-kure/launcher#1580): an authored value
// caused it. The other two have no authored value to point at and stay plain
// errors.
func (r *ResourceRequirements) checkDefaultedLimits(log *oam.PolicyDefaultLog, prefix string) error {
	filled := map[string]bool{}
	for _, d := range log.PolicyDefaults() {
		filled[d.Path] = true
	}
	for _, name := range []corev1.ResourceName{corev1.ResourceCPU, corev1.ResourceMemory} {
		request, hasRequest := r.Requests[name]
		limit, hasLimit := r.Limits[name]
		if !hasRequest || !hasLimit || request.Cmp(limit) <= 0 || !filled[fmt.Sprintf("%sresources.limits.%s", prefix, name)] {
			continue
		}
		if filled[fmt.Sprintf("%sresources.requests.%s", prefix, name)] {
			return errors.Errorf("%sresources: the policy's default %s request %q is above its default limit %q: the policy must set a default request at or under its default limit",
				prefix, name, request.String(), limit.String())
		}
		return oam.NewPolicyRefusal(oam.RefusalResourceDefaultLimit, fmt.Sprintf(
			"%sresources.requests.%s %q is above the policy's default limit %q: write %sresources.limits.%s, or lower the request",
			prefix, name, request.String(), limit.String(), prefix, name))
	}
	if err := validateResourceRequestLimit(r.Requests, r.Limits); err != nil {
		return errors.Errorf("%s%w", prefix, err)
	}
	return nil
}

// applyDefaultQuantity sets (*rl)[name] = dflt when rl has no entry for name
// (the author left this specific resource name unmentioned — map-key presence
// is ResourceRequirements' equivalent of the old explicitResourceFlags bool,
// now removed) and dflt is non-empty (the policy has a default for it); *rl
// is allocated on first write if nil. A negative default is refused, as an
// authored quantity is (parseResourceList): Kubernetes rejects a negative
// request or limit at apply time, so accepting one here would only move the
// failure from build to apply. Zero stays accepted, as it does when authored.
func applyDefaultQuantity(rl *corev1.ResourceList, name corev1.ResourceName, dflt string) error {
	if _, ok := (*rl)[name]; ok || dflt == "" {
		return nil
	}
	q, err := resource.ParseQuantity(dflt)
	if err != nil {
		return errors.Errorf("policy default for %s: invalid quantity %q: %w", name, dflt, err)
	}
	if q.Sign() < 0 {
		return errors.Errorf("policy default for %s: quantity must not be negative, got %q", name, dflt)
	}
	if *rl == nil {
		*rl = corev1.ResourceList{}
	}
	(*rl)[name] = q
	return nil
}

// enforceHostNamespaces rejects an authored hostNetwork / hostPID / hostIPC when
// the environment policy does not allow that host namespace. Same reused-not-new
// rationale as enforcePrivileged and enforceHostPathVolumes above: the three
// oam.EnvironmentPolicy accessors pre-date the shared pod-level schema (go-kure/launcher#342)
// and had nothing to call them because no component could author those fields.
// Each is default-deny, including under NoopPolicy. Sharing the node's network,
// PID or IPC namespace is a container-isolation bypass, so an unenforced denial
// here would be a real gap.
// enforcePodResources applies the policy's MaxCPU/MaxMemory to the pod-level
// `podResources` budget (PodSpec.Resources), the sibling of the per-container
// check enforceMaxResources performs. Without it an author could keep the main
// container under the maximum and put an arbitrarily large request or limit on
// the pod itself, which the scheduler charges against the node exactly the same
// way. Unlike the container check there is no intrinsic default to fall back on:
// pod-level resources are written only when authored, so an unset budget is
// simply unconstrained and no "(generated default)" label can apply.
func enforcePodResources(cfg PodSpecConfig, maxCPU, maxMemory string) error {
	if cfg.Resources == nil || (maxCPU == "" && maxMemory == "") {
		return nil
	}
	checks := []struct {
		list  corev1.ResourceList
		name  corev1.ResourceName
		max   string
		label string
	}{
		{cfg.Resources.Requests, corev1.ResourceCPU, maxCPU, "podResources cpu request"},
		{cfg.Resources.Limits, corev1.ResourceCPU, maxCPU, "podResources cpu limit"},
		{cfg.Resources.Requests, corev1.ResourceMemory, maxMemory, "podResources memory request"},
		{cfg.Resources.Limits, corev1.ResourceMemory, maxMemory, "podResources memory limit"},
	}
	for _, c := range checks {
		if err := enforceMaxResource(quantityString(c.list, c.name), c.max, c.label); err != nil {
			return err
		}
	}
	return nil
}

func enforceHostNamespaces(cfg PodSpecConfig, p oam.EnvironmentPolicy) error {
	if cfg.HostNetwork && !p.AllowHostNetwork() {
		return oam.NewPolicyRefusal(oam.RefusalHostNamespace, "hostNetwork is not allowed by environment policy")
	}
	if cfg.HostPID && !p.AllowHostPID() {
		return oam.NewPolicyRefusal(oam.RefusalHostNamespace, "hostPID is not allowed by environment policy")
	}
	if cfg.HostIPC && !p.AllowHostIPC() {
		return oam.NewPolicyRefusal(oam.RefusalHostNamespace, "hostIPC is not allowed by environment policy")
	}
	return nil
}
