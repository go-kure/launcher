package oam_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

func TestWriteProfileFixesOnALine(t *testing.T) {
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
		{
			// A text field reads the spelling also where the file tags a number.
			name:  "an anchor that an alias takes another tagged number from",
			text:  "spec:\n  a: &v !!int 01\n  #b: &v !!int 1\n  c: *v\n",
			fixes: []oam.ProfileFix{{Path: "spec", Line: 3, YAML: "b: &v !!int 1"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _, err := oam.WriteProfileFixes([]byte(tt.text), tt.fixes)
			switch {
			case tt.want == "" && err == nil:
				t.Errorf("not refused: %q", got)
			case tt.want != "" && (err != nil || string(got) != tt.want):
				t.Errorf("got %q, error %v, want %q", got, err, tt.want)
			}
		})
	}
}

// A fix with no "#" line replaces the value of its key or adds a line, and
// undoing it gives the file back byte for byte.
func TestWriteProfileFixesWithoutALine(t *testing.T) {
	const class = "spec:\n  classes:\n    - name: a\n      type: t\n"
	tests := []struct {
		name, text, path, yaml string
		// want is the text after the change, and "" where it is refused.
		want string
		// byHand is set where the refusal is about the place in the file.
		byHand bool
	}{
		{
			name: "a new key of spec", text: "spec:\n  a: 1\n\n  # about b\n#b: 2\nother: 1\n",
			path: "spec", yaml: "c: 3",
			want: "spec:\n  a: 1\n  c: 3\n\n  # about b\n#b: 2\nother: 1\n",
		},
		{
			name: "below a list whose dashes stand at the column of its key",
			text: "spec:\n  apis:\n  - a\n  - b\n", path: "spec", yaml: "c: 3",
			want: "spec:\n  apis:\n  - a\n  - b\n  c: 3\n",
		},
		{
			name: "a key of a class", text: class + "    - name: b\n      type: t\n", path: "spec.classes[0]",
			yaml: "default: true", want: class + "      default: true\n    - name: b\n      type: t\n",
		},
		{
			name: "no line end at the end", text: "spec:\r\n  a: 1", path: "spec", yaml: "c: 3",
			want: "spec:\r\n  a: 1\r\n  c: 3",
		},
		{
			name: "the value of a key, with its comment", text: "spec:\n  a: []  # none yet\n  b: 2\n",
			path: "spec", yaml: "a: [x]", want: "spec:\n  a: [x]  # none yet\n  b: 2\n",
		},
		{
			name: "a key with no value", text: "spec:\n  a: # none yet\n  b: 2\n", path: "spec", yaml: "a: [x]",
			want: "spec:\n  a: [x] # none yet\n  b: 2\n",
		},
		{
			name: "a value in a class written in braces", text: "spec:\n  classes:\n    - {name: a, serves: [], type: t}\n",
			path: "spec.classes[0]", yaml: "serves: [public]",
			want: "spec:\n  classes:\n    - {name: a, serves: [public], type: t}\n",
		},
		{
			name: "a new key in braces", text: "spec:\n  classes:\n    - {name: 'a}', type: t} # one\n",
			path: "spec.classes[0]", yaml: "default: true",
			want: "spec:\n  classes:\n    - {name: 'a}', type: t, default: true} # one\n",
		},
		{name: "empty braces", text: "spec: {}\n", path: "spec", yaml: "c: 3", want: "spec: {c: 3}\n"},
		{
			name: "an entry of a list in brackets", text: "spec:\n  apis: [a, b]\n", path: "spec.apis", yaml: "- c",
			want: "spec:\n  apis: [a, b, c]\n",
		},
		{
			name: "an entry of a block list", text: "spec:\n  apis:\n    - a\n    # b is gone\n  c: 1\n",
			path: "spec.apis", yaml: "- b", want: "spec:\n  apis:\n    - a\n    - b\n    # b is gone\n  c: 1\n",
		},
		{
			name: "a key spelled with quotes stays so", text: "spec:\n  \"a\" : []  # x\n", path: "spec", yaml: "a: [y]",
			want: "spec:\n  \"a\" : [y]  # x\n",
		},
		{name: "braces below their tag", text: "spec: !\n  {}\n", path: "spec", yaml: "c: 3", byHand: true},
		{name: "a value of two keys", text: "spec: {}\n", path: "spec", yaml: "a: 1, b: 2"},
		{name: "not YAML", text: "spec:\n  a: 1\n", path: "spec", yaml: "c: [x"},
		{name: "a value that ends the braces", text: "spec: {a: 1}\n", path: "spec", yaml: "c: 2}"},
		{name: "a value with another line end", text: "spec:\n  a: 1\n", path: "spec", yaml: "c: x\u2028d: 1"},
		{name: "two entries", text: "spec:\n  apis: [a]\n", path: "spec.apis", yaml: "- b, c"},
		{
			name: "braces over several lines", text: "spec: {a: 1,\n  b: 2}\n", path: "spec", yaml: "c: 3", byHand: true,
		},
		{
			name: "a class that is an alias", text: "x: &c {name: a}\nspec:\n  classes: [*c]\n",
			path: "spec.classes[0]", yaml: "default: true", byHand: true,
		},
		{
			name: "a mapping with an anchor", text: "spec:\n  facts: &f\n    a: 1\n  more: *f\n",
			path: "spec.facts", yaml: "c: 3", byHand: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixes := []oam.ProfileFix{{Path: tt.path, YAML: tt.yaml}}
			got, edits, err := oam.WriteProfileFixes([]byte(tt.text), fixes)
			if errors.Is(err, oam.ErrProfileByHand) != tt.byHand {
				t.Errorf("by hand: error %v", err)
			}
			if tt.want == "" {
				if err == nil {
					t.Errorf("not refused: %q", got)
				}
				return
			}
			if err != nil || string(got) != tt.want {
				t.Fatalf("got %q, error %v, want %q", got, err, tt.want)
			}
			back, err := oam.UndoProfileFixes(got, fixes, edits)
			if err != nil || string(back) != tt.text {
				t.Errorf("undone %q, error %v, want %q", back, err, tt.text)
			}
		})
	}
}

