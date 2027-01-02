package kurel

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// A ConfigMap or Secret a component makes moves to the Flux namespace with the
// Flux object that reads it by name, as a trait's object does
// (go-kure/launcher#2345).

// fluxNSTransform builds app under the Flux namespace ns with tr, through the
// generated-object collision check, and returns every generated object keyed
// "Kind namespace/name" and the objects themselves.
func fluxNSTransform(tr *oam.Transformer, app *oam.Application, ns string, wait bool) (map[string]bool, oam.GeneratedDocument, error) {
	doc := oam.GeneratedDocument{Namespace: app.Metadata.Namespace, Name: app.Metadata.Name, Kind: app.Kind}
	cluster, err := tr.Transform(app, oam.TransformContext{
		FluxNamespace: ns, GroupsWaitForFluxObjects: wait, Domain: kurelDomain,
		Classes: append(append(prodIssuerClasses(), vaultStoreClasses()...), nginxIngressClass()),
	})
	if err != nil {
		return nil, doc, err
	}
	apps, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, doc, err
	}
	if err := oam.CheckInDocumentCollisions(apps); err != nil {
		return nil, doc, err
	}
	got := map[string]bool{}
	for _, a := range apps {
		doc.Objects = append(doc.Objects, a.Objects...)
		for _, o := range a.Objects {
			got[(*o).GetObjectKind().GroupVersionKind().Kind+" "+(*o).GetNamespace()+"/"+(*o).GetName()] = true
		}
	}
	return got, doc, nil
}

func fluxNSApp(name, namespace string, policies []oam.ApplicationPolicy, comps ...oam.Component) *oam.Application {
	return &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: name, Namespace: namespace},
		Spec:       oam.ApplicationSpec{Components: comps, Policies: policies},
	}
}

func fluxNSRepo(t *testing.T, refs map[string]any) oam.Component {
	t.Helper()
	return fluxNSComponent(t, "repo", "helmrepository", refs)
}

func esTarget(t *testing.T, name string, target map[string]any) oam.Component {
	t.Helper()
	return fluxNSComponent(t, name, "externalsecret", map[string]any{"target": target})
}

// An issuer of another API group is not the Issuer component of the same name,
// so the certificate moves.
func TestFluxNamespace_ForeignIssuerGroup(t *testing.T) {
	app := fluxNSApp("app", "default", nil, fluxNSRepo(t, map[string]any{"certSecretRef": secretRef("creds")}),
		fluxNSComponent(t, "ca", "issuer", nil),
		fluxNSComponent(t, "creds", "certificate", map[string]any{"secretName": "creds",
			"issuerRef": map[string]any{"name": "ca", "kind": "Issuer", "group": "issuers.example.com"}}))
	got, _, err := fluxNSTransform(NewBuiltinTransformer(), app, fluxNSTarget, false)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	requireObjects(t, got, "Certificate custom-flux/creds")
}

func TestFluxNamespace_ComponentInputsFollow(t *testing.T) {
	reads := map[string]any{"secretRef": secretRef("creds")}
	cases := []struct {
		name  string
		comps []oam.Component
		want  string
	}{
		{"secret", []oam.Component{fluxNSRepo(t, reads), fluxNSComponent(t, "creds", "secret", nil)},
			"Secret custom-flux/creds"},
		{"configmap", []oam.Component{
			fluxNSComponent(t, "rel", "helmrelease", map[string]any{"valuesFrom": []any{map[string]any{"kind": "ConfigMap", "name": "vals"}}}),
			fluxNSComponent(t, "vals", "configmap", nil)}, "ConfigMap custom-flux/vals"},
		{"externalsecret", []oam.Component{fluxNSRepo(t, reads), fluxNSComponent(t, "creds", "externalsecret", nil)},
			"ExternalSecret custom-flux/creds"},
		{"externalsecret target name", []oam.Component{fluxNSRepo(t, reads), esTarget(t, "es", map[string]any{"name": "creds"})},
			"ExternalSecret custom-flux/es"},
		{"externalsecret merging into a target", []oam.Component{fluxNSRepo(t, reads),
			esTarget(t, "es", map[string]any{"name": "creds", "creationPolicy": "Merge"})}, "ExternalSecret custom-flux/es"},
		{"certificate", []oam.Component{fluxNSRepo(t, map[string]any{"certSecretRef": secretRef("tls")}),
			fluxNSComponent(t, "crt", "certificate", map[string]any{"secretName": "tls"})}, "Certificate custom-flux/crt"},
		{"externalsecret that writes no Secret stays", []oam.Component{fluxNSRepo(t, reads),
			esTarget(t, "es", map[string]any{"name": "creds", "creationPolicy": "None"})}, "ExternalSecret default/es"},
		{"secret nothing reads stays", []oam.Component{fluxNSRepo(t, nil), fluxNSComponent(t, "creds", "secret", nil)},
			"Secret default/creds"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := fluxNSTransform(NewBuiltinTransformer(), fluxNSApp("app", "default", nil, tt.comps...), fluxNSTarget, false)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			requireObjects(t, got, tt.want)
		})
	}
	t.Run("the application's own namespace as Flux namespace", func(t *testing.T) {
		app := fluxNSApp("app", "default", nil, fluxNSRepo(t, reads), fluxNSComponent(t, "creds", "secret", nil),
			fluxNSComponent(t, "web", "deployment", envFromSecret("creds")))
		got, _, err := fluxNSTransform(NewBuiltinTransformer(), app, "default", false)
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		requireObjects(t, got, "Secret default/creds")
	})
}

