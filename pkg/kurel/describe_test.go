package kurel

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-kure/launcher/pkg/oam"
)

// What a package can do, without values (go-kure/launcher#2081).

const describeApp = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: shop.example.org, version: v1.2.0, description: A shop.}
spec:
  inputs:
    exposure:
      type: class
      of: [gateway.networking.k8s.io/v1/Gateway, networking.k8s.io/v1/IngressClass]
      default: internal
    image:
      type: image
      default: {registry: ghcr.io, repository: example/shop, tag: "1.0.0"}
    worker: {type: image}
    replicas: {type: integer, default: 1}
    search:
      type: object
      enabledByDefault: true
      properties:
        size: {type: string, default: 1Gi}
    legacy:
      type: object
      enabledByDefault: false
      properties:
        note: {type: string, default: old}
  exclusive:
    - keys: [search, legacy]
  locals:
    - name: disk
      expr: "${ inputs.replicas > 1 ? 'shared' : 'bulk' }"
  components:
    - id: app
      type: webservice@v1
      properties: {image: "${ inputs.image.ref }", port: 8080}
      traits:
        - type: secret@v1
          properties:
            name: db
            description: Login
            keys: [{key: password, env: PGPASSWORD}, {key: ca.crt, file: /etc/ca.crt, required: false}]
        - type: pvc@v1
          properties: {name: data, size: 1Gi, mountPath: /data, class: "${ inputs.replicas > 1 ? 'shared' : 'bulk' }"}
        - type: pvc@v1
          properties: {name: cache, size: 1Gi, mountPath: /cache, class: "${ locals.disk }"}
        - type: pvc@v1
          properties: {name: logs, size: 1Gi, mountPath: /logs, class: fast}
        - type: expose@v1
          properties: {class: "${ inputs.exposure }", hostnames: [shop.example.com]}
    - id: admin
      type: webservice@v1
      when: "${ inputs.legacy.enabled && platform.hasAPI('cilium.io/v2') }"
      properties: {image: "ghcr.io/example/admin:1", port: 8080}
      traits:
        - type: expose@v1
          properties: {hostnames: ["${ 'admin.' + platform.domain('internal') }"]}
`

const describeProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: prod}
spec:
  apis: [cilium.io/v2]
  classes:
    - {name: ssd, type: storage.k8s.io/v1/StorageClass, default: true, serves: [fast]}
    - {name: hdd, type: storage.k8s.io/v1/StorageClass, serves: [bulk]}
    - {name: gw-public, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateway-system, serves: [public], tls: gateway, hostnames: ["*.example.com"]}
    - {name: gw-internal, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateway-system, default: true, serves: [internal], tls: gateway, hostnames: ["*.apps.example.internal"]}
    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true, keyPattern: "apps/{namespace}/{name}/{secret}"}
`

const (
	storageKind = "storage.k8s.io/v1/StorageClass"
	gatewayKind = "gateway.networking.k8s.io/v1/Gateway"
	ingressKind = "networking.k8s.io/v1/IngressClass"
)

func describeLoad(t *testing.T, docs map[string]string) *Package {
	t.Helper()
	fsys := fstest.MapFS{}
	for name, content := range docs {
		fsys[name] = &fstest.MapFile{Data: []byte(content)}
	}
	pkg, err := Load(context.Background(), fsys)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return pkg
}

func describeDocs(t *testing.T, docs map[string]string, in DescribeInput) *Description {
	t.Helper()
	in.Package = describeLoad(t, docs)
	got, err := Describe(context.Background(), in)
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}
	return got
}

func describeShop(t *testing.T, in DescribeInput) *Description {
	t.Helper()
	return describeDocs(t, map[string]string{"package.yaml": describeApp}, in)
}

