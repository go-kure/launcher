package components_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-kure/kure/pkg/stack/helm"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

// A chart fetch that fails shows a fixed sentence for the step that failed, and
// nothing the server chose: not the archive url an index names, not a redirect
// target, not the token realm or the address of a registry (go-kure/launcher#1997).
// Each case below drives kure's real render against a local server, so a kure
// release that renames one of the wraps launcher matches goes red here.

// fetchErrorMarker rides in the query of every url a server chooses below, so a
// test can tell that any part of it reached the error.
const fetchErrorMarker = "zz9marker"

const (
	chartErrPrefix = `component "web": helmtemplate "web": rendering chart: chart fetch failed: `
	indexStep      = "the chart repository index could not be read, or does not list this chart version"
	archiveStep    = "the chart archive could not be downloaded"
	registryStep   = "the chart could not be pulled from the registry"
)

// indexNaming is an index.yaml whose one chart version names archive.
func indexNaming(archive string) string {
	return fmt.Sprintf("apiVersion: v1\nentries:\n  testchart:\n  - name: testchart\n    version: 0.1.0\n    urls:\n      - %s\ngenerated: \"2024-01-01T00:00:00Z\"\n", archive)
}

// fetchErrorServer serves serve and gives it the port the server listens on.
func fetchErrorServer(t *testing.T, serve func(w http.ResponseWriter, r *http.Request, port string)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, port, _ := net.SplitHostPort(r.Host)
		serve(w, r, port)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// archiveWithEntry is a gzipped tar of one empty file called name.
func archiveWithEntry(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Typeflag: tar.TypeReg}); err != nil {
		t.Fatalf("archive header: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("archive: %v", err)
	}
	return buf.Bytes()
}

// wantNoServerChoice fails when err is not exactly want, holds a part of what the
// server chose, or has a *url.Error anywhere in its chain.
func wantNoServerChoice(t *testing.T, err error, want string, absent ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("the fetch succeeded, want a failure")
	}
	if err.Error() != want {
		t.Errorf("error = %q\nwant    %q", err, want)
	}
	for _, s := range append([]string{fetchErrorMarker}, absent...) {
		if strings.Contains(err.Error(), s) {
			t.Errorf("error %q carries %q, which the server chose", err, s)
		}
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		t.Errorf("the error chain holds a *url.Error: %v", urlErr)
	}
}

