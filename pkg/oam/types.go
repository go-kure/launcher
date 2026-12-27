package oam

import "fmt"

// Application represents an OAM Application resource.
type Application struct {
	APIVersion string          `yaml:"apiVersion"`
	Kind       string          `yaml:"kind"`
	Metadata   Metadata        `yaml:"metadata"`
	Spec       ApplicationSpec `yaml:"spec"`

	// origin is the authored top-level document this element traces back to, set by
	// the lowering engine (lowering.go) on every document it emits. Never encoded to
	// or decoded from YAML (unexported; yaml.v3 ignores it in both directions), and
	// nil for a document that was never touched by the fixpoint. See Origin.
	origin *Origin
}

// Origin returns the element's authored provenance and whether the lowering engine
// ever stamped one. A document parsed and never lowered returns (Origin{}, false).
func (a Application) Origin() (Origin, bool) {
	if a.origin == nil {
		return Origin{}, false
	}
	return *a.origin, true
}

// Metadata contains standard Kubernetes-style metadata fields.
type Metadata struct {
	Name        string            `yaml:"name"`
	Namespace   string            `yaml:"namespace,omitempty"`
	Labels      map[string]string `yaml:"labels,omitempty"`
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

// ApplicationSpec defines the components and policies of an OAM application.
type ApplicationSpec struct {
	Components []Component         `yaml:"components"`
	Policies   []ApplicationPolicy `yaml:"policies,omitempty"`
}

// Component represents a single component within an OAM application.
type Component struct {
	Name        string            `yaml:"name"`
	Type        string            `yaml:"type"`
	Properties  map[string]any    `yaml:"properties"`
	Traits      []Trait           `yaml:"traits,omitempty"`
	Annotations map[string]string `yaml:"annotations,omitempty"`
	// Filled is set by the lowering rule that emitted the component, never
	// authored: the paths of Properties the rule filled because the author left
	// them out, each with the reference the provenance report names the fill by
	// (go-kure/launcher#1631). The report shows such a path as SourceBuiltin
	// instead of rendered, and a path the rule did not fill is attributed as before.
	// The map is read, never changed, after the rule returns.
	Filled map[string]string `yaml:"-"`
	// ID is set by the expansion of a package, never authored: the id of the
	// entry that gave the component. The app.kubernetes.io/component label of a
	// package build holds it, and the component's name where it is empty or no
	// label value can hold it.
	ID string `yaml:"-"`

	origin *Origin
	// ruleInput is what the component-position rule that emitted this component was
	// handed, kept for the provenance report (ruleInput, provenance.go). Set by the
	// engine only while a report is being recorded; nil otherwise, and for a
	// component no component-position rule emitted.
	ruleInput *ruleInput
	// synthesized marks a component a lowering rule emitted rather than forwarded:
	// its properties are the rule's own output, which may carry a PlatformReserved
	// value the rule rendered from the Cluster Profile, so the D3 check on
	// AUTHORED values (enforcePlatformReserved) does not apply to it — the component
	// counterpart of Trait.synthesized. The engine sets it at each emission site
	// (lowering.go); a rule in another package cannot, and an authored component is
	// never synthesized. A rule's output is marked only when the rule's input was
	// checked: the rule declares a schema (PropertySchemaProvider), or its input
	// component or trait is itself synthesized; any other rule's output is checked as
	// authored. A trait rule's output over a sealed trait that is not synthesized
	// stays authored, schema or not: the check its schema runs there covers the
	// trait's own reserved keys, not those of what the rule emits. A
	// document rule's output is never synthesized, since nothing checks its whole
	// input; a component it forwards (pointer-identical, isForwardedComponent) keeps
	// the value it arrived with, and a reserved value it renders is exempt through
	// rendered instead. What a user wrote is still checked before any rule can rewrite
	// it: before a ComponentLoweringRule (lowerDocumentBody) and before a
	// DocumentLoweringRule (enforceAuthoredReservations).
	synthesized bool
	// emissions marks, outermost first, each rule invocation this component came
	// out of beside another: a component rule that emitted more than one, and a
	// trait rule. A rule that only rewrites or renames a component adds none.
	// They say which pods a part with none of its own fronts (podPart).
	emissions []emission
	// lineage holds the names of the components this one was lowered from by
	// component rules, so that a peer reaches every pod of a part that is itself
	// a model (partPods).
	lineage []string
	// tree says which tree of components this one belongs to: nil for what comes
	// of the application's own component, else the trait rule invocation that added
	// it or what it was lowered from. A part's pods are looked for in its own tree
	// only, whatever names another tree gives (partPods).
	tree *Origin
	// rendered records the PlatformReserved values a lowering rule rendered into
	// Properties (RenderReserved, rendered_reserved.go): a reserved key holding the
	// recorded value at its own path is exempt from the D3 check even on a component
	// that is not synthesized, and only while it holds that value. Per value, unlike
	// synthesized, so a rule whose whole input nothing checked — a document rule —
	// can still render a reserved value without exempting what it copied. Never
	// written in place, so a copy of the component keeps the record it was taken
	// with. The engine never sets or clears it.
	rendered renderedValues
	// siblingGroup marks a member of a same-name sibling group: components that
	// one ComponentLoweringRule invocation emitted under one name, each of a
	// distinct terminal type (stampSiblingGroups, lowering.go). Members share the
	// pointer, so it survives every copy of the component. The duplicate-name check
	// (validateComponent) accepts a repeated name only between members of one
	// group, and the transform collapses each group into one entry
	// (collapseSiblingGroups, sibling_group.go). The engine alone sets it: an
	// authored component, and any other rule's output, never carries one.
	siblingGroup *siblingGroup
	// afterPolicy holds the post-policy steps a lowering rule attached with
	// AfterPolicy (post_policy_step.go), in the order attached. Unexported, so a
	// document can neither author nor carry one.
	afterPolicy []PostPolicyStep
	// orderAfter holds the names of the components a lowering rule ordered this
	// one after with OrderAfter (ordering.go). Unexported, so a document can
	// neither author nor carry one.
	orderAfter []string
	// waitsAs holds the names of the components a lowering rule made this one
	// wait as with WaitsAs (ordering.go). Unexported, as orderAfter is.
	waitsAs []string
	// objectName is the name the engine resolved for a kind component's object
	// (withObjectName, object_name.go), "" before that and on every other
	// component. Unexported, so a document can neither author nor carry one: the
	// author writes the `objectName` property.
	objectName string
	// objectMetadata is the labels and annotations the engine read off a kind
	// component's `labels` and `annotations` properties (withObjectMetadata,
	// object_metadata.go), none before that and on every other component.
	// Unexported, as objectName is.
	objectMetadata ObjectMetadata
	// imageLevel is the image reference level the handler holds the component's
	// images to (image_reference_level.go): "" on an authored component and on one
	// built by hand, which reads as ImageLevelTagged. The Transformer sets it on the
	// copy it hands a handler. Unexported, so a document can neither author nor carry
	// one, and kept by every copy of the component, so a wrapper that copies the
	// component it was handed passes the level on (go-kure/launcher#1644).
	imageLevel ImageReferenceLevel
	// selectors is what SelectorLabels is made of (selector_labels.go), empty on a
	// component built by hand. The Transformer sets it on the copy it hands a
	// lowering rule or a handler, as it does imageLevel.
	selectors selectorScope
}

// Origin returns the component's authored provenance and whether the lowering engine
// ever stamped one.
func (c Component) Origin() (Origin, bool) {
	if c.origin == nil {
		return Origin{}, false
	}
	return *c.origin, true
}

// writtenTrait is Trait.written: the type the author wrote, and the index in the
// component's traits in the document.
type writtenTrait struct {
	typ   string
	index int
}

// Trait represents an operational behavior attached to a component.
type Trait struct {
	Type       string         `yaml:"type"`
	Properties map[string]any `yaml:"properties"`

	origin *Origin
	// ruleInput is Component.ruleInput for a trait a trait-position rule emitted: the
	// trait the rule was handed, with its classes resolved.
	ruleInput *ruleInput
	// sealed marks a trait emitted by a lowering rule (D5): its properties are the
	// rule's own deterministic output, so applyTraits takes them as final.
	// An authored trait is never sealed, and neither is a trait a component rule
	// that implements AuthoredTraitEmitter writes by hand, which is held to what an
	// authored trait is.
	// Sealing says nothing about whether the trait's content was checked;
	// Trait.synthesized does.
	sealed bool
	// synthesized marks a sealed trait whose emitting rule's input was checked, the
	// trait counterpart of Component.synthesized and set under the same rule at each
	// emission site (lowering.go): its properties are the rule's own output, so the
	// D3 check on authored values (enforcePlatformReserved) does not apply to it.
	// Any other trait — authored, forwarded, or sealed by a rule whose input was not
	// checked — is checked by D3 before a schema-declaring TraitLoweringRule
	// (lowerDocumentBody) and in applyTraits. Every trait a document rule builds is
	// unsynthesized, since nothing checks the rule's whole input; a reserved value it
	// renders is exempt through rendered instead. Only a sealed trait is ever
	// synthesized.
	synthesized bool
	// rendered is Component.rendered for a trait (Trait.RenderReserved): a reserved
	// key holding the value a lowering rule recorded at its own path is exempt from
	// the D3 check, and only while it holds that value. Checked against the trait's
	// own Properties, never the class-resolved copy applyTraits dispatches, so a
	// resolution cannot exempt anything. Never written in place; the engine
	// never sets or clears it.
	rendered renderedValues
	// emissions is Component.emissions for a trait a trait rule emitted: the
	// rules it came out of, which what it emits in turn came out of too.
	emissions []emission
	// forwardedFrom is set only while a ComponentLoweringRule runs: the engine
	// hands the rule a marked copy of the component's traits (forwardableTraits,
	// lowering.go), so a by-value copy the rule forwards is still recognised as
	// forwarded rather than synthesized (isForwardedTrait). The engine clears it
	// again once it has classified what the rule emitted.
	forwardedFrom *Trait
	// authoredIndex is the index a forwarded trait held in the traits slice the
	// component rule was handed, recorded when the engine classifies it as forwarded
	// (sealEmittedNestedTraits). A rule that adds a trait of its own ahead of the
	// forwarded ones shifts their position in its output; the origin fallback in
	// lowerDocumentBody reads this instead, so Origin.Index still names the authored
	// slot. A trait rule's output over a forwarded trait inherits it. nil for a
	// trait never forwarded that way, nor lowered from one. It does not stamp the
	// trait: a forwarded trait stays unstamped, exactly as authored.
	authoredIndex *int
	// order is the place the trait, or the one it is a copy of, held among the
	// traits the last rule was handed (forwardableTraits): written at every
	// lowering, where authoredIndex keeps the first forwarding, and nil for a trait
	// a rule constructed. A sibling group applies its members' traits in this order
	// (traitSteps), and nothing else reads it: a rule that forwards traits into a
	// component lowered again leaves each of them a place in one list. A trait a
	// rule takes from LoweringContext.Document, not from the component it was
	// handed, keeps the place it had there.
	order *int
	// written is the type and the place the author wrote the trait with, for a
	// trait written in the document and for one a trait rule lowered from it,
	// whatever that output's type and properties; a type the author wrote as a
	// declared identity is held as its name, which the transform resolved before
	// lowering. nil for a trait of an emitted component that the engine does not
	// take as forwarded (isForwardedTrait), for what a trait rule lowers from one,
	// and for every trait of a transform with no lowering rules, whose type and
	// place are the written ones.
	// Only the names and errors a trait is reported by read it. Unlike
	// authoredIndex and order it says nothing of forwarding: authoredIndex is set
	// once a component rule forwards a trait, order is the place among the traits
	// the last rule was handed, and written.index is the place in the document,
	// taken before the first rule runs.
	written *writtenTrait
	// naming is what ResolveName resolves a name with (naming.go): the transform's
	// resolver and where this trait stands. The engine sets it on the copy it
	// hands a handler's Apply; nil on any other trait, whose ResolveName then
	// consults no hook and claims nothing.
	naming *traitNaming
	// selectors is Component.selectors for a trait, set on the copy the
	// Transformer hands a handler's Apply.
	selectors selectorScope
	// classes is what Trait.Class returns, set on the copy the Transformer hands a
	// handler's Apply.
	classes map[string]ClusterClass
	// warn takes the lines of Trait.Warnf, set on the copy the Transformer hands
	// a handler's Apply.
	warn func(string)
	// requiredSecrets takes what Trait.AddRequiredSecret adds, set as warn is.
	requiredSecrets *[]RequiredSecret
	// literal is what Trait.SetLiteralSecretData set.
	literal *literalSecretData
	// peers is what Trait.ComponentPeers reads (component_peers.go), set as
	// selectors is.
	peers peerSource
	// model is set on a trait a model wrote (InModel).
	model *ModelScope
	// storageClass is what Trait.SetStorageClassName set.
	storageClass *string
	// objectName is what Trait.SetObjectName set.
	objectName string
	// classAliases is what Trait.ClassAlias reads, set on the copy the
	// Transformer hands a handler's Apply.
	classAliases map[string]string
}

// ClassAlias returns the alias written in a top-level class property of the trait
// a handler's Apply is handed, by the document or a lowering rule: the property holds the class's name by then, and is gone where the
// alias got no class. It is "" where none of them wrote one, and on any other
// trait.
func (t Trait) ClassAlias(property string) string {
	return t.classAliases[property]
}

// Warnf adds a line to the build report, through the handler of
// Transformer.SetWarningHandler, naming the component and the trait. It does
// nothing without one, and on any trait but the one a handler's Apply is handed.
func (t Trait) Warnf(format string, args ...any) {
	if t.warn != nil {
		t.warn(fmt.Sprintf(format, args...))
	}
}

// Origin returns the trait's authored provenance and whether the lowering engine ever
// stamped one.
func (t Trait) Origin() (Origin, bool) {
	if t.origin == nil {
		return Origin{}, false
	}
	return *t.origin, true
}

// ApplicationPolicy defines an application-level policy entry. The transform
// dispatches it by Type to the PolicyHandler registered for that type (see
// Transformer.RegisterPolicy), which records its effect on the PolicyResult; a
// type with no registered handler is a transform error. kurel registers the
// built-in handlers in pkg/oam/builtin/policies.
type ApplicationPolicy struct {
	Name       string         `yaml:"name"`
	Type       string         `yaml:"type"`
	Properties map[string]any `yaml:"properties,omitempty"`

	origin *Origin
}

// Origin returns the policy's authored provenance and whether the lowering engine
// ever stamped one.
func (p ApplicationPolicy) Origin() (Origin, bool) {
	if p.origin == nil {
		return Origin{}, false
	}
	return *p.origin, true
}
