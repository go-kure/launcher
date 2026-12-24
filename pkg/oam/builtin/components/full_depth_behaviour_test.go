package components_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/kure/pkg/stack"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// buildDocument checks a one-component document of the given kind against its
// schema and builds what the check returns, as a build of the document does.
func buildDocument(kind string, props map[string]any) (checkErr, buildErr error) {
	_, checkErr, buildErr = buildObjects(kind, props)
	return checkErr, buildErr
}

// buildObjects is buildDocument with the objects the build emits.
func buildObjects(kind string, props map[string]any) (objects []*client.Object, checkErr, buildErr error) {
	handler := registry.ComponentHandlers()[kind]
	transformer := oam.NewTransformer(map[string]oam.ComponentHandler{kind: handler}, nil)
	app, err := transformer.ValidateAuthoredProperties(&oam.Application{Spec: oam.ApplicationSpec{
		Components: []oam.Component{{Name: "web", Type: kind, Properties: props}},
	}})
	if err != nil {
		return nil, err, nil
	}
	config, err := handler.ToApplicationConfig(&app.Spec.Components[0], "data")
	if err != nil {
		return nil, nil, err
	}
	objects, err = config.Generate(stack.NewApplication("web", "data", config))
	return objects, nil, err
}

func depthIngress(rule map[string]any) map[string]any {
	return map[string]any{"rules": []any{rule}}
}

func depthPath(fields map[string]any) map[string]any {
	path := map[string]any{
		"path": "/", "pathType": "Prefix",
		"backend": map[string]any{"service": map[string]any{"name": "web", "port": map[string]any{"number": 80}}},
	}
	for key, value := range fields {
		path[key] = value
	}
	return depthIngress(map[string]any{"host": "example.com", "http": map[string]any{"paths": []any{path}}})
}

func depthWebhook(caBundle any) map[string]any {
	return map[string]any{"webhooks": []any{map[string]any{
		"name": "check.example.com", "sideEffects": "None", "admissionReviewVersions": []any{"v1"},
		"clientConfig": map[string]any{"url": "https://example.com/check", "caBundle": caBundle},
	}}}
}

func depthDeployment(maxSurge any) map[string]any {
	return map[string]any{
		"template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "web", "image": "example.com/app:1.0.0"}}}},
		"strategy": map[string]any{"rollingUpdate": map[string]any{"maxSurge": maxSurge}},
	}
}

// depthPodSecurity is a deployment whose pod security context sets one field.
func depthPodSecurity(field string, value any) map[string]any {
	props := depthDeployment(1)
	spec := props["template"].(map[string]any)["spec"].(map[string]any)
	spec["securityContext"] = map[string]any{field: value}
	return props
}

