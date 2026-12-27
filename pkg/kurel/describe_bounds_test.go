package kurel

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// Where a description could say less, or other, than a build does
// (go-kure/launcher#2081). Where a test calls Build, Build is what Describe is
// held to.

// bothRoutesProfile has both route types for the alias public.
const bothRoutesProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: prod}
spec:
  classes:
    - {name: gw, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateway-system, default: true, serves: [public], tls: gateway}
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, serves: [public]}
`

const bareProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: prod}
spec:
  classes:
    - {name: ssd, type: storage.k8s.io/v1/StorageClass, default: true, serves: [fast]}
`

// boundsDoc is a package of components, inputs being the whole `inputs:` block
// or "".
func boundsDoc(inputs, components string) string {
	return "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Package\n" +
		"metadata: {name: shop.example.org, version: v1.0.0}\nspec:\n" + inputs + "  components:\n" + components
}

// boundsTrait is a webservice with one trait.
func boundsTrait(trait string) string {
	return secretPkgComponent("web", "") + "      traits:\n        - " + trait + "\n"
}

func boundsDescribe(t *testing.T, doc string, in DescribeInput) *Description {
	t.Helper()
	return describeDocs(t, map[string]string{"package.yaml": doc}, in)
}

func boundsBuild(t *testing.T, doc, profile string) error {
	t.Helper()
	_, err := Build(context.Background(), BuildInput{Package: valuesPkg(t, doc), Name: "shop", Profile: secretProfile(t, profile)})
	return err
}

func TestDescribe_OmittedDefault(t *testing.T) {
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
	doc := boundsDoc("", "    - {id: front, type: front.acme.example@v1, properties: {}}\n")
	d := describeDocs(t, map[string]string{"package.yaml": doc, "models/front.yaml": model}, DescribeInput{})
	if got := classUse(t, d, "front  exposure"); got.MayBeUnset || !slices.Equal(got.Aliases, []string{"public"}) {
		t.Errorf("exposure = %+v", got)
	}
}

func TestDescribe_ComputedContainer(t *testing.T) {
	inputs := "  inputs:\n    storage:\n      type: object\n      properties:\n        size: {type: string, default: 1Gi}\n"
	doc := boundsDoc(inputs, "    - {id: db, type: postgresql@v1, properties: {storage: '${ inputs.storage }'}}\n")
	got := classUse(t, boundsDescribe(t, doc, DescribeInput{}), "db  storage.class")
	if got.Bounded || len(got.Aliases) == 0 || got.Written != "${ inputs.storage }" {
		t.Errorf("use = %+v", got)
	}
}

func TestDescribe_ComputedClassType(t *testing.T) {
	doc := boundsDoc("", boundsTrait(`{type: expose@v1, properties: {class: public, classType: "${ 'ingress' }", hostnames: [a.example.com]}}`))
	got := classUse(t, boundsDescribe(t, doc, DescribeInput{Profile: secretProfile(t, bothRoutesProfile)}), "web expose@v1 class")
	var classes []string
	for _, c := range got.Choices {
		classes = append(classes, c.Class)
	}
	if !slices.Equal(classes, []string{"gw", "nginx"}) {
		t.Errorf("classes = %v", classes)
	}
}

func TestDescribe_NoClassToTake(t *testing.T) {
	for _, tc := range []struct{ name, trait, key string }{
		{"expose", `{type: expose@v1, properties: {hostnames: [a.example.com]}}`, "web expose@v1 class"},
		{"certificate", `{type: certificate@v1, properties: {name: tls, dnsNames: [a.example.com]}}`, "web certificate@v1 class"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := boundsDoc("", boundsTrait(tc.trait))
			if err := boundsBuild(t, doc, bareProfile); err == nil {
				t.Fatal("the build passed")
			}
			got := classUse(t, boundsDescribe(t, doc, DescribeInput{Profile: secretProfile(t, bareProfile)}), tc.key)
			if len(got.Choices) != 1 || got.Choices[0].Refusal == "" {
				t.Errorf("choices = %+v", got.Choices)
			}
		})
	}
}

