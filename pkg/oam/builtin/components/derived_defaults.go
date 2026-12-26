package components

import (
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// The derived-defaults table (go-kure/launcher#1631, docs/oam/design-derived-defaults.md).
//
// A higher-level type over a kind fills a value the kind leaves to the author, so
// the kind keeps no launcher opinion. One table holds every row and one rule,
// DerivedDefaultsRule, applies the rows of its type and emits the kind component
// under the component's own name. The kind then parses what the rule wrote, so its
// checks, its policy and its bounds apply unchanged and nothing of its schema is
// repeated. A new default is a row; a new type is one entry of derivedTypes.
//
// A row's path is written as the go-kure/launcher#1818 field markers write theirs,
// in the grammar of ParsePodSpecPath from the root of the emitted object (so it
// starts with `spec.`); the table reads it with that function. A row addresses a
// map path only (no `[]` and no `{}`) and fills only where every parent map on the
// way is authored, so the table never builds half a parent that the kind would then
// refuse for another reason. An absent key and a null both count as left out.

// derivation says where a row's value comes from.
type derivation int

const (
	// fromConstant is the same value for every component of the type.
	fromConstant derivation = iota
	// fromName is the component's name followed by the row's suffix.
	fromName
)

// guard is the one condition a row may carry. The zero guard is none: the row
// fills whenever the field is left out.
type guard int

// guardServiceAccount stops the row when the pod names a service account:
// serviceAccountName, or the deprecated alias serviceAccount that the raw
// workload kinds still take. A key written as "" or null names none.
const guardServiceAccount guard = 1

// defaultRow is one default: at path, fill value when the author left it out.
type defaultRow struct {
	// path is the field, from the root of the emitted object (`spec.secretName`).
	path   string
	from   derivation
	value  any    // fromConstant
	suffix string // fromName: appended to the component's name
	unless guard
}

// derivedKindHandler is what a higher-level type needs of the kind it builds on.
type derivedKindHandler interface {
	oam.ComponentHandler
	oam.ComponentObjectProvider
	oam.PropertySchemaProvider
}

// derivedType is one higher-level type: its role name, the kind it builds on and
// its rows. The role names are the one place the maintainer may rename a type
// (go-kure/launcher#1631: before the first stable release).
type derivedType struct {
	role    string
	kind    string
	handler derivedKindHandler
	rows    []defaultRow
}

// pod is the guarded constant of the pod's service-account token, at the pod spec
// path of the kind's object.
func tokenRow(podSpecPath string) defaultRow {
	return defaultRow{path: podSpecPath + ".automountServiceAccountToken", from: fromConstant, value: false, unless: guardServiceAccount}
}

// derivedTypes is the table.
var derivedTypes = []derivedType{
	{role: "tls-certificate", kind: "certificate", handler: &CertificateHandler{},
		rows: []defaultRow{{path: "spec.secretName", from: fromName, suffix: "-tls"}}},
	{role: "hardened-deployment", kind: "deployment", handler: &DeploymentHandler{},
		rows: []defaultRow{tokenRow("spec.template.spec")}},
	{role: "hardened-statefulset", kind: "statefulset", handler: &StatefulsetHandler{},
		rows: []defaultRow{tokenRow("spec.template.spec")}},
	{role: "hardened-daemonset", kind: "daemonset", handler: &DaemonsetHandler{},
		rows: []defaultRow{tokenRow("spec.template.spec")}},
	{role: "hardened-job", kind: "job", handler: &JobHandler{},
		rows: []defaultRow{tokenRow("spec.template.spec")}},
	{role: "hardened-cronjob", kind: "cronjob", handler: &CronjobHandler{},
		rows: []defaultRow{tokenRow("spec.jobTemplate.spec.template.spec")}},
}

// DerivedDefaultsRules returns the lowering rule of every type of the table, keyed
// by the role name the type is registered under (registry.ComponentLoweringRules).
// It panics on a row that does not read, or on a kind that declares outputs of its
// own, which the rule would have to forward: both are defects of the table.
func DerivedDefaultsRules() map[string]oam.ComponentLoweringRule {
	return maps.Clone(derivedDefaultsRules())
}

// derivedDefaultsRules builds the rules once: a rule is a value over the table,
// and building one reads its kind's whole schema to check its rows.
var derivedDefaultsRules = sync.OnceValue(func() map[string]oam.ComponentLoweringRule {
	out := make(map[string]oam.ComponentLoweringRule, len(derivedTypes))
	for _, t := range derivedTypes {
		out[t.role] = newDerivedDefaultsRule(t)
	}
	return out
})

// DerivedDefaultsRule is the one rule that applies a derivedType's rows.
type DerivedDefaultsRule struct {
	t derivedType
	// keys holds each row's path below `spec`, one key per segment.
	keys [][]string
}

func newDerivedDefaultsRule(t derivedType) DerivedDefaultsRule {
	if _, own := t.handler.(oam.OutputProvider); own {
		panic("components: the kind " + t.kind + " declares outputs of its own, which the rule of " + t.role + " does not forward")
	}
	r := DerivedDefaultsRule{t: t}
	props := t.handler.PropertySchema()
	for _, row := range t.rows {
		steps, err := ParsePodSpecPath(row.path)
		if err != nil {
			panic("components: the row " + row.path + " of " + t.role + ": " + err.Error())
		}
		keys := make([]string, 0, len(steps)-1)
		for _, s := range steps[1:] {
			if s.Items || s.Values {
				panic("components: the row " + row.path + " of " + t.role + " addresses an array or a map of values; a row addresses a map path")
			}
			keys = append(keys, s.Key)
		}
		if _, ok := props[keys[0]]; !ok {
			panic("components: the row " + row.path + " of " + t.role + " names " + keys[0] + ", which the kind " + t.kind + " does not publish")
		}
		r.keys = append(r.keys, keys)
	}
	return r
}

// ComponentType claims the role name.
func (r DerivedDefaultsRule) ComponentType() string { return r.t.role }

// describe is what a published description says of the row.
func (row defaultRow) describe() string {
	var what string
	switch row.from {
	case fromName:
		what = fmt.Sprintf("the component name followed by %q", row.suffix)
	default:
		what = fmt.Sprintf("%v", row.value)
	}
	if row.unless == guardServiceAccount {
		what += ", unless the pod names a service account (serviceAccountName or the alias serviceAccount)"
	}
	return what
}

// PropertySchema is the kind's schema with the row paths optional and described.
// The kind's own entries are copied as they are, bounds included
// (oam.DeclareBounds writes them onto the entries).
func (r DerivedDefaultsRule) PropertySchema() map[string]oam.PropertySchema {
	m := maps.Clone(r.t.handler.PropertySchema())
	for i, row := range r.t.rows {
		keys := r.keys[i]
		s := m[keys[0]]
		if len(keys) == 1 {
			s.Required = false
		}
		s.Description += " The type " + r.t.role + " fills " + strings.Join(keys, ".") + " with " + row.describe() + " when it is left out."
		// A constant is a default; only a value built from the name is derived.
		if len(keys) == 1 && row.from == fromName {
			s.Derived, s.DerivedKind = fmt.Sprintf("The component name followed by %q.", row.suffix), oam.DerivedName
		}
		m[keys[0]] = s
	}
	// The three properties the engine reads off a kind component, which the kind's own
	// schema never lists: the type publishes them as the kind does.
	m[oam.ObjectNameProperty] = oam.PropertySchema{
		Type:        oam.PropertyTypeString,
		Derived:     "The component name.",
		DerivedKind: oam.DerivedName,
		Description: "The name of the object this component generates, in place of the component name, as on the kind " + r.t.kind + ".",
	}
	m[oam.ObjectLabelsProperty] = withStringValues(oam.PropertySchema{
		Type: oam.PropertyTypeObject, AdditionalProperties: true,
		Description: "Labels for the object this component generates, as a map of strings, as on the kind " + r.t.kind + ". They go on the object's own metadata only.",
	})
	m[oam.ObjectAnnotationsProperty] = withStringValues(oam.PropertySchema{
		Type: oam.PropertyTypeObject, AdditionalProperties: true,
		Description: "Annotations for the object this component generates, as a map of strings, as on the kind " + r.t.kind + ". They go on the object's own metadata only.",
	})
	return m
}

// EmitsAuthoredComponents implements oam.AuthoredComponentEmitter: the kind component
// carries the author's values and the rows the rule filled, nothing rendered from the
// platform, so the engine treats it as the plain kind's authored component. The kind's
// capability fill (a StatefulSet claim's storage class) and its authored checks then
// run, as they do on the kind.
func (r DerivedDefaultsRule) EmitsAuthoredComponents() bool { return true }

// LoweringTargets declares the kind the rule emits.
func (r DerivedDefaultsRule) LoweringTargets() oam.LoweringTargets {
	return oam.LoweringTargets{ComponentTypes: []string{r.t.kind}}
}

// ContractMetadata implements oam.ContractDescriber. The rule declares the
// platform need of the kind it lowers into (tls-certificate: cert-manager.io).
func (r DerivedDefaultsRule) ContractMetadata() oam.ContractMetadata {
	meta := oam.ContractMetadata{Family: r.t.role, Version: builtin.ContractVersion, Level: oam.LevelComposite}
	if group, ok := platformNeedsByKind[r.t.kind]; ok {
		meta.PlatformNeeds = []oam.PlatformNeed{{Capability: group}}
	}
	return meta
}

// asJSON returns v as the JSON the kind's decode reads it as (decodeKindSpec), so the
// row walk and the guard read what the kind reads: a named map type is a map, a named
// string type or a pointer to a string is that string. A value a document holds, a
// map[string]any or a string, stands as it is; so does a null, which the callers have
// already told from a value (authoredValue). Only the value read is rewritten, never the
// whole property tree: the kind decodes the rest itself.
func asJSON(v any) any {
	switch v.(type) {
	case nil, string, map[string]any:
		return v
	}
	return jsonValue(deepCopyValue(v))
}

// namesServiceAccount reports whether the pod spec map names a service account.
// The kind's strict decode matches a key without regard to case, so `ServiceAccountName`
// names one too (authoredSpelling).
func namesServiceAccount(pod map[string]any) bool {
	for _, name := range []string{"serviceAccountName", "serviceAccount"} {
		// An explicit null names none, a typed nil of a Go caller included.
		v, set := authoredValue(pod, authoredSpelling(pod, name))
		if !set {
			continue
		}
		if s, isString := asJSON(v).(string); !isString || s != "" {
			return true
		}
	}
	return false
}

// setLeftOut returns m with the row's value written at keys, copying every map
// on the way, the path it wrote as the document spells it, and whether it wrote
// one. It writes nothing where a parent map is not authored, where the guard stops
// the row, or where the field is authored. A key is matched without regard to
// case, as the kind's strict decode matches it, and the value goes under the
// spelling the document used, so the decode never sees one field twice
// (authoredSpelling).
func setLeftOut(m map[string]any, keys []string, row defaultRow, value any) (map[string]any, string, bool) {
	key := authoredSpelling(m, keys[0])
	if len(keys) > 1 {
		// A parent that is null, a nil map of a Go caller included, is not authored.
		raw, _ := authoredValue(m, key)
		child, ok := asJSON(raw).(map[string]any)
		if !ok {
			return m, "", false
		}
		filled, path, ok := setLeftOut(child, keys[1:], row, value)
		if !ok {
			return m, "", false
		}
		out := maps.Clone(m)
		out[key] = filled
		return out, key + "." + path, true
	}
	if row.unless == guardServiceAccount && namesServiceAccount(m) {
		return m, "", false
	}
	if _, authored := authoredValue(m, key); authored {
		return m, "", false
	}
	out := maps.Clone(m)
	out[key] = value
	return out, key, true
}

// fill returns the properties of the kind component: the authored ones without
// `objectName`, with each row written where the author left it out, and the
// paths it wrote, each with the reference the report names the fill by.
func (r DerivedDefaultsRule) fill(comp *oam.Component) (map[string]any, map[string]string) {
	props := maps.Clone(comp.Properties)
	if props == nil {
		props = map[string]any{}
	}
	delete(props, oam.ObjectNameProperty)
	filled := map[string]string{}
	for i, row := range r.t.rows {
		value := row.value
		if row.from == fromName {
			value = comp.Name + row.suffix
		}
		if out, path, wrote := setLeftOut(props, r.keys[i], row, value); wrote {
			props = out
			filled[path] = r.t.role + "." + path
		}
	}
	if len(filled) == 0 {
		filled = nil
	}
	return props, filled
}

// name resolves the name of the object member, the kind component the rule emits
// for comp: the author's objectName, else the Naming hook's answer under the
// object role, else the component name: what the engine does for the plain kind.
func (r DerivedDefaultsRule) name(comp *oam.Component, lctx oam.LoweringContext, member *oam.Component) error {
	spec := memberNameSpec(r.t.handler, oam.NameRoleObject)
	name, named, err := parseRawStringField(comp.Properties, oam.ObjectNameProperty, oam.ObjectNameProperty)
	if err != nil {
		return err
	}
	if named {
		spec.Property, spec.Authored = oam.ObjectNameProperty, name
	}
	lctx.Component = comp
	if err := lctx.ResolveMemberName(member, spec); err != nil {
		return errors.Wrapf(err, "naming the %s", r.t.kind)
	}
	return nil
}

// LowerComponent emits the one kind component, named as the kind names it.
func (r DerivedDefaultsRule) LowerComponent(comp *oam.Component, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	props, filled := r.fill(comp)
	member := oam.Component{
		Name:        comp.Name,
		Type:        r.t.kind,
		Properties:  props,
		Traits:      comp.Traits,
		Annotations: maps.Clone(comp.Annotations),
		Filled:      filled,
	}
	if err := r.name(comp, lctx, &member); err != nil {
		return oam.LoweringResult{}, err
	}
	return oam.LoweringResult{Components: []oam.Component{member}}, nil
}

// EndpointsNamed implements oam.NamedEndpointProvider: the kind's own endpoints, asked
// of the kind after the rows apply, so a hardened type answers what the plain kind does.
// The query is prepared as the engine prepares it for the plain kind (queryProvider),
// by the same code the lowering uses: `objectName` is resolved as a name
// (DerivedDefaultsRule.name), and `labels` and `annotations` are checked and taken off
// the properties (oam.ReadObjectMetadata), which the kind's strict decode would
// otherwise refuse as unknown fields. A kind that answers no endpoints refuses nothing
// here, as it does not at its own query.
func (r DerivedDefaultsRule) EndpointsNamed(comp *oam.Component, lctx oam.LoweringContext) ([]netpol.Endpoint, error) {
	p, ok := r.t.handler.(oam.EndpointProvider)
	if !ok {
		return nil, nil
	}
	member, err := r.queryMember(comp, lctx)
	if err != nil {
		return nil, err
	}
	return p.Endpoints(&member)
}

// queryMember is the kind component the rule asks the kind a question about: comp
// with the rows applied, named as the lowering names it, and its object metadata read.
func (r DerivedDefaultsRule) queryMember(comp *oam.Component, lctx oam.LoweringContext) (oam.Component, error) {
	member := *comp
	member.Type = r.t.kind
	member.Properties, _ = r.fill(comp)
	if err := r.name(comp, lctx, &member); err != nil {
		return oam.Component{}, err
	}
	return oam.ReadObjectMetadata(member, r.t.handler)
}

// Outputs implements oam.OutputProvider: the kind's one object under
// oam.ObjectOutputKey, named as LowerComponent names it
// (go-kure/launcher#1810: a model reads a part's object name from it). The query is
// prepared as the endpoint query is (queryMember), so it refuses what the kind's refuses.
func (r DerivedDefaultsRule) Outputs(comp *oam.Component, lctx oam.LoweringContext) ([]oam.OutputDecl, error) {
	queried, err := r.queryMember(comp, lctx)
	if err != nil {
		return nil, err
	}
	member := &queried
	kind, _ := r.t.handler.ComponentObject()
	return []oam.OutputDecl{{Key: oam.ObjectOutputKey, Role: oam.NameRoleObject, Kind: kind, Default: comp.Name, Name: member.ObjectName()}}, nil
}

// DerivedDefaultsTable renders the table as Markdown rows for the documentation
// (pkg/oam/builtin/components/README.md holds the result, and a test holds the two
// equal), so a row cannot drift from its page.
func DerivedDefaultsTable() string {
	var b strings.Builder
	b.WriteString("| Type | Builds on | Path | Value | Class |\n|---|---|---|---|---|\n")
	for _, t := range derivedTypes {
		for _, row := range t.rows {
			class := "constant"
			if row.from == fromName {
				class = "derived"
			}
			fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %s | %s |\n", t.role, t.kind, row.path, row.describe(), class)
		}
	}
	return b.String()
}
