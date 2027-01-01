package oam

import (
	"context"
	"slices"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

// EnvironmentPolicy provides environment-level constraints and defaults for OAM component
// and trait handlers. Handlers call its methods; they must not type-assert. A
// constraint added after the interface was fixed is an optional interface
// beside it (ExplicitSecretPolicy, ObjectKindPolicy), asked through pkg/oam, so
// an existing EnvironmentPolicy implementation keeps compiling. An optional
// interface may also carry a per-request dependency rather than a constraint
// (ContentSourcePolicy): the policy is the one per-request input a component
// receives.
//
// The 23 typed accessor methods correspond to every piece of data that handlers
// currently access via the downstream runtime's own policy type. See the
// finalized design in docs/oam/options-policy-interface.md (Option A).
//
// When no policy is supplied the runtime passes NoopPolicy, so handlers always
// receive a non-nil EnvironmentPolicy value and nil checks are not needed.
type EnvironmentPolicy interface {
	// Enforced limits — nil or empty string means no limit is set.
	MaxReplicas() *int32
	MaxCPU() string
	MaxMemory() string
	MaxStorageSize() string
	AllowedRegistries() []string

	// Defaults — nil or empty string means leave the OAM value as-is.
	DefaultReplicas() *int32
	DefaultCPURequest() string
	DefaultMemoryRequest() string
	DefaultCPULimit() string
	DefaultMemoryLimit() string

	// Workload-shape defaults — nil or empty string means leave the OAM value as-is.
	DefaultStorageSize() string
	DefaultScalerMinReplicas() *int32
	DefaultScalerMaxReplicas() *int32

	// Security flags — false is the zero value (default-deny).
	AllowHostNetwork() bool
	AllowPrivileged() bool
	AllowHostPID() bool
	AllowHostIPC() bool
	AllowHostPathVolumes() bool

	// Capability constraints — nil means unconstrained. They judge the Trait Kinds
	// an author wrote and those a component-position lowering rule wrote onto a part
	// it emitted, so an emitted trait also counts toward RequiredCapabilities.
	// Launcher's own component rules (RegisterBuiltinComponentLowering) are exempt:
	// their traits are launcher's opinions. The output of a built-in trait-position
	// rule is not judged: its authored Kind is. A rule registered with
	// RegisterTraitLowering, such as a `kind: Trait` document's, is judged for each
	// trait it writes.
	AllowedCapabilities() []string
	ForbiddenCapabilities() []string
	RequiredCapabilities() []string

	// Container capability constraints — Linux capabilities on a container's
	// securityContext.capabilities.add, NOT the OAM Trait Kind strings the three
	// methods above gate. Default-allow, mirroring AllowedRegistries: nil or empty
	// Allowed means no restriction (any capability may be added); nil or empty
	// Forbidden means no forbids. Forbidden wins when both are set and overlap.
	AllowedContainerCapabilities() []string
	ForbiddenContainerCapabilities() []string
}

// ExplicitSecretPolicy is an optional interface of an EnvironmentPolicy: whether a document
// may carry secret material itself, which then lands in the build output as a
// Secret (base64-encoded, not encrypted), in a chart rendered at build time, or
// in plain text in the object a component writes it into. The built-in sources
// of such material include the secret trait, the secretValues of a helm or
// helmtemplate component (go-kure/launcher#786), a core Secret the passthrough
// or manifests component carries (go-kure/launcher#794), an `address` of a
// fluxcd-provider that is the Provider's credential (go-kure/launcher#973), an
// Authorization or Proxy-Authorization header of a probe or lifecycle hook
// (go-kure/launcher#1860), and the same credential a typed kind's component
// refuses when the passthrough or manifests component carries an object of that
// kind (go-kure/launcher#1830). Each is refused as RefusalExplicitSecret.
//
// An EnvironmentPolicy that does not implement it allows explicit secrets, and so does
// NoopPolicy: the interface exists so that adding the constraint changes
// nothing for a consumer that has not asked for it. A consumer that forbids
// them returns false, and its authors reference a Secret created out of band
// instead.
type ExplicitSecretPolicy interface {
	AllowExplicitSecrets() bool
}

// ExplicitSecretsAllowed reports whether policy allows a document to carry
// secret material itself: false only for a policy that implements
// ExplicitSecretPolicy and forbids it.
func ExplicitSecretsAllowed(policy EnvironmentPolicy) bool {
	p, ok := policy.(ExplicitSecretPolicy)
	return !ok || p.AllowExplicitSecrets()
}

// ContentKey names what a ContentSource is asked for. Every field is kept
// exactly as the library received it, so the source can apply its own rules to a
// URL that may carry a credential. The fields mirror the key of kure's chart
// content source (pkg/stack/helm), so one source can serve both.
type ContentKey struct {
	// Kind is "url" for the url of a manifests or crd component, and "chart"
	// for a chart.
	Kind string
	// URL is the url as the document gave it. For a chart it is the chart or
	// repository URL.
	URL string
	// Chart is the chart name of an HTTP chart. It is empty for a url.
	Chart string
	// Version is the version tag of a chart. It is empty for a url.
	Version string
	// Digest is the manifest digest a chart is pinned to. It is empty for a url.
	Digest string
}

// Content is a fetched body as a ContentSource stores and returns it.
type Content struct {
	// Data is the body: the manifest YAML of a url, the .tgz bytes of a chart.
	Data []byte
	// Manifest is the manifest of an OCI chart. It is empty for a url.
	Manifest []byte
	// Hosts is every host, with its port where the url names one, a request of
	// the fetch went to: the first host and each redirect hop of a url. It is
	// what the caller recorded. The library applies only the check its own
	// fetch applies, and for a url that is the allowed registries on every hop,
	// so a stored copy with a host they refuse is not served.
	Hosts []string
}

// ContentSource is a caller's store of bodies the library has fetched. It lets a
// build serve a url from bytes the caller holds, without a request, and tells
// the caller which hosts a fetch touched, so it can keep that list with the copy.
type ContentSource interface {
	// Lookup returns the stored copy of key, or false for none. It is asked
	// after the url's scheme and host pass the policy, and before any request.
	// An error is a miss: the library discards its text, since it can repeat the
	// url.
	Lookup(ctx context.Context, key ContentKey) (c Content, ok bool, err error)
	// Store receives a body after a fetch that succeeded. Its error is ignored.
	// It is not called for a copy Lookup served.
	Store(ctx context.Context, key ContentKey, c Content) error
}

// ContentSourcePolicy is an optional interface of an EnvironmentPolicy: the caller's source
// of bytes for the url of a manifests or crd component and for the chart of a
// helmtemplate component (go-kure/launcher#1669).
// An error of the source never fails a build or changes its output: a copy that
// is missing, refused, over the size cap, of another digest than the component's
// or not a valid manifest, or a Lookup that fails, is fetched as it would be
// without a source. A copy it serves is
// the caller's word for what the url or chart holds and is checked as a fetched
// body is: a url on every host its fetch went to, a chart on the host of
// source.url alone, as a chart fetch is checked.
//
// An EnvironmentPolicy that does not implement it fetches every url and every chart, and so
// does NoopPolicy. Not a constraint: it rides the policy because that is the one
// per-request input a component receives.
type ContentSourcePolicy interface {
	// ContentSource returns the source, or nil for none.
	ContentSource() ContentSource
}

// ContentSourceOf returns policy's ContentSource, nil when policy does not
// implement ContentSourcePolicy or returns none.
func ContentSourceOf(policy EnvironmentPolicy) ContentSource {
	p, ok := policy.(ContentSourcePolicy)
	if !ok {
		return nil
	}
	return p.ContentSource()
}

// InternalSourcePolicy is an optional interface of an EnvironmentPolicy: the hosts a build
// may fetch from although they resolve to a non-public address
// (go-kure/launcher#1994).
//
// A fetch the build makes itself, the url of a manifests or crd component and
// the chart of a helm or helmtemplate component rendered at build time, refuses
// to connect to an address that is not public: unspecified, loopback, private,
// link-local, shared, multicast or reserved. The check runs after the name is
// resolved, on the first request and on every redirect or registry hop. The
// refusal names the class of the address, and the host only where it is the
// author's own: a redirect hop of a url, and a chart's archive, redirect or
// registry hop, name none. Both fetches also refuse a plain http:// request, the
// first request of a url and each redirect hop, and every request of the render,
// before a proxy is chosen. A host this method names is reached whatever address
// it resolves to, and may be fetched over plain http://. An entry is a host name
// or an IP literal, without port or scheme, matched exactly and without regard to
// ASCII case; an IPv6 literal is written without brackets, and an empty entry
// names nothing. There is no wildcard and no prefix. A host with an international
// name is written in punycode (xn--...): the address check compares the name as it
// is dialled, which is always the ASCII form, and the plain http:// check compares
// the url as it is written, so a url names such a host in punycode too; an entry
// or a url host with a byte outside ASCII never matches.
//
// An EnvironmentPolicy that does not implement it names no host, and so does NoopPolicy: the
// check refuses every non-public address. Not covered: a proxy set in the
// environment (the check sees the proxy's address), an internal service on a
// public address, a body a ContentSource serves, and a host this method names,
// which is reached wherever its name resolves.
type InternalSourcePolicy interface {
	// InternalSourceHosts returns the hosts. Nil or empty means none.
	InternalSourceHosts() []string
}

// InternalSourceHostsOf returns policy's internal source hosts as the policy
// gives them, and nil when policy does not implement InternalSourcePolicy. A nil
// and an empty list both name no host.
func InternalSourceHostsOf(policy EnvironmentPolicy) []string {
	p, ok := policy.(InternalSourcePolicy)
	if !ok {
		return nil
	}
	return p.InternalSourceHosts()
}

// ObjectKindPolicy is an optional interface of an EnvironmentPolicy: which kinds of object a
// build may emit, and whether it may emit cluster-scoped objects
// (go-kure/launcher#922). It gates what the build emits, whatever emitted it: a
// kind component, a trait, the passthrough and manifests components, a chart
// rendered at build time. The capability lists above keep their meaning, Trait
// Kinds only.
//
// A kind is matched by its API group and kind, in any version. An entry whose
// Kind is "*" matches every kind of its group; the core group is "". An entry
// with no Kind is refused when the transform starts.
//
// An EnvironmentPolicy that does not implement it allows every kind and cluster-scoped
// objects, and so does NoopPolicy: the build is exactly what it was before the
// interface existed. Not covered: what a chart Flux installs renders on the
// cluster (only its HelmRelease is emitted), objects a controller creates, and
// what an RBAC object grants, which the API server holds to the identity that
// applies it (its escalate and bind checks).
type ObjectKindPolicy interface {
	// AllowedObjectKinds lists the kinds the build may emit. Nil or empty means
	// every kind.
	AllowedObjectKinds() []schema.GroupKind
	// ForbiddenObjectKinds lists the kinds the build may not emit. A kind on
	// both lists is forbidden.
	ForbiddenObjectKinds() []schema.GroupKind
	// AllowClusterScopedObjects says whether the build may emit an object of a
	// cluster-scoped kind. A kind whose scope the build does not know (neither
	// built in, registered with kure, nor described by a component definition
	// launcher ships or one the policy trusts, TrustedScopePolicy; such as a
	// custom resource whose CRD is installed apart from the build) counts as
	// cluster-scoped, whatever namespace the object states.
	AllowClusterScopedObjects() bool
}

// TrustedScopePolicy is an optional interface of an EnvironmentPolicy that also implements
// ObjectKindPolicy: the kinds whose declared scope the object kind check takes
// from a component handler that launcher does not ship (go-kure/launcher#1758).
//
// A handler declares the scope of the kind its type emits (KindScopeDeclarer),
// and a declared scope relaxes the check: a kind of unknown scope is taken as
// cluster-scoped, a kind a handler declares namespaced is not. The check counts
// the declaration of a handler that launcher ships, and of any other handler only
// for a kind this method names, so a definition a package author supplies cannot
// relax a policy the author does not own. An opted-in kind whose declared scope
// is cluster is still refused where the policy does not allow cluster-scoped
// objects: the entry trusts the declaration, it allows no object.
//
// A kind is matched as AllowedObjectKinds matches it: by API group and kind, in
// any version, and an entry whose Kind is "*" matches every kind of its group. An
// entry with no Kind is refused when the transform starts. An EnvironmentPolicy that does not
// implement it trusts the declarations of shipped handlers only. It has no effect
// on an EnvironmentPolicy that does not also implement ObjectKindPolicy: no object kind check
// runs, so its list is not read.
type TrustedScopePolicy interface {
	// TrustedScopeKinds lists the kinds whose declared scope the check takes
	// from a handler that is not shipped. Nil or empty means none.
	TrustedScopeKinds() []schema.GroupKind
}

// Enforceable is implemented by component and trait ApplicationConfig types that
// accept per-environment policy enforcement. The runtime calls ApplyPolicy after
// each handler produces a config; configs that do not implement Enforceable are
// left unchanged. The ApplyPolicy of a trait's sub-application must not replace,
// remove or rename a component's application in the bundle, nor rename a sibling
// group member's: the transform fails (go-kure/launcher#752).
type Enforceable interface {
	ApplyPolicy(policy EnvironmentPolicy) error
}

// PolicyDefault is one value that a config's ApplyPolicy took from a Default*
// accessor of the EnvironmentPolicy because the author left it out.
type PolicyDefault struct {
	// Path is the property path the author would have written for the value, for
	// example "replicas" or "resources.requests.cpu". The properties the handler
	// received do not hold it.
	Path string
	// Accessor is the name of the EnvironmentPolicy method that supplied the value, for
	// example "DefaultReplicas".
	Accessor string
	// Detail is the Source.Detail of the report entry: empty, or DetailCappedToLimit.
	Detail string
}

// PolicyDefaultReporter is an optional interface of an Enforceable config: the
// defaults its ApplyPolicy applied. The runtime reads it right after ApplyPolicy
// and TransformWithProvenance reports each as SourcePolicy under the owner of the
// properties the config was built from. A config that does not implement it
// reports nothing, and the transform's output never depends on it.
//
// A value is reported only where ApplyPolicy applied the default: a value the
// author wrote, a limit the author opted out of with `unlimited`, and a count a
// scaler owns are not.
type PolicyDefaultReporter interface {
	PolicyDefaults() []PolicyDefault
}

// PolicyDefaultLog is the list a config embeds to implement PolicyDefaultReporter.
// The zero value is empty and ready to use.
type PolicyDefaultLog struct {
	defaults []PolicyDefault
}

// ReportPolicyDefault records that a default was applied at path. A path reported
// again replaces its earlier report, so ApplyPolicy may run more than once.
func (l *PolicyDefaultLog) ReportPolicyDefault(path, accessor, detail string) {
	d := PolicyDefault{Path: path, Accessor: accessor, Detail: detail}
	for i := range l.defaults {
		if l.defaults[i].Path == path {
			l.defaults[i] = d
			return
		}
	}
	l.defaults = append(l.defaults, d)
}

// PolicyDefaults returns the defaults reported so far, in the order reported.
func (l *PolicyDefaultLog) PolicyDefaults() []PolicyDefault {
	return slices.Clone(l.defaults)
}

// BuiltinDefault is one value that launcher's own code supplied because nothing
// else held one: not a Default* accessor of the EnvironmentPolicy, and not a value the author
// wrote.
type BuiltinDefault struct {
	// Path is the property path the author would have written for the value, for
	// example "enablePDB". The properties the handler received do not hold it, or
	// hold a value the handler replaced with its own (for example an empty string
	// it reads as unset).
	Path string
	// Ref names the fill, for example "postgresql.enablePDB".
	Ref string
}

// BuiltinDefaultReporter is an optional interface of a config that holds a value
// launcher's own code supplied because nothing else did: a step after the policy
// (Component.AfterPolicy) that fills it, or the handler's own parse of the
// properties. The runtime reads it right after those steps, on a component's
// config and on the config of each sub-application a trait adds, and
// TransformWithProvenance reports each as SourceBuiltin under the owner of the
// properties the config was built from: the component, or the trait. A trait
// that wraps its component's config adds no sub-application, so its config is
// read once every trait of the document has applied, under that trait, only
// when the trait replaced the component's config; what it reports may depend on
// a trait applied after it. A config
// that does not implement it reports nothing, and the transform's output never
// depends on it.
//
// An entry names the value that stands. A path is reported by one source only, the
// one whose value stands: where ApplyPolicy applied a Default* accessor at the path
// (PolicyDefaultReporter), the config does not report it as built in, and a value
// the author wrote is reported by neither. The runtime replaces whatever is
// recorded at a path with the later report, so a config that reported both would
// name the wrong source. The method must be pure: it reads the config's state, and
// answers the same when called twice or after ApplyPolicy ran twice.
type BuiltinDefaultReporter interface {
	BuiltinDefaults() []BuiltinDefault
}

// BuiltinDefaultLog is the list a config embeds to implement BuiltinDefaultReporter.
// The zero value is empty and ready to use.
type BuiltinDefaultLog struct {
	defaults []BuiltinDefault
}

// ReportBuiltinDefault records that launcher filled path. A path reported again
// replaces its earlier report, so a step may run more than once.
func (l *BuiltinDefaultLog) ReportBuiltinDefault(path, ref string) {
	d := BuiltinDefault{Path: path, Ref: ref}
	for i := range l.defaults {
		if l.defaults[i].Path == path {
			l.defaults[i] = d
			return
		}
	}
	l.defaults = append(l.defaults, d)
}

// BuiltinDefaults returns the fills reported so far, in the order reported.
func (l *BuiltinDefaultLog) BuiltinDefaults() []BuiltinDefault {
	return slices.Clone(l.defaults)
}

// NoopPolicy satisfies EnvironmentPolicy with zero values:
// no enforced limits, no defaults applied, security-sensitive boolean flags denied by default.
// Security flags are plain bool; false means denied — this is intentional default-deny
// behaviour when no policy document is provided, not a "permit everything" stance.
// The two container-capability accessors are the exception: they are default-allow like
// AllowedRegistries — nil leaves capabilities unconstrained absent an explicit Forbidden list.
type NoopPolicy struct{}

// compile-time interface check
var _ EnvironmentPolicy = (*NoopPolicy)(nil)

func (*NoopPolicy) MaxReplicas() *int32                      { return nil }
func (*NoopPolicy) MaxCPU() string                           { return "" }
func (*NoopPolicy) MaxMemory() string                        { return "" }
func (*NoopPolicy) MaxStorageSize() string                   { return "" }
func (*NoopPolicy) AllowedRegistries() []string              { return nil }
func (*NoopPolicy) DefaultReplicas() *int32                  { return nil }
func (*NoopPolicy) DefaultCPURequest() string                { return "" }
func (*NoopPolicy) DefaultMemoryRequest() string             { return "" }
func (*NoopPolicy) DefaultCPULimit() string                  { return "" }
func (*NoopPolicy) DefaultMemoryLimit() string               { return "" }
func (*NoopPolicy) DefaultStorageSize() string               { return "" }
func (*NoopPolicy) DefaultScalerMinReplicas() *int32         { return nil }
func (*NoopPolicy) DefaultScalerMaxReplicas() *int32         { return nil }
func (*NoopPolicy) AllowHostNetwork() bool                   { return false }
func (*NoopPolicy) AllowPrivileged() bool                    { return false }
func (*NoopPolicy) AllowHostPID() bool                       { return false }
func (*NoopPolicy) AllowHostIPC() bool                       { return false }
func (*NoopPolicy) AllowHostPathVolumes() bool               { return false }
func (*NoopPolicy) AllowedCapabilities() []string            { return nil }
func (*NoopPolicy) ForbiddenCapabilities() []string          { return nil }
func (*NoopPolicy) RequiredCapabilities() []string           { return nil }
func (*NoopPolicy) AllowedContainerCapabilities() []string   { return nil }
func (*NoopPolicy) ForbiddenContainerCapabilities() []string { return nil }
