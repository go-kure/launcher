package components

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// fetchPolicy is the policy a url fetch reads: its allowed registries, its
// internal hosts and its content source.
type fetchPolicy struct {
	oam.NoopPolicy
	allowed  []string
	internal []string
	src      oam.ContentSource
}

func (p *fetchPolicy) AllowedRegistries() []string      { return p.allowed }
func (p *fetchPolicy) InternalSourceHosts() []string    { return p.internal }
func (p *fetchPolicy) ContentSource() oam.ContentSource { return p.src }

// sumOf is the digest of body in the form the digest property takes.
func sumOf(body string) string {
	sum := sha256.Sum256([]byte(body))
	return "sha256:" + hex.EncodeToString(sum[:])
}

var otherDigest = sumOf("some other file")

type configHandler interface {
	ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error)
	PropertySchema() map[string]oam.PropertySchema
}

func digestKinds() map[string]configHandler {
	return map[string]configHandler{"crd": &CRDHandler{}, "manifests": &ManifestsHandler{}}
}

// buildSource reads a component of kind with props, applies policy when there is
// one, and generates.
func buildSource(kind string, props map[string]any, policy oam.EnvironmentPolicy) ([]*client.Object, error) {
	cfg, err := digestKinds()[kind].ToApplicationConfig(&oam.Component{Name: "c", Type: kind, Properties: props}, "ns")
	if err != nil {
		return nil, err
	}
	if policy != nil {
		if err := cfg.(oam.Enforceable).ApplyPolicy(policy); err != nil {
			return nil, err
		}
	}
	return cfg.Generate(nil)
}

// bodyServer serves body for every path.
func bodyServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func wantMismatch(t *testing.T, err error, rawURL, got, want string) {
	t.Helper()
	if !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("error = %v, want ErrDigestMismatch", err)
	}
	if errors.Is(err, ErrDigestMalformed) {
		t.Errorf("error %v is ErrDigestMalformed too", err)
	}
	for _, part := range []string{`fetch "` + rawURL + `"`, got, want} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error = %q, want it to contain %q", err, part)
		}
	}
	for _, secret := range []string{"s3cr3t", "/download"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q repeats the url beyond scheme and host", err)
		}
	}
}

func TestManifestDigest_FetchedBytes(t *testing.T) {
	srv := crdServer(t)
	rawURL := srv.URL + "/download/x.yaml?sig=s3cr3t"
	for kind := range digestKinds() {
		t.Run(kind, func(t *testing.T) {
			objs, err := buildSource(kind, map[string]any{"url": rawURL, "digest": sumOf(crdYAML)}, nil)
			if err != nil || len(objs) != 1 {
				t.Fatalf("right digest: %d objects, %v", len(objs), err)
			}

			src := &fakeSource{}
			_, err = buildSource(kind, map[string]any{"url": rawURL, "digest": otherDigest}, &fetchPolicy{src: src})
			wantMismatch(t, err, srv.URL, sumOf(crdYAML), otherDigest)
			if len(src.stored) != 0 {
				t.Errorf("Store calls = %d after a mismatch, want 0", len(src.stored))
			}
		})
	}
}

func TestManifestDigest_StoredCopy(t *testing.T) {
	stale := strings.Replace(crdYAML, "kind: CustomResourceDefinition", "kind: CustomResourceDefinition # stale", 1)
	for kind := range digestKinds() {
		t.Run(kind+"/right digest is served with the host closed", func(t *testing.T) {
			srv := crdServer(t)
			src := &fakeSource{copies: map[string]oam.Content{srv.URL: {Data: []byte(crdYAML), Hosts: []string{hostOf(srv.URL)}}}}
			srv.Close()
			objs, err := buildSource(kind, map[string]any{"url": srv.URL, "digest": sumOf(crdYAML)}, &fetchPolicy{src: src})
			if err != nil || len(objs) != 1 {
				t.Fatalf("%d objects, %v", len(objs), err)
			}
		})
		t.Run(kind+"/another digest is a miss", func(t *testing.T) {
			srv := crdServer(t)
			src := &fakeSource{copies: map[string]oam.Content{srv.URL: {Data: []byte(stale), Hosts: []string{hostOf(srv.URL)}}}}
			objs, err := buildSource(kind, map[string]any{"url": srv.URL, "digest": sumOf(crdYAML)}, &fetchPolicy{src: src})
			if err != nil || len(objs) != 1 {
				t.Fatalf("%d objects, %v", len(objs), err)
			}
			if len(src.stored) != 1 || string(src.stored[0].Data) != crdYAML {
				t.Errorf("Store calls = %d, want the fetched file stored once", len(src.stored))
			}
			want := oam.ContentKey{Kind: "url", URL: srv.URL}
			if len(src.looked) != 1 || src.looked[0] != want {
				t.Errorf("Lookup keys = %+v, want %+v: the key of a url carries no digest", src.looked, want)
			}
		})
	}
}