// classUse is the one use that key names: "inputs.<input>", or
// "<component> <trait> <property>".
func classUse(t *testing.T, d *Description, key string) ClassUse {
	t.Helper()
	var found []ClassUse
	for _, use := range d.Classes {
		name := "inputs." + use.Input
		if use.Input == "" {
			name = use.Component + " " + use.Trait + " " + use.Property
		}
		if name == key {
			found = append(found, use)
		}
	}
	if len(found) == 0 {
		t.Fatalf("no class use %q in %+v", key, d.Classes)
	}
	return found[0]
}

func choice(alias, class, kind string, how oam.ClassHow, hosts ...string) ClassChoice {
	return ClassChoice{Alias: alias, Class: class, Kind: kind, How: how, Hosts: hosts}
}

func TestDescribe_Package(t *testing.T) {
	d := describeShop(t, DescribeInput{})
	if d.PackageName != "shop.example.org" || d.PackageVersion != "v1.2.0" || d.Text != "A shop." || d.Profile != "" {
		t.Errorf("package = %q %q %q, profile %q", d.PackageName, d.PackageVersion, d.Text, d.Profile)
	}
	search := d.Inputs["search"]
	if search.EnabledByDefault == nil || !*search.EnabledByDefault {
		t.Errorf("search is on by default, got %+v", search)
	}
	if len(d.Exclusive) != 1 || !slices.Equal(d.Exclusive[0].Keys, []string{"search", "legacy"}) {
		t.Errorf("exclusive = %+v", d.Exclusive)
	}
	want := []Image{{Reference: "ghcr.io/example/shop:1.0.0", Inputs: []string{"image"}}}
	if !reflect.DeepEqual(d.Images, want) {
		t.Errorf("images = %+v, want %+v", d.Images, want)
	}
	if want := []Source{{Kind: "Package", Name: "shop.example.org", File: "package.yaml"}}; !reflect.DeepEqual(d.Sources, want) {
		t.Errorf("sources = %+v", d.Sources)
	}
}

// The inputs are a copy: a caller may change them.
func TestDescribe_InputsAreACopy(t *testing.T) {
	pkg := describeLoad(t, map[string]string{"package.yaml": describeApp})
	d, err := Describe(context.Background(), DescribeInput{Package: pkg})
	if err != nil {
		t.Fatal(err)
	}
	d.Inputs["search"].Properties["size"] = oam.PropertySchema{}
	*d.Inputs["search"].EnabledByDefault = false
	d.Inputs["exposure"].Of[0] = "changed"
	in := pkg.Spec.Inputs
	if in["search"].Properties["size"].Type != "string" || !*in["search"].EnabledByDefault || in["exposure"].Of[0] != gatewayKind {
		t.Errorf("the package was changed: %+v", in)
	}
}

func TestDescribe_Classes(t *testing.T) {
	d := describeShop(t, DescribeInput{})
	route := []string{gatewayKind, ingressKind}
	cases := map[string]ClassUse{
		"inputs.exposure":       {Input: "exposure", Kinds: route, Written: "internal", Aliases: []string{"public", "internal"}, Bounded: true},
		"app expose@v1 class":   {Component: "app", Trait: "expose@v1", Property: "class", Kinds: route, Written: "${ inputs.exposure }", Aliases: []string{"public", "internal"}, Bounded: true},
		"admin expose@v1 class": {Component: "admin", Trait: "expose@v1", Property: "class", Kinds: route, Bounded: true, MayBeUnset: true},
	}
	for key, want := range cases {
		if got := classUse(t, d, key); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, want %+v", key, got, want)
		}
	}
	var pvc []ClassUse
	for _, use := range d.Classes {
		if use.Trait == "pvc@v1" {
			pvc = append(pvc, use)
		}
	}
	storage := []string{storageKind}
	want := []ClassUse{
		{Component: "app", Trait: "pvc@v1", Property: "class", Kinds: storage, Written: "${ inputs.replicas > 1 ? 'shared' : 'bulk' }", Aliases: []string{"shared", "bulk"}, Bounded: true},
		// A local is read by none of the bounded shapes.
		{Component: "app", Trait: "pvc@v1", Property: "class", Kinds: storage, Written: "${ locals.disk }", Aliases: []string{"fast", "bulk", "local", "shared"}, MayBeUnset: true},
		{Component: "app", Trait: "pvc@v1", Property: "class", Kinds: storage, Written: "fast", Aliases: []string{"fast"}, Bounded: true},
	}
	if !reflect.DeepEqual(pvc, want) {
		t.Errorf("pvc = %+v\nwant %+v", pvc, want)
	}
}

