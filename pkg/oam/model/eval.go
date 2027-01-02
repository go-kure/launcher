package model

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"
	"cel.dev/cel-go/common/types/traits"
	"cel.dev/cel-go/ext"
	"cel.dev/cel-go/interpreter"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// ErrCostLimit is wrapped by the failure of an evaluation that spent more than the cost
// limit of one expression.
var ErrCostLimit = errors.New("model: expression cost limit exceeded")

// ErrNonFinite is wrapped by the failure of an evaluation whose result holds a NaN or an
// infinite double. A document cannot encode such a value.
var ErrNonFinite = errors.New("model: result is not a finite number")

// Self is the `self` variable of an expression: the names of the component being
// built (for a trait, the component that carries it) and of its application. Selector is
// the labels a selector for the pods of that component matches on, read as `self.selector`
// (oam.Component.SelectorLabels); nil reads as the two labels of Name and Application
// under the default domain. Namespace is `self.namespace`, the application's
// namespace in the build (oam.LoweringContext.Namespace). Where it is empty, a
// package reads the empty string, and in a model or a trait reading it is a CEL
// error, which the expression treats as any other.
type Self struct {
	Name        string
	Application string
	Selector    map[string]string
	Namespace   string
}

// namespaceValue is the value of `self.namespace` of a model or a trait. Without
// a namespace it is the refusal, made where an expression reads it and nowhere
// else: no default is put in, since the build may write into another.
func (s Self) namespaceValue() any {
	if s.Namespace != "" {
		return s.Namespace
	}
	return func() ref.Val {
		return refuse(errors.New("self.namespace has no value here: set Self.Namespace on the scope of Expand, or give a queried component one with Component.WithNamespace"))
	}
}

// selector is the value of `self.selector`, as Selector documents it.
func (s Self) selector() map[string]string {
	if s.Selector != nil {
		return s.Selector
	}
	labels := (&oam.Component{Name: s.Name}).SelectorLabels()
	if s.Application != "" {
		labels[oam.ApplicationLabelKeyForDomain("")] = oam.ComponentLabelValue(s.Application)
	}
	return labels
}

// Scope is what one evaluation reads: the inputs, `self`, the locals computed so far,
// the loop variable of a forEach entry and the outputs of the components built so far. An input
// that is absent from Inputs is null. Components maps the id of an entry of spec.components to
// what a document reads of its outputs: `name` for the component's own object
// (`components.<id>.name`), and for every other output a record under its key
// (`components.<id>.<key>.name`); Expand fills it.
//
// Ctx stops a long comprehension: an evaluation under a context that is done fails with
// ErrLimit between two steps of the comprehension. A nil Ctx reads as context.Background().
// The stop is cooperative: one long call of a function, and a compile, are not interrupted.
type Scope struct {
	Inputs map[string]any
	Self   Self
	Locals map[string]any
	Loop   any
	// Components holds the outputs of the entries built so far, by entry id.
	Components map[string]map[string]any
	Ctx        context.Context

	// published is what Expand keeps beside Components: for each entry that was read, its
	// component and the outputs the Transformer answered, so the model can publish them.
	published map[string]publishedComponent

	// decided is where the expansion of a package records what decided what, nil
	// to record nothing; decidedTraits takes the traits of the component being
	// built, and asked the platform questions of one evaluation (decisions.go).
	decided       *Decisions
	decidedTraits *[]DecidedTrait
	asked         *[]ConditionRead

	// queryOutputs asks for the outputs of an entry's component. A rule sets it so that the query
	// shares the run of the build (oam.Transformer.ComponentOutputsWithin); a direct Expand asks
	// the Transformer on a run of its own.
	queryOutputs func(comp *oam.Component, naming func(oam.NameRequest) (string, bool)) ([]oam.Output, error)

	// budget is the limits of the build this evaluation belongs to. A rule sets it, and a
	// direct Eval or Expand has none.
	budget *buildBudget

	// caller is the context of the caller, which unlike Ctx holds no deadline of
	// the build; nil is none. An expansion looks at it (stopped) before each
	// component, before it names one and before it queries its outputs.
	caller context.Context

	// filled records the keys of Inputs, and of the locals taken from them, that hold a filled
	// null. A result that is written into a property leaves them out.
	filled *filled

	// ignoreWhen makes an expansion treat the when of every entry as true. Only ManifestInlines
	// sets it: an emit never does.
	ignoreWhen bool

	// files is what `files` and `filesBase64` hold, which only a package reads.
	files *fileValues

	// platform answers the `platform.` functions, which only a package calls.
	platform Platform

	// secrets holds what `secrets.<name>.name` reads, which only a package does.
	secrets map[string]string
}

// segment is one piece of a template: literal text, or a compiled hole when prog is set.
type segment struct {
	text string
	prog cel.Program
}

// site is one compiled expression site. A single hole (`${ }` and no other text) keeps the
// type of its expression. Any other template makes a string.
type site struct {
	segs   []segment
	single bool
	// optional is set for a property that is a single hole, which may give an
	// optional value: none gives null, and out is the type of what a value holds.
	optional bool
	loop     string // the loop variable of the site's scope, or empty
	// readsLoop is set where an expression of the site reads that variable.
	readsLoop bool
	out       *cel.Type // the type of the result
	reads     []componentRead
	// inputReads names the input of every read of `inputs.<name>` in the site's expressions,
	// once per read, and inputPath the input, and the fields below it, that the site is
	// exactly one read of, or nil (inputReadsOf, inputPathOf). RegisterTrait derives the
	// bounds of an input from them, and checkClassWiring what fills a class property.
	inputReads []string
	inputPath  []string
	// inputChains are, for a package, the reads below `inputs` of the site's
	// expressions (scopeReads.inputs).
	inputChains [][]string
	// localChains are, for a package, the locals the site's expressions read, each
	// with the fields selected below it.
	localChains [][]string
	// readsSelfName and readsOther are, for a package, set where an expression of
	// the site reads `self.name`, and where it reads a local or another entry,
	// whose value the text of the site does not say (hints.go).
	readsSelfName, readsOther bool
	// files are the reads of data files of the site's expressions, and file the one
	// the site is exactly, or nil.
	files []fileRead
	file  *fileRead
	// questions are, for a package, the platform questions of the site's
	// expressions, and possible what the site can come to where it is one
	// expression (static.go).
	questions []Question
	possible  possibility
}

