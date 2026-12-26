package kurel

import (
	"slices"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// These tests pin what a sign-in and the HTTPS redirect ask of the `controller`
// of an IngressClass class (go-kure/launcher#2168).

const (
	signInNoController = `    - {name: nginx, type: networking.k8s.io/v1/IngressClass, default: true, auth: {url: "https://a.example.com/auth"}}
`
	signInRefusal = `spec.classes[0].auth: the class "nginx" names no controller that launcher can sign in with; ` +
		"if it runs ingress-nginx, state controller: ingress-nginx, else leave auth out"
)

// A sign-in under a class that names no controller would leave the application
// open, so a profile with such a class is refused, also where no application
// signs in.
func TestExposeController_SignInNeedsIt(t *testing.T) {
	_, err := oam.ParseClusterProfile([]byte(classProfileHead + "  classes:\n" + signInNoController))
	if err == nil || !strings.Contains(err.Error(), signInRefusal) {
		t.Fatalf("error = %v, want %q", err, signInRefusal)
	}
}

// Classes a Go caller makes by hand are held to the same rule by Transform.
func TestExposeController_SignInFromACaller(t *testing.T) {
	tr := NewBuiltinTransformer()
	app, err := oam.ParseWithExtraTypes([]byte(exposeTrait("hostnames: [app.example.com], allowedGroups: [a]")), nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	_, err = tr.Transform(app, oam.TransformContext{Classes: []oam.ClusterClass{{
		Name: "nginx", Type: "networking.k8s.io/v1/IngressClass", Default: true,
		Auth: &oam.ClusterAuth{URL: "https://a.example.com/auth"},
	}}})
	if err == nil || !strings.Contains(err.Error(), signInRefusal) {
		t.Fatalf("error = %v, want %q", err, signInRefusal)
	}
}

const (
	redirectLineNone = `the IngressClass "plain" names no controller, so launcher writes no HTTPS redirect annotation and the controller decides; ` +
		"if the class runs ingress-nginx, state controller: ingress-nginx on it"
	redirectLineTrue = `the IngressClass "plain" names no controller, so httpsRedirect: true is not written and the controller decides; ` +
		"if the class runs ingress-nginx, state controller: ingress-nginx on it"
	redirectLineFalse = `the IngressClass "plain" names no controller, so httpsRedirect: false is not written and the controller may still send ` +
		"plain HTTP to HTTPS (ingress-nginx does by default); if the class runs ingress-nginx, state controller: ingress-nginx on it"

	plainIssued = bareIngress + `    - {name: letsencrypt, type: cert-manager.io/v1/ClusterIssuer, default: true}
`
)

// linesOfClass returns the report lines that speak of the redirect of the class
// "plain".
func linesOfClass(report string) []string {
	return append(reportedOf(report, `IngressClass "plain"`), reportedOf(report, "httpsRedirect says nothing")...)
}

// wantLines holds the report's redirect lines to want, each ending the line it
// is part of.
func wantLines(t *testing.T, report string, want ...string) {
	t.Helper()
	got := linesOfClass(report)
	if !slices.EqualFunc(got, want, strings.HasSuffix) {
		t.Errorf("report lines = %q, want %q", got, want)
	}
}

// Under a class with no controller launcher writes no redirect annotation on an
// Ingress with TLS, and one line of the report for each route says so.
func TestExposeController_Redirect(t *testing.T) {
	const host = "hostnames: [app.example.com]"
	issued := map[string]string{"cert-manager.io/cluster-issuer": "letsencrypt"}
	for _, tc := range []struct{ name, props, want string }{
		{"not written", host, redirectLineNone},
		{"written true", host + ", httpsRedirect: true", redirectLineTrue},
		{"written false", host + ", httpsRedirect: false", redirectLineFalse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, report := buildExpose(t, exposeTrait(tc.props), plainIssued)
			_, annotations := ingressOf(t, docs)
			wantAnnotations(t, annotations, issued)
			wantLines(t, report, tc.want)
		})
	}

	t.Run("one line for each route", func(t *testing.T) {
		app := exposeApp("        - type: expose\n          properties: {" + host + "}\n" +
			"        - type: expose\n          properties: {name: second, hostnames: [two.example.com]}\n")
		_, report := buildExpose(t, app, plainIssued)
		wantLines(t, report, redirectLineNone, redirectLineNone)
	})

	t.Run("an authored annotation is kept", func(t *testing.T) {
		props := host + ", " + annotation("nginx.ingress.kubernetes.io/ssl-redirect", "false")
		docs, report := buildExpose(t, exposeTrait(props), plainIssued)
		_, annotations := ingressOf(t, docs)
		wantAnnotations(t, annotations, map[string]string{
			"cert-manager.io/cluster-issuer":           "letsencrypt",
			"nginx.ingress.kubernetes.io/ssl-redirect": "false",
		})
		wantLines(t, report, redirectLineNone)
	})
}

// Without TLS and without a sign-in, `path` included, the class needs no
// controller and the report says no more than before.
func TestExposeController_NoTLS(t *testing.T) {
	const host = "hostnames: [app.example.com]"
	for _, tc := range []struct {
		name, props string
		want        []string
	}{
		{"plain HTTP", host, nil},
		{"a path", host + ", path: /api", nil},
		{"written httpsRedirect", host + ", httpsRedirect: false", []string{"the Ingress has no TLS, so httpsRedirect says nothing"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs, report := buildExpose(t, exposeTrait(tc.props), bareIngress)
			_, annotations := ingressOf(t, docs)
			wantAnnotations(t, annotations, map[string]string{})
			wantLines(t, report, tc.want...)
		})
	}
}
