package components_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
)

// workloadSchemas are the schemas that hold the workload fragments: the three
// component types and the three traits that carry one entry of a component's.
func workloadSchemas() (components, traits map[string]map[string]oam.PropertySchema) {
	components, traits = map[string]map[string]oam.PropertySchema{}, map[string]map[string]oam.PropertySchema{}
	for _, name := range []string{"webservice", "worker", "role-deployment"} {
		var source any = registry.ComponentHandlers()[name]
		if rule, ok := registry.ComponentLoweringRules()[name]; ok {
			source = rule
		}
		components[name] = source.(schemaSource).PropertySchema()
	}
	for _, name := range []string{"volume", "sidecar", "init-container"} {
		var source any = registry.TraitHandlers()[name]
		if rule, ok := registry.TraitLoweringRules()[name]; ok {
			source = rule
		}
		traits[name] = source.(schemaSource).PropertySchema()
	}
	return components, traits
}

// requireFields holds node to the fields want, a name ending in "*" being a
// required one, each with a type and a description.
func requireFields(t *testing.T, path string, fields map[string]oam.PropertySchema, want ...string) {
	t.Helper()
	var got []string
	for name, field := range fields {
		if field.Type == "" && len(field.Types) == 0 {
			t.Errorf("%s.%s: no type", path, name)
		}
		if field.Description == "" {
			t.Errorf("%s.%s: no description", path, name)
		}
		if field.Required {
			name += "*"
		}
		got = append(got, name)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s: published %v, want %v", path, got, want)
	}
}

// requireHandlers holds a probe or a hook to the handlers and keys its parser
// takes, and each handler to its own.
func requireHandlers(t *testing.T, path string, node oam.PropertySchema, handlers []string, others ...string) {
	t.Helper()
	requireFields(t, path, node.Properties, slices.Concat(handlers, others)...)
	if len(node.Exclusive) != 1 || !slices.Equal(node.Exclusive[0].Keys, handlers) || node.Exclusive[0].Required {
		t.Errorf("%s: exclusive %v, want at most one of %v", path, node.Exclusive, handlers)
	}
	keys := map[string][]string{
		"httpGet":   {"port*", "path", "host", "scheme", "httpHeaders"},
		"tcpSocket": {"port*", "host"},
		"exec":      {"command*"},
		"grpc":      {"port*", "service"},
		"sleep":     {"seconds*"},
	}
	for _, name := range handlers {
		requireFields(t, path+"."+name, node.Properties[name].Properties, keys[name]...)
	}
	headers := node.Properties["httpGet"].Properties["httpHeaders"].Items
	if headers == nil {
		t.Errorf("%s.httpGet.httpHeaders: no items", path)
		return
	}
	requireFields(t, path+".httpGet.httpHeaders[]", headers.Properties, "name*", "value")
	if set := node.Properties["httpGet"].Properties["scheme"].Enum; set != nil {
		t.Errorf("%s.httpGet.scheme: fixed set %v, but the parser takes any letter case", path, set)
	}
}

