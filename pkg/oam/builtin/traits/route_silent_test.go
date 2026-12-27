package traits_test

import (
	"slices"
	"strings"
	"testing"

	networkingv1 "k8s.io/api/networking/v1"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// go-kure/launcher#2131: a route that goes past the host names its class states
// says so in the build, by a report line or a refusal.

const (
	aliasKey         = "nginx.ingress.kubernetes.io/server-alias"
	clusterIssuerKey = "cert-manager.io/cluster-issuer"
)

// silentRoute transforms one component with a route trait and returns the report
// lines and the annotations of the Ingress, nil where there is none.
func silentRoute(classes []oam.ClusterClass, traitType string, props obj) ([]string, map[string]string, error) {
	props["serviceName"], props["servicePort"] = "svc", 80
	tr := oam.NewTransformer(map[string]oam.ComponentHandler{"deployment": &components.DeploymentHandler{}}, nil)
	tr.RegisterBuiltinTrait("httproute", &traits.HTTPRouteHandler{})
	tr.RegisterBuiltinTrait("ingress", &traits.IngressHandler{})
	tr.RegisterBuiltinTraitLowering(traits.ExposeRule{})
	var warnings []string
	tr.SetWarningHandler(func(line string) { warnings = append(warnings, line) })
	cluster, err := tr.Transform(&oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "a", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "deployment",
			Properties: obj{"template": obj{"spec": obj{"containers": list{obj{"name": "c", "image": "nginx:1.25"}}}}},
			Traits:     []oam.Trait{{Type: traitType, Properties: props}},
		}}},
	}, oam.TransformContext{Namespace: "default", Classes: classes})
	if err != nil {
		return nil, nil, err
	}
	var annotations map[string]string
	for _, a := range cluster.Node.Bundle.Applications {
		objs, err := a.Generate()
		if err != nil {
			return nil, nil, err
		}
		for _, o := range objs {
			if ingress, ok := (*o).(*networkingv1.Ingress); ok {
				annotations = ingress.Annotations
			}
		}
	}
	return warnings, annotations, nil
}

// hostClasses is one Gateway or IngressClass, the default, stating hostnames.
func hostClasses(classes []oam.ClusterClass, hostnames ...string) []oam.ClusterClass {
	classes[0].Hostnames = hostnames
	return classes
}

func withIssuer(classes []oam.ClusterClass) []oam.ClusterClass {
	return append(classes, oam.ClusterClass{
		Name: "letsencrypt", Type: "cert-manager.io/v1/ClusterIssuer", Default: true, Serves: []string{"public"},
	})
}

func TestRouteWithoutHostNameIsReported(t *testing.T) {
	const end = ` and the route names none, so its host names are not limited to them`
	for _, traitType := range []string{"httproute", "expose"} {
		for _, tc := range []struct {
			name   string
			class  []string
			props  obj
			stated string // the hostnames the report line names; "" is no line
		}{
			{"no host name", []string{"*.example.com"}, obj{"rules": list{obj{}}}, "*.example.com"},
			// An empty entry names no host: the class still restricts.
			{"an empty entry", []string{"", "*.example.com"}, obj{"rules": list{obj{}}}, ", *.example.com"},
			{"a host name", []string{"*.example.com"}, obj{"rules": list{obj{}}, "hostnames": list{"app.example.com"}}, ""},
			{"a class of every host", []string{"*"}, obj{"rules": list{obj{}}}, ""},
			{"a class of no hostnames", nil, obj{"rules": list{obj{}}}, ""},
		} {
			t.Run(traitType+"/"+tc.name, func(t *testing.T) {
				warnings, _, err := silentRoute(hostClasses(gatewayClasses(), tc.class...), traitType, tc.props)
				if err != nil {
					t.Fatal(err)
				}
				want := `component "web" trait "` + traitType + `": the class "office" states hostnames (` + tc.stated + `)` + end
				reported := slices.ContainsFunc(warnings, func(w string) bool { return strings.Contains(w, "route names none") })
				switch {
				case tc.stated == "" && reported:
					t.Errorf("reported, want no line; report:\n%q", warnings)
				case tc.stated != "" && !slices.Contains(warnings, want):
					t.Errorf("report:\n%q\nwant the line %q", warnings, want)
				}
			})
		}
	}
}

// appRules is the rules of an ingress trait for app.example.com.
func appRules() list {
	return list{obj{"host": "app.example.com", "paths": list{obj{}}}}
}