// Compiled is a model whose expression sites are compiled and typed. It is safe for
// concurrent use.
type Compiled struct {
	inputs   []string // the declared input names, sorted
	features []string // the inputs that are features, whose switch is its own variable
	sites    map[string]*site
	locals   []Local // the locals of the model, in document order, for Expand
	// order is the order in which Expand computes the locals and builds the entries.
	order  buildOrder
	checks []Check // spec.checks, in document order, for Expand
	doc    string  // how a refusal of a check names the document
	// pkg is set for a package document, whose scope differs (package.go).
	pkg *packageSelf
	// components are the entries of spec.components, in document order, for Expand.
	components []Component
	// carriers are the carrier traits of a trait document, in document order, for Expand.
	carriers []CarrierTrait
	// outputs are the records the model publishes, in the order of their keys.
	outputs []outputSite
}

// Cache holds compiled sites keyed by the model identity (Model.Key), the site path and
// the template text. It is safe for concurrent use. A model identity names one model
// definition: a changed definition under the same identity must not reuse a cache.
type Cache struct {
	mu    sync.Mutex
	sites map[string]*site
}

// CreateCache returns an empty cache.
func CreateCache() *Cache { return &Cache{sites: map[string]*site{}} }

// Len returns the number of cached sites. A site is one expression path of one model.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sites)
}

func (c *Cache) get(k string) *site {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sites[k]
}

// put stores s unless a concurrent compile stored one first, and returns the stored site.
func (c *Cache) put(k string, s *site) *site {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.sites[k]; old != nil {
		return old
	}
	c.sites[k] = s
	return s
}

// Compile compiles m with a cache of its own.
func Compile(m *Model) (*Compiled, error) { return CreateCache().Compile(m) }

// Compile compiles every expression site of m, reusing the sites already in the cache.
// It reports the first failure, which wraps ErrInvalid and names the site. The order is
// the locals, the checks, then for each entry of spec.components: when, forEach.in, name, the properties (keys
// sorted at every level), for each trait its when and then its properties, and the annotations.
func (c *Cache) Compile(m *Model) (*Compiled, error) {
	return c.compile(m, scopeTypes(m), nil, documentOrder(m))
}

// compile is Compile for a document whose scope holds the variables of declared.
// data names the data files of a package, whose scope holds `files`. The locals
// and entries are compiled in order.
func (c *Cache) compile(m *Model, declared map[string]*cel.Type, data map[string]bool, order buildOrder) (*Compiled, error) {
	w := &walker{cache: c, key: m.Key(), data: data, declared: declared, inputs: m.Spec.Inputs, groups: settingsGroups(m.Spec.Inputs), notYet: map[string]bool{}, conds: map[string]condComponent{}, nulls: map[string]bool{}, sites: map[string]*site{}}
	for _, v := range m.Spec.Locals {
		w.notYet[v.Name] = true
	}
	for _, i := range order.early {
		if err := w.local(i, m.Spec.Locals[i]); err != nil {
			return nil, err
		}
	}
	// An entry reads the outputs of an entry built before it that has no forEach: a repeated entry
	// has no one answer. One with a when is read only where its when holds (guard.go), because a
	// skipped component has no outputs. Every other entry is refused by name.
	for _, p := range m.Spec.Components {
		w.notYet["components."+p.ID] = true
	}
	// A check runs after the locals and before every entry, so it reads none.
	for i, check := range m.Spec.Checks {
		path := "spec.checks[" + strconv.Itoa(i) + "].expr"
		_, err := w.site(path, check.Expr, siteSpec{strict: true, check: func(out *cel.Type) error {
			if out.Kind() != types.BoolKind {
				return invalid(path, "must give a bool, got %s", out)
			}
			return nil
		}})
		if err != nil {
			return nil, err
		}
	}
	for _, step := range order.rest {
		if step.local {
			if err := w.local(step.index, m.Spec.Locals[step.index]); err != nil {
				return nil, err
			}
			continue
		}
		p := m.Spec.Components[step.index]
		base := "spec.components[" + strconv.Itoa(step.index) + "]"
		if err := w.component(base, p, order.ownReads[p.ID]); err != nil {
			return nil, err
		}
		if p.ForEach != nil {
			continue
		}
		if !order.ownReads[p.ID] {
			if err := w.declareEntry(p.ID); err != nil {
				return nil, err
			}
		}
		if p.When != "" {
			if err := w.recordWhen(base, p); err != nil {
				return nil, err
			}
		}
	}
	// A carrier trait of a trait document is walked after the components: it reads the outputs of
	// the entries that can be read at its site, as an entry reads those of an earlier entry.
	for i, c := range m.Spec.carrierTraits {
		if err := w.carrierTrait("spec.carrierTraits["+strconv.Itoa(i)+"]", c); err != nil {
			return nil, err
		}
	}
	outputs, err := w.outputs(m.Spec.Outputs)
	if err != nil {
		return nil, err
	}
	inputs := make([]string, 0, len(m.Spec.Inputs))
	for name := range m.Spec.Inputs {
		inputs = append(inputs, name)
	}
	sort.Strings(inputs)
	features := slices.DeleteFunc(slices.Clone(inputs), func(name string) bool { return m.Spec.Inputs[name].EnabledByDefault == nil })
	return &Compiled{inputs: inputs, features: features, sites: w.sites, locals: m.Spec.Locals, order: order, checks: m.Spec.Checks, doc: documentName(m), components: m.Spec.Components, carriers: m.Spec.carrierTraits, outputs: outputs}, nil
}

