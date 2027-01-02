package kurel

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// checkedProfile states everything `profile check` looks for. A case takes one
// thing away, so its line numbers are those here: spec is line 4, the classes
// are lines 9 to 13.
const checkedProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: checked}
spec:
  apis: [networking.k8s.io/v1/NetworkPolicy]
  metrics: {trafficFrom: [{namespace: monitoring}]}
  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}
  classes:
    - {name: disk, type: storage.k8s.io/v1/StorageClass, default: true, serves: [fast, bulk, shared]}
    - {name: web, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public, internal], hostnames: ['*.apps.example.com'], trafficFrom: [{namespace: traefik}]}
    - {name: ca, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [public, internal]}
    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true}
    - {name: snap, type: snapshot.storage.k8s.io/v1/VolumeSnapshotClass, default: true}
`

// runCheck runs `kurel profile check` on text written to a file and returns what
// it prints and its exit status.
func runCheck(t *testing.T, text string, args ...string) (string, int, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "platform.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := NewKurelCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(append([]string{"profile", "check", path}, args...))
	err := cmd.Execute()
	if stderr.Len() > 0 {
		t.Errorf("stderr: %s", stderr.String())
	}
	var status exitStatus
	switch {
	case err == nil:
		return stdout.String(), 0, nil
	case errors.As(err, &status):
		return stdout.String(), int(status), nil
	default:
		return stdout.String(), 1, err
	}
}

// without returns checkedProfile with each pair's first text replaced by its
// second.
func without(t *testing.T, pairs ...string) string {
	t.Helper()
	text := checkedProfile
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(text, pairs[i]) {
			t.Fatalf("the profile has no %q", pairs[i])
		}
		text = strings.Replace(text, pairs[i], pairs[i+1], 1)
	}
	return text
}

const (
	noOpenPoints = "platform.yaml: no open points\n"
	oneOpenPoint = "platform.yaml: 1 open point\n\n"
	notInFile    = "\nNot in this file (fine if the cluster has none):\n"

	webLine     = "    - {name: web, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public, internal], hostnames: ['*.apps.example.com'], trafficFrom: [{namespace: traefik}]}\n"
	caLine      = "    - {name: ca, type: cert-manager.io/v1/ClusterIssuer, default: true, serves: [public, internal]}\n"
	vaultLine   = "    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true}\n"
	apisLine    = "  apis: [networking.k8s.io/v1/NetworkPolicy]\n"
	metricsLine = "  metrics: {trafficFrom: [{namespace: monitoring}]}\n"
	hosts       = "hostnames: ['*.apps.example.com']"

	noWildcard = `line 10, IngressClass web
  - no wildcard in hostnames: a package that asks for the domain of this class, with no default of its own, does not build.
    Set in the class, with your own domain:
      hostnames: ['*.apps.example.com']
