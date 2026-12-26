package oam

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// checkModelBuildTimeout refuses a negative ModelBuildTimeout. Every entry that takes a
// TransformContext and starts a build of its own calls it: Transform and LowerRaws, so a
// negative value never reads as the default.
func (ctx TransformContext) checkModelBuildTimeout() error {
	if ctx.ModelBuildTimeout < 0 {
		return errors.Errorf("invalid TransformContext.ModelBuildTimeout %s: must not be negative", ctx.ModelBuildTimeout)
	}
	return nil
}

// ValidateAndApplyDefaults is implemented by built-in TraitHandlers that accept
// rendering keys from ClusterProfile. Called at ClusterProfile evaluation time,
// before any Application is processed. See design-capability-schema.md §2.2.
type ValidateAndApplyDefaults interface {
	ValidateAndApplyDefaults(rendering map[string]any) (map[string]any, error)
}

// TransformContext carries per-transform state passed to the pipeline.
type TransformContext struct {
	ClusterID   string
	TenantID    string
	Environment string
	// PackageName is the name of the package the application was built from. Set,
	// the generated objects carry the app.kubernetes.io labels, plain ones no
	// selector names (plain_labels.go). AppVersion is that package's version,
	// their version label; "" for none.
	PackageName   string
	AppVersion    string
	TeamID        string
	Namespace     string // overrides OAM metadata.namespace when set; a DNS-1123 label
	FluxNamespace string // Flux control-plane namespace; "" means use component namespace; a DNS-1123 label
	// GroupsWaitForFluxObjects is the consumer's statement that its delivery
	// makes a group Ready only once the group's Flux objects are Ready: kure's
	// UmbrellasDoNotWait, for example, or wait: true on the group bundles. Under
	// it the transform refuses a Secret a generated source requires that a
	// trait makes in a later group than a consumer of the source, which would
	// never converge (go-kure/launcher#1039). Unset: launcher assumes default
	// delivery and does not refuse.
	GroupsWaitForFluxObjects bool
	Policy                   EnvironmentPolicy
	Capabilities             map[string]CapabilityBinding
	// Classes is the ClusterProfile's spec.classes, which a class property and
	// every claim without a class resolve against (go-kure/launcher#2074). The
	// transform holds it to the rules ParseClusterProfile does. Non-authorable
	// platform input, like Capabilities.
	Classes []ClusterClass
	// Metrics is the ClusterProfile's spec.metrics: where the cluster's metrics
	// collector connects from. A component a monitoring trait scrapes, whose
	// pods a NetworkPolicy of the build selects for ingress, gets
	// <component>-allow-metrics from it; with PackageBuild and no source that
	// case is refused. Non-authorable platform input, like Capabilities.
	Metrics *ClusterMetrics
	// PackageBuild asks for what a package build refuses before anything is
	// generated or fetched (PackageBuildRefuser, and the tier annotation). Its
	// caller is the package build's Build (go-kure/launcher#2080), which checks
	// the generated objects with CheckPackageObjects; unset, nothing changes.
	PackageBuild bool
	// NetworkPolicies is the ClusterProfile's spec.networkPolicies, read only
	// with PackageBuild: under "unenforced" the NetworkPolicies the transform
	// generates are left out and PolicyResult.OmittedNetworkPolicies lists them
	// (go-kure/launcher#2077). Non-authorable platform input, like Classes.
	NetworkPolicies string
	// classResolutions collects what PolicyResult.Classes reports.
	classResolutions *[]ClassResolution
	// traitNeeds collects what the TraitPlatformNeeds handlers answer for the
	// traits they are given, part of PolicyResult.PlatformNeeds.
	traitNeeds *[]PlatformNeed
	// requiredSecrets collects what PolicyResult.Secrets reports.
	requiredSecrets *[]RequiredSecret
	// warn is the Transformer's warning handler, for LoweringContext.Warnf.
	warn func(string)
	// TargetVersion is the Kubernetes release of the cluster the objects are for,
	// the ClusterProfile's spec.kubernetesVersion (go-kure/launcher#1230). When it
	// is set, generating an object that names a Service starting with a digit is
	// refused below the release where the RelaxedServiceNameValidation feature
	// gate is on by default, because the API server would refuse the Service. The
	// check runs when the objects are generated (GenerateApplications), not in
	// Transform, and it reads this field with FeatureGates below: a caller that leaves
	// this one nil gets no check. Non-authorable platform input, like EgressPeers.
	TargetVersion *KubernetesVersion
	// FeatureGates is the ClusterProfile's spec.featureGates (go-kure/launcher#1231):
	// each gate it names is on or off as it says, whatever release TargetVersion
	// implies, for the Service name check above. It is read only with TargetVersion:
	// a caller that leaves TargetVersion nil gets no check, whatever it sets here.
	// Non-authorable platform input, like TargetVersion.
	FeatureGates map[string]bool
	// EgressPeers carries downstream-supplied, graph-derived egress destinations keyed
	// by OAM component name. Non-authorable: never sourced from OAM YAML or
	// capability rendering, and never merged into trait properties. nil on the
	// kurel path, where egress synthesis is a no-op. A component a lowering rule
	// emitted under other names (the components a model emits) takes the peers of its emitted
	// name, else those of its authored component, and each gets its own policy
	// (go-kure/launcher#1829). A key that is the emitted name of one component and the
	// authored name of another fails the transform. A peer may carry the explicit
	// all-ports form (EgressPeer.AllPorts, go-kure/launcher#1851), which only this
	// input supplies.
	EgressPeers map[string][]netpol.EgressPeer
	// Domain is the label/annotation domain for derived platform keys (<domain>/tier,
	// <domain>/application, <domain>/component). Empty => DefaultDomain ("gokure.dev").
	// Non-authorable platform input; a downstream platform embedding launcher sets its own
	// domain. Validated as a DNS-1123 subdomain — an invalid value fails the transform,
	// and so does app.kubernetes.io, under which the plain labels are.
	//
	// "<domain>/application" and "<domain>/component" are what every selector launcher
	// writes picks pods by (go-kure/launcher#2075), and the transform puts them on what it
	// generates and on the pod templates among it: the application label on everything,
	// valued with the application's name, the component label on what a component owns,
	// valued with the authored component's name (go-kure/launcher#788). Both values are
	// ComponentLabelValue of the name.
	//
	// Both labels are authoritative (go-kure/launcher#790). On the objects launcher
	// generates, a value already under either key is the one launcher would write, or
	// generation fails, wherever the object holds labels that reach pods: its own, a pod
	// template's, and the metadata an operator puts on its pods (a CloudNativePG
	// Cluster's spec.inheritedMetadata, a Pooler's template, spec.podMetadata of the
	// Prometheus operator's kinds, the moverPodLabels of a VolSync mover, the pod
	// template of a cert-manager issuer's HTTP01 solvers, a Gateway's
	// spec.infrastructure). A workload whose selector requires another value for either
	// key is refused too, and so is one whose selector rules a label out of a pod
	// template that carries no value for it (DoesNotExist on the key, NotIn with the
	// value): its pods could not carry the label, so no selector launcher writes would
	// pick them. A workload selector the check cannot read fails generation, as an error
	// that is no *ComponentLabelError. Each of these refusals, and the one of a kind
	// component's `labels` property that holds another value under either key, is a
	// *ComponentLabelError and answers to ErrComponentLabelValue.
	//
	// A HelmRelease's post-renderer is not checked; it overwrites what the chart set
	// under either key.
	Domain string
	// IngressPeers carries platform-supplied, graph-derived target-side allows keyed by OAM
	// component name (the endpoint owner). Each IngressPeer names an endpoint (selector +
	// ports) and the sources allowed to reach it. Non-authorable, like EgressPeers. nil on the
	// kurel path, where endpoint-ingress synthesis is a no-op. A component emitted under other
	// names takes the peers of an emitted name, else those of its authored component, on its
	// first part by name, as EgressPeers does. An endpoint may carry the explicit all-ports
	// form (Endpoint.AllPorts, go-kure/launcher#1851), which only this input supplies.
	IngressPeers map[string][]netpol.IngressPeer
	// Naming is the consumer's say in the names launcher generates
	// (go-kure/launcher#787). It is asked at least once for each name of a role in
	// NameRoles that the author did not set: return a name and true to use it in
	// place of NameRequest.Default, or false to keep the default. A returned name
	// must be a DNS-1123 subdomain (a DNS-1123 label for the pooler and
	// workload-service roles, a DNS-1035 label for postgresql-cluster); it is
	// used as returned or refused, never shortened. Two names that end up naming one object, or one bundle, fail the
	// transform with both named. nil asks nothing: every name is the author's or
	// the default. Non-authorable platform input.
	//
	// It must be a pure function of its request: the same answer for the same
	// NameRequest, whenever and however often it is asked. A name is asked for at
	// least once in the transform, again by the output check of a type that
	// declares outputs (OutputProvider) for each name its provider resolves (a
	// provider that reads an already resolved Component.ObjectName() causes no
	// further call), and again by ComponentEndpointsNamed, which builds a
	// selector from the answer.
	Naming func(NameRequest) (string, bool)
	// EmitHook is the consumer's say in what a configuration-defined model emits
	// (go-kure/launcher#1261). It is called once for each component that a model's
	// lowering rule emits, in the order of the model's spec.components, after the whole render
	// succeeded, with the model, the id of the entry, the type as the model wrote it, the name
	// and a copy of the properties. A returned error fails the transform and names the model and
	// the entry. Go lowering rules and authored components never reach it. nil asks
	// nothing. Non-authorable platform input.
	EmitHook func(ModelEmit) error
	// ModelBuildTimeout is the time one build may spend on the renders of its
	// configuration-defined models, counted from the first (go-kure/launcher#1663).
	// Zero is the default of the model engine, one second; a negative value is
	// refused by Transform and LowerRaws. A caller that runs the engine on a loaded host, or that
	// sizes the limit to its own capacity, sets it. It holds inside a transform: a
	// query for the outputs of a component made outside one (ComponentOutputs,
	// ComponentOutputsNamed) keeps the default. The other limits of a build are
	// constants.
	// Non-authorable platform input; it travels on the allocator of the run, as
	// EmitHook does, because the first render of a build can be a query for outputs
	// made before the component is lowered.
	ModelBuildTimeout time.Duration
	// ReservedMetadataKeys names the label and annotation keys the consumer keeps
	// to itself (go-kure/launcher#790). An entry is a key ("example.com/owner",
	// "owner"), or a key prefix followed by "/" ("example.com/"), which reserves
	// every key under that prefix. An entry that is neither fails the transform.
	// Non-authorable platform input.
	//
	// A reserved key is refused on every object an application generates, whatever
	// put it there: a component's or a trait's property, an object written out in
	// full (passthrough, manifests), a chart launcher renders. The refusal comes
	// from generation (Application.Generate, GenerateApplications), with
	// ErrReservedMetadataKey, since a rendered chart's objects exist only then. It
	// is read on an object's own labels and annotations, on the pod template's of
	// a workload, of a PodTemplate and of a CloudNativePG Pooler, on
	// spec.inheritedMetadata of a CloudNativePG Cluster, on spec.podMetadata
	// of a Prometheus, a PrometheusAgent, an Alertmanager and a ThanosRuler, on
	// the moverPodLabels of a VolSync mover, on the pod template of a
	// cert-manager issuer's HTTP01 solvers, and on a Gateway's
	// spec.infrastructure.
	//
	// The keys launcher writes itself are not refused: the application and the
	// component label (Domain), and an annotation the platform sets on
	// an Ingress (the `ingress` trait's platform-reserved platformAnnotations,
	// which the `expose` trait fills), with the value it set. What is
	// added after generation is not read: the labels and annotations of a bundle,
	// what a config the consumer wraps around an application's after the transform
	// adds, and what a delivery workflow or the cluster adds. Neither is what a Flux
	// object hands on to the objects it applies, nor what a chart that Flux
	// installs renders in the cluster.
	ReservedMetadataKeys []string
	// names resolves and claims every name of this transform. Internal only: nil
	// on a caller-constructed ctx; TransformWithPolicy sets it. A pointer, so
	// every by-value ctx copy shares the one claim space.
	names *nameResolver
	// nameClaims is the transform's one name allocator: the lowering fixpoint
	// allocates from it, and names then claims into it, so a name a lowering rule
	// resolved and one resolved after lowering are held against each other.
	// Internal only: nil on a caller-constructed ctx; TransformWithPolicy sets it.
	nameClaims *NameAllocator
	// consumedCapabilities accumulates keys traits actually resolved against
	// Capabilities (go-kure/launcher#290) — populated by resolveCapability's call sites,
	// and by LoweringContext.Capability for a key a lowering rule reads
	// (go-kure/launcher#686) — read back into PolicyResult.ConsumedCapabilities at the
	// end of TransformWithPolicy.
	// Internal only: nil on a caller-constructed ctx; TransformWithPolicy inits it.
	// Reference type, so every by-value ctx copy through the pipeline shares one
	// map — same sharing pattern Capabilities/EgressPeers already rely on.
	consumedCapabilities map[string]struct{}
	// imageLevel is ImageReferenceLevelOf(Policy), set once by TransformWithPolicy
	// and copied into every LoweringContext the engine builds from it
	// (loweringContext), as Capabilities is (go-kure/launcher#1644). Internal only:
	// empty on a caller-constructed ctx, which reads as the default level.
	imageLevel ImageReferenceLevel
	// sourceLevel is SourceReferenceLevelOf(Policy), set beside imageLevel and
	// carried by loweringContext as it is.
	sourceLevel ImageReferenceLevel
	// reservedKeys is ReservedMetadataKeys as parsed, set by TransformWithPolicy
	// before it lowers and carried by loweringContext as imageLevel is, so a
	// lowering rule can hold a values tree it moves out of a HelmRelease to the
	// list (LoweringContext.CheckHelmValues, go-kure/launcher#1857). Internal
	// only: nil on a caller-constructed ctx, which reserves nothing.
	reservedKeys *reservedMetadataKeys
	// provenance records which source supplied each property leaf for
	// TransformWithProvenance. Internal only: nil on every other path, where each
	// recording step is a no-op; a pointer, so every by-value ctx copy records into
	// one report.
	provenance *provenanceRecorder
	// subAppDecorations accumulates, per component, each decorating trait
	// (SubApplicationDecorator) and the trait sub-applications it covers, recorded by
	// applyEntryTraits and applied by decorateSubApplications as the last step of
	// TransformWithPolicy. Internal only, initialized like consumedCapabilities; a
	// pointer so every by-value ctx copy appends to one slice.
	subAppDecorations *[]subAppDecoration
	// traitSubApps accumulates each application a trait ran on (a sibling
	// group's member, not the group) and the sub-applications that trait
	// appended, recorded by applyEntryTraits and read
	// by postProcessFluxNamespace. Internal only, shared like subAppDecorations.
	traitSubApps *[]traitSubApps
	// decoratorFills accumulates each config a trait put in place of its
	// component's own (a decorating trait adds no sub-application, so nothing
	// else reads it), with the trait's entry in the provenance report. Read by
	// recordDecoratorFills once every trait has applied, because what a decorator
	// fills can depend on a trait applied after it. Internal only, nil unless a
	// report is wanted, shared like subAppDecorations.
	decoratorFills *[]decoratorFill
	// podLayers holds, for each application whose config a trait replaced, what the
	// traits wrote, for the pod check at generation (pod_check.go). Nil when no pod
	// check is registered. Internal only, shared like subAppDecorations.
	podLayers podLayerSet
	// generatedSourceReaders maps each Flux object a lowering rule ordered after
	// a generated source to those sources (generatedSourceReaders), set once the
	// order is known and read by applyEntryTraits (fluxInputReaders). Internal
	// only; a map, so every by-value ctx copy reads the one set.
	generatedSourceReaders map[*stack.Application][]*stack.Application
	// subAppOrigins says who named each sub-application of the transform, a
	// trait's (recordSubAppOrigins) or a synthesized NetworkPolicy's
	// (resolveSynthesizedPolicyNames), for checkBundleApplicationNames. Internal
	// only; a map, so every by-value ctx copy records into one.
	subAppOrigins map[*stack.Application]subAppOrigin
	// peers is what a trait that names a peer by component reads (peerSource),
	// set once every component has its config. Internal only.
	peers peerSource
}

// subAppDecoration is one decorating trait of one component and the
// sub-applications that component's traits appended to bundle. entries are the
// entries bundle was built from, whose sibling group members the decoration must
// not rename.
type subAppDecoration struct {
	component string
	trait     Trait
	handler   TraitHandler
	bundle    *stack.Bundle
	entries   []componentEntry
	subApps   []*stack.Application
	// owner, policy and pods are what the pod check needs when the decorator
	// replaces a sub-application's config (podLayers); pods is nil when no check
	// is registered.
	owner  Component
	policy EnvironmentPolicy
	pods   podLayerSet
}

// fluxNamespaceSettable is implemented by ApplicationConfig types that emit
// Flux CRDs (HelmRelease, Kustomization, and the HelmRepository, OCIRepository,
// GitRepository and Bucket sources) and support per-request
// namespace re-stamping. Decorators that wrap such configs must also implement
// this interface and forward the call.
type fluxNamespaceSettable interface {
	SetFluxNamespace(string)
}