// local compiles the local at index i and adds it to the scope.
func (w *walker) local(i int, v Local) error {
	path := "spec.locals[" + strconv.Itoa(i) + "].expr"
	s, err := w.site(path, v.Expr, siteSpec{strict: true})
	if err != nil {
		return err
	}
	delete(w.notYet, v.Name)
	if err := w.declare("locals."+v.Name, s.out); err != nil {
		return errors.Wrapf(err, "model: declare local %q", v.Name)
	}
	return w.recordLocal(path, v)
}

// declareEntry makes the outputs of the entry id readable. Their shape is known
// only at Expand, so the checker types a read below an entry as dyn and Expand
// refuses a read that is not the name of a record the component declares
// (checkComponentReads).
func (w *walker) declareEntry(id string) error {
	delete(w.notYet, "components."+id)
	if err := w.declare("components."+id, cel.DynType); err != nil {
		return errors.Wrapf(err, "model: declare spec.components entry %q", id)
	}
	return nil
}

// carrierTrait compiles the sites of one carrier trait: its when, and its properties.
func (w *walker) carrierTrait(base string, c CarrierTrait) error {
	// The sites below a when run only where it is true, as the sites of a component do.
	w.allowed = nil
	defer func() { w.allowed = nil }()
	if c.When != "" {
		_, err := w.site(base+".when", c.When, siteSpec{strict: true, check: func(out *cel.Type) error {
			if out.Kind() != types.BoolKind {
				return invalid(base+".when", "must give a bool, got %s", out)
			}
			return nil
		}})
		if err != nil {
			return err
		}
		terms, err := w.whenTerms(base+".when", c.When)
		if err != nil {
			return err
		}
		w.allowed = w.forms().allowedBy(terms)
	}
	return w.walkMap(base+".properties", c.Properties, siteSpec{property: true})
}

// outputSite is one output of a model: the key it is published under, and the one record of an
// entry of spec.components it forwards: componentID is the id of the entry, field is the output key
// of its component (oam.ObjectOutputKey for the component's own object), and keys is the read as the
// document wrote it, below `components.<id>`.
type outputSite struct {
	key, componentID, field string
	keys                    []string
}

// outputForms names the two reads an output may be, for the message of a refusal.
const outputForms = "exactly one read of the name of a record of a spec.components entry that has no when and no forEach: ${ components.<id>.name } for its own object, or ${ components.<id>.<key>.name } for another of its outputs"

// outputs compiles spec.outputs in the order of the keys. A string carries no provenance, so
// an output that is anything but one read of a record's name could not be held to the object
// it names: the build checks a forwarded record against the component that publishes it.
func (w *walker) outputs(outputs map[string]string) ([]outputSite, error) {
	keys := make([]string, 0, len(outputs))
	for k := range outputs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	sites := make([]outputSite, 0, len(keys))
	for _, k := range keys {
		path := "spec.outputs." + k
		inner, err := scanHole(outputs[k])
		if err != nil {
			return nil, invalid(path, "must be %s (%s)", outputForms, err)
		}
		env, err := w.baseEnv()
		if err != nil {
			return nil, err
		}
		ast, _, err := checkHole(env, path, inner, w.forms(), w.declared, false)
		if err != nil {
			return nil, err
		}
		componentID, chain, ok := componentChain(ast.NativeRep().Expr())
		if !ok || !isRecordNameRead(ast) {
			return nil, invalid(path, "must be %s", outputForms)
		}
		field := oam.ObjectOutputKey
		if len(chain) == 2 {
			field = chain[0]
		}
		sites = append(sites, outputSite{key: k, componentID: componentID, field: field, keys: chain})
	}
	return sites, nil
}

// siteSpec says how one site is read: strict is the exactly-one-hole form of locals,
// when and forEach.in, name is the site of a component name, which no null can be part of,
// loop and loopType declare the loop variable, check tests the type of a new site before
// it is cached, and property is the site of a string below the properties of an entry, a
// trait or a carrier trait, which may give an optional value.
type siteSpec struct {
	strict   bool
	name     bool
	property bool
	loop     string
	loopType *cel.Type
	check    func(out *cel.Type) error
}

// walker compiles the sites of one model. The CEL environment is built on the first site that is
// not in the cache, and by whatever reads the text of an expression again: a local, a when
// (recordLocal, whenTerms) and an output, so a cached model that has one of them builds it too.
type walker struct {
	cache    *Cache
	key      string
	declared map[string]*cel.Type     // the scope variables and the locals so far
	notYet   map[string]bool          // the locals and entries that are not readable at this point
	conds    map[string]condComponent // the earlier entries that have a when and no forEach
	nulls    map[string]bool          // for each local: whether its own expression can give null
	allowed  map[string]bool          // what the when of the entry being walked holds (formScope.allowed)
	groups   map[string]settingsGroup // the inputs that are settings groups
	data     map[string]bool          // for a package: its data files, and whether each is text
	inputs   map[string]oam.PropertySchema
	env      *cel.Env
	sites    map[string]*site
}

// forms is what the form scan needs to know at this point of the walk.
func (w *walker) forms() *formScope {
	secrets := map[string]bool{}
	for name := range w.declared {
		if of, ok := strings.CutPrefix(name, secretsName+"."); ok {
			secrets[strings.TrimSuffix(of, ".name")] = true
		}
	}
	return &formScope{notYet: w.notYet, conds: w.conds, allowed: w.allowed, groups: w.groups, pkg: w.isPackage(), secrets: secrets}
}

// isPackage says whether the document is a package, whose scope holds `files`
// and the `platform.` functions.
func (w *walker) isPackage() bool { return w.declared[filesVar] != nil }

// nullScope is what mayBeNull needs at this point of the walk.
func (w *walker) nullScope() nullScope {
	return nullScope{declared: w.declared, locals: w.nulls}
}

// recordWhen notes the when of an earlier entry, which a later entry reads only where it holds.
// A when that can give null (nullScope.mayBeNull: an optional input read as it is, in a conditional
// or a local, or not) is skipped by the build as false, and the same value as a conditional test
// cannot be read at all.
func (w *walker) recordWhen(base string, p Component) error {
	terms, err := w.whenTerms(base+".when", p.When)
	if err != nil {
		return err
	}
	// A chain of && gives a bool or fails, so only a when that is one term can give null.
	w.conds[p.ID] = condComponent{terms: terms, nullable: len(terms) == 1 && w.nullScope().mayBeNull(terms[0]), pure: pureTerms(terms)}
	return nil
}

