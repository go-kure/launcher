package kurel_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin the order a package's reads give its components, and the
// dependency policy it becomes (go-kure/launcher#2073).

// notesSpec is a reduced copy of docs/kurel/examples/notes: it leaves out
// platform.*, secrets.*, the class inputs and the forms that are not built yet,
// reads db's Service where the example reads components.db.name, which the
// postgresql kind does not publish, ends the local with an empty host where the
// example has null, which a conditional beside a map does not take, and writes
// app before db, so that only the read can put db first.
const notesSpec = `  inputs:
    host:
      type: string
    database:
      type: object
      enabledByDefault: true
      properties:
        size:
          type: string
          default: 5Gi
    externalDatabase:
      type: object
      enabledByDefault: false
      properties:
        host:
          type: string
          required: true
  exclusive:
    - keys:
        - database
        - externalDatabase
      required: true
  locals:
    - name: host
      expr: "${ inputs.host != null ? inputs.host : 'notes.localtest.me' }"
    - name: db
      expr: >-
        ${ inputs.database.enabled
           ? {'host': components.db.rw_service.name}
           : inputs.externalDatabase.enabled
             ? {'host': inputs.externalDatabase.host}
             : {'host': ''} }
  components:
    - id: app
      type: webservice@v1
      properties:
        image: "ghcr.io/example/notes:3.2.0"
        port: 8080
        env:
          - name: BASE_URL
            value: "${ 'https://' + locals.host }"
          - name: DATABASE_HOST
            value: "${ locals.db.host }"
    - id: db
      type: postgresql@v1
      when: "${ inputs.database.enabled }"
      properties:
        version: "17"
        storageSize: "${ inputs.database.size }"
`

// bundleTree is the ordered groups of a transformed application, one line each.
func bundleTree(t *testing.T, app *oam.Application) string {
	t.Helper()
	cluster, err := kurel.NewBuiltinTransformer().Transform(app, oam.TransformContext{})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	var lines []string
	var walk func(b *stack.Bundle)
	walk = func(b *stack.Bundle) {
		var apps, after []string
		for _, a := range b.Applications {
			apps = append(apps, a.Name)
		}
		for _, d := range b.DependsOn {
			after = append(after, d.Name)
		}
		lines = append(lines, fmt.Sprintf("%s %v after %v", b.Name, apps, after))
		for _, child := range b.Children {
			walk(child)
		}
	}
	walk(cluster.Node.Bundle)
	return strings.Join(lines, "\n")
}

func dependencyPolicy(name string, rules ...[]any) oam.ApplicationPolicy {
	var list []any
	for _, r := range rules {
		list = append(list, map[string]any{"component": r[0], "dependsOn": r[1:]})
	}
	return oam.ApplicationPolicy{Name: name, Type: "dependency", Properties: map[string]any{"rules": list}}
}

func TestExpand_ReadsOrderTheComponents(t *testing.T) {
	got, err := expand(t, notesSpec)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	// by id: the read orders the objects, through the policy below, not the list
	if want := []string{"shop-app", "shop-db"}; !reflect.DeepEqual(componentNames(t, got), want) {
		t.Errorf("components = %v, want %v", componentNames(t, got), want)
	}
	want := []oam.ApplicationPolicy{dependencyPolicy("reads", []any{"shop-app", "shop-db"})}
	if !reflect.DeepEqual(got.Application.Spec.Policies, want) {
		t.Errorf("policies = %#v, want %#v", got.Application.Spec.Policies, want)
	}
	// a second build gives the same Application
	again, err := expand(t, notesSpec)
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if !reflect.DeepEqual(got.Application, again.Application) {
		t.Errorf("a second expansion differs: %#v", again.Application)
	}
}

// An external database switches db off: nothing reads it, so no rule stays.
func TestExpand_AReadOfASkippedEntryOrdersNothing(t *testing.T) {
	got, err := expand(t, notesSpec, "database:\n  enabled: false\nexternalDatabase:\n  enabled: true\n  host: pg.example.com\n")
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	if want := []string{"shop-app"}; !reflect.DeepEqual(componentNames(t, got), want) {
		t.Errorf("components = %v, want %v", componentNames(t, got), want)
	}
	if len(got.Application.Spec.Policies) != 0 {
		t.Errorf("policies = %#v, want none", got.Application.Spec.Policies)
	}
}

const webEntry = "    - id: %s\n      type: webservice@v1\n      properties:\n        image: \"nginx:1.27\"\n        port: 8080\n"

// readingSpec is api, which reads db, then db and cache, with the given policies.
func readingSpec(policies string) string {
	return "  components:\n" + fmt.Sprintf(webEntry, "api") +
		"        env:\n          - name: DB\n            value: \"${ components.db.service.name }\"\n" +
		fmt.Sprintf(webEntry, "db") + fmt.Sprintf(webEntry, "cache") + policies
}

func writtenPolicy(name, component, dependsOn string) string {
	return "    - name: " + name + "\n      type: dependency\n      properties:\n        rules:\n          - component: " + component + "\n            dependsOn: [" + dependsOn + "]\n"
}

// A written policy and the reads are one graph: the groups are those of one
// policy that states both, and the generated policy takes a free name.
func TestExpand_ReadsBesideAPolicy(t *testing.T) {
	got, err := expand(t, readingSpec("  policies:\n"+writtenPolicy("reads", "cache", "db")))
	if err != nil {
		t.Fatalf("Expand: %v", err)
	}
	want := []oam.ApplicationPolicy{
		dependencyPolicy("reads", []any{"shop-cache", "shop-db"}),
		dependencyPolicy("reads-2", []any{"shop-api", "shop-db"}),
	}
	if !reflect.DeepEqual(got.Application.Spec.Policies, want) {
		t.Errorf("policies = %#v, want %#v", got.Application.Spec.Policies, want)
	}
	written := *got.Application
	written.Spec.Policies = []oam.ApplicationPolicy{dependencyPolicy("order", []any{"shop-cache", "shop-db"}, []any{"shop-api", "shop-db"})}
	if a, b := bundleTree(t, got.Application), bundleTree(t, &written); a != b {
		t.Errorf("groups with the generated policy:\n%s\nwith a written one:\n%s", a, b)
	}
}

func TestExpand_APolicyCannotReverseARead(t *testing.T) {
	for name, tc := range map[string]struct {
		policies string
		want     []string
	}{
		"directly": {writtenPolicy("order", "db", "api"), []string{
			`"api" reads components.db (spec.components[0].properties.env[0].value)`,
			`spec.policies[0].properties.rules[0] says "db" depends on "api"`,
		}},
		"through another rule and another policy": {writtenPolicy("one", "db", "cache") + writtenPolicy("two", "cache", "api"), []string{
			`"api" reads components.db`,
			`spec.policies[0].properties.rules[0] says "db" depends on "cache"`,
			`spec.policies[1].properties.rules[0] says "cache" depends on "api"`,
		}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := expand(t, readingSpec("  policies:\n"+tc.policies))
			if err == nil {
				t.Fatal("accepted, want a refusal")
			}
			for _, want := range append(tc.want, "package hello.example.org: ", "cannot reverse a read") {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refusal = %q, want it to hold %q", err, want)
				}
			}
		})
	}
}
