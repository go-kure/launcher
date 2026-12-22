package components_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// A policy that forbids explicit secrets refuses an httpGet header that names a
// credential (Authorization, Proxy-Authorization, in any case) in a probe or a
// lifecycle hook, without quoting its value (go-kure/launcher#1860): the
// kubelet sends it from the pod spec, which holds it in the clear.

// phHeader is an httpGet handler on port 8080 that sends one header named name
// with the sentinel value.
func phHeader(name string) map[string]any {
	return map[string]any{"httpGet": map[string]any{
		"port":        8080,
		"httpHeaders": []any{map[string]any{"name": name, "value": "Bearer " + esSentinel}},
	}}
}

// phContainer is a container named app with one image, with extra merged in.
func phContainer(extra map[string]any) map[string]any {
	c := map[string]any{"name": "app", "image": "registry.example/team/app:1.2.3"}
	for k, v := range extra {
		c[k] = v
	}
	return c
}

// phApply runs a component's ToApplicationConfig and then ApplyPolicy under p.
func phApply(t *testing.T, h oam.ComponentHandler, typ string, props map[string]any, p oam.EnvironmentPolicy) error {
	t.Helper()
	cfg, err := h.ToApplicationConfig(&oam.Component{Name: "web", Type: typ, Properties: props}, "demo")
	if err != nil {
		t.Fatalf("ToApplicationConfig: %v", err)
	}
	e, ok := cfg.(oam.Enforceable)
	if !ok {
		t.Fatalf("%T does not apply a policy", cfg)
	}
	return e.ApplyPolicy(p)
}

// phWantRefused fails unless err is an explicit-secret refusal whose text
// carries every fragment and not the header's value.
func phWantRefused(t *testing.T, err error, fragments ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("the policy passed, want an explicit-secret refusal")
	}
	var v *oam.PolicyRefusal
	if !errors.As(err, &v) || v.Class != oam.RefusalExplicitSecret {
		t.Fatalf("error %v (%T), want a refusal of class %s", err, err, oam.RefusalExplicitSecret)
	}
	for _, f := range fragments {
		if !strings.Contains(err.Error(), f) {
			t.Errorf("error %q lacks %q", err, f)
		}
	}
	if strings.Contains(err.Error(), esSentinel) {
		t.Errorf("the refusal carries the value: %v", err)
	}
}

// phAllowing is the forbidding policy's counterpart that allows explicit secrets.
func phAllowing() esPolicy { return esPolicy{stubPolicy: &stubPolicy{}, allow: true} }

// phCase is one component that writes a credential header, refused under the
// forbidding policy and passed under the allowing one, a policy that does not
// answer the question and no change of name.
type phCase struct {
	name      string
	apply     func(t *testing.T, header string, p oam.EnvironmentPolicy) error
	fragments []string
}

// phDeploymentProps is the deployment kind with one container whose field is
// set to value.
func phDeploymentProps(field string, value any) map[string]any {
	return map[string]any{"selector": map[string]any{"matchLabels": map[string]any{"app": "web"}}, "template": map[string]any{
		"metadata": map[string]any{"labels": map[string]any{"app": "web"}},
		"spec":     map[string]any{"containers": []any{phContainer(map[string]any{field: value})}},
	}}
}

