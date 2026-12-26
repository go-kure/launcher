package registry_test

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/probe"
)

// The derived marks (go-kure/launcher#1956). A property launcher computes when it
// is left out carries PropertySchema.Derived. derivedRows holds one row per mark,
// and a row shows the computing: TestDerived_Rows runs its document, and
// TestDerived_EveryMarkHasARow holds the published marks and the rows equal.

// derivedRow is one derived property of the types it names.
type derivedRow struct {
	// types are component types, or trait types where trait is set.
	types []string
	trait bool
	// path is dotted, with "[]" after the key of an array to step into every item.
	path string
	// named says the mark's kind is oam.DerivedName: the value names an object
	// created for the component. Every other row is an oam.DerivedValue.
	named bool
	// doc is a document that leaves path out, for a component named name.
	doc func(typ, name string) []oam.Component
	// classes are the Cluster Profile classes the transform runs with.
	classes []oam.ClusterClass
	// flux is the transform's Flux namespace.
	flux string
	// write is the value launcher computes: authoring it at path gives the same
	// objects as leaving path out, and authoring other changes them.
	write func(name string) any
	other any
	// holds is for a value an author cannot write back: text the objects hold.
	holds func(name string) []string
	// drops is a sibling of the path's last key that the written document leaves
	// out, for an object that takes the place of a flat key.
	drops string
	// under limits holds to the values of these keys, wherever they sit.
	under []string
	// check shows a value on the handler's parsed config, where no object does.
	check func(t *testing.T, name string)
	// heldBy is "file:Test" of a test elsewhere that shows the value, where this
	// package cannot run the document (a chart render, which needs the chart).
	heldBy string
}

const derivedImage = "ghcr.io/example/app:1.0.0"

func derivedOne(typ, name string, props map[string]any) []oam.Component {
	return []oam.Component{{Name: name, Type: typ, Properties: props}}
}

// workload is a raw workload kind without a selector.
func derivedWorkload(typ, name string) []oam.Component {
	return derivedOne(typ, name, map[string]any{"template": map[string]any{
		"metadata": map[string]any{"labels": map[string]any{"tier": "web"}},
		"spec":     map[string]any{"containers": []any{map[string]any{"name": "app", "image": derivedImage}}},
	}})
}

func derivedWeb(typ, name string) []oam.Component {
	props := map[string]any{"image": derivedImage}
	if typ != "worker" {
		props["port"] = 8080
	}
	return derivedOne(typ, name, props)
}

// webWith is web with more properties.
func derivedWebWith(more map[string]any) func(typ, name string) []oam.Component {
	return func(typ, name string) []oam.Component {
		comps := derivedWeb(typ, name)
		// role-deployment, the member webservice and worker lower to, takes no port.
		if typ == "role-deployment" {
			delete(comps[0].Properties, "port")
		}
		maps.Copy(comps[0].Properties, more)
		return comps
	}
}

// onTrait is a webservice with one trait of the row's type.
func derivedOnTrait(props map[string]any) func(typ, name string) []oam.Component {
	return func(typ, name string) []oam.Component {
		comps := derivedWeb("webservice", name)
		comps[0].Traits = []oam.Trait{{Type: typ, Properties: maps.Clone(props)}}
		return comps
	}
}

// derivedRoute is a webservice whose Service has its own name, with the trait
// of the row's type.
func derivedRoute(props map[string]map[string]any) func(typ, name string) []oam.Component {
	return func(typ, name string) []oam.Component {
		comps := derivedOnTrait(props[typ])(typ, name)
		comps[0].Properties["serviceObjectName"] = name + "-svc"
		return comps
	}
}

// derivedSize is a quantity that differs between the two names a row runs with.
func derivedSize(name string) string { return map[string]string{"app": "3Gi", "second": "7Gi"}[name] }

// derivedSource is a value no handler can compute from the component name, one
// for each name a row runs with.
func derivedSource(name string) string {
	return map[string]string{"app": "orders-config", "second": "billing-keys"}[name]
}

// derivedVolume is a role component with one volume of more, whose value
// follows the name so that a copy cannot be told from a constant.
func derivedVolume(more func(name string) map[string]any) func(typ, name string) []oam.Component {
	return func(typ, name string) []oam.Component {
		volume := map[string]any{"name": "v", "mountPath": "/v"}
		maps.Copy(volume, more(name))
		return derivedWebWith(map[string]any{"volumes": []any{volume}})(typ, name)
	}
}

// derivedPort is a Service port for each of a row's two runs. The port rows hold
// the component name fixed, so no value computed from the name passes both.
func derivedPort(run string) int { return map[string]int{"app": 8443, "second": 5353}[run] }

