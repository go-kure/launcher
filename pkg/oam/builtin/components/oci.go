package components

import (
	"encoding/json"
	"maps"
	"strings"

	"github.com/fluxcd/pkg/apis/meta"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// digestPrefix marks an OCI reference as a digest rather than a tag.
const digestPrefix = "sha256:"

// ociType is the oci component type. It prefixes every error the rule raises
// itself.
const ociType = "oci"

// OCIRule lowers an "oci" component (D1 component position,
// oam.ComponentLoweringRule) to the two kind-named Flux terminals it stands
// for (go-kure/launcher#784): an `ocirepository`, the source of the artifact,
// and a `fluxcd-kustomization` that reconciles it.
//
// A component whose source no other oci component of the document shares
// lowers to a same-name sibling group: the ocirepository member and the
// fluxcd-kustomization member, both named after the component and deployed as
// one unit, OCIRepository first. That is the pair of objects the former
// OCIHandler generated.
//
// When two or more oci components of a document have the same source, the
// source belongs to the application rather than to whichever component comes
// first: it is emitted once, named <document>-source-<digest> (or what the
// Naming hook returns for it, role oam.NameRoleHelmSource, asked once for the
// document) and claimed as the helm rule's generated source is
// (generatedSourceName), and each component lowers to its
// fluxcd-kustomization alone, referencing it
// and ordered after it (Component.OrderAfter). That order makes it a generated
// source, which pkg/oam keeps out of the ordered groups and applies with the
// application bundle itself, so every consumer follows it wherever it is placed.
// The source identity is the url, the version, the effective interval and the
// registry access (sourceIdentity): components share only when all are equal,
// so a component with its own interval or credentials keeps its own source.
// The identity differs from the helm rule's, so an oci and a helm component on
// one artifact never share a source; the helm one copies the chart layer
// instead of extracting it. Sharing is decided among the oci components the
// document holds in the round the rule runs in.
//
// source.name names the source (go-kure/launcher#787), and makes it the shared
// form whatever the number of consumers: emitted once under that name, with
// neither annotations nor traits, and each component that writes the name for
// the same identity lowering to its fluxcd-kustomization alone. The name is the
// component's own choice: a component that writes none does not share the
// source of one that does, and is not counted among its consumers (a name
// equal to the shared unnamed source's own names that source: one name for one
// identity is one source).
//
// The two objects that carry the component's name can each be named apart from
// it (go-kure/launcher#787), through LoweringContext.ResolveMemberName: the
// author's property, else the Naming hook's answer, else the component name.
// The Kustomization, in both forms: kustomizationName, role
// oam.NameRoleOCIKustomization. The source the component keeps to itself:
// source.objectName, role oam.NameRoleOCISource. Each names the object alone;
// the members keep the component's name, and with it the sibling group and its
// place. The Kustomization's sourceRef names the source by the name its object
// takes. source.objectName renames the kept source and keeps it with the
// component: a component that writes it keeps its own source whatever other
// component has the same identity, and is no consumer of a shared one. It is
// refused beside source.name, which asks for the other form.
//
// LowerComponent first runs the oci parse (parseOCI, the former
// OCIHandler.ToApplicationConfig sequence), so every input the handler refused
// is still refused, with the same cause text. Everything past the parse is the
// terminals' own: the allowed-registries policy is the ocirepository's
// (OCIRepositoryConfig.ApplyPolicy), and both kinds treat a zero interval as
// unset.
//
// Annotations go to both members of a group, so a tier override places the
// group as one; the fluxcd-kustomization alone carries them in the shared
// case. `prune-protection` and `force-replace` cover every object a
// component generates, so both members carry them; every other authored trait
// goes to the fluxcd-kustomization. A shared source carries neither
// annotations nor traits.
type OCIRule struct{}

// ComponentType claims the "oci" component type at the component lowering
// position. build.go registers this rule via RegisterComponentLowering; no
// dispatchable handler exists for "oci".
func (OCIRule) ComponentType() string { return ociType }

// PropertySchema declares the oci component's user-facing properties.
func (OCIRule) PropertySchema() map[string]oam.PropertySchema {
	return oam.DeclareDerived(oam.DeclareBounds(map[string]oam.PropertySchema{
		"source": {
			Type:        oam.PropertyTypeObject,
			Required:    true,
			Description: "OCIRepository source of the artifact to reconcile.",
			Properties:  ociSourceSchema(),
		},
		"kustomizationName": {Type: oam.PropertyTypeString, Description: "Name of the generated Kustomization, in place of the component name, used as written. It names the object alone: the component keeps its name everywhere else."},
		"version":           {Type: oam.PropertyTypeString, Required: true, Description: "Artifact version to reconcile: a tag or sha256:<digest>."},
		"path":              {Type: oam.PropertyTypeString, Default: "./", Description: "Path within the artifact that the Kustomization reconciles."},
		"prune":             {Type: oam.PropertyTypeBoolean, Default: true, Description: "Whether the Kustomization prunes resources removed from the source."},
		"interval":          {Type: oam.PropertyTypeString, Description: "Reconciliation interval as a Flux duration: unsigned, units ms, s, m, h, e.g. 10m or 1h30m; 0s or at least 1ms (default 60m)."},
		"targetNamespace":   {Type: oam.PropertyTypeString, Description: "Set the Kustomization's spec.targetNamespace, which sets or overrides the namespace of every namespaced object in the artifact, Flux custom resources included. No default: unset, each object keeps the namespace the artifact's own kustomize build gives it. Author it when namespaced objects are still without a namespace after that build (the artifact sets none, in the objects or in a kustomization.yaml namespace), since they otherwise fail at apply with \"namespace not specified\". Unlike helmrelease under a Flux namespace, this does not default to the application namespace, because a default would override every object's own namespace."},
		"wait":              {Type: oam.PropertyTypeBoolean, Description: "Set the Kustomization's spec.wait: Flux waits for every resource it applies to become ready before reporting the Kustomization ready. Unset or false emits nothing. Cannot be combined with a non-empty healthChecks, which kustomize-controller ignores when wait is true."},
		"healthChecks": {
			Type:        oam.PropertyTypeArray,
			Description: "Objects listed, in authored order, in the Kustomization's spec.healthChecks: Flux reports the Kustomization ready only once these are ready. The component delivers an opaque artifact, so the list is authored, never derived. An empty list emits nothing. Cannot be combined with wait: true.",
			Items: &oam.PropertySchema{
				Type:        oam.PropertyTypeObject,
				Description: "One object Flux checks for readiness.",
				Properties: map[string]oam.PropertySchema{
					"apiVersion": {Type: oam.PropertyTypeString, Required: true, Description: "API version of the object (e.g. apps/v1, or v1 for a core kind)."},
					"kind":       {Type: oam.PropertyTypeString, Required: true, Description: "Kind of the object (e.g. Deployment)."},
					"name":       {Type: oam.PropertyTypeString, Required: true, Description: "Name of the object."},
					"namespace":  {Type: oam.PropertyTypeString, Description: "Namespace of the object; omit for a cluster-scoped kind."},
				},
			},
		},
		// The ocirepository member holds the url to the allowed registries.
	}, registryBounds("source.url")), map[string]string{
		"kustomizationName": "The component name.",
		"source.name":       "<document>-source-<digest>, for a source several components share; a source one component keeps is named by objectName. Shortened past 253 characters.",
		"source.objectName": "The component name, for a source no other component shares and where name is not set.",
	}, nil)
}

// ociSourceAccessKeys are the keys of source that set the generated
// OCIRepository's registry access (go-kure/launcher#999, serviceAccountName
// go-kure/launcher#1009). Each is passed on as written, under the ocirepository
// terminal's own schema entry, and the terminal's strict decode checks its
// shape: an oci component takes them with the meaning and validation an
// ocirepository has.
var ociSourceAccessKeys = []string{"secretRef", "provider", "insecure", "certSecretRef", "proxySecretRef", "serviceAccountName"}

// ociSourceSchema declares the keys of the oci component's source.
func ociSourceSchema() map[string]oam.PropertySchema {
	out := map[string]oam.PropertySchema{
		"url":        {Type: oam.PropertyTypeString, Required: true, Description: "OCI artifact URL (must use the oci:// scheme)."},
		"name":       {Type: oam.PropertyTypeString, Description: "Name of the generated OCIRepository, in place of the component name (or of <document>-source-<digest> for a source several components share), used as written. The source is then generated on its own, apart from the Kustomization: it carries none of the component's annotations and traits. It must differ from every component name of the document; components that write the same name share the source only when their url, version, interval and registry access (secretRef, provider, insecure, certSecretRef, proxySecretRef, serviceAccountName) are the same. Not with objectName."},
		"objectName": {Type: oam.PropertyTypeString, Description: "Name of the OCIRepository this component keeps to itself, in place of the component name, used as written. Unlike name, it leaves the source with the component: the source is deployed with the Kustomization and carries the component's annotations and its prune-protection and force-replace traits. A component that writes it keeps its own source, also when another component has the same source. Not with name."},
	}
	terminal := (&OCIRepositoryHandler{}).PropertySchema()
	for _, key := range ociSourceAccessKeys {
		schema := terminal[key]
		schema.Description = "Passed as written to the generated " + schema.Description
		out[key] = schema
	}
	return out
}

// ociHealthCheckKeys is the accepted key set of one `healthChecks` entry, the
// fields of Flux's NamespacedObjectKindReference. Any other key is refused.
var ociHealthCheckKeys = []string{"apiVersion", "kind", "name", "namespace"}

// ociProperties is an oci component's properties as parseOCI read them.
type ociProperties struct {
	url     string // oci:// artifact URL
	version string // tag, or sha256:<digest>
	// sourceName is the authored source.name, "" for none: absent, null or an
	// empty string, as the helm component reads its own.
	sourceName string
	// sourceObjectName is the authored source.objectName, read only when
	// sourceObjectNamed: the name of the source the component keeps to itself.
	// An explicit "" is an authored name, and is refused where it is resolved.
	sourceObjectName  string
	sourceObjectNamed bool
	// kustomizationName is the authored kustomizationName, read only when
	// kustomizationNamed, as sourceObjectName is.
	kustomizationName  string
	kustomizationNamed bool

	// The source's registry access (ociSourceAccessKeys), each as authored.
	// A reference is nil when absent or null, and an authored {} is kept as
	// an empty map; provider and serviceAccountName are "" when absent or
	// empty, and insecure is true only when written true.
	secretRef, certSecretRef, proxySecretRef map[string]any
	provider, serviceAccountName             string
	insecure                                 bool

	path            string
	prune           bool
	interval        string // as authored; "" when unset
	targetNamespace string

	// wait sets the Kustomization's spec.wait; false emits nothing.
	wait bool
	// healthChecks become the Kustomization's spec.healthChecks, in order.
	// Never non-empty while wait is true: kustomize-controller ignores
	// healthChecks when wait is true, so parseOCI refuses the pair.
	healthChecks []meta.NamespacedObjectKindReference
}

// parseOCI reads an oci component's properties.
//
//	source:
//	  url: oci://registry.example.com/org/artifact   # required, oci:// scheme
//	  name: artifact-source                           # optional; names the OCIRepository, generated on its own
//	  objectName: artifact                            # optional, not with name; names the OCIRepository the component keeps
//	  secretRef: {name: regcred}                      # optional; as on ocirepository, so are the next five
//	  provider: aws                                   # optional; generic, aws, azure or gcp
//	  insecure: true                                  # optional; false emits nothing
//	  certSecretRef: {name: registry-ca}              # optional
//	  proxySecretRef: {name: registry-proxy}          # optional
//	  serviceAccountName: registry-puller             # optional
//	kustomizationName: artifact-delivery              # optional; names the Kustomization
//	version: 1.2.3                                    # required; tag, or sha256:<digest>
//	path: ./                                          # optional, default "./"
//	prune: true                                       # optional, default true
//	interval: 60m                                     # optional, default 60m
//	targetNamespace: my-workload                      # optional
//	wait: false                                       # optional, no default; true sets spec.wait
//	healthChecks:                                     # optional, not with wait: true; sets spec.healthChecks, in order
//	  - apiVersion: apps/v1                           # required
//	    kind: Deployment                              # required
//	    name: my-workload                             # required
//	    namespace: my-workload                        # optional; omit for a cluster-scoped kind
//
// wait and healthChecks are opt-in (go-kure/launcher#432): a document in which
// neither requests anything — wait absent or false, and healthChecks absent,
// null or empty — builds the same Kustomization it always did. wait: true
// emits spec.wait even beside an empty healthChecks, and a non-empty
// healthChecks emits its checks even beside wait: false. wait: true together
// with a non-empty healthChecks is refused, because kustomize-controller
// ignores healthChecks when wait is true.
func parseOCI(props map[string]any) (*ociProperties, error) {
	out := &ociProperties{path: "./", prune: true}

	src, ok := props["source"].(map[string]any)
	if !ok {
		return nil, errors.New("oci: source is required")
	}
	// A wrongly typed url or version is named as a type error, not reported
	// missing (go-kure/launcher#453).
	srcURL, present, err := parseStringField(src, "url", "oci: source.url")
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, errors.New("oci: source.url is required")
	}
	out.url = srcURL
	if !strings.HasPrefix(out.url, "oci://") {
		// Not quoted: the url can carry a credential (userinfo, a query).
		return nil, errors.New("oci: source.url must use the oci:// scheme")
	}
	if out.sourceName, _, err = parseStringField(src, "name", "oci: source.name"); err != nil {
		return nil, err
	}
	if out.sourceObjectName, out.sourceObjectNamed, err = parseRawStringField(src, "objectName", "oci: source.objectName"); err != nil {
		return nil, err
	}
	if out.sourceObjectNamed && out.sourceName != "" {
		return nil, errors.New("oci: source.objectName and source.name are both set, and each names the OCIRepository in another way: write source.objectName to rename the source the component keeps to itself, which stays with the Kustomization and carries the component's annotations and its prune-protection and force-replace traits; write source.name for a source generated on its own, which components that write the same name share")
	}
	if err := out.parseSourceAccess(src); err != nil {
		return nil, err
	}
	if out.kustomizationName, out.kustomizationNamed, err = parseRawStringField(props, "kustomizationName", "oci: kustomizationName"); err != nil {
		return nil, err
	}

	version, present, err := parseStringField(props, "version", "oci: version")
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, errors.New("oci: version is required (a tag, or sha256:<digest>)")
	}
	out.version = version

	if p, present, err := parseStringField(props, "path", "path"); err != nil {
		return nil, err
	} else if present {
		out.path = p
	}
	if pr, err := parseBoolField(props, "prune", "prune"); err != nil {
		return nil, err
	} else if pr != nil {
		out.prune = *pr
	}
	interval, _, err := parseStringField(props, "interval", "interval")
	if err != nil {
		return nil, err
	}
	out.interval = interval
	if out.interval != "" {
		if err := validateFluxInterval(ociType, out.interval); err != nil {
			return nil, err
		}
	}
	targetNamespace, _, err := parseStringField(props, "targetNamespace", "targetNamespace")
	if err != nil {
		return nil, err
	}
	out.targetNamespace = targetNamespace

	if w, err := parseBoolField(props, "wait", "wait"); err != nil {
		return nil, err
	} else if w != nil {
		out.wait = *w
	}
	healthChecks, err := parseOCIHealthChecks(props)
	if err != nil {
		return nil, err
	}
	out.healthChecks = healthChecks
	if out.wait && len(out.healthChecks) > 0 {
		return nil, errors.New("oci: wait: true and healthChecks are mutually exclusive: kustomize-controller ignores healthChecks when wait is true, so the listed checks would never run; drop wait to check only the listed objects, or drop healthChecks to wait for everything applied")
	}

	return out, nil
}