func TestManifestDigest_AfterARedirect(t *testing.T) {
	dest := crdServer(t)
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, dest.URL, http.StatusFound)
	}))
	defer redir.Close()
	for kind := range digestKinds() {
		t.Run(kind, func(t *testing.T) {
			if _, err := buildSource(kind, map[string]any{"url": redir.URL, "digest": sumOf(crdYAML)}, nil); err != nil {
				t.Fatalf("right digest: %v", err)
			}
			_, err := buildSource(kind, map[string]any{"url": redir.URL, "digest": otherDigest}, nil)
			wantMismatch(t, err, redir.URL, sumOf(crdYAML), otherDigest)
		})
	}
}

// The digest is checked before the bytes are parsed.
func TestManifestDigest_BeforeTheParse(t *testing.T) {
	const notYAML = "kind: [unclosed"
	srv := bodyServer(t, notYAML)
	for kind := range digestKinds() {
		t.Run(kind, func(t *testing.T) {
			_, err := buildSource(kind, map[string]any{"url": srv.URL, "digest": otherDigest}, nil)
			wantMismatch(t, err, srv.URL, sumOf(notYAML), otherDigest)
			if strings.Contains(err.Error(), "parse manifests") {
				t.Errorf("error %q reports the parse", err)
			}
		})
	}
}

func TestManifestDigest_RefusedWhenTheComponentIsRead(t *testing.T) {
	const url = "https://example.com/m.yaml"
	sum := sumOf(crdYAML)
	for name, tc := range map[string]struct {
		props     map[string]any
		want      string
		malformed bool
	}{
		"without url":   {props: map[string]any{"digest": sum}, want: "digest is only valid with url"},
		"beside inline": {props: map[string]any{"inline": crdYAML, "digest": sum}, want: "digest is only valid with url"},
		"empty":         {props: map[string]any{"url": url, "digest": ""}, want: "64 lowercase hex digits", malformed: true},
		"short":         {props: map[string]any{"url": url, "digest": "sha256:abc"}, want: "64 lowercase hex digits", malformed: true},
		"upper case":    {props: map[string]any{"url": url, "digest": "sha256:" + strings.ToUpper(sum[len("sha256:"):])}, want: "64 lowercase hex digits", malformed: true},
		"no prefix":     {props: map[string]any{"url": url, "digest": sum[len("sha256:"):]}, want: "64 lowercase hex digits", malformed: true},
		"sha512":        {props: map[string]any{"url": url, "digest": "sha512:" + strings.Repeat("a", 128)}, want: "64 lowercase hex digits", malformed: true},
		"not a string":  {props: map[string]any{"url": url, "digest": 7}, want: "must be a string", malformed: true},
	} {
		for kind := range digestKinds() {
			t.Run(kind+"/"+name, func(t *testing.T) {
				_, err := digestKinds()[kind].ToApplicationConfig(&oam.Component{Name: "c", Type: kind, Properties: tc.props}, "ns")
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("error = %v, want it to contain %q", err, tc.want)
				}
				if got := errors.Is(err, ErrDigestMalformed); got != tc.malformed {
					t.Errorf("errors.Is(%v, ErrDigestMalformed) = %v, want %v", err, got, tc.malformed)
				}
				if errors.Is(err, ErrDigestMismatch) {
					t.Errorf("error %v is ErrDigestMismatch", err)
				}
			})
		}
	}
}

