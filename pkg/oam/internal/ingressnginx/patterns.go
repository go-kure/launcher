// Package ingressnginx says how the Kubernetes project ingress-nginx reads the
// paths of a host name on which one Ingress rewrites what a path captured: every
// path of that host name, of every Ingress of the class, is then a pattern,
// matched from the start of the request without regard to case, the longest
// pattern first (go-kure/launcher#2168).
package ingressnginx

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/go-kure/launcher/pkg/errors"
)

// ClassAnnotation names the class of an Ingress with no ingressClassName.
const ClassAnnotation = "kubernetes.io/ingress.class"

const (
	prefix = "nginx.ingress.kubernetes.io/"
	// canaryAnnotation marks, with a value that reads as true, an Ingress that
	// ingress-nginx serves beside another one of the same address.
	canaryAnnotation = prefix + "canary"
	// RewriteTargetAnnotation rewrites the path a request arrives with.
	RewriteTargetAnnotation     = prefix + "rewrite-target"
	useRegexAnnotation          = prefix + "use-regex"
	affinityAnnotation          = prefix + "affinity"
	sessionCookiePathAnnotation = prefix + "session-cookie-path"

	// StripRewriteTarget is what follows the path of a Prefix pattern (Write),
	// so that a request arrives without that path: "/" for the path itself.
	StripRewriteTarget = "/$2"

	implementationSpecific = "ImplementationSpecific"
)

// Patterns writes the paths of one host name as patterns. It remembers them, to
// refuse two that are one address once case no longer counts. The Ingresses of
// the host name share it, and they may be generated at once.
type Patterns struct {
	mu sync.Mutex
	// written holds the paths written, by their lower case less a last "/".
	written map[string][]writtenPath
}

// writtenPath is a path as written, whether it is an Exact one, and what wrote
// it first.
type writtenPath struct {
	path  string
	exact bool
	by    any
}

// NewPatterns returns the writer of one host name.
func NewPatterns() *Patterns { return &Patterns{written: map[string][]writtenPath{}} }

// Write returns a path and path type that take, among the patterns of their host
// name, the requests path and pathType took among its plain paths, case aside. A
// path with no pathType is returned as it is: the API takes none.
func (p *Patterns) Write(path, pathType string) (string, string, error) {
	return p.WriteBy(nil, path, pathType)
}

// WriteBy is Write for a path written by by, which the *Collision of a later
// path gives back.
func (p *Patterns) WriteBy(by any, path, pathType string) (string, string, error) {
	switch pathType {
	case "Prefix":
		trimmed := strings.TrimRight(path, "/")
		if trimmed == "" {
			return path, pathType, nil
		}
		if err := p.note(by, trimmed, false); err != nil {
			return "", "", err
		}
		return regexp.QuoteMeta(trimmed) + "(/|$)(.*)", implementationSpecific, nil
	case "Exact":
		if err := p.note(by, path, true); err != nil {
			return "", "", err
		}
		// One character longer than the Prefix pattern of the same path, so that
		// the controller tries it first.
		return regexp.QuoteMeta(path) + "(?:$)(?:$)", implementationSpecific, nil
	case implementationSpecific:
		if path != "" && path != "/" {
			return "", "", errors.Errorf("the path %q cannot be %s: write pathType Prefix or Exact", path, implementationSpecific)
		}
	}
	return path, pathType, nil
}

// CheckClassless refuses, on a host name read as patterns, a path of an Ingress
// with no ingressClassName that a pattern would read otherwise: the controller
// may take such an Ingress too, by its class annotation or as the cluster's
// default, and a canary among them would no longer meet its route.
func CheckClassless(path, pathType string) error {
	switch {
	case pathType == "Prefix" && strings.TrimRight(path, "/") == "":
	case pathType == implementationSpecific && (path == "" || path == "/"):
	default:
		// The API server refuses to create an Ingress with the field and a class
		// annotation of another value.
		return errors.New("an Ingress with no ingressClassName may be read there too: set ingressClassName, " +
			"and remove a kubernetes.io/ingress.class annotation")
	}
	return nil
}

// IsCanary says that annotations mark an Ingress canary.
func IsCanary(annotations map[string]string) bool {
	canary, _ := strconv.ParseBool(annotations[canaryAnnotation])
	return canary
}

// Collision refuses a path that differs in case from a recorded one, where the
// two take each other's requests.
type Collision struct {
	// By is what the recorded path was written by (Patterns.WriteBy).
	By any

	recorded, refused string
}

// Error implements error.
func (c *Collision) Error() string {
	return fmt.Sprintf("the paths %q and %q are one address there: rename one", c.recorded, c.refused)
}

// note records path as written by by, and refuses it with a *Collision where it
// differs from a recorded one in case and the two take each other's requests. A
// last "/" does not count, except between two Exact paths: one with it and one
// without take different requests.
func (p *Patterns) note(by any, path string, exact bool) error {
	spelled := strings.TrimRight(path, "/")
	key := strings.ToLower(spelled)

	p.mu.Lock()
	defer p.mu.Unlock()
	for _, other := range p.written[key] {
		was := strings.TrimRight(other.path, "/")
		apart := exact && other.exact && len(path)-len(spelled) != len(other.path)-len(was)
		if was != spelled && !apart {
			return &Collision{By: other.by, recorded: was, refused: spelled}
		}
	}
	same := func(w writtenPath) bool { return w.path == path && w.exact == exact }
	if !slices.ContainsFunc(p.written[key], same) {
		p.written[key] = append(p.written[key], writtenPath{path, exact, by})
	}
	return nil
}

// CheckAnnotations refuses, on an Ingress of a host name read as patterns, an
// annotation that changes how its paths are read or rewritten, and a cookie that
// would take a pattern as its path. authored are the annotations the document
// writes, platform those launcher writes, which may repeat them.
func CheckAnnotations(authored, platform map[string]string) error {
	for _, key := range []string{RewriteTargetAnnotation, useRegexAnnotation} {
		value, written := authored[key]
		if !written {
			continue
		}
		if own, ours := platform[key]; !ours || own != value {
			return errors.Errorf("the annotation %s cannot be set by hand there: remove it", key)
		}
	}
	// The controller reads both values less the space around them.
	if strings.TrimSpace(authored[affinityAnnotation]) == "cookie" &&
		strings.TrimSpace(authored[sessionCookiePathAnnotation]) == "" {
		// The annotations of one place alone are read: those of an ingress
		// component and those its metadata trait writes are checked apart.
		return errors.New("affinity: cookie needs a session-cookie-path there, written in the same place")
	}
	return nil
}