func TestHelmTemplate_FetchFailureNamesNothingTheServerChose(t *testing.T) {
	const fetchFailed = "chart fetch failed: "
	const unreadable = "the downloaded chart archive cannot be read as a chart"
	badEntry := archiveWithEntry(t, fetchErrorMarker+"/.")
	for name, tc := range map[string]struct {
		serve  func(w http.ResponseWriter, r *http.Request, port string)
		want   string
		absent []string
		// loader, when set, is what kure's own render, with no launcher around
		// it, must say: without it a case could pass and never reach Helm's
		// loader. Launcher must then keep no cause of that error.
		loader []string
	}{
		"an archive on another host answers 404": {
			serve: func(w http.ResponseWriter, r *http.Request, port string) {
				if r.URL.Path == "/testchart-0.1.0.tgz" {
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, indexNaming("http://localhost:"+port+"/testchart-0.1.0.tgz?sig="+fetchErrorMarker))
			},
			want:   chartErrPrefix + archiveStep,
			absent: []string{"localhost", "testchart-0.1.0", "sig="},
		},
		"an archive on another host refuses the connection": {
			serve: func(w http.ResponseWriter, _ *http.Request, _ string) {
				fmt.Fprint(w, indexNaming("http://localhost:1/testchart-0.1.0.tgz?sig="+fetchErrorMarker))
			},
			want:   chartErrPrefix + archiveStep + ": dial failed: connection refused",
			absent: []string{"localhost", "testchart-0.1.0", "sig="},
		},
		"an index redirects to another host": {
			serve: func(w http.ResponseWriter, r *http.Request, _ string) {
				// The redirect target refuses the connection, and the transport's
				// own error then names it.
				http.Redirect(w, r, "http://localhost:1/elsewhere/index.yaml?sig="+fetchErrorMarker, http.StatusFound)
			},
			want:   chartErrPrefix + indexStep + ": dial failed: connection refused",
			absent: []string{"localhost", "elsewhere", "sig="},
		},
		"an index names an archive url that does not parse": {
			serve: func(w http.ResponseWriter, _ *http.Request, _ string) {
				fmt.Fprint(w, indexNaming("http://[::1/testchart-0.1.0.tgz?sig="+fetchErrorMarker))
			},
			want:   chartErrPrefix + indexStep,
			absent: []string{"[::1", "testchart-0.1.0", "sig="},
		},
		"an index names an archive url no getter serves": {
			serve: func(w http.ResponseWriter, _ *http.Request, _ string) {
				fmt.Fprint(w, indexNaming("ftp://archive.example/testchart-0.1.0.tgz?sig="+fetchErrorMarker))
			},
			want:   chartErrPrefix + "the chart repository's index names an archive url that cannot be used",
			absent: []string{"archive.example", "ftp", "testchart-0.1.0", "sig="},
		},
		// Helm's loader quotes the name of an entry that leaves the base directory.
		"an archive holds an entry the loader refuses by name": {
			serve: func(w http.ResponseWriter, r *http.Request, port string) {
				if r.URL.Path == "/testchart-0.1.0.tgz" {
					_, _ = w.Write(badEntry)
					return
				}
				fmt.Fprint(w, indexNaming("http://localhost:"+port+"/testchart-0.1.0.tgz"))
			},
			want:   chartErrPrefix + unreadable,
			absent: []string{"localhost", "testchart-0.1.0", "illegally"},
			loader: []string{"illegally", fetchErrorMarker},
		},
	} {
		t.Run(name, func(t *testing.T) {
			srvURL := fetchErrorServer(t, tc.serve)
			if tc.loader != nil {
				_, rawErr := helm.RenderChart(srvURL+"/testchart", "0.1.0", nil)
				if rawErr == nil || !strings.HasPrefix(rawErr.Error(), "load chart archive: ") {
					t.Fatalf("kure's own render fails with %v, want a loader error", rawErr)
				}
				for _, s := range tc.loader {
					if !strings.Contains(rawErr.Error(), s) {
						t.Fatalf("kure's own render fails with %v, want it to say %q", rawErr, s)
					}
				}
			}
			_, err := htTransform(srvURL, &oam.NoopPolicy{})
			wantNoServerChoice(t, err, tc.want, tc.absent...)
			if tc.loader == nil {
				return
			}
			var joined interface {
				error
				Unwrap() []error
			}
			if errors.As(err, &joined) {
				t.Errorf("the chain branches at %q, want one chain with no cause of the loader's", joined)
			}
			last := err
			for next := errors.Unwrap(last); next != nil; next = errors.Unwrap(last) {
				last = next
			}
			if want := fetchFailed + unreadable; last.Error() != want {
				t.Errorf("the chain ends in %q, want %q and no cause behind it", last, want)
			}
		})
	}
}

