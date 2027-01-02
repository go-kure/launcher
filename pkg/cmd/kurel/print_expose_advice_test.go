package kurel

import (
	"path/filepath"
	"strings"
	"testing"
)

// exposedPackage is a package with one workload behind the expose trait.
func exposedPackage(properties string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Package
metadata:
  name: shop.example.org
  version: v1.0.0
spec:
  components:
    - id: web
      type: webservice@v1
      properties:
        image: registry.example.com/web:v1.2.3
        port: 8080
      traits:
        - type: expose@v1
          properties: ` + properties + "\n"
}

// hostsProfile is a platform file with one IngressClass and one ClusterIssuer.
func hostsProfile(hostnames, zones string) string {
	return profileWith(`  networkPolicies: unenforced
  classes:
    - name: nginx
      type: networking.k8s.io/v1/IngressClass
      controller: ingress-nginx
      default: true
      serves: [public]
      hostnames: [` + hostnames + `]
    - name: letsencrypt
      type: cert-manager.io/v1/ClusterIssuer
      default: true
      serves: [public]
      zones: [` + zones + `]
`)
}

// The advice of a refusal about a host or a certificate fits what was written
// (go-kure/launcher#2131).
func TestPrintedExposeAdvice(t *testing.T) {
	const (
		alias  = "annotations: {nginx.ingress.kubernetes.io/server-alias: "
		noHost = "certificateSecret needs a host, and `rules` names none: name one in a rule's `host`, or leave `rules` out and use `hostnames`\n"
	)
	dir := writeFiles(t, map[string]string{
		"good.yaml":  hostsProfile(`"*.example.com"`, "example.com"),
		"apart.yaml": hostsProfile(`"*.example.com"`, "other.org"),
		"many.yaml":  hostsProfile(`"*.example.com", app.example.net`, "other.org, third.org"),
		"both.yaml":  hostsProfile(`"*.example.com", other.org, "*.other.org"`, "example.com, other.org"),

		"rules/package.yaml":   exposedPackage(`{certificateSecret: own, rules: [{paths: [{path: /, port: 8080}]}]}`),
		"listed/package.yaml":  exposedPackage(`{certificateSecret: own, hostnames: [a.example.com], rules: [{paths: [{path: /, port: 8080}]}]}`),
		"ruled/package.yaml":   exposedPackage(`{certificateSecret: own, rules: [{host: a.example.com, paths: [{path: /, port: 8080}]}]}`),
		"plain/package.yaml":   exposedPackage(`{hostnames: [a.example.com]}`),
		"other/package.yaml":   exposedPackage(`{hostnames: [a.example.com], ` + alias + `.other.org}}`),
		"apex/package.yaml":    exposedPackage(`{hostnames: [a.example.com], ` + alias + `.example.com}}`),
		"issuer/package.yaml":  exposedPackage(`{certificateSecret: own, hostnames: [a.example.com], annotations: {cert-manager.io/cluster-issuer: mine}}`),
		"kept/package.yaml":    exposedPackage(`{certificateSecret: own, hostnames: [a.example.com], annotations: {cert-manager.io/duration: 2160h}}`),
		"acme/package.yaml":    exposedPackage(`{certificateSecret: own, hostnames: [a.example.com], annotations: {kubernetes.io/tls-acme: true}}`),
		"third/package.yaml":   exposedPackage(`{hostnames: [shop.third.net]}`),
		"starred/package.yaml": exposedPackage(`{hostnames: [a.example.com], ` + alias + `".*.other.org"}}`),
	})
	build := func(pkg, profile string) []string {
		return []string{"build", filepath.Join(dir, pkg), "--profile", filepath.Join(dir, profile)}
	}

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"rules without a host":                  {build("rules", "good.yaml"), noHost},
		"rules without a host beside hostnames": {build("listed", "good.yaml"), noHost},
		"no host in both lists": {
			build("plain", "apart.yaml"),
			`repair: no host passes both the hostnames of the IngressClass "nginx" (*.example.com) and the zones of the ClusterIssuer "letsencrypt" (other.org): change one of them in the cluster profile.` + "\n",
		},
		"no host in several of both": {
			build("plain", "many.yaml"),
			`(*.example.com, app.example.net) and the zones of the ClusterIssuer "letsencrypt" (other.org, third.org): change one of them`,
		},
		"an alias of which both names are missing": {
			build("other", "good.yaml"),
			`repair: use a host below, or add "other.org" and "*.other.org" to the hostnames of the IngressClass "nginx" in the cluster profile.` + "\n",
		},
		"an alias of which one name is missing": {
			build("apex", "good.yaml"),
			`repair: use a host below, or add this one to the hostnames of the IngressClass "nginx" in the cluster profile.` + "\n",
		},
		"an annotation that starts a certificate": {
			build("issuer", "good.yaml"),
			"annotation cert-manager.io/cluster-issuer cannot stand beside certificateSecret: cert-manager can write its certificate into your Secret; remove cert-manager.io/cluster-issuer\n",
		},
		"an annotation that starts none": {
			build("kept", "good.yaml"),
			"annotation cert-manager.io/duration cannot stand beside certificateSecret: no cert-manager annotation is taken beside a Secret of your own; remove cert-manager.io/duration\n",
		},
		"an unquoted true": {
			build("acme", "good.yaml"),
			"cert-manager can write its certificate into your Secret; remove kubernetes.io/tls-acme\n",
		},
		"a host in neither list": {
			build("third", "apart.yaml"),
			`repair: no host passes both the hostnames of the IngressClass "nginx" (*.example.com) and the zones of the ClusterIssuer "letsencrypt" (other.org): change one of them in the cluster profile.` + "\n",
		},
		"an alias whose wildcard is no host name": {
			build("starred", "good.yaml"),
			"repair: replace or remove that name in the annotation.\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := printed(t, tc.args...); !strings.Contains(got, tc.want) {
				t.Errorf("stderr lacks %q:\n%s", tc.want, got)
			}
		})
	}

	for name, args := range map[string][]string{
		"a host in a rule":           build("ruled", "good.yaml"),
		"both names of the alias in": build("other", "both.yaml"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, stderr, err := run(t, args...); err != nil {
				t.Errorf("the repaired build fails: %v\n%s", err, stderr)
			}
		})
	}
}
