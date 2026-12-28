package registry_test

import (
	"strings"
	"testing"

	"sigs.k8s.io/yaml"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/probe"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// These tests hold the derived-defaults table (go-kure/launcher#1631): a higher-level
// type over a kind fills the rows of its table when the author left them out, and
// builds what the plain kind builds otherwise.

const ddPod = "containers:\n  - name: app\n    image: registry.example/team/app:1.2.3\n"

func ddProps(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := yaml.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decoding the test properties: %v", err)
	}
	return out
}

// ddIndent indents every line of s by prefix.
func ddIndent(s, prefix string) string {
	return prefix + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n"+prefix) + "\n"
}

// ddWorkload is one hardened type: the type, the plain kind it builds, the
// properties of a valid component of it, with podSpec standing at the pod spec
// the kind's template holds, and the pod spec's path in the properties.
type ddWorkload struct {
	typ, kind string
	props     func(podSpec string) string
	podPath   string
}

func ddWorkloads() []ddWorkload {
	tmpl := "  metadata:\n    labels:\n      tier: web\n  spec:\n"
	selector := "selector:\n  matchLabels:\n    tier: web\n"
	return []ddWorkload{
		{"hardened-deployment", "deployment", func(p string) string { return selector + "template:\n" + tmpl + ddIndent(p, "    ") }, "template.spec"},
		{"hardened-daemonset", "daemonset", func(p string) string { return selector + "template:\n" + tmpl + ddIndent(p, "    ") }, "template.spec"},
		{"hardened-statefulset", "statefulset", func(p string) string {
			return "serviceName: web\n" + selector + "template:\n" + tmpl + ddIndent(p, "    ")
		}, "template.spec"},
		{"hardened-job", "job", func(p string) string {
			return selector + "template:\n" + tmpl + "    restartPolicy: Never\n" + ddIndent(p, "    ")
		}, "template.spec"},
		{"hardened-cronjob", "cronjob", func(p string) string {
			// A CronJob takes no selector: the API server generates its Job's.
			return "schedule: \"0 * * * *\"\njobTemplate:\n  spec:\n" + ddIndent("template:\n"+tmpl+"      restartPolicy: Never\n"+ddIndent(p, "      "), "    ")
		}, "jobTemplate.spec.template.spec"},
	}
}

// ddRun transforms one component through the whole registry and returns the
// provenance, the generated objects and the refusal.
func ddRun(t *testing.T, comp oam.Component) (*oam.Provenance, string, error) {
	t.Helper()
	prov, out, err := probe.Run(newTransformer(), []oam.Component{comp}, &defaultsPolicy{})
	return prov, string(out), err
}

func TestDerivedDefaults_TLSCertificate_FillsSecretName(t *testing.T) {
	comp := oam.Component{Name: "web", Type: "tls-certificate", Properties: ddProps(t, "dnsNames: [web.example.com]\nissuerRef:\n  name: ca\n")}
	prov, out, err := ddRun(t, comp)
	if err != nil {
		t.Fatalf("a tls-certificate with no secretName is refused: %v", err)
	}
	if !strings.Contains(out, "secretName: web-tls") {
		t.Errorf("the Certificate does not carry secretName web-tls:\n%s", out)
	}
	want := oam.Source{Kind: oam.SourceBuiltin, Ref: "tls-certificate.secretName"}
	if got := entriesOf(prov, owner{component: "web"})["secretName"]; got != want {
		t.Errorf("secretName reports %+v, want %+v", got, want)
	}
}

func TestDerivedDefaults_TLSCertificate_AuthoredAndNullSecretName(t *testing.T) {
	prov, out, err := ddRun(t, oam.Component{Name: "web", Type: "tls-certificate", Properties: ddProps(t, "secretName: mine\ndnsNames: [web.example.com]\nissuerRef:\n  name: ca\n")})
	if err != nil {
		t.Fatalf("authored secretName: %v", err)
	}
	if !strings.Contains(out, "secretName: mine") || strings.Contains(out, "web-tls") {
		t.Errorf("an authored secretName must stand:\n%s", out)
	}
	// An authored value the rule hands on is reported as the rule's copy of it.
	copied := oam.Source{Kind: oam.SourceCopied, Ref: "component/tls-certificate@v1alpha1", From: oam.SourceAuthored}
	if got := entriesOf(prov, owner{component: "web"})["secretName"]; got != copied {
		t.Errorf("the authored secretName reports %+v, want %+v", got, copied)
	}
	_, out, err = ddRun(t, oam.Component{Name: "web", Type: "tls-certificate", Properties: ddProps(t, "secretName: null\ndnsNames: [web.example.com]\nissuerRef:\n  name: ca\n")})
	if err != nil {
		t.Fatalf("null secretName: %v", err)
	}
	if !strings.Contains(out, "secretName: web-tls") {
		t.Errorf("a null secretName is absence and must be filled:\n%s", out)
	}
}