// derivedPorted is a service component of two ports with the trait of the row's
// type: a route takes the first Service port, never its target or the second.
func derivedPorted(props map[string]map[string]any) func(typ, name string) []oam.Component {
	return func(typ, run string) []oam.Component {
		comps := derivedOne("service", "app", map[string]any{"ports": []any{
			map[string]any{"name": "first", "port": derivedPort(run), "targetPort": 7000},
			map[string]any{"name": "second", "port": 6000},
		}})
		comps[0].Traits = []oam.Trait{{Type: typ, Properties: maps.Clone(props[typ])}}
		return comps
	}
}

// derivedServiceless is a daemonset, which has no Service, with the trait of the
// row's type and its servicePort.
func derivedServiceless(props map[string]any) func(typ, name string) []oam.Component {
	return func(typ, run string) []oam.Component {
		comps := derivedWorkload("daemonset", "app")
		trait := maps.Clone(props)
		trait["servicePort"] = derivedPort(run)
		comps[0].Traits = []oam.Trait{{Type: typ, Properties: trait}}
		return comps
	}
}

// derivedNumber is the holds of a backend port written under key.
func derivedNumber(key string) func(string) []string {
	return func(name string) []string { return []string{key + ": " + strconv.Itoa(derivedPort(name)) + "\n"} }
}

func derivedOf(typ string, props map[string]any) func(string, string) []oam.Component {
	return func(_, name string) []oam.Component { return derivedOne(typ, name, maps.Clone(props)) }
}

func derivedFixed(v any) func(string) any { return func(string) any { return v } }

func derivedSuffixed(suffix string) func(string) any {
	return func(name string) any { return name + suffix }
}

func derivedContains(format ...string) func(string) []string {
	return func(name string) []string {
		out := make([]string, len(format))
		for i, f := range format {
			out[i] = strings.ReplaceAll(f, "NAME", name)
		}
		return out
	}
}

