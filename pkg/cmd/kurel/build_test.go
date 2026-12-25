package kurel

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testAppYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
    - name: frontend
      type: webservice
      properties:
        image: ghcr.io/example/frontend:v1.0.0
        port: 8080
      traits:
        - type: expose
          properties:
            rules:
              - host: frontend.example.com
                paths:
                  - path: /
`

const testClusterYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: test-cluster
spec:
  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public]}
`

func writeTempFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("writeTempFile %s: %v", name, err)
	}
	return path
}

func TestBuildCommand_StdoutOutput(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("build command failed: %v\noutput: %s", err, out.String())
	}

	got := out.String()
	if got == "" {
		t.Fatal("expected non-empty YAML output")
	}
	if !strings.Contains(got, "apiVersion") {
		t.Errorf("expected YAML output to contain 'apiVersion', got:\n%s", got)
	}
	if !strings.Contains(got, "Deployment") {
		t.Errorf("expected output to contain 'Deployment' for webservice component, got:\n%s", got)
	}
}

func TestBuildCommand_OutputDir(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	outDir := filepath.Join(dir, "manifests")

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, "--output", outDir})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("build command failed: %v\noutput: %s", err, out.String())
	}

	outFile := filepath.Join(outDir, "my-app.yaml")
	if _, err := os.Stat(outFile); os.IsNotExist(err) {
		t.Errorf("expected output file %q to exist", outFile)
	}

	data, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("reading output file: %v", err)
	}
	if !strings.Contains(string(data), "apiVersion") {
		t.Errorf("expected output file to contain YAML, got:\n%s", data)
	}
}

// TestBuildCommand_OutputFile: the global -f/--output-file writes the stream
// that stdout would carry to that file and nothing to stdout
// (go-kure/launcher#795).
func TestBuildCommand_OutputFile(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	stdoutCmd := NewKurelCommand()
	var want bytes.Buffer
	stdoutCmd.SetOut(&want)
	stdoutCmd.SetErr(io.Discard)
	stdoutCmd.SetArgs([]string{"build", appPath, "--profile", profilePath})
	if err := stdoutCmd.Execute(); err != nil {
		t.Fatalf("stdout build failed: %v", err)
	}

	for _, flag := range []string{"-f", "--output-file"} {
		t.Run(flag, func(t *testing.T) {
			outFile := filepath.Join(t.TempDir(), "out.yaml")
			cmd := NewKurelCommand()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(io.Discard)
			cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, flag, outFile})
			if err := cmd.Execute(); err != nil {
				t.Fatalf("build %s failed: %v", flag, err)
			}
			if out.Len() != 0 {
				t.Errorf("build %s wrote to stdout:\n%s", flag, out.String())
			}
			got, err := os.ReadFile(outFile)
			if err != nil {
				t.Fatalf("reading %s: %v", outFile, err)
			}
			if !bytes.Equal(got, want.Bytes()) {
				t.Errorf("build %s file differs from the stdout stream:\n got: %s\nwant: %s", flag, got, want.String())
			}
			info, err := os.Stat(outFile)
			if err != nil {
				t.Fatalf("stat %s: %v", outFile, err)
			}
			if mode := info.Mode().Perm(); mode != 0600 {
				t.Errorf("new output file mode = %o, want 600", mode)
			}
		})
	}

	// An existing file is replaced in full and keeps the mode its owner set.
	t.Run("existing file", func(t *testing.T) {
		outFile := writeTempFile(t, t.TempDir(), "out.yaml", "stale: earlier build\n"+strings.Repeat("x", 4096))
		// Set the mode explicitly: writeTempFile's 0644 is subject to the umask.
		if err := os.Chmod(outFile, 0644); err != nil {
			t.Fatalf("chmod %s: %v", outFile, err)
		}
		cmd := NewKurelCommand()
		cmd.SetOut(io.Discard)
		cmd.SetErr(io.Discard)
		cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, "-f", outFile})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("build -f failed: %v", err)
		}
		got, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatalf("reading %s: %v", outFile, err)
		}
		if !bytes.Equal(got, want.Bytes()) {
			t.Errorf("existing file not replaced by the stream:\n got: %s\nwant: %s", got, want.String())
		}
		info, err := os.Stat(outFile)
		if err != nil {
			t.Fatalf("stat %s: %v", outFile, err)
		}
		if mode := info.Mode().Perm(); mode != 0644 {
			t.Errorf("existing output file mode = %o, want its own 644", mode)
		}
	})
}