// recordLocal notes whether the expression of a local can give null, which its checked type does not say.
func (w *walker) recordLocal(path string, v Local) error {
	env, err := w.baseEnv()
	if err != nil {
		return err
	}
	root, err := holeRoot(env, v.Expr)
	if err != nil {
		return invalid(path, "%s", err)
	}
	w.nulls["locals."+v.Name] = w.nullScope().mayBeNull(root)
	return nil
}

// whenTerms parses a when again, as the form scan reads it, and returns its top-level && terms.
func (w *walker) whenTerms(path, when string) ([]celast.Expr, error) {
	env, err := w.baseEnv()
	if err != nil {
		return nil, err
	}
	root, err := holeRoot(env, when)
	if err != nil {
		return nil, invalid(path, "%s", err)
	}
	return andTerms(root), nil
}

// declare adds a variable to the scope of the sites that follow.
func (w *walker) declare(name string, t *cel.Type) error {
	w.declared[name] = t
	if w.env == nil {
		return nil
	}
	env, err := w.env.Extend(cel.Variable(name, t))
	if err != nil {
		return err
	}
	w.env = env
	return nil
}

func (w *walker) baseEnv() (*cel.Env, error) {
	if w.env == nil {
		opts := variables(w.declared)
		if w.isPackage() {
			opts = append(opts, platformFunctions()...)
		}
		env, err := newEnv(opts...)
		if err != nil {
			return nil, err
		}
		w.env = env
	}
	return w.env, nil
}

// site returns the compiled site at path, from the cache when its model identity, path
// and text are all there.
func (w *walker) site(path, text string, spec siteSpec) (*site, error) {
	if _, taken := w.sites[path]; taken {
		return nil, invalid(path, "two sites give the same path: a key that holds a dot or a bracket, or an integer key beside a string key of the same text, writes the path of another property")
	}
	k := cacheKey(w.key, path, text)
	s := w.cache.get(k)
	if s == nil {
		built, err := w.build(path, text, spec)
		if err != nil {
			return nil, err
		}
		s = w.cache.put(k, built)
	}
	w.sites[path] = s
	return s, nil
}

// cacheKey joins the model identity, the site path and the template text so that two different
// triples never make one key. The identity and the path carry their length, and the text is
// last. A separator byte would not do: a path and a text can hold any byte, a NUL included.
func cacheKey(identity, path, text string) string {
	return strconv.Itoa(len(identity)) + ":" + identity + strconv.Itoa(len(path)) + ":" + path + text
}