func TestDerivedDefaults_PlainCertificateStillRefusesAMissingSecretName(t *testing.T) {
	_, _, err := ddRun(t, oam.Component{Name: "web", Type: "certificate", Properties: ddProps(t, "issuerRef:\n  name: ca\n")})
	if err == nil || !strings.Contains(err.Error(), "secretName") {
		t.Fatalf("the plain certificate kind must keep refusing a missing secretName, got %v", err)
	}
}

func TestDerivedDefaults_TLSCertificate_KeepsTheObjectName(t *testing.T) {
	comp := oam.Component{Name: "web", Type: "tls-certificate", Properties: ddProps(t, "objectName: web-cert\ndnsNames: [web.example.com]\nissuerRef:\n  name: ca\n")}
	_, out, err := ddRun(t, comp)
	if err != nil {
		t.Fatalf("objectName on a tls-certificate: %v", err)
	}
	if !strings.Contains(out, "name: web-cert") {
		t.Errorf("the Certificate is not named by objectName:\n%s", out)
	}
	if !strings.Contains(out, "secretName: web-tls") {
		t.Errorf("the secret name derives from the component, not the object name:\n%s", out)
	}
}

func TestDerivedDefaults_Hardened_AutomountConstant(t *testing.T) {
	for _, w := range ddWorkloads() {
		t.Run(w.typ, func(t *testing.T) {
			prov, out, err := ddRun(t, oam.Component{Name: "web", Type: w.typ, Properties: ddProps(t, w.props(ddPod))})
			if err != nil {
				t.Fatalf("a %s with no service account is refused: %v", w.typ, err)
			}
			if !strings.Contains(out, "automountServiceAccountToken: false") {
				t.Errorf("the pod does not switch the token off:\n%s", out)
			}
			path := w.podPath + ".automountServiceAccountToken"
			want := oam.Source{Kind: oam.SourceBuiltin, Ref: w.typ + "." + path}
			if got := entriesOf(prov, owner{component: "web"})[path]; got != want {
				t.Errorf("%s reports %+v, want %+v", path, got, want)
			}
			// The plain kind of the same document fills nothing.
			_, plain, err := ddRun(t, oam.Component{Name: "web", Type: w.kind, Properties: ddProps(t, w.props(ddPod))})
			if err != nil {
				t.Fatalf("the plain %s: %v", w.kind, err)
			}
			if strings.Contains(plain, "automountServiceAccountToken") {
				t.Errorf("the plain %s fills the token automount:\n%s", w.kind, plain)
			}
		})
	}
}

func TestDerivedDefaults_Hardened_TheGuardReadsTheEffectiveServiceAccount(t *testing.T) {
	cases := []struct {
		name, extra string
		filled      bool
	}{
		{"serviceAccountName", "serviceAccountName: runner\n", false},
		{"deprecated alias", "serviceAccount: runner\n", false},
		{"empty name", "serviceAccountName: \"\"\n", true},
		{"null name", "serviceAccountName: null\n", true},
		{"authored true", "automountServiceAccountToken: true\n", false},
		{"authored false", "automountServiceAccountToken: false\n", true},
	}
	for _, w := range ddWorkloads() {
		for _, tc := range cases {
			t.Run(w.typ+"/"+tc.name, func(t *testing.T) {
				prov, out, err := ddRun(t, oam.Component{Name: "web", Type: w.typ, Properties: ddProps(t, w.props(tc.extra+ddPod))})
				if err != nil {
					t.Fatalf("%v", err)
				}
				if tc.filled != strings.Contains(out, "automountServiceAccountToken: false") {
					t.Errorf("filled = %v wanted, objects:\n%s", tc.filled, out)
				}
				got := entriesOf(prov, owner{component: "web"})[w.podPath+".automountServiceAccountToken"]
				switch {
				case strings.HasPrefix(tc.name, "authored"):
					// The value the author wrote is the rule's copy of it, never a built-in fill.
					want := oam.Source{Kind: oam.SourceCopied, Ref: "component/" + w.typ + "@v1alpha1", From: oam.SourceAuthored}
					if got != want {
						t.Errorf("an authored value reports %+v, want %+v", got, want)
					}
				case tc.filled:
					want := oam.Source{Kind: oam.SourceBuiltin, Ref: w.typ + "." + w.podPath + ".automountServiceAccountToken"}
					if got != want {
						t.Errorf("the fill reports %+v, want %+v", got, want)
					}
				case got != (oam.Source{}):
					t.Errorf("no value was written, yet the report has %+v", got)
				}
			})
		}
	}
}

