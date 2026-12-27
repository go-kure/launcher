package components_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// A Flux source or HelmRelease that arrives as a finished object is held to the
// allowed registries as the component of its kind is (go-kure/launcher#2234).

const (
	rfsAllowed = "registry.example"
	rfsDenied  = "denied.example"

	rfsSourceV1 = "source.toolkit.fluxcd.io/v1"
	rfsHelmV2   = "helm.toolkit.fluxcd.io/v2"
	rfsFluxOpV1 = "fluxcd.controlplane.io/v1"
)

// rfsDoc is one object named src in namespace demo with the given spec.
func rfsDoc(apiVersion, kind, spec string) string {
	return fmt.Sprintf("apiVersion: %s\nkind: %s\nmetadata:\n  name: src\n  namespace: demo\nspec:\n%s", apiVersion, kind, htIndent(spec, "  "))
}

// rfsKinds is, for each kind whose address is checked, its apiVersion, a
// version this build does not read it in, its spec with the given host, and the
// field a refusal names.
var rfsKinds = []struct {
	kind, apiVersion, oldVersion string
	spec                         func(host string) string
	field                        string
}{
	{"HelmRepository", rfsSourceV1, "source.toolkit.fluxcd.io/v1beta2", func(h string) string {
		return "url: https://" + h + "/charts\ninterval: 5m\n"
	}, "helmrepository: url"},
	{"OCIRepository", rfsSourceV1, "source.toolkit.fluxcd.io/v1beta2", func(h string) string {
		return "url: oci://" + h + "/charts/app\ninterval: 5m\n"
	}, "ocirepository: url"},
	{"GitRepository", rfsSourceV1, "source.toolkit.fluxcd.io/v1beta2", func(h string) string {
		return "url: https://" + h + "/team/app.git\ninterval: 5m\n"
	}, "gitrepository: url"},
	{"Bucket", rfsSourceV1, "source.toolkit.fluxcd.io/v1beta2", func(h string) string {
		return "endpoint: " + h + "\nbucketName: artifacts\ninterval: 5m\n"
	}, "bucket: endpoint"},
	{"HelmRelease", rfsHelmV2, "helm.toolkit.fluxcd.io/v2beta2", func(h string) string {
		return "interval: 5m\nchart:\n  kind: OCIRepository\n  spec:\n    url: oci://" + h + "/charts/app\n    ref:\n      tag: 1.0.0\n"
	}, "helmrelease: chart.spec.url"},
	{"ResourceSetInputProvider", rfsFluxOpV1, "fluxcd.controlplane.io/v1alpha1", func(h string) string {
		return "type: GitHubPullRequest\nurl: https://" + h + "/team/app\n"
	}, "resourcesetinputprovider: url"},
}

// rfsRoutes are the three ways a finished object reaches a build. allowed is
// the allowed registries of the policy; the chart route adds its own chart
// server to a list that is not empty, so that the chart itself is fetched.
var rfsRoutes = []struct {
	name, prefix string
	build        func(t *testing.T, doc string, allowed []string) error
}{
	{"chart", "helmtemplate: rendered ", func(t *testing.T, doc string, allowed []string) error {
		t.Helper()
		srvURL := startMinimalHelmChartServer(t, "testchart", "0.1.0", map[string]string{"src.yaml": doc})
		if len(allowed) > 0 {
			allowed = append(slices.Clone(allowed), htServerHost(t, srvURL))
		}
		_, err := htTransform(srvURL, &stubPolicy{allowedRegistries: allowed})
		return err
	}},
	{"manifests", "manifest source: object ", func(t *testing.T, doc string, allowed []string) error {
		t.Helper()
		_, err := mfTransform("manifests", mfInline(doc), &stubPolicy{allowedRegistries: allowed})
		return err
	}},
	{"passthrough", "passthrough: object ", func(t *testing.T, doc string, allowed []string) error {
		t.Helper()
		_, err := ptTransform(ptObject(t, doc), &stubPolicy{allowedRegistries: allowed})
		return err
	}},
}

// rfsWantRefusal fails unless err is a policy refusal of class whose text holds
// every fragment.
func rfsWantRefusal(t *testing.T, err error, class oam.RefusalClass, fragments ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("built, want a policy refusal")
	}
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) || refusal.Class != class {
		t.Fatalf("err = %v, want a policy refusal of class %q", err, class)
	}
	for _, f := range fragments {
		if !strings.Contains(err.Error(), f) {
			t.Errorf("error %q lacks %q", err, f)
		}
	}
}

