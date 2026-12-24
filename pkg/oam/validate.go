package oam

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/go-kure/launcher/pkg/errors"
)

// SupportedAPIVersion is the only apiVersion this package's parser and validator
// accept for the documents it decodes itself. The raw-document lowering seam is the
// one place another group is admitted: a RawDocumentLoweringRule may claim a kind
// under the group it declares via RawDocumentAPIVersioner (lowering.go), and the
// documents that rule emits may carry that group (checkLoweredAPIVersion).
const SupportedAPIVersion = "launcher.gokure.dev/v1alpha1"

// validComponentTypes is the Phase 2 set. Updated when Phase 2 handlers land.
//
// The entries stand in the order of their type, as sort.Strings gives it; a
// new type goes at its position (TestKindLists_InOrder, pkg/cmd/kurel).
var validComponentTypes = map[string]bool{
	"alertmanager":                     true,
	"apiservice":                       true,
	"artifactgenerator":                true,
	"backendtlspolicy":                 true,
	"bucket":                           true,
	"certificate":                      true,
	"cilium-bgpadvertisement":          true,
	"cilium-bgpclusterconfig":          true,
	"cilium-bgpnodeconfigoverride":     true,
	"cilium-bgppeerconfig":             true,
	"cilium-cidrgroup":                 true,
	"cilium-clusterwidenetworkpolicy":  true,
	"cilium-egressgatewaypolicy":       true,
	"cilium-loadbalancerippool":        true,
	"cilium-localredirectpolicy":       true,
	"cilium-networkpolicy":             true,
	"cilium-nodeconfig":                true,
	"clusterexternalsecret":            true,
	"clusterissuer":                    true,
	"clusterrole":                      true,
	"clusterrolebinding":               true,
	"clustersecretstore":               true,
	"cnpg-backup":                      true,
	"cnpg-cluster":                     true,
	"cnpg-clusterimagecatalog":         true,
	"cnpg-database":                    true,
	"cnpg-databaserole":                true,
	"cnpg-imagecatalog":                true,
	"cnpg-objectstore":                 true,
	"cnpg-pooler":                      true,
	"cnpg-publication":                 true,
	"cnpg-scheduledbackup":             true,
	"cnpg-subscription":                true,
	"configmap":                        true,
	"crd":                              true,
	"cronjob":                          true,
	"csidriver":                        true,
	"daemonset":                        true,
	"deployment":                       true,
	"endpointslice":                    true,
	"externalsecret":                   true,
	"fluxcd-alert":                     true,
	"fluxcd-kustomization":             true,
	"fluxcd-provider":                  true,
	"fluxcd-receiver":                  true,
	"garage-bucket":                    true,
	"garage-key":                       true,
	"gateway":                          true,
	"gatewayclass":                     true,
	"gitrepository":                    true,
	"grpcroute":                        true,
	"helm":                             true,
	"helmchart":                        true,
	"helmrelease":                      true,
	"helmrepository":                   true,
	"helmtemplate":                     true,
	"horizontalpodautoscaler":          true,
	"httproute":                        true,
	"imagepolicy":                      true,
	"imagerepository":                  true,
	"imageupdateautomation":            true,
	"ingress":                          true,
	"ingressclass":                     true,
	"issuer":                           true,
	"job":                              true,
	"limitrange":                       true,
	"listenerset":                      true,
	"manifests":                        true,
	"mariadb":                          true,
	"mariadb-backup":                   true,
	"mariadb-physicalbackup":           true,
	"mariadb-restore":                  true,
	"mariadb-sqljob":                   true,
	"metallb-bfdprofile":               true,
	"metallb-bgpadvertisement":         true,
	"metallb-bgppeer":                  true,
	"metallb-community":                true,
	"metallb-ipaddresspool":            true,
	"metallb-l2advertisement":          true,
	"mutatingadmissionpolicy":          true,
	"mutatingadmissionpolicybinding":   true,
	"mutatingwebhookconfiguration":     true,
	"namespace":                        true,
	"networkpolicy":                    true,
	"oci":                              true,
	"ocirepository":                    true,
	"passthrough":                      true,
	"persistentvolume":                 true,
	"persistentvolumeclaim":            true,
	"pod":                              true,
	"poddisruptionbudget":              true,
	"podmonitor":                       true,
	"podtemplate":                      true,
	"postgresql":                       true,
	"priorityclass":                    true,
	"prometheus":                       true,
	"prometheus-probe":                 true,
	"prometheusrule":                   true,
	"referencegrant":                   true,
	"replicaset":                       true,
	"replicationcontroller":            true,
	"replicationdestination":           true,
	"replicationsource":                true,
	"resourcequota":                    true,
	"resourcesetinputprovider":         true,
	"role":                             true,
	"rolebinding":                      true,
	"runtimeclass":                     true,
	"secret":                           true,
	"secretstore":                      true,
	"service":                          true,
	"serviceaccount":                   true,
	"servicecidr":                      true,
	"servicemonitor":                   true,
	"statefulset":                      true,
	"storageclass":                     true,
	"tcproute":                         true,
	"thanosruler":                      true,
	"tlsroute":                         true,
	"udproute":                         true,
	"validatingadmissionpolicy":        true,
	"validatingadmissionpolicybinding": true,
	"validatingwebhookconfiguration":   true,
	"vl-agent":                         true,
	"vl-cluster":                       true,
	"vl-distributed":                   true,
	"vl-single":                        true,
	"vm-agent":                         true,
	"vm-alert":                         true,
	"vm-alertmanager":                  true,
	"vm-alertmanager-config":           true,
	"vm-anomaly":                       true,
	"vm-auth":                          true,
	"vm-cluster":                       true,
	"vm-distributed":                   true,
	"vm-estimator":                     true,
	"vm-single":                        true,
	"volumeattributesclass":            true,
	"vt-agent":                         true,
	"vt-cluster":                       true,
	"vt-single":                        true,
	"webservice":                       true,
	"worker":                           true,
}