func (w *walker) build(path, text string, spec siteSpec) (*site, error) {
	env, err := w.baseEnv()
	if err != nil {
		return nil, err
	}
	if spec.loop != "" {
		if env, err = env.Extend(cel.Variable(spec.loop, spec.loopType)); err != nil {
			return nil, errors.Wrapf(err, "model: declare loop variable %q", spec.loop)
		}
	}
	var pieces []piece
	if spec.strict {
		inner, err := scanHole(text)
		if err != nil {
			return nil, invalid(path, "%s", err)
		}
		pieces = []piece{{text: inner, hole: true}}
	} else if pieces, err = splitTemplate(text); err != nil {
		return nil, invalid(path, "%s", err)
	}
	s := &site{single: len(pieces) == 1 && pieces[0].hole, loop: spec.loop, out: cel.StringType}
	// A property that is one hole is the one site that takes an optional value.
	// The value decides, not the type: CEL types some of them as dyn.
	s.optional = spec.property && s.single
	for _, p := range pieces {
		if !p.hole {
			s.segs = append(s.segs, segment{text: p.text})
			continue
		}
		ast, out, err := checkHole(env, path, p.text, w.forms(), w.declared, s.optional)
		if err != nil {
			return nil, err
		}
		if out.Kind() == types.DynKind && isRecordText(ast) {
			out = cel.StringType
		}
		switch {
		// The literal null, as the whole value or in a text, gives no name. The type null_type is
		// no proof of that: CEL gives it to `[inputs.tag, null][0]` too.
		case spec.name && ast.NativeRep().Expr().AsLiteral() == types.NullValue:
			return nil, invalid(path, "must give a string, got %s: write a string, a null has no text", out)
		case s.single:
			if err := stringKeys(out); err != nil {
				return nil, invalid(path, "%s", err)
			}
		case !s.single && !hasText(out):
			return nil, invalid(path, "a %s hole is not allowed in text: it has no text form, so make the hole the whole value or convert it", out)
		}
		if s.single {
			s.out = out
			s.inputPath = inputPathOf(ast)
		}
		var questions map[int64]string
		if w.isPackage() {
			if questions, err = platformCallsOf(path, ast, w.inputs); err != nil {
				return nil, err
			}
			s.questions = append(s.questions, questionsOf(ast)...)
			if s.single {
				s.possible = possibilityOf(ast.NativeRep().Expr(), w.inputs)
			}
			reads, err := fileReadsOf(path, ast, w.data)
			if err != nil {
				return nil, err
			}
			s.files = append(s.files, reads...)
			read := scopeReadsOf(ast.NativeRep().Expr())
			s.inputChains = append(s.inputChains, read.inputs...)
			s.localChains = append(s.localChains, read.localChains...)
			s.readsOther = s.readsOther || len(read.locals) > 0 || len(read.components) > 0
			s.readsSelfName = s.readsSelfName || readsIdent(ast, "self.name")
			if s.single {
				walkScope(ast.NativeRep().Expr(), func(e celast.Expr, global globalName) bool {
					if r, ok := fileReadOf(e, global); ok {
						s.file = &r
					}
					return false
				})
			}
		}
		s.reads = appendComponentReads(s.reads, ast, w.conds)
		s.readsLoop = s.readsLoop || spec.loop != "" && readsIdent(ast, spec.loop)
		s.inputReads = append(s.inputReads, inputReadsOf(ast)...)
		prog, err := env.Program(ast, cel.CostLimit(maxExpressionCost), cel.CostTrackerOptions(callCosts()...), cel.CustomDecorator(compareDecorator), cel.CustomDecorator(platformDecorator(questions)), cel.CustomDecorator(chargeDecorator), cel.InterruptCheckFrequency(interruptCheckFrequency))
		if err != nil {
			return nil, invalid(path, "%s", err)
		}
		s.segs = append(s.segs, segment{prog: prog})
	}
	if spec.check != nil {
		if err := spec.check(s.out); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// readsIdent tells whether ast reads the variable name of the scope, and not one of the
// same name that a comprehension or cel.bind binds.
func readsIdent(ast *cel.Ast, name string) bool {
	found := false
	walkScope(ast.NativeRep().Expr(), func(e celast.Expr, global globalName) bool {
		got, ok := global(e)
		found = found || ok && got == name
		return true
	})
	return found
}

// component compiles the sites of one entry of spec.components. ownRead is set
// where the traits of the entry read its own outputs.
func (w *walker) component(base string, p Component, ownRead bool) error {
	// The entry's own when reads nothing by its own guard: the sites below it run only when it is true.
	w.allowed = nil
	defer func() { w.allowed = nil }()
	if p.When != "" {
		_, err := w.site(base+".when", p.When, siteSpec{strict: true, check: func(out *cel.Type) error {
			if out.Kind() != types.BoolKind {
				return invalid(base+".when", "must give a bool, got %s", out)
			}
			return nil
		}})
		if err != nil {
			return err
		}
		terms, err := w.whenTerms(base+".when", p.When)
		if err != nil {
			return err
		}
		w.allowed = w.forms().allowedBy(terms)
	}
	var spec siteSpec
	if p.ForEach != nil {
		in, err := w.site(base+".forEach.in", p.ForEach.In, siteSpec{strict: true, check: func(out *cel.Type) error {
			if out.Kind() != types.ListKind {
				return invalid(base+".forEach.in", "must give a list, got %s", out)
			}
			return nil
		}})
		if err != nil {
			return err
		}
		spec.loop, spec.loopType = p.ForEach.As, in.out.Parameters()[0]
	}
	if p.Name != "" {
		// A name that can only give something else than a string fails every build that emits
		// the component, so the model is refused. A dyn is known when it is built, and so is what
		// a null_type gives: w.build has refused the literal null before this check.
		named := spec
		named.name = true
		named.check = func(out *cel.Type) error {
			if k := out.Kind(); k != types.StringKind && k != types.DynKind && k != types.NullTypeKind {
				return invalid(base+".name", "must give a string, got %s", out)
			}
			return nil
		}
		if _, err := w.site(base+".name", p.Name, named); err != nil {
			return err
		}
	}
	props := spec
	props.property = true
	if err := w.walkMap(base+".properties", p.Properties, props); err != nil {
		return err
	}
	// The traits, and only they, read the entry's own outputs (order.go).
	if ownRead {
		if err := w.declareEntry(p.ID); err != nil {
			return err
		}
	}
	for j, t := range p.Traits {
		tbase := base + ".traits[" + strconv.Itoa(j) + "]"
		if t.When != "" {
			// A trait's when has the scope of an entry's: no loop variable (spec is not passed).
			_, err := w.site(tbase+".when", t.When, siteSpec{strict: true, check: func(out *cel.Type) error {
				if out.Kind() != types.BoolKind {
					return invalid(tbase+".when", "must give a bool, got %s", out)
				}
				return nil
			}})
			if err != nil {
				return err
			}
		}
		// The properties of a trait are built only where its when is true too.
		entry := w.allowed
		if t.When != "" {
			terms, err := w.whenTerms(tbase+".when", t.When)
			if err != nil {
				return err
			}
			if held := w.forms().allowedBy(terms); held != nil {
				maps.Copy(held, entry)
				w.allowed = held
			}
		}
		err := w.walkMap(tbase+".properties", t.Properties, props)
		w.allowed = entry
		if err != nil {
			return err
		}
	}
	notes := make(map[string]any, len(p.Annotations))
	for k, v := range p.Annotations {
		notes[k] = v
	}
	return w.walkMap(base+".annotations", notes, spec)
}

// walkMap compiles the strings below a map, in sorted key order. A key is literal text: a
// `${` in one is refused, whether it is a hole or an escape.
func (w *walker) walkMap(path string, m map[string]any, spec siteSpec) error {
	entries := make([]entry, 0, len(m))
	for k, v := range m {
		entries = append(entries, entry{k, v})
	}
	return w.walkEntries(path, entries, spec)
}

// walkAnyMap is walkMap for a free-form map whose keys are not all strings, which yaml.v3 gives as
// map[any]any. The text of a key is its path segment, so the integer key 1 and the string key "1"
// are two entries with one path, and the map is refused, whether or not either value is a template:
// only one of the two would be built.
func (w *walker) walkAnyMap(path string, m map[any]any, spec siteSpec) error {
	entries := make([]entry, 0, len(m))
	for k, v := range m {
		entries = append(entries, entry{keyText(k), v})
	}
	slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.key, b.key) })
	for i := 1; i < len(entries); i++ {
		if key := entries[i].key; key == entries[i-1].key {
			return invalid(path+"."+key, "two keys of the map give the same path")
		}
	}
	return w.walkEntries(path, entries, spec)
}

// entry is one key of a map, as the text of the key, with its value.
type entry struct {
	key string
	val any
}

// keyText is the text of a map key that is not a string: 1 gives "1", true gives "true", null gives "null".
func keyText(k any) string {
	if k == nil {
		return "null"
	}
	return fmt.Sprint(k)
}