// TestFullDepth_Documents holds what the schema check does with a document below
// the levels the kinds declared before (go-kure/launcher#2069).
// The case "an invalid label key with a null value" records what changed: the
// schema check drops a null entry of a typed map, so parseLabelMap no longer
// sees its key, and a document it refused builds without the entry.
func TestFullDepth_Documents(t *testing.T) {
	date := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name  string
		kind  string
		props map[string]any
		check string // part of the schema check's refusal
		build string // part of the build's refusal
		hides string // a value no refusal writes
	}{
		{name: "a whole path", kind: "ingress", props: depthPath(nil)},
		{
			name: "a value outside a fixed set", kind: "ingress",
			props: depthPath(map[string]any{"pathType": "Regex"}),
			check: "rules[0].http.paths[0].pathType",
		},
		{
			name: "a wrong type", kind: "ingress",
			props: depthIngress(map[string]any{"host": 1.5}),
			check: "expected string",
		},
		{
			name: "a null list element", kind: "ingress",
			props: map[string]any{"rules": []any{nil}},
			check: "null is not a valid array element",
		},
		{name: "a null nested key", kind: "ingress", props: depthPath(map[string]any{"path": nil})},
		{
			name: "a map key that is not readable", kind: "storageclass",
			props: map[string]any{
				"provisioner": "example.com/disk",
				"parameters":  map[string]any{"https://user:hunter2@example.com": true},
			},
			check: "parameters.[a key that could not be read]",
			hides: "hunter2",
		},
		{
			name: "an invalid label key with a null value", kind: "persistentvolumeclaim",
			props: map[string]any{"size": "1Gi", "selector": map[string]any{"matchLabels": map[string]any{"tier": "db", "not a key": nil}}},
		},
		{
			name: "an unknown nested key", kind: "ingress",
			props: depthIngress(map[string]any{"hostname": "example.com"}),
			build: `unknown field "hostname"`,
		},
		{name: "a key in another letter case", kind: "ingress", props: depthIngress(map[string]any{"Host": "example.com"})},
		{
			name: "a Go struct", kind: "ingress",
			props: depthPath(map[string]any{"backend": &networkingv1.IngressBackend{
				Service: &networkingv1.IngressServiceBackend{Name: "web", Port: networkingv1.ServiceBackendPort{Number: 80}},
			}}),
		},
		{name: "bytes written as base64", kind: "mutatingwebhookconfiguration", props: depthWebhook("Y2E=")},
		{name: "bytes as Go bytes", kind: "mutatingwebhookconfiguration", props: depthWebhook([]byte("ca"))},
		{name: "bytes as a list of numbers", kind: "mutatingwebhookconfiguration", props: depthWebhook([]any{99, 97})},
		{name: "Go bytes as a list of integers", kind: "deployment", props: depthPodSecurity("supplementalGroups", []uint8{10, 20})},
		{
			name: "a Go map with integer keys", kind: "runtimeclass",
			props: map[string]any{"handler": "runc", "scheduling": map[string]any{"nodeSelector": map[int]string{1: "worker"}}},
		},
		{
			// Written as base64, as the decode writes bytes.
			name: "Go bytes under a derived string", kind: "ingress",
			props: depthIngress(map[string]any{"host": []byte("abc")}),
		},
		{
			name: "a Go map with uintptr keys", kind: "runtimeclass",
			props: map[string]any{"handler": "runc", "scheduling": map[string]any{"nodeSelector": map[uintptr]string{1: "worker"}}},
		},
		{
			name: "a string under an integer", kind: "deployment",
			props: depthPodSecurity("runAsUser", "hunter2"),
			check: "expected integer", hides: "hunter2",
		},
		{
			name: "an unquoted date under a fixed set", kind: "ingress",
			props: depthPath(map[string]any{"pathType": date}),
			check: "expected string",
		},
		{
			// A string property the kind declares itself takes no Go value.
			name: "Go bytes under a plain string property", kind: "ingress",
			props: map[string]any{"ingressClassName": []byte("nginx"), "rules": []any{map[string]any{"host": "example.com"}}},
			check: "expected string",
		},
		{name: "an int-or-string as a number", kind: "deployment", props: depthDeployment(1)},
		{name: "an int-or-string as a string", kind: "deployment", props: depthDeployment("25%")},
		{name: "an int-or-string as Go", kind: "deployment", props: depthDeployment(intstr.FromInt32(1))},
		{
			name: "a quantity as a number", kind: "resourcequota",
			props: map[string]any{"hard": map[string]any{"cpu": 2}},
		},
		{
			name: "an unquoted date under a nested string", kind: "clusterrole",
			props: map[string]any{"aggregationRule": map[string]any{"clusterRoleSelectors": []any{map[string]any{"matchLabels": map[string]any{"since": date}}}}},
		},
		{
			name: "an unquoted date as a nested list item", kind: "ingress",
			props: map[string]any{"rules": []any{map[string]any{"host": "example.com"}}, "tls": []any{map[string]any{"hosts": []any{date}}}},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			checkErr, buildErr := buildDocument(c.kind, c.props)
			for _, got := range []struct {
				step string
				err  error
				want string
			}{{"schema check", checkErr, c.check}, {"build", buildErr, c.build}} {
				switch {
				case got.want == "" && got.err != nil:
					t.Errorf("%s: %v", got.step, got.err)
				case got.want != "" && (got.err == nil || !strings.Contains(got.err.Error(), got.want)):
					t.Errorf("%s: error = %v, want one holding %q", got.step, got.err, got.want)
				}
				if c.hides != "" && got.err != nil && strings.Contains(got.err.Error(), c.hides) {
					t.Errorf("%s: error writes the value: %v", got.step, got.err)
				}
			}
		})
	}
}

// The operator of a field selector describes the two it takes, not those of the
// label expression whose Go type it shares.
func TestFullDepth_FieldSelectorOperatorText(t *testing.T) {
	schema := registry.ComponentHandlers()["persistentvolume"].(oam.PropertySchemaProvider).PropertySchema()
	term := schema["nodeAffinity"].Properties["required"].Properties["nodeSelectorTerms"].Items
	got := term.Properties["matchFields"].Items.Properties["operator"].Description
	if strings.Contains(got, "Exists") || !strings.Contains(got, "In or NotIn") {
		t.Errorf("matchFields operator description = %q", got)
	}
}

// TestFullDepth_LimitsUnchanged holds the limited properties of the kinds the
// depth step touches to the list they had: no derived node carries a limit
// (go-kure/launcher#2069).
func TestFullDepth_LimitsUnchanged(t *testing.T) {
	handlers := registry.ComponentHandlers()
	var got []string
	var walk func(path string, schema map[string]oam.PropertySchema)
	walk = func(path string, schema map[string]oam.PropertySchema) {
		for name, prop := range schema {
			here := path + name
			if len(prop.BoundedBy) > 0 {
				got = append(got, here)
			}
			walk(here+".", prop.Properties)
			if prop.Items != nil {
				walk(here+"[].", prop.Items.Properties)
			}
		}
	}
	for kind, types := range enumKindTypes(t) {
		if fullDepthOwnShape[kind] || !strings.HasPrefix(types[0].PkgPath(), "k8s.io/") {
			continue
		}
		walk(kind+": ", handlers[kind].(oam.PropertySchemaProvider).PropertySchema())
	}
	slices.Sort(got)
	want := []string{
		"cronjob: jobTemplate",
		"daemonset: template",
		"deployment: replicas", "deployment: template",
		"horizontalpodautoscaler: maxReplicas",
		"job: template",
		"persistentvolume: capacity", "persistentvolume: hostPath", "persistentvolume: local",
		"persistentvolumeclaim: size",
		"pod: containers", "pod: hostIPC", "pod: hostNetwork", "pod: hostPID", "pod: initContainers", "pod: resources", "pod: securityContext", "pod: volumes",
		"podtemplate: template",
		"replicaset: replicas", "replicaset: template",
		"replicationcontroller: replicas", "replicationcontroller: template",
		"statefulset: replicas", "statefulset: template", "statefulset: volumeClaimTemplates",
	}
	if !slices.Equal(got, want) {
		t.Errorf("limited properties = %q, want %q", got, want)
	}
}