// parseSourceAccess reads the registry access keys of source. It checks only
// each key's type: shape and values are the ocirepository terminal's.
func (p *ociProperties) parseSourceAccess(src map[string]any) error {
	var err error
	if p.secretRef, err = parseOCISourceRef(src, "secretRef"); err != nil {
		return err
	}
	if p.certSecretRef, err = parseOCISourceRef(src, "certSecretRef"); err != nil {
		return err
	}
	if p.proxySecretRef, err = parseOCISourceRef(src, "proxySecretRef"); err != nil {
		return err
	}
	if p.provider, _, err = parseStringField(src, "provider", "oci: source.provider"); err != nil {
		return err
	}
	if p.serviceAccountName, _, err = parseStringField(src, "serviceAccountName", "oci: source.serviceAccountName"); err != nil {
		return err
	}
	insecure, err := parseBoolField(src, "insecure", "oci: source.insecure")
	if err != nil {
		return err
	}
	p.insecure = insecure != nil && *insecure
	return nil
}

// parseOCISourceRef reads the optional Secret reference source.<key>: nil when
// absent or null, else the authored map, an empty one included.
func parseOCISourceRef(src map[string]any, key string) (map[string]any, error) {
	ref, present, err := parseObjectField(src, key, "oci: source."+key)
	if err != nil || !present {
		return nil, err
	}
	return ref, nil
}