// TestBuildCommand_OutputFileRefused: an explicitly empty -f, and -f with
// --dry-run, are refused before anything is written or printed.
func TestBuildCommand_OutputFileRefused(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	outFile := filepath.Join(dir, "out.yaml")

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"empty -f":             {[]string{"-f", ""}, "needs a file path"},
		"empty --output-file=": {[]string{"--output-file="}, "needs a file path"},
		"-f --dry-run":         {[]string{"-f", outFile, "--dry-run"}, "cannot be used together"},
	} {
		t.Run(name, func(t *testing.T) {
			cmd := NewKurelCommand()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetErr(io.Discard)
			cmd.SetArgs(append([]string{"build", appPath, "--profile", profilePath}, tc.args...))
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want a refusal containing %q, got: %v", tc.want, err)
			}
			if out.Len() != 0 {
				t.Errorf("refused build wrote to stdout:\n%s", out.String())
			}
			if _, statErr := os.Stat(outFile); !os.IsNotExist(statErr) {
				t.Errorf("refused build left %s behind", outFile)
			}
		})
	}
}

// TestBuildCommand_OutputFileEmptyBuild: a build that renders no objects (a
// helmtemplate chart holding only a Helm test hook, which helmtemplate drops)
// writes the empty stream to -f, so the file never keeps an earlier build's
// manifests.
func TestBuildCommand_OutputFileEmptyBuild(t *testing.T) {
	chart := buildMinimalChartTar(t, "testchart", "0.1.0", map[string]string{
		"testchart/templates/test.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Release.Name }}-test\n  annotations:\n    helm.sh/hook: test\n",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.yaml":
			fmt.Fprint(w, helmIndexYAML("testchart", "0.1.0", "http://"+r.Host+"/testchart-0.1.0.tgz"))
		case "/testchart-0.1.0.tgz":
			_, _ = w.Write(chart)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", hookApp("tests-only", hookComponent("db", "helmtemplate", srv.URL, ""), ""))
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	outFile := writeTempFile(t, dir, "out.yaml", "stale: earlier build\n")

	cmd := NewKurelCommand()
	var stderr bytes.Buffer
	cmd.SetOut(io.Discard)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, "-f", outFile})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("build -f failed: %v", err)
	}
	if !strings.Contains(stderr.String(), "no resources generated") {
		t.Fatalf("want the empty-build warning, got stderr:\n%s", stderr.String())
	}
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("reading %s: %v", outFile, err)
	}
	if len(got) != 0 {
		t.Errorf("want an empty file, got:\n%s", got)
	}
}

// TestBuildCommand_OutputFileWithOutputDir: -f and --output each name where the
// manifests go; given both, build refuses before writing anything.
func TestBuildCommand_OutputFileWithOutputDir(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	outFile := filepath.Join(dir, "out.yaml")
	outDir := filepath.Join(dir, "manifests")

	cmd := NewKurelCommand()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, "-f", outFile, "-o", outDir})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "cannot be used together") {
		t.Fatalf("want a refusal naming both flags, got: %v", err)
	}
	for _, p := range []string{outFile, outDir} {
		if _, statErr := os.Stat(p); !os.IsNotExist(statErr) {
			t.Errorf("refused build left %s behind", p)
		}
	}
}

func TestBuildCommand_MissingProfileFlag(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when --profile is missing")
	}
}

func TestBuildCommand_MissingAppFile(t *testing.T) {
	dir := t.TempDir()
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", "/nonexistent/app.yaml", "--profile", profilePath})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for missing app file")
	}
}

