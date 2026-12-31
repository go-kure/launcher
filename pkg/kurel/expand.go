package kurel

import (
	"context"
	stderrors "errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// resolved is what a package and its values come to.
type resolved struct {
	// inputs are the input values with the declared defaults filled in, and
	// written the same as the values state them.
	inputs, written map[string]any
	// facts are the cluster's facts by name, a custom one as "custom.<name>".
	facts map[string]fact
	// decls are the secrets of the package, and secrets those the values name.
	decls   map[string]secretDecl
	secrets map[string]secretValue
	// values is the merged tree, which names who wrote what is refused.
	values *merged
}

// builtFeatures are the features of a package, the inputs of declared that have
// enabledByDefault, by name, each with its switch and who wrote it. A source that
// wrote another field of the group did not decide the switch.
func builtFeatures(declared map[string]oam.PropertySchema, got *resolved) []BuiltFeature {
	var out []BuiltFeature
	for _, name := range slices.Sorted(maps.Keys(declared)) {
		if declared[name].EnabledByDefault == nil {
			continue
		}
		group, _ := got.inputs[name].(map[string]any)
		on, _ := group["enabled"].(bool)
		source := "default"
		if written, _ := got.values.tree[name].(map[string]any); written["enabled"] != nil {
			source = got.values.writer(name + ".enabled")
		}
		out = append(out, BuiltFeature{Name: name, On: on, Source: source})
	}
	return out
}

// CheckValues reports whether values and profile fit pkg: its input declarations
// are held to the rules of an input, the merged values to those declarations and
// the exclusive groups, and a fact of the values to what the profile states. It
// returns every value it refuses against the declarations, as errors that
// errors.Is and errors.As find, and otherwise the first failure. No refusal
// prints the value of an input.
func CheckValues(ctx context.Context, pkg *Package, values Values, profile ProfileSource) error {
	// A package's trait types are those of the built-in transformer here.
	_, err := resolveValues(ctx, NewBuiltinTransformer(), pkg, values, profile)
	return err
}

// resolveValues is CheckValues with what the values come to.
func resolveValues(ctx context.Context, t *oam.Transformer, pkg *Package, values Values, profile ProfileSource) (*resolved, error) {
	if err := ctx.Err(); err != nil {
		return nil, errors.Wrap(err, "checking values")
	}
	if pkg == nil {
		return nil, errors.New("checking values: no package")
	}
	// The declarations the check returns are the ones used from here on.
	declared, err := checkPackageInputs(pkg)
	if err != nil {
		return nil, err
	}
	decls, err := packageSecrets(t, pkg)
	if err != nil {
		return nil, err
	}
	images := imageDefaults(pkg)
	merged, err := mergeValues(declared, images, values)
	if err != nil {
		return nil, err
	}
	facts, err := resolveFacts(merged, profile)
	if err != nil {
		return nil, err
	}
	delete(merged.tree, factsKey)
	secrets, err := resolveSecrets(merged, decls)
	if err != nil {
		// The values may be right and a trait's type wrong: a name that two
		// trait Kinds claim is read as no declaration.
		if unread := ambiguousSecretTrait(t, pkg); unread != nil {
			return nil, unread
		}
		return nil, err
	}
	delete(merged.tree, secretsKey)
	if err := merged.shapeImages(images); err != nil {
		return nil, err
	}
	written, err := oam.ValidateInputValues(declared, pkg.Spec.Exclusive, merged.tree)
	if err != nil {
		found, skipped := inputRefusals(declared, pkg.Spec.Exclusive, merged.tree, err)
		// A caller that stopped meanwhile gets that, not a part of a list.
		if stopped := ctx.Err(); stopped != nil {
			return nil, errors.Wrap(stopped, "checking values")
		}
		if len(found) == 0 {
			return nil, merged.blame(err, declared, pkg.Spec.Exclusive)
		}
		for i, one := range found {
			found[i] = merged.blame(one, declared, pkg.Spec.Exclusive)
		}
		return nil, listed(found, skipped)
	}
	inputs, err := model.FillInputs(declared, written)
	if err != nil {
		return nil, errors.Wrap(err, "checking values")
	}
	if err := merged.resolveImages(images, written, inputs); err != nil {
		return nil, err
	}
	return &resolved{inputs: inputs, written: written, facts: facts, decls: decls, secrets: secrets, values: merged}, nil
}

// checkPackageInputs holds the input declarations of pkg to the rules of an input,
// and returns the declarations to use for its values.
func checkPackageInputs(pkg *Package) (map[string]oam.PropertySchema, error) {
	for _, name := range []string{factsKey, presetsKey, secretsKey} {
		if _, ok := pkg.Spec.Inputs[name]; ok {
			return nil, fieldErrorf("spec.inputs."+name, "the name is reserved for a key of the values")
		}
	}
	// The loader runs these too; a Package built by hand has not passed it.
	return model.CheckInputs(pkg.Spec.Inputs, pkg.Spec.Exclusive)
}

// blame adds to a refusal of the merged values who wrote what it refuses.
func (m *merged) blame(err error, declared map[string]oam.PropertySchema, groups []oam.ExclusiveGroup) error {
	var pe *oam.PropertyError
	if !stderrors.As(err, &pe) {
		return err
	}
	switch {
	case pe.Field == "" && pe.Kind == oam.PropertyErrorExclusive:
		return m.blameGroup(err, declared, groups)
	case pe.Kind == oam.PropertyErrorExclusive || pe.Kind == oam.PropertyErrorAtLeastOne:
		// The group sits in an object, whose last writer need not have written
		// a key of it.
		return err
	}
	source := m.writer(pe.Field)
	var help errors.Help
	if pe.Kind == oam.PropertyErrorRequired {
		help.Missing = pe.Field
		help.Repair = "give it in a file given with --values."
		if takenBySet(declared, pe.Field) {
			help.Repair = "give it with " + setPrefix + pe.Field + "=VALUE, or in a file given with --values."
		}
		// A required key that depends on another says so in its own text.
		if strings.HasSuffix(pe.Error(), " is required") {
			help.Message = fmt.Sprintf("the input %q needs a value", pe.Field)
		}
	}
	if source == "" {
		if help.Repair == "" {
			return err
		}
		return errors.WithHelp(err, help)
	}
	help.Where = valueFrom + source
	switch pe.Kind {
	case oam.PropertyErrorType, oam.PropertyErrorEnum, oam.PropertyErrorRange:
		help.Repair = "change the value given with " + source + "."
	default:
		// The other refusals are not of the value that was given.
	}
	// Where says who wrote the value, so the source is not printed again.
	help.Appended = " (" + source + ")"
	added := help.Appended
	// A --set that writes below the refused path made a map of it.
	if path, ok := strings.CutPrefix(source, setPrefix); ok && strings.HasPrefix(path, pe.Field+".") {
		added = " (" + source + " splits at every dot; for a key that holds a dot, use a values file)"
		help.Appended, help.Repair = added, source+" splits at every dot: give a key that holds a dot in a values file."
		// A declared input that takes no keys has no key that holds a dot.
		if field, declaredHere := declaredAt(declared, pe.Field); declaredHere && field.Type != oam.PropertyTypeObject {
			give := pe.Field + " in a file given with --values."
			if takenBySet(declared, pe.Field) {
				give = pe.Field + " with " + setPrefix + pe.Field + "=VALUE, or in a file given with --values."
			}
			help.Repair = "leave out " + source + ", as " + pe.Field + " takes no key below it, and give " + give
		}
	}
	return errors.Errorf("%w%s", errors.WithHelp(err, help), added)
}

// takenBySet says whether --set can give the input at path: a list and a mapping
// are given in a values file.
func takenBySet(declared map[string]oam.PropertySchema, path string) bool {
	field, ok := declaredAt(declared, path)
	return ok && field.Type != oam.PropertyTypeArray && field.Type != oam.PropertyTypeObject
}

// declaredAt gives the declaration of the input at path, and false where path
// is declared by no name, such as a key of a free mapping.
func declaredAt(declared map[string]oam.PropertySchema, path string) (oam.PropertySchema, bool) {
	var field oam.PropertySchema
	for name := range strings.SplitSeq(path, ".") {
		var ok bool
		if field, ok = declared[name]; !ok {
			return oam.PropertySchema{}, false
		}
		declared = field.Properties
	}
	return field, true
}

// blameGroup adds to the refusal of an exclusive group of the inputs who wrote
// its keys. The group is the one that is refused in the same words on its own.
func (m *merged) blameGroup(err error, declared map[string]oam.PropertySchema, groups []oam.ExclusiveGroup) error {
	for _, g := range groups {
		// The keys of the group alone, so that asking costs what they hold, and
		// none of them required, so that only the group can fail.
		shape, held := map[string]oam.PropertySchema{}, map[string]any{}
		var written []string
		for _, key := range slices.Sorted(slices.Values(g.Keys)) {
			field := declared[key]
			field.Required, field.RequiredWhen = false, nil
			shape[key] = field
			if value, ok := m.tree[key]; ok {
				held[key] = value
				written = append(written, key+" from "+m.wrote.keys[key].source)
			}
		}
		if _, alone := oam.ValidateInputValues(shape, []oam.ExclusiveGroup{g}, held); alone == nil || alone.Error() != err.Error() {
			continue
		}
		if len(written) > 0 {
			return errors.Errorf("%w (%s)", err, strings.Join(written, ", "))
		}
		break
	}
	return err
}