func TestDerivedDefaults_Hardened_EndpointsAndOutputsAreTheKinds(t *testing.T) {
	podWithPort := ddPod + "    ports:\n      - containerPort: 8080\n"
	w := ddWorkloads()[0]
	tr := newTransformer()
	hardened := oam.Component{Name: "web", Type: w.typ, Properties: ddProps(t, w.props(podWithPort))}
	plain := oam.Component{Name: "web", Type: w.kind, Properties: ddProps(t, w.props(podWithPort))}
	got, err := tr.ComponentEndpoints(&hardened)
	if err != nil {
		t.Fatalf("endpoints of %s: %v", w.typ, err)
	}
	want, err := tr.ComponentEndpoints(&plain)
	if err != nil {
		t.Fatalf("endpoints of %s: %v", w.kind, err)
	}
	if len(want) == 0 || len(got) != len(want) {
		t.Fatalf("endpoints = %+v, want the kind's %+v", got, want)
	}
	outs, err := tr.ComponentOutputs(&hardened)
	if err != nil {
		t.Fatalf("outputs of %s: %v", w.typ, err)
	}
	if len(outs) != 1 || outs[0].Key != oam.ObjectOutputKey || outs[0].Name != "web" || outs[0].Kind.Kind != "Deployment" {
		t.Errorf("outputs = %+v, want the one object record of the Deployment named web", outs)
	}
}

// TestDerivedDefaults_Types is the one place the names are held: the maintainer
// may rename a type before the first stable release.
func TestDerivedDefaults_Types(t *testing.T) {
	rules := registry.ComponentLoweringRules()
	for _, name := range []string{"tls-certificate", "hardened-deployment", "hardened-statefulset", "hardened-daemonset", "hardened-job", "hardened-cronjob"} {
		if _, ok := rules[name]; !ok {
			t.Errorf("no lowering rule registered for %q", name)
		}
	}
}

// The Naming hook names the object of a derived type as it names the kind's.
func TestDerivedDefaults_NamingHookNamesTheObjectAsForTheKind(t *testing.T) {
	hook := func(req oam.NameRequest) (string, bool) {
		if req.Component == "web" && req.Role == oam.NameRoleObject {
			return "hooked-" + req.Default, true
		}
		return "", false
	}
	objects := func(typ string) string {
		app := &oam.Application{
			APIVersion: oam.SupportedAPIVersion, Kind: "Application", Metadata: oam.Metadata{Name: "pkg", Namespace: "default"},
			Spec: oam.ApplicationSpec{Components: []oam.Component{{Name: "web", Type: typ,
				Properties: ddProps(t, "secretName: s\ndnsNames: [web.example.com]\nissuerRef:\n  name: ca\n")}}},
		}
		cluster, _, err := newTransformer().TransformWithPolicy(app, oam.TransformContext{Namespace: "default", Naming: hook})
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		return string(manifestsOf(t, cluster))
	}
	plain, derived := objects("certificate"), objects("tls-certificate")
	if !strings.Contains(plain, "name: hooked-web") {
		t.Fatalf("the hook did not name the plain kind's object:\n%s", plain)
	}
	if plain != derived {
		t.Errorf("the derived type names its object differently\nkind:\n%s\nderived:\n%s", plain, derived)
	}
}