// validTraitTypes is the set of supported Trait Kinds from design-kurel-package.md §4.3.
//
// fluxcd-patches and fluxcd-postbuild stay admitted although launcher has no
// handler for them (deliveryTraitTypes, transform.go): a consumer that delivers
// through Flux registers its own, and without one the transform refuses the trait
// with a "no handler" error that says so.
var validTraitTypes = map[string]bool{
	"expose":               true,
	"ingress":              true,
	"httproute":            true,
	"certificate":          true,
	"external-secret":      true,
	"configmap":            true,
	"secret":               true,
	"networkpolicy":        true,
	"cilium-networkpolicy": true,
	"volsync":              true,
	"scaler":               true,
	"pvc":                  true,
	"rbac":                 true,
	"security-context":     true,
	"fluxcd-patches":       true,
	"fluxcd-postbuild":     true,
	"prune-protection":     true,
	"topology-spread":      true,
	"force-replace":        true,
	"disruption":           true,
	"monitoring":           true,
	"metadata":             true,
	"env":                  true,
	"env-from":             true,
	"volume":               true,
	"sidecar":              true,
	"init-container":       true,
}

// validPolicyTypes is the set of Policy Kinds a document may name without any caller
// widening it: the built-in handlers' Kinds (dependency, placement) and the delivery
// Kinds (deliveryPolicyTypes, transform.go).
//
// health-checks and reconciliation stay admitted although launcher has no handler for
// them, as app-dependency does: a consumer that delivers through Flux registers its
// own, and without one the build refuses the policy with a "no handler for Policy
// Kind" error that says so. Refusing them at parse would replace that message.
//
// pkg/oam cannot import the registry, so the built-in half is a copy; a test in
// pkg/cmd/kurel holds every registered policy handler's type to this set.
var validPolicyTypes = map[string]bool{
	"app-dependency": true,
	"dependency":     true,
	"health-checks":  true,
	"placement":      true,
	"reconciliation": true,
}

