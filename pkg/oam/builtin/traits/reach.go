package traits

import (
	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The namespaced objects the networkpolicy, rbac, ingress and httproute traits
// write sit in the application's namespace, and the pods a policy selects, the backend Services
// of a route and the ServiceAccount of a binding are of it (rbac's clusterWide
// widens what the account may do, not which account). A route's parent
// reference may name a Gateway of another namespace. On
// a component whose objects are the author's own (oam.ObjectRenderer), a workload
// or Service may be in another one; the trait then refuses the build instead of
// writing an object that does nothing (go-kure/launcher#2125). Every other
// component's objects are launcher's, in the application's namespace.

// renderedObjects reads what component renders, ok false where its config is no
// oam.ObjectRenderer, or where component is nil (a trait config built directly).
func renderedObjects(component *stack.Application) (oam.RenderedObjects, bool, error) {
	if component == nil {
		return oam.RenderedObjects{}, false, nil
	}
	r, ok := component.Config.(oam.ObjectRenderer)
	if !ok {
		return oam.RenderedObjects{}, false, nil
	}
	return r.RenderedObjects()
}

// checkNamespace refuses a kind/name of another namespace than objectNamespace,
// which other, what the trait writes or reads there, cannot reach. An object that
// writes no namespace, as one of a manifests source may, takes appNamespace.
// source names the trait and its properties, and reason says why and what to do.
func checkNamespace(kind, name, namespace, appNamespace, objectNamespace, source, other, reason string) error {
	if namespace == "" {
		namespace = appNamespace
	}
	if namespace == objectNamespace {
		return nil
	}
	return errors.Errorf("%s: %s/%s is in namespace %q and the %s in namespace %q: %s",
		source, kind, name, namespace, other, objectNamespace, reason)
}

// reachCheck is one trait's check of what a component renders against the
// namespace the trait writes in, the application's.
type reachCheck struct {
	// trait and object name the trait and what it writes; component is the
	// component it is on.
	trait, object, component string
	namespace                string
	// sensitive withholds every rendered name, kind and namespace
	// (oam.RenderedObjects.Sensitive).
	sensitive bool
}

// refuse is checkNamespace for the rendered kind/name, noun saying what it is
// ("workload") where the render may hold a secret value.
func (c reachCheck) refuse(noun, kind, name, namespace, reason string) error {
	err := checkNamespace(kind, name, namespace, c.namespace, c.namespace, c.trait, c.object, reason)
	if err == nil || !c.sensitive {
		return err
	}
	return errors.Errorf("%s: component %q renders a %s outside namespace %q, the application's, and the %s is in it: %s",
		c.trait, c.component, noun, c.namespace, c.object, reason)
}

// checkServiceReach refuses a Service name among backends, those the trait's
// object sends to, where component renders a Service of that name elsewhere and
// none in the object's namespace. A name it renders no Service of is one that is
// expected to exist already.
func (c reachCheck) checkServiceReach(component *stack.Application, backends []string, reason string) error {
	rendered, ok, err := renderedObjects(component)
	if err != nil || !ok {
		return err
	}
	c.sensitive = rendered.Sensitive
	for _, backend := range backends {
		here, elsewhere := false, ""
		for _, o := range rendered.Objects {
			if o == nil || isNilObject(*o) || (*o).GetName() != backend {
				continue
			}
			// By group and kind: a Service that sets a field its API type does
			// not declare is emitted as written, not as a corev1.Service.
			if gk := (*o).GetObjectKind().GroupVersionKind().GroupKind(); gk.Group != "" || gk.Kind != "Service" {
				continue
			}
			switch ns := (*o).GetNamespace(); ns {
			case "", c.namespace:
				here = true
			default:
				elsewhere = ns
			}
		}
		if !here && elsewhere != "" {
			return c.refuse("Service", "Service", backend, elsewhere, reason)
		}
	}
	return nil
}