func (w *walker) walkEntries(path string, entries []entry, spec siteSpec) error {
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
	for _, e := range entries {
		kp := path + "." + e.key
		if strings.Contains(e.key, holeOpen) {
			return invalid(kp, "a %q in a map key is not allowed: a key is literal text, so neither a hole nor an escape works there", holeOpen)
		}
		if err := w.walk(kp, e.val, spec); err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) walk(path string, v any, spec siteSpec) error {
	switch x := v.(type) {
	case string:
		_, err := w.site(path, x, spec)
		return err
	case map[string]any:
		return w.walkMap(path, x, spec)
	case map[any]any:
		return w.walkAnyMap(path, x, spec)
	case []any:
		for i, e := range x {
			if err := w.walk(path+"["+strconv.Itoa(i)+"]", e, spec); err != nil {
				return err
			}
		}
	}
	return nil
}

// piece is a run of literal text or the source of one hole.
type piece struct {
	text string
	hole bool
}

// splitTemplate cuts s into literal text and holes. `$${` writes a literal `${`. Any
// other `$` is text. The end of a hole is found as scanHole finds it.
func splitTemplate(s string) ([]piece, error) {
	var pieces []piece
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			pieces = append(pieces, piece{text: lit.String()})
			lit.Reset()
		}
	}
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "$"+holeOpen):
			lit.WriteString(holeOpen)
			i += 1 + len(holeOpen)
		case strings.HasPrefix(s[i:], holeOpen):
			end, err := holeEnd(s, i+len(holeOpen))
			if err != nil {
				return nil, err
			}
			inner := s[i+len(holeOpen) : end]
			if strings.TrimSpace(inner) == "" {
				return nil, errors.New("the ${ } hole is empty")
			}
			flush()
			pieces = append(pieces, piece{text: inner, hole: true})
			i = end + 1
		default:
			lit.WriteByte(s[i])
			i++
		}
	}
	flush()
	return pieces, nil
}

// hasText reports whether a value of type t has a text form inside mixed text.
func hasText(t *cel.Type) bool {
	switch t.Kind() {
	case types.StringKind, types.IntKind, types.UintKind, types.DoubleKind, types.BoolKind, types.NullTypeKind:
		return true
	default:
		return false
	}
}

// stringKeys refuses a map type whose keys are not strings, at any depth. A document
// has string keys only.
func stringKeys(t *cel.Type) error {
	if t.Kind() == types.MapKind {
		if p := t.Parameters(); len(p) == 2 && p[0].Kind() != types.StringKind && p[0].Kind() != types.DynKind {
			return errors.Errorf("map keys must be strings, got %s", p[0])
		}
	}
	for _, p := range t.Parameters() {
		if err := stringKeys(p); err != nil {
			return err
		}
	}
	return nil
}

// Eval runs the expression site named by path and returns the Go value and the actual
// cost. A single hole gives int64, uint64, float64, bool, string, []byte, []any,
// map[string]any or nil. A template with text gives a string. A failure names the site.
//
// A map of the inputs that the result passes on holds the fields the input wrote and those that
// have a default, and not the declared fields that are null.
func (c *Compiled) Eval(path string, sc Scope) (any, int64, error) {
	if err := sc.filled.err(); err != nil {
		return nil, 0, err
	}
	return c.eval(path, sc, false)
}

// eval is Eval. With keepNulls the result stays something an expression reads again (a local, the
// list of a forEach), so it keeps the filled nulls and its maps are recorded as filled.
func (c *Compiled) eval(path string, sc Scope, keepNulls bool) (any, int64, error) {
	v, cost, err := c.evalSite(path, sc, keepNulls)
	if err != nil {
		err = c.atPath(path, err)
	}
	return v, cost, err
}

// atPath puts path on err, a failure there, where the document is a package: a
// caller names the line of that path. A model's path is none of the package's, so
// its failures carry none, and the one of the package's entry stands outside them.
func (c *Compiled) atPath(path string, err error) error {
	if c.pkg == nil {
		return err
	}
	return &FieldError{Path: path, Err: err}
}

// evalSite is eval without the path on the error.
func (c *Compiled) evalSite(path string, sc Scope, keepNulls bool) (any, int64, error) {
	s := c.sites[path]
	if s == nil {
		return nil, 0, errors.Errorf("model: %s is not an expression site", path)
	}
	if err := s.checkComponentReads(path, sc.Components); err != nil {
		return nil, 0, err
	}
	// A file read alone is the file, converted once for the expansion: no program
	// runs, so it is neither charged nor held to the bound of a result.
	if s.file != nil {
		if err := sc.budget.checkDeadline(); err != nil {
			return nil, 0, errors.Wrapf(err, "model: evaluate %s", path)
		}
		return sc.files.value(*s.file), 0, nil
	}
	act := make(map[string]any, len(c.inputs)+len(sc.Locals)+len(sc.Components)+4)
	for _, n := range c.inputs {
		act["inputs."+n] = sc.Inputs[n]
	}
	for _, n := range c.features {
		if group, ok := sc.Inputs[n].(map[string]any); ok {
			act["inputs."+n+"."+switchField] = group[switchField]
		}
	}
	act["self.name"] = sc.Self.Name
	act["self.application"] = sc.Self.Application
	act["self.selector"] = sc.Self.selector()
	act["self.namespace"] = sc.Self.namespaceValue()
	if c.pkg != nil {
		act["self.namespace"] = sc.Self.Namespace
		act["self.package.name"] = c.pkg.name
		act["self.package.version"] = c.pkg.version
		act[filesVar] = sc.files.text
		act[base64Var] = sc.files.base64
		for _, n := range c.pkg.secrets {
			// A secret with no name is null, as an input nobody wrote is.
			if v, ok := sc.secrets[n]; ok {
				act[secretVar(n)] = v
			} else {
				act[secretVar(n)] = nil
			}
		}
	}
	for n, v := range sc.Locals {
		act["locals."+n] = v
	}
	for id, outs := range sc.Components {
		act["components."+id] = outs
	}
	if s.loop != "" {
		act[s.loop] = sc.Loop
	}
	ctx := sc.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	budget := newCompareBudget()
	budget.filled = sc.filled
	budget.platform = sc.platform
	budget.asked = sc.asked
	act[compareBudgetName] = budget
	var cost int64
	var text strings.Builder
	for _, seg := range s.segs {
		if seg.prog == nil {
			if text.Len()+len(seg.text) > maxValueSize {
				return nil, cost, textSizeError(path)
			}
			text.WriteString(seg.text)
			continue
		}
		if err := sc.budget.checkDeadline(); err != nil {
			return nil, cost, errors.Wrapf(err, "model: evaluate %s", path)
		}
		val, det, err := seg.prog.ContextEval(ctx, act)
		if n := det.ActualCost(); n != nil {
			spent := int64(min(*n, math.MaxInt64))
			cost += spent
			if err := sc.budget.chargeCost(spent); err != nil {
				return nil, cost, errors.Wrapf(err, "model: evaluate %s", path)
			}
		}
		if budget.exhausted() {
			return nil, cost, siteError(path, compareStopError(), sc.budget)
		}
		if err != nil {
			return nil, cost, siteError(path, err, sc.budget)
		}
		if err := sc.budget.checkDeadline(); err != nil {
			return nil, cost, errors.Wrapf(err, "model: evaluate %s", path)
		}
		if s.single {
			if opt, ok := val.(*types.Optional); ok && s.optional {
				if !opt.HasValue() {
					return nil, cost, nil
				}
				val = opt.GetValue()
			}
			conv := converter{left: maxResultElements, filled: sc.filled, keepNulls: keepNulls}
			out, err := conv.toGo(val)
			if errors.Is(err, errResultSize) {
				return nil, cost, errors.Errorf("%w: %s: the result holds more than %d elements or bytes", ErrCostLimit, path, maxResultElements)
			}
			if err != nil {
				return nil, cost, errors.Errorf("model: evaluate %s: %w", path, err)
			}
			return out, cost, nil
		}
		t, err := textOf(val)
		if err != nil {
			return nil, cost, errors.Errorf("model: evaluate %s: %w", path, err)
		}
		if text.Len()+len(t) > maxValueSize {
			return nil, cost, textSizeError(path)
		}
		text.WriteString(t)
	}
	return text.String(), cost, nil
}