func derivedRows() []derivedRow {
	exposeIngress := []oam.ClusterClass{
		{Type: "networking.k8s.io/v1/IngressClass", Name: "nginx", Serves: []string{"public"}, Default: true},
		{Type: "cert-manager.io/v1/ClusterIssuer", Name: "letsencrypt", Serves: []string{"public"}, Default: true},
	}
	// The classes an authored route takes: an ingress the IngressClass, an
	// httproute that names no parent the Gateway.
	routeIngress := []oam.ClusterClass{{Type: "networking.k8s.io/v1/IngressClass", Name: "nginx", Default: true}}
	routeGateway := []oam.ClusterClass{{Type: "gateway.networking.k8s.io/v1/Gateway", Name: "gw", Namespace: "gateway-system", TLS: "gateway", Default: true}}
	kinds := []string{"deployment", "statefulset", "daemonset", "replicaset", "hardened-deployment", "hardened-statefulset", "hardened-daemonset"}
	roles := []string{"webservice", "worker"}
	chart := map[string]any{"chart": "podinfo", "version": "6.0.0", "source": map[string]any{"url": "https://charts.example.com"}}
	chartWith := func(more map[string]any) map[string]any {
		props := maps.Clone(chart)
		maps.Copy(props, more)
		return props
	}
	oci := map[string]any{"version": "1.0.0", "source": map[string]any{"url": "oci://registry.example.com/app"}}
	release := map[string]any{"chart": map[string]any{"spec": map[string]any{
		"chart": "podinfo", "sourceRef": map[string]any{"kind": "HelmRepository", "name": "repo"},
	}}}
	pg := func(more map[string]any) map[string]any {
		props := map[string]any{}
		maps.Copy(props, more)
		return props
	}
	backends := []string{"backend", "backendRefs"}
	ingressRules := []any{map[string]any{"host": "a.example.com", "paths": []any{map[string]any{}}}}
	ingress := map[string]any{"rules": ingressRules}
	ownPort := map[string]any{"rules": []any{map[string]any{}}, "parentRefs": []any{map[string]any{"name": "gw", "namespace": "infra"}}}
	expose := map[string]any{"hostnames": []any{"a.example.com"}}
	volsync := map[string]any{"sourcePVC": "data", "schedule": "0 3 * * *", "storageClassName": "fast",
		"volumeSnapshotClassName": "snap", "restore": map[string]any{"capacity": "1Gi"}}
	snapshots := []oam.ClusterClass{{Type: "snapshot.storage.k8s.io/v1/VolumeSnapshotClass", Name: "snap", Default: true}}
	secret := map[string]any{"secretName": "db", "store": "vault", "data": []any{map[string]any{"secretKey": "password"}}}
	rules := []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"pods"}, "verbs": []any{"get"}}}
	groups := []any{map[string]any{"name": "g", "rules": []any{map[string]any{"alert": "A", "expr": "up == 0"}}}}

	return []derivedRow{
		// The name of the object, on every kind that publishes objectName.
		{types: []string{"configmap"}, path: "objectName", named: true, doc: derivedOf("configmap", map[string]any{"data": map[string]any{"a": "b"}}),
			write: derivedSuffixed(""), other: "elsewhere"},

		{types: []string{"tls-certificate"}, path: "objectName", named: true,
			doc:   derivedOf("tls-certificate", map[string]any{"issuerRef": map[string]any{"name": "ca"}, "dnsNames": []any{"a.example.com"}}),
			write: derivedSuffixed(""), other: "elsewhere"},
		{types: []string{"hardened-deployment"}, path: "objectName", named: true, doc: derivedWorkload,
			write: derivedSuffixed(""), other: "elsewhere"},

		{types: []string{"webservice", "worker", "role-deployment"}, path: "volumes[].configMap",
			doc: derivedVolume(func(n string) map[string]any {
				return map[string]any{"type": "configMap", "configMapName": derivedSource(n)}
			}), drops: "configMapName",
			write: func(n string) any { return map[string]any{"name": derivedSource(n)} }, other: map[string]any{"name": "elsewhere"}},
		{types: []string{"webservice", "worker", "role-deployment"}, path: "volumes[].secret",
			doc: derivedVolume(func(n string) map[string]any { return map[string]any{"type": "secret", "secretName": derivedSource(n)} }), drops: "secretName",
			write: func(n string) any { return map[string]any{"secretName": derivedSource(n)} }, other: map[string]any{"secretName": "elsewhere"}},
		{types: []string{"webservice", "worker", "role-deployment"}, path: "volumes[].emptyDir",
			doc: derivedVolume(func(n string) map[string]any { return map[string]any{"type": "emptyDir", "sizeLimit": derivedSize(n)} }), drops: "sizeLimit",
			write: func(n string) any { return map[string]any{"sizeLimit": derivedSize(n)} }, other: map[string]any{"sizeLimit": "20Gi"}},

		{types: kinds, path: "selector", doc: derivedWorkload,
			write: func(n string) any {
				// A workload selects its own part; a Service with no pods selects the component.
				labels := derivedSelectorLabels(n)
				labels["gokure.dev/part"] = n
				return map[string]any{"matchLabels": labels}
			},
			other: map[string]any{"matchLabels": map[string]any{"tier": "web"}}},
		{types: []string{"service"}, path: "selector", doc: derivedOf("service", map[string]any{"ports": []any{map[string]any{"port": 80}}}),
			write: func(n string) any { return derivedSelectorLabels(n) }, other: map[string]any{"app": "elsewhere"}},
		{types: []string{"service"}, path: "ports[].targetPort", doc: derivedOf("service", map[string]any{"ports": []any{map[string]any{"port": 80}}}),
			write: derivedFixed(80), other: 81},
		{types: []string{"tls-certificate"}, path: "secretName", named: true,
			doc:   derivedOf("tls-certificate", map[string]any{"issuerRef": map[string]any{"name": "ca"}, "dnsNames": []any{"a.example.com"}}),
			write: derivedSuffixed("-tls"), other: "elsewhere"},

		{types: roles, path: "deploymentObjectName", named: true, doc: derivedWeb, write: derivedSuffixed(""), other: "elsewhere"},
		{types: roles, path: "serviceAccountObjectName", named: true, doc: derivedWeb, write: derivedSuffixed(""), other: "elsewhere"},
		{types: roles, path: "serviceAccountName", doc: derivedWeb, holds: derivedContains("serviceAccountName: NAME\n")},
		{types: []string{"webservice"}, path: "serviceObjectName", named: true, doc: derivedWeb, write: derivedSuffixed(""), other: "elsewhere"},
		// A non-RWX claim allows no other strategy, so the value is read from the objects.
		{types: roles, path: "topologySpreadConstraints", doc: derivedWebWith(map[string]any{"replicas": 3}),
			holds: derivedContains("topologyKey: kubernetes.io/hostname", "topologyKey: topology.kubernetes.io/zone")},

		{types: []string{"helm"}, path: "releaseName", named: true, doc: derivedOf("helm", chart), write: derivedSuffixed(""), other: "elsewhere"},
		{types: []string{"helmrelease"}, path: "releaseName", named: true, doc: derivedOf("helmrelease", release), write: derivedSuffixed(""), other: "elsewhere"},
		{types: []string{"helmtemplate"}, path: "releaseName", check: func(t *testing.T, name string) {
			if got := derivedChart(t, name, "https://charts.example.com").ReleaseName; got != name {
				t.Errorf("release name %q, want the component name %q", got, name)
			}
		}},
		{types: []string{"helm"}, path: "helmReleaseName", named: true, doc: derivedOf("helm", chart), write: derivedSuffixed(""), other: "elsewhere"},
		{types: []string{"helm"}, path: "source.kind", doc: derivedOf("helm", chart), under: []string{"sourceRef"}, holds: derivedContains("kind: HelmRepository\n")},
		{types: []string{"helmtemplate"}, path: "source.kind", check: func(t *testing.T, name string) {
			for url, want := range map[string]string{"https://charts.example.com": "HelmRepository", "oci://registry.example.com/app": "OCIRepository"} {
				if got := derivedChart(t, name, url).SourceKind; got != want {
					t.Errorf("%s: source kind %q, want %q", url, got, want)
				}
			}
		}},
		{types: []string{"helm"}, path: "source.name", named: true, doc: derivedOf("helm", chart), holds: derivedContains("name: probe-source-")},
		{types: []string{"helm"}, path: "valuesConfigMapName", named: true,
			doc: derivedOf("helm", chartWith(map[string]any{"valuesMode": "configMap", "values": map[string]any{"a": 1}})), holds: derivedContains("name: NAME-values-")},
		{types: []string{"helm"}, path: "valuesSecretName", named: true,
			doc: derivedOf("helm", chartWith(map[string]any{"secretValues": map[string]any{"password": "x"}})), holds: derivedContains("name: NAME-secret-values-")},
		{types: []string{"helm", "helmtemplate"}, path: "hookGroupNamePrefix", named: true, heldBy: "../../../kurel/hook_group_names_test.go:TestHookGroupNames_Defaults"},
		{types: []string{"helm", "helmtemplate"}, path: "layoutKustomizationName", named: true,
			heldBy: "../../../kurel/layout_kustomization_name_test.go:TestLayoutKustomizationName_Defaults"},
		{types: []string{"helm"}, path: "targetNamespace", doc: derivedOf("helm", chart), flux: "flux-system", write: derivedFixed("default"), other: "elsewhere"},
		{types: []string{"helmrelease"}, path: "targetNamespace", doc: derivedOf("helmrelease", release), flux: "flux-system", write: derivedFixed("default"), other: "elsewhere"},
		{types: []string{"helmrelease"}, path: "storageNamespace", doc: derivedOf("helmrelease", release), flux: "flux-system", write: derivedFixed("default"), other: "elsewhere"},

		{types: []string{"oci"}, path: "source.objectName", named: true, doc: derivedOf("oci", oci), write: derivedSuffixed(""), other: "elsewhere"},
		{types: []string{"oci"}, path: "kustomizationName", named: true, doc: derivedOf("oci", oci), write: derivedSuffixed(""), other: "elsewhere"},
		{types: []string{"oci"}, path: "source.name", named: true,
			doc: func(_, name string) []oam.Component {
				return append(derivedOne("oci", name, maps.Clone(oci)), derivedOne("oci", name+"-two", maps.Clone(oci))...)
			},
			holds: derivedContains("name: probe-source-")},

		{types: []string{"postgresql"}, path: "clusterObjectName", named: true, doc: derivedOf("postgresql", pg(nil)), write: derivedSuffixed(""), other: "elsewhere"},
		{types: []string{"postgresql"}, path: "poolerName", named: true, doc: derivedOf("postgresql", pg(map[string]any{"pooler": map[string]any{"enabled": true}})),
			write: derivedSuffixed("-pooler"), other: "elsewhere"},
		{types: []string{"postgresql"}, path: "databases[].objectName", named: true,
			doc:   derivedOf("postgresql", pg(map[string]any{"databases": []any{map[string]any{"name": "shop", "owner": "shop"}}})),
			write: derivedSuffixed("-shop"), other: "elsewhere"},
		{types: []string{"postgresql"}, path: "imageName", doc: derivedOf("postgresql", pg(nil)),
			write: derivedFixed("ghcr.io/cloudnative-pg/postgresql:16"), other: "ghcr.io/cloudnative-pg/postgresql:15"},
		{types: []string{"postgresql"}, path: "backup.objectStoreObjectName", named: true,
			doc: derivedOf("postgresql", pg(map[string]any{"backup": map[string]any{"objectStore": map[string]any{
				"destinationPath": "s3://bucket/path",
				"s3Credentials":   map[string]any{"inheritFromIAMRole": true},
			}}})),
			write: derivedSuffixed(""), other: "elsewhere"},

		{trait: true, types: []string{"ingress"}, path: "name", named: true, doc: derivedOnTrait(ingress), classes: routeIngress, write: derivedSuffixed("-ingress"), other: "elsewhere"},
		{trait: true, types: []string{"httproute"}, path: "name", named: true, doc: derivedOnTrait(ownPort), write: derivedSuffixed("-httproute"), other: "elsewhere"},
		{trait: true, types: []string{"ingress", "httproute"}, path: "serviceName",
			doc: derivedRoute(map[string]map[string]any{"ingress": ingress, "httproute": ownPort}), classes: routeIngress,
			under: backends, holds: derivedContains("name: NAME-svc\n")},
		{trait: true, types: []string{"expose"}, path: "serviceName",
			doc: derivedRoute(map[string]map[string]any{"expose": expose}), classes: exposeIngress,
			under: backends, holds: derivedContains("name: NAME-svc\n")},
		{trait: true, types: []string{"ingress"}, path: "servicePort",
			doc: derivedPorted(map[string]map[string]any{"ingress": ingress}), classes: routeIngress,
			under: backends, holds: derivedNumber("number")},
		{trait: true, types: []string{"httproute"}, path: "servicePort",
			doc:   derivedPorted(map[string]map[string]any{"httproute": ownPort}),
			under: backends, holds: derivedNumber("port")},
		{trait: true, types: []string{"expose"}, path: "servicePort",
			doc: derivedPorted(map[string]map[string]any{"expose": expose}), classes: exposeIngress,
			under: backends, holds: derivedNumber("number")},
		{trait: true, types: []string{"ingress"}, path: "rules[].paths[].backend",
			doc: derivedOnTrait(map[string]any{"rules": []any{map[string]any{"host": "a.example.com",
				"paths": []any{map[string]any{"port": 8080}}}}}),
			classes: routeIngress, write: derivedSuffixed(""), other: "elsewhere"},
		// The own backend routes to no other port, so the value is read from the objects.
		{trait: true, types: []string{"ingress"}, path: "rules[].paths[].port",
			doc: derivedPorted(map[string]map[string]any{"ingress": ingress}), classes: routeIngress,
			under: backends, holds: derivedNumber("number")},
		// A component with no Service has no first port: the path takes the trait's.
		{trait: true, types: []string{"ingress"}, path: "rules[].paths[].port",
			doc: derivedServiceless(ingress), classes: routeIngress, under: backends, holds: derivedNumber("number")},
		{trait: true, types: []string{"httproute"}, path: "parentRefs",
			doc: derivedOnTrait(map[string]any{"rules": []any{map[string]any{}}}), classes: routeGateway,
			write: derivedFixed([]any{map[string]any{"name": "gw", "namespace": "gateway-system"}}),
			other: []any{map[string]any{"name": "other", "namespace": "infra"}}},
		{trait: true, types: []string{"httproute"}, path: "rules[].backendRefs", doc: derivedOnTrait(ownPort),
			write: func(n string) any { return []any{map[string]any{"name": n, "port": 8080}} },
			other: []any{map[string]any{"name": "elsewhere", "port": 8080}}},
		{trait: true, types: []string{"expose"}, path: "secretName", named: true, doc: derivedOnTrait(expose), classes: exposeIngress, write: derivedSuffixed("-tls"), other: "elsewhere"},
		{trait: true, types: []string{"expose"}, path: "rules", doc: derivedOnTrait(expose), classes: exposeIngress,
			write: derivedFixed([]any{map[string]any{"host": "a.example.com", "paths": []any{map[string]any{}}}}),
			other: []any{map[string]any{"host": "b.example.com", "paths": []any{map[string]any{}}}}},

		{trait: true, types: []string{"volsync"}, path: "name", named: true, doc: derivedOnTrait(volsync), classes: snapshots, write: derivedFixed("data-backup"), other: "elsewhere"},
		{trait: true, types: []string{"volsync"}, path: "repository", doc: derivedOnTrait(volsync), classes: snapshots, write: derivedSuffixed("-volsync-secret"), other: "elsewhere"},
		{trait: true, types: []string{"volsync"}, path: "restore.name", named: true, doc: derivedOnTrait(volsync), classes: snapshots, write: derivedFixed("data-restore"), other: "elsewhere"},
		{trait: true, types: []string{"volsync"}, path: "restore.storageClassName", doc: derivedOnTrait(volsync), classes: snapshots, write: derivedFixed("fast"), other: "slow"},
		{trait: true, types: []string{"volsync"}, path: "restore.volumeSnapshotClassName", doc: derivedOnTrait(volsync), classes: snapshots, write: derivedFixed("snap"), other: "elsewhere"},
		{trait: true, types: []string{"scaler"}, path: "hpaName", named: true, doc: derivedOnTrait(map[string]any{"minReplicas": 2, "maxReplicas": 5}),
			write: derivedSuffixed("-hpa"), other: "elsewhere"},
		{trait: true, types: []string{"scaler"}, path: "pdbName", named: true, doc: derivedOnTrait(map[string]any{"minReplicas": 2, "maxReplicas": 5, "enablePDB": true}),
			write: derivedSuffixed("-pdb"), other: "elsewhere"},
		{trait: true, types: []string{"disruption"}, path: "pdbName", named: true, doc: derivedOnTrait(map[string]any{"maxUnavailable": 1}),
			write: derivedSuffixed("-pdb"), other: "elsewhere"},
		{trait: true, types: []string{"rbac"}, path: "name", named: true, doc: derivedOnTrait(map[string]any{"rules": rules}), write: derivedSuffixed(""), other: "elsewhere"},
		{trait: true, types: []string{"rbac"}, path: "serviceAccountName",
			// A rendered pod names the account.
			doc: func(typ, name string) []oam.Component {
				comps := derivedOne("manifests", name, map[string]any{"inline": "apiVersion: apps/v1\nkind: Deployment\nmetadata:\n  name: " + name +
					"\nspec:\n  selector:\n    matchLabels:\n      app: " + name + "\n  template:\n    metadata:\n      labels:\n        app: " + name +
					"\n    spec:\n      serviceAccountName: " + derivedSource(name) + "\n      containers:\n        - name: c\n          image: " + derivedImage + "\n"})
				comps[0].Traits = []oam.Trait{{Type: typ, Properties: map[string]any{"rules": rules}}}
				return comps
			},
			write: func(name string) any { return derivedSource(name) }, other: "elsewhere"},
		{trait: true, types: []string{"networkpolicy"}, path: "name", named: true,
			doc:   derivedOnTrait(map[string]any{"ingress": []any{map[string]any{"ports": []any{map[string]any{"port": 8080}}}}}),
			write: derivedSuffixed("-allow"), other: "elsewhere"},
		{trait: true, types: []string{"monitoring"}, path: "scrapeName", named: true, doc: derivedOnTrait(map[string]any{}), write: derivedSuffixed(""), other: "elsewhere"},
		{trait: true, types: []string{"monitoring"}, path: "ruleName", named: true, doc: derivedOnTrait(map[string]any{"rules": groups}),
			write: derivedSuffixed("-rules"), other: "elsewhere"},
		{trait: true, types: []string{"monitoring"}, path: "port", doc: derivedOnTrait(map[string]any{}), write: derivedFixed("http"), other: 9090},
		{trait: true, types: []string{"external-secret"}, path: "targetSecretName", named: true, doc: derivedOnTrait(secret), write: derivedFixed("db"), other: "elsewhere"},
		{trait: true, types: []string{"external-secret"}, path: "data",
			doc:   derivedOnTrait(map[string]any{"secretName": "db", "store": "vault", "remoteRef": map[string]any{"key": "k"}}),
			holds: derivedContains("secretKey: db\n")},
		{trait: true, types: []string{"external-secret"}, path: "data[].remoteRef", doc: derivedOnTrait(secret),
			write: derivedFixed(map[string]any{"key": "default/db", "property": "password"}),
			other: map[string]any{"key": "elsewhere"}},
		{trait: true, types: []string{"external-secret"}, path: "data[].remoteRef.key", doc: derivedOnTrait(secret), write: derivedFixed("default/db"), other: "elsewhere"},
		{trait: true, types: []string{"external-secret"}, path: "data[].remoteRef.property", doc: derivedOnTrait(secret), write: derivedFixed("password"), other: "elsewhere"},
	}
}