// TestWorkloadSchemas_PublishWhatTheParserTakes holds every probe, lifecycle
// hook and volume of the workload types and of the traits that carry one to the
// keys the parsers take (go-kure/launcher#2069).
func TestWorkloadSchemas_PublishWhatTheParserTakes(t *testing.T) {
	components, traits := workloadSchemas()

	containers := map[string]map[string]oam.PropertySchema{
		"trait sidecar":        traits["sidecar"],
		"trait init-container": traits["init-container"],
	}
	volumes := map[string]map[string]oam.PropertySchema{}
	for name, schema := range components {
		containers[name] = schema
		containers[name+" sidecars[]"] = schema["sidecars"].Items.Properties
		containers[name+" initContainers[]"] = schema["initContainers"].Items.Properties
		volumes[name+" volumes[]"] = schema["volumes"].Items.Properties
	}
	volumes["trait volume"] = traits["volume"]

	numbers := []string{"initialDelaySeconds", "periodSeconds", "timeoutSeconds", "successThreshold", "failureThreshold"}
	for _, name := range slices.Sorted(maps.Keys(containers)) {
		probes, hooks := containers[name]["probes"].Properties, containers[name]["lifecycle"].Properties
		requireFields(t, name+".probes", probes, "readiness", "liveness", "startup")
		requireFields(t, name+".lifecycle", hooks, "postStart", "preStop")
		for _, probe := range []string{"readiness", "liveness", "startup"} {
			others := slices.Clone(numbers)
			if probe != "readiness" {
				others = append(others, "terminationGracePeriodSeconds")
			}
			requireHandlers(t, name+".probes."+probe, probes[probe], []string{"httpGet", "tcpSocket", "exec", "grpc"}, others...)
		}
		for _, hook := range []string{"postStart", "preStop"} {
			requireHandlers(t, name+".lifecycle."+hook, hooks[hook], []string{"httpGet", "exec", "sleep"})
		}
	}

	// The sources and the fields below them that parseNestedVolume or the API
	// requires.
	required := map[string][]string{
		"configMap": {"name"}, "secret": {"secretName"}, "csi": {"driver"},
		"configMap.items[]": {"key", "path"}, "secret.items[]": {"key", "path"},
		"downwardAPI.items[]": {"path"}, "projected.sources[].configMap": {"name"},
		"projected.sources[].secret": {"name"}, "ephemeral.volumeClaimTemplate": {"spec"},
	}
	for _, name := range slices.Sorted(maps.Keys(volumes)) {
		entry := volumes[name]
		keys := []string{"path", "sizeLimit", "configMapName", "secretName", "accessModes", "claimName"}
		// role-deployment generates no claim, so it publishes none of the keys
		// of one it would generate.
		generating := []string{"size", "storageClass", "claimObjectName"}
		if strings.HasPrefix(name, "role-deployment") {
			for _, key := range generating {
				if _, declared := entry[key]; declared {
					t.Errorf("%s.%s: published, but the type refuses it", name, key)
				}
			}
		} else {
			keys = append(keys, generating...)
		}
		for _, key := range keys {
			if field := entry[key]; field.Type == "" || field.Description == "" {
				t.Errorf("%s.%s: not published with a type and a description", name, key)
			}
		}
		for _, source := range []string{"configMap", "csi", "downwardAPI", "emptyDir", "ephemeral", "image", "projected", "secret"} {
			// The trait refuses an image volume, so it publishes nothing of one.
			if name == "trait volume" && source == "image" {
				if len(entry[source].Properties) != 0 {
					t.Errorf("%s.%s: publishes fields, but the trait refuses it", name, source)
				}
				continue
			}
			if len(entry[source].Properties) == 0 {
				t.Errorf("%s.%s: no fields", name, source)
			}
		}
		for path, fields := range required {
			var node oam.PropertySchema
			for i, step := range strings.Split(path, ".") {
				key, list := strings.CutSuffix(step, "[]")
				if i == 0 {
					node = entry[key]
				} else {
					node = node.Properties[key]
				}
				if list && node.Items != nil {
					node = *node.Items
				}
			}
			for _, field := range fields {
				if !node.Properties[field].Required {
					t.Errorf("%s.%s.%s: not marked required", name, path, field)
				}
			}
		}
	}
}