// TestHelmTemplate_FetchFailureWithSecretValuesNamesNothingTheServerChose pins
// that with secretValues a failed fetch reports the same fixed text, with no
// value and nothing the server chose.
func TestHelmTemplate_FetchFailureWithSecretValuesNamesNothingTheServerChose(t *testing.T) {
	srvURL := fetchErrorServer(t, func(w http.ResponseWriter, r *http.Request, port string) {
		if r.URL.Path == "/testchart-0.1.0.tgz" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, indexNaming("http://localhost:"+port+"/testchart-0.1.0.tgz?sig="+fetchErrorMarker))
	})
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"helmtemplate": &components.HelmTemplateHandler{}}, nil)
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "shop"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web",
			Type: "helmtemplate",
			Properties: map[string]any{
				"chart":        "testchart",
				"version":      "0.1.0",
				"source":       map[string]any{"url": srvURL},
				"secretValues": map[string]any{"credential": "sentinel-value-1"},
			},
		}}},
	}
	_, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Policy: &oam.NoopPolicy{}})
	if err == nil {
		t.Fatal("the fetch succeeded, want a failure")
	}
	if s := "chart fetch failed: " + archiveStep; !strings.Contains(err.Error(), s) {
		t.Errorf("error = %q, want it to contain %q", err, s)
	}
	for _, s := range []string{"localhost", fetchErrorMarker, "testchart-0.1.0", "sentinel-value-1", "withheld"} {
		if strings.Contains(err.Error(), s) {
			t.Errorf("error %q carries %q", err, s)
		}
	}
}

// TestHelmTemplate_OCIRealmErrorNamesNothingTheServerChose pins the third case: a
// registry that sends a token realm oras-go refuses, one on a non-public address
// and one that downgrades to plain http. oras-go refuses it before kure's own
// checks run, and its error quotes what the server chose: the realm host for a
// private address (and the address too, for a name that resolves to one), and the
// whole realm url for the downgrade, which it rejects before it validates any
// address. A policy
// that names the realm host does not lift that refusal, which is made before
// launcher's checks are asked, so the pull fails closed. (A realm oras-go accepts
// is fetched through launcher's own checks, where the policy applies as to every
// other request.) kure types the refusal (helm.TokenRealmError), and the error
// here says that the registry's login was refused, with and without
// secretValues. The same realm cases, with the raw error taken from the render
// that gets launcher's options, are in
// helmtemplate_oci_realm_internal_test.go.
func TestHelmTemplate_OCIRealmErrorNamesNothingTheServerChose(t *testing.T) {
	for realmName, realm := range map[string]string{
		"a realm on a private address": "https://10.0.0.7:5000/auth?sig=" + fetchErrorMarker,
		"a realm that downgrades":      "http://auth.example/auth?sig=" + fetchErrorMarker,
	} {
		var challenges atomic.Int64
		registry := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			challenges.Add(1)
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+realm+`",service="registry"`)
			w.WriteHeader(http.StatusUnauthorized)
		}))
		t.Cleanup(registry.Close)
		ociURL := "oci://" + strings.TrimPrefix(registry.URL, "https://") + "/charts/testchart"

		// The fixture has to reach the refusal the test is about: kure's own
		// render, with no launcher around it, must fail on the realm, so a
		// certificate the process does not trust (which fails earlier, in the same
		// pull sentence) cannot let the cases below pass.
		_, rawErr := helm.RenderChart(ociURL, "0.1.0", nil)
		var refused *helm.TokenRealmError
		if !errors.As(rawErr, &refused) {
			t.Fatalf("%s: kure's own render fails with %v, want its refusal of the token service", realmName, rawErr)
		}

		for policyName, policy := range map[string]oam.EnvironmentPolicy{
			"no policy":                         &oam.NoopPolicy{},
			"a policy naming the token service": internalChartPolicy{NoopPolicy: &oam.NoopPolicy{}, hosts: []string{"10.0.0.7", "auth.example"}},
		} {
			t.Run(realmName+", "+policyName, func(t *testing.T) {
				before := challenges.Load()
				_, err := htTransform(ociURL, policy)
				wantNoServerChoice(t, err, chartErrPrefix+registryStep+tokenRealmWhy, "10.0.0.7", "auth.example", "realm", "/auth")
				wantNoTokenRealmError(t, err)
				if challenges.Load() == before {
					t.Error("the registry sent no challenge: the pull never reached the token realm")
				}
			})
		}

		t.Run(realmName+", with secretValues", func(t *testing.T) {
			before := challenges.Load()
			err := htTransformWithSecretValue(ociURL, "sentinel-value-1")
			if err == nil {
				t.Fatal("the fetch succeeded, want a failure")
			}
			if s := "chart fetch failed: " + registryStep + tokenRealmWhy; !strings.Contains(err.Error(), s) {
				t.Errorf("error = %q, want it to contain %q", err, s)
			}
			for _, s := range []string{"10.0.0.7", "auth.example", "realm", "/auth", fetchErrorMarker, "sentinel-value-1", "withheld"} {
				if strings.Contains(err.Error(), s) {
					t.Errorf("error %q carries %q", err, s)
				}
			}
			wantNoTokenRealmError(t, err)
			if challenges.Load() == before {
				t.Error("the registry sent no challenge: the pull never reached the token realm")
			}
		})
	}
}