// derivedSelectorLabels is the selector of component n in derivedObjects'
// application.
func derivedSelectorLabels(n string) map[string]any {
	return map[string]any{"gokure.dev/application": "probe", "gokure.dev/component": n}
}

// derivedObjects runs comps as one application and returns the generated objects.
func derivedObjects(r derivedRow, comps []oam.Component) (string, error) {
	tr := newTransformer()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "probe", Namespace: "default"},
		Spec:       oam.ApplicationSpec{Components: comps},
	}
	validated, err := tr.ValidateAuthoredProperties(app)
	if err != nil {
		return "", err
	}
	cluster, _, err := tr.TransformWithPolicy(validated, oam.TransformContext{
		Namespace: "default", FluxNamespace: r.flux, Policy: probe.NoPolicy(),
		Classes: append(slices.Clone(r.classes), oam.ClusterClass{Name: "vault", Type: "external-secrets.io/v1/ClusterSecretStore", Default: true}),
	})
	if err != nil {
		return "", err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return "", err
	}
	out, err := yaml.Marshal(apps)
	return string(out), err
}

// derivedUnder is the YAML of every value the generated objects hold under one
// of keys.
func derivedUnder(t *testing.T, objects string, keys []string) string {
	t.Helper()
	var tree any
	if err := yaml.Unmarshal([]byte(objects), &tree); err != nil {
		t.Fatalf("the generated objects: %v", err)
	}
	var found []any
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(v)) {
				if slices.Contains(keys, k) {
					found = append(found, v[k])
				}
				walk(v[k])
			}
		case []any:
			for _, item := range v {
				walk(item)
			}
		}
	}
	walk(tree)
	out, err := yaml.Marshal(found)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// derivedChart parses a helmtemplate component that leaves out all but its url,