// parseOCIHealthChecks reads the optional `healthChecks` list. Absent, null or
// empty yields nil. Each entry must be an object with only the keys in
// ociHealthCheckKeys; apiVersion (e.g. apps/v1, or v1 for a core kind), kind
// and name are required non-empty strings, and namespace is an optional
// string, left out for a cluster-scoped kind.
func parseOCIHealthChecks(props map[string]any) ([]meta.NamespacedObjectKindReference, error) {
	entries, _, err := parseObjectList(props, "healthChecks")
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, nil
	}
	refs := make([]meta.NamespacedObjectKindReference, 0, len(entries))
	for i, m := range entries {
		label := indexedLabel("healthChecks", i)
		if err := rejectUnknownKeys(m, ociHealthCheckKeys, label); err != nil {
			return nil, err
		}
		apiVersion, err := requiredStringField(m, "apiVersion", label)
		if err != nil {
			return nil, err
		}
		kind, err := requiredStringField(m, "kind", label)
		if err != nil {
			return nil, err
		}
		name, err := requiredStringField(m, "name", label)
		if err != nil {
			return nil, err
		}
		namespace, _, err := parseStringField(m, "namespace", label+".namespace")
		if err != nil {
			return nil, err
		}
		refs = append(refs, meta.NamespacedObjectKindReference{
			APIVersion: apiVersion,
			Kind:       kind,
			Name:       name,
			Namespace:  namespace,
		})
	}
	return refs, nil
}

