package oam

import (
	"strings"
	"testing"
)

func TestParseClusterProfile_Valid(t *testing.T) {
	data := []byte(`
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
spec:
  classes:
  - name: standard
    type: storage.k8s.io/v1/StorageClass
    default: true
`)
	got, err := ParseClusterProfile(data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Metadata.Name != "test-cluster" {
		t.Errorf("expected name 'test-cluster', got %q", got.Metadata.Name)
	}
	if len(got.Spec.Classes) != 1 || got.Spec.Classes[0].Name != "standard" || !got.Spec.Classes[0].Default {
		t.Errorf("Classes = %+v, want the default StorageClass", got.Spec.Classes)
	}
}

// A profile states no capabilities: any spelling of the key is refused, naming
// what to write instead (go-kure/launcher#2074).
func TestParseClusterProfile_CapabilitiesRefused(t *testing.T) {
	for name, written := range map[string]string{
		"a binding":    "\n    expose:\n      rendering:\n        ingressClassName: nginx",
		"an empty map": " {}",
		"a null":       "",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseClusterProfile([]byte("apiVersion: launcher.gokure.dev/v1alpha1\nkind: ClusterProfile\nmetadata:\n  name: c\nspec:\n  capabilities:" + written + "\n"))
			if err == nil || !strings.Contains(err.Error(), "spec.capabilities (line ") || !strings.Contains(err.Error(), "spec.classes") {
				t.Errorf("err = %v, want spec.capabilities refused, naming spec.classes", err)
			}
		})
	}
}

func TestParseClusterProfile_UnknownTopLevelField(t *testing.T) {
	data := []byte(`
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
spec:
  gitops:
    url: https://example.com
`)
	_, err := ParseClusterProfile(data)
	if err == nil {
		t.Fatal("expected error for unknown field spec.gitops")
	}
	if !strings.Contains(err.Error(), "gitops") {
		t.Errorf("expected error to mention 'gitops', got: %v", err)
	}
}

func TestParseClusterProfile_UnknownMetadataField(t *testing.T) {
	data := []byte(`
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
  labels:
    app: test
`)
	_, err := ParseClusterProfile(data)
	if err == nil {
		t.Fatal("expected error for unknown metadata field 'labels'")
	}
}

func TestParseClusterProfile_NoSpec(t *testing.T) {
	data := []byte(`
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: minimal
`)
	got, err := ParseClusterProfile(data)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Spec.Classes) != 0 {
		t.Errorf("expected no classes, got %d", len(got.Spec.Classes))
	}
}

func TestParseClusterProfile_InvalidYAML(t *testing.T) {
	_, err := ParseClusterProfile([]byte("not: valid: yaml: ["))
	if err == nil {
		t.Fatal("expected error for invalid YAML")
	}
}

func TestParseClusterProfile_WrongAPIVersion(t *testing.T) {
	data := []byte(`
apiVersion: core.oam.dev/v1beta1
kind: ClusterProfile
metadata:
  name: test-cluster
`)
	_, err := ParseClusterProfile(data)
	if err == nil {
		t.Fatal("expected error for wrong apiVersion")
	}
	if !strings.Contains(err.Error(), "apiVersion") {
		t.Errorf("expected error to mention 'apiVersion', got: %v", err)
	}
}

func TestParseClusterProfile_WrongKind(t *testing.T) {
	data := []byte(`
apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: test-cluster
`)
	_, err := ParseClusterProfile(data)
	if err == nil {
		t.Fatal("expected error for wrong kind")
	}
	if !strings.Contains(err.Error(), "kind") {
		t.Errorf("expected error to mention 'kind', got: %v", err)
	}
}

func TestParseClusterProfile_MissingName(t *testing.T) {
	data := []byte(`
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: ""
`)
	_, err := ParseClusterProfile(data)
	if err == nil {
		t.Fatal("expected error for missing metadata.name")
	}
	if !strings.Contains(err.Error(), "metadata.name") {
		t.Errorf("expected error to mention 'metadata.name', got: %v", err)
	}
}

func TestParseClusterProfile_InvalidName(t *testing.T) {
	data := []byte(`
apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: "Not A Valid DNS Name!"
`)
	_, err := ParseClusterProfile(data)
	if err == nil {
		t.Fatal("expected error for invalid DNS name")
	}
}

func TestParseClusterProfile_GitopsEngine(t *testing.T) {
	cases := []struct {
		name      string
		engine    string
		wantErr   bool
		wantValue string
	}{
		{"absent defaults to fluxcd", "", false, "fluxcd"},
		{"explicit fluxcd accepted", "fluxcd", false, "fluxcd"},
		{"argocd rejected", "argocd", true, ""},
		{"case-sensitive FLUXCD rejected", "FLUXCD", true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engineField := ""
			if tc.engine != "" {
				engineField = "\n  gitopsEngine: " + tc.engine
			}
			data := []byte(`apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
spec:` + engineField + `
`)
			got, err := ParseClusterProfile(data)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for gitopsEngine %q, got nil", tc.engine)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Spec.GitopsEngine != tc.wantValue {
				t.Errorf("GitopsEngine = %q, want %q", got.Spec.GitopsEngine, tc.wantValue)
			}
		})
	}
}