// Two fixes of one call can write one line, and undoing them gives the file back
// byte for byte.
func TestUndoProfileFixesOnOneLine(t *testing.T) {
	tests := []struct {
		name, text, want string
		fixes            []oam.ProfileFix
	}{
		{
			name: "a line of the file written twice", text: "spec: {}\n", want: "spec: {c: 3, d: 4}\n",
			fixes: []oam.ProfileFix{{Path: "spec", YAML: "c: 3"}, {Path: "spec", YAML: "d: 4"}},
		},
		{
			name: "a line one fix added written by the next", text: "spec:\n  a: 1\n",
			want:  "spec:\n  a: 1\n  apis: [x]\n",
			fixes: []oam.ProfileFix{{Path: "spec", YAML: "apis: []"}, {Path: "spec.apis", YAML: "- x"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, edits, err := oam.WriteProfileFixes([]byte(tt.text), tt.fixes)
			if err != nil || string(got) != tt.want {
				t.Fatalf("got %q, error %v, want %q", got, err, tt.want)
			}
			back, err := oam.UndoProfileFixes(got, tt.fixes, edits)
			if err != nil || string(back) != tt.text {
				t.Errorf("undone %q, error %v, want %q", back, err, tt.text)
			}
		})
	}
}

// A value written on a "#" line keeps the comment at its end.
func TestWriteProfileFixesOtherValueOnALine(t *testing.T) {
	fix := oam.ProfileFix{Path: "spec", Line: 2, YAML: "a: [x] # guess"}
	got, _, err := oam.WriteProfileFixes([]byte("spec:\r\n  #a: [x] # guess\r\n"), []oam.ProfileFix{fix.With("[y]")})
	if want := "spec:\r\n  a: [y] # guess\r\n"; err != nil || string(got) != want {
		t.Errorf("got %q, error %v, want %q", got, err, want)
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
					if _, _, err := oam.WriteProfileFixes(data, []oam.ProfileFix{fix}); err != nil {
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