// deliveryPolicyTypes and deliveryTraitTypes are the Policy and Trait Kinds that
// say how an application is delivered rather than what it consists of: health
// checks and reconciliation settings of the delivering object, and patches and
// post-build substitution it applies. Launcher has no handler for them and sets
// none of those fields on a bundle (go-kure/launcher#781); a consumer that
// delivers through Flux registers its own. They are named here only so the "no
// handler" error can say that.
var (
	deliveryPolicyTypes = map[string]bool{"health-checks": true, "reconciliation": true}
	deliveryTraitTypes  = map[string]bool{"fluxcd-patches": true, "fluxcd-postbuild": true}
)

// noHandlerMessage is the "no handler" error for a Policy or Trait Kind, with a
// hint when the Kind is one of delivery. where names the element: the policy, or
// the component the trait is on, and the lowering rule that emitted it, if one
// did (emittedBy).
func noHandlerMessage(position, typ, where string, delivery map[string]bool) string {
	msg := fmt.Sprintf("no handler for %s %q (%s)", kindNoun(position), typ, where)
	if delivery[typ] {
		msg += ": it configures delivery, which launcher leaves to the consumer that delivers the application; a consumer that delivers through Flux registers its own handler"
	}
	return msg
}

// Transformer is the core OAM runtime. Handlers are registered at startup;
// Transform/TransformWithPolicy (added in go-kure/launcher#53) execute the pipeline.
// Internal storage uses maps keyed by typeName for O(1) dispatch.
//
// Handlers registered via RegisterTrait are treated as custom for
// CapabilityDefinition purposes. Use RegisterBuiltinTrait for launcher's own
// built-in handlers; built-in types are never checked against CapabilityDefinition files.
type Transformer struct {
	componentHandlers map[string]ComponentHandler
	traitHandlers     map[string]TraitHandler
	policyHandlers    map[string]PolicyHandler
	builtinTraitTypes map[string]bool
	// builtinComponentRuleTypes holds the types of launcher's own component-position
	// lowering rules (RegisterBuiltinComponentLowering). The traits such a rule writes
	// are launcher's opinions, so the capability check does not judge them.
	builtinComponentRuleTypes map[string]bool
	capabilityDefs            map[string]*CapabilityDefinition
	strictCapabilities        bool
	warnHandler               func(string)

	// Lowering rule registries (lowering.go). Kept separate from the dispatchable
	// handler maps above: a lowerable type must never also be dispatchable (see
	// RegisterComponentLowering et al.), so the two must not collide silently by
	// sharing one map.
	docLoweringRules       map[string]DocumentLoweringRule
	componentLoweringRules map[string]ComponentLoweringRule
	traitLoweringRules     map[string]TraitLoweringRule
	policyLoweringRules    map[string]PolicyLoweringRule
	// rawDocLoweringRules is the raw-document entry point's own registry
	// (lowering_raw.go). Deliberately a second map rather than an entry in
	// docLoweringRules: the two rule flavours have different LowerDocument
	// signatures, are reachable from different entry points, and a kind may be
	// claimed by at most one of them. Keyed on the (apiVersion, kind) pair a rule
	// claims — see RawDocumentAPIVersioner (lowering.go) — because a raw-entered
	// document may be authored under a consumer's own API group, which the
	// in-transform path (single-group by construction) never sees.
	rawDocLoweringRules map[rawDocRuleKey]RawDocumentLoweringRule

	// Type identities (typeid_transformer.go), one index per position. nil until
	// the position's types are declared; every handler and rule stays keyed by
	// its plain type name above.
	componentTypes, traitTypes, policyTypes *typeIndex

	// authoredComponentTypes is the types registered with RegisterAuthoredComponent.
	authoredComponentTypes map[string]bool

	// scopeTrusted is the Component Kinds whose handler's declared kind scope the
	// object kind check counts whatever the policy says (MarkScopeTrusted).
	scopeTrusted map[string]bool
}

// NewTransformer creates a Transformer pre-loaded with component and trait handlers.
// Inputs are maps keyed by typeName — the same key used by Register* and find* methods.
// Each entry is routed through RegisterComponent/RegisterTrait so the startup assertion
// (design-capability-schema.md §2.5) applies to pre-loaded handlers too.
// Panics if any trait handler implements CapabilityAware but not ValidateAndApplyDefaults.
// Nil maps are treated as empty.
// Handlers registered through this constructor are treated as custom for
// CapabilityDefinition purposes; use RegisterBuiltinTrait for launcher built-ins.
func NewTransformer(componentHandlers map[string]ComponentHandler, traitHandlers map[string]TraitHandler) *Transformer {
	t := &Transformer{
		componentHandlers:         make(map[string]ComponentHandler),
		traitHandlers:             make(map[string]TraitHandler),
		policyHandlers:            make(map[string]PolicyHandler),
		builtinTraitTypes:         make(map[string]bool),
		builtinComponentRuleTypes: make(map[string]bool),
		docLoweringRules:          make(map[string]DocumentLoweringRule),
		componentLoweringRules:    make(map[string]ComponentLoweringRule),
		traitLoweringRules:        make(map[string]TraitLoweringRule),
		policyLoweringRules:       make(map[string]PolicyLoweringRule),
		rawDocLoweringRules:       make(map[rawDocRuleKey]RawDocumentLoweringRule),
	}
	for typeName, h := range componentHandlers {
		t.RegisterComponent(typeName, h)
	}
	for typeName, h := range traitHandlers {
		t.RegisterTrait(typeName, h)
	}
	return t
}

// RegisterComponent registers a component handler under the given type name.
// Panics if typeName is already registered, if a declared type already claims it as its short
// name, or if h.CanHandle(typeName) returns false.
func (t *Transformer) RegisterComponent(typeName string, h ComponentHandler) {
	if _, exists := t.componentHandlers[typeName]; exists {
		panic("oam: component handler already registered for Component Kind " + typeName)
	}
	t.refuseClaimedComponentName(typeName)
	if _, exists := t.componentLoweringRules[typeName]; exists {
		panic("oam: Component Kind " + typeName + " is already registered via RegisterComponentLowering; a lowerable Kind must not also be a dispatchable component handler")
	}
	if !h.CanHandle(typeName) {
		panic("oam: component handler does not claim Component Kind " + typeName)
	}
	t.componentHandlers[typeName] = h
}

// MarkScopeTrusted makes the object kind check count the kind scope the handler
// registered under typeName declares (KindScopeDeclarer), whatever the policy's
// TrustedScopePolicy names. The caller vouches for the declaration: shipped.Load
// marks what launcher ships, and a definition a package author supplies is left
// unmarked, so that only a policy that names its kind relaxes the check
// (go-kure/launcher#1758). Panics if no component handler is registered under
// typeName.
func (t *Transformer) MarkScopeTrusted(typeName string) {
	if _, exists := t.componentHandlers[typeName]; !exists {
		panic("oam: no component handler registered for Component Kind " + typeName + " to mark its scope trusted")
	}
	if t.scopeTrusted == nil {
		t.scopeTrusted = make(map[string]bool)
	}
	t.scopeTrusted[typeName] = true
}

// RegisterAuthoredComponent is RegisterComponent for a Component Kind of the caller's
// own that a document may name: ParseWithExtraTypes, given this transformer's
// LowerableTypes, accepts it (go-kure/launcher#1703). RegisterComponent alone does
// not, so that a handler such as role-deployment, which only a lowering rule's output
// may name, does not become authorable by being registered.
func (t *Transformer) RegisterAuthoredComponent(typeName string, h ComponentHandler) {
	t.RegisterComponent(typeName, h)
	if t.authoredComponentTypes == nil {
		t.authoredComponentTypes = make(map[string]bool)
	}
	t.authoredComponentTypes[typeName] = true
}

// RegisterTrait registers a trait handler under the given type name.
// Panics if typeName is already registered, if h.CanHandle(typeName) returns false,
// or if h implements CapabilityAware but not ValidateAndApplyDefaults.
// See design-capability-schema.md §2.5.
func (t *Transformer) RegisterTrait(typeName string, h TraitHandler) {
	if _, exists := t.traitHandlers[typeName]; exists {
		panic("oam: trait handler already registered for Trait Kind " + typeName)
	}
	if _, exists := t.traitLoweringRules[typeName]; exists {
		panic("oam: Trait Kind " + typeName + " is already registered via RegisterTraitLowering; a lowerable Kind must not also be a dispatchable trait handler")
	}
	if !h.CanHandle(typeName) {
		panic("oam: trait handler does not claim Trait Kind " + typeName)
	}
	if _, ok := h.(CapabilityAware); ok {
		if _, ok := h.(ValidateAndApplyDefaults); !ok {
			panic("oam: trait handler for Trait Kind " + typeName + " implements CapabilityAware but not ValidateAndApplyDefaults")
		}
	}
	t.traitHandlers[typeName] = h
}

// HandlerSchemaSet is the set of property schemas declared by registered handlers,
// keyed by handler type name. Component, trait and policy schemas are kept
// separate so types that share a name across registries do not collide, and so
// consumers (the downstream runtime's validator) know which registry a schema
// came from.
type HandlerSchemaSet struct {
	Components map[string]map[string]PropertySchema
	Traits     map[string]map[string]PropertySchema
	Policies   map[string]map[string]PropertySchema
	// Exclusive holds the top-level exclusive groups of the handlers and rules above
	// that also implement ExclusivePropertiesProvider, by the same position and type
	// name (a nested object's groups are its PropertySchema.Exclusive). It is nil when
	// none declares a group, so a set without one marshals exactly as it did before
	// the field existed (go-kure/launcher#790).
	Exclusive *HandlerExclusiveSet `json:",omitempty" yaml:",omitempty"`
	// AtLeastOne holds the top-level at-least-one groups of the handlers and rules
	// above that also implement AtLeastOnePropertiesProvider, keyed as Exclusive is.
	// It is nil when none declares a group, so a set without one marshals exactly as
	// it did before the field existed (go-kure/launcher#1770).
	AtLeastOne *HandlerAtLeastOneSet `json:",omitempty" yaml:",omitempty"`
}

// HandlerAtLeastOneSet is HandlerSchemaSet.AtLeastOne: top-level at-least-one groups
// by position and type name. A position no type declares a group in is nil.
type HandlerAtLeastOneSet struct {
	Components map[string][]AtLeastOneGroup `json:",omitempty" yaml:",omitempty"`
	Traits     map[string][]AtLeastOneGroup `json:",omitempty" yaml:",omitempty"`
	Policies   map[string][]AtLeastOneGroup `json:",omitempty" yaml:",omitempty"`
}

// addAtLeastOne is addExclusive for handler's top-level at-least-one groups.
func (set *HandlerSchemaSet) addAtLeastOne(position func(*HandlerAtLeastOneSet) *map[string][]AtLeastOneGroup, name string, handler any) {
	groups := atLeastOneProperties(handler)
	if len(groups) == 0 {
		return
	}
	if set.AtLeastOne == nil {
		set.AtLeastOne = &HandlerAtLeastOneSet{}
	}
	m := position(set.AtLeastOne)
	if *m == nil {
		*m = make(map[string][]AtLeastOneGroup)
	}
	(*m)[name] = groups
}

func atLeastOneComponents(a *HandlerAtLeastOneSet) *map[string][]AtLeastOneGroup {
	return &a.Components
}
func atLeastOneTraits(a *HandlerAtLeastOneSet) *map[string][]AtLeastOneGroup   { return &a.Traits }
func atLeastOnePolicies(a *HandlerAtLeastOneSet) *map[string][]AtLeastOneGroup { return &a.Policies }

// HandlerExclusiveSet is HandlerSchemaSet.Exclusive: top-level exclusive groups by
// position and type name. A position no type declares a group in is nil.
type HandlerExclusiveSet struct {
	Components map[string][]ExclusiveGroup `json:",omitempty" yaml:",omitempty"`
	Traits     map[string][]ExclusiveGroup `json:",omitempty" yaml:",omitempty"`
	Policies   map[string][]ExclusiveGroup `json:",omitempty" yaml:",omitempty"`
}

// addExclusive records handler's top-level groups, if it declares any, under name in
// the position position selects, creating set.Exclusive and that map on first use.
func (set *HandlerSchemaSet) addExclusive(position func(*HandlerExclusiveSet) *map[string][]ExclusiveGroup, name string, handler any) {
	groups := exclusiveProperties(handler)
	if len(groups) == 0 {
		return
	}
	if set.Exclusive == nil {
		set.Exclusive = &HandlerExclusiveSet{}
	}
	m := position(set.Exclusive)
	if *m == nil {
		*m = make(map[string][]ExclusiveGroup)
	}
	(*m)[name] = groups
}

func exclusiveComponents(e *HandlerExclusiveSet) *map[string][]ExclusiveGroup { return &e.Components }
func exclusiveTraits(e *HandlerExclusiveSet) *map[string][]ExclusiveGroup     { return &e.Traits }
func exclusivePolicies(e *HandlerExclusiveSet) *map[string][]ExclusiveGroup   { return &e.Policies }

// HandlerSchemas returns the property schemas of every registered component,
// trait and policy handler, and every component, trait and policy lowering rule,
// that implements PropertySchemaProvider, with the top-level exclusive and
// at-least-one groups of those that also implement ExclusivePropertiesProvider or
// AtLeastOnePropertiesProvider. Handlers and rules that do not implement
// PropertySchemaProvider are omitted. The three schema maps are always non-nil.
func (t *Transformer) HandlerSchemas() HandlerSchemaSet {
	set := HandlerSchemaSet{
		Components: make(map[string]map[string]PropertySchema),
		Traits:     make(map[string]map[string]PropertySchema),
		Policies:   make(map[string]map[string]PropertySchema),
	}
	// A kind component's schema is published with `objectName`, `labels` and
	// `annotations`, which the engine reads off it (ComponentObjectProvider).
	for name, h := range t.componentHandlers {
		if p, ok := h.(PropertySchemaProvider); ok {
			set.Components[name] = withObjectProperties(h, p.PropertySchema())
			set.addExclusive(exclusiveComponents, name, h)
			set.addAtLeastOne(atLeastOneComponents, name, h)
		}
	}
	for name, h := range t.traitHandlers {
		if p, ok := h.(PropertySchemaProvider); ok {
			set.Traits[name] = p.PropertySchema()
			set.addExclusive(exclusiveTraits, name, h)
			set.addAtLeastOne(atLeastOneTraits, name, h)
		}
	}
	// A Trait Kind reachable only through a TraitLoweringRule (e.g. "expose", which
	// RegisterTraitLowering claims instead of RegisterBuiltinTrait) must still publish
	// its schema here — HandlerSchemas is the one place a caller discovers property
	// schemas, regardless of which position registry actually claims the Kind.
	for name, r := range t.traitLoweringRules {
		if p, ok := r.(PropertySchemaProvider); ok {
			set.Traits[name] = p.PropertySchema()
			set.addExclusive(exclusiveTraits, name, r)
			set.addAtLeastOne(atLeastOneTraits, name, r)
		}
	}
	// Mirror the trait-lowering-rule loop above for component-lowering rules: a
	// Component Kind reachable only through a ComponentLoweringRule must still
	// publish its schema here, for the identical reason — HandlerSchemas is the one
	// place a caller discovers property schemas, regardless of which position
	// registry actually claims the Kind. Omitting this left a downstream validator
	// unable to check a Composite Component's user-facing properties before its
	// lowering rule runs.
	for name, r := range t.componentLoweringRules {
		if p, ok := r.(PropertySchemaProvider); ok {
			set.Components[name] = p.PropertySchema()
			set.addExclusive(exclusiveComponents, name, r)
			set.addAtLeastOne(atLeastOneComponents, name, r)
		}
	}
	// Policies publish from both of their registries for the same reason:
	// ValidateAuthoredProperties checks an authored policy against a handler's
	// schema or, failing that, a policy lowering rule's, so a caller that
	// validates or documents policies must be able to discover either.
	for name, h := range t.policyHandlers {
		if p, ok := h.(PropertySchemaProvider); ok {
			set.Policies[name] = p.PropertySchema()
			set.addExclusive(exclusivePolicies, name, h)
			set.addAtLeastOne(atLeastOnePolicies, name, h)
		}
	}
	for name, r := range t.policyLoweringRules {
		if p, ok := r.(PropertySchemaProvider); ok {
			set.Policies[name] = p.PropertySchema()
			set.addExclusive(exclusivePolicies, name, r)
			set.addAtLeastOne(atLeastOnePolicies, name, r)
		}
	}
	return set
}

// HandlerContractSet is the set of ContractMetadata declared by registered
// component/trait/policy handlers and component/trait/policy lowering rules, keyed
// by type name. Mirrors HandlerSchemaSet's Components/Traits/Policies split for the
// identical reason: two positions that share a type name must not collide, and a
// consumer needs to know which registry a contract came from.
type HandlerContractSet struct {
	Components map[string]ContractMetadata
	Traits     map[string]ContractMetadata
	Policies   map[string]ContractMetadata
}