// textSizeError is the failure of a text that would hold more than maxValueSize bytes, the same
// limit toGo applies to a string from a single hole.
func textSizeError(path string) error {
	return errors.Errorf("%w: %s: the text holds more than %d bytes", ErrCostLimit, path, maxValueSize)
}

// refusal is a failure that this package words itself. Its text holds no value of an input, so
// siteError passes it on.
type refusal struct{ error }

func (r refusal) Unwrap() error { return r.error }

// refuse and refusef are the error values of a refusal, for a function inside an expression.
func refuse(err error) ref.Val { return types.WrapErr(refusal{err}) }

func refusef(format string, args ...any) ref.Val { return refuse(errors.Errorf(format, args...)) }

// celReasons are the failures of cel-go that are reported: the start of its text and what is
// printed for it. The rest of that text can hold a value of an input.
var celReasons = []struct{ start, reason string }{
	{"no such key", "no such key"},
	{"index ", "index out of bounds"},
	{"optional index ", "index out of bounds"},
	{"division by zero", "division by zero"},
	{"modulus by zero", "modulus by zero"},
	{"no such overload", "no such overload"},
	{"integer overflow", "integer overflow"},
	{"unsigned integer overflow", "integer overflow"},
	{"type conversion error", "invalid type conversion"},
	{"invalid RFC 3339 timestamp", "invalid type conversion"},
	{"lists.range: ", "lists.range: the size is not allowed"},
	{"illegal base64 data", "illegal base64 data"},
	{"error parsing regexp", "invalid regular expression"},
	{"regular expression has more than one capturing group", "regular expression has more than one capturing group"},
	{"invalid replacement string", "invalid replacement string"},
	{"replacement string references group", "invalid replacement string"},
	{"error during formatting", "format: an argument does not fit its clause"},
	{"could not parse formatting clause", "format: a clause is not read"},
	{"unexpected end of string", "format: the string ends inside a clause"},
	// cel-go's network library, whose texts quote the address
	{"IP Address ", "not an IP address"},
	{"IP address ", "an IP address with a zone is not allowed"},
	{"IPv4-mapped IPv6 address ", "an IPv4-mapped IPv6 address is not allowed"},
	{"CIDR ", "not a CIDR"},
}

// siteError names the site in an evaluation failure and marks a cost-limit stop. An interrupt
// names the limit of the build it belongs to, where the evaluation has one. The failure of an
// expression quotes no value of an input (docs/kurel/design.md): it says a refusal of this
// package as written, a failure of cel-go by a reason of celReasons, and any other as
// "evaluation failed". It does not wrap the cel-go error, so a caller that prints the chain does
// not show it. A refusal of a component's output query (its kind's, or the engine's of a name,
// label or annotation) and of a read of an output does not pass here and can quote one (README.md
// "Errors").
func siteError(path string, err error, budget *buildBudget) error {
	if errors.Is(err, interpreter.InterruptError{}) {
		if budget != nil {
			return errors.Errorf("%w: %s: %s (limit %s)", ErrLimit, path, deadlineMessage, budget.timeout)
		}
		return errors.Errorf("%w: %s: %s", ErrLimit, path, deadlineMessage)
	}
	var stop interpreter.EvalCancelledError
	if errors.As(err, &stop) && stop.Cause == interpreter.CostLimitExceeded {
		if stop.Message == chargeStopMessage {
			return errors.Errorf("%w: %s: %s", ErrCostLimit, path, chargeStopMessage)
		}
		return errors.Errorf("%w: %s: more than %d", ErrCostLimit, path, maxExpressionCost)
	}
	var own refusal
	if errors.As(err, &own) {
		return errors.Errorf("model: evaluate %s: %w", path, own)
	}
	for _, r := range celReasons {
		if strings.HasPrefix(err.Error(), r.start) {
			return errors.Errorf("model: evaluate %s: %s", path, r.reason)
		}
	}
	return errors.Errorf("model: evaluate %s: evaluation failed", path)
}