func TestDescribe_EmptyAlias(t *testing.T) {
	doc := boundsDoc("", boundsTrait(`{type: pvc@v1, properties: {name: data, size: 1Gi, mountPath: /data, class: ""}}`))
	if err := boundsBuild(t, doc, bareProfile); err == nil {
		t.Fatal("the build passed")
	}
	got := classUse(t, boundsDescribe(t, doc, DescribeInput{Profile: secretProfile(t, bareProfile)}), "web pvc@v1 class")
	if len(got.Choices) != 1 || got.Choices[0].Refusal == "" || got.Choices[0].Class != "" {
		t.Errorf("choices = %+v", got.Choices)
	}
}

func TestDescribe_Enum(t *testing.T) {
	inputs := "  inputs:\n    exposure: {type: class, of: [" + gatewayKind + ", " + ingressKind + "], enum: [internal], default: internal}\n"
	doc := boundsDoc(inputs, boundsTrait(`{type: expose@v1, properties: {class: "${ inputs.exposure }", hostnames: [a.example.com]}}`))
	d := boundsDescribe(t, doc, DescribeInput{})
	for _, key := range []string{"inputs.exposure", "web expose@v1 class"} {
		if got := classUse(t, d, key).Aliases; !slices.Equal(got, []string{"internal"}) {
			t.Errorf("%s: aliases = %v", key, got)
		}
	}
}

func TestDescribe_DottedKey(t *testing.T) {
	inputs := "  inputs:\n    disks:\n      type: object\n      additionalPropertiesSchema: {type: class, of: [" + storageKind + "]}\n"
	doc := boundsDoc(inputs, boundsTrait("{type: pvc@v1, properties: {name: data, size: 1Gi, mountPath: /data, class: '${ inputs.disks.`east.prod` }'}}"))
	got := classUse(t, boundsDescribe(t, doc, DescribeInput{}), "web pvc@v1 class")
	if !got.Bounded || len(got.Aliases) == 0 {
		t.Errorf("use = %+v", got)
	}
}

func TestDescribe_CollectionInputs(t *testing.T) {
	inputs := "  inputs:\n    tiers: {type: array, items: {type: class, of: [" + storageKind + "]}}\n" +
		"    disks: {type: object, additionalPropertiesSchema: {type: class, of: [" + storageKind + "]}}\n"
	d := boundsDescribe(t, boundsDoc(inputs, secretPkgComponent("web", "")), DescribeInput{})
	for _, key := range []string{"inputs.tiers[]", "inputs.disks.*"} {
		if got := classUse(t, d, key); got.MayBeUnset || len(got.Aliases) == 0 {
			t.Errorf("%s = %+v", key, got)
		}
	}
}

func TestDescribe_ComputedRequired(t *testing.T) {
	doc := boundsDoc("", secretPkgComponent("web", "", `name: db, keys: [{key: password, env: A, required: "${ false }"}]`))
	got := boundsDescribe(t, doc, DescribeInput{}).Secrets
	if len(got) != 1 || !got[0].ComputedKeys {
		t.Errorf("secrets = %+v", got)
	}
}

// Declarations that are both always there have to agree, as in a build.
func TestDescribe_ConflictingSecrets(t *testing.T) {
	a, b := "name: db, keys: [{key: a, env: A}]", "name: db, keys: [{key: b, env: B}]"
	doc := boundsDoc("", secretPkgComponent("web", "", a)+secretPkgComponent("job", "", b))
	if err := boundsBuild(t, doc, describeProfile); err == nil {
		t.Fatal("the build passed")
	}
	got := boundsDescribe(t, doc, DescribeInput{}).Secrets
	if len(got) != 1 || got[0].Refusal == "" {
		t.Errorf("secrets = %+v", got)
	}

	inputs := "  inputs:\n    big: {type: boolean, default: false}\n"
	switched := secretPkgComponent("job", "", b) + "      when: \"${ inputs.big }\"\n"
	got = boundsDescribe(t, boundsDoc(inputs, secretPkgComponent("web", "", a)+switched), DescribeInput{}).Secrets
	if len(got) != 1 || got[0].Refusal != "" {
		t.Errorf("behind a condition: %+v", got)
	}
}

