package ingressnginx_test

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/go-kure/launcher/pkg/oam/internal/ingressnginx"
)

type path struct{ value, pathType string }

func TestPatterns_Write(t *testing.T) {
	cases := []struct {
		in, want path
	}{
		{path{"/api", "Prefix"}, path{"/api(/|$)(.*)", "ImplementationSpecific"}},
		// A Prefix path takes the same requests with and without its last "/".
		{path{"/api/", "Prefix"}, path{"/api(/|$)(.*)", "ImplementationSpecific"}},
		{path{"/v1.2", "Prefix"}, path{`/v1\.2(/|$)(.*)`, "ImplementationSpecific"}},
		{path{"/a+b", "Prefix"}, path{`/a\+b(/|$)(.*)`, "ImplementationSpecific"}},
		{path{"/api", "Exact"}, path{"/api(?:$)(?:$)", "ImplementationSpecific"}},
		{path{"/api/", "Exact"}, path{"/api/(?:$)(?:$)", "ImplementationSpecific"}},
		{path{"/", "Exact"}, path{"/(?:$)(?:$)", "ImplementationSpecific"}},
		// "/" takes every path as a pattern too.
		{path{"/", "Prefix"}, path{"/", "Prefix"}},
		{path{"/", "ImplementationSpecific"}, path{"/", "ImplementationSpecific"}},
		{path{"", "ImplementationSpecific"}, path{"", "ImplementationSpecific"}},
		// The API takes no path without a type, so the cluster refuses it as before.
		{path{"/api", ""}, path{"/api", ""}},
	}
	for _, c := range cases {
		value, pathType, err := ingressnginx.NewPatterns().Write(c.in.value, c.in.pathType)
		if err != nil || (path{value, pathType}) != c.want {
			t.Errorf("Write(%q, %q) = %q, %q, %v, want %q, %q", c.in.value, c.in.pathType, value, pathType, err, c.want.value, c.want.pathType)
		}
	}
}

func TestPatterns_Refusals(t *testing.T) {
	refused := func(t *testing.T, p *ingressnginx.Patterns, in path, want string) {
		t.Helper()
		if _, _, err := p.Write(in.value, in.pathType); err == nil || err.Error() != want {
			t.Errorf("Write(%q, %q) = %v, want %q", in.value, in.pathType, err, want)
		}
	}
	accepted := func(t *testing.T, p *ingressnginx.Patterns, in path) {
		t.Helper()
		if _, _, err := p.Write(in.value, in.pathType); err != nil {
			t.Errorf("Write(%q, %q) = %v", in.value, in.pathType, err)
		}
	}
	t.Run("a path the controller reads its own way", func(t *testing.T) {
		refused(t, ingressnginx.NewPatterns(), path{"/p", "ImplementationSpecific"},
			`the path "/p" cannot be ImplementationSpecific: write pathType Prefix or Exact`)
	})
	t.Run("two paths that differ in case", func(t *testing.T) {
		const want = `the paths "/api" and "/API" are one address there: rename one`
		for _, second := range []path{{"/API", "Prefix"}, {"/API/", "Prefix"}, {"/API", "Exact"}} {
			p := ingressnginx.NewPatterns()
			accepted(t, p, path{"/api", "Prefix"})
			// A path written again, or as the other type, is the same address.
			accepted(t, p, path{"/api", "Prefix"})
			accepted(t, p, path{"/api/", "Prefix"})
			accepted(t, p, path{"/api", "Exact"})
			if _, _, err := p.Write(second.value, second.pathType); err == nil || !strings.Contains(err.Error(), "are one address there: rename one") {
				t.Errorf("Write(%q, %q) = %v, want %q", second.value, second.pathType, err, want)
			}
		}
		p := ingressnginx.NewPatterns()
		accepted(t, p, path{"/api", "Prefix"})
		refused(t, p, path{"/API", "Prefix"}, want)
	})
	// Two Exact paths that differ in their last "/" and in case take different
	// requests; anything else that differs in case takes one of them.
	t.Run("case and the last slash", func(t *testing.T) {
		const want = `the paths "/A" and "/a" are one address there: rename one`
		p := ingressnginx.NewPatterns()
		accepted(t, p, path{"/A", "Exact"})
		accepted(t, p, path{"/a/", "Exact"})
		refused(t, p, path{"/a", "Exact"}, want)
		refused(t, p, path{"/a", "Prefix"}, want)
	})
}

// The Ingresses of a host name are generated at once by some callers.
func TestPatterns_AtOnce(t *testing.T) {
	p := ingressnginx.NewPatterns()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, _, err := p.Write("/api", "Prefix"); err != nil {
				t.Errorf("Write: %v", err)
			}
		})
	}
	wg.Wait()
}

// Only a path that reads the same as a pattern may stand with no class.
func TestCheckClassless(t *testing.T) {
	for _, c := range []struct {
		in      path
		refused bool
	}{
		{path{"/", "Prefix"}, false},
		{path{"/", "ImplementationSpecific"}, false},
		{path{"", "ImplementationSpecific"}, false},
		{path{"/", "Exact"}, true},
		{path{"/p", "Prefix"}, true},
		{path{"/p", "ImplementationSpecific"}, true},
	} {
		if err := ingressnginx.CheckClassless(c.in.value, c.in.pathType); (err != nil) != c.refused {
			t.Errorf("CheckClassless(%q, %q) = %v, want refused %t", c.in.value, c.in.pathType, err, c.refused)
		}
	}
}