// traitComponentRestrictions maps Trait Kinds to the Component Kinds they support.
// Traits not listed here are allowed on any Component Kind. The scaler's row is
// derived from the table that also names what its HorizontalPodAutoscaler scales
// (scalerTargets), so the two cannot disagree.
var traitComponentRestrictions = map[string]map[string]bool{
	"scaler":     scalerAdmittedTypes(),
	"disruption": {"webservice": true, "worker": true, "deployment": true, "role-deployment": true, "statefulset": true},
	// monitoring reads the workload of a webservice or a worker: the Service
	// member a webservice lowers to carries it, and a worker's deployment member.
	"monitoring": {"webservice": true, "worker": true, "service": true, "role-deployment": true},
}

// validate performs semantic validation on a parsed Application.
func validate(app *Application) error {
	return validateWithExtraTypes(app, nil, nil, nil, LowerableTypes{})
}

// validateWithCustomTraits is like validate but also accepts custom Trait Kind names
// derived from CapabilityDefinition files supplied via --capability-def.
func validateWithCustomTraits(app *Application, customTraitTypes map[string]bool) error {
	return validateWithExtraTypes(app, customTraitTypes, nil, nil, LowerableTypes{})
}

// validateWithExtraTypes is validateWithCustomTraits widened with a LowerableTypes
// set (lowering.go): a kind, Component Kind, or Trait Kind claimed by a registered
// lowering rule passes validation even though it is absent from the strict allowlists
// above, because the lowering fixpoint removes it before any handler ever sees it. An
// empty LowerableTypes is exactly today's strict behavior — the two wrappers above are
// unchanged in observable effect.
//
// The widening is per position and nothing else: a name in lowerable.ComponentTypes
// admits that Component Kind only, never the same string used as a kind or a Trait
// Kind. Every other rule (name syntax, duplicates, trait/component restrictions, the
// at-least-one-component requirement) still applies to a document whose kind, or one of whose
// Component, Trait or Policy Kinds, is admitted this way.
//
// A Policy Kind is checked against validPolicyTypes the same way, widened by
// lowerable.PolicyTypes and customPolicyTypes. Both are accepted in the same
// position and nothing else: a Policy Kind never admits a Component or Trait Kind.
//
// customComponentTypes is a SEPARATE type-acceptance channel from
// lowerable.ComponentTypes: it widens which Component Kind names are accepted, exactly
// like customTraitTypes does for traits, but — unlike lowerable.ComponentTypes — never
// signals "this component is still being lowered, defer the trait/component
// restriction check" to validateTrait. Passing a terminal handler-backed Component Kind
// (e.g. from validateSettled's t.componentHandlers) via lowerable.ComponentTypes would
// incorrectly skip that restriction recheck for a component that is done lowering;
// customComponentTypes exists so a caller can accept such a Kind without also
// suppressing the recheck.
//
// customPolicyTypes is the policy counterpart: the Policy Kinds a registered handler
// answers for (validateSettled's t.policyHandlers). A Policy Kind has no
// trait/component restriction to defer, so it is one set with lowerable.PolicyTypes
// in effect; it stays a separate argument so the settled-document check, which passes
// an empty LowerableTypes, can still accept a handler-backed Kind.
func validateWithExtraTypes(app *Application, customTraitTypes map[string]bool, customComponentTypes map[string]bool, customPolicyTypes map[string]bool, lowerable LowerableTypes) error {
	_, err := validateWithExtraTypesAt(app, customTraitTypes, customComponentTypes, customPolicyTypes, lowerable)
	return err
}

// elemRef names the component, trait or policy of a document that an error is about, by
// index. The zero value names the document itself: the failure is no element's. It lets
// the lowering engine put the element in LoweringError.Origin without reading the
// element out of the error text.
type elemRef struct {
	position Position // "" (the document), PositionComponent, PositionTrait or PositionPolicy
	index    int      // the component or the policy, by index in the document
	trait    int      // the trait, by index in its component, at PositionTrait
}