func TestDescribe_ClassChoices(t *testing.T) {
	d := describeShop(t, DescribeInput{Profile: secretProfile(t, describeProfile)})
	if d.Profile != "cluster.yaml" {
		t.Errorf("profile = %q", d.Profile)
	}
	public := choice("public", "gw-public", gatewayKind, oam.ClassServes, "*.example.com")
	internal := choice("internal", "gw-internal", gatewayKind, oam.ClassServes, "*.apps.example.internal")
	for _, key := range []string{"inputs.exposure", "app expose@v1 class"} {
		if got, want := classUse(t, d, key).Choices, []ClassChoice{public, internal}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, want %+v", key, got, want)
		}
	}
	unwritten := choice("", "gw-internal", gatewayKind, oam.ClassDefaulted, "*.apps.example.internal")
	if got, want := classUse(t, d, "admin expose@v1 class").Choices, []ClassChoice{unwritten}; !reflect.DeepEqual(got, want) {
		t.Errorf("unwritten = %+v, want %+v", got, want)
	}
	pvc := classUse(t, d, "app pvc@v1 class").Choices
	if len(pvc) != 2 || pvc[0].Alias != "shared" || pvc[0].Class != "" || pvc[0].Refusal == "" {
		t.Errorf("no class serves shared, and it has no fallback: %+v", pvc)
	}
	if len(pvc) == 2 && !reflect.DeepEqual(pvc[1], choice("bulk", "hdd", storageKind, oam.ClassServes)) {
		t.Errorf("bulk = %+v", pvc[1])
	}
}

// An Ingress has the zones of the issuer that signs for it.
func TestDescribe_CertificateZones(t *testing.T) {
	profile := `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: prod}
spec:
  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, serves: [internal], hostnames: ["*.apps.example.internal"]}
    - {name: corp-ca, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [internal], zones: [example.internal]}
`
	d := describeShop(t, DescribeInput{Profile: secretProfile(t, profile)})
	got := classUse(t, d, "app expose@v1 class").Choices
	if len(got) != 2 || got[0].Refusal == "" {
		t.Fatalf("choices = %+v", got)
	}
	want := choice("internal", "nginx", ingressKind, oam.ClassServes, "*.apps.example.internal")
	want.CertificateZones = []string{"example.internal"}
	if !reflect.DeepEqual(got[1], want) {
		t.Errorf("internal = %+v, want %+v", got[1], want)
	}
	if zones := classUse(t, d, "inputs.exposure").Choices[1].CertificateZones; zones != nil {
		t.Errorf("an input is no route, got zones %v", zones)
	}
}

// Where the IngressClass's controller holds certificates, a build of a covered
// host asks no issuer, and a description does not know the hosts: a missing
// issuer is no refusal there (go-kure/launcher#2335).
func TestDescribe_ClassCertificate(t *testing.T) {
	profile := `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: prod}
spec:
  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public, internal], certificateHostnames: ["*.apps.example.internal"]}
    - {name: corp-ca, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [internal], zones: [example.internal]}
`
	d := describeShop(t, DescribeInput{Profile: secretProfile(t, profile)})
	got := classUse(t, d, "app expose@v1 class").Choices
	if len(got) != 2 || got[0].Class != "nginx" || got[0].Refusal != "" || got[0].CertificateZones != nil {
		t.Fatalf("choices = %+v, want public on nginx without a refusal", got)
	}
	if !slices.Equal(got[1].CertificateZones, []string{"example.internal"}) {
		t.Errorf("zones = %v, want the issuer's", got[1].CertificateZones)
	}
}

