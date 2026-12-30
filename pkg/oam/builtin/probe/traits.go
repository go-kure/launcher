package probe

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// withTrait is a deployment with one trait. The deployment fills nothing of its
// own, so the probe holds the fills of the trait only.
func withTrait(name string, trait oam.Trait, fills []Fill) Probe {
	comps := rawWorkload("deployment", "app", nil, nil)
	comps[0].Traits = []oam.Trait{trait}
	return Probe{
		Name:       name,
		Components: comps,
		Fills:      fills,
	}
}

// traitFill is a fill the report holds under a trait, made by the library's own
// rule: the same in each policy state that renders.
func traitFill(trait, path string, value, other any) Fill {
	return Fill{Component: "app", Trait: trait, TraitIndex: 0, Path: path, WithPolicy: oam.SourceBuiltin, WithoutPolicy: oam.SourceBuiltin,
		ValueWithPolicy: value, ValueWithoutPolicy: value, Other: other}
}

// policyFill is a fill the environment's policy makes under a trait: one of its
// defaults, for a property the document leaves out.
func policyFill(trait, path string, value, other any) Fill {
	return Fill{Component: "app", Trait: trait, Path: path, WithPolicy: oam.SourcePolicy, ValueWithPolicy: value, Other: other}
}

// refusedWithoutPolicy states that the probe's document is refused, with text in
// the error, where no policy fills it. A refused state has no report, so no row
// states a source or a value there.
func refusedWithoutPolicy(p Probe, text string) Probe {
	p.RefusedWithoutPolicy = text
	for i := range p.Fills {
		p.Fills[i].WithoutPolicy = ""
		p.Fills[i].ValueWithoutPolicy = nil
	}
	return p
}

// derived is a fill the report holds under a trait for a value the handler
// computes from the component (a name, a backend, a target secret): the same in
// each policy state that renders, and stated as a source only. No value an author
// writes is the computed one, so check B does not show the library applies it.
func derived(trait, path string) Fill {
	return Fill{Component: "app", Trait: trait, Path: path, WithPolicy: oam.SourceBuiltin, WithoutPolicy: oam.SourceBuiltin}
}

