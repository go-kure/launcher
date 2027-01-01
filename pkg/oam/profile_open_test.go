package oam_test

import (
	"reflect"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// profileFields says for each field of a Cluster Profile what OpenProfilePoints
// makes of its absence: an "open" point, an entry "not offered", both, or
// "none" and why. A new field is not listed, which fails the test below until
// somebody has decided.
var profileFields = map[string]string{
	"kubernetesVersion": "none: nothing changes without it",
	"featureGates":      "none: every gate follows kubernetesVersion",
	"apis":              "open: NetworkPolicies not stated. None for the other APIs, which the file cannot know",
	"classes":           "open and not offered, per class below",
	"metrics":           "not offered",
	"networkPolicies":   "open: NetworkPolicies not stated",
	"facts":             "not offered, per fact below",
	"policy":            "none: absent allows nothing, which is the safe statement",

	"classes.name":                 "none: required",
	"classes.type":                 "none: required",
	"classes.serves":               "open: no class of the type serves a word. Not offered: a word no class serves",
	"classes.default":              "open: none of the classes has it",
	"classes.namespace":            "none: required on a Gateway",
	"classes.tls":                  "none: required on a Gateway",
	"classes.hostnames":            "open: no wildcard",
	"classes.preferred":            "open: several wildcards",
	"classes.certificateHostnames": "none: no host is then held to have a certificate",
	"classes.trafficFrom":          "open",
	"classes.zones":                "none: an issuer without zones signs any name",
	"classes.keyPattern":           "none: a package then writes keys as they are",
	"classes.auth":                 "none: a cluster may have no sign-in",
	"classes.controller":           "none: another controller has no value to write",
	"classes.driver":               "none: without it the default snapshot class stands",
	"classes.copyStorageClass":     "none: a copy then takes the claim's class",

	"facts.clusterName": "not offered",
	"facts.environment": "none: leaving it out says the cluster serves several stages",
	"facts.region":      "not offered",
	"facts.baseDomain":  "not offered",
	"facts.provider":    "not offered",
	"facts.custom":      "none: only a package names them",
}

func TestOpenProfilePoints_EveryFieldIsDecided(t *testing.T) {
	seen := map[string]bool{}
	for prefix, typ := range map[string]reflect.Type{
		"":         reflect.TypeFor[oam.ClusterProfileSpec](),
		"classes.": reflect.TypeFor[oam.ClusterClass](),
		"facts.":   reflect.TypeFor[oam.ClusterFacts](),
	} {
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("yaml"), ",")
			seen[prefix+name] = true
			if _, ok := profileFields[prefix+name]; !ok {
				t.Errorf("%s: say in profileFields what OpenProfilePoints makes of its absence", prefix+name)
			}
		}
	}
	for name := range profileFields {
		if !seen[name] {
			t.Errorf("%s is listed and is no field", name)
		}
	}
}

// openHead starts a profile that states NetworkPolicies, metrics and facts, so
// that a case sees the points of its classes.
const openHead = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata: {name: checked}
spec:
  apis: [networking.k8s.io/v1/NetworkPolicy]
  metrics: {trafficFrom: [{namespace: monitoring}]}
  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}
