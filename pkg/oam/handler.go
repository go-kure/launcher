package oam

import (
	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// ComponentHandler handles transformation of a specific OAM Component Kind
// into a kure ApplicationConfig.
//
// The component's properties belong to the caller. The caller must not change
// memory it handed over, a pointee inside the properties included, until it has
// used the result: the objects its ApplicationConfig generates.
type ComponentHandler interface {
	CanHandle(componentType string) bool
	ToApplicationConfig(component *Component, namespace string) (stack.ApplicationConfig, error)
}

// TraitHandler handles application of a specific OAM Trait Kind to a kure
// Application and Bundle. Apply mutates the application it is given and may
// append sub-applications to the bundle; it must not replace, remove or rename
// a component's application there, which the transform refuses: the
// NetworkPolicy synthesis finds a component's application by its name and then
// its pointer, so such a one would silently get no policy.
type TraitHandler interface {
	CanHandle(traitType string) bool
	Apply(trait *Trait, app *stack.Application, bundle *stack.Bundle) error
}

// SubApplicationDecorator is an optional interface for TraitHandlers whose Apply
// covers everything a component owns: prune-protection and force-replace, which
// set a delivery intent on the application (stack.Application.Delivery). When
// DecoratesSubApplications returns true, the engine also applies the trait to
// every sub-application the component's other traits appended to the bundle
// (a pvc trait's claim, an ingress trait's Ingress), whichever order the traits
// were authored in. That pass runs last in the build, after every trait of every
// component and the NetworkPolicy synthesis, and calls Apply with each
// sub-application in turn; Apply must not add, remove, replace, rename or
// reorder the bundle's applications there (the transform fails). Synthesized
// NetworkPolicies belong to no component's traits and are not decorated.
type SubApplicationDecorator interface {
	DecoratesSubApplications() bool
}

// CapabilityAware is an optional interface for TraitHandlers that require a
// matching ClusterProfile capability to produce correct output. If
// CapabilityRequired returns true and no capability resolves for the trait,
// the runtime returns ErrMissingCapability.
type CapabilityAware interface {
	CapabilityRequired() bool
}

// ComponentCapabilityDefaults is an optional interface for ComponentHandlers whose
// properties take defaults from a ClusterProfile capability. CapabilityDefaults names
// the capability key and the property keys it supplies. Before ToApplicationConfig,
// the engine copies each listed key the component does not author from that
// binding's rendering, so an authored value wins ("" included; an explicit null is
// absent). It reads only the listed keys, never the rest of the rendering, and
// records the key as consumed when the profile binds it. A component a lowering rule
// synthesized is skipped: its properties are the rule's own output, as a sealed
// trait's are. Each copied value is validated against the component's own
// PropertySchema, which must declare every listed key. A handler that declares no
// schema relies on EvaluateProfile, which validates the binding only through the
// trait handler or trait lowering rule of the key's type. Its fill is refused unless
// that handler or rule validates the rendering: it implements
// ValidateAndApplyDefaults, or the type is not built in and has a
// CapabilityDefinition, whose schema EvaluateProfile applies (go-kure/launcher#772).
type ComponentCapabilityDefaults interface {
	CapabilityDefaults() (key string, properties []string)
}

// ComponentCapabilityFiller is an optional interface for ComponentHandlers whose
// platform defaults ComponentCapabilityDefaults cannot supply: a value below the
// top level of their properties, or a claim's default StorageClass class, as the
// statefulset kind's volumeClaimTemplates entries and the persistentvolumeclaim
// kind take it (LoweringContext.DefaultStorageClass). FillCapabilityDefaults runs
// right after
// ComponentCapabilityDefaults and returns the properties ToApplicationConfig
// receives. It runs on every component, one a lowering rule synthesized included,
// so that a claim a rule or model builds takes the default class; lctx binds no
// capability for such a component. A value already in props stays, and a typed Go
// value a rule built is in props as the maps and lists of its JSON. On a kind component
// (ComponentObjectProvider) props no longer holds `objectName`, which the engine
// took out. It must not mutate props: it returns
// props itself when it fills nothing, and copies what it changes. It reads a
// binding only through lctx.Capability, which records the key as consumed, and a
// default class only through lctx.DefaultStorageClass, which the result reports;
// lctx carries nothing else. An error fails the component.
type ComponentCapabilityFiller interface {
	FillCapabilityDefaults(props map[string]any, lctx LoweringContext) (map[string]any, error)
}

// PropertySchemaProvider is an optional interface implemented by component and
// trait handlers that declare a schema for their user-facing properties. The
// downstream runtime's validator consumes these schemas (via Transformer.HandlerSchemas) to validate a
// component/trait's properties before the handler is invoked. Handlers that accept
// arbitrary keys declare an open field with PropertySchema.AdditionalProperties, and a
// field that maps a free key to a typed value with PropertySchema.AdditionalPropertiesSchema.
type PropertySchemaProvider interface {
	PropertySchema() map[string]PropertySchema
}

// ExclusivePropertiesProvider is an optional interface implemented by a handler or
// lowering rule whose top-level properties hold an "exactly one of" or "at most one
// of" rule: PropertySchema.Exclusive for the top level, which is a map with no node
// to carry it. Read only alongside PropertySchemaProvider, and published through
// HandlerSchemaSet.Exclusive.
type ExclusivePropertiesProvider interface {
	ExclusiveProperties() []ExclusiveGroup
}

// exclusiveProperties returns handler's top-level groups, nil when it declares none.
func exclusiveProperties(handler any) []ExclusiveGroup {
	if p, ok := handler.(ExclusivePropertiesProvider); ok {
		return p.ExclusiveProperties()
	}
	return nil
}

// AtLeastOnePropertiesProvider is an optional interface implemented by a handler or
// lowering rule whose top-level properties hold an "at least one of" rule:
// PropertySchema.AtLeastOne for the top level, which is a map with no node to carry
// it. Read only alongside PropertySchemaProvider, and published through
// HandlerSchemaSet.AtLeastOne.
type AtLeastOnePropertiesProvider interface {
	AtLeastOneProperties() []AtLeastOneGroup
}

// atLeastOneProperties returns handler's top-level at-least-one groups, nil when it
// declares none.
func atLeastOneProperties(handler any) []AtLeastOneGroup {
	if p, ok := handler.(AtLeastOnePropertiesProvider); ok {
		return p.AtLeastOneProperties()
	}
	return nil
}

// keyGroups are the key groups of one object: a schema node's, or those of a
// handler's top level, which is a map with no node to carry them. The kinds travel
// together so that no call site holds one and drops the other.
type keyGroups struct {
	exclusive  []ExclusiveGroup
	atLeastOne []AtLeastOneGroup
}

// topGroups returns the groups handler declares for its top level.
func topGroups(handler any) keyGroups {
	return keyGroups{exclusive: exclusiveProperties(handler), atLeastOne: atLeastOneProperties(handler)}
}

// groups returns the groups a schema node declares for its own keys.
func (s PropertySchema) groups() keyGroups {
	return keyGroups{exclusive: s.Exclusive, atLeastOne: s.AtLeastOne}
}

// ContractMetadata is optional registration metadata describing the contract a
// handler or lowering rule implements: its family, version, the ClusterProfile
// capability keys it requires, what it needs in the cluster beside the build's
// output, the capabilities it needs from the platform, and deprecation status.
// It is primarily a discovery/
// documentation surface — the engine does not enforce any of these fields
// (CapabilityAware.CapabilityRequired is what the engine actually enforces;
// RequiredCapabilityKeys here is declarative, for a consumer to introspect). It is
// read in four places: Version, which loweringRuleIdentity (lowering.go) uses to compose the
// "@<version>" suffix on Origin.Rule for a lowering rule that also implements
// ContractDescriber; Deprecated with DeprecationMessage, which the transform turns
// into one warning per authored component or trait of that type, through the
// Transformer's warning handler (never an error, never a change to the output); and
// PlatformNeeds, which the transform collects from the components that exist after
// lowering, and from their traits, into PolicyResult.PlatformNeeds (a report, never an
// error); and
// Level, which Transformer.TypeCatalog reads into the type listing a client shows.
// Nothing else on this struct is read or enforced by the engine.
type ContractMetadata struct {
	// Family is the contract family this handler/rule belongs to, e.g. "webservice".
	Family string
	// Version is the contract version within Family, e.g. "v1alpha1".
	Version string
	// RequiredCapabilityKeys lists the ClusterProfile capability keys ("<type>" or
	// "<type>.<scope>", see buildCapabilityKey) an entity of this contract needs in
	// the profile to produce correct output.
	RequiredCapabilityKeys []string
	// Prerequisites lists what must be in place in the target cluster, or beside
	// it, for the output to work once applied: an operator, a CRD, an object the
	// output names and does not create. The build runs offline and checks none
	// of them; a consumer can read them, for example to check a cluster before
	// the first apply. nil when the contract declares none, which does not mean
	// it needs none: a contract whose output is a CRD's object needs that CRD
	// and its controller whether it lists them or not.
	Prerequisites []ContractPrerequisite
	// PlatformNeeds lists the capabilities the platform must serve for the
	// output of an entity of this contract to work, each as a name and never as
	// an installation: the consumer chooses how a need is met. The built-in
	// kinds that emit custom resources name the API group of those resources,
	// for example "postgresql.cnpg.io". Unlike Prerequisites, which is text for
	// a reader, a need is a name a consumer can match, and it lists only
	// capabilities, never an object or a Secret. Nothing enforces it: the
	// build runs offline and fails on no unmet need. A consumer that wants what
	// one application needs reads PolicyResult.PlatformNeeds, which reports the
	// needs of the components that exist after lowering and of their traits; this
	// field, read through HandlerContracts, is for discovery and for a lowering
	// rule, whose own declaration is the superset of what it may emit; a
	// component handler whose needs depend on a component's properties also
	// implements ComponentPlatformNeeds, which the report reads in its place. nil
	// when the contract declares none, which does not mean it needs none. A
	// built-in kind or trait that emits a custom resource declares its group
	// whether or not any platform provides it; one of a base group declares none:
	// core Kubernetes, and Flux, through which a launcher package is delivered
	// (go-kure/launcher#2035, and for traits go-kure/launcher#2036).
	PlatformNeeds []PlatformNeed
	// Readiness lists, for each kind of resource an entity of this contract
	// provides, how a reader judges that the resource is ready: the status
	// condition or field that signals it, and whether a generic health check can
	// judge the kind. The engine reads none of it and nothing enforces it; a
	// consumer reads it, for example to decide which kinds need a
	// resource-specific readiness rule. nil when the contract declares none,
	// which does not mean its resources are ready at once or need no waiting. An
	// empty non-nil slice reads the same as nil.
	Readiness []ContractReadiness
	// Level says whether the type is a base type, one a component handler builds
	// directly, or a composite type, one a lowering rule builds from
	// components of other types (LevelBase, LevelComposite). Transformer.TypeCatalog
	// publishes it beside the type's qualified name, so a client can show both.
	// Empty for a policy and for a built-in trait (a registered trait may state
	// one), and for a type that does not say.
	Level TypeLevel
	// Deprecated marks the contract as deprecated.
	Deprecated bool
	// DeprecationMessage is guidance shown when Deprecated is true (e.g. pointing at
	// a replacement contract). May be "" even when Deprecated is true.
	DeprecationMessage string
}

// TypeLevel is the level of a Component Kind (ContractMetadata.Level).
type TypeLevel string

const (
	// LevelBase is a Component Kind a component handler builds: the handler turns the
	// component into its objects directly and composes no other Component Kind.
	// The kind-named ones, those named for one product kind, manifests,
	// helmtemplate and the component definitions (go-kure/launcher#1871). Each
	// Kind states its own level; one another program registers may state none.
	LevelBase TypeLevel = "base"
	// LevelComposite is a type a component lowering rule builds: the rule
	// turns the component into components of other types, which are built in
	// turn, and may set values of its own on them. The built-in lowering rules
	// (webservice, postgresql, tls-certificate and the other derived-defaults
	// types) and the configuration models.
	LevelComposite TypeLevel = "composite"
)

// ContractPrerequisite is one entry of ContractMetadata.Prerequisites. Every
// field is text for a reader; none is parsed.
type ContractPrerequisite struct {
	// Name says what must be in place, e.g. "CloudNativePG operator".
	Name string
	// Version is the version it must be at, e.g. "1.26 or later"; "" when any
	// version will do or the prerequisite has none.
	Version string
	// When says which use of the entity needs it, e.g. "backup or recovery
	// set"; "" when every use does.
	When string
}

// PlatformNeed is one entry of ContractMetadata.PlatformNeeds.
type PlatformNeed struct {
	// Capability names what the platform must serve, e.g. the API group
	// "postgresql.cnpg.io". It names no installation and no version.
	Capability string
	// When says which use of the entity needs it, as text for a reader that
	// nothing parses, e.g. "backup or recovery set"; "" when every use does.
	When string
	// Kinds lists, as group/version/Kind, every object of Capability the entity
	// can write. A built-in trait states them. Of a need without a When,
	// Transformer.CanFill asks for them and pkg/oam/jsonschema publishes them.
	Kinds []string
}

// ContractReadiness is one entry of ContractMetadata.Readiness: one kind of
// resource the entity provides, and how a reader judges that it is ready. Every
// field is text or an enum for a reader; the engine parses and checks none of it.
//
// Declare exactly one of Condition or Field, with Value only alongside Field. The
// exception is a kind that gives no signal of its own: set Generic to
// GenericCannotJudge and leave Condition and Field empty. A record with an empty
// Kind declares nothing.
type ContractReadiness struct {
	// Group and Kind identify the resource; an empty Group is the core group.
	Group string
	Kind  string
	// NamePattern says how the resource is named, as text for a reader, e.g. "the
	// component name" or "<component>-pooler". It is not parsed.
	NamePattern string
	// Condition is the status condition type that reads "True" when the resource
	// is ready, e.g. "Ready". "" when readiness is signalled by Field.
	Condition string
	// Field is a status field path that signals readiness, e.g. "status.phase",
	// and Value is what it holds when the resource is ready, e.g. "Healthy". Both
	// are "" when readiness is signalled by Condition.
	Field string
	Value string
	// Generic says whether a generic health check can judge this kind at all.
	Generic GenericReadiness
}

// GenericReadiness says whether a generic health check, one that knows no
// resource-specific rule, can judge a kind's readiness.
type GenericReadiness string

const (
	// GenericUndeclared means the entity does not say.
	GenericUndeclared GenericReadiness = ""
	// GenericJudges asserts that a reader which treats a status condition of type
	// "Ready" with status "True" as ready, and applies no other rule, reaches the
	// right answer for this kind. Set it only on a record whose signal is
	// Condition "Ready".
	GenericJudges GenericReadiness = "judges"
	// GenericCannotJudge means the kind needs a resource-specific rule.
	GenericCannotJudge GenericReadiness = "cannot-judge"
)

// ContractDescriber is an optional interface implemented by component, trait and
// policy handlers and lowering rules that declare contract metadata: family,
// version, required capability keys, prerequisites, platform needs, readiness, and deprecation info. Queryable at
// registration time alongside PropertySchema(), through
// Transformer.HandlerContracts() — the HandlerSchemas-shaped accessor covering all
// six registries a Component, Trait or Policy Kind can be claimed by (the three
// handler maps and the three lowering-rule maps; see HandlerSchemas' own comments
// for why the lowering-rule registries must be included, not just the dispatchable
// maps). Metadata rides the existing registration mechanism — there is no separate
// contract registry. Consumers: schema publication, artifact provenance in a
// downstream consumer, deprecation tooling. A lowering rule that also implements
// ContractDescriber has its Version folded into the lowering-rule identity
// Origin.Rule records (lowering.go), e.g. "trait/expose@v1alpha1", once: a Kind
// whose key already ends in it, a model's `name@version`, takes no second suffix.
// Every built-in handler and rule implements it (go-kure/launcher#789), and so do a
// configuration model's rule and a component definition's handler
// (go-kure/launcher#1871).
type ContractDescriber interface {
	ContractMetadata() ContractMetadata
}

// ComponentPlatformNeeds is an optional interface for a ComponentHandler whose
// platform needs depend on the properties of the component, which the static
// ContractMetadata.PlatformNeeds cannot say: a Cluster needs the Barman Cloud
// API only when it names that plugin. PolicyResult.PlatformNeeds reads
// PlatformNeedsFor, in place of the handler's static list, for each component
// of that type in the lowered application. It must not mutate the component,
// and it reports a need it cannot tell for sure as the static list would.
// ContractMetadata.PlatformNeeds stays the declaration published for discovery.
type ComponentPlatformNeeds interface {
	PlatformNeedsFor(component *Component) []PlatformNeed
}

// TraitPlatformNeeds is ComponentPlatformNeeds for a TraitHandler whose platform
// needs depend on the trait: the secret trait needs the External Secrets API
// only when it writes an ExternalSecret. PolicyResult.PlatformNeeds reads
// PlatformNeedsForTrait, in place of the handler's static list, for each trait
// of that type that is applied, given the trait as Apply receives it, its
// classes resolved (Trait.Class). It must not mutate the trait, and it reports a
// need it cannot tell for sure as the static list would.
// ContractMetadata.PlatformNeeds stays the declaration published for discovery.
type TraitPlatformNeeds interface {
	PlatformNeedsForTrait(trait Trait) []PlatformNeed
}

// TraitRequiredClass is an optional interface of a TraitHandler that takes a
// class only for some traits, and cannot do without it then: an `httproute` that
// names its Gateway itself takes none, and gets no default and no line in the
// class report. Without it every class property of a trait is resolved, and one
// with no class to take is left out. It must not mutate the properties.
type TraitRequiredClass interface {
	// RequiredClass returns the class property the trait with these properties
	// needs a class for, or "" where it takes no class. The build fails where
	// the profile has none to give that property.
	RequiredClass(properties map[string]any) string
}

// ComponentNamed is an optional interface for trait/component sub-app
// ApplicationConfig types that expose the OAM component they were emitted for.
// Consumers use it to attribute each emitted resource to its owning component
// (e.g. a provenance label) without re-deriving the component from sub-app names.
// ComponentName returns the raw component name, which may exceed the 63-character
// label-value limit; a consumer writing it into a label or selector passes it
// through ComponentLabelValue.
type ComponentNamed interface {
	ComponentName() string
}

// ApplicationNameSetter is an optional interface for component ApplicationConfig
// types that build a name out of the OAM application they belong to, so that the
// name differs when two differently named applications each have a component of
// the same name (a helmtemplate component's hook-group child layouts). The name
// carries no namespace: two applications with one name get the same. The
// transform calls SetApplicationName once, right after ToApplicationConfig and
// before policy and traits, with the name of the document it transforms — the
// name the application's bundle carries. A config built directly, outside a
// transform, is never told one.
type ApplicationNameSetter interface {
	SetApplicationName(name string)
}

// HookGroupNamePrefixProperty is the component property an author writes the
// prefix of a component's hook-group layout names in (NameRoleHookGroup).
const HookGroupNamePrefixProperty = "hookGroupNamePrefix"

// HookGroupNamePrefixSetter is an optional interface for component
// ApplicationConfig types whose layout is split into hook-group layouts named
// "<prefix>-<NN>-<phase>" (a helmtemplate component). The transform resolves the
// prefix once per component under NameRoleHookGroup, right after
// SetApplicationName: the prefix the config says its author wrote
// (AuthoredHookGroupNamePrefix), else the answer of TransformContext.Naming,
// else the default "<application>-<component>". It calls SetHookGroupNamePrefix
// with a prefix that is not the default, and not at all for the default, which
// the config builds itself. A prefix it is handed is used as written: the
// config never shortens it, and refuses a layout name built from it that
// cannot be a Flux Kustomization's (HookGroupNameChecker says where). A config
// built directly, outside a transform, is never handed one.
type HookGroupNamePrefixSetter interface {
	// AuthoredHookGroupNamePrefix returns the prefix the author wrote and
	// whether the author wrote one: a present empty string is an authored
	// prefix, and refused.
	AuthoredHookGroupNamePrefix() (prefix string, authored bool)
	SetHookGroupNamePrefix(prefix string)
}

// HookGroupNameChecker is an optional interface for a HookGroupNamePrefixSetter
// config that can say, before its layout is built, whether a hook-group name
// built from its prefix is refused. The transform calls CheckHookGroupNames
// once per component, after the environment policy (Enforceable.ApplyPolicy)
// and the component's post-policy steps, and fails with what it returns.
//
// The names exist only once the chart is rendered, and the transform renders
// nothing itself: a helmtemplate config renders in ApplyPolicy, to hold the
// rendered objects to the policy. The transform always applies one, the
// default NoopPolicy when TransformContext.Policy is nil, so in a transform the
// chart is rendered by the time of the call and an over-long name fails the
// transform. The config still refuses the name itself when its layout is built
// (AugmentLayout), which is what a config built directly meets, and a prefix
// set on a config after its transform.
type HookGroupNameChecker interface {
	// CheckHookGroupNames returns the refusal of a hook-group name built from
	// the config's prefix, a *HookGroupNameError for one that is too long, and
	// nil while the config has not rendered its chart. It renders nothing.
	CheckHookGroupNames() error
}

// LayoutKustomizationNameProperty is the component property an author writes
// the name of the Flux Kustomization of a component's own layout in
// (NameRoleLayout).
const LayoutKustomizationNameProperty = "layoutKustomizationName"

// LayoutKustomizationNameSetter is an optional interface for component
// ApplicationConfig types the base library's walker gives a layout of their
// own (a helmtemplate component), which its Flux integration under per-layout
// placement gives a Kustomization named "<unit>-<layout name>". The transform
// resolves the name once per component under NameRoleLayout, where it builds
// the bundle holding the component: the name the config says its author wrote
// (AuthoredLayoutKustomizationName), else the answer of
// TransformContext.Naming, else the default "<bundle>-<component>", the bundle
// as launcher named it. It calls SetLayoutKustomizationName with an authored or
// hook-given name only: the default is the base library's own, which it
// shortens past 63 characters by its own rule. A name it is
// handed is set on the layout (ManifestLayout.KustomizationName) and nowhere
// else. A config built directly, outside a transform, is never handed one.
type LayoutKustomizationNameSetter interface {
	// AuthoredLayoutKustomizationName returns the name the author wrote and
	// whether the author wrote one: a present empty string is an authored name,
	// and refused.
	AuthoredLayoutKustomizationName() (name string, authored bool)
	SetLayoutKustomizationName(name string)
}

// ServiceAccountNamer is an optional interface for component ApplicationConfig
// types. name is the ServiceAccount the component's pods run as: the authored
// `serviceAccountName`, or "" when none was authored — no pod kind generates a
// per-component account (go-kure/launcher#702), so such pods run as the
// namespace's `default` account. A role rule that generates one hands its pod
// member that account's name, so the member answers it. runsPods reports
// whether the config runs pods at all; a wrapper that forwards the interface (a
// trait decorator, a sibling group) reports false when nothing it wraps does. Traits that bind RBAC or
// other identity to the workload (the rbac trait's RoleBinding subject) read
// this instead of assuming the component name, so an authored
// serviceAccountName is honoured end to end and a pod without one is refused.
type ServiceAccountNamer interface {
	ServiceAccountName() (name string, runsPods bool)
}

// RenderedObjects is what a component's config renders, for a trait that checks
// what it writes beside the component against it.
type RenderedObjects struct {
	// Objects are the component's objects, as copies the caller may keep.
	Objects []*client.Object
	// Sensitive says that a secret value took part in the render, so a name, a
	// kind or a namespace among Objects may come from one: a refusal quotes none.
	Sensitive bool
}

// ObjectRenderer is an optional interface for component ApplicationConfig types
// whose objects are the author's own (`manifests`, `helmtemplate`), so that their
// namespaces and accounts are not ones launcher wrote. The `networkpolicy`,
// `rbac`, `ingress` and `httproute` traits read it (go-kure/launcher#2125). ok is
// false when the config is not one; a trait decorator, which replaces the config,
// forwards it.
type ObjectRenderer interface {
	RenderedObjects() (rendered RenderedObjects, ok bool, err error)
}

// LayoutAugmentationCoverage is an optional interface for ApplicationConfig
// types that also implement kure's layout.LayoutAugmenter. It answers, for a
// consumer that never constructs or walks a layout.ManifestLayout (e.g.
// pkg/cmd/kurel's flat-YAML build path): would skipping AugmentLayout lose
// anything? true only when Generate's own output is already a complete
// superset of what AugmentLayout adds — e.g. a helmtemplate component, whose
// AugmentLayout only repartitions Generate's flat union into hook-ordered
// child layouts and adds nothing new. false, or this interface being absent
// altogether, is the fail-closed default: it means AugmentLayout adds
// something Generate's own output does not already contain — e.g. an object
// that Generate's output references but never emits itself. A
// LayoutAugmenter implementation that does not also implement this interface
// is always treated as false: an augmenter a consumer doesn't know the
// coverage of must never be assumed safe to skip.
type LayoutAugmentationCoverage interface {
	GenerateCoversAugmentLayout() bool
}

// SensitiveRenderer is an optional interface for a component config whose
// objects can repeat a sensitive value, as those of a helmtemplate chart
// rendered with secretValues can (go-kure/launcher#1784). A check quotes what it
// refuses, so each of these reports a refusal or a warning over such a config's
// objects as it is only when it reads the same without the sensitive values:
//
//   - the transform's ownership wrapper, for its own checks: otherwise the
//     object's name and the cause are withheld, and the error keeps its type or
//     class;
//   - CheckInDocumentCollisions and WarnForcedVolumes, over an inventory
//     GenerateApplications returned: otherwise the object's name is withheld.
//
// A trait decorator's refusal is not compared: the ownership wrapper withholds
// every error of the wrapped config's Generate that the config's own Generate
// does not return in the same words, and its type with it. Where it does, the
// wrapper returns the config's own error, not the decorator's.
//
// The transform reads it on the config the component's handler returns, before
// any trait wraps it, so a decorator forwards nothing. A trait's
// sub-applications do not take it. A sibling group asks it of each member for the
// member's own failures and for the two refusals that name an object of a member
// (go-kure/launcher#2025), and is one itself: it renders without sensitive values
// what its members render without them, for the ownership wrapper and the two
// checks over an inventory (go-kure/launcher#2034).
type SensitiveRenderer interface {
	// RenderWithoutSensitiveValues reports whether sensitive values are part of
	// the config's output and, if so, returns the objects it yields without
	// them, in the order Generate returns its own. objects is nil when it yields
	// none that way, a failure to make them included. The caller may change the
	// objects: no other call returns them.
	RenderWithoutSensitiveValues() (objects []client.Object, sensitive bool)
}

// EndpointProvider is an optional ComponentHandler or ComponentLoweringRule interface: it
// declares the component's in-cluster data-plane endpoints (selector + ports) that launcher
// knows deterministically (e.g. an operator-managed database's instance pods). A downstream platform consumer calls
// Transformer.ComponentEndpoints to learn these — to build its dependency graph and the
// target-side allows it feeds back via TransformContext.IngressPeers — without hardcoding the
// operator selector. It is not read by synthesis (synthesis emits from IngressPeers).
type EndpointProvider interface {
	Endpoints(component *Component) ([]netpol.Endpoint, error)
}

// NamedEndpointProvider is an optional interface beside EndpointProvider, for a
// provider one of whose endpoints selects pods by a name launcher generates (the
// pooler of a postgresql component). EndpointsNamed resolves that name through
// lctx.ResolveName with the base, suffix and NameSpec the provider resolves it with
// when it generates the object, so the selector carries the name the object gets:
// the author's, else the consumer hook's, else the default. lctx carries the
// component and a Namer and no Document.
//
// Transformer.ComponentEndpoints and ComponentEndpointsNamed both call it where it
// is implemented, the first with no hook; Endpoints is then not called.
type NamedEndpointProvider interface {
	EndpointsNamed(component *Component, lctx LoweringContext) ([]netpol.Endpoint, error)
}