// validateWithExtraTypesAt is validateWithExtraTypes that also says which element a failure
// is about. The error is the one validateWithExtraTypes returns, unchanged.
func validateWithExtraTypesAt(app *Application, customTraitTypes map[string]bool, customComponentTypes map[string]bool, customPolicyTypes map[string]bool, lowerable LowerableTypes) (elemRef, error) {
	if app.APIVersion != SupportedAPIVersion {
		return elemRef{}, oamValidationError("apiVersion", fmt.Sprintf("unsupported apiVersion %q, expected %q",
			app.APIVersion, SupportedAPIVersion))
	}

	if app.Kind != "Application" && !slices.Contains(lowerable.Kinds, app.Kind) {
		return elemRef{}, oamValidationError("kind", fmt.Sprintf("expected kind Application, got %q", app.Kind))
	}

	if app.Metadata.Name == "" {
		return elemRef{}, oamValidationError("metadata.name", "metadata.name is required")
	}

	if errs := validation.IsDNS1123Subdomain(app.Metadata.Name); len(errs) > 0 {
		return elemRef{}, oamValidationError("metadata.name", fmt.Sprintf("metadata.name %q is not a valid DNS-1123 subdomain",
			app.Metadata.Name))
	}

	if app.Metadata.Namespace != "" {
		if errs := validation.IsDNS1123Label(app.Metadata.Namespace); len(errs) > 0 {
			return elemRef{}, oamValidationError("metadata.namespace", fmt.Sprintf("metadata.namespace %q is not a valid DNS-1123 label (%s)",
				app.Metadata.Namespace, namespaceLabelRule))
		}
	}

	if len(app.Spec.Components) == 0 {
		return elemRef{}, oamValidationError("spec.components", "spec.components must contain at least one component")
	}

	// An authored type identity is validated as the plain type it resolves to; app
	// itself is never changed, the Transformer resolves it again on entry.
	resolved, ref, err := lowerable.identities.resolveAt(app, byKey)
	if err != nil {
		return ref, typeValidationError(refPrefixed(app, ref, err))
	}
	app = resolved

	lowerableComponentTypes := toTypeSet(lowerable.ComponentTypes)
	allTraitTypes := mergeTypeSets(customTraitTypes, lowerable.TraitTypes)

	seenNames := make(map[string]componentNameClaim)
	for i, c := range app.Spec.Components {
		if trait, err := validateComponent(&c, i, seenNames, allTraitTypes, lowerableComponentTypes, customComponentTypes); err != nil {
			if trait >= 0 {
				return elemRef{position: PositionTrait, index: i, trait: trait}, err
			}
			return elemRef{position: PositionComponent, index: i}, err
		}
	}

	allPolicyTypes := mergeTypeSets(customPolicyTypes, lowerable.PolicyTypes)
	seenPolicyNames := make(map[string]bool)
	for i, p := range app.Spec.Policies {
		if err := validateApplicationPolicy(&p, i, seenPolicyNames, allPolicyTypes); err != nil {
			return elemRef{position: PositionPolicy, index: i}, err
		}
	}

	if i, err := validateComponentLabelValues(app.Spec.Components); err != nil {
		return elemRef{position: PositionComponent, index: i}, err
	}
	return elemRef{}, nil
}

// namespaceLabelRule spells out the Kubernetes namespace rule (a DNS-1123 label) in every
// namespace refusal, so a reader who wrote a dotted or over-long namespace learns why it is
// refused; the apiserver would refuse the same namespace.
const namespaceLabelRule = "a Kubernetes namespace is at most 63 lowercase letters, digits or '-', starts and ends with a letter or digit, and contains no dots"

// checkNamespaceLabel refuses a set namespace that is not a DNS-1123 label. what names the
// value as its reader knows it ("namespace", "flux namespace"); "" passes.
func checkNamespaceLabel(what, namespace string) error {
	if namespace == "" {
		return nil
	}
	if errs := validation.IsDNS1123Label(namespace); len(errs) > 0 {
		return errors.Errorf("%s %q is not a valid DNS-1123 label (%s)", what, namespace, namespaceLabelRule)
	}
	return nil
}