// A written classType narrows what an alias of expose can come to.
func TestDescribe_ClassType(t *testing.T) {
	doc := secretPkgHead + secretPkgComponent("web", "") +
		"      traits:\n        - {type: expose@v1, properties: {class: public, classType: ingress, hostnames: [a.example.com]}}\n"
	d := describeDocs(t, map[string]string{"package.yaml": doc}, DescribeInput{})
	if got := classUse(t, d, "web expose@v1 class"); !slices.Equal(got.Kinds, []string{ingressKind}) {
		t.Errorf("kinds = %v", got.Kinds)
	}
}

// A class read from a key of an open map is bounded by the map's entry schema.
func TestDescribe_ClassInMap(t *testing.T) {
	doc := strings.Replace(secretPkgHead, "  components:\n",
		"  inputs:\n    disks:\n      type: object\n      additionalPropertiesSchema: {type: class, of: ["+storageKind+"]}\n"+
			"  components:\n", 1) +
		secretPkgComponent("web", "") +
		"      traits:\n        - {type: pvc@v1, properties: {name: data, size: 1Gi, mountPath: /data, class: '${ inputs.disks.data }'}}\n"
	d := describeDocs(t, map[string]string{"package.yaml": doc}, DescribeInput{})
	got := classUse(t, d, "web pvc@v1 class")
	if !got.Bounded || !got.MayBeUnset || len(got.Aliases) == 0 {
		t.Errorf("use = %+v", got)
	}
}

func TestDescribe_Conditions(t *testing.T) {
	d := describeShop(t, DescribeInput{})
	want := []Condition{{Component: "admin", When: "${ inputs.legacy.enabled && platform.hasAPI('cilium.io/v2') }"}}
	if !reflect.DeepEqual(d.Conditions, want) {
		t.Errorf("conditions = %+v, want %+v", d.Conditions, want)
	}
}

func TestDescribe_Secrets(t *testing.T) {
	uses := []Condition{{Component: "app", Trait: "secret@v1"}}
	cases := []struct {
		name                                string
		in                                  DescribeInput
		namespace, secret, store, remoteKey string
	}{
		{"placeholders", DescribeInput{}, "{namespace}", "{name}-db", "", "{name}/db"},
		{"store", DescribeInput{Profile: secretProfile(t, describeProfile)}, "{namespace}", "{name}-db", "vault", "apps/{namespace}/{name}/db"},
		{"named", DescribeInput{Name: "shop", Namespace: "prod", Profile: secretProfile(t, describeProfile)}, "prod", "shop-db", "vault", "apps/prod/shop/db"},
		{"name only", DescribeInput{Name: "shop"}, "{namespace}", "shop-db", "", "shop/db"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := describeShop(t, tc.in).Secrets
			// A key has a property only where a store fills it, as in a build.
			keys := []oam.RequiredSecretKey{{Key: "ca.crt"}, {Key: "password", Required: true}}
			if tc.store != "" {
				keys[0].Property, keys[1].Property = "ca.crt", "password"
			}
			want := []DescribedSecret{{
				RequiredSecret: oam.RequiredSecret{
					Name: "db", Description: "Login", Keys: keys,
					Namespace: tc.namespace, SecretName: tc.secret, Store: tc.store, RemoteKey: tc.remoteKey,
				},
				Uses: uses,
			}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("secrets = %+v, want %+v", got, want)
			}
		})
	}
}