// version and chart.
func derivedChart(t *testing.T, name, url string) *components.HelmTemplateConfig {
	t.Helper()
	props := map[string]any{"version": "1.0.0", "source": map[string]any{"url": url}}
	if !strings.HasPrefix(url, "oci://") {
		props["chart"] = "podinfo"
	}
	cfg, err := (&components.HelmTemplateHandler{}).ToApplicationConfig(&oam.Component{Name: name, Type: "helmtemplate", Properties: props}, "default")
	if err != nil {
		t.Fatal(err)
	}
	return cfg.(*components.HelmTemplateConfig)
}

// derivedSet writes value at the path segments below props, copying what it
// passes through.
func derivedSet(t *testing.T, props map[string]any, segs []string, value any) map[string]any {
	t.Helper()
	out := maps.Clone(props)
	if out == nil {
		out = map[string]any{}
	}
	key, items := strings.CutSuffix(segs[0], "[]")
	switch {
	case items:
		list, ok := out[key].([]any)
		if !ok {
			t.Fatalf("the document holds no list at %q", key)
		}
		next := make([]any, len(list))
		for i, item := range list {
			m, ok := item.(map[string]any)
			if !ok {
				t.Fatalf("item %d of %q is no map", i, key)
			}
			next[i] = derivedSet(t, m, segs[1:], value)
		}
		out[key] = next
	case len(segs) == 1:
		out[key] = value
	default:
		child, _ := out[key].(map[string]any)
		out[key] = derivedSet(t, child, segs[1:], value)
	}
	return out
}