// toTypeSet builds a membership set from a type-name slice. Returns nil for an empty
// slice so a nil-vs-empty-map check is not needed at call sites (a nil map still
// answers `false` to every lookup).
func toTypeSet(types []string) map[string]bool {
	if len(types) == 0 {
		return nil
	}
	set := make(map[string]bool, len(types))
	for _, t := range types {
		set[t] = true
	}
	return set
}

// mergeTypeSets returns a set containing every key of base plus every element of
// extra. base is never mutated: it is the caller's CapabilityDefinition-derived map,
// which must not silently gain lowering claims that outlive this one validation.
func mergeTypeSets(base map[string]bool, extra []string) map[string]bool {
	if len(extra) == 0 {
		return base
	}
	merged := make(map[string]bool, len(base))
	for k := range base {
		merged[k] = true
	}
	for _, t := range extra {
		merged[t] = true
	}
	return merged
}

// componentNameClaim records the first component that took a name, so a repeat is
// accepted only from another member of the same sibling group (group is nil for
// every component that is not a member) of a type no member has yet.
type componentNameClaim struct {
	group *siblingGroup
	types map[string]bool
}

// validateComponent checks one component and its traits. A refusal of a trait returns the
// trait's index in the component; a refusal of the component itself returns -1.
func validateComponent(c *Component, index int, seenNames map[string]componentNameClaim, customTraitTypes map[string]bool, lowerableComponentTypes map[string]bool, customComponentTypes map[string]bool) (trait int, err error) {
	if c.Name == "" {
		return -1, oamValidationError("name", fmt.Sprintf("spec.components[%d].name is required", index))
	}

	if errs := validation.IsDNS1123Subdomain(c.Name); len(errs) > 0 {
		return -1, oamValidationError("name", fmt.Sprintf("component name %q is not a valid DNS-1123 subdomain", c.Name))
	}

	// An authored component never carries a sibling group, so an authored
	// duplicate is refused exactly as before; only members of one group, each of a
	// distinct type, may share a name.
	if claim, seen := seenNames[c.Name]; seen {
		if claim.group == nil || claim.group != c.siblingGroup || claim.types[c.Type] {
			return -1, oamValidationError("name", fmt.Sprintf("duplicate component name %q", c.Name))
		}
		claim.types[c.Type] = true
	} else {
		seenNames[c.Name] = componentNameClaim{group: c.siblingGroup, types: map[string]bool{c.Type: true}}
	}

	if c.Type == "" {
		return -1, oamValidationError("type", fmt.Sprintf("component %q missing type", c.Name))
	}

	if !validComponentTypes[c.Type] && !lowerableComponentTypes[c.Type] && !customComponentTypes[c.Type] {
		return -1, errors.NewValidationError("type", c.Type, c.Name, supportedComponentTypes())
	}

	for j, t := range c.Traits {
		if err := validateTrait(&t, c.Name, c.Type, c.Properties, j, customTraitTypes, lowerableComponentTypes[c.Type]); err != nil {
			return j, err
		}
	}

	return -1, nil
}

// validateTrait checks a trait's Trait Kind and, unless componentIsLowerable, its
// trait-component restriction. componentIsLowerable is true when componentType is not
// yet terminal — it will be rewritten by a registered ComponentLoweringRule before the
// fixpoint settles, so componentType is not the Component Kind the trait will actually end up
// attached to. Checking the restriction here would validate against the wrong
// Component Kind (e.g. rejecting "scaler" on a Composite Component whose lowering
// rule would emit "webservice", which does support it). validateSettled (lowering.go)
// re-runs this same check after the fixpoint settles, against the real terminal
// Component Kind, so deferring here does not skip the check — it moves it to where the
// terminal Component Kind is known.
//
// A scaler is also refused on a component that authors `replicas`
// (validateScalerReplicas), under the same deferral: the properties a lowering
// rule emits are the ones the settled pass sees.
func validateTrait(t *Trait, componentName, componentType string, componentProps map[string]any, index int, customTraitTypes map[string]bool, componentIsLowerable bool) error {
	if t.Type == "" {
		return oamValidationError("type", fmt.Sprintf("component %q trait[%d] missing type",
			componentName, index))
	}

	if !validTraitTypes[t.Type] && !customTraitTypes[t.Type] {
		return errors.NewValidationError("type", t.Type, componentName, supportedTraitTypes())
	}

	if componentIsLowerable {
		return nil
	}

	if allowed, restricted := traitComponentRestrictions[t.Type]; restricted {
		if !allowed[componentType] {
			supportedTypes := make([]string, 0, len(allowed))
			for ct := range allowed {
				supportedTypes = append(supportedTypes, ct)
			}
			slices.Sort(supportedTypes)
			return oamValidationError("type", fmt.Sprintf(
				"trait %q is not supported on Component Kind %q (component %q); supported Component Kinds: %s",
				t.Type, componentType, componentName, strings.Join(supportedTypes, ", ")))
		}
	}

	return validateScalerReplicas(t, componentName, componentType, componentProps)
}