// HandlerContracts returns the ContractMetadata of every registered component,
// trait and policy handler, and every component/trait/policy lowering rule, that
// implements ContractDescriber. Entries that do not implement it are omitted. The maps are
// always non-nil. Covers the six registries HandlerSchemas covers, for the same
// reason: a type reachable only through a lowering rule (e.g. "expose", claimed via
// RegisterTraitLowering rather than RegisterBuiltinTrait) must still publish its
// contract metadata here — otherwise a caller discovering contracts would see a gap
// for exactly the types HandlerSchemas already had to stop omitting (see that
// method's comments above).
func (t *Transformer) HandlerContracts() HandlerContractSet {
	set := HandlerContractSet{
		Components: make(map[string]ContractMetadata),
		Traits:     make(map[string]ContractMetadata),
		Policies:   make(map[string]ContractMetadata),
	}
	for name, h := range t.policyHandlers {
		if p, ok := h.(ContractDescriber); ok {
			set.Policies[name] = p.ContractMetadata()
		}
	}
	for name, r := range t.policyLoweringRules {
		if p, ok := r.(ContractDescriber); ok {
			set.Policies[name] = p.ContractMetadata()
		}
	}
	for name, h := range t.componentHandlers {
		if p, ok := h.(ContractDescriber); ok {
			set.Components[name] = p.ContractMetadata()
		}
	}
	for name, h := range t.traitHandlers {
		if p, ok := h.(ContractDescriber); ok {
			set.Traits[name] = p.ContractMetadata()
		}
	}
	for name, r := range t.traitLoweringRules {
		if p, ok := r.(ContractDescriber); ok {
			set.Traits[name] = p.ContractMetadata()
		}
	}
	for name, r := range t.componentLoweringRules {
		if p, ok := r.(ContractDescriber); ok {
			set.Components[name] = p.ContractMetadata()
		}
	}
	return set
}

// RegisterPolicy registers a policy handler under the given type name.
// Panics if typeName is already registered or if h.CanHandle(typeName) returns false.
func (t *Transformer) RegisterPolicy(typeName string, h PolicyHandler) {
	if _, exists := t.policyHandlers[typeName]; exists {
		panic("oam: policy handler already registered for Policy Kind " + typeName)
	}
	if _, exists := t.policyLoweringRules[typeName]; exists {
		panic("oam: Policy Kind " + typeName + " is already registered via RegisterPolicyLowering; a lowerable Kind must not also be a dispatchable policy handler")
	}
	if !h.CanHandle(typeName) {
		panic("oam: policy handler does not claim Policy Kind " + typeName)
	}
	t.policyHandlers[typeName] = h
}

// RegisterBuiltinTrait is like RegisterTrait but marks the type as built-in.
// Built-in types are never checked against CapabilityDefinition files.
func (t *Transformer) RegisterBuiltinTrait(typeName string, h TraitHandler) {
	t.RegisterTrait(typeName, h)
	t.builtinTraitTypes[typeName] = true
}

// SetCapabilityDefs replaces the set of loaded CapabilityDefinition schemas.
// Typically populated from LoadCapabilityDefinitions before calling EvaluateProfile.
func (t *Transformer) SetCapabilityDefs(defs map[string]*CapabilityDefinition) {
	t.capabilityDefs = defs
}

// SetStrictCapabilities controls whether a missing CapabilityDefinition for a custom
// trait is a hard error (true) or a warning (false, default).
func (t *Transformer) SetStrictCapabilities(strict bool) {
	t.strictCapabilities = strict
}

// SetWarningHandler sets the callback invoked when a non-fatal warning is emitted: a
// capability warning, or an authored component or trait whose type is deprecated
// (ContractMetadata.Deprecated). If nil, warnings are silently dropped.
func (t *Transformer) SetWarningHandler(h func(string)) {
	t.warnHandler = h
}

// EvaluateProfile validates and applies defaults to all capability renderings in
// the ClusterProfile. A rendering is checked by whichever of these applies to the
// type of its key:
//
//   - a registered trait handler or trait lowering rule that implements
//     ValidateAndApplyDefaults: the rendering map is passed through its VAD method;
//   - a CapabilityDefinition for a type that is not built in: its schema is applied
//     first, so that VAD of a handler or rule sees the schema's defaults, and alone
//     for a type that has a definition and neither a handler nor a rule (a
//     definition-only type), whose rendering is refused when it breaks the schema.
//
// A rendering of a type with none of these passes through unchecked;
// CapabilityValidated reports which types are checked. Returns a new ClusterProfile
// with updated renderings, or a TransformError wrapping the first validation
// failure.
//
// Capability keys follow the "<type>" or "<type>.<scope>" convention. EvaluateProfile
// must be called before Transform so that malformed profile renderings are caught at
// load time rather than silently propagated into the pipeline.
func (t *Transformer) EvaluateProfile(profile *ClusterProfile) (*ClusterProfile, error) {
	return t.evaluateProfile(profile, false)
}

// evaluateProfile is EvaluateProfile; with stamp set, each returned binding also
// carries the per-leaf origin EvaluateProfileWithProvenance documents. A leaf-to-value
// snapshot is taken before each defaulting step, because a handler rewrites the
// rendering it is handed in place; none is taken with stamp unset.
func (t *Transformer) evaluateProfile(profile *ClusterProfile, stamp bool) (*ClusterProfile, error) {
	if profile == nil {
		return nil, nil
	}
	// Refused here with the text Transform refuses it with, so that a profile
	// does not evaluate and then fail every transform.
	if err := checkNoClassCapability(profile.Spec.Capabilities, t.isOwnTraitBinding); err != nil {
		return nil, err
	}
	if len(profile.Spec.Capabilities) == 0 {
		return profile, nil
	}
	evaluated := make(map[string]CapabilityBinding, len(profile.Spec.Capabilities))
	for key, binding := range profile.Spec.Capabilities {
		typeName, _, _ := strings.Cut(key, ".")
		var steps defaultSteps
		if stamp {
			steps.profile = indexOf(binding.Rendering)
			steps.schema = steps.profile
		}
		vad, def := t.capabilityValidators(typeName)
		rendering := binding.Rendering
		// The definition schema goes first, so that VAD sees the schema's defaults.
		if def != nil {
			var err error
			rendering, err = applyDefinitionSchema(rendering, def)
			if err != nil {
				return nil, withCapability(key, &TransformError{
					Message: fmt.Sprintf("capability %q definition schema", key),
					Cause:   err,
				})
			}
			if stamp {
				steps.schema = indexOf(rendering)
			}
		}
		if vad != nil {
			var err error
			rendering, err = vad.ValidateAndApplyDefaults(rendering)
			if err != nil {
				return nil, withCapability(key, &TransformError{Message: fmt.Sprintf("capability %q", key), Cause: err})
			}
		}
		evaluated[key] = steps.binding(rendering, stamp)
	}
	result := *profile
	result.Spec = profile.Spec           // copy all fields (future-proof: new fields survive automatically)
	result.Spec.Capabilities = evaluated // overwrite only the evaluated capabilities
	return &result, nil
}

// capabilityValidators resolves how EvaluateProfile checks a rendering of capability
// type typeName, and is the only place that decides it; CapabilityValidated reads the
// same answer.
//
// vad is the ValidateAndApplyDefaults of the trait handler registered for the type, or
// else of the trait lowering rule (a rule never reaches applyTraits, so EvaluateProfile
// is the only place its VAD runs). It is nil when neither is registered or the one
// registered does not implement it.
//
// def is the CapabilityDefinition a caller loaded for the type, nil when there is none.
// A built-in type never gets one, whichever registry claims it, handler or lowering rule
// (t.builtinTraitTypes gates both identically): a definition that shares a built-in
// type's name is not applied to that type's rendering.
//
// With both nil, EvaluateProfile passes the rendering through unchecked.
func (t *Transformer) capabilityValidators(typeName string) (vad ValidateAndApplyDefaults, def *CapabilityDefinition) {
	if h, ok := t.traitHandlers[typeName]; ok {
		vad, _ = h.(ValidateAndApplyDefaults)
	} else if rule, ok := t.traitLoweringRules[typeName]; ok {
		vad, _ = rule.(ValidateAndApplyDefaults)
	}
	if !t.builtinTraitTypes[typeName] {
		def = t.capabilityDefs[typeName]
	}
	return vad, def
}

// ComponentEndpoints returns the endpoints declared for comp.Type by its
// ComponentLoweringRule, or by its handler when no rule claims the type, or (nil, nil)
// if comp is nil, neither is registered, or the one registered is not an
// EndpointProvider. It returns an error if a registered provider yields a malformed endpoint
// (fail-fast: a broken handler surfaces early, not as a silent connectivity outage). Consumed
// by a downstream platform to learn endpoint selectors when building its dependency graph.
//
// It consults no TransformContext.Naming hook: an endpoint whose selector carries a
// generated name (the pooler endpoint of a postgresql component) carries the author's
// name or the default. A consumer that sets Naming calls ComponentEndpointsNamed.
func (t *Transformer) ComponentEndpoints(comp *Component) ([]netpol.Endpoint, error) {
	return t.componentEndpoints(comp, "", nil, nil, false, "", queryScope(comp, ""))
}

// ComponentEndpointsNamed is ComponentEndpoints for a consumer that sets
// TransformContext.Naming: an endpoint whose selector carries a generated name carries
// the name the transform gives the object, the author's, else the one naming returns,
// else the default. naming is asked the NameRequest the transform asks for that name,
// and an answer that is no valid name for its role is refused here with the transform's
// message.
//
// An endpoint answered here, or by ComponentEndpoints, is not the build's verdict on
// the document. Both are given one component and hold to one rule: an endpoint entry
// answers only for a component its type's own parse accepts, and refuses another in the
// parse's words. Four things it does not see: neither runs the schema check
// (ValidateAuthoredProperties); neither sees what the transform refuses of the
// component after its type's own parse where the entry does not run that step (what
// webservice's lowering refuses, what a kind postgresql lowers into refuses of a
// member); neither is given the policy or what generation refuses after it; and
// neither sees what only the document shows: a name that is already another component
// of the document, a name another component generates in the same run, or two objects
// that collide. The package README states the rule and the four limits ("Name roles
// and the Naming hook").
//
// application is the name of the document comp is authored in, as the transform puts
// it in that request (NameRequest.Application): the document's metadata.name, or,
// where a DocumentLoweringRule renames the document, the name it has after lowering.
// A nil naming asks no hook.
//
// An endpoint selector picks pods by Component.SelectorLabels: application names
// the application label, and a consumer that sets TransformContext.Domain passes
// comp.WithDomain with it. Without an application, as through
// ComponentEndpoints, the selector names the component alone and matches that
// component in every application.
func (t *Transformer) ComponentEndpointsNamed(application string, comp *Component, naming func(NameRequest) (string, bool)) ([]netpol.Endpoint, error) {
	return t.componentEndpoints(comp, application, naming, nil, false, "", queryScope(comp, application))
}

// ComponentEndpointsWithin is ComponentEndpointsNamed for a rule that asks about a component it
// emits while it renders them, under the application of lctx, as ComponentOutputsWithin is for
// outputs (go-kure/launcher#1829). The query shares the run of lctx (LoweringContext.RunState),
// so what a rule keeps for the whole build, such as the limits of a model render, counts what
// the query spends too, and a chain of rules that each ask about the next cannot spend more than
// one build may. It claims nothing, as the other queries do.
func (t *Transformer) ComponentEndpointsWithin(lctx LoweringContext, comp *Component, naming func(NameRequest) (string, bool)) ([]netpol.Endpoint, error) {
	return t.componentEndpoints(comp, lctx.Application(), naming, lctx.Namer, true, lctx.sourceLevel, withinScope(lctx))
}

// queryScope is the selector scope of a query about comp under the application
// named application: the one comp carries, with that application where one is
// named.
func queryScope(comp *Component, application string) selectorScope {
	var scope selectorScope
	if comp != nil {
		scope = comp.selectors
	}
	if application != "" {
		scope.application = application
	}
	return scope
}

// withinScope is the selector scope of a query a rule makes about a component it
// emits: what that component emits selects the pods of the component lctx lowers.
func withinScope(lctx LoweringContext) selectorScope {
	scope := lctx.selectors
	scope.application = lctx.Application()
	// A query within a query already holds the authored component.
	if scope.component == "" && lctx.Component != nil {
		scope.component = authoredComponent(*lctx.Component)
	}
	return scope
}

