package oam

import (
	"cmp"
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
// for none. It is asked the component as the handler builds it: with its object
// name and its filled classes.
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

// TraitClaimBackup is an optional interface for a TraitHandler that backs up a
// claim. BackedUpClaim returns the claim's name, whether the backup copies that
// claim's volume, and whether it takes a volume snapshot of it to do so.
type TraitClaimBackup interface {
	BackedUpClaim(properties map[string]any) (claim string, copies, snapshots bool)
}

// TraitClaimRestore is an optional interface for a TraitClaimBackup that also
// restores into a volume of its own. RestoreObject returns the name of the
// object property of that restore and its value, where one is written, and ""
// and nil otherwise. The restore takes each class property of the trait for
// which it writes no non-empty string of the same name.
type TraitClaimRestore interface {
	RestoreObject(properties map[string]any) (name string, restore map[string]any)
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

// otherDriver reports whether stated, the `driver` of a class, is known to be
// another one than driver.
func otherDriver(stated, driver string) bool {
	return stated != "" && !strings.HasPrefix(stated, inTreeDriverPrefix) && stated != driver
}

// storageDriver is the stated driver of the StorageClass named name, "" where
// there is none.
func storageDriver(classes []ClusterClass, name string) string {
	i := slices.IndexFunc(classes, func(c ClusterClass) bool { return c.Type == storageClassKind && c.Name == name })
	if i < 0 {
		return ""
	}
	return classes[i].Driver
}

// restoreOnOneDriver reports whether the restore's volume and its snapshot
// class are of one stated driver, once it takes from the trait the snapshot
// class chosen at key and copyClass, "" where the trait takes no copy class.
func restoreOnOneDriver(owner classOwner, classes []ClusterClass, kinds []string, key string, trait map[string]any, chosen, copyClass string) bool {
	own := func(properties map[string]any, property string) string {
		s, _ := properties[property].(string)
		return s
	}
	volume := cmp.Or(own(owner.restore, storageClassNameKey), own(trait, storageClassNameKey), copyClass)
	if volume == "" {
		def, _ := defaultClass(classes, []string{storageClassKind})
		volume = def.Name
	}
	snapshot := cmp.Or(own(owner.restore, key), chosen)
	driver := storageDriver(classes, volume)
	return driver != "" && slices.ContainsFunc(classes, func(c ClusterClass) bool {
		return slices.Contains(kinds, c.Type) && c.Name == snapshot && c.Driver == driver
	})
}

// claimVolume is a claim the document declares on a StorageClass whose driver
// the Cluster Profile states.
type claimVolume struct{ claim, class, driver string }

// declaredVolumes reads those claims of app, by claim name, off the entries the
// build made of its components.
func (t *Transformer) declaredVolumes(app *Application, entries []componentEntry, classes []ClusterClass) map[string]claimVolume {
	if !slices.ContainsFunc(classes, func(c ClusterClass) bool { return c.Type == storageClassKind && c.Driver != "" }) {
		return nil
	}
	storage := []string{storageClassKind}
	volumes := map[string]claimVolume{}
	add := func(claim, class string) {
		driver := storageDriver(classes, class)
		if claim == "" || driver == "" || strings.HasPrefix(driver, inTreeDriverPrefix) {
			return
		}
		volumes[claim] = claimVolume{claim: claim, class: class, driver: driver}
	}
	for _, e := range entries {
		members := e.members
		if len(members) == 0 {
			members = []componentEntry{e}
		}
		for _, m := range members {
			if h, ok := t.findComponentHandler(m.component.Type).(ComponentClaimer); ok {
				add(h.DeclaredClaim(&m.component))
			}
		}
		for _, step := range e.traitSteps(app) {
			for _, trait := range step.traits {
				h, ok := t.findTraitHandler(trait.Type).(TraitClaimer)
				if !ok {
					continue
				}
				claim, alias := h.DeclaredClaim(&trait, step.entry.component.Name)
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
	}
	return volumes
}

// snapshotClassFor returns the snapshot class of the property at key for a
// trait that backs up owner.volume. A written name stays. Unwritten, it is the
// class of the volume's driver. Only a backup that takes a snapshot of the
// claim is refused or warned about the driver. The class is the zero value
// where none is to be named.
func (t *Transformer) snapshotClassFor(owner classOwner, classes []ClusterClass, kinds []string, key string, written any) (ClusterClass, ClassHow, error) {
	vol, path := *owner.volume, "properties."+key
	claim := fmt.Sprintf("the claim %q (StorageClass %q) is of driver %s", vol.claim, vol.class, vol.driver)
	warn := func(format string, args ...any) {
		if owner.snapshots && t.warnHandler != nil {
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
		if ok {
			if hasDefault && class.Name == def.Name {
				return class, ClassDefaulted, nil
			}
			return class, ClassByDriver, nil
		}
	}

	// A class that states no driver may be of the volume's.
	allOther := len(listed) > 0 && !slices.ContainsFunc(listed, func(c ClusterClass) bool { return c.Driver == "" })
	switch {
	case owner.snapshots && len(fitting) > 0:
		names := make([]string, len(fitting))
		for i, c := range fitting {
			names[i] = c.Name
		}
		return ClusterClass{}, "", propertyErrorf(PropertyErrorRequired, path,
			"%s, and several %s classes of the Cluster Profile are of it, none of them the default: write `%s` (%s)",
			claim, kindNames(kinds), key, strings.Join(names, ", "))
	case owner.snapshots && allOther:
		others := make([]string, len(listed))
		for i, c := range listed {
			others[i] = c.Name + ": " + c.Driver
		}
		direct := "which takes no snapshot"
		if !hasDefault && owner.restoreTakes(key) {
			direct += fmt.Sprintf(" (the `restore` still takes a snapshot class, so write `restore.%s` too)", key)
		}
		return ClusterClass{}, "", NewMissingClassError(kinds, "", errors.Errorf(
			"%s, and every %s class of the Cluster Profile is of another one (%s): list one with `driver: %s`, or write `copyMethod: Direct`, %s",
			claim, kindNames(kinds), strings.Join(others, ", "), vol.driver, direct))
	case !owner.takes(key) && !hasDefault:
		return ClusterClass{}, "", nil
	}
	class, how, err := resolveNamedClass(classes, kinds, key, written)
	if err == nil && class.Driver != "" {
		warn("the default %s %q is of driver %s (name one of its driver with `%s`, or list it with `driver: %s`)",
			kindNames(kinds), class.Name, class.Driver, key, vol.driver)
	}
	return class, how, err
}