func TestDescribe_DomainOnce(t *testing.T) {
	inputs := "  inputs:\n    exposure: {type: class, of: [" + gatewayKind + ", " + ingressKind + "], default: internal}\n"
	doc := boundsDoc(inputs, secretPkgComponent("web", "${ platform.domain(inputs.exposure, 'x.test') + platform.domain('internal') }"))
	got := boundsDescribe(t, doc, DescribeInput{}).Questions
	if len(got) != 2 {
		t.Fatalf("questions = %+v", got)
	}
	for _, q := range got {
		if q.Args[0] == "internal" && (q.HasDefault || q.Input != "") {
			t.Errorf("internal = %+v", q)
		}
	}
}

// A default stands in for an input that is left unset, also one its `enum` does
// not list: a build checks what values give, not the default.
func TestDescribe_DefaultOutsideEnum(t *testing.T) {
	inputs := "  inputs:\n    exposure: {type: class, of: [" + gatewayKind + ", " + ingressKind + "], enum: [internal], default: public}\n"
	d := boundsDescribe(t, boundsDoc(inputs, secretPkgComponent("web", "${ platform.domain(inputs.exposure) }")), DescribeInput{})
	got := classUse(t, d, "inputs.exposure").Aliases
	if !slices.Contains(got, "public") || !slices.Contains(got, "internal") {
		t.Errorf("aliases = %v", got)
	}
	if len(d.Questions) != 2 {
		t.Errorf("questions = %+v", d.Questions)
	}
}

// A property's declared default stands in where an expression comes to nothing,
// and an omitted object's default gives the properties it holds.
func TestDescribe_DefaultStandsIn(t *testing.T) {
	class := "{type: class, of: [" + gatewayKind + ", " + ingressKind + "]"
	model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata: {name: front.acme.example, version: v1}
spec:
  inputs:
    exposure: ` + class + `, default: public}
    route:
      type: object
      default: {exposure: public}
      properties:
        exposure: ` + class + `}
  outputs: {}
  components:
    - id: web
      type: webservice@v1
      properties: {image: "ghcr.io/example/web:1", port: 8080}
      traits:
        - type: expose@v1
          properties: {class: "${ inputs.exposure }", hostnames: [a.example.com]}
`
	inputs := "  inputs:\n    x: " + class + ", enum: [internal]}\n"
	doc := boundsDoc(inputs, "    - {id: front, type: front.acme.example@v1, properties: {exposure: '${ inputs.x }'}}\n")
	d := describeDocs(t, map[string]string{"package.yaml": doc, "models/front.yaml": model}, DescribeInput{})
	got := classUse(t, d, "front  exposure")
	if got.MayBeUnset || !slices.Contains(got.Aliases, "public") || !slices.Contains(got.Aliases, "internal") {
		t.Errorf("exposure = %+v", got)
	}
	if got := classUse(t, d, "front  route.exposure").Aliases; !slices.Equal(got, []string{"public"}) {
		t.Errorf("route.exposure = %v", got)
	}
}

// A settings group that is not written is there where a class property in it has
// a default.
func TestDescribe_OmittedGroup(t *testing.T) {
	model := `apiVersion: launcher.gokure.dev/v1alpha1
kind: Model
metadata: {name: front.acme.example, version: v1}
spec:
  inputs:
    route:
      type: object
      properties:
        exposure: {type: class, of: [gateway.networking.k8s.io/v1/Gateway, networking.k8s.io/v1/IngressClass], default: public}
  outputs: {}
  components:
    - id: web
      type: webservice@v1
      properties: {image: "ghcr.io/example/web:1", port: 8080}