// authored is r's document for typ and name with value written at the row's path.
func derivedAuthored(t *testing.T, r derivedRow, typ, name string, value any) []oam.Component {
	t.Helper()
	comps := r.doc(typ, name)
	segs := strings.Split(r.path, ".")
	if r.drops != "" {
		for _, item := range comps[0].Properties["volumes"].([]any) {
			delete(item.(map[string]any), r.drops)
		}
	}
	if r.trait {
		comps[0].Traits[0].Properties = derivedSet(t, comps[0].Traits[0].Properties, segs, value)
		return comps
	}
	comps[0].Properties = derivedSet(t, comps[0].Properties, segs, value)
	return comps
}

// derivedHolder fails where the test a row names as its proof is gone.
func derivedHolder(t *testing.T, heldBy string) {
	t.Helper()
	file, test, _ := strings.Cut(heldBy, ":")
	source, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("the row is held by %s: %v", heldBy, err)
	}
	if !strings.Contains(string(source), "func "+test+"(") {
		t.Errorf("the row is held by %s, and the file declares no such test", heldBy)
	}
}

func TestDerived_Rows(t *testing.T) {
	for _, r := range derivedRows() {
		for _, typ := range r.types {
			t.Run(typ+"/"+r.path, func(t *testing.T) {
				if r.heldBy != "" {
					derivedHolder(t, r.heldBy)
					return
				}
				if r.check != nil {
					for _, name := range []string{"app", "second"} {
						r.check(t, name)
					}
					return
				}
				if r.write == nil && r.holds == nil {
					t.Fatal("the row shows nothing: set write, holds or heldBy")
				}
				// Two names: a value computed from the name follows it.
				for _, name := range []string{"app", "second"} {
					left, err := derivedObjects(r, r.doc(typ, name))
					if err != nil {
						t.Fatalf("%s: the document that leaves %s out: %v", name, r.path, err)
					}
					if r.under != nil {
						left = derivedUnder(t, left, r.under)
					}
					if r.holds != nil {
						for _, want := range r.holds(name) {
							if !strings.Contains(left, want) {
								t.Errorf("%s: the objects hold no %q:\n%s", name, want, left)
							}
						}
						continue
					}
					written, err := derivedObjects(r, derivedAuthored(t, r, typ, name, r.write(name)))
					if err != nil {
						t.Fatalf("%s: writing %v at %s: %v", name, r.write(name), r.path, err)
					}
					if written != left {
						t.Errorf("%s: writing %v at %s changes the objects:\n--- left out\n%s\n--- written\n%s", name, r.write(name), r.path, left, written)
					}
					changed, err := derivedObjects(r, derivedAuthored(t, r, typ, name, r.other))
					if err != nil {
						t.Fatalf("%s: writing %v at %s: %v", name, r.other, r.path, err)
					}
					if changed == left {
						t.Errorf("%s: writing %v at %s changes nothing, so the equality shows nothing", name, r.other, r.path)
					}
				}
			})
		}
	}
}