var phCases = []phCase{
	{
		name: "deployment readinessProbe",
		apply: func(t *testing.T, header string, p oam.EnvironmentPolicy) error {
			return phApply(t, &components.DeploymentHandler{}, "deployment", phDeploymentProps("readinessProbe", phHeader(header)), p)
		},
		fragments: []string{`template.spec.containers[0] "app"`, "readinessProbe.httpGet.httpHeaders[0]"},
	},
	{
		name: "deployment lifecycle preStop",
		apply: func(t *testing.T, header string, p oam.EnvironmentPolicy) error {
			return phApply(t, &components.DeploymentHandler{}, "deployment",
				phDeploymentProps("lifecycle", map[string]any{"preStop": phHeader(header)}), p)
		},
		fragments: []string{`template.spec.containers[0] "app"`, "lifecycle.preStop.httpGet.httpHeaders[0]"},
	},
	{
		name: "webservice lifecycle preStop",
		apply: func(t *testing.T, header string, p oam.EnvironmentPolicy) error {
			return phApply(t, webserviceViaRule{}, "webservice", map[string]any{
				"image": "registry.example/team/app:1.2.3", "port": 8080,
				"lifecycle": map[string]any{"preStop": phHeader(header)},
			}, p)
		},
		fragments: []string{"lifecycle.preStop.httpGet.httpHeaders[0]"},
	},
	{
		name: "webservice sidecar liveness probe",
		apply: func(t *testing.T, header string, p oam.EnvironmentPolicy) error {
			return phApply(t, webserviceViaRule{}, "webservice", map[string]any{
				"image": "registry.example/team/app:1.2.3", "port": 8080,
				"sidecars": []any{map[string]any{
					"name": "proxy", "image": "registry.example/team/proxy:1.0.0",
					"probes": map[string]any{"liveness": phHeader(header)},
				}},
			}, p)
		},
		fragments: []string{`sidecars[0] "proxy"`, "probes.liveness.httpGet.httpHeaders[0]"},
	},
	{
		name: "vm-single readinessProbe",
		apply: func(t *testing.T, header string, p oam.EnvironmentPolicy) error {
			return phApply(t, &components.VMSingleHandler{}, "vm-single", map[string]any{"readinessProbe": phHeader(header)}, p)
		},
		fragments: []string{"readinessProbe: httpGet.httpHeaders[0]"},
	},
	{
		name: "vm-single container startupProbe",
		apply: func(t *testing.T, header string, p oam.EnvironmentPolicy) error {
			return phApply(t, &components.VMSingleHandler{}, "vm-single", map[string]any{
				"containers": []any{phContainer(map[string]any{"startupProbe": phHeader(header)})},
			}, p)
		},
		fragments: []string{"containers[0]", "startupProbe.httpGet.httpHeaders[0]"},
	},
	{
		name: "passthrough Pod",
		apply: func(t *testing.T, header string, p oam.EnvironmentPolicy) error {
			_, err := ptTransform(ptObject(t, phPodDoc(header)), p)
			return err
		},
		fragments: []string{`passthrough: object Pod "`, `web": spec.containers[0] "app"`, "livenessProbe.httpGet.httpHeaders[0]"},
	},
	{
		name: "manifests Pod",
		apply: func(t *testing.T, header string, p oam.EnvironmentPolicy) error {
			_, err := mfTransform("manifests", mfInline(phPodDoc(header)), p)
			return err
		},
		fragments: []string{`manifest source: object Pod "`, `web": spec.containers[0] "app"`, "livenessProbe.httpGet.httpHeaders[0]"},
	},
}

// phPodDoc is a Pod whose container's liveness probe sends the header.
func phPodDoc(header string) string {
	return "apiVersion: v1\nkind: Pod\nmetadata:\n  name: web\nspec:\n  containers:\n  - name: app\n" +
		"    image: registry.example/team/app:1.2.3\n    livenessProbe:\n      httpGet:\n        port: 8080\n" +
		"        httpHeaders:\n        - name: " + header + "\n          value: Bearer " + esSentinel + "\n"
}

// TestProbeHeaderCredential_Refused: each component refuses the header under the
// forbidding policy, whatever its case, and names where it sits.
func TestProbeHeaderCredential_Refused(t *testing.T) {
	for _, c := range phCases {
		for _, header := range []string{"Authorization", "authorization", "PROXY-AUTHORIZATION"} {
			t.Run(c.name+"/"+header, func(t *testing.T) {
				phWantRefused(t, c.apply(t, header, esForbidding()), append([]string{header}, c.fragments...)...)
			})
		}
	}
}

// TestProbeHeaderCredential_ChartRenderNotHeld: a chart that renders the header
// builds under the forbidding policy, as a Secret it renders does: the content
// comes from the chart, not from the document.
func TestProbeHeaderCredential_ChartRenderNotHeld(t *testing.T) {
	pod := htPlainPod + "    readinessProbe:\n      httpGet:\n        port: 8080\n        httpHeaders:\n" +
		"        - name: Authorization\n          value: Bearer " + esSentinel + "\n"
	srvURL := startMinimalHelmChartServer(t, "testchart", "0.1.0", map[string]string{"deployment.yaml": htPolicyDeployment(pod)})
	policy := esPolicy{stubPolicy: &stubPolicy{allowedRegistries: []string{htServerHost(t, srvURL), "registry.example"}}}
	if _, err := htTransform(srvURL, policy); err != nil {
		t.Errorf("a chart's rendered probe header was refused: %v", err)
	}
}

// TestProbeHeaderCredential_Allowed: the same documents pass a policy that
// allows explicit secrets or does not answer, and a header of another name
// passes the forbidding policy.
func TestProbeHeaderCredential_Allowed(t *testing.T) {
	for _, c := range phCases {
		t.Run(c.name+"/allowed", func(t *testing.T) {
			if err := c.apply(t, "Authorization", phAllowing()); err != nil {
				t.Errorf("refused under a policy that allows explicit secrets: %v", err)
			}
		})
		t.Run(c.name+"/no answer", func(t *testing.T) {
			if err := c.apply(t, "Authorization", &stubPolicy{}); err != nil {
				t.Errorf("refused under a policy without the optional interface: %v", err)
			}
		})
		t.Run(c.name+"/another header", func(t *testing.T) {
			if err := c.apply(t, "X-Request-Source", esForbidding()); err != nil {
				t.Errorf("a header of another name was refused: %v", err)
			}
		})
	}
}