func TestDescribe_Questions(t *testing.T) {
	d := describeShop(t, DescribeInput{})
	want := []DescribedQuestion{
		{Function: "domain", Args: []string{"internal"}},
		{Function: "hasAPI", Args: []string{"cilium.io/v2"}},
	}
	if !reflect.DeepEqual(d.Questions, want) {
		t.Errorf("questions = %+v, want %+v", d.Questions, want)
	}

	// The component that asks is switched off by default: the question is listed
	// and answered all the same.
	d = describeShop(t, DescribeInput{Profile: secretProfile(t, describeProfile)})
	want[0].Answer = &PlatformQuestion{Function: "domain", Args: []string{"internal"}, Answer: "apps.example.internal", Found: true}
	want[1].Answer = &PlatformQuestion{Function: "hasAPI", Args: []string{"cilium.io/v2"}, Answer: "true", Found: true}
	if !reflect.DeepEqual(d.Questions, want) {
		t.Errorf("answered = %+v, want %+v", d.Questions, want)
	}
}

// A domain over a class input is one question for each alias.
func TestDescribe_DomainOverClassInput(t *testing.T) {
	doc := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata: {name: shop.example.org, version: v1.0.0}
spec:
  inputs:
    exposure: {type: class, of: [gateway.networking.k8s.io/v1/Gateway], default: internal}
  components:
    - id: cm
      type: configmap@v1
      properties:
        data:
          host: "${ platform.domain(inputs.exposure, 'localtest.me') }"
`
	d := describeDocs(t, map[string]string{"package.yaml": doc}, DescribeInput{})
	want := []DescribedQuestion{
		{Function: "domain", Args: []string{"public"}, Input: "exposure", HasDefault: true},
		{Function: "domain", Args: []string{"internal"}, Input: "exposure", HasDefault: true},
	}
	if !reflect.DeepEqual(d.Questions, want) {
		t.Errorf("questions = %+v, want %+v", d.Questions, want)
	}
}

// The Package and a Model of its own in two files: the sources name both, and the
// class input of the model is a class property of the component.
func TestDescribe_Model(t *testing.T) {
	model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata: {name: front.acme.example, version: v1}
spec:
  inputs:
    exposure: {type: class, of: [gateway.networking.k8s.io/v1/Gateway, networking.k8s.io/v1/IngressClass], default: public}
  outputs: {}
  components:
    - id: web
      type: webservice@v1
      properties: {image: "ghcr.io/example/web:1", port: 8080}
      traits:
        - type: expose@v1
          properties: {class: "${ inputs.exposure }", hostnames: [a.example.com]}
`
	doc := secretPkgHead + "    - {id: front, type: front.acme.example@v1, properties: {exposure: public}}\n"
	d := describeDocs(t, map[string]string{"package.yaml": doc, "models/front.yaml": model}, DescribeInput{})
	wantSources := []Source{
		{Kind: "Model", Name: "front.acme.example", File: "models/front.yaml"},
		{Kind: "Package", Name: "shop.example.org", File: "package.yaml"},
	}
	if !reflect.DeepEqual(d.Sources, wantSources) {
		t.Errorf("sources = %+v, want %+v", d.Sources, wantSources)
	}
	got := classUse(t, d, "front  exposure")
	if got.Written != "public" || !got.Bounded || !slices.Equal(got.Aliases, []string{"public"}) {
		t.Errorf("exposure = %+v", got)
	}
}

func TestDescribe_Refusals(t *testing.T) {
	if _, err := Describe(context.Background(), DescribeInput{}); err == nil {
		t.Error("no package: no error")
	}
	pkg := valuesPkg(t, describeApp)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Describe(ctx, DescribeInput{Package: pkg}); err == nil {
		t.Error("a cancelled context: no error")
	}
	for _, in := range []DescribeInput{{Package: pkg, Name: "Shop"}, {Package: pkg, Namespace: "a.b"}} {
		if _, err := Describe(context.Background(), in); err == nil {
			t.Errorf("name %q, namespace %q: no error", in.Name, in.Namespace)
		}
	}
}