func TestBuildCommand_InvalidAppYAML(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", "not: valid: oam: yaml: here")
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for invalid app YAML")
	}
}

func TestBuildCommand_NamespaceOverride(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, "--namespace", "production"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("build with namespace override failed: %v\noutput: %s", err, out.String())
	}

	got := out.String()
	if !strings.Contains(got, "production") {
		t.Errorf("expected 'production' namespace in output, got:\n%s", got)
	}
}

// TestBuildCommand_NamespaceOverrideMustBeDNS1123Label guards go-kure/launcher#616: a
// --namespace value the apiserver would refuse (dotted, or over 63 characters) fails the
// build, and the error a CLI user sees names the value, not a Go field.
func TestBuildCommand_NamespaceOverrideMustBeDNS1123Label(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, "--namespace", "team.prod"})
	err := cmd.Execute()
	if err == nil {
		t.Fatalf("expected an error for --namespace team.prod, output: %s", out.String())
	}
	want := `transforming application: namespace "team.prod" is not a valid DNS-1123 label ` +
		`(a Kubernetes namespace is at most 63 lowercase letters, digits or '-', starts and ends with a letter or digit, and contains no dots)`
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

func TestBuildCommand_StaleProfileField_Rejected(t *testing.T) {
	const staleGitopsProfile = `apiVersion: launcher.gokure.dev/v1alpha1
kind: ClusterProfile
metadata:
  name: stale-cluster
spec:
  gitops:
    url: https://git.example.com
  classes:
    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, serves: [public]}
`
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", staleGitopsProfile)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error for stale downstream field spec.gitops in cluster.yaml")
	}
}

func TestBuildCommand_IsRegistered(t *testing.T) {
	cmd := NewKurelCommand()
	var found bool
	for _, sub := range cmd.Commands() {
		if extractCommandName(sub.Use) == "build" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected 'build' subcommand to be registered")
	}
}

// --- Parameter substitution tests ---

const testKurelYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: test-pkg
spec:
  parameters:
  - name: image
    type: string
    required: true
  - name: replicas
    type: integer
    required: false
    default: 1
`

const testParamAppYAML = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: my-app
  namespace: default
spec:
  components:
  - name: web
    type: webservice
    properties:
      image: ${image}
      port: 8080
      replicas: ${replicas}
`

const testParamValuesYAML = `image: myregistry/app:v1.2.3
replicas: 2
`

func TestBuildCommand_ValuesFile(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testParamAppYAML)
	writeTempFile(t, dir, "kurel.yaml", testKurelYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	valuesPath := writeTempFile(t, dir, "values.yaml", testParamValuesYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, "--values", valuesPath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("build with --values failed: %v\noutput: %s", err, out.String())
	}

	got := out.String()
	if !strings.Contains(got, "myregistry/app:v1.2.3") {
		t.Errorf("expected image myregistry/app:v1.2.3 in output:\n%s", got)
	}
	if !strings.Contains(got, "replicas: 2") {
		t.Errorf("expected replicas: 2 in output:\n%s", got)
	}
}

func TestBuildCommand_SetFlag(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testParamAppYAML)
	writeTempFile(t, dir, "kurel.yaml", testKurelYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{
		"build", appPath,
		"--profile", profilePath,
		"--set", "image=myregistry/app:v1.2.3",
		"--set", "replicas=2",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("build with --set failed: %v\noutput: %s", err, out.String())
	}

	got := out.String()
	if !strings.Contains(got, "myregistry/app:v1.2.3") {
		t.Errorf("expected image myregistry/app:v1.2.3 in output:\n%s", got)
	}
	if !strings.Contains(got, "replicas: 2") {
		t.Errorf("expected replicas: 2 in output:\n%s", got)
	}
}

func TestBuildCommand_RequiredParamMissing(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testParamAppYAML)
	writeTempFile(t, dir, "kurel.yaml", testKurelYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	// No --values or --set: required parameter 'image' is missing.
	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when required parameter 'image' is not supplied")
	}
}