`
	noTrafficFrom = `line 10, IngressClass web
  - no trafficFrom: kurel writes no NetworkPolicy rule that lets the router in to a route through this class, so allow it yourself where a NetworkPolicy closes the pods.
    Set in the class, with the namespace and labels of your router (for Cilium's own router: ciliumEntity: ingress, and cilium.io/v2/CiliumNetworkPolicy under apis):
      trafficFrom: [{namespace: router-example, podSelector: {matchLabels: {app: router-example}}}]
`
	noStatement = `line 4, NetworkPolicy
  - the file does not say whether the cluster enforces it: a build that writes a NetworkPolicy stops, for example for a route to a backend through a class whose trafficFrom names a namespace.
    Add to apis, if the cluster enforces NetworkPolicies:
      - networking.k8s.io/v1/NetworkPolicy
    and if it does not, set under spec:
      networkPolicies: unenforced
`
	noStatementNoAPIs = `line 4, NetworkPolicy
  - the file does not say whether the cluster enforces it: a build that writes a NetworkPolicy stops, for example for a route to a backend through a class whose trafficFrom names a namespace.
    Set under spec, if the cluster enforces NetworkPolicies:
      apis: [networking.k8s.io/v1/NetworkPolicy]
    and if it does not:
      networkPolicies: unenforced
`
)

func TestProfileCheck(t *testing.T) {
	tests := []struct {
		name   string
		text   []string // pairs for without
		want   string
		status int
	}{
		{name: "complete", want: noOpenPoints},
		{
			name: "no hostnames", text: []string{hosts + ", ", ""},
			want: oneOpenPoint + noWildcard, status: 2,
		},
		{
			name: "exact host only", text: []string{"*.apps.example.com", "a.example.com"},
			want: oneOpenPoint + `line 10, IngressClass web
  - no wildcard in hostnames: a package that asks for the domain of this class, with no default of its own, does not build.
    Add to its hostnames, with your own domain:
      - '*.apps.example.com'
`, status: 2,
		},
		{
			name: "two wildcards", text: []string{hosts, "hostnames: ['*.a.example.com', '*.b.example.com']"},
			want: oneOpenPoint + `line 10, IngressClass web
  - several wildcards in hostnames and no preferred: a package that asks for the domain of this class, with no default of its own, does not build.
    Set in the class the one that packages get:
      preferred: '*.a.example.com'
`, status: 2,
		},
		{
			name: "two wildcards, one preferred",
			text: []string{hosts, "hostnames: ['*.a.example.com', '*.b.example.com'], preferred: '*.b.example.com'"},
			want: noOpenPoints,
		},
		{
			name: "no trafficFrom", text: []string{", trafficFrom: [{namespace: traefik}]", ""},
			want: oneOpenPoint + noTrafficFrom, status: 2,
		},
		{
			name: "no class serves a word", text: []string{"serves: [public, internal], hostnames", "hostnames"},
			want: oneOpenPoint + `line 10, IngressClass web
  - serves no word: a route that asks for "public" or "internal" cannot use it.
    Set in the class the words that are true:
      serves: [public, internal]
`, status: 2,
		},
		{
			name: "a class that is not the default may be removed", status: 2,
			text: []string{"default: true, serves: [public, internal], hostnames", "hostnames"},
			want: "platform.yaml: 2 open points in 1 place\n\n" + `line 10, IngressClass web
  - serves no word: a route that asks for "public" or "internal" cannot use it.
    Set in the class the words that are true, or remove the class if no package uses it:
      serves: [public, internal]
  - no default class: an expose, ingress or httproute trait that names no class does not build.
    Set in the class:
      default: true
`,
		},
		{
			name: "a default issuer serves no word", text: []string{"default: true, serves: [public, internal]}", "default: true}"},
			want: oneOpenPoint + `line 11, ClusterIssuer ca
  - serves no word: a certificate that asks for "public" cannot name it.
    Set in the class the words that are true:
      serves: [public, internal]
`, status: 2,
		},
		{
			name: "an issuer that is not the default serves no word", status: 2,
			text: []string{caLine, "    - {name: ca, type: cert-manager.io/v1/ClusterIssuer}\n"},
			want: "platform.yaml: 2 open points in 1 place\n\n" + `line 11, ClusterIssuer ca
  - serves no word: a certificate that asks for "public" or "internal" cannot name it.
    Set in the class the words that are true, or remove the class if no package uses it:
      serves: [public, internal]
  - no default class: a certificate trait that names no class does not build.
    Set in the class:
      default: true
`,
		},
		{
			name: "suggested hostnames with several wildcards need a preferred one", status: 2,
			text: []string{webLine, `    - name: web
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves: [public, internal]
      trafficFrom: [{namespace: traefik}]
      #hostnames: ['*.a.example.com', '*.b.example.com']
      #preferred: '*.b.example.com'
`},
			want: oneOpenPoint + `line 10, IngressClass web
  - no wildcard in hostnames: a package that asks for the domain of this class, with no default of its own, does not build.
    Remove the "#" on lines 15 and 16 if they are right.
`,
		},
		{
			name: "suggested hostnames with several wildcards and no preferred suggested", status: 2,
			text: []string{webLine, `    - name: web
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves: [public, internal]
      trafficFrom: [{namespace: traefik}]
      #hostnames: ['*.a.example.com', '*.b.example.com']
`},
			want: oneOpenPoint + `line 10, IngressClass web
  - no wildcard in hostnames: a package that asks for the domain of this class, with no default of its own, does not build.
    Remove the "#" on line 15 if it is right, and add the one that packages get:
      preferred: '*.a.example.com'
`,
		},
		{
			name: "a suggestion with no wildcard settles nothing", status: 2,
			text: []string{webLine, `    - name: web
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves: [public, internal]
      trafficFrom: [{namespace: traefik}]
      #hostnames: [a.example.com]
`},
			want: oneOpenPoint + `line 10, IngressClass web
  - no wildcard in hostnames: a package that asks for the domain of this class, with no default of its own, does not build.
    Set in the class, with your own domain:
      hostnames: ['*.apps.example.com']
`,
		},
		{
			name: "no default route class", text: []string{"default: true, serves: [public", "serves: [public"},
			want: oneOpenPoint + `line 10, IngressClass web
  - no default class: an expose, ingress or httproute trait that names no class does not build.
    Set in the class:
      default: true
`, status: 2,
		},
		{
			name: "no default issuer", text: []string{caLine, strings.Replace(caLine, "default: true, ", "", 1)},
			want: oneOpenPoint + `line 11, ClusterIssuer ca
  - no default class: a certificate trait that names no class does not build.
    Set in the class:
      default: true
`, status: 2,
		},
		{
			name: "no default store, of two",
			text: []string{vaultLine, "    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore}\n    - {name: other, type: external-secrets.io/v1/ClusterSecretStore}\n"},
			want: oneOpenPoint + `line 12, ClusterSecretStore
  - no default class: a secret or external-secret trait that is given no store does not build.
    Set in one of the classes:
      default: true
`, status: 2,
		},
		{
			name: "no default snapshot class", text: []string{"VolumeSnapshotClass, default: true", "VolumeSnapshotClass"},
			want: oneOpenPoint + `line 13, VolumeSnapshotClass snap
  - no default class: a volsync trait that names no snapshot class does not build, unless one has the driver of its volume.
    Set in the class:
      default: true
`, status: 2,
		},
		{
			name: "no default storage class", text: []string{"StorageClass, default: true, ", "StorageClass, "},
			want: noOpenPoints,
		},
		{
			name: "NetworkPolicies not stated", text: []string{"networking.k8s.io/v1/NetworkPolicy", "cilium.io/v2"},
			want: oneOpenPoint + noStatement, status: 2,
		},
		{
			name: "NetworkPolicies not stated, no apis", text: []string{apisLine, ""},
			want: oneOpenPoint + noStatementNoAPIs, status: 2,
		},
		{
			name: "unenforced asks for no traffic rules",
			text: []string{apisLine, "  networkPolicies: unenforced\n", metricsLine, "", ", trafficFrom: [{namespace: traefik}]", ""},
			want: noOpenPoints,
		},
		{
			name: "no public and no internal route",
			text: []string{webLine, ""},
			want: noOpenPoints + notInFile +
				"  no class serves \"public\": an expose, ingress or httproute trait that asks for \"public\" does not build.\n" +
				"  no class serves \"internal\": an expose, ingress or httproute trait that asks for \"internal\" does not build.\n",
		},
		{
			name: "no shared storage", text: []string{"bulk, shared]", "bulk]"},
			want: noOpenPoints + notInFile +
				"  no class serves \"shared\": a pvc trait or a postgresql component that asks for class \"shared\" does not build.\n",
		},
		{
			name: "no issuer", text: []string{caLine, ""},
			want: noOpenPoints + notInFile +
				"  no ClusterIssuer: the build itself asks for no certificate for an Ingress, and a certificate that names no issuer of its own does not build.\n",
		},
		{
			name: "no public issuer", text: []string{"default: true, serves: [public, internal]}", "default: true, serves: [internal]}"},
			want: noOpenPoints + notInFile +
				"  no ClusterIssuer serves \"public\": a certificate that asks for \"public\" does not build.\n",
		},
		{
			name: "no secret store", text: []string{vaultLine, ""},
			want: noOpenPoints + notInFile +
				"  no ClusterSecretStore: an external-secret trait does not build, and neither does a secret trait that the values give a store.\n",
		},
		{
			name: "no metrics, NetworkPolicies enforced", text: []string{metricsLine, ""},
			want: noOpenPoints + notInFile +
				"  no metrics: a monitoring trait on pods that a NetworkPolicy closes does not build.\n",
		},
		{
			name: "no metrics, NetworkPolicies not stated", text: []string{metricsLine, "", apisLine, ""},
			want: oneOpenPoint + noStatementNoAPIs + notInFile +
				"  no metrics: a monitoring trait on pods that a NetworkPolicy closes does not build.\n",
			status: 2,
		},
		{
			name: "unstated facts", text: []string{"clusterName: c1, region: r1, ", ""},
			want: noOpenPoints + notInFile +
				"  no fact clusterName, region: a package that reads one does not build, unless it has a default of its own or the values give the fact.\n",
		},
		{
			name: "two points, in the order of their lines", status: 2,
			text: []string{hosts + ", ", "", "VolumeSnapshotClass, default: true", "VolumeSnapshotClass", "networking.k8s.io/v1/NetworkPolicy", "cilium.io/v2"},
			want: "platform.yaml: 3 open points\n\n" + noWildcard + `
line 13, VolumeSnapshotClass snap
  - no default class: a volsync trait that names no snapshot class does not build, unless one has the driver of its volume.
    Set in the class:
      default: true

` + noStatement,
		},
		{
			name: "suggestion lines", status: 2,
			text: []string{
				webLine, `    - name: web
      type: networking.k8s.io/v1/IngressClass
      #serves: [public, internal]
      #default: true
      ## #hostnames: ['*.prose.example.com']
      # hostnames: ['*.prose.example.com']
      #hostnames: ['*.apps.example.com']
      #trafficFrom: [{namespace: traefik}]
`,
				apisLine, "  #apis: [networking.k8s.io/v1/NetworkPolicy]\n",
				metricsLine, "  #metrics: {trafficFrom: [{namespace: monitoring}]}\n",
				"  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
				"  #facts:\n    #clusterName: c1\n    ## The region (example).\n    #region: r1\n  #networkPolicies: unenforced\n",
			},
			want: `platform.yaml: 5 open points in 2 places

line 14, IngressClass web
  - serves no word: a route that asks for "public" or "internal" cannot use it.
    Remove the "#" on line 16 and keep the words that are true, or remove the class if no package uses it.
  - no wildcard in hostnames: a package that asks for the domain of this class, with no default of its own, does not build.
    Remove the "#" on line 20 if it is right.
  - no trafficFrom: kurel writes no NetworkPolicy rule that lets the router in to a route through this class, so allow it yourself where a NetworkPolicy closes the pods.
    Remove the "#" on line 21 if it is right.
  - no default class: an expose, ingress or httproute trait that names no class does not build.
    Remove the "#" on line 17 if it is right.

line 4, NetworkPolicy
  - the file does not say whether the cluster enforces it: a build that writes a NetworkPolicy stops, for example for a route to a backend through a class whose trafficFrom names a namespace.
    Remove the "#" on line 5 if the cluster enforces NetworkPolicies, or on line 11 if it does not.
` + notInFile +
				"  no metrics: a monitoring trait on pods that a NetworkPolicy closes does not build. Remove the \"#\" on line 6 if it is right.\n" +
				"  no fact clusterName, region, baseDomain, provider: a package that reads one does not build, unless it has a default of its own or the values give the fact. Remove the \"#\" on lines 7, 8 and 10 where they are right.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, status, err := runCheck(t, without(t, tt.text...))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("printed:\n%s\nwant:\n%s", got, tt.want)
			}
			if status != tt.status {
				t.Errorf("exit status %d, want %d", status, tt.status)
			}
		})
	}
}

// Classes in two namespaces can have one name: each is told its own line.
func TestProfileCheckTwoClassesOfOneName(t *testing.T) {
	got, _, err := runCheck(t, `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: gateways}