// tokenRealmWhy is what a refusal of a registry's token service adds to the
// sentence of the step that failed.
const tokenRealmWhy = ": the registry sends the login to an address, or over a scheme, that is not allowed"

// wantNoTokenRealmError fails when kure's refusal, which holds the library's
// error and what the registry chose, is in err's chain.
func wantNoTokenRealmError(t *testing.T, err error) {
	t.Helper()
	var refused *helm.TokenRealmError
	if errors.As(err, &refused) {
		t.Errorf("the error chain holds kure's refusal: %v", errors.Unwrap(refused))
	}
}

// htTransformWithSecretValue is htTransform for a component that also sets one
// secretValues entry.
func htTransformWithSecretValue(srvURL, secret string) error {
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"helmtemplate": &components.HelmTemplateHandler{}}, nil)
	app := &oam.Application{
		Metadata: oam.Metadata{Name: "shop"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web",
			Type: "helmtemplate",
			Properties: map[string]any{
				"chart":        "testchart",
				"version":      "0.1.0",
				"source":       map[string]any{"url": srvURL},
				"secretValues": map[string]any{"credential": secret},
			},
		}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Policy: &oam.NoopPolicy{}})
	if err != nil {
		return err
	}
	_, err = oam.GenerateApplications(cluster)
	return err
}

// TestHelmTemplate_RefusalOfAnotherPortNamesNoPort pins that a refusal shows the
// author's own host and port or neither: an index on an https server that names a
// plain http archive on another port of the same host name is refused with the
// host-free sentence, since that port is the server's choice.
func TestHelmTemplate_RefusalOfAnotherPortNamesNoPort(t *testing.T) {
	withAllowances(t, true, false)
	archive := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(archive.Close)
	index := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, indexNaming(archive.URL+"/testchart-0.1.0.tgz"))
	}))
	t.Cleanup(index.Close)

	_, err := htTransform(index.URL, &oam.NoopPolicy{})
	if err == nil {
		t.Fatal("a plain http archive was fetched")
	}
	refusalOf(t, err)
	const want = `component "web": helmtemplate "web": rendering chart: chart fetch refused: plain http:// is refused: use https`
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	_, archivePort, _ := net.SplitHostPort(strings.TrimPrefix(archive.URL, "http://"))
	if strings.Contains(err.Error(), archivePort) {
		t.Errorf("error %q carries the archive's port", err)
	}
}

// TestHelmTemplate_TemplateFailureKeepsItsText pins that only a failed fetch is
// replaced: a chart that fails to render says why.
func TestHelmTemplate_TemplateFailureKeepsItsText(t *testing.T) {
	srvURL := startMinimalHelmChartServer(t, "testchart", "0.1.0", map[string]string{"fail.yaml": `{{ fail "boom from the chart" }}`})
	_, err := htTransform(srvURL, &oam.NoopPolicy{})
	if err == nil {
		t.Fatal("the render succeeded, want the chart's failure")
	}
	if !strings.Contains(err.Error(), "boom from the chart") || strings.Contains(err.Error(), "chart fetch failed") {
		t.Errorf("error = %q, want the chart's own text and no fetch sentence", err)
	}
}