func TestRenderedFluxSource_HeldToAllowedRegistries(t *testing.T) {
	list := []string{rfsAllowed}
	for _, route := range rfsRoutes {
		for _, k := range rfsKinds {
			t.Run(route.name+"/"+k.kind, func(t *testing.T) {
				denied := rfsDoc(k.apiVersion, k.kind, k.spec(rfsDenied))
				rfsWantRefusal(t, route.build(t, denied, list), oam.RefusalRegistry,
					route.prefix, k.kind, "src", k.field, "not in allowed registries", rfsDenied)
				if err := route.build(t, rfsDoc(k.apiVersion, k.kind, k.spec(rfsAllowed)), list); err != nil {
					t.Errorf("an allowed host: %v", err)
				}
				if err := route.build(t, denied, nil); err != nil {
					t.Errorf("no allowed registries: %v", err)
				}
			})
		}
	}
}

func TestRenderedFluxSource_CredentialsNotShown(t *testing.T) {
	for _, route := range rfsRoutes {
		for _, k := range rfsKinds {
			t.Run(route.name+"/"+k.kind, func(t *testing.T) {
				doc := rfsDoc(k.apiVersion, k.kind, k.spec("someuser:hunter2secret@"+rfsDenied))
				err := route.build(t, doc, []string{rfsAllowed})
				rfsWantRefusal(t, err, oam.RefusalRegistry, k.field)
				for _, secret := range []string{"someuser", "hunter2secret"} {
					if strings.Contains(err.Error(), secret) {
						t.Errorf("error %q shows %q of the address", err, secret)
					}
				}
			})
		}
	}
}

func TestRenderedFluxSource_UnreadVersionIsRefused(t *testing.T) {
	for _, route := range rfsRoutes {
		for _, k := range rfsKinds {
			t.Run(route.name+"/"+k.kind, func(t *testing.T) {
				doc := rfsDoc(k.oldVersion, k.kind, k.spec(rfsAllowed))
				rfsWantRefusal(t, route.build(t, doc, []string{rfsAllowed}), oam.RefusalUnreadableObject,
					route.prefix, k.kind, k.oldVersion, "cannot be checked against the allowed registries")
				if err := route.build(t, doc, nil); err != nil {
					t.Errorf("no allowed registries: %v", err)
				}
			})
		}
	}
}

// An object that sets a field its Go type does not declare is emitted as it was
// written, not as its Go type, and is checked all the same.
func TestRenderedFluxSource_UndeclaredFieldDoesNotHideTheAddress(t *testing.T) {
	doc := rfsDoc(rfsSourceV1, "HelmRepository", "url: https://"+rfsDenied+"/charts\nnotAField: true\n")
	for _, route := range rfsRoutes[:2] {
		t.Run(route.name, func(t *testing.T) {
			rfsWantRefusal(t, route.build(t, doc, []string{rfsAllowed}), oam.RefusalRegistry,
				"helmrepository: url", rfsDenied)
		})
	}
}

func TestRenderedFluxSource_SameCasesAsTheComponent(t *testing.T) {
	for _, tc := range []struct {
		name, apiVersion, kind, spec string
		want                         []string
	}{
		{"bucket of provider gcp is held to the GCS host", rfsSourceV1, "Bucket",
			"provider: gcp\nendpoint: " + rfsAllowed + "\nbucketName: artifacts\n",
			[]string{"bucket: provider gcp", "storage.googleapis.com"}},
		{"bucket on an Amazon S3 host", rfsSourceV1, "Bucket",
			"endpoint: s3.amazonaws.com\nbucketName: artifacts\n",
			[]string{"bucket: endpoint", "Amazon S3"}},
		{"oci url naming no registry", rfsSourceV1, "OCIRepository",
			"url: oci://charts\n",
			[]string{"ocirepository: url"}},
		{"address written as URL is not read", rfsSourceV1, "HelmRepository",
			"URL: https://" + rfsAllowed + "/charts\n",
			[]string{"helmrepository: url"}},
		{"provider with no url", rfsFluxOpV1, "ResourceSetInputProvider",
			"type: Static\n", nil},
		{"release of an existing source", rfsHelmV2, "HelmRelease",
			"interval: 5m\nchartRef:\n  kind: OCIRepository\n  name: app\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := rfsRoutes[1]
			err := route.build(t, rfsDoc(tc.apiVersion, tc.kind, tc.spec), []string{rfsAllowed})
			if tc.want == nil {
				if err != nil {
					t.Fatalf("want it to build: %v", err)
				}
				return
			}
			rfsWantRefusal(t, err, oam.RefusalRegistry, tc.want...)
		})
	}
}

func TestRenderedFluxSource_ManifestsURLSource(t *testing.T) {
	srv, _ := mfServe(t, rfsDoc(rfsSourceV1, "GitRepository", "url: https://"+rfsDenied+"/team/app.git\n"))
	allowed := &stubPolicy{allowedRegistries: []string{htServerHost(t, srv.URL)}}
	_, err := mfTransform("manifests", map[string]any{"url": srv.URL}, allowed)
	rfsWantRefusal(t, err, oam.RefusalRegistry, "gitrepository: url", rfsDenied)
}
