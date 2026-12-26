package kurel

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/oam/model"
)

// PlatformQuestion is one question that the expressions of a package asked the
// platform, with its answer.
type PlatformQuestion struct {
	// Function is hasAPI, hasClass, domain or fact, as in platform.<function>.
	Function string
	// Args are what the question named: an API; a class type and an alias, "" for
	// none; the alias of a domain, "" the default one; or a fact, a custom one as
	// custom/<name>. A default that the call gives is not part of them.
	Args []string
	// Answer is what the platform said: "true" or "false", or the domain or the
	// fact, "" where it has none; the expression may then have used a default
	// of its own.
	Answer string
	// Found says that the platform had an answer. Without one the expression took
	// its own default.
	Found bool
	// Source is who states a fact that was found: the profile, a values file or
	// the --set path.
	Source string
}

// asked is a cluster that records each question put to it, once.
type asked struct {
	cluster
	questions map[string]PlatformQuestion
}

var _ model.Platform = (*asked)(nil)

func newAsked(c cluster) *asked {
	return &asked{cluster: c, questions: map[string]PlatformQuestion{}}
}

func (a *asked) note(q PlatformQuestion) {
	a.questions[q.Function+"\x00"+strings.Join(q.Args, "\x00")] = q
}

// list is the questions by function and then by what they named, so that it does
// not depend on the order in which the expressions ran.
func (a *asked) list() []PlatformQuestion {
	var out []PlatformQuestion
	for _, key := range slices.Sorted(maps.Keys(a.questions)) {
		out = append(out, a.questions[key])
	}
	return out
}

func (a *asked) HasAPI(api string) bool {
	has := a.cluster.HasAPI(api)
	a.note(PlatformQuestion{Function: "hasAPI", Args: []string{api}, Answer: strconv.FormatBool(has), Found: true})
	return has
}

func (a *asked) HasClass(kind, alias string) bool {
	has := a.cluster.HasClass(kind, alias)
	a.note(PlatformQuestion{Function: "hasClass", Args: []string{kind, alias}, Answer: strconv.FormatBool(has), Found: true})
	return has
}

// Unrecorded is the cluster under the record, for a lookup that is no question
// of the package.
func (a *asked) Unrecorded() model.Platform { return a.cluster }

// Domain records a failed lookup as not found: an expression can pass over the
// failure, as `||` does, and the build then has a report.
func (a *asked) Domain(alias string) (string, bool, error) {
	domain, ok, err := a.cluster.Domain(alias)
	a.note(PlatformQuestion{Function: "domain", Args: []string{alias}, Answer: domain, Found: ok})
	return domain, ok, err
}

// Fact is asked a custom fact as custom.<name>; the report writes it as the
// package does.
func (a *asked) Fact(name string) (string, bool) {
	value, ok := a.cluster.Fact(name)
	written := name
	if custom, isCustom := strings.CutPrefix(name, "custom."); isCustom {
		written = "custom/" + custom
	}
	a.note(PlatformQuestion{Function: "fact", Args: []string{written}, Answer: value, Found: ok, Source: a.facts[name].source})
	return value, ok
}
