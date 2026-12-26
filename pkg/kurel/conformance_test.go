package kurel

// The conformance suite (go-kure/launcher#2080, docs/kurel/design.md §11): each directory of
// testdata/conformance is one build of a package, with its expected output or refusal.

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/errors"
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

// decodeConformanceCase reads a case.yaml. An install has a namespace, and an expectation names its
// Secrets in it, so a case without one is broken.
func decodeConformanceCase(data []byte) (conformanceCase, error) {
	var c conformanceCase
	if err := yaml.UnmarshalStrict(data, &c); err != nil {
		return c, errors.Wrap(err, "decode case.yaml")
	}
	if c.Namespace == "" {
		return c, errors.New("case.yaml names no namespace")
	}
	return c, nil
}

func TestDecodeConformanceCase(t *testing.T) {
	const rest = "package: p\nname: n\nprofile: cluster.yaml\n"
	for _, tc := range []struct {
		name, data, refusal string // refusal is "" where the case is read
	}{
		{name: "with a namespace", data: rest + "namespace: ns\n"},
		{name: "no namespace", data: rest, refusal: "case.yaml names no namespace"},
		{name: "an empty one", data: rest + "namespace: \"\"\n", refusal: "case.yaml names no namespace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ""
			if _, err := decodeConformanceCase([]byte(tc.data)); err != nil {
				got = err.Error()
			}
			if got != tc.refusal {
				t.Errorf("refusal %q, want %q", got, tc.refusal)
			}
		})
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
	c, err := decodeConformanceCase(read("case.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	// build loads everything anew, so that the second run shares nothing with the first. A case that
	// does not load is a broken case: only an error of Build is a refusal.
	build := func() (*BuildResult, error) {
		pkg, err := Load(context.Background(), os.DirFS(filepath.Join(dir, c.Package)))
		if err != nil {
			t.Fatalf("load %s: %v", c.Package, err)
		}
		profile, err := oam.ParseClusterProfile(read(c.Profile))
		if err != nil {
			t.Fatalf("parse %s: %v", c.Profile, err)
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
	res, err := build()
	again, againErr := build()
	file, got := "expected.yaml", ""
	switch {
	case (err == nil) != (againErr == nil), err != nil && err.Error() != againErr.Error():
		t.Fatalf("two builds differ: %v, then %v", err, againErr)
	case err != nil:
		file, got = "error.txt", err.Error()+"\n"
	case !bytes.Equal(res.YAML, again.YAML), !reflect.DeepEqual(res.Report, again.Report):
		t.Fatalf("two builds differ:\n%s%+v\nthen:\n%s%+v", res.YAML, res.Report, again.YAML, again.Report)
	default:
		got = string(res.YAML)
	}

	// The hand-written expectation comes before any write, so that a build that misses it is not
	// recorded.
	if c.Expect != "" {
		if err != nil {
			t.Fatalf("a case with an expectation was refused: %s", got)
		}
		if differences := expectationDifferences(t, read(c.Expect), c.Namespace, res); len(differences) != 0 {
			t.Fatalf("differences from %s:\n%s", c.Expect, strings.Join(differences, "\n"))
		}
	}

	other := map[string]string{"expected.yaml": "error.txt", "error.txt": "expected.yaml"}[file]
	if _, err := os.Stat(filepath.Join(dir, other)); err == nil {
		t.Fatalf("the case holds %s, but the build gave:\n%s", other, got)
	}
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if want := string(read(file)); got != want {
		t.Errorf("%s differs (UPDATE_GOLDEN=1 rewrites it; review the diff):\n%s", file, got)
	}
}

// expectationDifferences holds a build against an expect.yaml: the objects by behaviour, and the
// report lines the expectation states. namespace is the install's.
func expectationDifferences(t *testing.T, data []byte, namespace string, res *BuildResult) []string {
	t.Helper()
	var want referenceExpectation
	if err := yaml.UnmarshalStrict(data, &want); err != nil {
		t.Fatalf("decode the expectation: %v", err)
	}
	differences := compareReference(t, want, decodeReference(t, res.YAML))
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
		differences = append(differences, fmt.Sprintf("unread inputs: %v, want %v", unread, want.Report.UnreadInputs))
	}
	if !slices.Equal(omitted, want.Report.OmittedPolicies) {
		differences = append(differences, fmt.Sprintf("omitted policies: %v, want %v", omitted, want.Report.OmittedPolicies))
	}
	// The Secrets the user creates are those of the report that no store fills. The expectation names
	// them in the install's namespace, so one of another namespace is listed with its own.
	create := map[string][]string{}
	for _, secret := range res.Report.Secrets {
		if secret.Store != "" {
			continue
		}
		name := secret.SecretName
		if secret.Namespace != namespace {
			name = secret.Namespace + "/" + name
		}
		keys := create[name]
		for _, key := range secret.Keys {
			keys = append(keys, key.Key)
		}
		slices.Sort(keys)
		create[name] = keys
	}
	if !maps.EqualFunc(create, want.Report.SecretsToCreate, slices.Equal) {
		differences = append(differences,
			fmt.Sprintf("secrets to create in the report: %v, want %v", create, want.Report.SecretsToCreate))
	}
	return differences
}

// The objects of a build do not show what its report says, so a report with other Secrets to create
// has to be a difference of its own.
func TestConformanceExpectationReadsTheReport(t *testing.T) {
	read := func(path ...string) []byte {
		data, err := os.ReadFile(filepath.Join(path...))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	manifests := read(conformanceDir, "notes-dev", "expected.yaml")
	expectation := read(referenceDir, "notes-dev", "expect.yaml")
	secret := func(namespace, name string, keys ...string) oam.RequiredSecret {
		required := oam.RequiredSecret{Namespace: namespace, SecretName: name}
		for _, key := range keys {
			required.Keys = append(required.Keys, oam.RequiredSecretKey{Key: key})
		}
		return required
	}
	database := secret("notes-dev", "notes-db", "username", "password")
	session := secret("notes-dev", "notes-app", "sessionKey")
	const want = ", want map[notes-app:[sessionKey] notes-db:[password username]]"
	for _, tc := range []struct {
		name    string
		secrets []oam.RequiredSecret
		listed  string // "" where the report is as expected
	}{
		{name: "the Secrets expected", secrets: []oam.RequiredSecret{database, session}},
		{name: "none", listed: "map[]"},
		{
			name:    "one with no key",
			secrets: []oam.RequiredSecret{database, session, secret("notes-dev", "unexpected")},
			listed:  "map[notes-app:[sessionKey] notes-db:[password username] unexpected:[]]",
		},
		{
			name:    "one in another namespace",
			secrets: []oam.RequiredSecret{database, secret("other", "notes-app", "sessionKey")},
			listed:  "map[notes-db:[password username] other/notes-app:[sessionKey]]",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := &BuildResult{YAML: manifests, Report: BuildReport{Secrets: tc.secrets}}
			var differences []string
			if tc.listed != "" {
				differences = []string{"secrets to create in the report: " + tc.listed + want}
			}
			if got := expectationDifferences(t, expectation, "notes-dev", res); !slices.Equal(got, differences) {
				t.Errorf("differences: %q, want %q", got, differences)
			}
		})
	}
}