// validateScalerReplicas refuses a scaler trait on a component that authors
// `replicas` (go-kure/launcher#1179). The HorizontalPodAutoscaler owns the
// replica count of the workload it scales, so the scaler builds that
// workload without spec.replicas; an authored count would be accepted and
// applied to nothing, or, kept in the manifest, reset by every apply (the
// Kubernetes documentation advises removing spec.replicas when an HPA is
// enabled). An authored null is no count (the null contract). The message
// names the workload the Component Kind builds (scalerTargets): a Deployment
// for the Deployment kinds, a StatefulSet for a statefulset.
func validateScalerReplicas(t *Trait, componentName, componentType string, props map[string]any) error {
	if t.Type != "scaler" {
		return nil
	}
	if v, ok := props["replicas"]; ok && !isNullValue(v) {
		workload := DefaultScaleTarget.Kind
		if target, ok := ScalerTargetFor(componentType); ok {
			workload = target.Kind
		}
		return oamValidationError("properties.replicas", fmt.Sprintf(
			"component %q sets replicas and has a scaler trait: the HorizontalPodAutoscaler owns the replica count, so the %s is built without spec.replicas; remove replicas and set minReplicas and maxReplicas on the scaler",
			componentName, workload))
	}
	return nil
}

// validateApplicationPolicy checks that an application policy entry has a valid name and
// a known type: one of validPolicyTypes or one in extraTypes (a registered handler's, or
// one a lowering rule claims). There is no semantic interpretation of policy
// properties. See design-kurel-package.md §4.4.
func validateApplicationPolicy(p *ApplicationPolicy, index int, seenNames map[string]bool, extraTypes map[string]bool) error {
	if p.Name == "" {
		return oamValidationError("name", fmt.Sprintf("spec.policies[%d].name is required", index))
	}

	if errs := validation.IsDNS1123Subdomain(p.Name); len(errs) > 0 {
		return oamValidationError("name", fmt.Sprintf("policy name %q is not a valid DNS-1123 subdomain", p.Name))
	}

	if seenNames[p.Name] {
		return oamValidationError("name", fmt.Sprintf("duplicate policy name %q", p.Name))
	}
	seenNames[p.Name] = true

	if p.Type == "" {
		return oamValidationError("type", fmt.Sprintf("policy %q missing type", p.Name))
	}

	if !validPolicyTypes[p.Type] && !extraTypes[p.Type] {
		return errors.NewValidationError("type", p.Type, p.Name, supportedPolicyTypes())
	}

	return nil
}