// traitProbes are the probes of the traits whose fills the report names. They
// show what these documents trigger. A fill of a trait the documents below do
// not meet is not seen, and a trait with no probe here is not covered.
func traitProbes() []Probe {
	tf := traitFill
	peer := map[string]any{"podSelector": map[string]any{"matchLabels": map[string]any{"app": "client"}}}
	route := func(match map[string]any) map[string]any {
		return map[string]any{
			"servicePort": 8080,
			"parentRefs":  []any{map[string]any{"name": "gw", "namespace": "infra"}},
			"rules":       []any{map[string]any{"matches": []any{match}}},
		}
	}
	// The scaler owns the replica count, so the Deployment is built without one.
	// The raw deployment declares no replicas default, so nothing is left out here.
	scaler := withTrait("deployment with a scaler", oam.Trait{Type: "scaler", Properties: map[string]any{
		"minReplicas": 2, "maxReplicas": 5,
	}}, []Fill{tf("scaler", "cpuUtilization", 80, 70), derived("scaler", "hpaName")})
	// With neither bound authored the policy's scaling default fills both, and
	// without one the document is refused.
	unbounded := refusedWithoutPolicy(withTrait("deployment with a scaler without bounds",
		oam.Trait{Type: "scaler", Properties: map[string]any{}}, []Fill{
			policyFill("scaler", "minReplicas", 2, 3), policyFill("scaler", "maxReplicas", 4, 5),
			tf("scaler", "cpuUtilization", 80, 70), derived("scaler", "hpaName"),
		}), "minReplicas must be >= 1")
	// The same for a claim with no size, which the policy's storage default fills.
	unsized := refusedWithoutPolicy(withTrait("deployment with a claim without a size",
		oam.Trait{Type: "pvc", Properties: map[string]any{"name": "data"}}, []Fill{
			policyFill("pvc", "size", "7Gi", "1Gi"),
			tf("pvc", "accessModes", []any{"ReadWriteOnce"}, []any{"ReadWriteMany"}),
		}), "size: required")
	// The trait writes constraints from two replicas, so the document authors two
	// and the deployment reports no replicas. It takes no property: the fill is a
	// field of the Deployment, stated as a source only.
	spread := withTrait("deployment with a topology spread", oam.Trait{Type: "topology-spread", Properties: map[string]any{}},
		[]Fill{derived("topology-spread", spreadPath)})
	spread.Components[0].Properties["replicas"] = 2
	// At restricted the profile fills three properties the workload did not author.
	// readOnlyRootFilesystem can be written either way. The other two cannot be
	// written the other way at restricted (the trait refuses runAsNonRoot: false
	// and the level refuses allowPrivilegeEscalation: true), so no Other value
	// shows they reach an object: they are stated as a source only, and the
	// registry tests hold the objects of an authored value equal to the fill's.
	secure := withTrait("deployment with a restricted security context", oam.Trait{Type: "security-context", Properties: map[string]any{
		"psaLevel": "restricted",
	}}, []Fill{
		derived("security-context", "runAsNonRoot"), derived("security-context", "allowPrivilegeEscalation"),
		tf("security-context", "readOnlyRootFilesystem", true, false),
	})
	// baseline and privileged fill nothing, so the report holds no entry.
	baseline := withTrait("deployment with a baseline security context", oam.Trait{Type: "security-context", Properties: map[string]any{
		"psaLevel": "baseline",
	}}, nil)
	certificate := withTrait("deployment with a certificate", oam.Trait{Type: "certificate", Properties: map[string]any{
		"name": "tls", "dnsNames": []any{"a.example.com"},
	}}, []Fill{
		tf("certificate", "duration", "2160h", "100h"),
		tf("certificate", "renewBefore", "360h", "10h"),
	})
	certificate.Classes = []oam.ClusterClass{{Name: "letsencrypt", Type: "cert-manager.io/v1/ClusterIssuer", Default: true}}
	externalSecret := withTrait("deployment with an external secret", oam.Trait{Type: "external-secret", Properties: map[string]any{
		"secretName": "db",
		"data":       []any{map[string]any{"secretKey": "password"}},
	}}, []Fill{
		tf("external-secret", "refreshInterval", "1h", "30m"),
		derived("external-secret", "data[0].remoteRef.key"), derived("external-secret", "data[0].remoteRef.property"), derived("external-secret", "targetSecretName"),
	})
	externalSecret.Classes = []oam.ClusterClass{{Name: "vault", Type: "external-secrets.io/v1/ClusterSecretStore", Default: true}}
	ingress := withTrait("deployment with an ingress", oam.Trait{Type: "ingress", Properties: map[string]any{
		"servicePort": 8080,
		"rules":       []any{map[string]any{"host": "a.example.com", "paths": []any{map[string]any{}}}},
	}}, []Fill{
		tf("ingress", "rules[0].paths[0].path", "/", "/api"),
		tf("ingress", "rules[0].paths[0].pathType", "Prefix", "Exact"),
		derived("ingress", "name"), derived("ingress", "rules[0].paths[0].backend"), derived("ingress", "rules[0].paths[0].port"),
	})
	ingress.Classes = []oam.ClusterClass{{Name: "nginx", Type: "networking.k8s.io/v1/IngressClass", Default: true}}
	// The route names no Gateway, so the profile's default Gateway class does.
	classRoute := withTrait("deployment with an http route on the profile's gateway", oam.Trait{Type: "httproute", Properties: map[string]any{
		"servicePort": 8080, "rules": []any{map[string]any{}},
	}}, []Fill{derived("httproute", "name"), derived("httproute", "rules[0].backendRefs")})
	classRoute.Classes = []oam.ClusterClass{{Name: "gw", Type: "gateway.networking.k8s.io/v1/Gateway", Namespace: "infra", TLS: "gateway", Default: true}}
	return []Probe{
		spread, secure, baseline, certificate, externalSecret,
		withTrait("deployment with a volsync backup", oam.Trait{Type: "volsync", Properties: map[string]any{
			"sourcePVC": "data", "schedule": "0 3 * * *",
		}}, []Fill{
			tf("volsync", "copyMethod", "Snapshot", "Direct"),
			tf("volsync", "pruneIntervalDays", 14, 7),
			tf("volsync", "retain.daily", 7, 1),
			tf("volsync", "retain.weekly", 4, 1),
			tf("volsync", "retain.monthly", 3, 1),
			derived("volsync", "name"), derived("volsync", "repository"),
		}),
		scaler, unbounded, unsized,
		withTrait("deployment with a network policy", oam.Trait{Type: "networkpolicy", Properties: map[string]any{
			"ingress": []any{map[string]any{"from": []any{peer}, "ports": []any{map[string]any{"port": 8080}}}},
			"egress":  []any{map[string]any{"to": []any{peer}, "ports": []any{map[string]any{"port": 5432}}}},
		}}, []Fill{
			tf("networkpolicy", "ingress[0].ports[0].protocol", "TCP", "UDP"),
			tf("networkpolicy", "egress[0].ports[0].protocol", "TCP", "UDP"),
			derived("networkpolicy", "name"),
		}),
		ingress,
		withTrait("deployment with an http route", oam.Trait{Type: "httproute", Properties: route(map[string]any{
			"path":    map[string]any{},
			"headers": []any{map[string]any{"name": "x-tenant", "value": "a"}},
		})}, []Fill{
			tf("httproute", "rules[0].matches[0].path.type", "PathPrefix", "Exact"),
			tf("httproute", "rules[0].matches[0].path.value", "/", "/api"),
			tf("httproute", "rules[0].matches[0].headers[0].type", "Exact", "RegularExpression"),
			derived("httproute", "name"), derived("httproute", "rules[0].backendRefs"),
		}),
		classRoute,
		withTrait("deployment with a claim", oam.Trait{Type: "pvc", Properties: map[string]any{
			"name": "data", "size": "1Gi",
		}}, []Fill{tf("pvc", "accessModes", []any{"ReadWriteOnce"}, []any{"ReadWriteMany"})}),
		// Mounted, the ReadWriteOnce claim also sets the strategy, a field of the
		// Deployment, stated as a source only.
		withTrait("deployment mounting a claim", oam.Trait{Type: "pvc", Properties: map[string]any{
			"name": "data", "size": "1Gi", "mountPath": "/data", "container": "app",
		}}, []Fill{derived("pvc", "accessModes"), derived("pvc", "strategy.type")}),
	}
}
