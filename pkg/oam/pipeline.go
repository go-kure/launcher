package oam

import (
	"fmt"
	"slices"
)

// PolicyHandler dispatches a single OAM policy document during pipeline execution.
//
// components holds the components' names and, for a handler whose
// PropertySchema marks a property ComponentRef, the name of a component lowering
// left only parts of where the policy holds it there. A tier override or a
// dependency edge the result records under such a name is recorded for the
// parts, a generated source excepted; Extensions is left as written.
//
// The transform returns an error from Apply as `policy "<name>": <error>`, so a
// handler says what is wrong and does not name the policy itself.
type PolicyHandler interface {
	CanHandle(policyType string) bool
	Apply(policy *ApplicationPolicy, components []string, result *PolicyResult) error
}

// PolicyResult accumulates the effects of all OAM policy handlers.
type PolicyResult struct {
	TierOverrides map[string]Tier
	Dependencies  map[string][]string
	AppDependsOn  []string
	// Extensions carries what a consumer's own policy handlers record: launcher
	// neither reads nor changes it, and TransformWithPolicy returns it as the
	// handlers left it. A handler writes under a key it owns (a domain-qualified
	// name, as a label key is) a value of any type; the consumer reads that key
	// back and asserts its own type. This is where a consumer that delivers the
	// application keeps what its delivery policies say (go-kure/launcher#781).
	Extensions map[string]any
	// PlatformNeeds is the sorted, deduped capability names that the handlers of
	// the components this app has after lowering, and of those components'
	// traits, declare in ContractMetadata.PlatformNeeds: what the platform must
	// serve for the output to work. It reports what was emitted, so a lowering
	// rule that emits a component or a trait only for some properties adds its
	// need only then (a trait rule's own declaration is not read, the trait it
	// lowered into is), and a component handler that implements
	// ComponentPlatformNeeds answers for each component by its properties, and a
	// trait handler that implements TraitPlatformNeeds for each trait. A
	// capability a component and its trait both declare is one name. A component
	// a trait lowering rule emits is among them; a sub-application a trait adds
	// after lowering is not, as it is no component of the lowered document, but
	// the trait that added it is read.
	// Nothing is enforced: no build fails
	// because a need is unmet, and the ClusterProfile is not consulted. Nil when
	// nothing declared a need, which does not mean the application needs none
	// (go-kure/launcher#1611).
	PlatformNeeds []string
	// Classes lists each class launcher chose from TransformContext.Classes, in
	// the order it chose them: for a class alias or a class name a document
	// writes, for a claim, a certificate or an external secret that named none,
	// and for a class a lowering rule asked for (LoweringContext.ResolveClass)
	// (go-kure/launcher#2074). A trait handler that is a ClassUser leaves out a
	// class its output does not take (go-kure/launcher#2131). Nil when none is
	// listed.
	Classes []ClassResolution
	// OmittedNetworkPolicies lists the generated NetworkPolicies left out, each
	// with its Reason (go-kure/launcher#2077). One whose Reason names
	// networkPolicies: unenforced was left out of a package build for a cluster
	// that enforces none (TransformContext.NetworkPolicies). A
	// <component>-allow-metrics whose Reason says launcher cannot tell is left
	// out because it could not judge whether a policy of the build selects the
	// scraped pods, or which pod port the scrape targets; a policy may then
	// block scraping. Nil when none was left out.
	OmittedNetworkPolicies []OmittedNetworkPolicy
	// Secrets lists what somebody has to provide for the application to work,
	// sorted by Name: one entry for each secret its `secret` traits declare
	// (go-kure/launcher#2078). Neither a Secret the build itself writes nor what
	// an `external-secret` trait or an ExternalSecret component reads is in it.
	// Nil when there is none.
	Secrets []RequiredSecret
	// Hosts are the host names the application's routes claim, by component,
	// each once, sorted by Component and then Host. Those are the routes of
	// ingress and httproute traits and components, and of a decorating trait on
	// one; a route that another object writes, such as a manifests component's,
	// is not read. A canary Ingress takes no address of its own and has no entry,
	// and the default backend of an Ingress with rules adds none for every host
	// name. Nil when there is none.
	Hosts []RouteHost
}

