package registry_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests hold oam.PropertySchema.ComponentRef (go-kure/launcher#2167): the
// mark on a string that names a component of the application. The completeness
// test reads every schema the built-in types publish and lists no field that has
// to be marked: componentRefOtherNames lists the ones excused, and
// componentRefCases the refusal of each marked one.

// componentRefWording is how a description says a string names a component. A
// field that does so is worded this way (PropertySchema.ComponentRef).
var componentRefWording = regexp.MustCompile(`(?i)\bnames? of (a |an |the )?(sibling )?components?\b|\bcomponents? of the application\b`)

// stringLeaf is one string of a registered schema. path is the position, the
// type and the property keys down to it, "[]" for the items of an array and
// "{}" for the values of an open object. key is the property that holds it.
type stringLeaf struct {
	path, key string
	schema    oam.PropertySchema
}

func isString(s oam.PropertySchema) bool {
	return s.Type == oam.PropertyTypeString || slices.Contains(s.Types, oam.PropertyTypeString)
}

// walkSchema calls visit with s and every node below it.
func walkSchema(path, key string, s oam.PropertySchema, visit func(stringLeaf)) {
	visit(stringLeaf{path: path, key: key, schema: s})
	for name, property := range s.Properties {
		walkSchema(path+"."+name, name, property, visit)
	}
	if s.Items != nil {
		walkSchema(path+"[]", key, *s.Items, visit)
	}
	if s.AdditionalPropertiesSchema != nil {
		walkSchema(path+"{}", key, *s.AdditionalPropertiesSchema, visit)
	}
}

func builtinSchemaNodes(visit func(stringLeaf)) {
	schemas := newTransformer().HandlerSchemas()
	for position, types := range map[string]map[string]map[string]oam.PropertySchema{
		"component": schemas.Components, "trait": schemas.Traits, "policy": schemas.Policies,
	} {
		for typ, properties := range types {
			for name, property := range properties {
				walkSchema(position+"/"+typ+"/"+name, name, property, visit)
			}
		}
	}
}

// namesComponent reports whether the property key or the description of a string
// says it names a component.
func namesComponent(n stringLeaf) bool {
	switch {
	case n.key == "component", n.key == "components", n.key == "dependsOn", strings.HasSuffix(n.key, "Component"):
		return true
	}
	// "the component's" speaks of the component that is being written.
	return componentRefWording.MatchString(strings.ReplaceAll(n.schema.Description, "component's", ""))
}

func TestComponentRef_Wording(t *testing.T) {
	for description, want := range map[string]bool{
		"Name of the component to place.":                      true,
		"Name of a sibling component named in dependsOn.":      true,
		"A component of the application, by name.":             true,
		"Prefix of the names of the component's layouts.":      false,
		"Name of the Service; defaults to the component name.": false,
	} {
		n := stringLeaf{key: "target", schema: oam.PropertySchema{Description: description}}
		if got := namesComponent(n); got != want {
			t.Errorf("namesComponent(%q) = %v, want %v", description, got, want)
		}
	}
}

// componentRefOtherNames holds the strings whose key says component and that
// name something else, with what they name.
var componentRefOtherNames = map[string]string{
	"component/fluxcd-kustomization/components[]":                                "a path to a kustomize Component",
	"component/vm-alertmanager-config/receivers[].pagerduty_configs[].component": "a part of the system an alert is about, as PagerDuty reads it",
}

func TestComponentRef_Marked(t *testing.T) {
	excused := map[string]bool{}
	builtinSchemaNodes(func(n stringLeaf) {
		_, other := componentRefOtherNames[n.path]
		switch {
		case n.schema.ComponentRef && (n.schema.Type != oam.PropertyTypeString || len(n.schema.Types) > 0):
			t.Errorf("%s: ComponentRef sits on a node that takes something other than a string", n.path)
		case isString(n.schema) && !n.schema.ComponentRef && namesComponent(n):
			if other {
				excused[n.path] = true
				return
			}
			t.Errorf("%s: its key or description says it names a component, and it carries no ComponentRef", n.path)
		}
	})
	for path := range componentRefOtherNames {
		if !excused[path] {
			t.Errorf("%s is in componentRefOtherNames and no unmarked string there says it names a component", path)
		}
	}
}

// componentRefCases holds, for every marked string, an application that names an
// absent component there, and the text the build refuses it with.
var componentRefCases = map[string]struct{ policy, trait, refusal string }{
	"policy/dependency/rules[].component": {
		policy:  `{name: order, type: dependency, properties: {rules: [{component: absent, dependsOn: [web]}]}}`,
		refusal: `references unknown component "absent"`,
	},
	"policy/dependency/rules[].dependsOn[]": {
		policy:  `{name: order, type: dependency, properties: {rules: [{component: web, dependsOn: [absent]}]}}`,
		refusal: `depends on unknown component "absent"`,
	},
	"policy/placement/component": {
		policy:  `{name: place, type: placement, properties: {component: absent, tier: services}}`,
		refusal: `references unknown component "absent"`,
	},
	"trait/networkpolicy/ingress[].from[].component": {
		trait:   `{type: networkpolicy, properties: {ingress: [{from: [{component: absent}]}]}}`,
		refusal: `"absent" is no component of the application`,
	},
	"trait/networkpolicy/egress[].to[].component": {
		trait:   `{type: networkpolicy, properties: {egress: [{to: [{component: absent}]}]}}`,
		refusal: `"absent" is no component of the application`,
	},
}

// A mark says the build looks the name up: each marked string refuses an absent
// one, and each case here has its mark.
func TestComponentRef_Refused(t *testing.T) {
	marked := map[string]bool{}
	builtinSchemaNodes(func(n stringLeaf) {
		if n.schema.ComponentRef {
			marked[n.path] = true
		}
	})
	for path := range marked {
		if _, ok := componentRefCases[path]; !ok {
			t.Errorf("%s carries ComponentRef and has no case in componentRefCases", path)
		}
	}
	for path, c := range componentRefCases {
		t.Run(path, func(t *testing.T) {
			if !marked[path] {
				t.Errorf("%s has a case and carries no ComponentRef", path)
			}
			document := "apiVersion: launcher.gokure.dev/v1alpha1\nkind: Application\nmetadata: {name: demo}\nspec:\n" +
				"  components:\n    - name: web\n      type: webservice\n      properties: {image: nginx:1.27}\n"
			if c.trait != "" {
				document += "      traits:\n        - " + c.trait + "\n"
			}
			if c.policy != "" {
				document += "  policies:\n    - " + c.policy + "\n"
			}
			app, err := oam.Parse([]byte(document))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = newTransformer().Transform(app, oam.TransformContext{Namespace: "demo"})
			if err == nil || !strings.Contains(err.Error(), c.refusal) {
				t.Errorf("err = %v, want it to hold %q", err, c.refusal)
			}
		})
	}
}