`
	doc := boundsDoc("", "    - {id: front, type: front.acme.example@v1, properties: {}}\n")
	d := describeDocs(t, map[string]string{"package.yaml": doc, "models/front.yaml": model}, DescribeInput{})
	if got := classUse(t, d, "front  route.exposure").Aliases; !slices.Equal(got, []string{"public"}) {
		t.Errorf("route.exposure = %v", got)
	}
}

// A build takes a storage class for a database that writes no `storage`.
func TestDescribe_OmittedStorage(t *testing.T) {
	d := boundsDescribe(t, boundsDoc("", "    - {id: db, type: postgresql, properties: {}}\n"), DescribeInput{})
	if got := classUse(t, d, "db  storage.class"); !got.MayBeUnset {
		t.Errorf("storage.class = %+v", got)
	}
}

func TestDescribe_StarKey(t *testing.T) {
	inputs := "  inputs:\n    disks:\n      type: object\n      properties:\n        \"*\": {type: class, of: [" + gatewayKind + "]}\n" +
		"      additionalPropertiesSchema: {type: class, of: [" + storageKind + "]}\n"
	d := boundsDescribe(t, boundsDoc(inputs, secretPkgComponent("web", "")), DescribeInput{})
	if got := classUse(t, d, "inputs.disks.*").Kinds; !slices.Equal(got, []string{storageKind}) {
		t.Errorf("entries = %v", got)
	}
	if got := classUse(t, d, `inputs.disks["*"]`).Kinds; !slices.Equal(got, []string{gatewayKind}) {
		t.Errorf("the key = %v", got)
	}
}

// A `classType` that comes to nothing narrows nothing, and then an alias that
// two types serve is refused.
func TestDescribe_ClassTypeToNothing(t *testing.T) {
	profile := strings.Replace(bothRoutesProfile, " default: true,", "", 1)
	doc := boundsDoc("", boundsTrait(`{type: expose@v1, properties: {class: public, classType: "${ null }", hostnames: [a.example.com]}}`))
	if err := boundsBuild(t, doc, profile); err == nil {
		t.Fatal("the build passed")
	}
	got := classUse(t, boundsDescribe(t, doc, DescribeInput{Profile: secretProfile(t, profile)}), "web expose@v1 class")
	if !slices.ContainsFunc(got.Choices, func(c ClassChoice) bool { return c.Refusal != "" }) {
		t.Errorf("choices = %+v", got.Choices)
	}
}

// The order of the keys, how they are delivered, and a declaration that values
// can leave out make no conflict.
func TestDescribe_AgreeingSecrets(t *testing.T) {
	one := "name: db, keys: [{key: a, env: A}, {key: b, env: B}]"
	other := "name: db, keys: [{key: b, file: /etc/b}, {key: a, env: C, required: true}]"
	optional := "name: db, optional: true, keys: [{key: a, env: A}]"
	optionalOther := "name: db, optional: true, keys: [{key: b, env: B}]"
	for name, traits := range map[string][2]string{"order": {one, other}, "optional": {optional, optionalOther}} {
		t.Run(name, func(t *testing.T) {
			doc := boundsDoc("", secretPkgComponent("web", "", traits[0])+secretPkgComponent("job", "", traits[1]))
			if err := boundsBuild(t, doc, describeProfile); err != nil {
				t.Fatalf("the build: %v", err)
			}
			got := boundsDescribe(t, doc, DescribeInput{}).Secrets
			if len(got) != 1 || got[0].Refusal != "" {
				t.Errorf("secrets = %+v", got)
			}
		})
	}
}

func TestDescribe_MissingAnswer(t *testing.T) {
	for expr, refused := range map[string]bool{
		"${ platform.fact('region') }":       true,
		"${ platform.fact('region', 'eu') }": false,
	} {
		doc := boundsDoc("", secretPkgComponent("web", expr))
		got := boundsDescribe(t, doc, DescribeInput{Profile: secretProfile(t, describeProfile)}).Questions
		if len(got) != 1 || (got[0].Refusal != "") != refused {
			t.Errorf("%s: %+v", expr, got)
		}
	}
}