// LowerComponent validates comp as an oci component and emits its
// ocirepository and fluxcd-kustomization components (see OCIRule).
func (OCIRule) LowerComponent(comp *oam.Component, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	props, err := parseOCI(comp.Properties)
	if err != nil {
		return oam.LoweringResult{}, err
	}
	// The version is held to the level the policy names for a source, default
	// any: the component checked it by nothing before (go-kure/launcher#1644).
	if err := oam.CheckSourceVersion(props.version, lctx.SourceLevel()); err != nil {
		return oam.LoweringResult{}, errors.Wrap(err, "oci: version")
	}
	identity, err := props.sourceIdentity()
	if err != nil {
		return oam.LoweringResult{}, err
	}

	kustomization := oam.Component{
		Name:        comp.Name,
		Type:        fluxcdKustomizationType,
		Traits:      comp.Traits,
		Annotations: maps.Clone(comp.Annotations),
	}
	source := oam.Component{Type: "ocirepository", Properties: props.sourceProperties()}
	// The names below are the component's own, whatever context the rule was
	// handed.
	lctx.Component = comp

	if props.sourceObjectNamed || (props.sourceName == "" && ociSourceConsumers(lctx.Document, identity) < 2) {
		// The component's own source: a same-name sibling group, the source
		// first, as the former handler generated the two objects.
		source.Name = comp.Name
		source.Annotations = maps.Clone(comp.Annotations)
		for _, t := range comp.Traits {
			if oam.IsObjectWideTrait(t.Type) {
				source.Traits = append(source.Traits, oam.TraitWithoutPodMetadata(t))
			}
		}
		spec := memberNameSpec(&OCIRepositoryHandler{}, oam.NameRoleOCISource)
		if props.sourceObjectNamed {
			spec.Property, spec.Authored = "source.objectName", props.sourceObjectName
		}
		if err := lctx.ResolveMemberName(&source, spec); err != nil {
			return oam.LoweringResult{}, errors.Wrapf(err, "%s: naming the source", ociType)
		}
		// The reference follows the object's name, not the member's.
		kustomization.Properties = props.kustomizationProperties(source.ObjectName())
		if err := props.nameKustomization(lctx, &kustomization); err != nil {
			return oam.LoweringResult{}, err
		}
		return oam.LoweringResult{Components: []oam.Component{source, kustomization}}, nil
	}

	// The source on its own: the one the author named, or the one the document's
	// unnamed consumers of this identity share.
	name, adopted, err := generatedSourceName(lctx, ociType, comp, "OCIRepository", identity, props.sourceName)
	if err != nil {
		return oam.LoweringResult{}, err
	}
	var result oam.LoweringResult
	if !adopted {
		source.Name = name
		result.Components = append(result.Components, source)
	}
	kustomization.Properties = props.kustomizationProperties(name)
	if err := props.nameKustomization(lctx, &kustomization); err != nil {
		return oam.LoweringResult{}, err
	}
	// Such a source is the application's (see OCIRule): ordered after it,
	// whether this component generated or adopted it, the Kustomization makes
	// it a generated source, held by the application bundle ahead of every group.
	kustomization.OrderAfter(name)
	result.Components = append(result.Components, kustomization)
	return result, nil
}

