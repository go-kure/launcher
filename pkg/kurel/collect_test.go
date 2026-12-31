package kurel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// refusalsOf is the refusals err lists, one for an error that lists no others.
func refusalsOf(t *testing.T, err error) []error {
	t.Helper()
	if err == nil {
		t.Fatal("no error")
	}
	list, ok := err.(interface { //nolint:errorlint // the list is at the top
		MoreMayShow() bool
		Unwrap() []error
	})
	if !ok {
		return []error{err}
	}
	return list.Unwrap()
}

// wantRefusals holds that err lists one refusal for each of want, in that
// order, each holding its text.
func wantRefusals(t *testing.T, err error, want ...string) {
	t.Helper()
	got := refusalsOf(t, err)
	if len(got) != len(want) {
		t.Fatalf("%d refusals, want %d:\n%v", len(got), len(want), err)
	}
	for i := range want {
		if !strings.Contains(got[i].Error(), want[i]) {
			t.Errorf("refusal %d = %q, want one holding %q", i, got[i], want[i])
		}
	}
}

func prodProfile(t *testing.T) ProfileSource {
	t.Helper()
	data, err := os.ReadFile("../../examples/cluster-profiles/prod.yaml")
	if err != nil {
		t.Fatal(err)
	}
	profile, err := oam.ParseClusterProfile(data)
	if err != nil {
		t.Fatal(err)
	}
	return ProfileSource{Name: "prod.yaml", Profile: profile}
}

func buildRefused(t *testing.T, spec, values string) error {
	t.Helper()
	in := buildInput(t, buildPkgHead+spec)
	in.Profile = prodProfile(t)
	if values != "" {
		in.Values.Files = files(values)
	}
	res, err := Build(context.Background(), in)
	if err == nil || res != nil {
		t.Fatalf("result %v, err %v, want an error and no result", res, err)
	}
	return err
}

func refusingTrait(typ string, props ...string) string {
	out := "        - type: " + typ + "\n          properties:\n"
	for _, p := range props {
		out += "            " + p + "\n"
	}
	return out
}

func withTraits(traits ...string) string { return "      traits:\n" + strings.Join(traits, "") }

func host(name string) string { return refusingTrait("expose@v1", "hostnames: ["+name+"]") }

const volume = "name: data\n            size: 1Gi\n            mountPath: /data"

const valueInputs = `  inputs:
    replicas: {type: integer, default: 1}
    memory: {type: string, default: 256Mi}
    database:
      type: object
      properties:
        instances: {type: integer, default: 1}
        size: {type: string, default: 5Gi}
  components:
`

// Every wrong value of the values is listed, in the order of the paths.
func TestBuild_AllWrongValues(t *testing.T) {
	err := buildRefused(t, valueInputs+buildWeb("api", ""),
		"replicas: two\nmemory: 5\ndatabase:\n  instances: many\n  sizee: 5Gi\n")
	wantRefusals(t, err,
		"inputs.database.instances: wants type integer",
		`inputs.database: unsupported field "sizee"`,
		"inputs.memory: wants type string",
		"inputs.replicas: wants type integer",
	)
	var property *oam.PropertyError
	if !errors.As(err, &property) || property.Field != "database.instances" {
		t.Errorf("errors.As finds %+v, want the first refused value", property)
	}

	in := buildInput(t, buildPkgHead+valueInputs+buildWeb("api", ""))
	in.Values.Files = files("replicas: two\nmemory: 5\n")
	checked := CheckValues(context.Background(), in.Package, in.Values, in.Profile)
	wantRefusals(t, checked, "inputs.memory", "inputs.replicas")
}

// What only follows from leaving a refused value out is not listed.
func TestBuild_NoValueRefusalThatFollows(t *testing.T) {
	for name, tc := range map[string]struct{ inputs, values, want string }{
		"a required value that was refused": {
			inputs: "    name: {type: string, required: true}\n",
			values: "name: 5\n",
			want:   "inputs.name: wants type string",
		},
		"a required value in a refused object": {
			inputs: "    db:\n      type: object\n      required: true\n      properties:\n        size: {type: string}\n",
			values: "db: 5\n",
			want:   "inputs.db: wants type object",
		},
		"a group that needs a key, whose key was refused": {
			inputs: "    a: {type: string}\n    b: {type: string}\n  exclusive:\n    - {keys: [a, b], required: true}\n",
			values: "a: 5\n",
			want:   "inputs.a: wants type string",
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := buildRefused(t, "  inputs:\n"+tc.inputs+"  components:\n"+buildWeb("api", ""), tc.values)
			wantRefusals(t, err, tc.want)
		})
	}
}