// TestWorkloadDepth_Documents holds what a build does with a document below the
// levels the workload types declared before (go-kure/launcher#2069). "refused"
// is a part of the refusal, "" where the document builds.
func TestWorkloadDepth_Documents(t *testing.T) {
	probe := func(fields map[string]any) map[string]any {
		return map[string]any{"probes": map[string]any{"liveness": fields}}
	}
	hook := func(fields map[string]any) map[string]any {
		return map[string]any{"lifecycle": map[string]any{"preStop": fields}}
	}
	volume := func(typ string, fields map[string]any) map[string]any {
		entry := map[string]any{"name": "v", "type": typ, "mountPath": "/v"}
		maps.Copy(entry, fields)
		return map[string]any{"volumes": []any{entry}}
	}
	get := func(fields map[string]any) map[string]any { return probe(map[string]any{"httpGet": fields}) }
	command := map[string]any{"command": []any{"true"}}

	for _, c := range []struct {
		name    string
		props   map[string]any
		refused string
	}{
		{"a probe key of the wrong type", probe(map[string]any{"exec": command, "periodSeconds": "5"}), "periodSeconds"},
		{"a path of the wrong type", get(map[string]any{"port": 80, "path": 1}), "path"},
		{"a port of the wrong type", get(map[string]any{"port": true}), "port"},
		{"headers that are no list", get(map[string]any{"port": 80, "httpHeaders": "x"}), "httpHeaders"},
		{"a header value of the wrong type", get(map[string]any{"port": 80, "httpHeaders": []any{map[string]any{"name": "a", "value": 1}}}), "value"},
		{"a command that is no list", probe(map[string]any{"exec": map[string]any{"command": "ls"}}), "command"},
		{"a command element of the wrong type", probe(map[string]any{"exec": map[string]any{"command": []any{1}}}), "command"},
		{"a service of the wrong type", probe(map[string]any{"grpc": map[string]any{"port": 80, "service": 1}}), "service"},
		{"seconds of the wrong type", hook(map[string]any{"sleep": map[string]any{"seconds": "1"}}), "seconds"},
		{"a handler that is no object", hook(map[string]any{"exec": "ls"}), "exec"},
		{"an HTTP handler without a port", get(map[string]any{"path": "/"}), "port"},
		{"a TCP handler without a port", probe(map[string]any{"tcpSocket": map[string]any{}}), "port"},
		{"a gRPC handler without a port", probe(map[string]any{"grpc": map[string]any{}}), "port"},
		{"a header without a name", get(map[string]any{"port": 80, "httpHeaders": []any{map[string]any{"value": "1"}}}), "name"},
		{"an exec handler without a command", probe(map[string]any{"exec": map[string]any{}}), "command"},
		{"a sleep without seconds", hook(map[string]any{"sleep": map[string]any{}}), "seconds"},
		{"two probe handlers", probe(map[string]any{"exec": command, "grpc": map[string]any{"port": 80}}), "exec"},
		{"two hook handlers", hook(map[string]any{"exec": command, "sleep": map[string]any{"seconds": 1}}), "exec"},
		{"a probe without a handler", probe(map[string]any{"periodSeconds": 5}), "exactly one handler"},
		{"a TCP hook", hook(map[string]any{"tcpSocket": map[string]any{"port": 80}}), "tcpSocket is not supported as a lifecycle handler"},
		{"an unknown probe key", probe(map[string]any{"exec": command, "periodSecond": 5}), "unrecognized key"},
		{"a probe key in another letter case", probe(map[string]any{"exec": command, "PeriodSeconds": 5}), "unrecognized key"},
		{"an unknown handler key", get(map[string]any{"port": 80, "protocol": "HTTP2"}), "unrecognized key"},
		{"a grace period on a readiness probe", map[string]any{"probes": map[string]any{"readiness": map[string]any{"exec": command, "terminationGracePeriodSeconds": 1}}}, "not permitted"},
		{"a scheme in lower case", get(map[string]any{"port": 80, "scheme": "https"}), ""},
		{"an empty scheme", get(map[string]any{"port": 80, "scheme": ""}), ""},
		// A null under a declared key is dropped before the parser counts the
		// handlers.
		{"a null handler beside another", probe(map[string]any{"httpGet": nil, "exec": command}), ""},

		{"a flat path of another type", volume("configMap", map[string]any{"configMapName": "a", "path": "/x"}), "unrecognized key"},
		{"a hostPath without a path", volume("hostPath", nil), "path"},
		{"a flat name of the wrong type", volume("secret", map[string]any{"secretName": 1}), "secretName"},
		{"an unknown access mode", volume("pvc", map[string]any{"size": "1Gi", "accessModes": []any{"ReadWrite"}}), "ReadWrite"},
		{"a source field of the wrong type", volume("configMap", map[string]any{"configMap": map[string]any{"name": "a", "defaultMode": "0644"}}), "defaultMode"},
		{"an unknown source field", volume("secret", map[string]any{"secret": map[string]any{"secretName": "a", "mode": 1}}), "mode"},
		{"a source field in another letter case", volume("secret", map[string]any{"secret": map[string]any{"SecretName": "a"}}), ""},
		// Refused before as well: the empty string cannot be carried.
		{"an empty image pull policy", volume("image", map[string]any{"image": map[string]any{"reference": "example.com/model:1.0.0", "pullPolicy": ""}}), "pullPolicy"},
		{"a ConfigMap without a name", volume("configMap", map[string]any{"configMap": map[string]any{}}), "name"},
		{"a Secret without a name", volume("secret", map[string]any{"secret": map[string]any{}}), "secretName"},
		{"a Block claim template", volume("ephemeral", map[string]any{"ephemeral": map[string]any{"volumeClaimTemplate": map[string]any{"spec": map[string]any{"volumeMode": "Block"}}}}), "Block is not supported"},
		// The API server refuses each of these, so a build refuses them now.
		{"an item without a path", volume("configMap", map[string]any{"configMap": map[string]any{"name": "a", "items": []any{map[string]any{"key": "a"}}}}), "path"},
		{"a downward item without a path", volume("downwardAPI", map[string]any{"downwardAPI": map[string]any{"items": []any{map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.name"}}}}}), "path"},
		{"a field reference without a field", volume("downwardAPI", map[string]any{"downwardAPI": map[string]any{"items": []any{map[string]any{"path": "a", "fieldRef": map[string]any{}}}}}), "fieldPath"},
		{"a token without a path", volume("projected", map[string]any{"projected": map[string]any{"sources": []any{map[string]any{"serviceAccountToken": map[string]any{}}}}}), "path"},
		{"a claim template without a spec", volume("ephemeral", map[string]any{"ephemeral": map[string]any{"volumeClaimTemplate": map[string]any{}}}), "spec"},

		{"a node label that is a number", map[string]any{"nodeSelector": map[string]any{"rack": 1}}, "rack"},
		{"a pod label that is a number", map[string]any{"podMetadata": map[string]any{"labels": map[string]any{"rack": 1}}}, "rack"},
		{"a node label that is null", map[string]any{"nodeSelector": map[string]any{"rack": nil}}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			props := map[string]any{"image": "example.com/app:1.0.0"}
			maps.Copy(props, c.props)
			_, err := buildWorkload("worker", props)
			switch {
			case c.refused == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.refused != "" && err == nil:
				t.Fatalf("built, want a refusal naming %q", c.refused)
			case c.refused != "" && !strings.Contains(err.Error(), c.refused):
				t.Fatalf("refusal %q does not name %q", err, c.refused)
			}
		})
	}
}
