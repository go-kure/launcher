package oam

// The vocabulary is the one list of class aliases and well-known cluster facts (go-kure/launcher#2074).
// docs/oam/vocabulary.md is written from it. Launcher reads no document against it yet.

// ClassFallback says what is to happen when no class of a cluster serves an alias. Nothing acts on it yet.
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
	const (
		storageClass  = "storage.k8s.io/v1/StorageClass"
		gateway       = "gateway.networking.k8s.io/v1/Gateway"
		ingressClass  = "networking.k8s.io/v1/IngressClass"
		clusterIssuer = "cert-manager.io/v1/ClusterIssuer"
	)
	return []ClassAlias{
		{
			Name: "fast", APIKinds: []string{storageClass},
			Meaning: "Low latency: databases, queues", Fallback: FallbackDefault,
		},
		{
			Name: "bulk", APIKinds: []string{storageClass},
			Meaning: "Large and cheap: backups, media", Fallback: FallbackDefault,
		},
		{
			Name: "shared", APIKinds: []string{storageClass},
			Meaning: "Mounted by many pods at once", Fallback: FallbackError,
			Refusal: "a single-pod class cannot do it",
		},
		{
			Name: "public", APIKinds: []string{gateway, ingressClass},
			Meaning: "Reachable from the internet", Fallback: FallbackError,
			Refusal: "the default might be internal, and the application would be unreachable",
		},
		{
			Name: "internal", APIKinds: []string{gateway, ingressClass},
			Meaning: "Reachable only inside the organisation", Fallback: FallbackError,
			Refusal: "the default might be public, and the application would be exposed",
		},
		{
			Name: "public", APIKinds: []string{clusterIssuer},
			Meaning: "Trusted by browsers", Fallback: FallbackError,
			Refusal: "browsers trust a private CA only where it is installed",
		},
		{
			Name: "internal", APIKinds: []string{clusterIssuer},
			Meaning: "From the organisation's own CA", Fallback: FallbackDefault,
		},
	}
}

// WellKnownFacts returns every well-known cluster fact. The caller owns the result.
func WellKnownFacts() []WellKnownFact {
	return []WellKnownFact{
		{Name: "clusterName", Meaning: "The cluster's own name, unique in the organisation", Example: "prod-eu-1"},
		{Name: "environment", Meaning: "The stage this cluster serves", Example: "production"},
		{Name: "region", Meaning: "Where the cluster runs, in the provider's words", Example: "eu-west"},
		{Name: "baseDomain", Meaning: "The DNS domain under which applications on this cluster usually live", Example: "example.com"},
		{Name: "provider", Meaning: "Who runs the machines", Example: "hetzner"},
	}
}