// Every wrong property of every trait is listed, and a build refusal of another
// component with them.
func TestBuild_AllWrongProperties(t *testing.T) {
	err := buildRefused(t, "  components:\n"+
		buildWeb("a", withTraits(
			refusingTrait("pvc@v1", volume, "extra: 1", "other: 2"),
			refusingTrait("expose@v1", "hostnames: [a.apps.example.internal]", "nosuch: true")))+
		buildWeb("b", withTraits(host("b.other.net")))+
		buildWeb("c", withTraits(refusingTrait("pvc@v1", volume, "extra: 1"))), "")
	wantRefusals(t, err,
		`unsupported field "extra"`,
		`unsupported field "other"`,
		`unsupported field "nosuch"`,
		`host "b.other.net"`,
		`component "shop-c": trait "pvc"`,
	)
}

// One refused component or trait does not stop the others in the build.
func TestBuild_AllRefusedComponents(t *testing.T) {
	err := buildRefused(t, "  components:\n"+
		buildWeb("a", withTraits(refusingTrait("pvc@v1", volume, "class: nosuch"), host("a.other.net")))+
		buildWeb("b", withTraits(host("b.other.net")))+
		buildWeb("c", ""), "")
	wantRefusals(t, err, "unknown class alias", `host "b.other.net"`)
}

// A dependency rule that names a refused component goes with it.
func TestBuild_RefusedComponentLeavesTheDependencyRules(t *testing.T) {
	err := buildRefused(t, "  components:\n"+
		buildWeb("a", withTraits(refusingTrait("pvc@v1", volume, "class: nosuch")))+
		buildWeb("b", withTraits(host("b.other.net")))+
		"  policies:\n    - name: order\n      type: dependency\n      properties:\n        rules:\n          - {component: b, dependsOn: [a]}\n", "")
	wantRefusals(t, err, "unknown class alias", `host "b.other.net"`)
}

// When every component is refused, nothing says that none is left.
func TestBuild_EveryComponentRefused(t *testing.T) {
	err := buildRefused(t, "  components:\n"+
		buildWeb("a", withTraits(host("a.other.net")))+
		buildWeb("b", withTraits(host("b.other.net"))), "")
	wantRefusals(t, err, `host "a.other.net"`, `host "b.other.net"`)
}

// The list is in the order of the document and the same on every run.
func TestBuild_RefusalsInDocumentOrder(t *testing.T) {
	spec := "  components:\n" +
		buildWeb("z", withTraits(host("z.other.net"))) +
		buildWeb("a", withTraits(refusingTrait("pvc@v1", volume, "extra: 1")))
	first := buildRefused(t, spec, "")
	wantRefusals(t, first, `host "z.other.net"`, `component "shop-a"`)
	for range 5 {
		if got := buildRefused(t, spec, ""); got.Error() != first.Error() {
			t.Fatalf("a second run differs:\n%v\n----\n%v", first, got)
		}
	}
}

func TestBuild_TwentyRefusedComponents(t *testing.T) {
	spec := "  components:\n"
	want := make([]string, 0, 20)
	for i := range 20 {
		id := "c" + strconv.Itoa(10+i)
		spec += buildWeb(id, withTraits(host(id+".other.net")))
		want = append(want, `host "`+id+`.other.net"`)
	}
	wantRefusals(t, buildRefused(t, spec, ""), want...)
}

// One mistake is the error it is alone, not a list.
func TestBuild_OneMistakeStaysOneError(t *testing.T) {
	for name, spec := range map[string]string{
		"a property":                            buildWeb("a", "        unknownThing: true\n") + buildWeb("b", ""),
		"a required property of the wrong type": buildWeb("a", withTraits(refusingTrait("pvc@v1", "name: data", "size: [1]", "mountPath: /data"))),
		"a build refusal":                       buildWeb("a", withTraits(host("a.other.net"))) + buildWeb("b", ""),
	} {
		t.Run(name, func(t *testing.T) {
			err := buildRefused(t, "  components:\n"+spec, "")
			if got := refusalsOf(t, err); len(got) != 1 || got[0] != err { //nolint:errorlint // the error itself
				t.Errorf("err = %v, want one error that lists no others", err)
			}
		})
	}
}

