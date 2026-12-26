package components_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

const cancelDeploymentYAML = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: ext
spec:
  selector:
    matchLabels:
      app: ext
  template:
    metadata:
      labels:
        app: ext
    spec:
      containers:
        - name: ext
          image: ghcr.io/org/ext:v1
`

// cancelPolicy is NoopPolicy with a content source.
type cancelPolicy struct {
	*oam.NoopPolicy
	src oam.ContentSource
}

func (p cancelPolicy) ContentSource() oam.ContentSource { return p.src }

// hookSource is a ContentSource that runs lookup and holds nothing.
type hookSource struct{ lookup func(ctx context.Context) }

func (s hookSource) Lookup(ctx context.Context, _ oam.ContentKey) (oam.Content, bool, error) {
	s.lookup(ctx)
	return oam.Content{}, false, nil
}

func (s hookSource) Store(context.Context, oam.ContentKey, oam.Content) error { return nil }

// peerTransform runs an application whose transform fetches url: a peer that
// names the manifests component reads what it renders.
func peerTransform(url string, tctx oam.TransformContext) error {
	tr := oam.NewTransformer(
		map[string]oam.ComponentHandler{"manifests": &components.ManifestsHandler{}, "deployment": &components.DeploymentHandler{}},
		map[string]oam.TraitHandler{"networkpolicy": &traits.NetworkPolicyHandler{}},
	)
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "shop"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{
			{Name: "ext", Type: "manifests", Properties: map[string]any{"url": url}},
			{Name: "web", Type: "deployment", Properties: rawDeploymentProps("ghcr.io/org/web:v1"), Traits: []oam.Trait{{
				Type:       "networkpolicy",
				Properties: map[string]any{"ingress": []any{map[string]any{"from": []any{map[string]any{"component": "ext"}}}}},
			}}},
		}},
	}
	tctx.Namespace = "demo"
	_, err := tr.Transform(app, tctx)
	return err
}

// A cancel while a url is fetched ends the request, and no goroutine is left
// behind.
func TestCancellation_StopsAURLFetch(t *testing.T) {
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		// Well under the client's own timeout, which would end the request too.
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
			t.Error("the request was not ended by the cancel")
		}
	}))
	err := peerTransform(srv.URL, oam.TransformContext{Cancellation: ctx})
	srv.Close()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	for deadline := time.Now().Add(5 * time.Second); runtime.NumGoroutine() > before; {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines = %d, want at most %d", runtime.NumGoroutine(), before)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A content source is handed a context that derives from the caller's.
func TestCancellation_ContentSourceGetsTheCallersContext(t *testing.T) {
	type key struct{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(cancelDeploymentYAML))
	}))
	defer srv.Close()
	var seen any
	policy := cancelPolicy{NoopPolicy: &oam.NoopPolicy{}, src: hookSource{lookup: func(ctx context.Context) { seen = ctx.Value(key{}) }}}
	ctx := context.WithValue(context.Background(), key{}, "caller")
	if err := peerTransform(srv.URL, oam.TransformContext{Cancellation: ctx, Policy: policy}); err != nil {
		t.Fatalf("transform: %v", err)
	}
	if seen != "caller" {
		t.Errorf("Lookup's context holds %v, want the caller's", seen)
	}
}

// A refusal the fetch reports while the context is done keeps its reason beside
// the context's error.
func TestCancellation_KeepsARefusedAddress(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	policy := cancelPolicy{NoopPolicy: &oam.NoopPolicy{}, src: hookSource{lookup: func(context.Context) { cancel() }}}
	err := peerTransform("http://manifests.example.com/m.yaml", oam.TransformContext{Cancellation: ctx, Policy: policy})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	for _, want := range []string{"context canceled", "manifests.example.com", "refused"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not hold %q", err, want)
		}
	}
	var refusal *oam.PolicyRefusal
	var violation *oam.ViolationError
	if errors.As(err, &refusal) || errors.As(err, &violation) {
		t.Errorf("error %v reads as a refusal of the document", err)
	}
}

// A cancel after the transform does not fail generation: the config was handed
// context.Background again.
func TestCancellation_GenerateAfterTheTransform(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(cancelDeploymentYAML))
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"manifests": &components.ManifestsHandler{}}, nil)
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "shop"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{
			{Name: "ext", Type: "manifests", Properties: map[string]any{"url": srv.URL}},
		}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Cancellation: ctx})
	cancel()
	if err != nil {
		t.Fatalf("transform: %v", err)
	}
	if _, err := oam.GenerateApplications(cluster); err != nil {
		t.Errorf("generate after the cancel: %v", err)
	}
}

// A cancel while the chart repository's index is downloaded stops the render
// once the download has ended: that download cannot be interrupted.
func TestCancellation_StopsAChartRender(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	chart := buildMinimalChartTar(t, "testchart", "0.1.0", map[string]string{"testchart/templates/cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: cm\n"})
	var archive atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/index.yaml" {
			archive.Add(1)
			_, _ = w.Write(chart)
			return
		}
		cancel()
		fmt.Fprintf(w, "apiVersion: v1\nentries:\n  testchart:\n  - name: testchart\n    version: 0.1.0\n    urls:\n      - http://%s/testchart-0.1.0.tgz\ngenerated: \"2024-01-01T00:00:00Z\"\n", r.Host)
	}))
	defer srv.Close()
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"helmtemplate": &components.HelmTemplateHandler{}}, nil)
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "shop"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "helmtemplate",
			Properties: map[string]any{"chart": "testchart", "version": "0.1.0", "source": map[string]any{"url": srv.URL}},
		}}},
	}
	_, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Cancellation: ctx})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if n := archive.Load(); n != 0 {
		t.Errorf("the archive was requested %d times after the cancel", n)
	}
}

// Both configs that fetch can be stopped by a caller that drives them directly.
func TestCancellation_ConfigsDrivenDirectly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.NotFound(w, nil)
	}))
	defer srv.Close()
	for typ, c := range map[string]struct {
		handler oam.ComponentHandler
		props   map[string]any
	}{
		"manifests":    {&components.ManifestsHandler{}, map[string]any{"url": srv.URL}},
		"helmtemplate": {&components.HelmTemplateHandler{}, map[string]any{"chart": "testchart", "version": "0.1.0", "source": map[string]any{"url": srv.URL}}},
	} {
		t.Run(typ, func(t *testing.T) {
			cfg, err := c.handler.ToApplicationConfig(&oam.Component{Name: "web", Type: typ, Properties: c.props}, "demo")
			if err != nil {
				t.Fatalf("ToApplicationConfig: %v", err)
			}
			cfg.(oam.CancellationBound).SetCancellation(ctx)
			if _, err := cfg.Generate(nil); !errors.Is(err, context.Canceled) {
				t.Errorf("Generate error = %v, want context.Canceled", err)
			}
		})
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("the server got %d requests under a done context", n)
	}
}