// validateClusterProfile checks a decoded ClusterProfile: apiVersion, kind and
// metadata.name, mirroring the semantic validation that validate() applies to
// Application documents, and then what the spec states.
func validateClusterProfile(profile *ClusterProfile) error {
	if profile.APIVersion != SupportedAPIVersion {
		return profileValidationError("apiVersion", fmt.Sprintf("unsupported apiVersion %q, expected %q",
			profile.APIVersion, SupportedAPIVersion))
	}
	if profile.Kind != "ClusterProfile" {
		return profileValidationError("kind", fmt.Sprintf("expected kind ClusterProfile, got %q", profile.Kind))
	}
	if profile.Metadata.Name == "" {
		return profileValidationError("metadata.name", "metadata.name is required")
	}
	if errs := validation.IsDNS1123Subdomain(profile.Metadata.Name); len(errs) > 0 {
		return profileValidationError("metadata.name", fmt.Sprintf("metadata.name %q is not a valid DNS-1123 subdomain",
			profile.Metadata.Name))
	}
	switch profile.Spec.GitopsEngine {
	case "", "fluxcd":
		// normalize the absent-field default
		profile.Spec.GitopsEngine = "fluxcd"
	default:
		return profileValidationError("spec.gitopsEngine",
			fmt.Sprintf("unsupported gitopsEngine %q; supported values: fluxcd", profile.Spec.GitopsEngine))
	}
	if profile.Spec.KubernetesVersion != "" {
		if _, err := ParseKubernetesVersion(profile.Spec.KubernetesVersion); err != nil {
			return profileValidationError("spec.kubernetesVersion", "spec.kubernetesVersion: "+err.Error())
		}
	}
	// The overrides change what a stated release implies, so with no release they
	// have nothing to change: the build checks no gate without one. A name the
	// lifecycle table lacks would be a silent no-op, so it is refused.
	if len(profile.Spec.FeatureGates) > 0 {
		if profile.Spec.KubernetesVersion == "" {
			return profileValidationError("spec.featureGates", "spec.featureGates needs spec.kubernetesVersion")
		}
		for _, name := range slices.Sorted(maps.Keys(profile.Spec.FeatureGates)) {
			if _, known := lookupFeatureGate(name); !known {
				return profileValidationError("spec.featureGates", fmt.Sprintf("spec.featureGates: unknown gate %q; known gates: %s",
					name, strings.Join(FeatureGateNames(), ", ")))
			}
		}
	}
	return validateClusterServes(profile.Spec)
}

// validParamTypes is the set of accepted ParameterDecl.Type values. An array or
// object parameter is substituted as a whole YAML node (ResolveParameters); only
// its shape is checked here, since a parameter cannot declare items/properties —
// the consuming handler's schema validates the content after substitution.
var validParamTypes = map[string]bool{
	"string":  true,
	"integer": true,
	"boolean": true,
	"array":   true,
	"object":  true,
}

// validatePackage performs semantic validation on a parsed Package.
func validatePackage(pkg *Package) error {
	if pkg.APIVersion != SupportedAPIVersion {
		return packageValidationError("apiVersion", fmt.Sprintf("unsupported apiVersion %q, expected %q",
			pkg.APIVersion, SupportedAPIVersion))
	}
	if pkg.Kind != "Package" {
		return packageValidationError("kind", fmt.Sprintf("expected kind Package, got %q", pkg.Kind))
	}
	if pkg.Metadata.Name == "" {
		return packageValidationError("metadata.name", "metadata.name is required")
	}

	seenNames := make(map[string]bool, len(pkg.Spec.Parameters))
	for i, p := range pkg.Spec.Parameters {
		if p.Name == "" {
			return packageValidationError("parameters", fmt.Sprintf("parameters[%d].name is required", i))
		}
		if seenNames[p.Name] {
			return packageValidationError("parameters", fmt.Sprintf("duplicate parameter name %q", p.Name))
		}
		seenNames[p.Name] = true
		if !validParamTypes[string(p.Type)] {
			return packageValidationError("parameters", fmt.Sprintf(
				"parameter %q has invalid type %q; supported types: string, integer, boolean, array, object", p.Name, p.Type))
		}
		if err := validateParamDefault(&p); err != nil {
			return err
		}
	}
	return nil
}