// A model writes both the source and the ExternalSecret that makes the Secret
// the source reads.
func TestFluxNamespace_ModelComponentInputsFollow(t *testing.T) {
	m, err := model.Load([]byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: Model\nmetadata:\n  name: site.example.test\n  version: v1\n" +
		"spec:\n  outputs: {}\n  components:\n" +
		"    - id: source\n      type: ocirepository@v1\n      properties: {url: \"oci://registry.example.com/app\", interval: 10m, ref: {tag: v1}, secretRef: {name: repo-creds}}\n" +
		"    - id: creds\n      type: externalsecret@v1\n      properties:\n" +
		"        secretStoreRef: {name: vault, kind: ClusterSecretStore}\n        target: {name: repo-creds}\n" +
		"        data: [{secretKey: PASSWORD, remoteRef: {key: prod/app, property: password}}]\n"))
	if err != nil {
		t.Fatalf("model.Load: %v", err)
	}
	tr := NewBuiltinTransformer()
	if err := model.NewRegistry(tr).Register(m); err != nil {
		t.Fatalf("Register: %v", err)
	}
	app := fluxNSApp("app", "default", nil, oam.Component{Name: "front", Type: "site.example.test@v1", Properties: map[string]any{}})
	got, _, err := fluxNSTransform(tr, app, fluxNSTarget, false)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	requireObjects(t, got, "ExternalSecret custom-flux/front-creds")
}

func envFromSecret(name string) map[string]any {
	return map[string]any{"template": webTemplate(map[string]any{
		"containers": []any{map[string]any{"name": "app", "image": "ghcr.io/example/app:v1.0.0",
			"envFrom": []any{map[string]any{"secretRef": secretRef(name)}}}},
	})}
}

func webTemplate(spec map[string]any) map[string]any {
	return map[string]any{"metadata": map[string]any{"labels": map[string]any{"tier": "web"}}, "spec": spec}
}

