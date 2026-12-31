package kurel

import (
	"strings"
	"testing"
)

// saysMore tells whether err says that more may show up.
func saysMore(err error) bool {
	list, ok := err.(interface{ MoreMayShow() bool }) //nolint:errorlint // the list itself, as kurel asks it
	return ok && list.MoreMayShow()
}

// pooled is a postgresql entry that its own rule refuses, over two fields.
const pooled = "    - id: db\n      type: postgresql@v1\n      properties:\n        pooler: {instances: 1}\n"

// A run that ends on a mistake it does not name, or that leaves a check out,
// says so, also with one mistake listed.
func TestBuild_SaysThatMoreMayShow(t *testing.T) {
	for name, tc := range map[string]struct {
		spec string
		want []string
		more bool
	}{
		"other mistakes in the same component": {
			buildWeb("a", "        env: [{name: 1}]\n        replicas: -1\n        resources: {limits: {cpu: lots}}\n"),
			[]string{"env[0].name"},
			true,
		},
		"a reader that is refused for something else": {
			buildWeb("a", "        replicas: two\n") +
				buildWeb("b", "        env:\n          - {name: A, value: \"${ components.a.name }\"}\n") +
				buildWeb("z", withTraits(host("z.other.net"))),
			[]string{"properties.replicas"},
			true,
		},
		"a wrong when": {
			strings.Replace(buildWeb("a", ""), "- id: a\n", "- id: a\n      when: \"${ 1 }\"\n", 1),
			[]string{"when"},
			true,
		},
		"a component's own rule": {
			buildWeb("a", withTraits(host("a.other.net"))) + buildWeb("b", withTraits(host("b.other.net"))) + pooled,
			[]string{"a.other.net", "b.other.net", "pooler.enabled"},
			true,
		},
		"two entries of one name": {
			strings.Replace(buildWeb("a", ""), "- id: a\n", "- id: a\n      name: twin\n", 1) +
				strings.Replace(buildWeb("b", ""), "- id: b\n", "- id: b\n      name: twin\n", 1) +
				buildWeb("c", withTraits(host("c.other.net"))),
			[]string{"earlier component", "c.other.net"},
			true,
		},
		"an unknown trait type": {
			buildWeb("a", "        replicas: two\n") + buildWeb("b", withTraits(refusingTrait("nosuch@v1"))),
			[]string{"properties.replicas", "nosuch"},
			true,
		},
		"an unknown component type": {
			buildWeb("a", withTraits(host("a.other.net"))) + "    - id: b\n      type: nosuch@v1\n",
			[]string{"a.other.net", "nosuch"},
			true,
		},
		"one property, the rest in order": {
			buildWeb("a", "        replicas: two\n") + buildWeb("b", ""),
			[]string{"properties.replicas"},
			false,
		},
		// The trait cannot be read without its size, so the rest of it is unchecked.
		"a required property of the wrong type": {
			buildWeb("a", withTraits(refusingTrait("pvc@v1", "name: data", "size: [1]", "mountPath: /data"))),
			[]string{"properties.size"},
			true,
		},
		"one trait, the rest in order": {
			buildWeb("a", withTraits(host("a.other.net"))) + buildWeb("b", ""),
			[]string{"a.other.net"},
			false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := buildRefused(t, "  components:\n"+tc.spec, "")
			got := refusalsOf(t, err)
			if len(got) != len(tc.want) {
				t.Fatalf("%d refusals, want %d:\n%v", len(got), len(tc.want), err)
			}
			for i, want := range tc.want {
				if !strings.Contains(got[i].Error(), want) {
					t.Errorf("refusal %d = %q, want one holding %q", i, got[i], want)
				}
			}
			if saysMore(err) != tc.more {
				t.Errorf("says that more may show up: %v, want %v\n%v", saysMore(err), tc.more, err)
			}
		})
	}
}