// validateParamDefault checks that a ParameterDecl.Default is compatible with
// the declared Type. Defaults containing ${name} placeholder references are
// deferred to build time (their referenced values are not yet known at parse
// time); all other defaults are validated immediately. An array or object default
// must be a YAML list or map; a string default for those types is refused, with or
// without placeholders, rather than parsed as YAML.
func validateParamDefault(p *ParameterDecl) error {
	if p.Default == nil {
		return nil
	}
	if p.Type == "array" || p.Type == "object" {
		if err := checkStructuredShape(p.Default, string(p.Type)); err != nil {
			return packageValidationError("parameters",
				fmt.Sprintf("parameter %q has a default that %s", p.Name, err.Error()))
		}
		return nil
	}
	defStr, isStr := p.Default.(string)
	if isStr {
		if placeholderRE.MatchString(defStr) {
			return nil // validated at build time when referenced params are known
		}
		switch string(p.Type) {
		case "integer":
			if _, err := strconv.Atoi(defStr); err != nil {
				return packageValidationError("parameters",
					fmt.Sprintf("parameter %q has default %q which is not a valid integer", p.Name, defStr))
			}
		case "boolean":
			if _, err := strconv.ParseBool(defStr); err != nil {
				return packageValidationError("parameters",
					fmt.Sprintf("parameter %q has default %q which is not a valid boolean (use true or false)", p.Name, defStr))
			}
		}
		return nil
	}
	// Non-string default: the Go type decoded by yaml.Unmarshal must match the declared type.
	switch string(p.Type) {
	case "integer":
		if _, ok := IntegerValue(p.Default); ok {
			break
		}
		switch tv := p.Default.(type) {
		case float64:
			if tv != math.Trunc(tv) {
				return packageValidationError("parameters",
					fmt.Sprintf("parameter %q has fractional default %g; integer parameters require whole numbers", p.Name, tv))
			}
			// An integral float64 IntegerValue refused is outside the int64 range.
			return packageValidationError("parameters",
				fmt.Sprintf("parameter %q has default %g outside the integer range", p.Name, tv))
		default:
			return packageValidationError("parameters",
				fmt.Sprintf("parameter %q (type integer) has default of type %T; expected a whole number", p.Name, p.Default))
		}
	case "boolean":
		if _, ok := p.Default.(bool); !ok {
			return packageValidationError("parameters",
				fmt.Sprintf("parameter %q (type boolean) has default of type %T; expected true or false", p.Name, p.Default))
		}
	case "string":
		switch p.Default.(type) {
		case map[string]any, []any:
			return packageValidationError("parameters",
				fmt.Sprintf("parameter %q (type string) has default of type %T; expected a scalar string value", p.Name, p.Default))
		case map[any]any, time.Time:
			return packageValidationError("parameters",
				fmt.Sprintf("parameter %q (type string) has default of type %T; expected a string: write the value in quotes", p.Name, p.Default))
		}
	}
	return nil
}

// oamValidationError creates a ValidationError with a custom message.
func oamValidationError(field, message string) *errors.ValidationError {
	return &errors.ValidationError{
		Field:     field,
		Component: "application",
		Message:   message,
	}
}

// typeValidationError reports a type reference that did not resolve, keeping the
// resolver's error as the Cause so errors.Is(err, ErrTypeReferenceUnknown) holds.
func typeValidationError(cause error) *errors.ValidationError {
	ve := oamValidationError("type", cause.Error())
	ve.Cause = cause
	return ve
}

func profileValidationError(field, message string) *errors.ValidationError {
	return &errors.ValidationError{
		Field:     field,
		Component: "clusterprofile",
		Message:   message,
	}
}

func packageValidationError(field, message string) *errors.ValidationError {
	return &errors.ValidationError{
		Field:     field,
		Component: "package",
		Message:   message,
	}
}

func supportedComponentTypes() []string {
	types := make([]string, 0, len(validComponentTypes))
	for t := range validComponentTypes {
		types = append(types, t)
	}
	slices.Sort(types)
	return types
}

func supportedPolicyTypes() []string {
	types := make([]string, 0, len(validPolicyTypes))
	for t := range validPolicyTypes {
		types = append(types, t)
	}
	slices.Sort(types)
	return types
}

func supportedTraitTypes() []string {
	types := make([]string, 0, len(validTraitTypes))
	for t := range validTraitTypes {
		types = append(types, t)
	}
	slices.Sort(types)
	return types
}
