package components_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// A Flux source or HelmRelease that arrives as a finished object is refused,
// under a policy that forbids explicit secrets, for a credential in its address
// as the component of its kind refuses one (go-kure/launcher#2235).

const (
	ffsUser     = "someuser"
	ffsPassword = "hunter2secret"
	ffsHost     = "secret-host.example"
	ffsSuffix   = ", and the environment policy forbids explicit secrets"
)

// ffsSecretRoutes are the routes of a finished object that run the check.
var ffsSecretRoutes = []struct {
	name, prefix string
	build        func(t *testing.T, doc string, policy oam.EnvironmentPolicy) ([]client.Object, error)
}{
	{"manifests", "manifest source: object ", func(_ *testing.T, doc string, policy oam.EnvironmentPolicy) ([]client.Object, error) {
		return mfTransform("manifests", mfInline(doc), policy)
	}},
	{"passthrough", "passthrough: object ", func(t *testing.T, doc string, policy oam.EnvironmentPolicy) ([]client.Object, error) {
		t.Helper()
		return ptTransform(ptObject(t, doc), policy)
	}},
}

func ffsURL(url string) string { return "url: " + url + "\ninterval: 5m\n" }

func ffsRelease(url string) string {
	return "interval: 5m\nchart:\n  kind: OCIRepository\n  spec:\n    url: " + url + "\n    ref:\n      tag: 1.0.0\n"
}

// ffsCases is, per kind, a spec of the given address, an address that carries a
// credential and one that carries none.
var ffsCases = []struct {
	name, apiVersion, kind, field string
	spec                          func(url string) string
	dirty, clean                  string
}{
	{"HelmRepository", rfsSourceV1, "HelmRepository", "helmrepository: url", ffsURL,
		"https://" + ffsUser + ":" + ffsPassword + "@" + ffsHost + "/charts", "https://" + ffsHost + "/charts"},
	{"HelmRepository user only", rfsSourceV1, "HelmRepository", "helmrepository: url", ffsURL,
		"https://" + ffsUser + "@" + ffsHost + "/charts", "https://" + ffsHost + "/charts"},
	{"OCIRepository", rfsSourceV1, "OCIRepository", "ocirepository: url", ffsURL,
		"oci://" + ffsUser + ":" + ffsPassword + "@" + ffsHost + "/charts/app", "oci://" + ffsHost + "/charts/app"},
	{"GitRepository", rfsSourceV1, "GitRepository", "gitrepository: url", ffsURL,
		"https://" + ffsUser + ":" + ffsPassword + "@" + ffsHost + "/team/app.git", "https://" + ffsHost + "/team/app.git"},
	{"GitRepository ssh", rfsSourceV1, "GitRepository", "gitrepository: url", ffsURL,
		"ssh://" + ffsUser + ":" + ffsPassword + "@" + ffsHost + "/team/app.git", "ssh://git@" + ffsHost + "/team/app.git"},
	{"HelmRelease", rfsHelmV2, "HelmRelease", "helmrelease: chart.spec.url", ffsRelease,
		"oci://" + ffsUser + ":" + ffsPassword + "@" + ffsHost + "/charts/app", "oci://" + ffsHost + "/charts/app"},
	{"ResourceSetInputProvider", rfsFluxOpV1, "ResourceSetInputProvider", "resourcesetinputprovider: url",
		func(url string) string { return "type: GitHubPullRequest\nurl: " + url + "\n" },
		"https://" + ffsUser + ":" + ffsPassword + "@" + ffsHost + "/team/app", "https://" + ffsHost + "/team/app"},
}

// ffsNoValue fails where the text of err holds part of the address.
func ffsNoValue(t *testing.T, err error) {
	t.Helper()
	for _, secret := range []string{ffsUser, ffsPassword, ffsHost} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("error %q shows %q of the address", err, secret)
		}
	}
}

func TestFinishedFluxSource_CredentialInAddress(t *testing.T) {
	for _, route := range ffsSecretRoutes {
		for _, c := range ffsCases {
			t.Run(route.name+"/"+c.name, func(t *testing.T) {
				dirty := rfsDoc(c.apiVersion, c.kind, c.spec(c.dirty))
				_, err := route.build(t, dirty, esForbidding())
				rfsWantRefusal(t, err, oam.RefusalExplicitSecret,
					route.prefix+c.kind+` "demo/src": spec: `+c.field+" must not carry a ", ffsSuffix)
				ffsNoValue(t, err)

				objs, err := route.build(t, rfsDoc(c.apiVersion, c.kind, c.spec(c.clean)), esForbidding())
				rawWantBuilt(t, objs, err)

				for name, policy := range map[string]oam.EnvironmentPolicy{
					"allowing":         esPolicy{stubPolicy: &stubPolicy{}, allow: true},
					"no answer":        &stubPolicy{},
					"no policy passed": nil,
				} {
					objs, err := route.build(t, dirty, policy)
					if err != nil || len(objs) != 1 {
						t.Errorf("under the %s policy: %d objects, err %v; want the object", name, len(objs), err)
					}
				}

				// With a registry list too, the secret refusal comes first.
				_, err = route.build(t, dirty, esPolicy{stubPolicy: &stubPolicy{allowedRegistries: []string{rfsAllowed}}})
				rfsWantRefusal(t, err, oam.RefusalExplicitSecret, c.field)
				ffsNoValue(t, err)

				// An address that does not parse cannot be told to hold none.
				unparsed := strings.Replace(c.dirty, ffsHost, ffsHost+" x", 1)
				_, err = route.build(t, rfsDoc(c.apiVersion, c.kind, c.spec(`"`+unparsed+`"`)), esForbidding())
				rfsWantRefusal(t, err, oam.RefusalExplicitSecret, c.field+" is not a valid URL", ffsSuffix)
				ffsNoValue(t, err)
			})
		}
	}
}