// componentEndpoints answers for comp. parent, when it is not nil, is the allocator of the run the
// query belongs to: the allocator of the query shares its run state. emitted says comp is one a
// rule emits (queryProvider); sourceLevel is the source reference level of that run, empty for
// the default.
func (t *Transformer) componentEndpoints(comp *Component, application string, naming func(NameRequest) (string, bool), parent *NameAllocator, emitted bool, sourceLevel ImageReferenceLevel, scope selectorScope) ([]netpol.Endpoint, error) {
	provider, comp, ok, err := t.queryProvider(comp, application, naming, emitted, declaresEndpoints)
	if err != nil || !ok {
		return nil, err
	}
	// Endpoints read ports and names, never the image: the image is held to its
	// level where it is emitted (go-kure/launcher#1644), so this asks at the
	// loosest, on a copy (the caller's component may be its own). An outputs query
	// takes the level of its own context instead (componentOutputs).
	query := comp.WithImageLevel(ImageLevelAny)
	query.selectors = scope
	comp = &query
	var eps []netpol.Endpoint
	if named, ok := provider.(NamedEndpointProvider); ok {
		// A fresh allocator per call: what a name is resolved to is asked here,
		// nothing is claimed.
		namer := NewNameAllocator()
		namer.hook = naming
		if parent != nil {
			if parent.runState == nil {
				parent.runState = map[any]any{}
			}
			namer.runState = parent.runState
			namer.modelBuildTimeout = parent.modelBuildTimeout
		}
		eps, err = named.EndpointsNamed(comp, LoweringContext{Component: comp, Namer: namer, application: application, imageLevel: ImageLevelAny, sourceLevel: sourceLevel, selectors: scope})
	} else if ep, ok := provider.(EndpointProvider); ok {
		eps, err = ep.Endpoints(comp)
	} else {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for i, e := range eps {
		// The all-ports form is platform-supplied only (go-kure/launcher#1851): it reaches
		// synthesis through IngressPeers and EgressPeers, never from a provider.
		if e.AllPorts {
			return nil, errors.Errorf("component %q endpoint[%d]: AllPorts is platform-supplied; a provider declares ports", comp.Name, i)
		}
		if err := validateEndpoint(e); err != nil {
			return nil, errors.Wrapf(err, "component %q endpoint[%d]", comp.Name, i)
		}
	}
	if err := checkEndpointNames(eps); err != nil {
		return nil, errors.Wrapf(err, "component %q", comp.Name)
	}
	return eps, nil
}

// queryProvider finds what answers a query about comp: its ComponentLoweringRule,
// or its handler when no rule claims the type, and the component as that provider
// is handed it. ok is false when there is nothing to ask: comp is nil, or its type
// does not resolve. declares says whether a handler is one the query reads from;
// only then is the object's name resolved on the component, as the transform does
// before ToApplicationConfig. Nothing is claimed.
//
// emitted says comp is one a lowering rule emits: the build names the object of such a kind
// component after the component and never asks the hook for the role object (withObjectName), so
// the name resolved here does not ask either. A rule that is the provider keeps the hook whole:
// the build gives it to the rule's own lowering.
func (t *Transformer) queryProvider(comp *Component, application string, naming func(NameRequest) (string, bool), emitted bool, declares func(ComponentHandler) bool) (provider any, out *Component, ok bool, err error) {
	if comp == nil {
		return nil, nil, false, nil
	}
	// An authored identity is looked up by the plain name it is registered under,
	// and the handler is handed the component under that name, as the transform does.
	// A type that does not resolve (unknown, ambiguous, or an identity that names
	// nothing) has no provider: Transform refuses it, so nothing answers for it here.
	key, resolves := t.componentKey(comp.Type)
	if !resolves {
		return nil, nil, false, nil
	}
	if key != comp.Type {
		resolved := *comp
		resolved.Type = key
		comp = &resolved
	}
	// A rule reads the component's traits too (a model judges which of them are
	// object-wide), so their types are written as the transform writes them.
	comp = t.traitsByKey(comp)
	// A type is a rule or a handler, never both (RegisterComponent,
	// RegisterComponentLowering), so this is never a choice.
	handler := t.findComponentHandler(comp.Type)
	provider = handler
	if rule, isRule := t.componentLoweringRules[comp.Type]; isRule {
		provider = rule
	} else if declares(handler) {
		// As the transform does before ToApplicationConfig: a kind component's
		// object name is what its handler is given (Component.ObjectName). Nothing
		// is claimed. A handler that declares nothing is not asked for a name: the
		// answer is (nil, nil) whatever its component holds.
		objectHook := naming
		if emitted {
			objectHook = emittedMemberNaming(naming)
		}
		named := *comp
		var nameErr error
		// A member whose rule resolved its object's name (ResolveMemberName) keeps it: the
		// build keeps it too, so resolving the default again would overwrite it.
		if !emitted || comp.objectName == "" {
			named, nameErr = withObjectName(*comp, handler, "", "", &nameResolver{hook: objectHook, application: application})
			if nameErr != nil {
				return nil, nil, false, errors.Wrapf(nameErr, "component %q", comp.Name)
			}
		} else if _, has := named.Properties[ObjectNameProperty]; has {
			// The handler never sees the property, as withObjectName leaves it.
			named.Properties = maps.Clone(named.Properties)
			delete(named.Properties, ObjectNameProperty)
		}
		// Its `labels` and `annotations` are read off it too, so the handler is
		// handed the properties it is handed in the transform. No application
		// is named here to hold the labels to.
		named, nameErr = withObjectMetadata(named, handler, selectorScope{})
		if nameErr != nil {
			return nil, nil, false, errors.Wrapf(nameErr, "component %q", comp.Name)
		}
		comp = &named
	}
	return provider, comp, true, nil
}

// declaresEndpoints reports whether handler is one componentEndpoints reads
// endpoints from. A nil handler is not.
func declaresEndpoints(handler ComponentHandler) bool {
	switch handler.(type) {
	case NamedEndpointProvider, EndpointProvider:
		return true
	}
	return false
}

func (t *Transformer) findComponentHandler(componentType string) ComponentHandler {
	return t.componentHandlers[componentType]
}

func (t *Transformer) findTraitHandler(traitType string) TraitHandler {
	return t.traitHandlers[traitType]
}

func (t *Transformer) findPolicyHandler(policyType string) PolicyHandler {
	return t.policyHandlers[policyType]
}

// --- Pipeline entry points ---

// componentEntry holds a component with its corresponding stack application and tier.
type componentEntry struct {
	index     int
	component Component
	app       *stack.Application
	tier      Tier
	// members is set only on a collapsed sibling group (collapseSiblingGroups):
	// the group's own entries, in emission order. index and component are then
	// the first member's, and app is the group's one application.
	members []componentEntry
	// sensitive is the config the component's handler returned, when it is a
	// SensitiveRenderer; nil otherwise. On a collapsed sibling group it is the
	// group's config, which asks its members (go-kure/launcher#2034).
	sensitive SensitiveRenderer
	// pods is what the component's handler config runs (podStateOf).
	pods podState
	// config is that config, before any wrapper, which a peer by component reads.
	config stack.ApplicationConfig
}

// Transform converts an OAM Application to a kure Cluster.
//
// It refuses two names it resolved under a name role (NameRoles) that name one
// object or one bundle (go-kure/launcher#787). It does not compare the other
// objects two applications of the document generate, two traits of one
// component included (go-kure/launcher#757): a caller runs GenerateApplications
// and CheckInDocumentCollisions on the result.
//
// The properties of the application's components belong to the caller. The
// caller must not change memory it handed over, a pointee inside the properties
// included, until it has used the result: the objects generated from the
// returned cluster.
func (t *Transformer) Transform(app *Application, ctx TransformContext) (*stack.Cluster, error) {
	cluster, _, err := t.TransformWithPolicy(app, ctx)
	return cluster, err
}

// TransformWithPolicy converts an OAM Application to a kure Cluster and
// returns the accumulated PolicyResult. ctx.Policy is normalized to NoopPolicy
// if nil so that all pipeline stages always receive a non-nil EnvironmentPolicy value.
// What the caller hands over, and may not change until it has used the result,
// is as for Transform.
func (t *Transformer) TransformWithPolicy(app *Application, ctx TransformContext) (*stack.Cluster, *PolicyResult, error) {
	return t.transform(app, ctx, nil)
}

// transformHook observes a transform at the point its NetworkPolicy synthesis
// would start: the cluster is built and its sibling groups checked, every trait
// has run, and no decorator has yet hidden the interfaces a trait
// sub-application's config offers. observe is handed the component entries and
// the applications each trait ran on (traitSubApps), which the transform
// created for this call, not the caller's copy. It is not handed the context or
// the component map: passing either to a function value makes it escape, and
// the plain path (a nil hook) would then allocate more. With stop set the
// transform returns at the hook, so nothing after it runs or is seen.
type transformHook struct {
	observe func(cluster *stack.Cluster, entries []componentEntry, subApps []traitSubApps) error
	stop    bool
}

// transform is the body of TransformWithPolicy. A nil hook is that method,
// unchanged; a hook observes the transform where transformHook says.
func (t *Transformer) transform(app *Application, ctx TransformContext, hook *transformHook) (*stack.Cluster, *PolicyResult, error) {
	// A lowering rule whose declared targets are not registered is refused here,
	// whether or not this document uses it (Seal).
	if err := t.Seal(); err != nil {
		return nil, nil, err
	}
	// An authored type that is a declared identity (DeclareComponentTypes) becomes
	// the plain name its handler is registered under, once, before anything
	// dispatches on it. app is the caller's: resolveTypes copies what it rewrites.
	resolved, resolveErr := t.resolveTypes(app)
	if resolveErr != nil {
		return nil, nil, typeValidationError(resolveErr)
	}
	app = resolved
	if ctx.Policy == nil {
		ctx.Policy = &NoopPolicy{}
	}
	ctx.imageLevel = ImageReferenceLevelOf(ctx.Policy)
	ctx.sourceLevel = SourceReferenceLevelOf(ctx.Policy)
	ctx.consumedCapabilities = make(map[string]struct{})
	// One allocation for the lists. The needs list allocates its own backing
	// only when a TraitPlatformNeeds handler answers with a need, and the
	// secrets list only when a trait adds one.
	collected := &struct {
		classes []ClassResolution
		needs   []PlatformNeed
		secrets []RequiredSecret
	}{classes: []ClassResolution{}}
	ctx.classResolutions, ctx.traitNeeds = &collected.classes, &collected.needs
	ctx.requiredSecrets = &collected.secrets
	ctx.warn = t.warnHandler
	ctx.subAppDecorations = &[]subAppDecoration{}
	ctx.traitSubApps = &[]traitSubApps{}
	if ctx.provenance != nil {
		ctx.decoratorFills = &[]decoratorFill{}
	}
	ctx.subAppOrigins = make(map[*stack.Application]subAppOrigin)
	if registeredPodCheck.Load() != nil {
		ctx.podLayers = podLayerSet{}
	}

	// Validate + normalize the platform domain once, fail-fast before building anything.
	// ctx is a value copy, so normalizing ctx.Domain here is local to this call.
	ctx.Domain = domainOrDefault(ctx.Domain)
	if errs := validation.IsDNS1123Subdomain(ctx.Domain); len(errs) > 0 {
		return nil, nil, errors.Errorf("invalid TransformContext.Domain %q: %s", ctx.Domain, strings.Join(errs, "; "))
	}
	if ctx.Domain == plainLabelDomain {
		return nil, nil, errors.Errorf("invalid TransformContext.Domain %q: the labels under it are the plain ones, which no selector launcher writes may name", ctx.Domain)
	}
	reservedKeys, err := parseReservedMetadataKeys(ctx.ReservedMetadataKeys)
	if err != nil {
		return nil, nil, err
	}
	ctx.reservedKeys = reservedKeys
	objectKinds, err := objectKindRulesOf(ctx.Policy)
	if err != nil {
		return nil, nil, err
	}
	if objectKinds != nil {
		// A shipped definition's CRD, and one of a kind the policy trusts, pins the
		// scope of the kind it describes (go-kure/launcher#1744, go-kure/launcher#1758).
		objectKinds.crdScopes = t.declaredKindScopes(objectKinds.trusted)
	}
	// The namespace override (kurel build --namespace) and the Flux namespace are stamped
	// onto metadata.namespace as given, so both must be DNS-1123 labels. The messages name
	// the value as a CLI reader knows it, not the field.
	if err := checkNamespaceLabel("namespace", ctx.Namespace); err != nil {
		return nil, nil, err
	}
	if err := checkNamespaceLabel("flux namespace", ctx.FluxNamespace); err != nil {
		return nil, nil, err
	}
	if err := ctx.checkModelBuildTimeout(); err != nil {
		return nil, nil, err
	}
	// Every binding's rendering is checked once here, used or not: both merge sites
	// copy it keeping Go types and have no way to refuse a value they cannot copy.
	if err := checkCapabilityRenderings(ctx.Capabilities); err != nil {
		return nil, nil, err
	}
	// A claim's StorageClass and a certificate's issuer come from the classes. A
	// `pvc` or `certificate` binding would be read by nothing, so it is refused
	// rather than passed over.
	if err := checkNoClassCapability(ctx.Capabilities, t.isOwnTraitBinding); err != nil {
		return nil, nil, err
	}
	// The check builds its sets before it looks at a class, so a transform with
	// no classes skips it.
	if len(ctx.Classes) > 0 {
		if err := validateClusterClasses(ctx.Classes); err != nil {
			return nil, nil, err
		}
	}

	// authoredTraitTypes is captured BEFORE t.lower() runs (F7): an EnvironmentPolicy that
	// constrains Trait Kinds (e.g. "expose must not be used") must see what the
	// human wrote, not what a lowering rule renamed it to. ExposeRule lowers an
	// authored "expose" trait into a terminal "ingress"/"httproute" trait, so
	// collecting Trait Kinds AFTER lowering would silently evaluate the EnvironmentPolicy
	// against the wrong input — a policy control deciding on synthesized detail
	// instead of the authored line it is meant to police.
	authoredTraitTypes := collectTraitTypes(app)

	// Deprecation is read from the authored document for the same reason: a
	// component a lowering rule synthesizes was not written by anyone, so it never
	// warns.
	t.warnDeprecatedTypes(app)

	// Run the lowering fixpoint (D1/D2, lowering.go) before anything else: a
	// registered TraitLoweringRule (e.g. "expose", pkg/oam/builtin/traits) must
	// settle into its terminal Trait Kind before createApplications/applyTraits
	// ever dispatch on trait.Type. With no lowering rules registered, t.lower
	// returns []*Application{app} unchanged (the same pointer) — the bit-identity
	// guarantee documented on lower() — so this is a no-op for every caller that
	// registers none.
	//
	// TransformWithPolicy's single-cluster signature cannot express a document-
	// position rule's 1->N fan-out (only a DocumentLoweringRule can produce that,
	// and none is registered anywhere on this branch); the length check below
	// exists so a future misuse fails loudly here instead of silently dropping
	// documents.
	ctx.nameClaims = NewNameAllocator()
	ctx.nameClaims.hook = ctx.Naming
	ctx.nameClaims.emit = ctx.EmitHook
	ctx.nameClaims.modelBuildTimeout = ctx.ModelBuildTimeout
	docs, err := t.lower(app, ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(docs) != 1 {
		return nil, nil, errors.Errorf(
			"lowering expanded application %q into %d documents; TransformWithPolicy's single-cluster signature cannot express this fan-out",
			app.Metadata.Name, len(docs))
	}
	app = docs[0]
	// The application's name is the value of the application label, which every
	// selector needs.
	if app.Metadata.Name == "" {
		return nil, nil, errors.New("the application has no metadata.name")
	}
	// Created after lowering: a document rule may rename the document, and
	// NameRequest.Application is the name the defaults are built from. The only
	// names resolved before this point are the ones lowering rules resolved
	// (LoweringContext.ResolveName), each with the document's name as it stood.
	ctx.names = &nameResolver{hook: ctx.Naming, application: app.Metadata.Name, claims: ctx.nameClaims}

	namespace := ctx.Namespace
	if namespace == "" {
		namespace = app.Metadata.Namespace
	}
	if namespace == "" {
		namespace = defaultNamespace
	}
	// The names lowering rules resolved are claimed first, now that the namespace
	// their objects land in is known (the Flux namespace for a Flux-scoped one,
	// when there is one): a name resolved from here on that names one of those
	// objects is refused with both named.
	if err := ctx.nameClaims.claimLowered(namespace, ctx.FluxNamespace); err != nil {
		return nil, nil, &TransformError{Message: "generated name", Cause: err}
	}

	// Before any handler runs: ApplyPolicy of a component can render or fetch.
	if ctx.PackageBuild {
		if err := t.refusePackageBuild(app, ctx.Domain); err != nil {
			return nil, nil, err
		}
	}

	// Phase 1: create applications, apply Enforceable policy, read tier annotations.
	entries, err := t.createApplications(app, namespace, ctx)
	if err != nil {
		return nil, nil, err
	}
	// The entries as emitted: grouping them makes a new list, and this one stays.
	ctx.peers = peerSource{transformer: t, entries: entries, application: app.Metadata.Name, namespace: namespace,
		domain: ctx.Domain, naming: ctx.Naming, sourceLevel: ctx.sourceLevel}
	// A same-name sibling group a lowering rule emitted becomes one entry here,
	// before anything keyed by component name runs (go-kure/launcher#280).
	entries, err = collapseSiblingGroups(entries, namespace)
	if err != nil {
		return nil, nil, err
	}

	// Phase 1.5: validate capability constraints declared by the EnvironmentPolicy. Uses
	// authoredTraitTypes (captured before t.lower() ran), not a fresh
	// collectTraitTypes(app) call here — see the comment at that capture site.
	// The traits a component-position rule wrote onto its emitted parts count as
	// well, for forbidden, allowed and required alike: the policy judges the output.
	// A list entry that names an identity-only Trait Kind short, or is ambiguous between declared
	// Trait Kinds, would match nothing: refused first.
	if err := t.checkCapabilityEntries(ctx.Policy); err != nil {
		return nil, nil, NewViolationError(app.Metadata.Name, err)
	}
	if err := t.enforceCapabilityConstraints(withEmittedTraitTypes(authoredTraitTypes, ctx.nameClaims.emittedTraitTypes), ctx.Policy); err != nil {
		return nil, nil, NewViolationError(app.Metadata.Name, err)
	}

	// Phase 2: apply OAM policies (placement overrides, dependency graph).
	policyResult, err := t.applyPolicies(app, entries)
	if err != nil {
		return nil, nil, err
	}

	// A placement replaces the tier a component's annotation gave it.
	for i, entry := range entries {
		if tier, placed := policyResult.TierOverrides[entry.component.Name]; placed {
			entries[i].tier = tier
		}
	}
	if err := checkSiblingTiers(entries, policyResult.TierOverrides); err != nil {
		return nil, nil, err
	}

	// Phase 3: order the components by what the document declares (placement,
	// dependency rules, a lowering rule's own order) and build the cluster.
	// Launcher orders nothing by itself (go-kure/launcher#783).
	order, err := orderComponents(entries, policyResult.Dependencies)
	if err != nil {
		return nil, nil, err
	}
	ctx.generatedSourceReaders = generatedSourceReaders(order)
	// Before any trait wraps a Flux object's config.
	var waiters []fluxWaiter
	var makers []componentMaker
	if ctx.GroupsWaitForFluxObjects {
		waiters = fluxWaiters(order, ctx.generatedSourceReaders)
		makers = t.componentMakers(order, namespace, ctx.FluxNamespace)
	}

	cluster, err := t.buildCluster(app, order, ctx)
	if err != nil {
		return nil, nil, err
	}
	// Traits have now wrapped what they wrap, so a sibling group's members are
	// checked as phase 4 will read them through the group's config.
	if err := checkSiblingGroups(entries); err != nil {
		return nil, nil, err
	}
	// A trait sets a delivery intent on the member it ran on; the group's one
	// application, which is what is delivered, takes it (go-kure/launcher#782).
	adoptMemberDeliveryIntents(entries)

	// Phase 4: post-build bundle decorations. None of them sets a Flux delivery
	// field of a bundle (health checks, interval, prune, wait, timeout, retry
	// interval, force, suspend, patches, post-build): those belong to the consumer
	// that delivers the application (go-kure/launcher#781).
	componentMap := make(map[string]componentEntry, len(entries))
	for _, e := range entries {
		componentMap[e.component.Name] = e
	}
	if hook != nil {
		if err := hook.observe(cluster, entries, *ctx.traitSubApps); err != nil {
			return nil, nil, err
		}
		if hook.stop {
			return cluster, policyResult, nil
		}
	}
	// Two route objects must not take one address (go-kure/launcher#2168).
	if err := checkRouteClaims(cluster, componentMap); err != nil {
		return nil, nil, err
	}
	scope := ctx.selectorScope(app.Metadata.Name)
	// A peer key that names an emitted entry of one component and the authored name of another
	// would give the peers to the wrong pods (go-kure/launcher#1829).
	peerKeys := make([]string, 0, len(ctx.EgressPeers)+len(ctx.IngressPeers))
	for k := range ctx.EgressPeers {
		peerKeys = append(peerKeys, k)
	}
	for k := range ctx.IngressPeers {
		peerKeys = append(peerKeys, k)
	}
	if err := checkPeerKeys(componentMap, peerKeys); err != nil {
		return nil, nil, err
	}
	if err := synthesizeNetworkPolicies(cluster, componentMap, scope); err != nil {
		return nil, nil, err
	}
	// Egress synthesis fails fast on a malformed non-authorable peer (ported but selector-less):
	// a producer bug should fail the build, not silently emit a namespace-wide egress allow.
	if err := synthesizeEgressNetworkPolicies(cluster, componentMap, ctx.EgressPeers, scope); err != nil {
		return nil, nil, err
	}
	synthesizeEndpointIngressNetworkPolicies(cluster, componentMap, ctx.IngressPeers)
	// After every other policy of the build is there: it reads them.
	leftOut, err := synthesizeMetricsNetworkPolicies(ctx, cluster, componentMap, scope)
	if err != nil {
		return nil, nil, err
	}
	if err := ctx.names.resolveSynthesizedPolicyNames(cluster, ctx.subAppOrigins); err != nil {
		return nil, nil, err
	}
	// Once the names are final, the ones PolicyResult reports.
	t.reportMetricsOmissions(leftOut, policyResult)
	t.omitUnenforcedPolicies(ctx, cluster, componentMap, policyResult)
	postProcessFluxNamespace(cluster, *ctx.traitSubApps, ctx.FluxNamespace)
	// Where the trait objects landed, before a decorator hides what the check
	// reads on them.
	if ctx.GroupsWaitForFluxObjects {
		if err := checkFluxObjectMakerOrder(order, waiters, *ctx.traitSubApps, makers, ctx.FluxNamespace); err != nil {
			return nil, nil, err
		}
	}
	// Last: a decorator hides the interfaces the steps above read on a trait
	// sub-application (the NetworkPolicy synthesis collectors among them).
	if err := decorateSubApplications(*ctx.subAppDecorations); err != nil {
		return nil, nil, err
	}
	// What a decorating trait filled, read once no trait is left to change it.
	// Before markComponentOwnership, which wraps each application's config.
	recordDecoratorFills(ctx.decoratorFills)
	// Every bundle again, now that no step adds or renames an application: the
	// synthesized NetworkPolicies' sub-applications, and a bundle a trait added
	// as a child, were not there when each bundle's traits were checked.
	if err := checkClusterApplicationNames(cluster, entries, ctx.subAppOrigins); err != nil {
		return nil, nil, err
	}
	// After every step that reads a config: from here on each application's
	// config is its ownership wrapper, which labels what the application
	// generates with its component (go-kure/launcher#788) and holds it to the
	// consumer's reserved metadata keys (go-kure/launcher#790) and to the
	// policy's object kinds (go-kure/launcher#922).
	if err := markComponentOwnership(cluster, order, *ctx.traitSubApps, scope, reservedKeys, objectKinds, ctx.TargetVersion, ctx.FeatureGates, ctx.podLayers); err != nil {
		return nil, nil, err
	}
	if ctx.PackageName != "" {
		labelPlainly(cluster, plainLabels{packageName: ctx.PackageName, version: ctx.AppVersion, application: app.Metadata.Name})
	}

	if len(ctx.consumedCapabilities) > 0 {
		keys := make([]string, 0, len(ctx.consumedCapabilities))
		for k := range ctx.consumedCapabilities {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		policyResult.ConsumedCapabilities = keys
	}
	policyResult.PlatformNeeds = t.platformNeeds(app, *ctx.traitNeeds)
	if len(*ctx.classResolutions) > 0 {
		policyResult.Classes = *ctx.classResolutions
	}
	slices.SortFunc(*ctx.requiredSecrets, func(a, b RequiredSecret) int { return strings.Compare(a.Name, b.Name) })
	policyResult.Secrets = *ctx.requiredSecrets

	return cluster, policyResult, nil
}

// platformNeeds returns the sorted, deduped capability names that the handlers
// of the lowered application's components and of those components' traits
// declare: what ComponentPlatformNeeds answers for the component when the handler
// implements it, else the handler's ContractMetadata.PlatformNeeds, and for each
// trait the trait handler's ContractMetadata.PlatformNeeds
// (go-kure/launcher#2036), unless the handler implements TraitPlatformNeeds: its
// answers are traitNeeds, taken as each trait was applied. It is what the
// application emits, not what a lowering rule may emit: a trait lowering rule's own declaration is not read,
// as the trait it lowered into is the one on the component by now. A need that a
// component and its trait both declare is one name. nil when nothing is declared.
// A component whose Kind has no handler or no contract, and a trait with none,
// declares none (createApplications has refused an unknown Component Kind, and
// applyEntryTraits an unknown Trait Kind, by now).
func (t *Transformer) platformNeeds(app *Application, traitNeeds []PlatformNeed) []string {
	set := make(map[string]struct{})
	add := func(needs []PlatformNeed) {
		for _, need := range needs {
			if need.Capability != "" {
				set[need.Capability] = struct{}{}
			}
		}
	}
	for i := range app.Spec.Components {
		component := &app.Spec.Components[i]
		switch handler := t.findComponentHandler(component.Type).(type) {
		case ComponentPlatformNeeds:
			add(handler.PlatformNeedsFor(component))
		case ContractDescriber:
			add(handler.ContractMetadata().PlatformNeeds)
		}
		for j := range component.Traits {
			handler := t.findTraitHandler(component.Traits[j].Type)
			if _, ok := handler.(TraitPlatformNeeds); ok {
				continue
			}
			if d, ok := handler.(ContractDescriber); ok {
				add(d.ContractMetadata().PlatformNeeds)
			}
		}
	}
	add(traitNeeds)
	if len(set) == 0 {
		return nil
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// selectorScope is what the selector labels of the application named application
// are made of, under Domain, which the transform has normalized by the time it
// reads this.
func (ctx TransformContext) selectorScope(application string) selectorScope {
	return selectorScope{domain: ctx.Domain, application: application}
}

// createApplications converts OAM components to stack applications, applies
// Enforceable policy and then each component's post-policy steps, and classifies
// each component into a deployment tier.
func (t *Transformer) createApplications(app *Application, namespace string, ctx TransformContext) ([]componentEntry, error) {
	entries := make([]componentEntry, 0, len(app.Spec.Components))
	for i, component := range app.Spec.Components {
		handler := t.findComponentHandler(component.Type)
		if handler == nil {
			return nil, &TransformError{Message: fmt.Sprintf("no handler for Component Kind %q (component %q%s)", component.Type, component.Name, emittedBy(component.origin))}
		}

		// D3: an authored value for a platform-reserved property is rejected before
		// the handler ever sees it, symmetric with the trait-position enforcement in
		// applyTraits/lowerDocumentBody. A component a lowering rule synthesized
		// (Component.synthesized) is exempt, as a synthesized trait is in applyTraits:
		// its properties are the rule's own output, which may carry a reserved value the
		// rule rendered from LoweringContext.Capability. A rule's output is marked
		// synthesized only when its input was already checked before that rule ran: a
		// component rule that declares a schema or receives a synthesized component,
		// or a trait rule that receives a synthesized trait or declares a schema and
		// receives an unsealed one. A component a document rule forwards
		// unchanged keeps its classification. Any other rule output, including every
		// component a document rule builds, is checked here like an authored component,
		// except a reserved value the rule recorded with Component.RenderReserved while
		// it still holds the recorded value.
		if p, ok := handler.(PropertySchemaProvider); ok && !component.synthesized {
			if err := enforcePlatformReserved(p.PropertySchema(), component.Properties, component.rendered, "properties", PropertyError{Position: "component", Component: component.Name}); err != nil {
				return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
			}
		}

		// Before any of the handler's own code runs on the properties, a capability
		// filler included: the handler reads the object's name off the component and
		// never sees the property.
		named, err := withObjectName(component, handler, namespace, ctx.FluxNamespace, ctx.names)
		if err != nil {
			return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
		}
		component = named
		// The same for the object's labels and annotations (go-kure/launcher#790).
		labelled, err := withObjectMetadata(component, handler, ctx.selectorScope(app.Metadata.Name))
		if err != nil {
			return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
		}
		component = labelled
		component.selectors = ctx.selectorScope(app.Metadata.Name)
		// A handler that declares outputs is held to them here, where the name the
		// transform gave its object is known (go-kure/launcher#1259). It is asked
		// the component as the handler is given it, labels and annotations already
		// taken off, as ComponentOutputsNamed asks it. The query runs on a copy
		// and its own allocator. The engine's default `object` output is not checked
		// here: it is the handler's own object name and kind, so the check would
		// compare a value with itself. The build test
		// TestObjectName_RenamesTheObjectAlone holds that name and kind.
		if p, ok := handler.(OutputProvider); ok {
			probe := probeCopy(component)
			decls, outs, err := outputsOf(p, &probe, app.Metadata.Name, ctx.Naming, ctx.nameClaims, ctx.imageLevel, ctx.sourceLevel)
			if err == nil {
				err = checkHandlerOutputs(&component, handler, decls, outs)
			}
			if err != nil {
				return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
			}
		}

		// The report's baseline for the component's own properties, before any fill
		// hook below changes them.
		var rec *ownerRecorder
		if ctx.provenance != nil {
			member := ""
			if component.siblingGroup != nil {
				member = component.Type
			}
			rec = ctx.provenance.forOwner(propOwner{component: component.Name, member: member})
			if component.origin != nil && component.origin.Rule != "" {
				// A lowering rule emitted the component, whether or not it counts as
				// synthesized: its properties are the rule's output, each leaf copied
				// from what the rule was handed or rendered by the rule.
				rec.fromRule(component.ruleInput, component.Properties, component.origin.Rule)
				// A path the rule says it filled is a built-in default, not a value it
				// rendered (go-kure/launcher#1631).
				for path, ref := range component.Filled {
					rec.builtin(path, ref)
				}
			} else {
				rec.authored(component.Properties)
			}
		}

		// After D3, which checks only what was authored: the capability defaults a
		// ComponentCapabilityDefaults handler names fill the keys left unauthored.
		if d, ok := handler.(ComponentCapabilityDefaults); ok && !component.synthesized {
			filled, err := t.applyComponentCapabilityDefaults(d, component.Properties, ctx, rec)
			if err != nil {
				return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
			}
			component.Properties = filled
		}
		if f, ok := handler.(ComponentCapabilityFiller); ok {
			// A claim a rule built takes the default class as an authored one does.
			// It reads no binding: its properties are the rule's own output.
			fillCtx := ctx
			if component.synthesized {
				fillCtx.Capabilities = nil
			}
			filled, err := fillComponentCapabilities(f, component.Properties, component.Name, fillCtx, rec)
			if err != nil {
				return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
			}
			component.Properties = filled
		}

		// The handler reads the policy's image level off the component it is given
		// and holds the images it parses to it. One that does not read it builds at
		// the default level, and the policy's level holds its config below, so it
		// can be stricter but never looser (go-kure/launcher#1644).
		component.imageLevel = ctx.imageLevel
		config, err := handler.ToApplicationConfig(&component, namespace)
		if err != nil {
			return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
		}

		// Here, on the handler's own config: a trait decorator wraps it later.
		if named, ok := config.(ApplicationNameSetter); ok {
			named.SetApplicationName(app.Metadata.Name)
		}
		if prefixed, ok := config.(HookGroupNamePrefixSetter); ok {
			if err := ctx.names.resolveHookGroupNamePrefix(component.Name, prefixed); err != nil {
				return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
			}
		}

		if enforceable, ok := config.(Enforceable); ok {
			if err := enforceable.ApplyPolicy(ctx.Policy); err != nil {
				return nil, NewViolationError(component.Name, err)
			}
			recordPolicyDefaults(rec, config)
		}
		// The references the config names are held to the policy's level here,
		// whatever the handler implements, so a level stricter than it knows is
		// still enforced (go-kure/launcher#1644).
		if err := checkImageReferences(config, ImageReferenceLevelOf(ctx.Policy)); err != nil {
			return nil, NewViolationError(component.Name, err)
		}

		// The steps a lowering rule attached (Component.AfterPolicy) run on the
		// config the policy has just decided, before any trait of the component.
		for _, step := range component.afterPolicy {
			if err := step(config); err != nil {
				// A step that holds the config to the policy refuses as ApplyPolicy
				// does: a refusal by the policy is a violation, any other error is not.
				var refusal *PolicyRefusal
				if errors.As(err, &refusal) {
					return nil, NewViolationError(component.Name, err)
				}
				return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
			}
		}
		// What those steps filled is read once they all ran, under the same owner.
		recordBuiltinDefaults(rec, config)

		// A config that rendered its chart for the policy knows its hook-group
		// names now, and one the prefix resolved above makes too long is refused
		// here instead of when the layout is built (HookGroupNameChecker). The
		// policy is never nil here, so a helmtemplate config has rendered.
		if checked, ok := config.(HookGroupNameChecker); ok {
			if err := checked.CheckHookGroupNames(); err != nil {
				return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
			}
		}

		// ctx.Domain was validated + normalized at the top of TransformWithPolicy; the
		// per-component re-validation inside ClassifyComponentWithDomain is idempotent.
		tier, err := ClassifyComponentWithDomain(&component, ctx.Domain)
		if err != nil {
			return nil, &TransformError{Message: fmt.Sprintf("component %q", component.Name), Cause: err}
		}

		stackApp := stack.NewApplication(component.Name, namespace, config)
		// Read on the handler's own config, which a trait decorator wraps later.
		sensitive, _ := config.(SensitiveRenderer)
		entries = append(entries, componentEntry{
			index:     i,
			component: component,
			app:       stackApp,
			tier:      tier,
			sensitive: sensitive,
			pods:      podStateOf(handler, config),
			config:    config,
		})
	}

	if err := resolvePartSelectors(entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// applyPolicies runs all registered policy handlers for the application's OAM policies.
func (t *Transformer) applyPolicies(app *Application, entries []componentEntry) (*PolicyResult, error) {
	result := NewPolicyResult()
	if len(app.Spec.Policies) == 0 {
		return result, nil
	}

	componentNames := make([]string, len(entries))
	for i, e := range entries {
		componentNames[i] = e.component.Name
	}

	for _, p := range app.Spec.Policies {
		handler := t.findPolicyHandler(p.Type)
		if handler == nil {
			where := fmt.Sprintf("policy %q%s", p.Name, emittedBy(p.origin))
			return nil, &TransformError{Message: noHandlerMessage("policy", p.Type, where, deliveryPolicyTypes)}
		}
		if err := handler.Apply(&p, componentNames, result); err != nil {
			return nil, &TransformError{Message: fmt.Sprintf("policy %q", p.Name), Cause: err}
		}
	}

	return result, nil
}

// buildCluster builds the application's one bundle, named after the
// application.
//
// When nothing orders the components, the bundle is flat: it holds every
// component's application, in document order.
//
// Otherwise it holds the generated sources (orderComponents) as its own
// applications and one child bundle per group, each depending on the group
// before it. A bundle's own applications are applied before its children: that
// is what puts a generated source ahead of every consumer, and a consumer that
// delivers the bundle keeps to it. Nothing here sets a delivery field of a
// bundle: how it is delivered is the consumer's (go-kure/launcher#781).
func (t *Transformer) buildCluster(app *Application, order *componentOrder, ctx TransformContext) (*stack.Cluster, error) {
	bundleName, err := ctx.names.resolveBundleName(NameRoleBundle, app.Metadata.Name)
	if err != nil {
		return nil, err
	}
	if !order.ordered() {
		bundle, err := t.buildBundle(app, bundleName, order.sequence(), ctx)
		if err != nil {
			return nil, err
		}
		return stack.NewCluster(ctx.ClusterID, &stack.Node{Name: "", Bundle: bundle}), nil
	}

	root, err := t.buildBundle(app, bundleName, order.sources, ctx)
	if err != nil {
		return nil, err
	}
	for i, entries := range order.groups {
		groupName, err := ctx.names.resolveBundleName(NameRoleGroup, order.groupName(app.Metadata.Name, i))
		if err != nil {
			return nil, err
		}
		group, err := t.buildBundle(app, groupName, entries, ctx)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			group.DependsOn = append(group.DependsOn, root.Children[i-1])
		}
		root.Children = append(root.Children, group)
	}
	root.InitializeUmbrella()
	if err := root.Validate(); err != nil {
		return nil, &TransformError{Message: "failed to validate application bundle", Cause: err}
	}

	return stack.NewCluster(ctx.ClusterID, &stack.Node{Name: "", Bundle: root}), nil
}

// buildBundle creates the bundle name holding entries' applications and applies
// the entries' traits to it.
//
// The name of the Flux Kustomization of a component's own layout is resolved
// here (LayoutKustomizationNameSetter), where the name of the bundle holding
// the component is known, and before any trait wraps the component's config.
func (t *Transformer) buildBundle(app *Application, name string, entries []componentEntry, ctx TransformContext) (*stack.Bundle, error) {
	apps := make([]*stack.Application, 0, len(entries))
	for _, e := range entries {
		if named, ok := e.app.Config.(LayoutKustomizationNameSetter); ok {
			if err := ctx.names.resolveLayoutKustomizationName(name, e.app.Name, e.component.Name, named); err != nil {
				return nil, &TransformError{Message: fmt.Sprintf("component %q", e.component.Name), Cause: err}
			}
		}
		apps = append(apps, e.app)
	}
	bundle, err := stack.NewBundle(name, apps, nil)
	if err != nil {
		return nil, &TransformError{Message: fmt.Sprintf("failed to create bundle %q", name), Cause: err}
	}
	if err := t.applyTraits(app, entries, bundle, ctx); err != nil {
		return nil, err
	}
	return bundle, nil
}

// applyTraits applies all traits for the given component entries to the bundle.
// Capability rendering values are merged into trait properties before dispatch;
// OAM inline values take precedence. Policy enforcement is applied to configs
// added by each trait.
//
// The bundle's applications are then ordered component by component: each
// entry's application followed by the sub-applications its traits created, in
// creation order. Traits append to the bundle, which would otherwise put every
// sub-application after every component of the bundle. This applies only when
// the traits did nothing but append: the bundle must read exactly as it did
// before the traits, followed by the sub-applications in creation order. A
// trait handler that moved an application or removed a sub-application leaves
// an order of its own, which is kept as it left it. One that replaced, removed
// or renamed a component's application fails the transform
// (checkEntryApplications).
func (t *Transformer) applyTraits(app *Application, entries []componentEntry, bundle *stack.Bundle, ctx TransformContext) error {
	before := slices.Clone(bundle.Applications)
	var created []*stack.Application
	ordered := make([]*stack.Application, 0, len(bundle.Applications))
	origins := ctx.subAppOrigins
	if origins == nil {
		origins = make(map[*stack.Application]subAppOrigin)
	}
	for _, e := range entries {
		subApps, err := t.applyEntryTraits(app, e, entries, bundle, ctx, origins)
		if err != nil {
			return err
		}
		ordered = append(ordered, e.app)
		ordered = append(ordered, subApps...)
		created = append(created, subApps...)
	}
	if err := checkBundleApplicationNames(bundle, entries, origins); err != nil {
		return err
	}
	// The membership check also holds the bundle to the entries: an application
	// no entry accounts for keeps the bundle as it is.
	if slices.Equal(bundle.Applications, append(before, created...)) && sameApplications(ordered, bundle.Applications) {
		bundle.Applications = ordered
	}
	return nil
}

// addedApplications returns the applications in after that are not in before,
// by pointer, in after's order. A trait handler may move or remove applications
// as well as append, so what it added is not simply the tail past before's
// length: a removal shifts the tail left and hides what follows it.
func addedApplications(before, after []*stack.Application) []*stack.Application {
	had := make(map[*stack.Application]bool, len(before))
	for _, a := range before {
		had[a] = true
	}
	var added []*stack.Application
	for _, a := range after {
		if !had[a] {
			added = append(added, a)
		}
	}
	return added
}

// sameApplications reports whether a and b hold the same applications, each
// exactly once, in any order.
func sameApplications(a, b []*stack.Application) bool {
	if len(a) != len(b) {
		return false
	}
	count := make(map[*stack.Application]int, len(a))
	for _, x := range a {
		count[x]++
	}
	for _, x := range b {
		if count[x] != 1 {
			return false
		}
		count[x]--
	}
	return true
}

// entryAppContract is the TraitHandler contract a refused trait broke.
const entryAppContract = "a TraitHandler mutates the application it is given and appends sub-applications, it must not replace, remove or rename a component's application"

// entryAppPolicyContract is the Enforceable contract a refused trait
// sub-application's ApplyPolicy broke.
const entryAppPolicyContract = "an Enforceable's ApplyPolicy enforces policy on its own configuration, it must not replace, remove or rename a component's application"

// entryAppNames holds the name of each bundle entry's application and, for a
// collapsed sibling group, of each member's, as they were when an entry's
// traits began.
type entryAppNames struct {
	entries []string
	// members is parallel to entries and nil until an entry is a group.
	members [][]string
}

// snapshotEntryAppNames takes entryAppNames for entries.
func snapshotEntryAppNames(entries []componentEntry) entryAppNames {
	s := entryAppNames{entries: make([]string, len(entries))}
	for i, c := range entries {
		s.entries[i] = c.app.Name
		if len(c.members) == 0 {
			continue
		}
		if s.members == nil {
			s.members = make([][]string, len(entries))
		}
		s.members[i] = make([]string, len(c.members))
		for j, m := range c.members {
			s.members[i][j] = m.app.Name
		}
	}
	return s
}

// subAppDecoratorContract is the SubApplicationDecorator contract a refused
// decorating trait broke.
const subAppDecoratorContract = "a SubApplicationDecorator must not add, remove, replace, rename or reorder applications"

// entryAppStep names the step checkEntryApplications checks after: a trait's
// Apply (the zero value), the ApplyPolicy of the sub-application policyOf the
// trait added, or the trait's decoration of sub-application decorating.
type entryAppStep struct {
	policyOf, decorating string
}

// checkEntryApplications fails when trait traitType of component component, at
// step, left a bundle entry's application out of the bundle, by pointer, or
// renamed it or a sibling group member's from names. The Phase-4 NetworkPolicy
// synthesis finds a component's application by its name and then its pointer,
// so a replaced, removed or renamed one would silently get no policy; a renamed
// member would generate its objects under a name the group does not carry
// (go-kure/launcher#734, go-kure/launcher#752, go-kure/launcher#763). A member
// is checked by name only:
// the bundle holds the group's application, and a trait is handed the member's
// application, never the group's list of them.
func checkEntryApplications(entries []componentEntry, names entryAppNames, bundle *stack.Bundle, component, traitType string, step entryAppStep) error {
	inBundle := make(map[*stack.Application]bool, len(bundle.Applications))
	for _, a := range bundle.Applications {
		inBundle[a] = true
	}
	for i, c := range entries {
		if !inBundle[c.app] {
			by, contract := entryAppRefusal(component, traitType, step)
			return &TransformError{Message: fmt.Sprintf(
				"%s replaced or removed the application of component %q; %s",
				by, c.component.Name, contract)}
		}
		if c.app.Name != names.entries[i] {
			by, contract := entryAppRefusal(component, traitType, step)
			return &TransformError{Message: fmt.Sprintf(
				"%s renamed the application of component %q from %q to %q; %s",
				by, c.component.Name, names.entries[i], c.app.Name, contract)}
		}
		for j, m := range c.members {
			if m.app.Name != names.members[i][j] {
				by, contract := entryAppRefusal(component, traitType, step)
				return &TransformError{Message: fmt.Sprintf(
					"%s renamed the application of member %q of sibling group %q from %q to %q; %s",
					by, m.component.Type, c.component.Name, names.members[i][j], m.app.Name, contract)}
			}
		}
	}
	return nil
}

// entryAppRefusal returns the subject of a checkEntryApplications error and the
// contract it broke.
func entryAppRefusal(component, traitType string, step entryAppStep) (by, contract string) {
	by = fmt.Sprintf("component %q trait %q", component, traitType)
	switch {
	case step.policyOf != "":
		return fmt.Sprintf("%s: the ApplyPolicy of sub-application %q", by, step.policyOf), entryAppPolicyContract
	case step.decorating != "":
		return fmt.Sprintf("%s while decorating sub-application %q", by, step.decorating), subAppDecoratorContract
	}
	return by, entryAppContract
}

// groupSubApp is a sub-application a trait on a sibling group member created,
// with that member's type.
type groupSubApp struct {
	app    *stack.Application
	member string
	// hookName is the name the Naming hook gave the sub-application, and defs the
	// defaults it gave that name in place of, for this trait: one, unless the
	// trait created several sub-applications of that name (hookDefaults). Both
	// are empty when the name is not the hook's.
	hookName string
	defs     []string
}

// checkGroupSubApplications fails when traits on two members of sibling group
// group created sub-applications of one name: members share the group's name,
// so traits that derive a sub-application name from it (web-rbac, web-ingress)
// would deploy one name twice. The names are read as they are now, after the
// ApplyPolicy of every sub-application created so far, since a policy may rename
// its own sub-application or an earlier one (go-kure/launcher#755).
//
// Two sub-applications that are both still under the name the Naming hook gave
// them are compared by their defaults instead: the hook is asked the same
// question for the same trait on two members, so their defaults meet whatever it
// answers, while two different sub-applications it gave one name are left to the
// bundle, which refuses them as it does outside a group
// (checkBundleApplicationNames). Every other pair is compared by name as before: one
// the hook named against one it did not name, or against one a policy renamed
// since (go-kure/launcher#787).
//
// A trait that created several sub-applications of one name has them compared
// by all the defaults of that name (hookDefaults): any shared with the other
// member's refuses the pair.
func checkGroupSubApplications(group string, subApps []groupSubApp) error {
	for i, s := range subApps {
		for _, prior := range subApps[:i] {
			if prior.member == s.member {
				continue
			}
			switch {
			case prior.hookNamed() && s.hookNamed():
				for _, def := range s.defs {
					if slices.Contains(prior.defs, def) {
						return &TransformError{Message: fmt.Sprintf(
							"sibling group %q: traits on members %q and %q both create sub-application %q (named %q by the Naming hook); carry the trait on one member",
							group, prior.member, s.member, def, s.hookName)}
					}
				}
			case prior.app.Name == s.app.Name:
				hooked := prior
				if s.hookNamed() {
					hooked = s
				}
				if !hooked.hookNamed() {
					return &TransformError{Message: fmt.Sprintf(
						"sibling group %q: traits on members %q and %q both create sub-application %q; carry the trait on one member",
						group, prior.member, s.member, s.app.Name)}
				}
				defs := make([]string, len(hooked.defs))
				for j, def := range hooked.defs {
					defs[j] = strconv.Quote(def)
				}
				return &TransformError{Message: fmt.Sprintf(
					"sibling group %q: traits on members %q and %q both create sub-application %q (the Naming hook's name for %s on member %q); carry the trait on one member, or return another name from the hook",
					group, prior.member, s.member, s.app.Name, strings.Join(defs, " and "), hooked.member)}
			}
		}
	}
	return nil
}

// hookNamed reports whether the sub-application still carries the name the
// Naming hook gave it: no policy renamed it since.
func (s groupSubApp) hookNamed() bool {
	return s.hookName != "" && s.app.Name == s.hookName
}

// applyEntryTraits applies the traits of one entry — each member's own, on that
// member's application and in authored order, for a collapsed sibling group
// (traitSteps). It returns the sub-applications the entry's traits appended to
// the bundle, in creation order, and records each decorating trait
// (SubApplicationDecorator) with them in ctx.subAppDecorations.
//
// bundleEntries are the entries whose applications the bundle was built from.
// Each must still be in the bundle, by pointer and under the name it had when
// this entry's traits began, and each sibling group member's application under
// its name then, after every trait and after the ApplyPolicy of every
// sub-application one added (checkEntryApplications).
//
// origins records, for each sub-application the entry's traits added, who named
// it and how (checkBundleApplicationNames).
func (t *Transformer) applyEntryTraits(app *Application, e componentEntry, bundleEntries []componentEntry, bundle *stack.Bundle, ctx TransformContext, origins map[*stack.Application]subAppOrigin) ([]*stack.Application, error) {
	var subApps []*stack.Application
	// For a sibling group: each trait-created sub-application and the member type
	// whose trait created it (checkGroupSubApplications).
	var groupSubApps []groupSubApp
	var decorators []subAppDecoration
	// A sibling group applies a trait forwarded to two members on each; its
	// sub-applications are decorated once per authored trait. The slot alone does
	// not name the trait — a trait rule's output keeps its input's slot — so the
	// key adds the type, and only another member's copy is skipped.
	type slotTrait struct {
		index int
		typ   string
	}
	decorated := make(map[slotTrait]string)
	// A sibling group's Flux members, taken before its first trait can decorate
	// a member (groupFluxMembers).
	fluxMembers := groupFluxMembers(e)
	steps := e.traitSteps(app)
	// The names are taken only for an entry with a trait to check: a traitless
	// one would pay for every entry's name and use none (go-kure/launcher#747).
	var entryNames entryAppNames
	if slices.ContainsFunc(steps, func(s traitStep) bool { return len(s.traits) > 0 }) {
		entryNames = snapshotEntryAppNames(bundleEntries)
	}
	for _, step := range steps {
		entry := step.entry
		for position, trait := range step.traits {
			handler := t.findTraitHandler(trait.Type)
			if handler == nil {
				where := traitLocation(&entry.component, trait.origin)
				return nil, &TransformError{Message: noHandlerMessage("trait", trait.Type, where, deliveryTraitTypes)}
			}
			// The handler's key groups are held to the schema as declared before
			// anything below reads the trait's values or merges a rendering into them.
			if p, ok := handler.(PropertySchemaProvider); ok {
				if err := checkObjectGroups(p.PropertySchema(), topGroups(p), "properties"); err != nil {
					return nil, &TransformError{
						Message: fmt.Sprintf("component %q trait %q", entry.component.Name, trait.Type),
						Cause:   err,
					}
				}
			}
			// A sealed trait was emitted by a lowering rule, which already merged
			// capability rendering into it (D5) before the fixpoint settled (a trait
			// a component rule wrote by hand is sealed likewise, unless that rule
			// implements AuthoredTraitEmitter, which leaves it authored) — the
			// information-closure rule does not allow a second, different-key merge
			// here (a fifth input). So every capability-processing step below is
			// skipped entirely for a sealed trait; the trait's Properties are final.
			// Sealing does not exempt it from D3: only a synthesized one is exempt.
			resolved := trait
			matched := false
			matchedKey := ""
			var rec *ownerRecorder
			if ctx.provenance != nil {
				memberType := ""
				if len(e.members) > 0 {
					memberType = entry.component.Type
				}
				rec = ctx.provenance.forOwner(propOwner{component: entry.component.Name, member: memberType, trait: trait.Type, index: step.first + position})
				if trait.sealed {
					// A lowering rule emitted the trait and merged any capability
					// rendering into it itself; its properties are the rule's output,
					// each leaf copied from what the rule was handed or rendered by it.
					rule := ""
					if trait.origin != nil {
						rule = trait.origin.Rule
					}
					rec.fromRule(trait.ruleInput, trait.Properties, rule)
				}
			}
			if !trait.sealed {
				resolved, matchedKey, matched = resolveCapability(trait, ctx.Capabilities, rec)

				if aware, ok := handler.(CapabilityAware); ok && aware.CapabilityRequired() && !matched {
					key := buildCapabilityKey(trait)
					return nil, withCapability(key, &TransformError{
						Message: fmt.Sprintf("component %q trait %q: capability %q not found in ClusterProfile",
							entry.component.Name, trait.Type, key),
						Cause: ErrMissingCapability,
					})
				}

				// For custom (non-built-in) traits whose capability rendering resolved in the
				// profile, warn or error when no CapabilityDefinition was loaded for the type.
				if !t.builtinTraitTypes[trait.Type] && matched {
					if _, hasDef := t.capabilityDefs[trait.Type]; !hasDef {
						msg := fmt.Sprintf("no CapabilityDefinition found for custom trait %q", trait.Type)
						if t.strictCapabilities {
							return nil, &TransformError{Message: msg}
						}
						if t.warnHandler != nil {
							t.warnHandler(msg)
						}
					}
				}

				// D3: an authored value for a platform-reserved property is rejected
				// before capability rendering is merged in. Checked against trait.Properties
				// (the pre-merge original) — resolveCapability's merged rendering must stay
				// invisible to this check, and cannot make an authored value exempt: only
				// a value the trait itself recorded (Trait.RenderReserved) is.
				if p, ok := handler.(PropertySchemaProvider); ok {
					if err := enforcePlatformReserved(p.PropertySchema(), trait.Properties, trait.rendered, "properties", PropertyError{Position: "trait", Component: entry.component.Name, Trait: trait.Type}); err != nil {
						return nil, &TransformError{
							Message: fmt.Sprintf("component %q trait %q", entry.component.Name, trait.Type),
							Cause:   err,
						}
					}
					// Nested Required is checked on the merged properties, where a
					// rendering may have supplied a required key the author left out
					// (go-kure/launcher#765). It runs whether or not a binding matched.
					if err := checkNestedRequired(p.PropertySchema(), topGroups(p), resolved.Properties, "properties", boundCapability(matched, matchedKey)); err != nil {
						return nil, &TransformError{
							Message: fmt.Sprintf("component %q trait %q", entry.component.Name, trait.Type),
							Cause:   err,
						}
					}
				}

				if matched && ctx.consumedCapabilities != nil {
					ctx.consumedCapabilities[matchedKey] = struct{}{}
				}
			} else if p, ok := handler.(PropertySchemaProvider); ok && !trait.synthesized {
				// D3 on a sealed trait no checked rule emitted (Trait.synthesized): a
				// schema-less rule may have copied an authored reserved value into it.
				// Its Properties are final, so they are checked as they stand, a value
				// the rule recorded with Trait.RenderReserved exempt.
				if err := enforcePlatformReserved(p.PropertySchema(), trait.Properties, trait.rendered, "properties", PropertyError{Position: "trait", Component: entry.component.Name, Trait: trait.Type}); err != nil {
					return nil, &TransformError{
						Message: fmt.Sprintf("component %q trait %q", entry.component.Name, trait.Type),
						Cause:   err,
					}
				}
			}
			// The class properties are resolved last, on what the handler receives:
			// an authored alias, one a rule emitted and one a rendering supplied
			// alike (go-kure/launcher#2074).
			required, conditional := "", false
			if r, ok := handler.(TraitRequiredClass); ok {
				required, conditional = r.RequiredClass(resolved.Properties), true
			}
			// A `secret` trait a rule gave literal values writes them as they are:
			// no class says anything about them (Trait.SetLiteralSecretData). No
			// other trait reads them, so the values spare none its classes, and a
			// trait that cannot do without a class takes it all the same.
			literal := trait.Type == "secret" && resolved.literal != nil
			if p, ok := handler.(PropertySchemaProvider); ok && (required != "" || (!conditional && !literal)) {
				var err error
				owner := classOwner{component: entry.component.Name, trait: trait.Type}
				var classes map[string]ClusterClass
				var aliases map[string]string
				schema := p.PropertySchema()
				if resolved, classes, aliases, err = t.resolveTraitClasses(owner, resolved, schema, nil, ctx, rec); err == nil && required != "" {
					if _, found := classes[required]; !found {
						err = noClassToTake(required, schema[required])
					}
				}
				if err != nil {
					return nil, &TransformError{
						Message: fmt.Sprintf("component %q trait %q", entry.component.Name, trait.Type),
						Cause:   err,
					}
				}
				resolved.classes = classes
				resolved.classAliases = aliases
			}
			if warn := t.warnHandler; warn != nil {
				prefix := fmt.Sprintf("component %q trait %q: ", entry.component.Name, trait.Type)
				resolved.warn = func(line string) { warn(prefix + line) }
			}
			// What the trait's handler resolves its names through. A decorating
			// trait keeps it for its later Apply calls (decorateSubApplications),
			// which then resolve the same names for the same owner.
			member := ""
			if len(e.members) > 0 {
				member = entry.component.Type
			}
			readers := fluxInputReaders(e, fluxMembers, entry.app, ctx.generatedSourceReaders)
			resolved.selectors = ctx.selectorScope(app.Metadata.Name)
			resolved.peers = ctx.peers
			resolved.requiredSecrets = ctx.requiredSecrets
			resolved.selectors.component = authoredComponent(entry.component)
			resolved.selectors.entry = entry.component.selectors.entry
			resolved.selectors.part, resolved.selectors.partErr = entry.component.selectors.part, entry.component.selectors.partErr
			resolved.naming = ctx.names.forTrait(entry.component.Name, member, trait, step.first+position)
			if resolved.naming != nil {
				resolved.naming.objectName = entry.component.ObjectName()
				resolved.naming.componentType = entry.component.Type
				resolved.naming.fluxNamespace, resolved.naming.readers = ctx.FluxNamespace, readers
				// What a reader's Flux object reads can depend on where it
				// lands (a HelmRelease's chart verification Secret is read only
				// when the chart's source is in its own namespace), so every
				// reader is told the Flux namespace before a claim asks
				// (fluxObjectReads), as postProcessFluxNamespace tells it again
				// before the move: both ask the same question of the same state.
				for _, r := range readers {
					if setter, ok := r.Config.(fluxNamespaceSettable); ok && ctx.FluxNamespace != "" {
						setter.SetFluxNamespace(ctx.FluxNamespace)
					}
				}
			}
			// Asked here, where the trait carries all that Apply receives.
			if p, ok := handler.(TraitPlatformNeeds); ok && ctx.traitNeeds != nil {
				*ctx.traitNeeds = append(*ctx.traitNeeds, p.PlatformNeedsForTrait(resolved)...)
			}
			prev := slices.Clone(bundle.Applications)
			// A trait may rename a sub-application an earlier one added.
			named := recordedNames(origins)
			configBefore := entry.app.Config
			if err := handler.Apply(&resolved, entry.app, bundle); err != nil {
				return nil, &TransformError{
					Message: fmt.Sprintf("component %q trait %q", entry.component.Name, trait.Type),
					Cause:   err,
				}
			}
			if rec != nil && ctx.decoratorFills != nil && !sameConfig(configBefore, entry.app.Config) {
				*ctx.decoratorFills = append(*ctx.decoratorFills, decoratorFill{rec: rec, config: entry.app.Config})
			}
			recordRenames(origins, named, nil)
			if err := checkEntryApplications(bundleEntries, entryNames, bundle, entry.component.Name, trait.Type, entryAppStep{}); err != nil {
				return nil, err
			}
			// A trait writes a pod in a decorator that replaces the config, so a
			// config that did not change wrote none. What a trait wrote is held to
			// the pod check when the application generates (podLayers).
			if ctx.podLayers != nil && configReplaced(configBefore, entry.app.Config) {
				ctx.podLayers.record(entry.app, configBefore, entry.component, resolved, ctx.Policy)
			}

			added := addedApplications(prev, bundle.Applications)
			// Which of them the Naming hook named is read now, under the names the
			// trait gave them: a policy may rename one below.
			names := resolved.naming.takeSubAppNames()
			ofName := make(map[string]int, len(added))
			for _, newApp := range added {
				ofName[newApp.Name]++
			}
			recordSubAppOrigins(origins, added, names, resolved.naming, trait.Type)
			var created []groupSubApp
			if len(e.members) > 0 {
				for _, newApp := range added {
					s := groupSubApp{app: newApp, member: entry.component.Type}
					if defs := hookDefaults(names[newApp.Name], ofName[newApp.Name]); len(defs) > 0 {
						s.hookName, s.defs = newApp.Name, defs
					}
					created = append(created, s)
				}
			}
			for _, newApp := range added {
				if enforceable, ok := newApp.Config.(Enforceable); ok {
					// Any sub-application recorded so far, not only this trait's,
					// may be renamed by the policy.
					before := recordedNames(origins)
					if err := enforceable.ApplyPolicy(ctx.Policy); err != nil {
						return nil, NewViolationError(entry.component.Name, err)
					}
					recordPolicyDefaults(rec, newApp.Config)
					recordRenames(origins, before, newApp)
					// The policy runs after the trait's check, so it is held to the
					// same names (go-kure/launcher#752).
					if err := checkEntryApplications(bundleEntries, entryNames, bundle, entry.component.Name, trait.Type, entryAppStep{policyOf: newApp.Name}); err != nil {
						return nil, err
					}
				}
				if err := checkImageReferences(newApp.Config, ImageReferenceLevelOf(ctx.Policy)); err != nil {
					return nil, NewViolationError(entry.component.Name, err)
				}
				// What the trait's handler filled, read after the policy as a
				// component's is: a path the policy filled is the policy's, and
				// the config does not report it as built in.
				recordBuiltinDefaults(rec, newApp.Config)
			}
			if len(e.members) > 0 {
				groupSubApps = append(groupSubApps, created...)
				if err := checkGroupSubApplications(entry.component.Name, groupSubApps); err != nil {
					return nil, err
				}
			}
			subApps = append(subApps, added...)
			// Recorded under the member the trait ran on, not the group, with the
			// readers its claim asked: a group's Flux member's trait objects move
			// when any Flux member reads them, a non-Flux member's never, and a
			// Flux object's also when a generated source it is ordered after
			// reads them (go-kure/launcher#1016).
			if len(added) > 0 && ctx.traitSubApps != nil {
				*ctx.traitSubApps = append(*ctx.traitSubApps, traitSubApps{owner: entry.app, readers: readers, subApps: added})
			}

			if d, ok := handler.(SubApplicationDecorator); ok && d.DecoratesSubApplications() {
				if trait.authoredIndex != nil {
					key := slotTrait{*trait.authoredIndex, trait.Type}
					if member, seen := decorated[key]; seen && member != entry.component.Type {
						continue
					}
					decorated[key] = entry.component.Type
				}
				decorators = append(decorators, subAppDecoration{
					component: entry.component.Name, trait: resolved, handler: handler, bundle: bundle, entries: bundleEntries,
					owner: entry.component, policy: ctx.Policy, pods: ctx.podLayers,
				})
			}
		}
	}
	if len(subApps) > 0 && ctx.subAppDecorations != nil {
		for _, d := range decorators {
			d.subApps = subApps
			*ctx.subAppDecorations = append(*ctx.subAppDecorations, d)
		}
	}
	return subApps, nil
}

// decorateSubApplications applies each recorded decorating trait to the trait
// sub-applications of its component, as the last step of the build. It runs
// after every trait of every component, so a decorator authored before the trait
// that creates a sub-application covers it as well as one authored after.
//
// The bundle's order is final by then, so a decorator must leave its
// applications exactly as they are. They are compared by pointer and position
// rather than by count, so a removal followed by an append is caught too, and
// by name: the NetworkPolicy synthesis has already named its objects after
// the applications (go-kure/launcher#734). The snapshot is a copy because a
// removal shifts the shared backing array in place. A sibling group member's
// application is not in the bundle, so its name is checked against the
// entries' (checkEntryApplications, go-kure/launcher#763).
func decorateSubApplications(decorations []subAppDecoration) error {
	for _, d := range decorations {
		names := snapshotEntryAppNames(d.entries)
		for _, subApp := range d.subApps {
			// What belongs to the application and to no component is no
			// component's to decorate.
			if isApplicationScoped(subApp.Config) {
				continue
			}
			prev := slices.Clone(d.bundle.Applications)
			prevNames := make([]string, len(prev))
			for i, a := range prev {
				prevNames[i] = a.Name
			}
			subAppName := subApp.Name
			configBefore := subApp.Config
			if err := d.handler.Apply(&d.trait, subApp, d.bundle); err != nil {
				return &TransformError{
					Message: fmt.Sprintf("component %q trait %q on sub-application %q", d.component, d.trait.Type, subAppName),
					Cause:   err,
				}
			}
			if d.pods != nil && configReplaced(configBefore, subApp.Config) {
				d.pods.record(subApp, configBefore, d.owner, d.trait, d.policy)
			}
			if !slices.Equal(prev, d.bundle.Applications) || !slices.EqualFunc(prev, prevNames, func(a *stack.Application, name string) bool { return a.Name == name }) {
				return &TransformError{Message: fmt.Sprintf(
					"component %q trait %q changed the bundle's applications while decorating sub-application %q; %s",
					d.component, d.trait.Type, subAppName, subAppDecoratorContract)}
			}
			if err := checkEntryApplications(d.entries, names, d.bundle, d.component, d.trait.Type, entryAppStep{decorating: subAppName}); err != nil {
				return err
			}
		}
	}
	return nil
}

// --- Helpers ---

// resolveCapability merges capability rendering into trait properties (rendering as
// defaults, OAM inline values win), recursively into nested objects
// (mergeRenderedProperties, go-kure/launcher#750). An authored null, typed nil
// included, is absent (the null contract, isNullValue), so it does not displace a
// rendering value for its key (go-kure/launcher#742). Tries the scoped key, falls back to the bare
// type key. Returns (trait, "", false) on no match; otherwise (possibly merged
// trait, matched key, true) — a match with empty Rendering still counts as consumed.
// The rendering is copied with its Go types kept (copyRendering), which relies on
// TransformWithPolicy having checked it (checkCapabilityRenderings).
//
// rec is the trait's entry in the provenance report, nil when none is wanted. With a
// match that has a rendering it holds every leaf of the merged properties by source;
// with no match, or a match with no rendering, every leaf is authored.
func resolveCapability(trait Trait, capabilities map[string]CapabilityBinding, rec *ownerRecorder) (Trait, string, bool) {
	if len(capabilities) == 0 {
		rec.authored(trait.Properties)
		return trait, "", false
	}
	key := buildCapabilityKey(trait)
	cap, ok := capabilities[key]
	matchedKey := key
	if !ok {
		cap, ok = capabilities[trait.Type]
		matchedKey = trait.Type
	}
	if !ok {
		rec.authored(trait.Properties)
		return trait, "", false
	}
	if len(cap.Rendering) == 0 {
		rec.authored(trait.Properties)
		return trait, matchedKey, true
	}

	result := trait
	rendered := copyRendering(cap.Rendering)
	rec.bind(matchedKey, cap.detail)
	rec.seedCapability(rendered)
	result.Properties = mergeRenderedProperties(rendered, trait.Properties, rec, "")
	return result, matchedKey, true
}

// mergeRenderedProperties merges authored over rendered key by key, recursing where
// both hold an object (map[string]any), so an authored nested key overrides only
// that key and the rendering's sibling keys are kept (go-kure/launcher#750). An
// authored null, typed nil included (isNullValue), over a rendered key is absent at
// any depth and keeps the rendered value; under a key the rendering lacks it is left
// as authored. Any other authored value, a list included, replaces the rendered one
// whole, as does an object over a rendered null (a typed nil map included) or over a
// rendered object of another Go type (map[string]string). rendered must be the
// caller's own copy: its top level is written into and returned, and each nested
// object is cloned before it is written into. authored is never mutated.
//
// rec, seeded with the rendering's leaves by the caller (nil for none), is brought in
// line with each step: an authored value that replaces records its leaves as
// authored, a skipped null records nothing, and a recursion closes on its object.
// path is the address of rendered within the trait's properties, built only when rec
// is set.
func mergeRenderedProperties(rendered, authored map[string]any, rec *ownerRecorder, path string) map[string]any {
	for k, v := range authored {
		r, has := rendered[k]
		if has && isNullValue(v) {
			continue
		}
		kp := ""
		if rec != nil {
			kp = joinPath(path, k)
		}
		if rm, ok := r.(map[string]any); ok && rm != nil {
			if am, ok := v.(map[string]any); ok {
				// Cloned before it is written into: copyRendering keeps an object the
				// rendering shares between two keys shared, and an override of one
				// must not reach the other.
				merged := mergeRenderedProperties(maps.Clone(rm), am, rec, kp)
				rendered[k] = merged
				rec.recursed(kp, merged)
				continue
			}
		}
		rendered[k] = v
		rec.replace(kp, v, Source{Kind: SourceAuthored})
	}
	return rendered
}

// applyComponentCapabilityDefaults returns props with each key d lists that props
// leaves unauthored (absent, or a null as isNullValue reads it) taken from the rendering of the
// capability d names: the component counterpart of resolveCapability's "rendering
// as defaults, inline wins", restricted to the listed keys. The key is recorded as
// consumed when the profile binds it, whether or not a value was copied, as a trait's
// matched key is. props is never mutated: a copy is returned when a value is filled,
// and the filled values are deep copies that keep their Go types, so no component
// shares a value with the profile and an integer stays an integer. A filled value
// that is not a property value (checkRenderedValue) is an error, never shared
// instead; TransformWithPolicy refuses one before this runs (checkCapabilityRenderings).
// The schema's key groups are checked for shape first (checkObjectGroups),
// each filled value is then validated against the component's schema
// (validateCapabilityFill), and the merged properties against its top-level
// exclusive groups.
func (t *Transformer) applyComponentCapabilityDefaults(d ComponentCapabilityDefaults, props map[string]any, ctx TransformContext, rec *ownerRecorder) (map[string]any, error) {
	key, keys := d.CapabilityDefaults()
	binding, ok := ctx.Capabilities[key]
	if !ok {
		return props, nil
	}
	if ctx.consumedCapabilities != nil {
		ctx.consumedCapabilities[key] = struct{}{}
	}
	fill := map[string]any{}
	for _, k := range keys {
		if v, authored := props[k]; authored && !isNullValue(v) {
			continue
		}
		if v, has := binding.Rendering[k]; has && !isNullValue(v) {
			fill[k] = v
		}
	}
	if len(fill) == 0 {
		return props, nil
	}
	// A malformed group is the schema's error, reported before any the filled
	// values have.
	p, declares := d.(PropertySchemaProvider)
	if declares {
		if err := checkObjectGroups(p.PropertySchema(), topGroups(d), "properties"); err != nil {
			return nil, withCapability(key, errors.Wrapf(err, "capability %q defaults", key))
		}
	}
	for _, k := range slices.Sorted(maps.Keys(fill)) {
		if err := checkRenderedValue(fill[k], map[propertyCopyKey]bool{}); err != nil {
			return nil, withCapability(key, errors.Wrapf(err, "capability %q defaults: rendering key %q", key, k))
		}
	}
	copied := copyRendering(fill)
	if err := t.validateCapabilityFill(d, key, copied); err != nil {
		return nil, err
	}
	out := maps.Clone(props)
	if out == nil {
		out = make(map[string]any, len(fill))
	}
	maps.Copy(out, copied)
	// A filled key may join an authored key of the same exclusive group. The
	// merged properties are held to the bound the authored ones were held to:
	// at most one.
	if declares {
		if err := checkExclusive(exclusiveProperties(d), p.PropertySchema(), out, false, "properties", ""); err != nil {
			return nil, withCapability(key, errors.Wrapf(err, "capability %q defaults", key))
		}
	}
	if rec != nil {
		for k, v := range copied {
			rec.replaceCapability(joinPath("", k), v, key, binding.detail)
		}
	}
	return out, nil
}

// documentProperties returns props as a parsed document would hold them. A rule
// may build a property of typed Go values (an API struct, a typed slice), which a
// decode reads through its JSON; a filler reads maps and lists only and would
// pass over them. It returns props itself when nothing is typed, and keeps a
// value that has no JSON, for the handler to refuse.
func documentProperties(props map[string]any) map[string]any {
	// Encoding refuses a value that holds itself, so the walk below ends.
	if _, err := json.Marshal(props); err != nil {
		return props
	}
	out, changed := documentValue(props)
	if m, ok := out.(map[string]any); ok && changed {
		return m
	}
	return props
}

// documentValue is documentProperties for one value, which has a JSON encoding.
// The second result reports that the value was converted.
func documentValue(v any) (any, bool) {
	switch x := v.(type) {
	case nil, time.Time:
		return v, false
	case map[string]any:
		var out map[string]any
		for k, item := range x {
			if converted, changed := documentValue(item); changed {
				if out == nil {
					out = maps.Clone(x)
				}
				out[k] = converted
			}
		}
		if out == nil {
			return v, false
		}
		return out, true
	case []any:
		var out []any
		for i, item := range x {
			if converted, changed := documentValue(item); changed {
				if out == nil {
					out = slices.Clone(x)
				}
				out[i] = converted
			}
		}
		if out == nil {
			return v, false
		}
		return out, true
	}
	switch reflect.ValueOf(v).Kind() {
	case reflect.Struct, reflect.Pointer, reflect.Map, reflect.Slice, reflect.Array:
	default:
		return v, false
	}
	data, err := json.Marshal(v)
	if err != nil {
		return v, false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var out any
	if err := decoder.Decode(&out); err != nil {
		return v, false
	}
	return out, true
}

// fillComponentCapabilities runs a component's nested capability filler. With the
// report on, the filler gets a call-local consumed set, so the keys it read are
// told apart from every other step's in the transform-wide set, and the report
// takes the leaves the call added or changed as capability values. The engine
// does not see which read produced which value, so the Ref names the one key read,
// or the sorted keys joined by ",".
func fillComponentCapabilities(f ComponentCapabilityFiller, props map[string]any, component string, ctx TransformContext, rec *ownerRecorder) (map[string]any, error) {
	var classes []ClassResolution
	lctx := ctx.loweringContext()
	lctx.defaulted = &classes
	props = documentProperties(props)
	var before propIndex
	reads := map[string]struct{}{}
	if rec != nil {
		before = indexOf(props)
		lctx.consumed = reads
	}
	filled, err := f.FillCapabilityDefaults(props, lctx)
	if err != nil {
		return nil, err
	}
	if ctx.classResolutions != nil {
		for _, c := range classes {
			c.Component = component
			*ctx.classResolutions = append(*ctx.classResolutions, c)
		}
	}
	if rec == nil {
		return filled, nil
	}
	if ctx.consumedCapabilities != nil {
		maps.Copy(ctx.consumedCapabilities, reads)
	}
	// A filler that read no capability and took a default class filled from
	// the classes.
	source := Source{Kind: SourceCapability, Ref: strings.Join(slices.Sorted(maps.Keys(reads)), ",")}
	if len(reads) == 0 && len(classes) > 0 {
		source = Source{Kind: SourceClass, Detail: string(ClassDefaulted)}
	}
	rec.nestedFill(before, filled, source)
	return filled, nil
}

// CapabilityValidated reports whether EvaluateProfile validates a rendering of
// capability type typeName: the trait handler registered for it, else the trait
// lowering rule, implements ValidateAndApplyDefaults, or the type is not built in
// and has a CapabilityDefinition, whose schema EvaluateProfile applies, alone for
// a type with neither a handler nor a rule. With no handler, rule, or applicable
// definition, EvaluateProfile passes the binding through unchecked.
func (t *Transformer) CapabilityValidated(typeName string) bool {
	vad, def := t.capabilityValidators(typeName)
	return vad != nil || def != nil
}

// validateCapabilityFill checks the values applyComponentCapabilityDefaults is about
// to fill against the component's own PropertySchema, and writes back each value
// as validation normalized it, as authored validation does (go-kure/launcher#751).
// EvaluateProfile validates a binding through the trait handler or trait lowering
// rule of its type, or the CapabilityDefinition of a type that is not built in. Their
// schema can differ from the component's, so the component's schema decides. A
// component that declares no schema relies on that check alone, and the fill is
// refused when nothing validates the rendering (CapabilityValidated,
// go-kure/launcher#772).
func (t *Transformer) validateCapabilityFill(d ComponentCapabilityDefaults, key string, fill map[string]any) error {
	p, ok := d.(PropertySchemaProvider)
	if !ok {
		typeName, _, _ := strings.Cut(key, ".")
		if t.CapabilityValidated(typeName) {
			return nil
		}
		return withCapability(key, errors.Errorf("capability %q defaults: nothing validates rendering keys %q: the component handler declares no PropertySchema, and no trait handler or trait lowering rule for Trait Kind %q validates the rendering (none implements ValidateAndApplyDefaults, and no CapabilityDefinition applies to it); implement PropertySchemaProvider on the component handler, or ValidateAndApplyDefaults on the trait",
			key, slices.Sorted(maps.Keys(fill)), typeName))
	}
	schema := p.PropertySchema()
	for _, k := range slices.Sorted(maps.Keys(fill)) {
		field, declared := schema[k]
		if !declared {
			return withCapability(key, errors.Errorf("capability %q defaults: rendering key %q is not a property the component declares (allowed: %s)", key, k, declaredFields(schema)))
		}
		normalized, err := validatePropertyValue(field, fill[k], "properties."+k)
		if err != nil {
			return withCapability(key, errors.Wrapf(err, "capability %q defaults", key))
		}
		fill[k] = normalized
	}
	return nil
}

// checkCapabilityRenderings refuses a capability binding whose rendering holds a value
// that is not a property value (checkRenderedValue): a null below the top level,
// NaN or ±Inf, or a Go type other than a string, boolean, number, list or
// string-keyed object. Both merge sites (resolveCapability and
// applyComponentCapabilityDefaults) copy a rendering with copyRendering, which keeps
// Go types but cannot copy such a value, so the check runs once, for every binding,
// before anything is built (go-kure/launcher#756). A null top-level value is not
// refused: it reads as absent (isNullValue).
func checkCapabilityRenderings(capabilities map[string]CapabilityBinding) error {
	for _, key := range slices.Sorted(maps.Keys(capabilities)) {
		rendering := capabilities[key].Rendering
		for _, k := range slices.Sorted(maps.Keys(rendering)) {
			if isNullValue(rendering[k]) {
				continue
			}
			if err := checkRenderedValue(rendering[k], map[propertyCopyKey]bool{}); err != nil {
				return withCapability(key, errors.Wrapf(err, "capability %q rendering key %q", key, k))
			}
		}
	}
	return nil
}

// copyRendering returns a deep copy of a rendering checkCapabilityRenderings
// accepted, keeping each value's Go type (copyRenderedValue): an int stays an int,
// and an int64 above 2^53 keeps its value. A nil value is kept as nil.
func copyRendering(rendering map[string]any) map[string]any {
	out := make(map[string]any, len(rendering))
	for k, v := range rendering {
		if v == nil {
			out[k] = nil
			continue
		}
		out[k] = copyRenderedValue(v)
	}
	return out
}

// buildCapabilityKey returns "<type>.<scope>" when the trait carries a non-empty
// scope property, or "<type>" otherwise. Resolution falls back to the bare type key.
func buildCapabilityKey(trait Trait) string {
	if scope, ok := trait.Properties["scope"].(string); ok && scope != "" {
		return trait.Type + "." + scope
	}
	return trait.Type
}

// postProcessFluxNamespace walks every bundle's own applications and calls
// SetFluxNamespace on any config that satisfies fluxNamespaceSettable, then
// moves the trait sub-applications those Flux objects read from their own
// namespace (moveFluxNamespaceInputs). It walks every bundle, not only the
// leaves: an ordered application's own bundle holds its generated sources,
// which are Flux objects too.
func postProcessFluxNamespace(cluster *stack.Cluster, owned []traitSubApps, ns string) {
	if cluster == nil || ns == "" {
		return
	}
	walkBundles(cluster.Node, func(bundle *stack.Bundle) {
		for _, app := range bundle.Applications {
			if setter, ok := app.Config.(fluxNamespaceSettable); ok {
				setter.SetFluxNamespace(ns)
			}
		}
	})
	moveFluxNamespaceInputs(owned, ns)
}

// walkBundles calls fn for every bundle reachable from node, a bundle before
// its children: the order their own applications are applied in.
func walkBundles(node *stack.Node, fn func(*stack.Bundle)) {
	if node == nil {
		return
	}
	if node.Bundle != nil {
		walkBundle(node.Bundle, fn)
	}
	for _, child := range node.Children {
		walkBundles(child, fn)
	}
}

func walkBundle(bundle *stack.Bundle, fn func(*stack.Bundle)) {
	if bundle == nil {
		return
	}
	fn(bundle)
	for _, child := range bundle.Children {
		walkBundle(child, fn)
	}
}

// walkLeafBundles calls fn for every leaf bundle reachable from node. It skips
// the own applications of a bundle that has children: the NetworkPolicy
// synthesis that uses it reads workloads, and an ordered application's own
// bundle holds only its generated sources (buildCluster).
func walkLeafBundles(node *stack.Node, fn func(*stack.Bundle)) {
	if node == nil {
		return
	}
	if node.Bundle != nil {
		walkLeafBundle(node.Bundle, fn)
	}
	for _, child := range node.Children {
		walkLeafBundles(child, fn)
	}
}

func walkLeafBundle(bundle *stack.Bundle, fn func(*stack.Bundle)) {
	if bundle == nil {
		return
	}
	if !bundle.IsUmbrella() {
		fn(bundle)
		return
	}
	for _, child := range bundle.Children {
		walkLeafBundle(child, fn)
	}
}

// warnDeprecatedTypes passes one warning per authored component, and per authored
// trait, whose type's registered handler or lowering rule declares
// ContractMetadata.Deprecated, in document order. It never fails the build and never
// changes the output.
func (t *Transformer) warnDeprecatedTypes(app *Application) {
	if t.warnHandler == nil {
		return
	}
	for _, comp := range app.Spec.Components {
		if md, ok := t.componentContract(comp.Type); ok && md.Deprecated {
			t.warnHandler(deprecationWarning(fmt.Sprintf("component %q: Component Kind %s", comp.Name, comp.Type), md.DeprecationMessage))
		}
		for _, trait := range comp.Traits {
			if md, ok := t.traitContract(trait.Type); ok && md.Deprecated {
				t.warnHandler(deprecationWarning(fmt.Sprintf("component %q: Trait Kind %s", comp.Name, trait.Type), md.DeprecationMessage))
			}
		}
	}
}

// componentContract returns the ContractMetadata of the handler or lowering rule
// registered for a Component Kind; a Kind is registered as one or the other.
func (t *Transformer) componentContract(typeName string) (ContractMetadata, bool) {
	if h, ok := t.componentHandlers[typeName].(ContractDescriber); ok {
		return h.ContractMetadata(), true
	}
	if r, ok := t.componentLoweringRules[typeName].(ContractDescriber); ok {
		return r.ContractMetadata(), true
	}
	return ContractMetadata{}, false
}

// traitContract is componentContract for a Trait Kind.
func (t *Transformer) traitContract(typeName string) (ContractMetadata, bool) {
	if h, ok := t.traitHandlers[typeName].(ContractDescriber); ok {
		return h.ContractMetadata(), true
	}
	if r, ok := t.traitLoweringRules[typeName].(ContractDescriber); ok {
		return r.ContractMetadata(), true
	}
	return ContractMetadata{}, false
}

func deprecationWarning(subject, message string) string {
	if message == "" {
		return subject + " is deprecated"
	}
	return subject + " is deprecated: " + message
}

// collectTraitTypes returns the unique Trait Kinds used across all components.
func collectTraitTypes(app *Application) []string {
	seen := make(map[string]bool)
	var types []string
	for _, comp := range app.Spec.Components {
		for _, trait := range comp.Traits {
			if !seen[trait.Type] {
				seen[trait.Type] = true
				types = append(types, trait.Type)
			}
		}
	}
	return types
}

// withEmittedTraitTypes returns authored followed by the emitted types it does not
// already hold, in sorted order. The output of a built-in trait-position rule is never in
// emitted: a rename such as expose to ingress is judged by the authored type, as the
// capture of authoredTraitTypes before lowering explains. The output of one that is not
// built in is (recordRuleTraits), so a trait document cannot reach a forbidden type.
func withEmittedTraitTypes(authored []string, emitted map[string]struct{}) []string {
	if len(emitted) == 0 {
		return authored
	}
	seen := make(map[string]bool, len(authored))
	for _, t := range authored {
		seen[t] = true
	}
	extra := make([]string, 0, len(emitted))
	for t := range emitted {
		if !seen[t] {
			extra = append(extra, t)
		}
	}
	sort.Strings(extra)
	return append(append([]string(nil), authored...), extra...)
}

// canonicalCapabilityEntry returns s with its version in the canonical form of the key a
// model's Trait Kind is registered under (TypeID.Canonical, as Model.Key), so x@v1 and
// x@v1.0.0 are one entry. A plain name, and a string that is not a valid identity, is
// returned as written.
func canonicalCapabilityEntry(s string) string {
	if !strings.Contains(s, "@") {
		return s
	}
	id, err := ValidateTypeIdentity(s)
	if err != nil {
		return s
	}
	return id.Canonical().String()
}

// capabilityKey returns s as the engine keeps the Trait Kind it names: a registered key as it
// is, a declared identity as its key (emittedKey, as for an emitted trait), then the canonical
// form of the version, so x@v1 and x@v1.0.0 are one string. A string that resolves to nothing
// stays as written. A list entry and a Trait Kind are compared through it.
func (t *Transformer) capabilityKey(s string) string {
	return canonicalCapabilityEntry(emittedKey(t.traitTypes, t.isTraitKey, s))
}

// capabilityEntryReadsAsAKey reports whether a registered trait key reads, through capabilityKey,
// as entry does. The matcher compares in that form, so such an entry matches that key's Trait
// Kinds whatever the spelling of the entry or of the key, and is no ambiguity to refuse.
func (t *Transformer) capabilityEntryReadsAsAKey(entry string) bool {
	want := t.capabilityKey(entry)
	for key := range t.traitHandlers {
		if t.capabilityKey(key) == want {
			return true
		}
	}
	for key := range t.traitLoweringRules {
		if t.capabilityKey(key) == want {
			return true
		}
	}
	return false
}

// capabilityEntryVersionIsValid reports whether entry has no version, or one that is a version.
// The resolver reports an ambiguous name before it reads the version, so an entry whose version
// is none is no identity and stays an unmatched string.
func capabilityEntryVersionIsValid(entry string) bool {
	_, version, hasVersion := strings.Cut(entry, "@")
	if !hasVersion {
		return true
	}
	_, err := normalizeTypeVersion(version)
	return err == nil
}

// checkCapabilityEntries refuses a forbid, allow or require entry that would match no Trait Kind
// the engine keeps, so that a forbid entry would forbid nothing, with no message. Two kinds:
// an entry that names an identity-only Trait Kind any way but by its full identity (its short
// name, with or without a version, a qualified name with no version, its registered key where that
// is not its full identity, or a short name that it shares with another Kind), and an entry that
// is ambiguous between declared Trait Kinds (a short name two Kinds share, a qualified name with
// several versions), refused in the resolver's own words, as an author's ambiguous reference is.
// The same function that refuses an author's reference decides (typeIndex.resolve), so the two
// spellings cannot drift. An entry that reads as a registered key (capabilityEntryReadsAsAKey: as
// written, in the canonical form of the version, or the key spelled either way) is matched as that
// key and is never refused here for being ambiguous, and neither is one whose version is no
// version. An unknown name is left to
// enforceCapabilityConstraints as it was.
func (t *Transformer) checkCapabilityEntries(policy EnvironmentPolicy) error {
	if !t.traitTypes.declares() {
		return nil
	}
	for _, list := range []struct {
		name    string
		entries []string
	}{
		{"forbidden", policy.ForbiddenCapabilities()},
		{"allowed", policy.AllowedCapabilities()},
		{"required", policy.RequiredCapabilities()},
	} {
		for _, entry := range list.entries {
			_, err := t.traitTypes.resolve(entry)
			if errors.Is(err, ErrTypeReferenceAmbiguous) {
				if names := t.traitTypes.identityOnlyClaimants(entry); len(names) > 0 {
					err = t.traitTypes.identityRequiredFor(entry, names)
				} else if !t.capabilityEntryReadsAsAKey(entry) && capabilityEntryVersionIsValid(entry) {
					return withCapability(entry, NewPolicyRefusal(RefusalTraitCapability, fmt.Sprintf("%s capability entry is ambiguous: %v", list.name, err)))
				}
			}
			if errors.Is(err, ErrTypeIdentityRequired) {
				return withCapability(entry, NewPolicyRefusal(RefusalTraitCapability, fmt.Sprintf("%s capability entry names an identity-only Trait Kind: %v", list.name, err)))
			}
		}
	}
	return nil
}

// enforceCapabilityConstraints checks that the application's Trait Kinds satisfy the
// capability constraints from the active EnvironmentPolicy. The Kinds are the authored ones plus
// those a trait or component-position rule that is not built in wrote
// (withEmittedTraitTypes), so an emitted trait is forbidden, outside the allowed list, or counts toward
// required exactly as an authored one does. A list entry and a Trait Kind are compared as the
// engine keeps the Kind (capabilityKey): an entry that resolves to a declared Trait Kind acts
// as that Kind's registered key, so the full identity of a built-in trait acts as its plain
// name, and a forbid entry x@v1 acts on a trait keyed x@v1.0.0. An entry that resolves to
// nothing stays as written. A message names the string as it was written. Returns nil when all
// constraint slices are empty (which is always true for NoopPolicy).
func (t *Transformer) enforceCapabilityConstraints(traitTypes []string, policy EnvironmentPolicy) error {
	forbidden := policy.ForbiddenCapabilities()
	allowed := policy.AllowedCapabilities()
	required := policy.RequiredCapabilities()

	if len(forbidden) == 0 && len(allowed) == 0 && len(required) == 0 {
		return nil
	}

	used := make(map[string]bool, len(traitTypes))
	for _, typ := range traitTypes {
		used[t.capabilityKey(typ)] = true
	}

	if len(forbidden) > 0 {
		forbiddenSet := make(map[string]bool, len(forbidden))
		for _, f := range forbidden {
			forbiddenSet[t.capabilityKey(f)] = true
		}
		for _, typ := range traitTypes {
			if forbiddenSet[t.capabilityKey(typ)] {
				return withCapability(typ, NewPolicyRefusal(RefusalTraitCapability, fmt.Sprintf("capability %q is forbidden by environment policy", typ)))
			}
		}
	}

	if len(allowed) > 0 {
		allowedSet := make(map[string]bool, len(allowed))
		for _, a := range allowed {
			allowedSet[t.capabilityKey(a)] = true
		}
		for _, typ := range traitTypes {
			if !allowedSet[t.capabilityKey(typ)] {
				return withCapability(typ, NewPolicyRefusal(RefusalTraitCapability, fmt.Sprintf("capability %q is not in the allowed list", typ)))
			}
		}
	}

	for _, r := range required {
		if !used[t.capabilityKey(r)] {
			return withCapability(r, NewPolicyRefusal(RefusalTraitCapability, fmt.Sprintf("required capability %q is missing", r)))
		}
	}

	return nil
}