// An explicit null digest reads as left out, beside url and beside inline.
func TestManifestDigest_NullReadsAsOmitted(t *testing.T) {
	for name, props := range map[string]map[string]any{
		"url":    {"url": "https://example.com/m.yaml", "digest": nil},
		"inline": {"inline": crdYAML, "digest": nil},
	} {
		s, err := parseManifestSource(props)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if s.digest != "" {
			t.Errorf("%s: digest = %q, want none", name, s.digest)
		}
	}
}

// The schema states that digest goes with url.
func TestManifestDigest_Schema(t *testing.T) {
	for kind, handler := range digestKinds() {
		schema := handler.PropertySchema()
		if schema["digest"].Type != oam.PropertyTypeString || schema["digest"].Description == "" {
			t.Errorf("%s: digest = %+v, want a described string", kind, schema["digest"])
		}
		if when := schema["url"].RequiredWhen; when == nil || *when != (oam.RequiredWhen{Key: "digest"}) {
			t.Errorf("%s: url.requiredWhen = %+v, want key digest", kind, when)
		}
	}
}

// scribblingSource overwrites what it is handed to store.
type scribblingSource struct{ fakeSource }

func (s *scribblingSource) Store(_ context.Context, _ oam.ContentKey, c oam.Content) error {
	for i := range c.Data {
		c.Data[i] = '#'
	}
	return nil
}

// The source and the caller each hold their own bytes: what one writes into its
// slice reaches neither the other nor what was checked against the digest.
func TestFetchManifestURL_PrivateCopies(t *testing.T) {
	ctx := context.Background()
	srv := crdServer(t)

	got, err := FetchManifestURL(ctx, srv.URL, sumOf(crdYAML), &fetchPolicy{src: &scribblingSource{}})
	if err != nil || string(got) != crdYAML {
		t.Errorf("after a Store that writes into its bytes: %q, %v", got, err)
	}

	stored := []byte(crdYAML)
	src := &fakeSource{copies: map[string]oam.Content{srv.URL: {Data: stored, Hosts: []string{hostOf(srv.URL)}}}}
	got, err = FetchManifestURL(ctx, srv.URL, sumOf(crdYAML), &fetchPolicy{src: src})
	if err != nil {
		t.Fatalf("stored copy: %v", err)
	}
	got[0] = '#'
	if string(stored) != crdYAML {
		t.Error("writing into the returned bytes changed the source's copy")
	}
}

// A stored copy over the size cap is dropped by its length, before it is copied.
func TestFetchManifestURL_OversizedCopyIsNotCopied(t *testing.T) {
	const size = 64 << 20
	srv := crdServer(t)
	src := &fakeSource{copies: map[string]oam.Content{srv.URL: {Data: make([]byte, size), Hosts: []string{hostOf(srv.URL)}}}}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got, err := FetchManifestURL(context.Background(), srv.URL, "", &fetchPolicy{src: src})
	runtime.ReadMemStats(&after)
	if err != nil || string(got) != crdYAML {
		t.Fatalf("%d bytes, %v, want the fetched file", len(got), err)
	}
	if n := after.TotalAlloc - before.TotalAlloc; n >= size/2 {
		t.Errorf("the call allocated %d bytes for a copy it discards", n)
	}
}

// A value that is not a digest is not repeated: it may be a url pasted there.
func TestManifestDigest_MalformedValueIsNotShown(t *testing.T) {
	const pasted = "https://files.example.com/download/x.yaml?sig=s3cr3t"
	_, direct := FetchManifestURL(context.Background(), "https://files.example.com/x.yaml", pasted, nil)
	_, built := buildSource("crd", map[string]any{"url": "https://files.example.com/x.yaml", "digest": pasted}, nil)
	for _, err := range []error{direct, built} {
		if !errors.Is(err, ErrDigestMalformed) {
			t.Fatalf("error = %v, want ErrDigestMalformed", err)
		}
		if strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "download") {
			t.Errorf("error %q repeats the value", err)
		}
	}
}

