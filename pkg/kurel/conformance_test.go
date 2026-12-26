package kurel

// The conformance suite (go-kure/launcher#2080, docs/kurel/design.md §11): each directory of
// testdata/conformance is one build of a package, with its expected output or refusal.

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
)

const conformanceDir = "testdata/conformance"

// conformanceCase is a case.yaml. Every path in it is relative to the case's directory.
type conformanceCase struct {
	Package   string   `json:"package"`
	Name      string   `json:"name"`
	Namespace string   `json:"namespace"`
	Profile   string   `json:"profile"`
	Values    []string `json:"values,omitempty"`
	// Expect is a hand-written expect.yaml that the same output has to meet by behaviour.
	Expect string `json:"expect,omitempty"`
}

// refuseRequests fails the test on any request of the default transport.
type refuseRequests struct{ t *testing.T }

func (r refuseRequests) RoundTrip(request *http.Request) (*http.Response, error) {
	r.t.Errorf("a build sent a request to %s", request.URL)
	return nil, http.ErrUseLastResponse
}

// TestConformance runs every case twice. UPDATE_GOLDEN=1 writes expected.yaml or error.txt.
func TestConformance(t *testing.T) {
	previous := http.DefaultTransport
	http.DefaultTransport = refuseRequests{t}
	t.Cleanup(func() { http.DefaultTransport = previous })

	cases, err := filepath.Glob(filepath.Join(conformanceDir, "*"))
	if err != nil || len(cases) == 0 {
		t.Fatalf("no case in %s: %v", conformanceDir, err)
	}
	for _, dir := range cases {
		t.Run(filepath.Base(dir), func(t *testing.T) { runConformanceCase(t, dir) })
	}
}

func runConformanceCase(t *testing.T, dir string) {
	t.Helper()
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var c conformanceCase
	if err := yaml.UnmarshalStrict(read("case.yaml"), &c); err != nil {
		t.Fatalf("decode case.yaml: %v", err)
	}

	// build loads everything anew, so that the second run shares nothing with the first.
	build := func() (*BuildResult, error) {
		pkg, err := Load(context.Background(), os.DirFS(filepath.Join(dir, c.Package)))
		if err != nil {
			return nil, err
		}
		profile, err := oam.ParseClusterProfile(read(c.Profile))
		if err != nil {
			return nil, err
		}
		in := BuildInput{
			Package: pkg, Name: c.Name, Namespace: c.Namespace,
			Profile: ProfileSource{Name: filepath.Base(c.Profile), Profile: profile},
		}
		for _, name := range c.Values {
			in.Values.Files = append(in.Values.Files, ValuesFile{Name: filepath.Base(name), Data: read(name)})
		}
		return Build(context.Background(), in)
	}
	outcome := func() (string, string, *BuildResult) {
		res, err := build()
		if err != nil {
			return "error.txt", err.Error() + "\n", nil
		}
		return "expected.yaml", string(res.YAML), res
	}
	file, got, res := outcome()
	if againFile, again, _ := outcome(); againFile != file || again != got {
		t.Fatalf("two builds differ:\n%s\n%s", got, again)
	}

	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"expected.yaml", "error.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil && name != file {
			t.Fatalf("the case holds %s, but the build gave:\n%s", name, got)
		}
	}
	if want := string(read(file)); got != want {
		t.Errorf("%s differs (UPDATE_GOLDEN=1 rewrites it; review the diff):\n%s", file, got)
	}

	if c.Expect == "" {
		return
	}
	if res == nil {
		t.Fatalf("a case with an expectation was refused: %s", got)
	}
	var want referenceExpectation
	if err := yaml.UnmarshalStrict(read(c.Expect), &want); err != nil {
		t.Fatalf("decode %s: %v", c.Expect, err)
	}
	if differences := compareReference(t, want, decodeReference(t, res.YAML)); len(differences) != 0 {
		t.Errorf("differences from %s:\n%s", c.Expect, strings.Join(differences, "\n"))
	}
	// The two report lines no object shows.
	var unread, omitted []string
	for _, warning := range res.Report.Warnings {
		if warning.Text == unreadInput {
			unread = append(unread, warning.Path)
		}
	}
	for _, policy := range res.Report.OmittedNetworkPolicies {
		omitted = append(omitted, policy.Name)
	}
	if !slices.Equal(unread, want.Report.UnreadInputs) {
		t.Errorf("unread inputs: %v, want %v", unread, want.Report.UnreadInputs)
	}
	if !slices.Equal(omitted, want.Report.OmittedPolicies) {
		t.Errorf("omitted policies: %v, want %v", omitted, want.Report.OmittedPolicies)
	}
}
