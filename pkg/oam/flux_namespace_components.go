package oam

import (
	"fmt"
	"maps"
	"slices"

	"github.com/go-kure/kure/pkg/stack"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// A component's ConfigMap or Secret that a Flux object reads by name from its
// own namespace is built in the Flux namespace with that object, as a trait's
// is (moveFluxNamespaceInputs; go-kure/launcher#2345). The component's own
// object is what moves: the ConfigMap or Secret, or the object whose
// controller writes the one read.

// movedInput is a component built in the Flux namespace for that reason.
type movedInput struct {
	app *stack.Application
	// component and reader are the authored components of the ConfigMap or
	// Secret and of the first Flux object that reads it.
	component, reader string
	input             contentRef
	// sensitive says that the moved component renders sensitive values: a value
	// can then have chosen input and who reads it.
	sensitive bool
}

// fluxNamespaceObject is a component, or a sibling group's member, whose one
// object is namespaced.
type fluxNamespaceObject struct {
	entry componentEntry
	kind  schema.GroupKind
}

// writtenComponent is the component the author wrote: c itself, or the one a
// lowering rule emitted c for.
func writtenComponent(c Component) string {
	if c.origin != nil && c.origin.Component != "" {
		return c.origin.Component
	}
	return c.Name
}

// fluxNamespaceComponents returns the components that a Flux object of entries
// makes move to ns, and moves the claim of each one's object name there. One
// whose ConfigMap or Secret ns already holds stays: a reader there reads that
// one. It refuses one that cannot be built in ns. It runs before any trait: a
// trait claims its names against these, and wraps the configs asked here.
func (t *Transformer) fluxNamespaceComponents(entries []componentEntry, names *NameAllocator, namespace, ns string) ([]movedInput, error) {
	if ns == "" || ns == namespace {
		return nil, nil
	}
	var objects []fluxNamespaceObject
	var readers []componentEntry
	for _, e := range entries {
		members := []componentEntry{e}
		if len(e.members) > 0 {
			members = e.members
		}
		for _, m := range members {
			if setter, ok := m.app.Config.(fluxNamespaceSettable); ok {
				// What a Flux object reads can turn on where it lands.
				setter.SetFluxNamespace(ns)
				readers = append(readers, m)
			}
			if provider, ok := t.findComponentHandler(m.component.Type).(ComponentObjectProvider); ok {
				if kind, scope := provider.ComponentObject(); scope == ObjectScopeNamespaced {
					objects = append(objects, fluxNamespaceObject{m, kind})
				}
			}
		}
	}
	if len(readers) == 0 {
		return nil, nil
	}
	var moved []movedInput
	// The names ns holds before any component moves there.
	before := maps.Clone(names.resolved)
	for _, o := range objects {
		input, err := componentInput(o)
		if err != nil {
			return nil, err
		}
		inputKey := nameClaimKey{class: nameClassObject, objectIdentity: objectIdentity{kind: input.kind, namespace: ns, name: input.name}}
		var writes bool
		if _, there := before[inputKey]; there {
			var unowned bool
			unowned, writes, err = mergesInput(o)
			if err != nil {
				return nil, err
			}
			if !unowned {
				continue
			}
		}
		// A Flux object that names an object of the Flux namespace so for itself,
		// as a HelmRelease its values ConfigMap, reads that one of its own. A
		// component that merges writes into that one.
		own, held := names.resolved[inputKey]
		reads := func(r componentEntry) bool {
			return (writes || !(held && own.owner.component == writtenComponent(r.component))) &&
				fluxObjectReads([]*stack.Application{r.app}, input.kind, input.name)
		}
		at := slices.IndexFunc(readers, reads)
		if at < 0 {
			continue
		}
		m := movedInput{app: o.entry.app, component: writtenComponent(o.entry.component), reader: writtenComponent(readers[at].component), input: input}
		// A member answers for itself, not its sibling group.
		if o.entry.sensitive != nil {
			_, m.sensitive = o.entry.sensitive.RenderWithoutSensitiveValues()
		}
		why, err := unmovable(o, objects)
		if err != nil {
			return nil, err
		}
		if why != "" && m.sensitive {
			return nil, errors.Errorf("component %q, rendered with sensitive values, is read by a Flux object and cannot be built in Flux namespace %q; name in the Flux reference an object of another name, provided apart in that namespace",
				m.component, ns)
		}
		if why != "" {
			return nil, errors.Errorf("component %q (%s) makes %s %q, which component %q reads in Flux namespace %q; it cannot be generated there: %s; name in the Flux reference a %s of another name, provided apart in namespace %q",
				m.component, o.entry.component.Type, input.kind, input.name, m.reader, ns, why, input.kind, ns)
		}
		key := nameClaimKey{class: nameClassObject, objectIdentity: objectIdentity{
			group: o.kind.Group, kind: o.kind.Kind, namespace: namespace, name: o.entry.component.ObjectName(),
		}}
		if err := names.moveClaim(key, o.entry.component.Name, ns); err != nil {
			return nil, &TransformError{Message: "generated name", Cause: err}
		}
		moved = append(moved, m)
	}
	return moved, nil
}

// componentInput is the ConfigMap or Secret a component puts into the cluster:
// its own object, or the one its object's controller writes. The zero value
// means none.
func componentInput(o fluxNamespaceObject) (contentRef, error) {
	name := o.entry.component.ObjectName()
	if o.kind.Group == "" && (o.kind.Kind == "ConfigMap" || o.kind.Kind == "Secret") {
		return contentRef{o.kind.Kind, name}, nil
	}
	if maker, ok := o.entry.app.Config.(componentObjectMaker); ok {
		if kind, made, ok := maker.MadeObject(name); ok {
			return contentRef{kind, made}, nil
		}
	}
	// An ExternalSecret that merges into a Secret makes none, and still reads
	// and writes it in its own namespace, as the external-secret trait's does.
	if o.kind != (schema.GroupKind{Group: "external-secrets.io", Kind: "ExternalSecret"}) {
		return contentRef{}, nil
	}
	spec, err := componentSpec(o.entry.app)
	if err != nil {
		return contentRef{}, err
	}
	target := nested(spec, "target")
	if target["creationPolicy"] != "Merge" || target["manifest"] != nil {
		return contentRef{}, nil
	}
	if merged, ok := target["name"].(string); ok && merged != "" {
		name = merged
	}
	return contentRef{"Secret", name}, nil
}

// mergesInput reports whether o is an ExternalSecret that does not alone make its
// ConfigMap or Secret (unowned), and whether it writes into it: under
// creationPolicy Merge or CreateOrMerge, with no manifest (writes). One that is
// unowned goes where the object it writes into is.
func mergesInput(o fluxNamespaceObject) (unowned, writes bool, err error) {
	if o.kind != (schema.GroupKind{Group: externalSecretsGroup, Kind: "ExternalSecret"}) {
		return false, false, nil
	}
	spec, err := componentSpec(o.entry.app)
	if err != nil {
		return false, false, err
	}
	target := nested(spec, "target")
	policy := target["creationPolicy"]
	writes = target["manifest"] == nil && (policy == "Merge" || policy == "CreateOrMerge")
	return externalSecretTargetName(spec, o.entry.component.ObjectName()) == "", writes, nil
}

// componentSpec is the spec of the one object app generates. The error is
// Generate's own.
func componentSpec(app *stack.Application) (map[string]any, error) {
	objects, err := app.Config.Generate(app)
	if err != nil || len(objects) == 0 {
		return nil, err
	}
	content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(*objects[0])
	if err != nil {
		return nil, errors.Wrapf(err, "read the object of application %q", app.Name)
	}
	return nested(content, "spec"), nil
}

// unmovable says why o's object cannot be generated in the Flux namespace:
// empty when it can. What it names in its own namespace stays behind.
func unmovable(o fluxNamespaceObject, objects []fluxNamespaceObject) (string, error) {
	// refKind is the kind a reference without one names.
	var refKind string
	switch o.kind.Group + "/" + o.kind.Kind {
	case "garage.rajsingh.info/GarageKey":
		return "a GarageKey's references resolve in its own namespace", nil
	case "external-secrets.io/ExternalSecret":
		refKind = "SecretStore"
	case "cert-manager.io/Certificate":
		refKind = "Issuer"
	default:
		return "", nil
	}
	spec, err := componentSpec(o.entry.app)
	if err != nil {
		return "", err
	}
	var refs []map[string]any
	if refKind == "Issuer" {
		// An issuer of another API group is not one this document can hold.
		ref := nested(spec, "issuerRef")
		if group, _ := ref["group"].(string); group == "" || group == o.kind.Group {
			refs = append(refs, ref)
		}
	} else {
		refs = append(refs, nested(spec, "secretStoreRef"))
		for _, list := range []string{"data", "dataFrom"} {
			each(spec, list, func(item map[string]any) { refs = append(refs, nested(item, "sourceRef", "storeRef")) })
		}
	}
	for _, ref := range refs {
		kind, _ := ref["kind"].(string)
		if kind != "" && kind != refKind {
			continue
		}
		name, _ := ref["name"].(string)
		for _, other := range objects {
			if other.kind == (schema.GroupKind{Group: o.kind.Group, Kind: refKind}) && other.entry.component.ObjectName() == name {
				return fmt.Sprintf("its %s %q is component %q of this document, which stays in the application namespace",
					refKind, name, writtenComponent(other.entry.component)), nil
			}
		}
	}
	return "", nil
}

// moveClaim moves the claim on key to namespace, and refuses a name already held
// there. A member a lowering rule emitted under its default name has no claim
// yet: component takes one.
func (n *NameAllocator) moveClaim(key nameClaimKey, component, namespace string) error {
	claim, ok := n.resolved[key]
	if !ok {
		claim = resolvedNameClaim{owner: nameOwner{component: component, role: NameRoleObject, def: key.name}, source: nameFromDefault}
	}
	delete(n.resolved, key)
	key.namespace = namespace
	return n.claimName(key, claim)
}

// checkMovedInputReaders refuses a moved ConfigMap or Secret that an object of
// the application namespace reads too: one object is in one namespace. A read
// that an object of that namespace provides (providedInputs) is no read of the
// moved one. It reads the generated objects, so it sees pods, ServiceAccounts,
// Ingress TLS, Gateway TLS and BackendTLSPolicy CA references; not what a chart
// or a Kustomization creates in the cluster.
func checkMovedInputReaders(cluster *stack.Cluster, moved []movedInput, namespace, ns string) error {
	if len(moved) == 0 {
		return nil
	}
	apps, err := GenerateApplications(cluster)
	if err != nil {
		return err
	}
	provided, err := providedInputs(apps, namespace)
	if err != nil {
		return err
	}
	return eachObjectOf(apps, namespace, func(app GeneratedApplication, gvk schema.GroupVersionKind, obj client.Object) error {
		content, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
		if err != nil {
			return errors.Wrapf(err, "read an object of application %q", app.Name)
		}
		reads := namespaceReads(gvk.GroupKind(), content, namespace)
		at := slices.IndexFunc(moved, func(m movedInput) bool { return !provided[m.input] && slices.Contains(reads, m.input) })
		if at < 0 {
			return nil
		}
		// A sensitive value can choose which object is read, so the
		// refusal then names neither it nor who makes it or reads it in Flux.
		if app.sensitive != nil {
			if _, sensitive := app.sensitive.RenderWithoutSensitiveValues(); sensitive {
				// Where both do, each side's value can have chosen the other,
				// so neither is named.
				if moved[at].sensitive {
					return errors.Errorf("a component rendered with sensitive values reads in namespace %q a ConfigMap or Secret that another such component makes and that is built in Flux namespace %q for a Flux object; one object is in one namespace: add a second component of the same kind for the workload, under another name",
						namespace, ns)
				}
				return errors.Errorf("component %q, rendered with sensitive values, reads in namespace %q a ConfigMap or Secret that is built in Flux namespace %q for a Flux object; one object is in one namespace: add a second component of the same kind for the workload, under another name",
					app.componentOrName(), namespace, ns)
			}
		}
		m := moved[at]
		if m.sensitive {
			return errors.Errorf("component %q, rendered with sensitive values, is built in Flux namespace %q for a Flux object, and an object of namespace %q reads the same ConfigMap or Secret; one object is in one namespace: add a second component of the same kind for the workload, under another name",
				m.component, ns, namespace)
		}
		return errors.Errorf("%s %q of component %q is read by component %q in Flux namespace %q and by %s %q of component %q in namespace %q; one object is in one namespace: add a second component of the same kind for the workload, under another name",
			m.input.kind, m.input.name, m.component, m.reader, ns, gvk.Kind, obj.GetName(), app.componentOrName(), namespace)
	})
}

// providedInputs returns the ConfigMaps and Secrets that the objects of
// namespace put there: each one itself, and the Secret an operator creates for a
// Certificate or an ExternalSecret (writtenSecretClaims).
func providedInputs(apps []GeneratedApplication, namespace string) (map[contentRef]bool, error) {
	provided := map[contentRef]bool{}
	err := eachObjectOf(apps, namespace, func(_ GeneratedApplication, gvk schema.GroupVersionKind, obj client.Object) error {
		// One that names no namespace is not known to be there.
		if obj.GetNamespace() != namespace {
			return nil
		}
		if gvk.Group == "" && (gvk.Kind == "ConfigMap" || gvk.Kind == "Secret") {
			provided[contentRef{gvk.Kind, obj.GetName()}] = true
		}
		by := objectIdentity{group: gvk.Group, kind: gvk.Kind, namespace: obj.GetNamespace(), name: obj.GetName()}
		for _, claim := range writtenSecretClaims(obj, by) {
			provided[contentRef{"Secret", claim.id.name}] = true
		}
		return nil
	})
	return provided, err
}

// eachObjectOf calls visit for every generated object of namespace, or of none,
// until one returns an error.
func eachObjectOf(apps []GeneratedApplication, namespace string, visit func(GeneratedApplication, schema.GroupVersionKind, client.Object) error) error {
	for _, app := range apps {
		for _, entry := range app.Objects {
			if entry == nil || isNullValue(*entry) {
				continue
			}
			for _, obj := range keyedObjects(*entry) {
				gvk, ok := objectGroupVersionKind(obj)
				if !ok || (obj.GetNamespace() != namespace && obj.GetNamespace() != "") {
					continue
				}
				if err := visit(app, gvk, obj); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// namespaceReads returns the ConfigMaps and Secrets an object reads by name
// from its own namespace, for the kinds that are read.
func namespaceReads(gk schema.GroupKind, content map[string]any, namespace string) []contentRef {
	var refs []contentRef
	secret := func(name any) {
		if s, ok := name.(string); ok {
			refs = append(refs, contentRef{"Secret", s})
		}
	}
	if path, _, _ := podSpecPath(gk.Group, gk.Kind); path != nil {
		spec := nested(content, path...)
		each(spec, "imagePullSecrets", func(ref map[string]any) { secret(ref["name"]) })
		// What a volume's driver logs in with, which podReads leaves out.
		each(spec, "volumes", func(volume map[string]any) {
			secret(nested(volume, "csi", "nodePublishSecretRef")["name"])
			secret(nested(volume, "azureFile")["secretName"])
			for _, source := range []string{"cephfs", "cinder", "flexVolume", "iscsi", "rbd", "scaleIO", "storageos"} {
				secret(nested(volume, source, "secretRef")["name"])
			}
		})
		return append(refs, podReads(spec)...)
	}
	// object reads a Gateway API reference, which names a Secret where it names
	// no kind; one of another API group or namespace is not read.
	object := func(ref map[string]any) {
		group, _ := ref["group"].(string)
		from, _ := ref["namespace"].(string)
		kind, _ := ref["kind"].(string)
		if kind == "" {
			kind = "Secret"
		}
		if name, ok := ref["name"].(string); ok && group == "" && (from == "" || from == namespace) {
			refs = append(refs, contentRef{kind, name})
		}
	}
	spec := nested(content, "spec")
	switch gk {
	case schema.GroupKind{Kind: "ServiceAccount"}:
		// The logins it adds to its pods, at the top of the object. Its
		// `secrets` list only permits a mount, which the pod check sees.
		each(content, "imagePullSecrets", func(ref map[string]any) { secret(ref["name"]) })
	case schema.GroupKind{Group: "networking.k8s.io", Kind: "Ingress"}:
		each(spec, "tls", func(tls map[string]any) { secret(tls["secretName"]) })
	case schema.GroupKind{Group: "gateway.networking.k8s.io", Kind: "Gateway"}:
		each(spec, "listeners", func(listener map[string]any) {
			each(nested(listener, "tls"), "certificateRefs", object)
		})
		object(nested(spec, "tls", "backend", "clientCertificateRef"))
		frontend := nested(spec, "tls", "frontend")
		each(nested(frontend, "default", "validation"), "caCertificateRefs", object)
		each(frontend, "perPort", func(port map[string]any) {
			each(nested(port, "tls", "validation"), "caCertificateRefs", object)
		})
	case schema.GroupKind{Group: "gateway.networking.k8s.io", Kind: "BackendTLSPolicy"}:
		each(nested(spec, "validation"), "caCertificateRefs", object)
	}
	return refs
}