// memberNameSpec is the NameSpec a rule resolves the object of a member with
// (oam.LoweringContext.ResolveMemberName): role, and the kind and scope the
// member's own handler declares for that object, so the name is claimed as the
// object the handler generates.
func memberNameSpec(handler oam.ComponentObjectProvider, role oam.NameRole) oam.NameSpec {
	kind, scope := handler.ComponentObject()
	return oam.NameSpec{
		Role:          role,
		Kind:          kind,
		ClusterScoped: scope == oam.ObjectScopeCluster,
		FluxScoped:    scope == oam.ObjectScopeFlux,
	}
}

// nameKustomization resolves the name of the component's Kustomization
// (kustomizationName, else the Naming hook under role
// oam.NameRoleOCIKustomization, else the component name) and sets it on the
// fluxcd-kustomization member.
func (p *ociProperties) nameKustomization(lctx oam.LoweringContext, kustomization *oam.Component) error {
	spec := memberNameSpec(&FluxcdKustomizationHandler{}, oam.NameRoleOCIKustomization)
	if p.kustomizationNamed {
		spec.Property, spec.Authored = "kustomizationName", p.kustomizationName
	}
	if err := lctx.ResolveMemberName(kustomization, spec); err != nil {
		return errors.Wrapf(err, "%s: naming the Kustomization", ociType)
	}
	return nil
}

