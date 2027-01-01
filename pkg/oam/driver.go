package oam

import (
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
)

// This file pairs a backup's snapshot class with the storage driver of the
// volume it backs up (go-kure/launcher#2295).

// ComponentClaimer is an optional interface for a ComponentHandler whose
// component is one PersistentVolumeClaim. DeclaredClaim returns the claim's
// name and the name of its StorageClass, "" where the claim names none or asks
// for none.
type ComponentClaimer interface {
	DeclaredClaim(component *Component) (claim, storageClass string)
}

// TraitClaimer is an optional interface for a TraitHandler that writes one
// PersistentVolumeClaim. DeclaredClaim returns the claim's name, "" where the
// trait of component gives none, and the class alias the trait writes. With no
// alias the claim takes the name Trait.SetStorageClassName gave, else the
// default class.
type TraitClaimer interface {
	DeclaredClaim(trait *Trait, component string) (claim, alias string)
}

// TraitSnapshotter is an optional interface for a TraitHandler that takes a
// volume snapshot of a claim. SnapshottedClaim returns the claim's name.
type TraitSnapshotter interface {
	SnapshottedClaim(properties map[string]any) string
}

// CheckDriverName returns why name cannot be the `driver` of a class: a storage
// driver is named as the API server reads a provisioner.
func CheckDriverName(name string) error {
	if len(validation.IsQualifiedName(strings.ToLower(name))) > 0 {
		return errors.Errorf("%q is not the name of a storage driver", name)
	}
	return nil
}

// inTreeDriverPrefix starts the name of an in-tree provisioner, whose snapshot
// driver has another name.
const inTreeDriverPrefix = "kubernetes.io/"

// claimVolume is a claim the document declares on a StorageClass whose driver
// the Cluster Profile states.
type claimVolume struct{ claim, class, driver string }

// declaredVolumes reads those claims of app, by claim name.
func (t *Transformer) declaredVolumes(app *Application, classes []ClusterClass) map[string]claimVolume {
	if !slices.ContainsFunc(classes, func(c ClusterClass) bool { return c.Type == storageClassKind && c.Driver != "" }) {
		return nil
	}
	storage := []string{storageClassKind}
	volumes := map[string]claimVolume{}
	add := func(claim, class string) {
		i := slices.IndexFunc(classes, func(c ClusterClass) bool { return c.Type == storageClassKind && c.Name == class })
		if claim == "" || i < 0 || classes[i].Driver == "" || strings.HasPrefix(classes[i].Driver, inTreeDriverPrefix) {
			return
		}
		volumes[claim] = claimVolume{claim: claim, class: class, driver: classes[i].Driver}
	}
	for i := range app.Spec.Components {
		component := &app.Spec.Components[i]
		if h, ok := t.findComponentHandler(component.Type).(ComponentClaimer); ok {
			add(h.DeclaredClaim(component))
		}
		for _, trait := range component.Traits {
			h, ok := t.findTraitHandler(trait.Type).(TraitClaimer)
			if !ok {
				continue
			}
			claim, alias := h.DeclaredClaim(&trait, component.Name)
			if name, set := trait.StorageClassName(); set && alias == "" {
				add(claim, name)
				continue
			}
			// An alias that names no class is refused where the trait is applied.
			if class, _, err := lookupClass(classes, storage, alias); err == nil {
				add(claim, class.Name)
			}
		}
	}
	return volumes
}

// snapshotClassFor returns the snapshot class of the property at key for a
// trait that backs up vol. A written name stays. Unwritten, it is a class of
// the volume's driver. The class is the zero value where none is to be named:
// taken says whether an object takes it, and only then is a missing or an
// ambiguous class refused.
func (t *Transformer) snapshotClassFor(owner classOwner, classes []ClusterClass, kinds []string, key string, written any) (ClusterClass, ClassHow, error) {
	vol, path := *owner.volume, "properties."+key
	taken := owner.takes(key)
	claim := fmt.Sprintf("the claim %q (StorageClass %q) is of driver %s", vol.claim, vol.class, vol.driver)
	warn := func(format string, args ...any) {
		if taken && t.warnHandler != nil {
			t.warnHandler(fmt.Sprintf("component %q trait %q: %s, and %s: the backup fails on the cluster, not the build",
				owner.component, owner.trait, claim, fmt.Sprintf(format, args...)))
		}
	}
	if !isNullValue(written) {
		class, how, err := resolveNamedClass(classes, kinds, key, written)
		if err == nil && class.Driver != "" && class.Driver != vol.driver {
			warn("%s %q of driver %s", kindNames(kinds), class.Name, class.Driver)
		}
		return class, how, err
	}

	var listed, fitting []ClusterClass
	for _, c := range classes {
		if !slices.Contains(kinds, c.Type) {
			continue
		}
		listed = append(listed, c)
		if c.Driver == vol.driver {
			fitting = append(fitting, c)
		}
	}
	def, hasDefault := defaultClass(classes, kinds)
	if len(fitting) > 0 {
		class, ok := defaultClass(fitting, kinds)
		if !ok && len(fitting) == 1 {
			class, ok = fitting[0], true
		}
		switch {
		case ok && hasDefault && class.Name == def.Name:
			return class, ClassDefaulted, nil
		case ok:
			return class, ClassByDriver, nil
		case !taken:
			return ClusterClass{}, "", nil
		}
		names := make([]string, len(fitting))
		for i, c := range fitting {
			names[i] = c.Name
		}
		return ClusterClass{}, "", propertyErrorf(PropertyErrorRequired, path,
			"%s, and several %s classes of the Cluster Profile are of it, none of them the default: write `%s` (%s)",
			claim, kindNames(kinds), key, strings.Join(names, ", "))
	}

	// No class states the volume's driver. One that states none may be of it.
	if len(listed) > 0 && !slices.ContainsFunc(listed, func(c ClusterClass) bool { return c.Driver == "" }) {
		if !taken {
			return ClusterClass{}, "", nil
		}
		others := make([]string, len(listed))
		for i, c := range listed {
			others[i] = c.Name + ": " + c.Driver
		}
		return ClusterClass{}, "", NewMissingClassError(kinds, "", errors.Errorf(
			"%s, and every %s class of the Cluster Profile is of another one (%s): list one with `driver: %s`",
			claim, kindNames(kinds), strings.Join(others, ", "), vol.driver))
	}
	class, how, err := resolveNamedClass(classes, kinds, key, written)
	if err == nil && class.Driver != "" {
		warn("the default %s %q is of driver %s (name one of its driver with `%s`, or list it with `driver: %s`)",
			kindNames(kinds), class.Name, class.Driver, key, vol.driver)
	}
	return class, how, err
}