// derivedNodes calls visit for every node of every published property schema.
func derivedNodes(visit func(position, typ, path string, s oam.PropertySchema)) {
	set := newTransformer().HandlerSchemas()
	var walk func(position, typ, path string, s oam.PropertySchema)
	walk = func(position, typ, path string, s oam.PropertySchema) {
		visit(position, typ, path, s)
		for k, child := range s.Properties {
			walk(position, typ, path+"."+k, child)
		}
		if s.Items != nil {
			walk(position, typ, path+"[]", *s.Items)
		}
		if s.AdditionalPropertiesSchema != nil {
			walk(position, typ, path+"{}", *s.AdditionalPropertiesSchema)
		}
	}
	for position, types := range map[string]map[string]map[string]oam.PropertySchema{
		"component": set.Components, "trait": set.Traits, "policy": set.Policies,
	} {
		for typ, props := range types {
			for k, s := range props {
				walk(position, typ, k, s)
			}
		}
	}
}

func TestDerived_EveryMarkHasARow(t *testing.T) {
	marked := map[string]oam.DerivedKind{}
	var withObjectName []string
	derivedNodes(func(position, typ, path string, s oam.PropertySchema) {
		if position == "component" && path == "objectName" {
			withObjectName = append(withObjectName, typ)
		}
		if (s.Derived == "") != (s.DerivedKind == "") {
			t.Errorf("%s %s %s: derived is %q and derivedKind %q, want both or neither", position, typ, path, s.Derived, s.DerivedKind)
		}
		if s.Derived != "" {
			marked[position+" "+typ+" "+path] = s.DerivedKind
		}
	})

	rows := map[string]oam.DerivedKind{}
	for _, r := range derivedRows() {
		position, types := "component", r.types
		if r.trait {
			position = "trait"
		}
		// One row stands for objectName on every kind that publishes it.
		if r.path == "objectName" && !r.trait {
			types = withObjectName
		}
		kind := oam.DerivedValue
		if r.named {
			kind = oam.DerivedName
		}
		for _, typ := range types {
			rows[position+" "+typ+" "+r.path] = kind
		}
	}

	for _, key := range slices.Sorted(maps.Keys(rows)) {
		switch got := marked[key]; got {
		case "":
			t.Errorf("%s: a row shows launcher computes it, and the schema has no derived mark", key)
		case rows[key]:
		default:
			t.Errorf("%s: published as derivedKind %q, and its row says %q", key, got, rows[key])
		}
	}
	for _, key := range slices.Sorted(maps.Keys(marked)) {
		if rows[key] == "" {
			t.Errorf("%s: marked derived, and no row of derivedRows shows it", key)
		}
	}
}