// One object serves one namespace: a ConfigMap or Secret that a Flux object and
// an object of the application namespace both read is refused.
func TestFluxNamespace_ComponentInputRefusals(t *testing.T) {
	reads := map[string]any{"secretRef": secretRef("creds")}
	secret := func(t *testing.T) oam.Component { return fluxNSComponent(t, "creds", "secret", nil) }
	container := map[string]any{"name": "app", "image": "ghcr.io/example/app:v1.0.0"}
	both := "add a second component of the same kind"
	cases := []struct {
		name  string
		comps []oam.Component
		want  []string
	}{
		{"envFrom", []oam.Component{fluxNSRepo(t, reads), secret(t), fluxNSComponent(t, "web", "deployment", envFromSecret("creds"))},
			[]string{`component "creds"`, `component "repo"`, `Deployment "web" of component "web"`, both}},
		{"volume", []oam.Component{fluxNSRepo(t, reads), secret(t), fluxNSComponent(t, "web", "deployment", map[string]any{"template": webTemplate(map[string]any{
			"containers": []any{container},
			"volumes":    []any{map[string]any{"name": "c", "secret": map[string]any{"secretName": "creds"}}}})})},
			[]string{`Deployment "web"`, both}},
		{"image pull secret", []oam.Component{fluxNSRepo(t, reads), secret(t), fluxNSComponent(t, "web", "deployment", map[string]any{"template": webTemplate(map[string]any{
			"containers": []any{container}, "imagePullSecrets": []any{secretRef("creds")}})})},
			[]string{`Deployment "web"`, both}},
		{"pull secret of a ServiceAccount", []oam.Component{
			fluxNSComponent(t, "repo", "ocirepository", reads),
			esTarget(t, "login", map[string]any{"name": "creds"}),
			fluxNSComponent(t, "pull", "serviceaccount", map[string]any{"imagePullSecrets": []any{secretRef("creds")}})},
			[]string{`component "login"`, `component "repo"`, `ServiceAccount "pull" of component "pull"`, both}},
		{"ingress TLS", []oam.Component{fluxNSRepo(t, reads), secret(t),
			fluxNSComponent(t, "edge", "ingress", map[string]any{"tls": []any{map[string]any{"secretName": "creds"}}})},
			[]string{`Ingress "edge"`, both}},
		{"gateway certificate", []oam.Component{fluxNSRepo(t, reads), secret(t), fluxNSComponent(t, "gw", "gateway", map[string]any{"listeners": []any{map[string]any{
			"name": "https", "port": 443, "protocol": "HTTPS", "tls": map[string]any{"certificateRefs": []any{secretRef("creds")}}}}})},
			[]string{`Gateway "gw"`, both}},
		{"garage-key", []oam.Component{fluxNSRepo(t, reads),
			{Name: "creds", Type: "garage-key", Properties: map[string]any{"clusterRef": secretRef("garage")}}},
			[]string{`component "creds" (garage-key)`, `component "repo"`, "cannot be generated there"}},
		{"externalsecret with its own SecretStore", []oam.Component{fluxNSRepo(t, reads),
			fluxNSComponent(t, "local", "secretstore", nil),
			fluxNSComponent(t, "creds", "externalsecret", map[string]any{"secretStoreRef": secretRef("local")})},
			[]string{`component "creds" (externalsecret)`, `SecretStore "local"`, "cannot be generated there"}},
		{"certificate with its own Issuer", []oam.Component{fluxNSRepo(t, map[string]any{"certSecretRef": secretRef("creds")}),
			fluxNSComponent(t, "ca", "issuer", nil),
			fluxNSComponent(t, "creds", "certificate", map[string]any{"secretName": "creds", "issuerRef": secretRef("ca")})},
			[]string{`component "creds" (certificate)`, `Issuer "ca"`, "cannot be generated there"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := fluxNSTransform(NewBuiltinTransformer(), fluxNSApp("app", "default", nil, tt.comps...), fluxNSTarget, false)
			if err == nil {
				t.Fatal("build succeeded, want a refusal")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not contain %q", err, w)
				}
			}
		})
	}
}

// inBothOrders runs check on comps as written and reversed: which components
// move does not turn on their order.
func inBothOrders(t *testing.T, comps []oam.Component, check func(*testing.T, map[string]bool, error)) {
	t.Helper()
	reversed := slices.Clone(comps)
	slices.Reverse(reversed)
	for name, ordered := range map[string][]oam.Component{"as written": comps, "reversed": reversed} {
		t.Run(name, func(t *testing.T) {
			got, _, err := fluxNSTransform(NewBuiltinTransformer(), fluxNSApp("app", "default", nil, ordered...), fluxNSTarget, false)
			check(t, got, err)
		})
	}
}

func buildsObjects(want ...string) func(*testing.T, map[string]bool, error) {
	return func(t *testing.T, got map[string]bool, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		requireObjects(t, got, want...)
	}
}