// RouteHost is a host name that a component's route answers on.
type RouteHost struct {
	// Component is the component as the application's document names it.
	Component string
	// Host is the host name, "" for every host name.
	Host string
}

// NewPolicyResult creates an empty PolicyResult with initialised maps.
func NewPolicyResult() *PolicyResult {
	return &PolicyResult{
		TierOverrides: make(map[string]Tier),
		Dependencies:  make(map[string][]string),
		Extensions:    make(map[string]any),
	}
}

// HasDependencies reports whether any dependency relationships were recorded.
func (r *PolicyResult) HasDependencies() bool {
	return len(r.Dependencies) > 0
}

// RequiredSecret is one secret that an application reads and that somebody has
// to provide for it to work (go-kure/launcher#2078). It holds no value.
//
// With a secret store, the value is read from the store at RemoteKey. Without
// one, Store, RemoteKey and every key's Property are empty, and the Secret
// SecretName has to be created in Namespace.
type RequiredSecret struct {
	// Name is the secret's name in the application.
	Name string
	// Description says what the secret is; "" where none is written.
	Description string
	// Optional says the application works without it.
	Optional bool
	// Namespace and SecretName are the Secret the workloads read.
	Namespace  string
	SecretName string
	// Store is the secret store the Secret is filled from, and RemoteKey the
	// key in it.
	Store     string
	RemoteKey string
	// Keys are the keys the Secret holds, sorted by Key.
	Keys []RequiredSecretKey
	// ReadBy are the components that declare the secret, as the application's
	// document names them, sorted, each once. A component that reads the Secret
	// without declaring it, such as a database taking its credentials from it, is
	// not among them.
	ReadBy []string
}

// RequiredSecretKey is one key of a RequiredSecret.
type RequiredSecretKey struct {
	// Key is the key in the Secret.
	Key string
	// Property is the store's property the key is filled from; "" without a
	// store.
	Property string
	// Required is the declaration's `required`. A pod that reads the key as an
	// environment variable or a file does not start without a required one.
	Required bool
}

// AddRequiredSecret adds a secret to PolicyResult.Secrets. A handler calls it
// for every declaration of a secret: the first of a Name gives the entry its
// fields, and each adds the trait's component to ReadBy, whatever secret.ReadBy
// holds. It does nothing on any trait but the one a handler's Apply is handed.
func (t Trait) AddRequiredSecret(secret RequiredSecret) {
	if t.requiredSecrets == nil {
		return
	}
	i := slices.IndexFunc(*t.requiredSecrets, func(s RequiredSecret) bool { return s.Name == secret.Name })
	if i < 0 {
		// The result keeps no memory of the caller's.
		secret.Keys = slices.Clone(secret.Keys)
		secret.ReadBy = nil
		i = len(*t.requiredSecrets)
		*t.requiredSecrets = append(*t.requiredSecrets, secret)
	}
	component := t.selectors.component
	if component == "" {
		return
	}
	readers := &(*t.requiredSecrets)[i].ReadBy
	if at, found := slices.BinarySearch(*readers, component); !found {
		*readers = slices.Insert(*readers, at, component)
	}
}

// Tier is a deployment tier an author places a component in (a placement
// policy, or the tier annotation). Tiers deploy in TierOrder; a component
// nothing places has the empty Tier and is ordered after no tier.
type Tier string

const (
	TierInfra    Tier = "infra"
	TierServices Tier = "services"
	TierApps     Tier = "apps"
)

// TierOrder defines the deployment order from earliest to latest.
var TierOrder = []Tier{TierInfra, TierServices, TierApps}

// ViolationError is returned when an Enforceable config rejects the current EnvironmentPolicy.
// Whatever ApplyPolicy returns is wrapped in one, so it is wider than a refusal
// by the policy: Class tells the two apart.
type ViolationError struct {
	Component string
	Cause     error
	// Class is what the refusal is about: the class of the first PolicyRefusal
	// in the cause chain, and RefusalUnclassified when the cause is not a
	// refusal by the policy or carries no class. NewViolationError fills it; a
	// literal that leaves it out is unclassified.
	Class RefusalClass
}

func (e *ViolationError) Error() string {
	return fmt.Sprintf("component %q: %s", e.Component, e.Cause)
}

func (e *ViolationError) Unwrap() error { return e.Cause }