// derivedWords are the ways a description says a value is filled when the
// property is left out.
var derivedWords = regexp.MustCompile(`[Cc]omponent name|<component|[Ll]eft out, |[Ww]hen unset it is set|[Dd]efaults to (<|"<|the component|secret[A-Z]|port\.)`)

// derivedExempt names, by "position type path", a property whose description
// uses those words and that is not derived, with the reason.
var derivedExempt = map[string]string{
	"trait certificate name":                           "required; the words say how the object name is composed from it",
	"trait cilium-networkpolicy name":                  "required; the words say how the object name is composed from it",
	"trait configmap name":                             "required; the words say how the object name is composed from it",
	"trait expose name":                                "optional; the words say how the object name is composed from it",
	"trait pvc name":                                   "required; the words say how the object name is composed from it",
	"trait ingress managedTLS.secretName":              "platform-reserved: no document writes it",
	"component artifactgenerator artifacts[]":          "the controller applies the default; launcher writes nothing",
	"component artifactgenerator serviceAccountName":   "the words say what the controller checks without one",
	"component vm-agent serviceAccountName":            "the operator creates the roles; launcher writes nothing",
	"component vm-estimator storage":                   "the operator creates the section; launcher writes nothing",
	"component postgresql backup.schedules[]":          "names the object a schedule becomes; no property is left out",
	"component postgresql backup.schedules[].name":     "required",
	"component postgresql recovery.source.objectStore": "names the object it becomes; the block is authored",
	"trait monitoring interval":                        "left out, nothing is written",
	"trait monitoring path":                            "left out, nothing is written",

	// The CRD's words name a default name prefix, and launcher writes nothing.
	"component vl-distributed zoneCommon.vlcluster.spec.useLegacyNaming": "the operator's own choice of names",
	"component vl-distributed zones[].vlcluster.spec.useLegacyNaming":    "the operator's own choice of names",
	"component vm-distributed zoneCommon.vmcluster.spec.useLegacyNaming": "the operator's own choice of names",
	"component vm-distributed zones[].vmcluster.spec.useLegacyNaming":    "the operator's own choice of names",
}

// A new derivation has no row yet. This catches one whose description says so.
func TestDerived_DescriptionSaysSo(t *testing.T) {
	used := map[string]bool{}
	var missing []string
	derivedNodes(func(position, typ, path string, s oam.PropertySchema) {
		if s.Derived != "" || !derivedWords.MatchString(s.Description) {
			return
		}
		key := position + " " + typ + " " + path
		if _, ok := derivedExempt[key]; ok {
			used[key] = true
			return
		}
		missing = append(missing, key+": "+s.Description)
	})
	slices.Sort(missing)
	for _, m := range missing {
		t.Errorf("the description says the value is filled and the property has no derived mark; mark it, or record why not in derivedExempt:\n  %s", m)
	}
	for key := range derivedExempt {
		if !used[key] {
			t.Errorf("derivedExempt has %q, which matches nothing", key)
		}
	}
}
