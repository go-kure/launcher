package registry_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests hold go-kure/launcher#1827: a derived type reads its input as its kind
// does. The endpoint query is prepared as the engine prepares it for the plain kind
// (objectName read as a name, labels and annotations checked), and a Go caller's named
// string and named map are read as the JSON the kind's decode reads.

// ddAccountName and ddPodMap are the named types of a Go caller that builds properties.
type (
	ddAccountName string
	ddPodMap      map[string]any
)

// ddAt returns the map at path (dot-separated) in props.
func ddAt(t *testing.T, props map[string]any, path string) map[string]any {
	t.Helper()
	cur := props
	if path == "" {
		return cur
	}
	for _, key := range strings.Split(path, ".") {
		next, ok := cur[key].(map[string]any)
		if !ok {
			t.Fatalf("no map at %q in the test properties (stopped at %q)", path, key)
		}
		cur = next
	}
	return cur
}

// ddPodProps returns the properties of a valid component of w, with extra at the
// pod spec.
func ddPodProps(t *testing.T, w ddWorkload, extra string) map[string]any {
	t.Helper()
	return ddProps(t, w.props(extra+ddPod))
}

// ddQueries are the two questions the engine prepares a kind component for: its
// endpoints and its outputs.
var ddQueries = map[string]func(t *testing.T, comp *oam.Component) error{
	"endpoints": func(t *testing.T, comp *oam.Component) error {
		t.Helper()
		_, err := newTransformer().ComponentEndpoints(comp)
		return err
	},
	"outputs": func(t *testing.T, comp *oam.Component) error {
		t.Helper()
		_, err := newTransformer().ComponentOutputs(comp)
		return err
	},
}

// The endpoint and outputs queries of a derived type answer as the queries of its kind
// do: they refuse what the kind's refuse, and nothing the kind's accept. (A kind that
// answers no endpoints, the job and the cronjob, refuses nothing at that query, and so
// does its type.)
func TestDerivedDefaults_QueriesRefuseAsTheKindDoes(t *testing.T) {
	cases := []struct {
		name, key string
		value     any
		want      string
	}{
		{"object name", "objectName", "Bad_Name", "objectName"},
		{"label value", "labels", map[string]any{"team": 5}, `labels["team"]`},
		{"label key", "labels", map[string]any{"bad key!": "x"}, `labels["bad key!"]`},
		{"annotation key", "annotations", map[string]any{"bad key!": "x"}, `annotations["bad key!"]`},
	}
	refused := 0
	for query, ask := range ddQueries {
		for _, w := range ddWorkloads() {
			for _, tc := range cases {
				t.Run(query+"/"+w.typ+"/"+tc.name, func(t *testing.T) {
					plain := ddPodProps(t, w, "")
					plain[tc.key] = tc.value
					kindErr := ask(t, &oam.Component{Name: "web", Type: w.kind, Properties: plain})
					derived := ddPodProps(t, w, "")
					derived[tc.key] = tc.value
					err := ask(t, &oam.Component{Name: "web", Type: w.typ, Properties: derived})
					if kindErr == nil {
						if err != nil {
							t.Errorf("the %s refuses what the plain %s accepts: %v", w.typ, w.kind, err)
						}
						return
					}
					refused++
					if !strings.Contains(kindErr.Error(), tc.want) {
						t.Fatalf("the plain %s refuses the %s query without naming %q: %v", w.kind, query, tc.want, kindErr)
					}
					if err == nil || !strings.Contains(err.Error(), tc.want) {
						t.Errorf("the %s must refuse the %s query as its kind does (naming %q), got %v", w.typ, query, tc.want, err)
					}
				})
			}
		}
	}
	if refused == 0 {
		t.Error("no plain kind refused any case: the control is void")
	}
}

// A named string as the service account is read as the kind's decode reads it: "" names none.
func TestDerivedDefaults_GuardReadsANamedStringAsTheKindDoes(t *testing.T) {
	cases := []struct {
		name   string
		value  any
		filled bool
	}{
		{"empty named string", ddAccountName(""), true},
		{"named string", ddAccountName("runner"), false},
	}
	for _, w := range ddWorkloads() {
		for _, tc := range cases {
			t.Run(w.typ+"/"+tc.name, func(t *testing.T) {
				props := ddPodProps(t, w, "")
				ddAt(t, props, w.podPath)["serviceAccountName"] = tc.value
				// The kind accepts the named string (the same document builds).
				plain := oam.Component{Name: "web", Type: w.kind, Properties: props}
				if _, _, err := ddRun(t, plain); err != nil {
					t.Fatalf("the plain %s refuses the named string: %v", w.kind, err)
				}
				props = ddPodProps(t, w, "")
				ddAt(t, props, w.podPath)["serviceAccountName"] = tc.value
				_, out, err := ddRun(t, oam.Component{Name: "web", Type: w.typ, Properties: props})
				if err != nil {
					t.Fatalf("%v", err)
				}
				if got := strings.Contains(out, "automountServiceAccountToken: false"); got != tc.filled {
					t.Errorf("filled = %v, want %v, objects:\n%s", got, tc.filled, out)
				}
			})
		}
	}
}

// A named map at any parent of the row path is walked, as the kind's decode reads it:
// the plain kind builds the same objects from the named map as from the plain one, and
// so does the type, with the default filled in both.
func TestDerivedDefaults_RowWalkReadsANamedMapAsTheKindDoes(t *testing.T) {
	for _, w := range ddWorkloads() {
		segments := strings.Split(w.podPath, ".")
		for depth := 1; depth <= len(segments); depth++ {
			prefix := strings.Join(segments[:depth], ".")
			named := func(t *testing.T) map[string]any {
				t.Helper()
				props := ddPodProps(t, w, "")
				parent, leaf := "", prefix
				if i := strings.LastIndex(prefix, "."); i >= 0 {
					parent, leaf = prefix[:i], prefix[i+1:]
				}
				ddAt(t, props, parent)[leaf] = ddPodMap(ddAt(t, props, prefix))
				return props
			}
			build := func(t *testing.T, typ string, props map[string]any) string {
				t.Helper()
				_, out, err := ddRun(t, oam.Component{Name: "web", Type: typ, Properties: props})
				if err != nil {
					t.Fatalf("%s: %v", typ, err)
				}
				return out
			}
			t.Run(w.typ+"/"+prefix, func(t *testing.T) {
				// The kind reads the named map as the plain one.
				if plain, namedOut := build(t, w.kind, ddPodProps(t, w, "")), build(t, w.kind, named(t)); plain != namedOut {
					t.Fatalf("the plain %s builds a named map at %s differently from a plain one\nplain:\n%s\nnamed:\n%s", w.kind, prefix, plain, namedOut)
				}
				want := build(t, w.typ, ddPodProps(t, w, ""))
				if !strings.Contains(want, "automountServiceAccountToken: false") {
					t.Fatalf("the plain-map document is not filled, the control is void:\n%s", want)
				}
				if got := build(t, w.typ, named(t)); got != want {
					t.Errorf("a named map at %s builds differently from the same document in plain maps\nplain:\n%s\nnamed:\n%s", prefix, want, got)
				}
			})
		}
	}
}
