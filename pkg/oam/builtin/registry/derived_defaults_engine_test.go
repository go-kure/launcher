package registry_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/probe"
)

// A higher-level type over a kind is treated by the engine as the kind's own authored
// component (oam.AuthoredComponentEmitter), so what the engine does for the plain kind
// it does for the type: the capability fill and the authored checks
// (go-kure/launcher#1631).

const ddClaims = `serviceName: db
selector:
  matchLabels:
    tier: web
template:
  metadata:
    labels:
      tier: web
  spec:
    automountServiceAccountToken: false
    containers:
      - name: app
        image: registry.example/team/app:1.2.3
volumeClaimTemplates:
  - metadata:
      name: data
    spec:
      resources:
        requests:
          storage: 1Gi
  - metadata:
      name: logs
    spec:
      storageClassName: null
      resources:
        requests:
          storage: 1Gi
  - metadata:
      name: own
    spec:
      storageClassName: mine
      resources:
        requests:
          storage: 1Gi
`

// ddStatefulset transforms one statefulset of typ with the claims above on a cluster
// with a default StorageClass class, and returns the generated objects,
// the capabilities the build consumed and the report.
func ddStatefulset(t *testing.T, typ, props string) (string, []string, *oam.Provenance) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application", Metadata: oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{Name: "db", Type: typ, Properties: ddProps(t, props)}}},
	}
	classes := []oam.ClusterClass{{Name: "platform-ssd", Type: "storage.k8s.io/v1/StorageClass", Default: true}}
	cluster, result, prov, err := newTransformer().TransformWithProvenance(app, oam.TransformContext{Namespace: "default", Classes: classes})
	if err != nil {
		t.Fatalf("%s: %v", typ, err)
	}
	return string(manifestsOf(t, cluster)), result.ConsumedCapabilities, prov
}

func TestDerivedDefaults_StatefulsetKeepsTheCapabilityFillOfTheKind(t *testing.T) {
	// The plain kind with the row's value authored is the object the type builds.
	plain, plainConsumed, plainProv := ddStatefulset(t, "statefulset", ddClaims)
	hardened, consumed, prov := ddStatefulset(t, "hardened-statefulset", strings.Replace(ddClaims, "    automountServiceAccountToken: false\n", "", 1))
	if plain != hardened {
		t.Errorf("hardened-statefulset builds another object than the statefulset with the row authored\nkind:\n%s\ntype:\n%s", plain, hardened)
	}
	if n := strings.Count(hardened, "storageClassName: platform-ssd"); n != 2 {
		t.Errorf("%d claims took the platform class, want the two that left it out:\n%s", n, hardened)
	}
	if !strings.Contains(hardened, "storageClassName: mine") {
		t.Errorf("the authored class is gone:\n%s", hardened)
	}
	// No capability is read for a claim's class.
	if len(consumed) != 0 || len(plainConsumed) != 0 {
		t.Errorf("consumed capabilities = %v, the kind's = %v, want none", consumed, plainConsumed)
	}
	// Its attribution: the classes, at each claim that took the default, as for the kind.
	want := oam.Source{Kind: oam.SourceClass, Detail: string(oam.ClassDefaulted)}
	for _, path := range []string{"volumeClaimTemplates[0].spec.storageClassName", "volumeClaimTemplates[1].spec.storageClassName"} {
		got, kind := entriesOf(prov, owner{component: "db"})[path], entriesOf(plainProv, owner{component: "db"})[path]
		if got != want || kind != want {
			t.Errorf("%s: type reports %+v, kind reports %+v, want %+v", path, got, kind, want)
		}
	}
	// The row's own fill is reported beside it.
	if got, want := entriesOf(prov, owner{component: "db"})["template.spec.automountServiceAccountToken"],
		(oam.Source{Kind: oam.SourceBuiltin, Ref: "hardened-statefulset.template.spec.automountServiceAccountToken"}); got != want {
		t.Errorf("the row's fill reports %+v, want %+v", got, want)
	}
}

// The authored checks of the kind run on the type: the environment policy's replica
// maximum refuses the same document with the same words. (TestBoundedBy_* holds every
// class the kind publishes against each type.)
func TestDerivedDefaults_TheKindsPolicyBoundsApply(t *testing.T) {
	policy := &defaultsPolicy{maxReplicas: i32(3)}
	for _, w := range ddWorkloads()[:1] {
		doc := w.props(ddPod) + "replicas: 9\n"
		_, _, kindErr := probe.Run(newTransformer(), []oam.Component{{Name: "web", Type: w.kind, Properties: ddProps(t, doc)}}, policy)
		_, _, typeErr := probe.Run(newTransformer(), []oam.Component{{Name: "web", Type: w.typ, Properties: ddProps(t, doc)}}, policy)
		if kindErr == nil || !strings.Contains(kindErr.Error(), "replica") {
			t.Fatalf("the kind accepts replicas above the maximum: %v", kindErr)
		}
		if typeErr == nil || !strings.Contains(typeErr.Error(), "replica") {
			t.Fatalf("%s accepts replicas above the maximum: %v", w.typ, typeErr)
		}
		if strings.ReplaceAll(typeErr.Error(), w.typ, w.kind) != kindErr.Error() {
			t.Errorf("the refusals differ\nkind: %v\ntype: %v", kindErr, typeErr)
		}
	}
}

// The kind's strict decode matches keys without regard to case, so the type reads the
// pod through the spelling the document used: no second spelling of the field, no
// default beside a service account named as `ServiceAccountName`.
func TestDerivedDefaults_KeysAreMatchedWithoutRegardToCase(t *testing.T) {
	w := ddWorkloads()[0] // hardened-deployment
	objects := func(typ, doc string) string {
		_, out, err := ddRun(t, oam.Component{Name: "web", Type: typ, Properties: ddProps(t, doc)})
		if err != nil {
			t.Fatalf("%s: %v\n%s", typ, err, doc)
		}
		return out
	}
	respell := func(doc string) string {
		return strings.Replace(doc, "  spec:\n", "  Spec:\n", 1)
	}
	cases := []struct{ name, extra, kindExtra string }{
		{"account in another case", "ServiceAccountName: runner\n", "ServiceAccountName: runner\n"},
		{"alias in another case", "SERVICEACCOUNT: runner\n", "SERVICEACCOUNT: runner\n"},
		{"authored field in another case", "AutomountServiceAccountToken: true\n", "AutomountServiceAccountToken: true\n"},
		{"null field in another case", "AutomountServiceAccountToken: null\n", "AutomountServiceAccountToken: false\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, want := objects(w.typ, w.props(tc.extra+ddPod)), objects(w.kind, w.props(tc.kindExtra+ddPod)); got != want {
				t.Errorf("the type builds another object than the kind\nkind:\n%s\ntype:\n%s", want, got)
			}
		})
	}
	t.Run("pod spec in another case", func(t *testing.T) {
		got := objects(w.typ, respell(w.props(ddPod)))
		want := objects(w.kind, respell(w.props("automountServiceAccountToken: false\n"+ddPod)))
		if got != want || !strings.Contains(got, "automountServiceAccountToken: false") {
			t.Errorf("the type builds another object than the kind\nkind:\n%s\ntype:\n%s", want, got)
		}
	})
}
