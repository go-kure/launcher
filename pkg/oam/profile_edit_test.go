package oam_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

func TestSwitchOnProfile(t *testing.T) {
	tests := []struct {
		name, text string
		fixes      []oam.ProfileFix
		// want is the text after the change, and "" where it is refused.
		want string
	}{
		{
			name: "a key", text: "spec:\r\n  #a: 1 #kept\r\n  b: 2",
			fixes: []oam.ProfileFix{{Path: "spec", Line: 2, YAML: "a: 1 #kept"}},
			want:  "spec:\r\n  a: 1 #kept\r\n  b: 2",
		},
		{
			name: "an item inside a list", text: "spec:\n  apis:\n    - a\n    #- b\n    - c\n",
			fixes: []oam.ProfileFix{{Path: "spec.apis", Line: 4, YAML: "- b"}},
			want:  "spec:\n  apis:\n    - a\n    - b\n    - c\n",
		},
		{
			name: "a block and a key in it", text: "spec:\n  #facts:\n    #region: r\n",
			fixes: []oam.ProfileFix{{Path: "spec", Line: 2, YAML: "facts:"}, {Path: "spec.facts", Line: 3, YAML: "region: r"}},
			want:  "spec:\n  facts:\n    region: r\n",
		},
		{
			name: "a key of a class", text: "spec:\n  classes:\n    - name: a\n      #default: true\n",
			fixes: []oam.ProfileFix{{Path: "spec.classes[0]", Line: 4, YAML: "default: true"}},
			want:  "spec:\n  classes:\n    - name: a\n      default: true\n",
		},
		{
			name: "a line inside a text value", text: "spec:\n  note: |\n    #a: 1\n",
			fixes: []oam.ProfileFix{{Path: "spec", Line: 3, YAML: "a: 1"}},
		},
		{
			name: "a mapping the file uses twice", text: "spec:\n  one: &m\n    x: 1\n    #a: 1\n  two: *m\n",
			fixes: []oam.ProfileFix{{Path: "spec.one", Line: 4, YAML: "a: 1"}},
		},
		{
			name: "a key that is written already", text: "spec:\n  a: 1\n  #a: 2\n",
			fixes: []oam.ProfileFix{{Path: "spec", Line: 3, YAML: "a: 2"}},
		},
		{
			name: "a line without a #", text: "spec:\n  a: 1\n",
			fixes: []oam.ProfileFix{{Path: "spec", Line: 2, YAML: "a: 1"}},
		},
		{
			// A text field reads "01" and "1" as two values.
			name:  "an anchor that an alias takes another spelling from",
			text:  "spec:\n  a: &v 1\n  #b: &v 01\n  c: *v\n",
			fixes: []oam.ProfileFix{{Path: "spec", Line: 3, YAML: "b: &v 01"}},
		},
		{
			// A text field reads the bytes that the tag names, not their base64.
			name:  "an anchor that an alias takes another tag from",
			text:  "spec:\n  a: &v YQ==\n  #b: &v !!binary YQ==\n  c: *v\n",
			fixes: []oam.ProfileFix{{Path: "spec", Line: 3, YAML: "b: &v !!binary YQ=="}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := oam.SwitchOnProfile([]byte(tt.text), tt.fixes)
			switch {
			case tt.want == "" && err == nil:
				t.Errorf("not refused: %q", got)
			case tt.want != "" && (err != nil || string(got) != tt.want):
				t.Errorf("got %q, error %v, want %q", got, err, tt.want)
			}
		})
	}
}

// A fix of a suggestion holds what the line says, and the words of "serves" are
// no example however the key is written.
func TestOpenProfilePointsFixOfALine(t *testing.T) {
	tests := []struct {
		name, class, yaml string
	}{
		{
			name:  "a default written as yes",
			class: "    - name: vault\n      type: external-secrets.io/v1/ClusterSecretStore\n      #default: yes\n",
			yaml:  "default: yes",
		},
		{
			name: "a quoted serves below a line that says example",
			class: "    - name: ca\n      type: cert-manager.io/v1/ClusterIssuer\n      default: true\n" +
				"      ## Words (example)\n      #'serves': [public, internal]\n",
			yaml: "'serves': [public, internal]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := []byte(openHead + "  classes:\n" + tt.class)
			points, err := oam.OpenProfilePoints(data)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range points {
				for _, fix := range p.Fixes {
					if fix.Line == 0 {
						continue
					}
					if fix.YAML != tt.yaml || fix.Example {
						t.Errorf("fix %q, example %t, want %q and no example", fix.YAML, fix.Example, tt.yaml)
					}
					if _, err := oam.SwitchOnProfile(data, []oam.ProfileFix{fix}); err != nil {
						t.Error(err)
					}
					return
				}
			}
			t.Fatalf("no fix with a line: %+v", points)
		})
	}
}

// Each suggested fact is decided by itself, with the line that opens the block.
func TestProfileOpenPointSwitches(t *testing.T) {
	text := strings.Replace(openHead, "  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
		"  #facts:\n    #clusterName: c1\n    #region: r1\n", 1)
	points, err := oam.OpenProfilePoints([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range points {
		if p.Subject != "facts" {
			continue
		}
		sets, separate := p.Switches()
		var got []string
		for _, set := range sets {
			var yaml []string
			for _, fix := range set {
				yaml = append(yaml, fix.YAML)
			}
			got = append(got, strings.Join(yaml, " "))
		}
		if want := "facts: clusterName: c1,facts: region: r1"; !separate || strings.Join(got, ",") != want {
			t.Errorf("separate %t, sets %q", separate, got)
		}
		return
	}
	t.Fatal("no facts entry")
}
