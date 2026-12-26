package oam

import (
	"strings"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/util/validation"
)

// The recommended app.kubernetes.io labels (go-kure/launcher#2075). They are
// plain labels: for people and tools to read. No selector launcher writes names
// one, a value already on an object stays, and nothing is refused over them.
//
// They are written for an application built from a package
// (TransformContext.PackageName). The objects take all of them, pod templates
// only name, instance and component: version and managed-by would restart pods
// on a change that alters nothing they run. The pod templates of a Helm chart
// take none: the chart sets its own and may select by them.
const (
	// plainLabelDomain is the prefix of the keys below. It is no platform's
	// label domain: the component selector label's key would be a plain one.
	plainLabelDomain = "app.kubernetes.io"

	plainLabelName      = "app.kubernetes.io/name"
	plainLabelInstance  = "app.kubernetes.io/instance"
	plainLabelComponent = "app.kubernetes.io/component"
	plainLabelVersion   = "app.kubernetes.io/version"
	plainLabelManagedBy = "app.kubernetes.io/managed-by"

	plainLabelManager = "kurel"
)

// plainLabels is what the plain labels of one transformed document are made of.
type plainLabels struct {
	packageName, version, application string
	// ids is the Component.ID of each authored component that has one, by name.
	ids map[string]string
}

// componentIDs is the Component.ID of each component of app that has one, by
// name, and nil where none has one, so that such an app costs no allocation. The
// expansion of a package sets ID.
func componentIDs(app *Application) map[string]string {
	var ids map[string]string
	for _, c := range app.Spec.Components {
		if c.ID == "" {
			continue
		}
		if ids == nil {
			ids = map[string]string{}
		}
		ids[c.Name] = c.ID
	}
	return ids
}

// of returns the plain labels of the objects the component named component owns,
// "" for the document as a whole, and of the pod templates among them. A value
// no label can hold is left out.
func (p plainLabels) of(component string) (object, pod map[string]string) {
	pod = map[string]string{}
	put := func(into map[string]string, key, value string) {
		if value != "" && len(validation.IsValidLabelValue(value)) == 0 {
			into[key] = value
		}
	}
	put(pod, plainLabelName, ComponentLabelValue(p.packageName))
	put(pod, plainLabelInstance, ComponentLabelValue(p.application))
	if component != "" {
		// The name first: the id replaces it only where a label value can hold it.
		put(pod, plainLabelComponent, ComponentLabelValue(component))
		put(pod, plainLabelComponent, ComponentLabelValue(p.ids[component]))
	}
	object = map[string]string{plainLabelManagedBy: plainLabelManager}
	for key, value := range pod {
		object[key] = value
	}
	// "+" separates a version's build metadata and no label value holds it.
	put(object, plainLabelVersion, strings.ReplaceAll(strings.TrimPrefix(p.version, "v"), "+", "_"))
	return object, pod
}

// plainLabelled is an ownership wrapper, of whichever capability, seen as the
// holder of its component's plain labels.
type plainLabelled interface{ setPlainLabels(plainLabels) }

// labelPlainly gives the ownership wrapper of every application of cluster the
// plain labels of its component.
func labelPlainly(cluster *stack.Cluster, plain plainLabels) {
	if cluster == nil {
		return
	}
	walkBundles(cluster.Node, func(bundle *stack.Bundle) {
		for _, app := range bundle.Applications {
			if owned, ok := app.Config.(plainLabelled); ok {
				owned.setPlainLabels(plain)
			}
		}
	})
}

func (o *ownedConfig) setPlainLabels(plain plainLabels) {
	o.plainObject, o.plainPod = plain.of(o.component)
}