// aliasRoute is a route on app.example.com with the server-alias annotation.
func aliasRoute(traitType, alias string) obj {
	props := obj{"annotations": obj{aliasKey: alias}}
	if traitType == "expose" {
		props["hostnames"] = list{"app.example.com"}
	} else {
		props["rules"] = appRules()
	}
	return props
}

func TestServerAliasOutsideClassHostnamesIsRefused(t *testing.T) {
	outside := func(host string) string {
		return `host "` + host + `" is not one the class "nginx" accepts (hostnames: *.example.com); ` +
			`written in annotation ` + aliasKey
	}
	pattern := func(name string) string {
		return `server name "` + name + `" of annotation ` + aliasKey + ` is a pattern, which cannot be compared ` +
			`with the host names of the class "nginx" (hostnames: *.example.com)`
	}
	for _, traitType := range []string{"ingress", "expose"} {
		for _, tc := range []struct {
			alias string
			class []string
			want  string // "" is accepted
		}{
			{"api.example.com, web.other.org", []string{"*.example.com"}, outside("web.other.org")},
			{"*.other.net", []string{"*.example.com"}, outside("*.other.net")},
			{`~^www\d+\.example\.com$`, []string{"*.example.com"}, pattern(`~^www\\d+\\.example\\.com$`)},
			// It ends as a host of the class does, and matches any host.
			{"~.*.example.com", []string{"*.example.com"}, pattern("~.*.example.com")},
			{"www.example.*", []string{"*.example.com"}, pattern("www.example.*")},
			{" api.example.com ,, *.example.com,", []string{"*.example.com"}, ""},
			{"~.*", []string{"*"}, ""},
			{"web.other.org", nil, ""},
			// An empty entry names no host: the class still restricts.
			{"web.other.org", []string{"", "*.example.com"}, `host "web.other.org" is not one the class "nginx" accepts`},
			// ".name" is nginx for name and every name below it.
			{".example.com", []string{"example.com", "*.example.com"}, ""},
			// The refusal names what the author wrote beside the host it stands for.
			{".example.com", []string{"*.example.com"}, outside("example.com") + ` as ".example.com"`},
			{".example.com", []string{"example.com", "app.example.com"}, `host "*.example.com" is not one the class "nginx" accepts ` +
				`(hostnames: example.com, app.example.com); written in annotation ` + aliasKey + ` as ".example.com"`},
		} {
			t.Run(traitType+"/"+tc.alias, func(t *testing.T) {
				classes := hostClasses(ingressClasses(), tc.class...)
				_, annotations, err := silentRoute(classes, traitType, aliasRoute(traitType, tc.alias))
				switch {
				case tc.want == "" && err != nil:
					t.Fatal(err)
				case tc.want == "" && annotations[aliasKey] != tc.alias:
					t.Errorf("annotation = %q, want %q as written", annotations[aliasKey], tc.alias)
				case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
					t.Errorf("error = %v\nwant it to contain %s", err, tc.want)
				case tc.want != "":
					var refusal *errors.ValidationError
					if !errors.As(err, &refusal) || refusal.Field != "annotations."+aliasKey {
						t.Errorf("error = %#v\nwant the field annotations.%s", err, aliasKey)
					}
				}
			})
		}
	}
}

func TestIssuerAnnotationBesidePlatformIssuerIsRefused(t *testing.T) {
	for _, key := range []string{"cert-manager.io/issuer", "cert-manager.io/issuer-kind", "cert-manager.io/issuer-group"} {
		t.Run(key, func(t *testing.T) {
			props := func() obj {
				return obj{"hostnames": list{"app.example.com"}, "annotations": obj{key: "mine"}}
			}
			_, _, err := silentRoute(withIssuer(ingressClasses()), "expose", props())
			want := "annotation " + key + " cannot stand beside " + clusterIssuerKey
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v\nwant it to contain %s", err, want)
			}

			// No ClusterIssuer class: the author's annotation is the only one.
			_, annotations, err := silentRoute(ingressClasses(), "expose", props())
			if err != nil {
				t.Fatal(err)
			}
			if annotations[key] != "mine" || annotations[clusterIssuerKey] != "" {
				t.Errorf("annotations = %v, want the author's alone", annotations)
			}

			// A plain ingress trait asks no platform issuer.
			_, annotations, err = silentRoute(withIssuer(ingressClasses()), "ingress",
				obj{"rules": appRules(), "annotations": obj{key: "mine"}})
			if err != nil {
				t.Fatal(err)
			}
			if annotations[key] != "mine" || annotations[clusterIssuerKey] != "" {
				t.Errorf("annotations = %v, want the author's alone", annotations)
			}
		})
	}
}
