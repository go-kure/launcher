package kurel

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-kure/launcher/pkg/oam"
)

// hostSwitches are the five switches of spec.policy, each with a component that
// needs it and nothing else.
var hostSwitches = []struct {
	field     string
	class     oam.RefusalClass
	component string
}{
	{"allowHostNetwork", oam.RefusalHostNamespace, buildWeb("api", "        hostNetwork: true\n")},
	{"allowPrivileged", oam.RefusalPrivileged, buildWeb("api", "        securityContext: {privileged: true}\n")},
	{"allowHostPID", oam.RefusalHostNamespace, buildWeb("api", "        hostPID: true\n")},
	{"allowHostIPC", oam.RefusalHostNamespace, buildWeb("api", "        hostIPC: true\n")},
	{"allowHostPathVolumes", oam.RefusalHostPath, buildWeb("api", "        volumes: [{name: logs, type: hostPath, path: /var/log, mountPath: /logs}]\n")},
	// A volume a trait adds, held by the pod check when the application generates.
	{"allowHostPathVolumes", oam.RefusalHostPath, buildWeb("traited", "      traits:\n        - type: volume@v1\n          properties: {name: logs, type: hostPath, path: /var/log, mountPath: /logs}\n")},
	// An object written as it is, held by the check of passthrough and manifests.
	{"allowHostNetwork", oam.RefusalHostNamespace, buildPkgManifests("raw", "apiVersion: apps/v1\nkind: DaemonSet\nmetadata: {name: agent}\nspec:\n  selector: {matchLabels: {app: agent}}\n  template:\n    metadata: {labels: {app: agent}}\n    spec:\n      hostNetwork: true\n      containers: [{name: agent, image: \"ghcr.io/example/agent:v1.0.0\"}]")},
}

// A handler that is not a built-in can refuse with the host namespace class and
// no method, or one no switch stands for: no field is named then.
func TestNameProfileField_UnknownMethod(t *testing.T) {
	for _, accessor := range []string{"", "AllowSomethingElse"} {
		err := oam.NewPolicyRefusal(oam.RefusalHostNamespace, "not allowed")
		var refusal *oam.PolicyRefusal
		if !errors.As(err, &refusal) {
			t.Fatalf("no PolicyRefusal in %v", err)
		}
		refusal.Accessor = accessor
		if got := nameProfileField(err).Error(); got != "not allowed" {
			t.Errorf("accessor %q: %q, want the refusal as it is", accessor, got)
		}
	}
}

func policyProfile(t *testing.T, policy string) ProfileSource {
	t.Helper()
	p, err := oam.ParseClusterProfile([]byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata: {name: nodes}\nspec:\n" + policy))
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	return ProfileSource{Name: "cluster.yaml", Profile: p}
}

// A component that needs host access builds under a platform file that allows
// that access, and is refused under one that does not.
func TestBuild_ProfilePolicyAllowsHostAccess(t *testing.T) {
	for _, tc := range hostSwitches {
		t.Run(tc.field+" "+strings.Fields(tc.component)[2], func(t *testing.T) {
			var others strings.Builder
			others.WriteString("  policy:\n")
			written := map[string]bool{tc.field: true}
			for _, s := range hostSwitches {
				if !written[s.field] {
					written[s.field] = true
					others.WriteString("    " + s.field + ": true\n")
				}
			}
			in := buildInput(t, buildPkgHead+"  components:\n"+tc.component)
			want := "(a platform file allows it with spec.policy." + tc.field + ": true)"
			for name, profile := range map[string]ProfileSource{
				"no platform file":  {},
				"the other four on": policyProfile(t, others.String()),
			} {
				in.Profile = profile
				_, err := Build(context.Background(), in)
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("%s: err = %v, want one holding %q", name, err, want)
				}
				var violation *oam.ViolationError
				if !errors.As(err, &violation) || violation.Class != tc.class {
					t.Errorf("%s: violation = %+v, want one of class %q", name, violation, tc.class)
				}
			}
			in.Profile = policyProfile(t, "  policy:\n    "+tc.field+": true\n")
			mustBuild(t, in)
		})
	}
}

// Only the platform file of the build allows the access: the profile that a
// package ships for its own example does not reach a build without it.
func TestBuild_ExampleProfileAllowsNothing(t *testing.T) {
	doc := buildPkgHead + "  examples:\n    nodes:\n      profile: nodes.yaml\n  components:\n" +
		buildWeb("api", "        hostNetwork: true\n")
	pkg, err := Load(context.Background(), fstest.MapFS{
		"package.yaml": {Data: []byte(doc)},
		"nodes.yaml":   {Data: []byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata: {name: nodes}\nspec:\n  policy: {allowHostNetwork: true}\n")},
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, err := Build(context.Background(), BuildInput{Package: pkg, Name: "shop", Namespace: "prod"}); err == nil {
		t.Fatal("built, want a refusal")
	}
}