// sourceIdentity is the content identity of the component's source: every
// input that shapes the OCIRepository, namely the url, the version, the
// effective interval and the registry access, as JSON so that no separator
// inside a url can make two identities collide. The interval is the parsed
// duration, so 60m, 1h and unset (the default, and zero, which the terminals
// read as unset) are one identity. The access keys follow the interval and are
// left out when unset, so a source without them keeps the identity, and the
// shared name, it had before they existed; a reference is encoded as authored,
// an empty {} included. The "oci-artifact:" prefix keeps it apart from the
// helm rule's identity for an OCI chart (helmSourceIdentity).
func (p *ociProperties) sourceIdentity() (string, error) {
	interval := parseDuration(effectiveInterval(p.interval))
	defaultFluxSourceInterval(&interval)
	b, err := json.Marshal(struct {
		URL            string `json:"url"`
		Version        string `json:"version"`
		Interval       string `json:"interval"`
		SecretRef      any    `json:"secretRef,omitempty"`
		Provider       string `json:"provider,omitempty"`
		Insecure       bool   `json:"insecure,omitempty"`
		CertSecretRef  any    `json:"certSecretRef,omitempty"`
		ProxySecretRef any    `json:"proxySecretRef,omitempty"`
		// After the go-kure/launcher#999 keys, so that adding it changed
		// no identity.
		ServiceAccountName string `json:"serviceAccountName,omitempty"`
	}{
		p.url, p.version, interval.Duration.String(),
		// Through refOrNil: a nil map in an `any` is a non-nil interface,
		// which omitempty keeps and encodes as null, changing every identity.
		refOrNil(p.secretRef), p.provider, p.insecure,
		refOrNil(p.certSecretRef), refOrNil(p.proxySecretRef),
		p.serviceAccountName,
	})
	if err != nil {
		return "", errors.Wrapf(err, "%s: encoding the source identity", ociType)
	}
	return "oci-artifact:" + string(b), nil
}