// A component whose ConfigMap or Secret name the document already puts in the
// Flux namespace stays: a reader there reads that one.
func TestFluxNamespace_ComponentInputNameAlreadyThere(t *testing.T) {
	chart := oam.Component{Name: "chart", Type: "helm", Properties: map[string]any{
		"chart": "podinfo", "source": map[string]any{"url": "https://charts.example.com"},
		"valuesMode": "configMap", "values": map[string]any{"replicaCount": 2}, "valuesConfigMapName": "settings",
		"secretValues": map[string]any{"password": "not-a-real-one"}, "valuesSecretName": "credentials",
	}}
	release := fluxNSComponent(t, "rel", "helmrelease", map[string]any{"valuesFrom": []any{
		map[string]any{"kind": "ConfigMap", "name": "settings"},
		map[string]any{"kind": "Secret", "name": "credentials"},
	}})
	cases := []struct {
		name  string
		input oam.Component
		want  []string
	}{
		{"configmap", fluxNSComponent(t, "cfg", "configmap", map[string]any{"objectName": "settings"}),
			[]string{"ConfigMap custom-flux/settings", "ConfigMap default/settings"}},
		{"externalsecret", esTarget(t, "es", map[string]any{"name": "credentials"}),
			[]string{"Secret custom-flux/credentials", "ExternalSecret default/es"}},
		// One that merges writes into the Secret that is there, so it still goes to it.
		{"externalsecret merging", esTarget(t, "es", map[string]any{"name": "credentials", "creationPolicy": "Merge"}),
			[]string{"ExternalSecret custom-flux/es"}},
		{"externalsecret creating or merging", esTarget(t, "es", map[string]any{"name": "credentials", "creationPolicy": "CreateOrMerge"}),
			[]string{"ExternalSecret custom-flux/es"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			inBothOrders(t, []oam.Component{chart, release, tt.input}, buildsObjects(tt.want...))
		})
	}
	t.Run("only the component that holds the name reads it", func(t *testing.T) {
		for policy, want := range map[string]string{
			"Merge":         "ExternalSecret custom-flux/es",
			"CreateOrMerge": "ExternalSecret custom-flux/es",
			"Owner":         "ExternalSecret default/es",
		} {
			t.Run(policy, func(t *testing.T) {
				es := esTarget(t, "es", map[string]any{"name": "credentials", "creationPolicy": policy})
				inBothOrders(t, []oam.Component{chart, es}, buildsObjects("Secret custom-flux/credentials", want))
			})
		}
	})
	// A merging one goes to the Secret it writes into, and one object is in one
	// namespace: a workload that reads the name in the application's is refused.
	t.Run("a workload reads it too", func(t *testing.T) {
		es := esTarget(t, "es", map[string]any{"name": "credentials", "creationPolicy": "CreateOrMerge"})
		comps := []oam.Component{chart, es, fluxNSComponent(t, "web", "deployment", envFromSecret("credentials"))}
		inBothOrders(t, comps, func(t *testing.T, _ map[string]bool, err error) {
			if err == nil || !strings.Contains(err.Error(), `add a second component of the same kind for the workload`) {
				t.Fatalf("err = %v, want the workload's read refused", err)
			}
		})
	})
	// The group's Secret holds the name for the group's own reader, so a
	// second component that makes one stays.
	t.Run("a second maker after the group that holds the name", func(t *testing.T) {
		tr := NewBuiltinTransformer()
		tr.RegisterComponentLowering(secretPairRule{t})
		app := fluxNSApp("app", "default", nil, oam.Component{Name: "x", Type: "secret-pair"},
			fluxNSComponent(t, "b", "certificate", map[string]any{"secretName": "x"}))
		got, _, err := fluxNSTransform(tr, app, fluxNSTarget, false)
		buildsObjects("Secret custom-flux/x", "Certificate default/b")(t, got, err)
	})
	t.Run("two components that move to one name", func(t *testing.T) {
		comps := []oam.Component{fluxNSRepo(t, map[string]any{"secretRef": secretRef("creds")}),
			fluxNSComponent(t, "creds", "secret", nil),
			fluxNSComponent(t, "crt", "certificate", map[string]any{"secretName": "creds"})}
		inBothOrders(t, comps, func(t *testing.T, _ map[string]bool, err error) {
			if err == nil || !strings.Contains(err.Error(), "custom-flux/creds") {
				t.Fatalf("err = %v, want a collision in the Flux namespace", err)
			}
		})
	})
}

// secretPairRule lowers a "secret-pair" component to a same-name sibling group
// of a helmrepository and the Secret it reads.
type secretPairRule struct{ t *testing.T }

func (secretPairRule) ComponentType() string { return "secret-pair" }
func (r secretPairRule) LowerComponent(c *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	source := fluxNSComponent(r.t, c.Name, "helmrepository", map[string]any{"secretRef": secretRef(c.Name)})
	secret := fluxNSComponent(r.t, c.Name, "secret", nil)
	return oam.LoweringResult{Components: []oam.Component{source, secret}}, nil
}