// served returns the path of paths that ingress-nginx gives request, once every
// path of the host name is a pattern: the longest pattern first, each matched
// from the start of the request without regard to case.
func served(t *testing.T, paths []path, request string) path {
	t.Helper()
	patterns := ingressnginx.NewPatterns()
	type location struct {
		pattern string
		from    path
	}
	var locations []location
	for _, p := range paths {
		pattern, _, err := patterns.Write(p.value, p.pathType)
		if err != nil {
			t.Fatalf("Write(%q, %q): %v", p.value, p.pathType, err)
		}
		locations = append(locations, location{pattern, p})
	}
	slices.SortStableFunc(locations, func(a, b location) int { return cmp.Compare(len(b.pattern), len(a.pattern)) })
	for _, l := range locations {
		if regexp.MustCompile("(?i)^" + l.pattern).MatchString(request) {
			return l.from
		}
	}
	t.Fatalf("no path takes %q", request)
	return path{}
}

// The controller orders patterns by their length alone, so the order must still
// give a request the exact path, else the longest prefix.
func TestPatterns_Order(t *testing.T) {
	root := path{"/", "Prefix"}
	cases := []struct {
		name  string
		paths []path
		takes map[string]string
	}{
		{"a prefix below a prefix", []path{root, {"/api", "Prefix"}, {"/api/v2", "Prefix"}}, map[string]string{
			"/api": "/api Prefix", "/api/x": "/api Prefix", "/api/v2": "/api/v2 Prefix", "/api/v2/x": "/api/v2 Prefix",
			"/api/v20": "/api Prefix", "/apix": "/ Prefix", "/admin": "/ Prefix",
		}},
		{"a dot in the shared part", []path{root, {"/v1.2", "Prefix"}, {"/v1.2/a", "Prefix"}}, map[string]string{
			"/v1.2/a": "/v1.2/a Prefix", "/v1.2/b": "/v1.2 Prefix", "/v1x2": "/ Prefix",
		}},
		{"a dot in the longer part only", []path{root, {"/api", "Prefix"}, {"/api/v1.2", "Prefix"}}, map[string]string{
			"/api/v1.2/x": "/api/v1.2 Prefix", "/api/v1x2": "/api Prefix", "/api/x": "/api Prefix",
		}},
		{"an exact path beside a prefix of it", []path{root, {"/api", "Prefix"}, {"/api", "Exact"}}, map[string]string{
			"/api": "/api Exact", "/api/": "/api Prefix", "/api/x": "/api Prefix",
		}},
		{"exact paths", []path{root, {"/admin", "Prefix"}, {"/api/health", "Exact"}, {"/api", "Prefix"}, {"/", "Exact"}}, map[string]string{
			"/": "/ Exact", "/api/health": "/api/health Exact", "/api/health/x": "/api Prefix",
			"/admin": "/admin Prefix", "/admin/x": "/admin Prefix", "/administrator": "/ Prefix",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for request, want := range c.takes {
				got := served(t, c.paths, request)
				if got.value+" "+got.pathType != want {
					t.Errorf("%q goes to %s %s, want %s", request, got.value, got.pathType, want)
				}
			}
		})
	}
}

func TestCheckAnnotations(t *testing.T) {
	const nginx = "nginx.ingress.kubernetes.io/"
	strip := map[string]string{nginx + "rewrite-target": "/$2"}
	cases := []struct {
		name               string
		authored, platform map[string]string
		want               string
	}{
		{"none", nil, nil, ""},
		{"the platform's rewrite", nil, strip, ""},
		{"the platform's rewrite, written too", strip, strip, ""},
		{"a rewrite by hand", map[string]string{nginx + "rewrite-target": "/x"}, nil,
			"the annotation " + nginx + "rewrite-target cannot be set by hand there: remove it"},
		{"the platform's value by hand", strip, nil,
			"the annotation " + nginx + "rewrite-target cannot be set by hand there: remove it"},
		{"use-regex", map[string]string{nginx + "use-regex": "false"}, strip,
			"the annotation " + nginx + "use-regex cannot be set by hand there: remove it"},
		{"a cookie with no path", map[string]string{nginx + "affinity": "cookie"}, nil,
			"affinity: cookie needs a session-cookie-path there, written in the same place"},
		{"a cookie with a path", map[string]string{nginx + "affinity": "cookie", nginx + "session-cookie-path": "/api"}, nil, ""},
		{"a cookie written with space around it", map[string]string{nginx + "affinity": " cookie "}, nil,
			"affinity: cookie needs a session-cookie-path there, written in the same place"},
		{"a cookie with a blank path", map[string]string{nginx + "affinity": "cookie", nginx + "session-cookie-path": " "}, nil,
			"affinity: cookie needs a session-cookie-path there, written in the same place"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ""
			if err := ingressnginx.CheckAnnotations(c.authored, c.platform); err != nil {
				got = err.Error()
			}
			if got != c.want {
				t.Errorf("CheckAnnotations = %q, want %q", got, c.want)
			}
		})
	}
}