spec:
  apis: [networking.k8s.io/v1/NetworkPolicy]
  classes:
    - name: edge
      type: gateway.networking.k8s.io/v1/Gateway
      namespace: public
      tls: gateway
      default: true
      serves: [public]
      hostnames: ["*.example.com"]
      #trafficFrom: [{namespace: public}]
    - name: edge
      type: gateway.networking.k8s.io/v1/Gateway
      namespace: private
      tls: gateway
      serves: [internal]
      hostnames: ["*.internal.example.com"]
      #trafficFrom: [{namespace: private}]
`)
	if err != nil {
		t.Fatal(err)
	}
	if !namesLine(got, 14) || !namesLine(got, 21) {
		t.Errorf("a class's own line is not named:\n%s", got)
	}
}

// A suggestion that stands further left than a class's keys belongs to what
// follows the class, and so does everything below it.
func TestProfileCheckSuggestionOfAnotherBlock(t *testing.T) {
	text := `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: blocks}
spec:
  networkPolicies: unenforced
  classes:
    - name: web
      type: networking.k8s.io/v1/IngressClass
      default: true
      serves: [public, internal]
  #metrics:
      #hostnames: ['*.other.example.com']
`
	got, _, err := runCheck(t, text)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "no wildcard in hostnames") || strings.Contains(got, "other.example.com") ||
		namesLine(got, 12) {
		t.Errorf("a line below another block was read as the class's:\n%s", got)
	}
}

// A draft of `profile discover` states little and suggests much: check names the
// suggestion lines, and has nothing left once they are switched on.
func TestProfileCheckDiscoveredDraft(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "discover", "testdata", "full-cluster.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	draft := string(data)
	got, status, err := runCheck(t, draft)
	if err != nil {
		t.Fatal(err)
	}
	if status != 2 {
		t.Errorf("exit status %d, want 2", status)
	}
	lines := strings.Split(draft, "\n")
	// Every suggestion settles something, so check names its line: all but the
	// policy's, and the environment fact, which a file may leave out.
	for i, line := range lines {
		body := strings.TrimLeft(line, " ")
		if !strings.HasPrefix(body, "#") || strings.HasPrefix(body, "##") ||
			strings.HasPrefix(body, "#policy:") || strings.HasPrefix(body, "#environment:") {
			continue
		}
		if !namesLine(got, i+1) {
			t.Errorf("line %d, %q, is named by no entry:\n%s", i+1, body, got)
		}
	}

	// Switch the lines on. A word goes to one class of a type, so the second
	// storage class keeps its suggestion, and a file takes one of the two
	// NetworkPolicy statements.
	storage := 0
	for i, line := range lines {
		body := strings.TrimLeft(line, " ")
		if !strings.HasPrefix(body, "#") || strings.HasPrefix(body, "##") || strings.HasPrefix(body, "#networkPolicies:") {
			continue
		}
		if strings.HasPrefix(body, "#serves: [fast") {
			if storage++; storage > 1 {
				continue
			}
		}
		lines[i] = strings.Replace(line, "#", "", 1)
	}
	got, status, err = runCheck(t, strings.Join(lines, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	// The draft's issuer signs with a certificate of its own, so nothing suggests
	// a public one.
	want := noOpenPoints + notInFile +
		"  no ClusterIssuer serves \"public\": a certificate that asks for \"public\" does not build.\n"
	if got != want || status != 0 {
		t.Errorf("exit status %d, printed:\n%s\nwant:\n%s", status, got, want)
	}
}

// Every "#" line an entry offers settles it: switched on alone, or with those
// that belong to it, the entry is gone and no open point is new. Checked for
// each example profile and each discovered draft.
func TestProfileCheckSwitchingOnSettles(t *testing.T) {
	var files []string
	for _, pattern := range []string{
		filepath.Join("..", "..", "..", "examples", "cluster-profiles", "*.yaml"),
		filepath.Join("..", "..", "discover", "testdata", "*.yaml"),
	} {
		found, err := filepath.Glob(pattern)
		if err != nil || len(found) == 0 {
			t.Fatalf("no files at %s: %v", pattern, err)
		}
		files = append(files, found...)
	}
	drafts := map[string]string{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := oam.ParseClusterProfile(data); err == nil {
			drafts[file] = string(data)
		}
	}
	// Several wildcards, as a cluster with many hosts gives, and a preferred one.
	full := drafts[filepath.Join("..", "..", "discover", "testdata", "full-cluster.yaml")]
	many := strings.Replace(full, "#hostnames: ['*.apps.example.com']",
		"#hostnames: ['*.apps.example.com', '*.b.example.com']\n      #preferred: '*.b.example.com'", 1)
	if many == full {
		t.Fatal("the draft suggests no hostnames any more")
	}
	drafts["several wildcards"] = many

	offered := 0
	for name, draft := range drafts {
		before := allPoints(t, draft)
		had := map[string]bool{}
		for _, p := range before {
			had[p.Subject+": "+p.Missing] = true
		}
		for _, p := range before {
			var numbers []int
			for _, fix := range p.Fixes {
				if fix.Line > 0 {
					numbers = append(numbers, fix.Line)
				}
			}
			var choices [][]int
			switch {
			case len(numbers) == 0:
			case p.AllFixes:
				choices = [][]int{numbers}
			default:
				for _, n := range numbers {
					choices = append(choices, []int{n})
				}
			}
			for _, choice := range choices {
				offered++
				lines := strings.Split(draft, "\n")
				for _, n := range choice {
					lines[n-1] = strings.Replace(lines[n-1], "#", "", 1)
				}
				for _, a := range allPoints(t, strings.Join(lines, "\n")) {
					switch {
					case a.Subject == p.Subject && a.Missing == p.Missing:
						t.Errorf("%s: %s: %s stays after lines %v", name, p.Subject, p.Missing, choice)
					case !a.NotOffered && !had[a.Subject+": "+a.Missing]:
						t.Errorf("%s: lines %v for %s: %s open %s: %s", name, choice, p.Subject, p.Missing, a.Subject, a.Missing)
					}
				}
			}
		}
	}
	if offered < 10 {
		t.Errorf("only %d offered choices were tried", offered)
	}
}

// allPoints are the entries of text, open and not offered.
func allPoints(t *testing.T, text string) []oam.ProfileOpenPoint {
	t.Helper()
	all, err := oam.OpenProfilePoints([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// namesLine says whether a sentence about "#" lines in text names line n.
func namesLine(text string, n int) bool {
	for _, sentence := range suggestionSentences.FindAllString(text, -1) {
		for _, number := range numbers.FindAllString(sentence, -1) {
			if number == strconv.Itoa(n) {
				return true
			}
		}
	}
	return false
}

var (
	suggestionSentences = regexp.MustCompile(`on (one of )?lines? [0-9]+(, [0-9]+)*( (or|and) [0-9]+)?`)
	numbers             = regexp.MustCompile(`[0-9]+`)
)

func TestProfileCheckYAML(t *testing.T) {
	got, status, err := runCheck(t, without(t, hosts+", ", "", vaultLine, ""), "-o", "yaml")
	if err != nil {
		t.Fatal(err)
	}
	if status != 2 {
		t.Errorf("exit status %d, want 2", status)
	}
	var points []oam.ProfileOpenPoint
	if err := yaml.Unmarshal([]byte(got), &points); err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 || points[0].NotOffered || !points[1].NotOffered {
		t.Fatalf("want one open point and one entry not offered:\n%s", got)
	}
	want := oam.ProfileFix{Path: "spec.classes[1]", YAML: "hostnames: ['*.apps.example.com']"}
	if len(points[0].Fixes) != 1 || points[0].Fixes[0] != want || points[0].Line != 10 {
		t.Errorf("the open point is %+v, want line 10 and the fix %+v", points[0], want)
	}

	got, status, err = runCheck(t, checkedProfile, "-o", "yaml")
	if err != nil || status != 0 || got != "[]\n" {
		t.Errorf("a complete file: status %d, error %v, printed %q", status, err, got)
	}
	if _, _, err := runCheck(t, checkedProfile, "-o", "json"); err == nil {
		t.Error("-o json is taken")
	}
}

// Run as the program runs it, open points end in status 2 with nothing on
// stderr, and a refused file is written with its line.
func TestProfileCheckAsRun(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"open.yaml":    without(t, ", "+hosts, ""),
		"refused.yaml": without(t, "serves: [fast, bulk, shared]", "serves: [fast, quick]"),
	})

	cmd := NewKurelCommand()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"profile", "check", filepath.Join(dir, "open.yaml")})
	err := execute(cmd)
	var status exitStatus
	if !errors.As(err, &status) || status != 2 || stderr.Len() > 0 {
		t.Errorf("open points: error %v, stderr %q", err, stderr.String())
	}

	got := printed(t, "profile", "check", filepath.Join(dir, "refused.yaml"))
	if !strings.HasPrefix(got, "Error: parsing profile file ") || !strings.HasSuffix(got, "(line 9)\n") {
		t.Errorf("a refused file: stderr %q", got)
	}
}

// A file the format refuses gives the error a build gives, with its line.
// A file name that reads as a line does not stand in for the refusal's line.
func TestProfileCheckRefusedFileNamedAsALine(t *testing.T) {
	data := []byte(without(t, "serves: [fast, bulk, shared]", "serves: [fast, quick]"))
	_, err := oam.ParseClusterProfile(data)
	if got := refusedProfile("line 7.yaml", data, err).Error(); !strings.Contains(got, "(line 9)") {
		t.Errorf("error %q does not say the line", got)
	}
}

// A value that reads as a line does not stand in for the refusal's line.
func TestProfileCheckRefusedValueNamedAsALine(t *testing.T) {
	_, _, err := runCheck(t, without(t, "serves: [fast, bulk, shared]", "serves: [fast, 'line 7']"))
	if err == nil || !strings.Contains(err.Error(), "(line 9)") {
		t.Errorf("error %v does not say the line", err)
	}
}

func TestProfileCheckRefused(t *testing.T) {
	tests := []struct {
		name string
		text []string
		want []string
	}{
		{
			name: "a refused value", text: []string{"serves: [fast, bulk, shared]", "serves: [fast, quick]"},
			want: []string{"parsing profile file", "quick", "(line 9)"},
		},
		{
			name: "an unknown field", text: []string{"  apis:", "  gitops: {}\n  apis:"},
			want: []string{"parsing profile file", "line 5", "gitops"},
		},
		{
			name: "no name", text: []string{"metadata: {name: checked}", "metadata: {}"},
			want: []string{"metadata.name is required", "(line 3)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, status, err := runCheck(t, without(t, tt.text...))
			if err == nil || status != 1 || got != "" {
				t.Fatalf("status %d, error %v, printed %q", status, err, got)
			}
			for _, part := range tt.want {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not say %q", err, part)
				}
			}
		})
	}
}
