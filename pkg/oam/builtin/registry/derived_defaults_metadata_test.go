package registry_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// The three properties the engine reads off a kind component (objectName, labels,
// annotations) work on a derived type as they do on its kind (go-kure/launcher#1631):
// published, accepted, written on the object, and out of the endpoint query's way.

func TestDerivedDefaults_ObjectLabelsAndAnnotationsAsOnTheKind(t *testing.T) {
	const meta = "labels:\n  team: web\nannotations:\n  note: hello\n"
	cert := func(typ string) string {
		_, out, err := ddRun(t, oam.Component{Name: "web", Type: typ, Properties: ddProps(t, meta+"secretName: web-tls\ndnsNames: [web.example.com]\nissuerRef:\n  name: ca\n")})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		return out
	}
	plain, derived := cert("certificate"), cert("tls-certificate")
	if !strings.Contains(plain, "team: web") || !strings.Contains(plain, "note: hello") {
		t.Fatalf("the kind does not carry the metadata:\n%s", plain)
	}
	if plain != derived {
		t.Errorf("tls-certificate builds another object than certificate\nkind:\n%s\ntype:\n%s", plain, derived)
	}

	// A document that sets them on the kind is accepted on each hardened type.
	for _, w := range ddWorkloads() {
		t.Run(w.typ, func(t *testing.T) {
			_, kindOut, err := ddRun(t, oam.Component{Name: "web", Type: w.kind, Properties: ddProps(t, meta+w.props("automountServiceAccountToken: false\n"+ddPod))})
			if err != nil {
				t.Fatalf("%s with labels and annotations: %v", w.kind, err)
			}
			_, out, err := ddRun(t, oam.Component{Name: "web", Type: w.typ, Properties: ddProps(t, meta+w.props(ddPod))})
			if err != nil {
				t.Fatalf("%s with labels and annotations: %v", w.typ, err)
			}
			if !strings.Contains(out, "team: web") || !strings.Contains(out, "note: hello") {
				t.Errorf("%s drops the metadata:\n%s", w.typ, out)
			}
			if out != kindOut {
				t.Errorf("%s builds another object than %s with the row authored\nkind:\n%s\ntype:\n%s", w.typ, w.kind, kindOut, out)
			}
		})
	}
}

func TestDerivedDefaults_EndpointQueryIsPreparedAsForTheKind(t *testing.T) {
	w := ddWorkloads()[0]
	tr := newTransformer()
	pod := ddPod + "    ports:\n      - containerPort: 8080\n"
	query := func(typ, extra string) ([]string, error) {
		comp := oam.Component{Name: "web", Type: typ, Properties: ddProps(t, extra+w.props(pod))}
		eps, err := tr.ComponentEndpoints(&comp)
		var got []string
		for _, e := range eps {
			got = append(got, e.PodSelector.String())
		}
		return got, err
	}
	// Labels, annotations and a valid objectName are no spec fields.
	const meta = "objectName: named-web\nlabels:\n  team: web\nannotations:\n  note: hello\n"
	kindEps, kindErr := query(w.kind, meta)
	typeEps, typeErr := query(w.typ, meta)
	if kindErr != nil || typeErr != nil {
		t.Fatalf("the endpoint query refuses the metadata: kind %v, type %v", kindErr, typeErr)
	}
	if len(kindEps) == 0 || strings.Join(kindEps, ",") != strings.Join(typeEps, ",") {
		t.Errorf("endpoints differ: kind %v, type %v", kindEps, typeEps)
	}
	// An objectName that is no string is refused by the query, for the kind and the type.
	_, kindErr = query(w.kind, "objectName: 5\n")
	_, typeErr = query(w.typ, "objectName: 5\n")
	if kindErr == nil || typeErr == nil {
		t.Errorf("a numeric objectName is accepted: kind %v, type %v", kindErr, typeErr)
	}
}
