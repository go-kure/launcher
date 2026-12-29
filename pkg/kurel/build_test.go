package kurel

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
)

// The pipeline Render and Build share sends no request in a package build, also
// for a host that a policy lets a build reach.
func TestRunPipeline_PackageBuildSendsNoRequest(t *testing.T) {
	var connections atomic.Int32
	srv := httptest.NewUnstartedServer(http.NotFoundHandler())
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	host, _, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	app, err := oam.ParseWithExtraTypes([]byte(oneComponent("web", "manifests", `{url: "`+srv.URL+`/a.yaml"}`)), nil, NewBuiltinTransformer().LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	run := func(packageBuild bool) int32 {
		before := connections.Load()
		ctx := oam.TransformContext{Domain: kurelDomain, Policy: &internalHostsPolicy{hosts: []string{host}}, PackageBuild: packageBuild}
		if _, _, err := runPipeline(NewBuiltinTransformer(), app, "the application", nil, oam.ClusterProfileSpec{}, ctx); err == nil {
			t.Fatal("the server answers 404: the build cannot succeed")
		}
		return connections.Load() - before
	}
	if got := run(false); got != 1 {
		t.Fatalf("control: %d connections, want 1", got)
	}
	if got := run(true); got != 0 {
		t.Errorf("package build: %d connections, want 0", got)
	}
}

const buildPkgHead = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
`

// buildWeb is one webservice entry of a package.
func buildWeb(id, more string) string {
	return "    - id: " + id + "\n      type: webservice@v1\n      properties:\n        image: ghcr.io/example/api:v1.0.0\n        port: 8080\n" + more
}

// buildPkgManifests is one manifests entry of a package holding doc.
func buildPkgManifests(id, doc string) string {
	return "    - id: " + id + "\n      type: manifests@v1\n      properties:\n        inline: |\n          " +
		strings.ReplaceAll(strings.TrimSpace(doc), "\n", "\n          ") + "\n"
}

func buildInput(t *testing.T, doc string) BuildInput {
	t.Helper()
	return BuildInput{Package: valuesPkg(t, doc), Name: "shop", Namespace: "prod"}
}

func mustBuild(t *testing.T, in BuildInput) *BuildResult {
	t.Helper()
	res, err := Build(context.Background(), in)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return res
}

func objectNames(res *BuildResult) []string {
	var out []string
	for _, o := range res.Objects {
		out = append(out, (*o).GetObjectKind().GroupVersionKind().Kind+"/"+(*o).GetName())
	}
	return out
}

// Two components that do not read each other give the same bytes in either
// order of the document.
func TestBuild_IndependentComponentsInEitherOrder(t *testing.T) {
	build := func(components string) []byte {
		return mustBuild(t, buildInput(t, buildPkgHead+"  components:\n"+components)).YAML
	}
	one := build(buildWeb("api", "") + buildWeb("worker", ""))
	other := build(buildWeb("worker", "") + buildWeb("api", ""))
	if len(one) == 0 || !bytes.Equal(one, other) {
		t.Errorf("the order of the document changed the output:\n%s\n---- swapped ----\n%s", one, other)
	}
}

// The order of the objects is that of docs/kurel/design.md §9 item 6: by
// dependency level, within a level by id, the parts of an entry as its rule
// emits them.
func TestBuild_ObjectOrder(t *testing.T) {
	doc := buildPkgHead + "  components:\n" +
		buildWeb("zz", "") +
		buildWeb("api", "        env:\n          - {name: DB_HOST, value: \"${ components.db.service.name }\"}\n") +
		"    - id: orders\n      type: datastore@v1\n      properties:\n" + datastoreMinimal +
		buildWeb("db", "")
	got := objectNames(mustBuild(t, buildInput(t, doc)))
	want := []string{
		// Level 0: db, orders and zz by id.
		"Deployment/shop-db", "Service/shop-db", "ServiceAccount/shop-db",
		"Service/shop-orders-headless", "Service/shop-orders-client", "StatefulSet/shop-orders-store",
		"Deployment/shop-zz", "Service/shop-zz", "ServiceAccount/shop-zz",
		// Level 1: api reads db.
		"Deployment/shop-api", "Service/shop-api", "ServiceAccount/shop-api",
	}
	if !slices.Equal(got, want) {
		t.Errorf("objects =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A read of an output of a component that lowers into parts of other names
// orders the reader after every part.
func TestBuild_ReadOfALoweredDatastore(t *testing.T) {
	doc := buildPkgHead + "  components:\n" +
		buildWeb("api", "        env:\n          - {name: DB_HOST, value: \"${ components.orders.client.name }\"}\n") +
		"    - id: orders\n      type: datastore@v1\n      properties:\n" + datastoreMinimal
	res := mustBuild(t, buildInput(t, doc))
	want := []string{
		"Service/shop-orders-headless", "Service/shop-orders-client", "StatefulSet/shop-orders-store",
		"Deployment/shop-api", "Service/shop-api", "ServiceAccount/shop-api",
	}
	if got := objectNames(res); !slices.Equal(got, want) {
		t.Errorf("objects =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !bytes.Contains(res.YAML, []byte("value: shop-orders-client")) {
		t.Errorf("api does not read the client Service's name:\n%s", res.YAML)
	}
}

// A value written into a Secret reaches the output and neither the report nor a
// refusal of the secret component.
func TestBuild_SecretValueNotInReportOrError(t *testing.T) {
	const value = "s3cr3t-Value-0451"
	doc := func(property string) string {
		return buildPkgHead + "  inputs:\n    token: {type: string}\n  components:\n" +
			"    - id: login\n      type: secret@v1\n      properties:\n        " + property + ": {password: \"${ inputs.token }\"}\n"
	}
	in := buildInput(t, doc("stringData"))
	in.Values = Values{Set: []string{"token=" + value}}
	res := mustBuild(t, in)
	encoded := base64.StdEncoding.EncodeToString([]byte(value))
	var written struct {
		Data map[string][]byte `json:"data"`
	}
	if err := yaml.Unmarshal(res.YAML, &written); err != nil {
		t.Fatalf("the output: %v", err)
	}
	if got := objectNames(res); !slices.Equal(got, []string{"Secret/shop-login"}) || string(written.Data["password"]) != value {
		t.Fatalf("the value did not reach the Secret:\n%s", res.YAML)
	}
	if report := fmt.Sprintf("%+v", res.Report); strings.Contains(report, value) || strings.Contains(report, encoded) {
		t.Errorf("the report holds the value: %s", report)
	}

	// data takes base64, so the same value is refused there.
	in = buildInput(t, doc("data"))
	in.Values = Values{Set: []string{"token=" + value}}
	_, err := Build(context.Background(), in)
	if err == nil || !strings.Contains(err.Error(), "data.password: invalid base64") {
		t.Fatalf("err = %v, want the refusal of a value of data that is not base64", err)
	}
	if strings.Contains(err.Error(), value) || strings.Contains(err.Error(), encoded) {
		t.Errorf("the refusal quotes the value: %v", err)
	}
}

// In an ordered build the ExternalSecret two components share goes ahead of
// every level.
func TestBuild_SharedSecretInOrderedBuild(t *testing.T) {
	doc := buildPkgHead + "  components:\n" +
		secretPkgComponent("api", "", dbTrait) +
		secretPkgComponent("worker", "", dbTrait) +
		"  policies:\n    - name: order\n      type: dependency\n      properties:\n        rules:\n          - {component: worker, dependsOn: [api]}\n"
	in := buildInput(t, doc)
	in.Profile = secretProfile(t, secretTraitProfile)
	got := objectNames(mustBuild(t, in))
	want := []string{
		"ExternalSecret/shop-db",
		"Deployment/shop-api", "Service/shop-api", "ServiceAccount/shop-api",
		"Deployment/shop-worker", "Service/shop-worker", "ServiceAccount/shop-worker",
	}
	if !slices.Equal(got, want) {
		t.Errorf("objects =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestBuild_SameBytesEveryTime(t *testing.T) {
	doc := buildPkgHead + "  components:\n" + buildWeb("api", "") +
		"    - id: orders\n      type: datastore@v1\n      properties:\n" + datastoreMinimal
	first := mustBuild(t, buildInput(t, doc)).YAML
	for range 19 {
		if got := mustBuild(t, buildInput(t, doc)).YAML; !bytes.Equal(first, got) {
			t.Fatalf("a second build differs:\n%s\n----\n%s", first, got)
		}
	}
}

// An error gives no result.
func TestBuild_Refusals(t *testing.T) {
	configMap := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: same\ndata: {a: b}\n"
	for name, tc := range map[string]struct{ spec, values, want string }{
		"a value of the wrong type": {
			spec:   "  inputs:\n    replicas: {type: integer, default: 1}\n  components:\n" + buildWeb("api", "        replicas: \"${ inputs.replicas }\"\n"),
			values: "replicas: many\n",
			want:   "replicas",
		},
		"a failing check": {
			spec: "  checks:\n    - expr: \"${ false }\"\n      message: never holds\n  components:\n" + buildWeb("api", ""),
			want: "never holds",
		},
		"two objects of one name": {
			spec: "  components:\n" + buildPkgManifests("one", configMap) + buildPkgManifests("two", configMap),
			want: "same",
		},
		"a Helm kind": {
			spec: "  components:\n" + buildPkgManifests("chart", helmReleaseDoc),
			want: "HelmRelease",
		},
		"a url to fetch": {
			spec: "  components:\n    - id: remote\n      type: manifests@v1\n      properties: {url: \"https://manifests.example.test/a.yaml\"}\n",
			want: "is refused in a package build",
		},
		"an object in another namespace": {
			spec: "  components:\n" + buildPkgManifests("other", "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n  namespace: elsewhere\ndata: {a: b}\n"),
			want: "elsewhere",
		},
	} {
		t.Run(name, func(t *testing.T) {
			in := buildInput(t, buildPkgHead+tc.spec)
			if tc.values != "" {
				in.Values.Files = files(tc.values)
			}
			res, err := Build(context.Background(), in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one mentioning %q", err, tc.want)
			}
			if res != nil {
				t.Errorf("result = %+v, want none beside an error", res)
			}
		})
	}
}

func TestBuild_Cancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := Build(ctx, buildInput(t, buildPkgHead+"  components:\n"+buildWeb("api", "")))
	if !errors.Is(err, context.Canceled) || res != nil {
		t.Errorf("result %v, err %v, want no result and context.Canceled", res, err)
	}
}

// A package orders its components by what they read and declare, so the tier
// annotation is refused. A loaded package cannot write it; one built in Go can.
func TestBuild_TierAnnotationRefused(t *testing.T) {
	in := buildInput(t, buildPkgHead+"  components:\n"+buildWeb("api", ""))
	in.Package.Spec.Components[0].Annotations = map[string]string{kurelDomain + "/tier": "infra"}
	res, err := Build(context.Background(), in)
	if err == nil || !strings.Contains(err.Error(), "/tier") || res != nil {
		t.Errorf("result %v, err %v, want the tier annotation refused", res, err)
	}
}

// The report says what the build decided.
func TestBuild_Report(t *testing.T) {
	doc := buildPkgHead + `  inputs:
    mail: {type: boolean, default: false}
    spare: {type: string, default: unused}
  components:
` + buildWeb("web", "      traits:\n        - {type: secret@v1, properties: {"+dbTrait+"}}\n") +
		"    - id: mailer\n      type: webservice@v1\n      when: \"${ inputs.mail }\"\n      properties: {image: \"ghcr.io/example/mail:v1.0.0\", port: 2525}\n"
	in := buildInput(t, doc)
	in.Namespace = ""
	in.Profile = secretProfile(t, secretTraitProfile)
	in.Values = Values{Files: files("mail: false\n"), Set: []string{"mail=false"}}
	got := mustBuild(t, in).Report

	if got.PackageName != "shop.example.org" || got.PackageVersion != "v1.0.0" || got.Profile != "cluster.yaml" {
		t.Errorf("package %q %q profile %q", got.PackageName, got.PackageVersion, got.Profile)
	}
	if got.Name != "shop" || got.Namespace != "default" || !got.NamespaceDefaulted {
		t.Errorf("name %q namespace %q defaulted %v", got.Name, got.Namespace, got.NamespaceDefaulted)
	}
	if want := []string{"a.yaml", "--set mail"}; !slices.Equal(got.ValueSources, want) {
		t.Errorf("value sources = %q, want %q", got.ValueSources, want)
	}
	if want := []BuiltComponent{{ID: "web", Name: "shop-web", Type: "webservice@v1"}}; !reflect.DeepEqual(got.Components, want) {
		t.Errorf("components = %+v, want %+v", got.Components, want)
	}
	mail := []ConditionRead{{Name: "inputs.mail", Value: "false"}}
	if want := []SkippedComponent{{ID: "mailer", When: "${ inputs.mail }", Reads: mail}}; !reflect.DeepEqual(got.NotBuilt, want) {
		t.Errorf("not built = %+v, want %+v", got.NotBuilt, want)
	}
	wantAPIs := []string{"apps/v1/Deployment", "external-secrets.io/v1/ExternalSecret", "v1/Service", "v1/ServiceAccount"}
	if !slices.Equal(got.APIs, wantAPIs) {
		t.Errorf("APIs = %q, want %q", got.APIs, wantAPIs)
	}
	if len(got.Secrets) != 1 || got.Secrets[0].SecretName != "shop-db" || got.Secrets[0].Store != "vault" {
		t.Errorf("secrets = %+v, want the one of the trait, from the store", got.Secrets)
	}
	if len(got.Classes) == 0 {
		t.Error("no class resolution, want the store of the secret")
	}
	if want := (Warning{Path: "inputs.spare", Text: unreadInput}); !slices.Contains(got.Warnings, want) {
		t.Errorf("warnings = %+v, want %+v among them", got.Warnings, want)
	}
}

// A component that is built carries the condition and the list of its entry, so
// a report says why it could have been left out.
func TestBuild_ReportsTheConditionOfABuiltComponent(t *testing.T) {
	doc := buildPkgHead + "  inputs:\n    mail: {type: boolean, default: true}\n  components:\n" +
		"    - id: mailer\n      name: \"mail-${ n }\"\n      forEach: {in: \"${ ['a'] }\", as: n}\n" +
		"      type: webservice@v1\n      when: \"${ inputs.mail }\"\n" +
		"      properties: {image: \"ghcr.io/example/mail:v1.0.0\", port: 2525}\n"

	got := mustBuild(t, buildInput(t, doc)).Report.Components

	want := []BuiltComponent{{ID: "mailer", Name: "mail-a", Type: "webservice@v1", When: "${ inputs.mail }", ForEach: "${ ['a'] }",
		Reads: []ConditionRead{{Name: "inputs.mail", Value: "true"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("components = %+v, want %+v", got, want)
	}
}