// A round leaves the application and the transformer as they were.
func TestCollect_ARoundChangesNothing(t *testing.T) {
	transformer := NewBuiltinTransformer()
	if _, err := shipped.Load(transformer); err != nil {
		t.Fatal(err)
	}
	in := buildInput(t, buildPkgHead+"  components:\n"+
		buildWeb("a", withTraits(refusingTrait("pvc@v1", volume, "class: fast"), host("a.apps.example.internal")))+
		buildWeb("b", ""))
	in.Profile = prodProfile(t)
	got, err := expandPackage(context.Background(), transformer, in.Package, "shop", "prod", in.Values, in.Profile)
	if err != nil {
		t.Fatal(err)
	}
	before := reflect.ValueOf(*got.application).Interface().(oam.Application)
	before.Spec.Components = slices.Clone(got.application.Spec.Components)
	run := func() []byte {
		apps, _, err := runPipeline(transformer, got.application, "the package", nil, in.Profile.Profile.Spec,
			oam.TransformContext{Namespace: "prod", Domain: kurelDomain, PackageName: "shop.example.org", PackageBuild: true,
				NetworkPolicies: in.Profile.Profile.Spec.NetworkPolicies})
		if err != nil {
			t.Fatal(err)
		}
		_, yaml, err := encodeObjects(apps)
		if err != nil {
			t.Fatal(err)
		}
		return yaml
	}
	first := run()
	if second := run(); string(first) != string(second) {
		t.Errorf("the second run differs:\n%s\n----\n%s", first, second)
	}
	if !reflect.DeepEqual(before, *got.application) {
		t.Errorf("a run changed the application")
	}
}

// A name is found as a whole name only.
func TestNamesAny(t *testing.T) {
	names := map[string]bool{"db": true}
	for text, want := range map[string]bool{
		`component "db": no`:        true,
		"db":                        true,
		"reads db.other.net":        true,
		"db-backup is refused":      false,
		"a word such as adb or dbs": false,
		"shop-db is another":        false,
		"nothing":                   false,
	} {
		if got := namesAny(text, names); got != want {
			t.Errorf("namesAny(%q) = %v, want %v", text, got, want)
		}
	}
}

// A property refused while the package is expanded stops neither the other
// components nor what the build refuses of them.
func TestBuild_AllRefusedAtExpansion(t *testing.T) {
	spec := "  components:\n" +
		buildWeb("a", withTraits(host("a.other.net"))) +
		buildWeb("b", "        replicas: two\n        unknownThing: true\n") +
		buildWeb("c", "        unknownThing: true\n")
	wantRefusals(t, buildRefused(t, spec, ""),
		"a.other.net",
		"properties.replicas",
		"unsupported field \"unknownThing\"",
		"component \"shop-c\"",
	)
}

// The package of the caller is not changed, and each refusal keeps the line it
// has in the file.
func TestBuild_ExpansionRefusalsLeaveThePackage(t *testing.T) {
	doc := buildPkgHead + "  components:\n" +
		buildWeb("a", "        unknownThing: true\n") +
		buildWeb("b", "        unknownThing: true\n")
	pkg := valuesPkg(t, doc)
	written := fmt.Sprintf("%#v", pkg.Spec.Components)
	_, err := Build(context.Background(), BuildInput{Package: pkg, Name: "shop", Namespace: "prod"})
	wantRefusals(t, err, "package.yaml: line 11:", "package.yaml: line 17:")
	if got := fmt.Sprintf("%#v", pkg.Spec.Components); got != written {
		t.Errorf("the package changed:\n%s\nwas\n%s", got, written)
	}
}

// An entry that reads a refused one is not judged.
func TestBuild_ReaderOfARefusedEntryIsNotJudged(t *testing.T) {
	spec := "  components:\n" +
		buildWeb("db", "        unknownThing: true\n") +
		buildWeb("app", "        env:\n          - {name: DB, value: \"${ components.db.service.name }\"}\n"+
			withTraits(host("app.other.net")))
	wantRefusals(t, buildRefused(t, spec, ""), "unknownThing")
}

// A missing required property takes its entry out, and the others are checked.
func TestBuild_RefusedEntryWithoutAPropertyToTakeOut(t *testing.T) {
	spec := "  components:\n" +
		"    - id: a\n      type: webservice@v1\n      properties:\n        port: 8080\n" +
		buildWeb("b", "        unknownThing: true\n")
	wantRefusals(t, buildRefused(t, spec, ""), "image", "unknownThing")
}
