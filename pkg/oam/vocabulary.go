package oam

// The vocabulary is the one list of class aliases and well-known cluster facts (go-kure/launcher#2074).
// docs/oam/vocabulary.md is written from it. ParseClusterProfile holds a profile's aliases and facts to it.

// ClassFallback says what is to happen when no class of a cluster serves an alias. A build applies it to storage and issuer aliases.
type ClassFallback string

const (
	// FallbackDefault: the cluster's default class is to be taken, with a line in the build report.
	FallbackDefault ClassFallback = "default"
	// FallbackError: the build is to fail.
	FallbackError ClassFallback = "error"
)

// ClassAlias is a name an application asks for a class by.
type ClassAlias struct {
	Name     string
	APIKinds []string // group/version/Kind
	Meaning  string
	Fallback ClassFallback
	Refusal  string // why the default would be wrong; only with FallbackError
}

// WellKnownFact is a fact name that means the same in every cluster profile.
type WellKnownFact struct {
	Name    string
	Meaning string
	Example string
}

// ClassAliases returns every class alias. The caller owns the result.
func ClassAliases() []ClassAlias {
	return []ClassAlias{
		{
			Name: "fast", APIKinds: []string{storageClassKind},
			Meaning: "Low latency: databases, queues", Fallback: FallbackDefault,
		},
		{
			Name: "bulk", APIKinds: []string{storageClassKind},
			Meaning: "Large and cheap, may be slow: backups, media", Fallback: FallbackDefault,
		},
		{
			Name: "local", APIKinds: []string{storageClassKind},
			Meaning:  "On a disk of one node: the pod stays on that node, and the data is lost with the node; for an application that keeps its own copies",
			Fallback: FallbackDefault,
		},
		{
			Name: "shared", APIKinds: []string{storageClassKind},
			Meaning: "Mounted by many pods at once", Fallback: FallbackError,
			Refusal: "a single-pod class cannot do it",
		},
		{
			Name: "public", APIKinds: []string{gatewayKind, ingressClassKind},
			Meaning: "Reachable from the internet", Fallback: FallbackError,
			Refusal: "the default might be internal, and the application would be unreachable",
		},
		{
			Name: "internal", APIKinds: []string{gatewayKind, ingressClassKind},
			Meaning: "Reachable only inside the organisation", Fallback: FallbackError,
			Refusal: "the default might be public, and the application would be exposed",
		},
		{
			Name: "public", APIKinds: []string{clusterIssuerKind},
			Meaning: "Trusted by browsers", Fallback: FallbackError,
			Refusal: "browsers trust a private CA only where it is installed",
		},
		{
			Name: "internal", APIKinds: []string{clusterIssuerKind},
			Meaning:  "From the organisation's own CA; an ACME issuer may serve it too, as an internal host can lie in a public DNS zone",
			Fallback: FallbackDefault,
		},
	}
}

// WellKnownFacts returns every well-known cluster fact. The caller owns the result.
func WellKnownFacts() []WellKnownFact {
	return []WellKnownFact{
		{Name: "clusterName", Meaning: "The cluster's own name, unique in the organisation", Example: "prod-eu-1"},
		{Name: "environment", Meaning: "The stage this cluster serves; leave it out when the cluster serves several stages", Example: "production"},
		{Name: "region", Meaning: "Where the cluster runs, in the provider's words", Example: "eu-west"},
		{Name: "baseDomain", Meaning: "The DNS domain under which applications on this cluster usually live", Example: "example.com"},
		{Name: "provider", Meaning: "Who runs the machines", Example: "hetzner"},
	}
}