func TestFetchManifestURL(t *testing.T) {
	const notYAML = "kind: [unclosed"
	ctx := context.Background()

	t.Run("no policy, bytes returned unparsed", func(t *testing.T) {
		srv := bodyServer(t, notYAML)
		for _, digest := range []string{"", sumOf(notYAML)} {
			got, err := FetchManifestURL(ctx, srv.URL, digest, nil)
			if err != nil || string(got) != notYAML {
				t.Errorf("digest %q: %q, %v", digest, got, err)
			}
		}
	})

	t.Run("another digest", func(t *testing.T) {
		srv := crdServer(t)
		src := &fakeSource{}
		got, err := FetchManifestURL(ctx, srv.URL, otherDigest, &fetchPolicy{src: src})
		wantMismatch(t, err, srv.URL, sumOf(crdYAML), otherDigest)
		if got != nil || len(src.stored) != 0 {
			t.Errorf("returned %d bytes and stored %d times after a mismatch", len(got), len(src.stored))
		}
	})

	t.Run("malformed digest is refused before any request", func(t *testing.T) {
		srv, hits := countingServer(t)
		_, err := FetchManifestURL(ctx, srv.URL, "sha256:abc", nil)
		if !errors.Is(err, ErrDigestMalformed) || errors.Is(err, ErrDigestMismatch) {
			t.Errorf("error = %v, want ErrDigestMalformed alone", err)
		}
		if n := hits.Load(); n != 0 {
			t.Errorf("the server saw %d requests, want none", n)
		}
	})

	t.Run("allowed registries", func(t *testing.T) {
		srv, hits := countingServer(t)
		_, err := FetchManifestURL(ctx, srv.URL, sumOf(crdYAML), &fetchPolicy{allowed: []string{"trusted.example.com"}})
		registryRefusalOf(t, err)
		if errors.Is(err, ErrDigestMismatch) || errors.Is(err, ErrDigestMalformed) {
			t.Errorf("a policy refusal %v matches a digest error", err)
		}
		if n := hits.Load(); n != 0 {
			t.Errorf("the server saw %d requests, want none", n)
		}
	})

	t.Run("internal hosts", func(t *testing.T) {
		realAddressCheck(t)
		srv, _ := countingServer(t)
		_, err := FetchManifestURL(ctx, srv.URL, "", nil)
		registryRefusalOf(t, err)
		if _, err := FetchManifestURL(ctx, srv.URL, "", &fetchPolicy{internal: []string{"127.0.0.1"}}); err != nil {
			t.Errorf("a named host was refused: %v", err)
		}
	})

	t.Run("content source", func(t *testing.T) {
		srv := crdServer(t)
		src := &fakeSource{}
		policy := &fetchPolicy{src: src}
		if _, err := FetchManifestURL(ctx, srv.URL, sumOf(crdYAML), policy); err != nil {
			t.Fatalf("fetch: %v", err)
		}
		if len(src.stored) != 1 {
			t.Fatalf("Store calls = %d, want 1", len(src.stored))
		}
		src.copies = map[string]oam.Content{srv.URL: src.stored[0]}
		srv.Close()
		got, err := FetchManifestURL(ctx, srv.URL, sumOf(crdYAML), policy)
		if err != nil || string(got) != crdYAML {
			t.Errorf("stored copy with the host closed: %d bytes, %v", len(got), err)
		}
	})

	t.Run("a failed download matches neither error", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()
		_, direct := FetchManifestURL(ctx, srv.URL, otherDigest, nil)
		_, built := buildSource("manifests", map[string]any{"url": srv.URL, "digest": otherDigest}, nil)
		for _, err := range []error{direct, built} {
			if err == nil || errors.Is(err, ErrDigestMismatch) || errors.Is(err, ErrDigestMalformed) {
				t.Errorf("error = %v, want a download error that matches neither", err)
			}
		}
	})
}
