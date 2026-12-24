package kurel

import (
	"context"
	stderrors "errors"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// resolved is what a package and its values come to.
type resolved struct {
	// inputs are the input values with the declared defaults filled in.
	inputs map[string]any
	// facts are the cluster's facts by name, a custom one as "custom.<name>".
	facts map[string]fact
}

// CheckValues reports whether values and profile fit pkg: its input declarations
// are held to the rules of an input, the merged values to those declarations and
// the exclusive groups, and a fact of the values to what the profile states. It
// returns the first failure, and no refusal prints the value of an input.
func CheckValues(ctx context.Context, pkg *Package, values Values, profile ProfileSource) error {
	_, err := resolveValues(ctx, pkg, values, profile)
	return err
}

// resolveValues is CheckValues with what the values come to.
func resolveValues(ctx context.Context, pkg *Package, values Values, profile ProfileSource) (*resolved, error) {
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
	merged, err := mergeValues(declared, values)
	if err != nil {
		return nil, err
	}
	facts, err := resolveFacts(merged, profile)
	if err != nil {
		return nil, err
	}
	delete(merged.tree, factsKey)
	written, err := oam.ValidateInputValues(declared, pkg.Spec.Exclusive, merged.tree)
	if err != nil {
		return nil, merged.blame(err, declared, pkg.Spec.Exclusive)
	}
	inputs, err := model.FillInputs(declared, written)
	if err != nil {
		return nil, errors.Wrap(err, "checking values")
	}
	return &resolved{inputs: inputs, facts: facts}, nil
}

// checkPackageInputs holds the input declarations of pkg to the rules of an input,
// and returns the declarations to use for its values.
func checkPackageInputs(pkg *Package) (map[string]oam.PropertySchema, error) {
	for _, name := range []string{factsKey, presetsKey, secretsKey} {
		if _, ok := pkg.Spec.Inputs[name]; ok {
			return nil, errors.Errorf("spec.inputs.%s: the name is reserved for a key of the values", name)
		}
	}
	// Image inputs move these rules to the loader: they are here because the
	// reference packages declare a type that the rules do not take yet.
	return model.CheckInputs(pkg.Spec.Inputs, pkg.Spec.Exclusive)
}

// blame adds to a refusal of the merged values who wrote what it refuses.
func (m *merged) blame(err error, declared map[string]oam.PropertySchema, groups []oam.ExclusiveGroup) error {
	var pe *oam.PropertyError
	if !stderrors.As(err, &pe) {
		return err
	}
	if pe.Field != "" {
		source := m.writer(pe.Field)
		if source == "" {
			return err
		}
		// A --set that writes below the refused path made a map of it.
		if path, ok := strings.CutPrefix(source, setPrefix); ok && strings.HasPrefix(path, pe.Field+".") {
			return errors.Errorf("%w (%s splits at every dot; for a key that holds a dot, use a values file)", err, source)
		}
		return errors.Errorf("%w (%s)", err, source)
	}
	switch pe.Kind {
	case oam.PropertyErrorUnsupportedField:
		// The key is empty, so its path is too.
		if source := m.at([]string{""}); source != "" {
			return errors.Errorf("%w (%s)", err, source)
		}
		return err
	case oam.PropertyErrorExclusive:
	default:
		return err
	}
	for _, g := range groups {
		var written []string
		for _, key := range slices.Sorted(slices.Values(g.Keys)) {
			if at, ok := m.wrote.keys[key]; ok {
				written = append(written, key+" from "+at.source)
			}
		}
		if len(written) < 2 {
			continue
		}
		// The refusal is that of the first group that fails on its own. Asked
		// last: each time it is the check of every value again.
		if _, alone := oam.ValidateInputValues(declared, []oam.ExclusiveGroup{g}, m.tree); alone != nil {
			return errors.Errorf("%w (%s)", err, strings.Join(written, ", "))
		}
	}
	return err
}