// A second spelling of the field is emitted with the object as written, so the
// decode may not drop it.
func TestFinishedFluxSource_CredentialUnderSecondSpelling(t *testing.T) {
	c := ffsCases[0]
	doc := rfsDoc(c.apiVersion, c.kind, "url: "+c.clean+"\nURL: "+c.dirty+"\ninterval: 5m\n")
	for _, route := range ffsSecretRoutes {
		t.Run(route.name, func(t *testing.T) {
			objs, err := route.build(t, doc, esForbidding())
			if err != nil {
				rfsWantRefusal(t, err, oam.RefusalUnreadableObject, "forbids explicit secrets")
				ffsNoValue(t, err)
				return
			}
			if out := fmt.Sprintf("%+v", objs[0]); strings.Contains(out, ffsPassword) {
				t.Errorf("built an object that holds the password: %s", out)
			}
		})
	}
}

func TestFinishedFluxSource_UnreadVersionUnderSecretRule(t *testing.T) {
	for _, route := range ffsSecretRoutes {
		for _, k := range rfsKinds {
			if k.kind == "Bucket" {
				continue
			}
			t.Run(route.name+"/"+k.kind, func(t *testing.T) {
				doc := rfsDoc(k.oldVersion, k.kind, k.spec(rfsAllowed))
				_, err := route.build(t, doc, esForbidding())
				rfsWantRefusal(t, err, oam.RefusalUnreadableObject, k.oldVersion, "forbids explicit secrets")
				objs, err := route.build(t, doc, &stubPolicy{})
				rawWantBuilt(t, objs, err)
			})
		}
	}
}

// Releases Flux accepts, with a clean address or none, build under the secret
// rule: what `values` holds is free-form and not read.
func TestFinishedFluxSource_HelmReleaseBuildsUnderSecretRule(t *testing.T) {
	chartRef := "interval: 5m\nchartRef:\n  kind: OCIRepository\n  name: app\n"
	for name, spec := range map[string]string{
		"chartRef without chart":   chartRef,
		"keys differing in case":   chartRef + "values:\n  replicas: 1\n  Replicas: 2\n",
		"nested null":              chartRef + "values:\n  outer:\n    inner: null\n",
		"chart from an OCI source": ffsRelease("oci://" + ffsHost + "/charts/app"),
		"chart of a source": "interval: 5m\nchart:\n  spec:\n    chart: app\n    sourceRef:\n" +
			"      kind: HelmRepository\n      name: charts\n",
	} {
		for _, route := range ffsSecretRoutes {
			t.Run(route.name+"/"+name, func(t *testing.T) {
				objs, err := route.build(t, rfsDoc(rfsHelmV2, "HelmRelease", spec), esForbidding())
				rawWantBuilt(t, objs, err)
			})
		}
	}
}

// A null inside a list in free-form content builds, and the object keeps it.
func TestFinishedFluxSource_FreeFormContentKept(t *testing.T) {
	for _, c := range []struct{ apiVersion, kind, spec, field string }{
		{rfsHelmV2, "HelmRelease", "interval: 5m\nchartRef:\n  kind: OCIRepository\n  name: app\n", "values"},
		{rfsFluxOpV1, "ResourceSetInputProvider", "type: Static\n", "defaultValues"},
	} {
		for _, route := range ffsSecretRoutes {
			t.Run(route.name+"/"+c.kind, func(t *testing.T) {
				doc := rfsDoc(c.apiVersion, c.kind, c.spec+c.field+":\n  items: [a, null, b]\n")
				objs, err := route.build(t, doc, esForbidding())
				rawWantBuilt(t, objs, err)
				data, err := json.Marshal(objs[0])
				if err != nil {
					t.Fatal(err)
				}
				if want := `"` + c.field + `":{"items":["a",null,"b"]}`; !strings.Contains(string(data), want) {
					t.Errorf("object %s lacks %s", data, want)
				}
			})
		}
	}
}

// chart.spec.url is read under any chart kind: the object carries it.
func TestFinishedFluxSource_HelmReleaseURLUnderAnotherChartKind(t *testing.T) {
	spec := strings.Replace(ffsRelease(ffsCases[5].dirty), "kind: OCIRepository", "kind: HelmChart", 1)
	for _, route := range ffsSecretRoutes {
		t.Run(route.name, func(t *testing.T) {
			_, err := route.build(t, rfsDoc(rfsHelmV2, "HelmRelease", spec), esForbidding())
			rfsWantRefusal(t, err, oam.RefusalExplicitSecret, "helmrelease: chart.spec.url")
			ffsNoValue(t, err)
		})
	}
}
