package patch

import (
	"strings"
	"testing"
)

// Every header form of the package tests and the README is still read as TOML.
func TestIsTOMLFormatKeepsHeaderForms(t *testing.T) {
	for _, header := range []string{
		"[deployment.app]", "[ deployment.app ]", "[a.b]", "[deployment.my_app-2.spec..template]",
		"[deployment.app.containers.0]", "[service.app.ports.name=https]",
		"[deployment.app.containers[image.name=main]]", "[widget.app.items.pattern=a{2}]",
		"[widget.app.items.pattern=a.b]", "[${values.x}.app]", "[deployment.${values.x}]",
	} {
		if !IsTOMLFormat(header + "\nreplicas: 3\n") {
			t.Errorf("%s is not read as TOML", header)
		}
	}
}

// A patch file is read as what it is and to its end: no patch is lost without an error.
func TestLoadPatchFileLosesNoPatch(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		want     int
		wantErr  string
	}{
		{name: "a list on one line", in: "[{target: a, patch: {data.x: y}}]\n", want: 1},
		{name: "an empty list", in: "[]\n"},
		{name: "a value that holds =", in: "data.cmd: \"a = b\"\n", want: 1},
		{name: "a trailing separator", in: "data.x: y\n---\n", want: 1},
		{name: "a null second document", in: "data.x: y\n---\nnull\n", want: 1},
		{name: "a TOML file", in: "# c\n[deployment.app]\nreplicas: 3\n", want: 1},
		{name: "a TOML header with a variable", in: "[deployment.${values.name}]\nreplicas: 3\n", want: 1},
		{name: "a TOML selector with a brace", in: "[widget.app.items.pattern=a{2}]\nenabled: true\n", want: 1},
		{name: "an empty list with a comment", in: "[] # no patches\n"},
		{name: "a ] in the comment of an open list", in: "[ # ]\n  {target: a, patch: {data.x: y}}\n]\n", want: 1},
		{name: "a mapping tagged null", in: "data.x: y\n--- !!null {data.z: w}\n", wantErr: "line 2: a patch file holds one YAML document"},
		{name: "text tagged null", in: "data.x: y\n--- !!null not-null\n", wantErr: "line 2: a patch file holds one YAML document"},
		{name: "a list on one line that starts with a key", in: "[patch: {data.x: y}]\n", want: 1},
		{name: "a header without a name", in: "[deployment]\n", wantErr: "invalid patch list: yaml: "},
		{name: "a second document", in: "data.x: y\n---\ndata.z: w\n", wantErr: "line 2: a patch file holds one YAML document"},
		{name: "content after a null document", in: "data.x: y\n---\n---\ndata.z: w\n", wantErr: "line 3: a patch file holds one YAML document"},
		{name: "broken text after a separator", in: "data.x: y\n---\n: : [\n", wantErr: "failed to read patch input: yaml: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patches, err := LoadPatchFile(strings.NewReader(tc.in))
			switch {
			case tc.wantErr != "":
				if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) {
					t.Fatalf("error %v, want %q", err, tc.wantErr)
				}
			case err != nil:
				t.Fatal(err)
			case len(patches) != tc.want:
				t.Fatalf("%d patches, want %d", len(patches), tc.want)
			}
		})
	}
}