// A read that an object of the application namespace answers is not a read of
// the moved component's.
func TestFluxNamespace_ComponentInputReadAnsweredAtHome(t *testing.T) {
	t.Run("a configmap trait", func(t *testing.T) {
		mounted := configMapTrait("vals")
		mounted.Properties["mountPath"] = "/etc/vals"
		mounted.Properties["container"] = "app"
		inBothOrders(t, []oam.Component{
			fluxNSComponent(t, "rel", "helmrelease", map[string]any{"valuesFrom": []any{map[string]any{"kind": "ConfigMap", "name": "web-vals"}}}),
			fluxNSComponent(t, "vals", "configmap", map[string]any{"objectName": "web-vals"}),
			fluxNSComponent(t, "web", "deployment", nil, mounted),
		}, buildsObjects("ConfigMap custom-flux/web-vals", "ConfigMap default/web-vals"))
	})
	t.Run("an external-secret trait", func(t *testing.T) {
		inBothOrders(t, []oam.Component{
			fluxNSRepo(t, map[string]any{"secretRef": secretRef("creds")}),
			fluxNSComponent(t, "creds", "secret", nil),
			fluxNSComponent(t, "web", "deployment", envFromSecret("creds"), externalSecretTrait("creds")),
		}, buildsObjects("Secret custom-flux/creds", "ExternalSecret default/creds"))
	})
	t.Run("not one that names no namespace", func(t *testing.T) {
		certificate := fluxNSComponent(t, "cert", "passthrough", map[string]any{"clusterScoped": true, "object": map[string]any{
			"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "metadata": map[string]any{"name": "tls"},
			"spec": map[string]any{"secretName": "creds", "issuerRef": map[string]any{"name": "ca"}, "dnsNames": []any{"a.example.com"}},
		}})
		inBothOrders(t, []oam.Component{
			fluxNSRepo(t, map[string]any{"secretRef": secretRef("creds")}),
			fluxNSComponent(t, "creds", "secret", nil),
			fluxNSComponent(t, "web", "deployment", envFromSecret("creds")),
			certificate,
		}, func(t *testing.T, _ map[string]bool, err error) {
			if err == nil || !strings.Contains(err.Error(), "one object is in one namespace") {
				t.Fatalf("err = %v, want the read of the moved Secret refused", err)
			}
		})
	})
}

// The name of a moved object is held in the Flux namespace.
func TestFluxNamespace_ComponentInputClaims(t *testing.T) {
	release := map[string]any{"valuesFrom": []any{map[string]any{"kind": "ConfigMap", "name": "rel-vals"}}}
	t.Run("a trait object of the same name there", func(t *testing.T) {
		app := fluxNSApp("app", "default", nil, fluxNSComponent(t, "rel", "helmrelease", release, configMapTrait("vals")),
			fluxNSComponent(t, "other", "configmap", map[string]any{"objectName": "rel-vals"}))
		_, _, err := fluxNSTransform(NewBuiltinTransformer(), app, fluxNSTarget, false)
		if err == nil || !strings.Contains(err.Error(), `name collision: ConfigMap "custom-flux/rel-vals"`) {
			t.Fatalf("err = %v, want a name collision in the Flux namespace", err)
		}
	})
	t.Run("two applications that share the Flux namespace", func(t *testing.T) {
		var docs []oam.GeneratedDocument
		for _, ns := range []string{"one", "two"} {
			app := fluxNSApp("app-"+ns, ns, nil, fluxNSRepo(t, map[string]any{"secretRef": secretRef("creds")}),
				fluxNSComponent(t, "creds", "secret", nil))
			app.Spec.Components[0].Name = "repo-" + ns
			_, doc, err := fluxNSTransform(NewBuiltinTransformer(), app, fluxNSTarget, false)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			docs = append(docs, doc)
		}
		err := oam.CheckCrossDocumentCollisions(docs)
		if err == nil || !strings.Contains(err.Error(), "creds") {
			t.Fatalf("err = %v, want a collision on Secret creds", err)
		}
	})
	t.Run("a later group than its reader", func(t *testing.T) {
		app := fluxNSApp("app", "default", dependsOn("creds", "repo"), fluxNSRepo(t, map[string]any{"secretRef": secretRef("creds")}),
			fluxNSComponent(t, "creds", "secret", nil))
		_, _, err := fluxNSTransform(NewBuiltinTransformer(), app, fluxNSTarget, true)
		if err == nil || !strings.Contains(err.Error(), `place component "creds" in group`) {
			t.Fatalf("err = %v, want the delivery-order refusal", err)
		}
	})
}