`

// "(example)" above a suggested "#facts:" line counts for the facts below it.
func TestOpenProfilePoints_ExampleAboveTheFactsBlock(t *testing.T) {
	text := strings.Replace(openHead, "  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
		"  ## The facts of a cluster (example).\n  #facts:\n    #clusterName: c1\n    #region: r1\n", 1)
	points, err := oam.OpenProfilePoints([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	facts := 0
	for _, p := range points {
		for _, fix := range p.Fixes {
			if fix.Path != "spec.facts" {
				continue
			}
			facts++
			if !fix.Example {
				t.Errorf("fix %q is not marked an example", fix.YAML)
			}
		}
	}
	if facts != 2 {
		t.Errorf("%d fact fixes, want 2", facts)
	}
}

// Each case is a file the advice once got wrong. want are the advice and effect
// texts that must appear, never those that must not.
func TestOpenProfilePoints_Advice(t *testing.T) {
	const (
		ingress = "type: networking.k8s.io/v1/IngressClass, trafficFrom: [{namespace: traefik}]"
		hosts   = "hostnames: ['*.apps.example.com']"
	)
	class := func(name, rest string) string {
		return "    - name: " + name + "\n      type: networking.k8s.io/v1/IngressClass\n      default: true\n" +
			"      serves: [public, internal]\n      trafficFrom: [{namespace: traefik}]\n" + rest
	}
	tests := []struct {
		name, text  string
		want, never []string
	}{
		{
			name: "a class that can be made the default is told what it lacks",
			text: openHead + "  classes:\n    - {name: a, " + ingress + ", serves: [public], " + hosts + "}\n" +
				"    - {name: b, type: networking.k8s.io/v1/IngressClass}\n",
			want: []string{"IngressClass b: no wildcard in hostnames", "IngressClass b: no trafficFrom"},
		},
		{
			name: "a Gateway whose word the default type takes gives no host name",
			text: openHead + "  classes:\n    - {name: web, " + ingress + ", default: true, serves: [public, internal], " + hosts + "}\n" +
				"    - {name: gw, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateways, tls: gateway, serves: [public]}\n",
			want:  []string{"Gateway gw: no trafficFrom"},
			never: []string{"Gateway gw: no wildcard"},
		},
		{
			name: "a default issuer suggested as internal is told about public",
			text: openHead + "  classes:\n    - name: ca\n      type: cert-manager.io/v1/ClusterIssuer\n      default: true\n      #serves: [internal]\n",
			want: []string{`Remove the "#" on line 12 and keep the words that are true, with "public" added if the issuer gives public certificates.`},
		},
		{
			name: "an empty list is set, not added",
			text: openHead + "  classes:\n" + class("web", "      hostnames: []\n"),
			want: []string{"Set in the class, with your own domain"},
		},
		{
			name:  "a preferred name that the file does not have is not offered",
			text:  openHead + "  classes:\n" + class("web", "      hostnames: ['*.a.example.com', '*.b.example.com']\n      #preferred: '*.old.example.com'\n"),
			want:  []string{"Set in the class the one that packages get"},
			never: []string{`Remove the "#"`},
		},
		{
			name: "default false is not the suggestion of a default",
			text: openHead + "  classes:\n    - name: vault\n      type: external-secrets.io/v1/ClusterSecretStore\n      #default: false\n",
			want: []string{"Set in the class:\n  default: true"},
		},
		{
			name:  "a suggested word that another class has is not offered",
			text:  openHead + "  classes:\n    - {name: a, " + ingress + ", serves: [public], " + hosts + "}\n" + "    - name: b\n      " + strings.ReplaceAll(ingress, ", ", "\n      ") + "\n      " + hosts + "\n      #serves: [public, internal]\n",
			never: []string{"on line 14"},
		},
		{
			name: "the Cilium source names the API it needs",
			text: openHead + "  classes:\n    - {name: web, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public], " + hosts + "}\n",
			want: []string{"ciliumEntity: ingress, and cilium.io/v2/CiliumNetworkPolicy under apis"},
		},
		{
			name: "a list at the column of apis does not lend it a line",
			text: strings.Replace(openHead, "  apis: [networking.k8s.io/v1/NetworkPolicy]\n", "  apis:\n  - cert-manager.io\n  classes:\n"+
				"  - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true}\n  #- networking.k8s.io/v1/NetworkPolicy\n", 1),
			want:  []string{"Add to apis, if the cluster enforces NetworkPolicies"},
			never: []string{"on line 9"},
		},
		{
			name: "an empty suggested statement settles nothing",
			text: strings.Replace(openHead, "  apis: [networking.k8s.io/v1/NetworkPolicy]\n", "  #networkPolicies: ''\n  classes:\n"+
				"    - {name: vault, type: external-secrets.io/v1/ClusterSecretStore, default: true}\n", 1),
			want:  []string{"networkPolicies: unenforced"},
			never: []string{"Remove the", "on line"},
		},
		{
			name: "an empty suggested list settles nothing",
			text: openHead + "  classes:\n    - name: web\n      type: networking.k8s.io/v1/IngressClass\n      default: true\n" +
				"      serves: [public, internal]\n      " + hosts + "\n      #trafficFrom: []\n",
			want:  []string{"Set in the class, with the namespace and labels"},
			never: []string{"Remove the"},
		},
		{
			name: "a suggested word that no point names makes no class selectable",
			text: openHead + "  classes:\n    - {name: web, " + ingress + ", default: true, serves: [public, internal], " + hosts + "}\n" +
				"    - {name: gw, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateways, tls: gateway, serves: [public]}\n" +
				"    - name: spare\n      type: gateway.networking.k8s.io/v1/Gateway\n      namespace: gateways\n      tls: gateway\n      #serves: [internal]\n",
			never: []string{"Gateway spare"},
		},
		{
			name: "a nested suggested fact is not the well-known one",
			text: strings.Replace(openHead, "  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
				"  #facts:\n    #custom:\n      #region: west\n", 1),
			never: []string{"Remove the"},
		},
		{
			name: "a refused suggested fact takes only its own line with it",
			text: strings.Replace(openHead, "  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
				"  #facts:\n    #clusterName: c1\n    #region: ''\n    #baseDomain: example.com\n    #provider: p1\n", 1),
			want: []string{`Remove the "#" on lines 7, 8, 10 and 11 where they are right.`},
		},
		{
			name: "a facts line that cannot be switched on gives no advice",
			text: strings.Replace(openHead, "  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
				"  #facts: none\n    #clusterName: c1\n    #region: r1\n", 1),
			want:  []string{"no fact clusterName, region, baseDomain, provider"},
			never: []string{"Remove the"},
		},
		{
			name: "a stray facts line leaves the suggestion of a stated block",
			text: strings.Replace(openHead, "  facts: {clusterName: c1, region: r1, baseDomain: example.com, provider: p1}\n",
				"  facts:\n    clusterName: c1\n    #region: eu-west\n  #facts:\n", 1),
			want: []string{`Remove the "#" on line 9 if it is right.`},
		},
		{
			name: "a Gateway that serves no word gives no host name beside a default that serves both",
			text: openHead + "  classes:\n    - {name: web, " + ingress + ", default: true, serves: [public, internal], " + hosts + "}\n" +
				"    - {name: gw, type: gateway.networking.k8s.io/v1/Gateway, namespace: gateways, tls: gateway}\n",
			want:  []string{"Gateway gw: serves no word", "Gateway gw: no trafficFrom"},
			never: []string{"Gateway gw: no wildcard"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			points, err := oam.OpenProfilePoints([]byte(tc.text))
			if err != nil {
				t.Fatal(err)
			}
			var all strings.Builder
			for _, p := range points {
				all.WriteString(p.Subject + ": " + p.Missing + ": " + p.Effect + "\n" + p.Advice + "\n")
			}
			for _, want := range tc.want {
				if !strings.Contains(all.String(), want) {
					t.Errorf("missing %q in:\n%s", want, all.String())
				}
			}
			for _, never := range tc.never {
				if strings.Contains(all.String(), never) {
					t.Errorf("unwanted %q in:\n%s", never, all.String())
				}
			}
		})
	}
}

// A build refuses a mapping that merges itself; asking for a line of it ends.
func TestProfileFieldLineOfAMappingThatMergesItself(t *testing.T) {
	// A walk that does not end overflows at once.
	defer debug.SetMaxStack(debug.SetMaxStack(8 << 20))
	if got := oam.ProfileFieldLine([]byte("spec: &s\n  <<: *s\n"), "spec.classes"); got != 1 {
		t.Errorf("line %d, want 1", got)
	}
}

// A class written through a merge key keeps its own line.
func TestProfileFieldLineFollowsAMergeKey(t *testing.T) {
	text := []byte("base: &base\n  classes:\n    - {name: a}\nspec:\n  <<: *base\n")
	if got := oam.ProfileFieldLine(text, "spec.classes[0].name"); got != 3 {
		t.Errorf("line %d, want 3", got)
	}
}