func TestBuildCommand_ValuesWithoutPackage(t *testing.T) {
	dir := t.TempDir()
	// No kurel.yaml written — app directory has no package descriptor.
	appPath := writeTempFile(t, dir, "app.yaml", testAppYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	valuesPath := writeTempFile(t, dir, "values.yaml", testParamValuesYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, "--values", valuesPath})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error: --values requires a kurel.yaml in the app directory")
	}
}

func TestBuildCommand_ValuesFileNotAMapping(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testParamAppYAML)
	writeTempFile(t, dir, "kurel.yaml", testKurelYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	// Values file is a YAML list, not a mapping.
	valuesPath := writeTempFile(t, dir, "values.yaml", "- item1\n- item2\n")

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{"build", appPath, "--profile", profilePath, "--values", valuesPath})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected error when values file is a YAML list, not a mapping")
	}
}

func TestBuildCommand_SetOverridesValues(t *testing.T) {
	dir := t.TempDir()
	appPath := writeTempFile(t, dir, "app.yaml", testParamAppYAML)
	writeTempFile(t, dir, "kurel.yaml", testKurelYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	// values.yaml supplies replicas: 1; --set overrides it to 2.
	valuesPath := writeTempFile(t, dir, "values.yaml", "image: myregistry/app:v1.2.3\nreplicas: 1\n")

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	cmd.SetArgs([]string{
		"build", appPath,
		"--profile", profilePath,
		"--values", valuesPath,
		"--set", "replicas=2",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("build failed: %v\noutput: %s", err, out.String())
	}

	got := out.String()
	if !strings.Contains(got, "replicas: 2") {
		t.Errorf("expected --set to override values.yaml (replicas: 2), got:\n%s", got)
	}
}

func TestBuildCommand_DirectoryArg(t *testing.T) {
	dir := t.TempDir()
	writeTempFile(t, dir, "app.yaml", testParamAppYAML)
	writeTempFile(t, dir, "kurel.yaml", testKurelYAML)
	profilePath := writeTempFile(t, dir, "cluster.yaml", testClusterYAML)
	valuesPath := writeTempFile(t, dir, "values.yaml", testParamValuesYAML)

	cmd := NewKurelCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	// Pass the directory instead of app.yaml; kurel.yaml is auto-discovered.
	cmd.SetArgs([]string{"build", dir, "--profile", profilePath, "--values", valuesPath})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("build with directory arg failed: %v\noutput: %s", err, out.String())
	}

	got := out.String()
	if !strings.Contains(got, "myregistry/app:v1.2.3") {
		t.Errorf("expected image in output, got:\n%s", got)
	}
}

// buildMinimalChartTar builds a gzipped tar chart archive. extraFiles are merged on top of the
// auto-generated Chart.yaml, keyed by their path inside the archive (e.g. "chartname/templates/x.yaml").
func buildMinimalChartTar(t *testing.T, name, version string, extraFiles map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := map[string]string{
		name + "/Chart.yaml": fmt.Sprintf("apiVersion: v2\nname: %s\nversion: %s\n", name, version),
	}
	for k, v := range extraFiles {
		files[k] = v
	}
	for path, content := range files {
		hdr := &tar.Header{Name: path, Mode: 0o600, Size: int64(len(content))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("tar header: %v", err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("tar write: %v", err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func helmIndexYAML(name, version, url string) string {
	return fmt.Sprintf(
		"apiVersion: v1\nentries:\n  %s:\n  - name: %s\n    version: %s\n    urls:\n      - %s\ngenerated: \"2024-01-01T00:00:00Z\"\n",
		name, name, version, url,
	)
}

// TestBuildCommand_RefusesInDocumentObjectCollision checks that kurel build,
// to stdout and to -o without delivery, refuses an application in which two
// producers generate one object (go-kure/launcher#646), naming both, and
// writes nothing: two configmap traits named alike, and the issue's case, a
// configmap trait and a manifests component that renders the same ConfigMap.
// Where both owners claim the name (a trait's and a kind component's, since
// go-kure/launcher#787) the transform refuses it as a name collision; a
// manifests component's object is caught by the in-document check.
func TestBuildCommand_RefusesInDocumentObjectCollision(t *testing.T) {
	traitAndComponent := `    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
        port: 8080
      traits:
        - type: configmap
          properties:
            name: shared
    - name: extra
      type: manifests
      properties:
        inline: |
          apiVersion: v1
          kind: ConfigMap
          metadata:
            name: web-shared
            namespace: shop
`
	// A persistentvolumeclaim component and a pvc trait emitting one claim
	// (go-kure/launcher#702).
	claimComponentAndTrait := `    - name: web-shared
      type: persistentvolumeclaim
      properties:
        size: 1Gi
    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
      traits:
        - type: pvc
          properties:
            name: shared
            size: 5Gi
`
	// A secret component and a secret trait emitting one Secret
	// (go-kure/launcher#790).
	secretComponentAndTrait := `    - name: shop-shared
      type: secret
      properties:
        stringData:
          k: v
    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
      traits:
        - type: secret
          properties:
            name: shared
            keys: [{key: k}]
`
	// The same two with the trait's owner listed first.
	secretTraitAndComponent := `    - name: web
      type: webservice
      properties:
        image: ghcr.io/example/web:v1.0.0
      traits:
        - type: secret
          properties:
            name: shared
            keys: [{key: k}]
    - name: shop-shared
      type: secret
      properties:
        stringData:
          k: v
`
	tests := []struct {
		name       string
		components string
		want       string
	}{
		// A name a trait claims (go-kure/launcher#787) is refused in the transform,
		// whichever of the two owners comes first: the component's claim is made
		// before any trait runs.
		{"secret component and secret trait", secretComponentAndTrait,
			`component "web" trait "secret": name collision: Secret "shop/shop-shared" is named by component "shop-shared" (role "object", its default)`},
		{"secret trait and secret component", secretTraitAndComponent,
			`component "web" trait "secret": name collision: Secret "shop/shop-shared" is named by component "shop-shared" (role "object", its default)`},
		{"trait and trait", doubledConfigMapComponent,
			`component "web" trait "configmap": name collision: ConfigMap "shop/web-settings" is named by component "web" traits[0] "configmap" (its own object, set by name) and by component "web" traits[1] "configmap" (its own object, set by name); give one of them another name`},
		{"trait and component", traitAndComponent,
			`application "shop": generated-object collision: ConfigMap "shop/web-shared" is generated by both sub-application "web-shared" of component "web" and component "extra"; rename one so that each object has one producer`},
		{"claim component and pvc trait", claimComponentAndTrait,
			`component "web" trait "pvc": name collision: PersistentVolumeClaim "shop/web-shared" is named by component "web-shared" (role "object", its default) and by component "web" traits[0] "pvc" (its own object, set by name); give one of them another name`},
	}
	for _, tt := range tests {
		for _, toDir := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, output directory %t", tt.name, toDir), func(t *testing.T) {
				appPath := writeTempFile(t, t.TempDir(), "app.yaml", fmt.Sprintf(collisionAppYAML, "shop", tt.components))
				// A secret trait claims its Secret only where a store fills it.
				profile := emptyProfilePath
				if strings.Contains(tt.name, "secret trait") {
					profile = writeTempFile(t, t.TempDir(), "store.yaml", storeProfileYAML)
				}
				args := []string{"build", appPath, "--profile", profile}
				out := filepath.Join(t.TempDir(), "out")
				if toDir {
					args = append(args, "-o", out)
				}
				stdout, err := runKurel(t, args...)
				if err == nil {
					t.Fatal("build accepted one object generated by two producers")
				}
				if !strings.Contains(err.Error(), tt.want) {
					t.Errorf("error %q does not contain %q", err, tt.want)
				}
				if stdout != "" {
					t.Errorf("wrote to stdout before refusing:\n%s", stdout)
				}
				if _, err := os.Stat(out); !os.IsNotExist(err) {
					t.Errorf("created the output directory before refusing (stat error %v)", err)
				}
			})
		}
	}
}