// refOrNil is ref as an interface value: nil when ref is nil, so that
// omitempty leaves it out.
func refOrNil(ref map[string]any) any {
	if ref == nil {
		return nil
	}
	return ref
}

// ociSourceConsumers counts the oci components of doc that name no source of
// their own (source.name, source.objectName) and whose source has the
// given identity, the component being lowered included. A component that
// names its source keeps it apart, so it is no consumer of the shared one. A
// component that does
// not parse counts for nothing: its own lowering refuses it. A nil doc (a rule
// driven directly, outside the engine) has only the component at hand.
func ociSourceConsumers(doc *oam.Application, identity string) int {
	if doc == nil {
		return 1
	}
	n := 0
	for i := range doc.Spec.Components {
		c := &doc.Spec.Components[i]
		if c.Type != ociType {
			continue
		}
		props, err := parseOCI(c.Properties)
		if err != nil || props.sourceName != "" || props.sourceObjectNamed {
			continue
		}
		if other, err := props.sourceIdentity(); err == nil && other == identity {
			n++
		}
	}
	return n
}

// sourceProperties are the ocirepository component's properties: the url, the
// version as ref.tag, or ref.digest for a sha256: value, the authored
// interval (unset, the terminal applies its own 60m default) and the registry
// access keys that are set. A reference is a copy, so that no two lowered
// components share one map.
func (p *ociProperties) sourceProperties() map[string]any {
	ref := map[string]any{"tag": p.version}
	if strings.HasPrefix(p.version, digestPrefix) {
		ref = map[string]any{"digest": p.version}
	}
	out := map[string]any{"url": p.url, "ref": ref}
	if p.interval != "" {
		out["interval"] = p.interval
	}
	for key, secret := range map[string]map[string]any{"secretRef": p.secretRef, "certSecretRef": p.certSecretRef, "proxySecretRef": p.proxySecretRef} {
		if secret != nil {
			out[key] = maps.Clone(secret)
		}
	}
	if p.provider != "" {
		out["provider"] = p.provider
	}
	if p.serviceAccountName != "" {
		out["serviceAccountName"] = p.serviceAccountName
	}
	if p.insecure {
		out["insecure"] = true
	}
	return out
}

// kustomizationProperties are the fluxcd-kustomization component's properties,
// its sourceRef naming the OCIRepository source.
func (p *ociProperties) kustomizationProperties(source string) map[string]any {
	out := map[string]any{
		"path":      p.path,
		"prune":     p.prune,
		"sourceRef": map[string]any{"kind": "OCIRepository", "name": source},
	}
	if p.interval != "" {
		out["interval"] = p.interval
	}
	// No default, unlike helmrelease: a Kustomization targetNamespace
	// overrides every object's namespace (go-kure/launcher#622).
	if p.targetNamespace != "" {
		out["targetNamespace"] = p.targetNamespace
	}
	if p.wait {
		out["wait"] = true
	}
	if len(p.healthChecks) > 0 {
		checks := make([]any, 0, len(p.healthChecks))
		for _, ref := range p.healthChecks {
			check := map[string]any{"apiVersion": ref.APIVersion, "kind": ref.Kind, "name": ref.Name}
			if ref.Namespace != "" {
				check["namespace"] = ref.Namespace
			}
			checks = append(checks, check)
		}
		out["healthChecks"] = checks
	}
	return out
}