// textOf is the text of a value inside mixed text. A double takes the form of CEL
// string(x): 1.0 gives "1" and 100000000.0 gives "1e+08". A null and a NaN or an
// infinity have no text.
func textOf(v ref.Val) (string, error) {
	switch x := v.(type) {
	case types.String:
		return string(x), nil
	case types.Int:
		return strconv.FormatInt(int64(x), 10), nil
	case types.Uint:
		return strconv.FormatUint(uint64(x), 10), nil
	case types.Bool:
		return strconv.FormatBool(bool(x)), nil
	case types.Double:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", errors.Errorf("%w: %v", ErrNonFinite, f)
		}
		return strconv.FormatFloat(f, 'g', -1, 64), nil
	case types.Null:
		return "", errors.New("a null value has no text form: write the hole alone to keep null, or test it with == null")
	}
	return "", errors.Errorf("a %s value has no text form", v.Type())
}

// errResultSize stops the copy of a result that holds more than maxResultElements elements.
// Eval turns it into a failure that wraps ErrCostLimit and names the site.
var errResultSize = errors.New("model: result holds too many elements")

// converter copies CEL results to Go data and counts the list elements and map entries it makes.
// For json.encode and yaml.encode, encoding is set and text is the bytes that are left for the
// written form: every string and key, a few bytes for each element, and for yaml the indent of
// each line, indent times depth. It is a bound while the value is walked; the written result is
// checked again.
type converter struct {
	left          int
	encoding      bool
	text          int
	indent, depth int
	// filled names the keys of an input map that hold a filled null. The copy leaves them out,
	// or with keepNulls keeps them and is recorded the same way.
	filled    *filled
	keepNulls bool
}

// write counts n bytes of the written form that hold newlines line breaks.
func (c *converter) write(n, newlines int) error {
	if !c.encoding {
		return nil
	}
	// a long line is folded, so it counts one break for each 40 bytes too
	c.text -= n + 2 + c.indent*c.depth*(1+newlines+n/40)
	if c.text < 0 {
		return errResultSize
	}
	return nil
}

// take counts one element and reports errResultSize when the budget is spent.
func (c *converter) take() error {
	return c.takeN(1)
}

// takeN counts n units and reports errResultSize when the budget is spent.
func (c *converter) takeN(n int) error {
	c.left -= n
	if c.left < 0 {
		return errResultSize
	}
	return nil
}

// toGo converts a CEL result to plain Go data. Lists and maps convert at every depth, and
// together they hold at most maxResultElements elements, and each byte of a bytes value counts
// as one element. A map key must be a string, a double must be finite, and a bytes value is a
// copy.
func toGo(v ref.Val) (any, error) {
	c := converter{left: maxResultElements}
	return c.toGo(v)
}

func (c *converter) toGo(v ref.Val) (any, error) {
	switch x := v.(type) {
	case types.Null:
		return nil, nil
	case types.Bool:
		return bool(x), nil
	case types.Int:
		return int64(x), nil
	case types.Uint:
		return uint64(x), nil
	case types.Double:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, errors.Errorf("%w: %v", ErrNonFinite, f)
		}
		return f, nil
	case types.String:
		if len(x) > maxValueSize {
			return nil, errors.Errorf("%w: a string holds more than %d bytes", ErrCostLimit, maxValueSize)
		}
		if c.encoding {
			if err := c.write(len(x), strings.Count(string(x), "\n")); err != nil {
				return nil, err
			}
		}
		return string(x), nil
	case types.Bytes:
		if err := c.takeN(len(x)); err != nil {
			return nil, err
		}
		if err := c.write(len(x)/3*4, 0); err != nil {
			return nil, err
		}
		return append([]byte{}, x...), nil
	case types.Timestamp, types.Duration, quantityValue, ext.IP, ext.CIDR:
		return nil, errors.Errorf("a %s value has no place in a document: write string(value)", v.Type().TypeName())
	case traits.Mapper:
		out := map[string]any{}
		c.depth++
		defer func() { c.depth-- }()
		nulls := c.filled.nulls(x.Value())
		// every key is read before either error, so the Go map order does not choose between them.
		// The walk is paid before it fails: || drops an error, so a loop could walk the map again
		var keys []types.String
		entries, stringKeys := 0, true
		for it := x.Iterator(); it.HasNext() == types.True; {
			k, ok := it.Next().(types.String)
			entries++
			stringKeys = stringKeys && ok
			keys = append(keys, k)
		}
		err := c.takeN(entries)
		if !stringKeys {
			return nil, errors.New("map keys must be strings")
		}
		if err != nil {
			return nil, err
		}
		// in key order, the error names the same value in every build
		slices.Sort(keys)
		for _, k := range keys {
			// A caller can write into the inputs of a scope: only a key that is still null is left out.
			if _, null := nulls[string(k)]; null && !c.keepNulls && x.Get(k) == types.NullValue {
				continue
			}
			if len(k) > maxValueSize {
				return nil, errors.Errorf("%w: a map key holds more than %d bytes", ErrCostLimit, maxValueSize)
			}
			// the copy hashes the key twice, to read the entry and to insert it, so a long key costs
			// a step for each 1,024 bytes twice, as in a map comparison. A key under 1,024 bytes is free.
			if err := c.takeN(2 * (len(k) / compareBytesPerStep)); err != nil {
				return nil, err
			}
			if err := c.write(len(k), 0); err != nil {
				return nil, err
			}
			e, err := c.toGo(x.Get(k))
			if err != nil {
				return nil, err
			}
			out[string(k)] = e
		}
		if c.keepNulls {
			c.filled.record(out, nulls)
			if c.filled.unwritten(x.Value()) {
				c.filled.markUnwritten(out)
			}
		} else if len(out) == 0 && c.filled.unwritten(x.Value()) {
			// A settings group nobody wrote, with no value in it, is not written.
			return nil, nil
		}
		return out, nil
	case traits.Lister:
		out := []any{}
		c.depth++
		defer func() { c.depth-- }()
		for it := x.Iterator(); it.HasNext() == types.True; {
			if err := c.take(); err != nil {
				return nil, err
			}
			if err := c.write(0, 0); err != nil {
				return nil, err
			}
			e, err := c.toGo(it.Next())
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
		return out, nil
	}
	return nil, errors.Errorf("a %s value has no place in a document", v.Type())
}
