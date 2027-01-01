package components

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/go-kure/kure/pkg/manifest"
	"github.com/go-kure/kure/pkg/stack"
	"github.com/go-kure/kure/pkg/stack/helm"
	"github.com/go-kure/kure/pkg/stack/layout"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// helmTemplateType is the helmtemplate component type. It prefixes the errors
// the handler and config raise themselves — property decoding and validation,
// and a failed chart render — but not a failure to parse the rendered output,
// which the render code returns unprefixed (chartRender.render).
const helmTemplateType = "helmtemplate"

// helmTemplateValuesKey is the Helm values tree, which the strict decode splits
// off and which reaches the render exactly as authored (see
// helmTemplateObject). helmSecretValuesKey, the sensitive part of the tree, is
// split off the same way, so its content never reaches a decode error.
const helmTemplateValuesKey = "values"

// HelmTemplateHandler handles the kind-named `helmtemplate` component: a Helm
// chart rendered client-side at build time into raw manifests, returned in Helm
// hook order and, for a layout-walking consumer, partitioned into one child
// layout per hook group. It is directly authorable and is also what the helm
// rule lowers to under `delivery: template`; the render and partition code is
// in helmtemplate_render.go. It emits no source CR and no HelmRelease.
type HelmTemplateHandler struct{}

// CanHandle returns true for the helmtemplate component type.
func (h *HelmTemplateHandler) CanHandle(componentType string) bool {
	return componentType == helmTemplateType
}

// PropertySchema declares exactly the keys helmTemplateProperties decodes plus
// values, secretValues and scopeOverrides, so authored-property validation and
// the handler's strict decode admit the same set: source (url, kind), chart,
// version, releaseName, values, secretValues and scopeOverrides. A test ties
// this schema to the struct.
func (h *HelmTemplateHandler) PropertySchema() map[string]oam.PropertySchema {
	return oam.DeclareDerived(oam.DeclareBounds(map[string]oam.PropertySchema{
		"source": {
			Type:        oam.PropertyTypeObject,
			Required:    true,
			Description: "Where the chart is fetched from at build time. Only an inline URL: this component neither creates nor references a source CR.",
			Properties: map[string]oam.PropertySchema{
				"url":  {Type: oam.PropertyTypeString, Required: true, Description: "Chart location: an http:// or https:// Helm repository URL, or an oci:// URL that names the chart itself."},
				"kind": {Type: oam.PropertyTypeString, Enum: []any{"HelmRepository", "OCIRepository"}, Description: "Source kind. Inferred from the URL scheme when unset (oci:// is OCIRepository, anything else HelmRepository); when set, it must agree with the scheme."},
			},
		},
		"chart":       {Type: oam.PropertyTypeString, Description: "Chart name within a HelmRepository source, where it is required. Not used for an OCIRepository source, whose URL already names the chart."},
		"version":     {Type: oam.PropertyTypeString, Description: "Chart version to render. Required for an OCIRepository source."},
		"releaseName": {Type: oam.PropertyTypeString, Description: "The render's .Release.Name: a DNS-1123 subdomain of at most 53 characters, as a Helm release name is. Defaults to the release name Flux gives a HelmRelease named after the component: the component name, a name over 53 characters shortened as Flux shortens it (its first 40 characters, '-', and 12 hex digits of its SHA-256)."},
		"values":      {Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "Helm values tree passed to the client-side render. Must be representable as JSON."},
		helmSecretValuesKey: {
			Type: oam.PropertyTypeObject, AdditionalProperties: true,
			Description: "Sensitive part of the Helm values tree, merged over values for the client-side render and written nowhere else by this component; whatever the chart renders from it is in the output in clear form. A path set in both values and secretValues is refused, and so is a key named global below the top level. Must be representable as JSON. An environment policy may forbid it.",
		},
		scopeOverridesKey:                   scopeOverridesSchema("Explicit scope entries for kinds the chart renders, taking precedence over kure's own guess (not over a kind the Kubernetes API itself scopes; contradicting a CRD the chart renders is an error). A rendered object of a kind stated Namespaced that carries no namespace gets the application namespace; one of a kind stated Cluster is left as rendered."),
		oam.HookGroupNamePrefixProperty:     {Type: oam.PropertyTypeString, Description: hookGroupNamePrefixDescription},
		oam.LayoutKustomizationNameProperty: {Type: oam.PropertyTypeString, Description: layoutKustomizationNameDescription},
		chartEndpointsKey:                   chartEndpointsSchema(),
	}, helmTemplateBounds()), map[string]string{
		oam.HookGroupNamePrefixProperty:     hookGroupNamePrefixDerived,
		oam.LayoutKustomizationNameProperty: layoutKustomizationDerived,
	}, map[string]string{
		"releaseName": releaseNameDerived,
		"source.kind": sourceKindDerived,
	})
}

// The derived marks the helm component types share.
const (
	releaseNameDerived         = "The component name, shortened as Flux shortens a release name over 53 characters."
	sourceKindDerived          = "OCIRepository for an oci:// url, else HelmRepository."
	hookGroupNamePrefixDerived = "<application>-<component> before each hook-group suffix, for the layouts of a chart with several hook groups, shortened past 253 characters. A layout is a directory, or one <name>.yaml file under single-file output of a tree with no Flux integration and no per-layout placement. Flux integration takes such a chart only under per-layout placement; where neither the property nor the naming hook sets a prefix, its Kustomization is <unit>-<layout name>, shortened past 63 characters."
	layoutKustomizationDerived = "<bundle>-<component>, under per-layout placement; the base library shortens a longer one."
)

// hookGroupNamePrefixDescription describes hookGroupNamePrefix for the
// helmtemplate component, and for a helm component under delivery: template.
const hookGroupNamePrefixDescription = "Prefix of the names of the component's hook-group layouts, in place of <application>-<component>: each layout, its directory and the Flux Kustomization generated for it under per-layout placement, is named <prefix>-<NN>-<phase>. Where neither it nor the consumer's Naming hook sets a prefix, only the layout and its directory take the default prefix, and the Kustomization takes kure's default name, <unit>-<layout name>, shortened past 63 characters. A DNS-1123 subdomain, used as written and never shortened: a layout name over 63 characters built from it is refused. It must differ from the prefix of every other component of the document."

// layoutKustomizationNameDescription describes layoutKustomizationName for the
// helmtemplate component, and for a helm component under delivery: template.
const layoutKustomizationNameDescription = "Name of the Flux Kustomization generated under per-layout placement for the component's own layout, in place of <bundle>-<component>, which the base library shortens when longer. It names neither the layout nor its directory, and needs per-layout placement: under any other the layout gets no Kustomization of its own and the base library refuses the name. A DNS-1123 subdomain of at most 63 characters, used as written and never shortened. It must differ from that of every other component of the document."

// helmTemplateProperties is the property surface the strict decode checks,
// values, secretValues and scopeOverrides excepted, which are split off before
// it (see ToApplicationConfig). Any key it does not declare, at any depth, is refused — in
// particular targetNamespace (this terminal renders into the application
// namespace), every property only a Flux-reconciled release reads (interval,
// driftDetection, install, upgrade, valuesFrom, valuesMode), the helm rule's
// delivery switch, and a source reference (source.name, source.namespace).
type helmTemplateProperties struct {
	Source      *helmTemplateSource `json:"source"`
	Chart       string              `json:"chart"`
	Version     string              `json:"version"`
	ReleaseName string              `json:"releaseName"`
	// The authored prefix of the hook-group layout names; nil when absent or
	// null. A present empty string is an authored prefix, and refused.
	HookGroupNamePrefix *string `json:"hookGroupNamePrefix"`
	// The authored name of the Flux Kustomization of the component's own
	// layout; nil when absent or null. A present empty string is an authored
	// name, and refused.
	LayoutKustomizationName *string `json:"layoutKustomizationName"`
}

// helmTemplateSource is the inline chart source: a URL, and optionally the
// kind it must agree with.
type helmTemplateSource struct {
	URL  string `json:"url"`
	Kind string `json:"kind"`
}

// ToApplicationConfig decodes the component's properties strictly, with
// scopeOverrides, values and secretValues split off first, and checks the
// inline source: source.url required, the kind inferred from or checked against
// the URL scheme, chart required for a HelmRepository, version required for an
// OCIRepository, values and secretValues each an object that encodes as JSON,
// with no path set in both and no key named global below the top level of
// secretValues, and the release name, authored or defaulted from
// the component name as Flux defaults a HelmRelease's, a valid Helm release
// name (templateReleaseName). scopeOverrides is read as the manifests component
// reads its own (parseScopeOverrides), with the same refusals of a malformed
// entry.
func (h *HelmTemplateHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	// `endpoints` is launcher's declaration of the pods the chart renders, not a render
	// input: split off before the strict decode, like scopeOverrides, and checked last so
	// a component the render refuses is refused in its own words first.
	properties, _, _ := splitChartEndpoints(component.Properties)
	overrides, rest, err := parseScopeOverrides(properties)
	if err != nil {
		return nil, errors.Errorf("%s: %w", helmTemplateType, err)
	}
	props, owned, err := builtin.DecodeStrictJSON[helmTemplateProperties](rest, helmTemplateValuesKey, helmSecretValuesKey)
	if err != nil {
		return nil, errors.Errorf("%s: properties do not decode: %w", helmTemplateType, err)
	}
	values, err := helmTemplateObject(owned, helmTemplateValuesKey)
	if err != nil {
		return nil, err
	}
	secretValues, err := helmTemplateObject(owned, helmSecretValuesKey)
	if err != nil {
		return nil, err
	}
	if props.Source == nil {
		return nil, errors.Errorf("%s: source is required", helmTemplateType)
	}
	cfg := &HelmTemplateConfig{
		Name:         component.Name,
		Namespace:    namespace,
		SourceURL:    props.Source.URL,
		SourceKind:   props.Source.Kind,
		Chart:        props.Chart,
		Version:      props.Version,
		ReleaseName:  props.ReleaseName,
		Values:       values,
		SecretValues: secretValues,
		renderChart:  helm.RenderChart,

		ScopeOverrides: overrides,
	}
	src, err := cfg.source()
	if err != nil {
		return nil, err
	}
	// Record the resolved kind and release name.
	cfg.SourceKind = src.Kind
	cfg.ReleaseName = src.ReleaseName
	// As authored: the transform checks it when it resolves the prefix
	// (oam.HookGroupNamePrefixSetter), and every name built from it once the
	// policy step has rendered the chart (CheckHookGroupNames). AugmentLayout
	// checks them again.
	if props.HookGroupNamePrefix != nil {
		cfg.HookGroupNamePrefix, cfg.prefixAuthored = *props.HookGroupNamePrefix, true
	}
	// As authored: the transform checks it where it resolves the name
	// (oam.LayoutKustomizationNameSetter).
	if props.LayoutKustomizationName != nil {
		cfg.LayoutKustomizationName, cfg.layoutNameAuthored = *props.LayoutKustomizationName, true
	}
	if _, err := declaredChartEndpoints(component.Properties); err != nil {
		return nil, errors.Errorf("%s: %w", helmTemplateType, err)
	}
	return cfg, nil
}

// Endpoints implements oam.EndpointProvider: the pods the author declared under
// `endpoints` (go-kure/launcher#1132), none when it is absent. The component's own parse
// runs first, so one it refuses has no endpoint and is refused in the parse's words, as is
// a malformed declaration.
func (h *HelmTemplateHandler) Endpoints(component *oam.Component) ([]netpol.Endpoint, error) {
	if _, err := h.ToApplicationConfig(component, ""); err != nil {
		return nil, err
	}
	return declaredChartEndpoints(component.Properties)
}

// helmTemplateObject reads key, values or secretValues, from the keys split off
// before the strict decode. Absent, or null (typed or not), means none; anything
// else must be an object, and a refusal names the value's type, never the
// value. The map is kept exactly as authored, with the YAML-decoded value
// types, rather than taken from the strict decoder, whose json.Number numbers a chart template would compare and
// print differently. The owned split matches keys case-insensitively, so two
// spellings of the key are refused rather than one silently winning.
func helmTemplateObject(owned map[string]any, key string) (map[string]any, error) {
	var found []any
	for k, v := range owned {
		if strings.EqualFold(k, key) {
			found = append(found, v)
		}
	}
	switch {
	case len(found) == 0:
		return nil, nil
	case len(found) > 1:
		return nil, errors.Errorf("%s: %s is given more than once", helmTemplateType, key)
	case oam.IsNullValue(found[0]):
		return nil, nil
	}
	m, ok := found[0].(map[string]any)
	if !ok {
		return nil, errors.Errorf("%s: %s: must be an object, got %T", helmTemplateType, key, found[0])
	}
	return m, nil
}

// HelmTemplateConfig implements stack.ApplicationConfig for helmtemplate
// components. Generate renders the chart and returns every manifest flat, in
// Helm hook execution order; AugmentLayout repartitions the same render into
// one child layout per hook group.
type HelmTemplateConfig struct {
	// Name is the component name.
	Name string
	// Application is the name of the OAM application the component belongs to.
	// The transform sets it (SetApplicationName); it leads the default name of
	// every hook-group child layout (hookGroupChildName). Empty on a config built
	// directly, whose default child names then begin with the layout's own name.
	Application string
	// HookGroupNamePrefix is the prefix of the hook-group child layout names in
	// place of the default "<Application>-<layout name>": the author's
	// hookGroupNamePrefix, the answer of the consumer's Naming hook for role
	// "hook-group" (SetHookGroupNamePrefix), or what the builder of a direct
	// config set. Each child is then named "<prefix>-<NN>-<phase>", directory and
	// Flux Kustomization alike. It is never shortened: AugmentLayout refuses a
	// child name built from it that is no DNS-1123 subdomain of at most 63
	// characters, and the transform refuses it before that
	// (CheckHookGroupNames). Empty means the default, which names only the
	// child layout: the base library names its Kustomization "<unit>-<child>"
	// and shortens that name by its own rule.
	HookGroupNamePrefix string
	// LayoutKustomizationName is the name of the Flux Kustomization the base
	// library generates under per-layout placement for the component's own
	// layout, which AugmentLayout sets on that layout
	// (ManifestLayout.KustomizationName) unless the layout already carries one:
	// the author's layoutKustomizationName, the answer of the consumer's Naming
	// hook for role "layout" (SetLayoutKustomizationName), or what the builder
	// of a direct config set. Empty leaves the base library's default,
	// "<unit>-<layout name>", which it shortens by its own rule. It names
	// neither the layout nor its directory.
	LayoutKustomizationName string
	// Namespace is the application namespace: the render's .Release.Namespace,
	// and the namespace given to a namespaced rendered object that carries none
	// (stampRenderedNamespaces). Empty leaves .Release.Namespace at kure's
	// default, "default", and stamps nothing.
	Namespace string
	// ReleaseName is the render's .Release.Name, a valid Helm release name.
	// ToApplicationConfig records the name it resolved; empty on a config built
	// directly means the default derived from Name, as Flux derives a
	// HelmRelease's release name (templateReleaseName). With Name empty too,
	// the config is refused.
	ReleaseName string

	// SourceURL is where the chart is fetched from: an http(s):// Helm
	// repository URL, or an oci:// URL naming the chart.
	SourceURL string
	// SourceKind is "HelmRepository" or "OCIRepository". ToApplicationConfig
	// records the kind it resolved; empty on a config built directly means
	// inferred from SourceURL's scheme.
	SourceKind string
	// Chart is the chart name within a HelmRepository source; unused for an
	// OCIRepository source.
	Chart string
	// Version is the chart version; required for an OCIRepository source.
	Version string
	// Values is the Helm values tree handed to the render as-is. It must be
	// representable as JSON.
	Values map[string]any
	// SecretValues is the sensitive part of the values tree
	// (go-kure/launcher#786), merged over Values for the render and kept out of
	// every error this config returns. It must be representable as JSON, share
	// no path with Values and carry no key named global below its top level
	// (refuseNestedGlobal). The two trees are compared and merged with their Go
	// types, as the render takes them: an object is a map[string]any, and a
	// map of another type at a key both set is a shared path
	// (refuseSharedValuePath). A policy that forbids explicit secrets refuses a
	// config that sets it (ApplyPolicy).
	SecretValues map[string]any
	// ScopeOverrides states the scope of a kind the chart renders, by
	// apiVersion and kind: manifest.ScopeNamespaced or manifest.ScopeCluster,
	// any other value is refused. The namespace stamp reads it
	// (stampRenderedNamespaces): it outranks kure's own table, not a kind the
	// Kubernetes API scopes, and must agree with a CustomResourceDefinition the
	// chart renders for the kind.
	ScopeOverrides map[schema.GroupVersionKind]manifest.ScopeResult
	// HookPhases, when not nil, names the Helm hook events whose objects the
	// render keeps (go-kure/launcher#2231), for a caller that knows which hooks
	// its delivery runs. Set it before the first call that renders the chart
	// (ApplyPolicy, Generate, RenderedObjects, AugmentLayout): the chart is
	// rendered once, with the list as it is then.
	//
	// Nil renders as without the field: install and upgrade hooks are kept and
	// test, delete and rollback hooks dropped. Set, an object without a
	// helm.sh/hook annotation is kept, and a hook only when an event it names is
	// listed, any of the nine; an empty list keeps no hook. A hook naming an
	// empty or unknown event is left out, as Helm skips it. Entries and
	// annotation are read as Helm reads an event (case, space, "test-success"),
	// and an entry that is no event is refused.
	//
	// What is left out is gone before the first check: no policy or object check
	// reads it, and no CustomResourceDefinition in it gives a scope. The decode
	// comes first, so a chart it refuses (an undeclared field, a hook on a list)
	// is still refused.
	//
	// Only the listed events a hook names decide its group. Generate returns a
	// kept test, delete or rollback hook with the rest, so whoever applies that
	// output runs it. AugmentLayout refuses a render that keeps a group of one.
	//
	// No component property sets this field.
	HookPhases []string
	// KubeVersion is the Kubernetes release the chart is rendered for, as "1.35"
	// or "1.35.2" (go-kure/launcher#2318): what the chart reads as
	// .Capabilities.KubeVersion, and what its kubeVersion constraint is held to.
	// Empty renders for the release Helm assumes. The transform sets it through
	// SetKubernetesVersion, from its TransformContext.TargetVersion; set it before
	// the first call that renders the chart. No component property sets this field.
	KubeVersion string

	// prefixAuthored says the author wrote hookGroupNamePrefix, also where what
	// the author wrote is the empty string, which the transform refuses.
	prefixAuthored bool
	// layoutNameAuthored says the author wrote layoutKustomizationName, also
	// where what the author wrote is the empty string, which the transform
	// refuses.
	layoutNameAuthored bool

	// internalHosts is the policy's InternalSourcePolicy list, set by ApplyPolicy
	// and carried by every chartSource this config builds, the re-renders that
	// report a refusal included: the hosts the render may reach although they
	// resolve to a non-public address. Empty means none.
	internalHosts []string

	// cancellation is the context the config was given (oam.CancellationBound),
	// carried by every chartSource as internalHosts is; nil for none.
	cancellation context.Context

	// renderChart renders the chart. ToApplicationConfig sets helm.RenderChart,
	// which a nil value also means; tests inject a stub.
	renderChart renderChartFunc

	// chartRender caches the render and its hook groups, shared by Generate
	// and AugmentLayout.
	chartRender
}

// source checks c and returns what the render fetches. ToApplicationConfig
// runs it on the parsed document; ensureRendered runs it again because this
// type and its fields are exported, so a config built directly never went
// through the handler.
func (c *HelmTemplateConfig) source() (chartSource, error) {
	if c.SourceURL == "" {
		return chartSource{}, errors.Errorf("%s: source.url is required", helmTemplateType)
	}
	kind, err := inlineChartSourceKind(helmTemplateType, c.SourceURL, c.SourceKind, c.Chart)
	if err != nil {
		return chartSource{}, err
	}
	if kind == "OCIRepository" && c.Version == "" {
		return chartSource{}, errors.Errorf("%s: an OCIRepository source requires version to be set", helmTemplateType)
	}
	if _, err := json.Marshal(c.Values); err != nil {
		return chartSource{}, errors.Errorf("%s: values is not representable as JSON: %w", helmTemplateType, err)
	}
	if len(c.SecretValues) > 0 {
		// No message carries a value: the encoding error is not wrapped.
		if err := refuseNestedGlobal(helmTemplateType, c.SecretValues); err != nil {
			return chartSource{}, err
		}
		if err := refuseSharedValuePath(helmTemplateType, c.Values, c.SecretValues); err != nil {
			return chartSource{}, err
		}
	}
	releaseName, err := templateReleaseName(helmTemplateType, c.ReleaseName, c.Name)
	if err != nil {
		return chartSource{}, err
	}
	for gvk, scope := range c.ScopeOverrides {
		if scope != manifest.ScopeNamespaced && scope != manifest.ScopeCluster {
			return chartSource{}, errors.Errorf("%s: the scope override for %s %s is neither Namespaced nor Cluster", helmTemplateType, gvk.GroupVersion().String(), gvk.Kind)
		}
	}
	hookEvents, err := keptHookEvents(c.HookPhases)
	if err != nil {
		return chartSource{}, err
	}
	return chartSource{URL: c.SourceURL, Kind: kind, Chart: c.Chart, Version: c.Version, Values: c.Values, SecretValues: c.SecretValues, Namespace: c.Namespace, ReleaseName: releaseName, ScopeOverrides: c.ScopeOverrides, HookEvents: hookEvents, InternalHosts: c.internalHosts, Cancellation: c.cancellation, KubeVersion: c.KubeVersion}, nil
}

// SetCancellation implements oam.CancellationBound: the chart is rendered under
// ctx.
func (c *HelmTemplateConfig) SetCancellation(ctx context.Context) { c.cancellation = ctx }

// SetKubernetesVersion implements oam.KubernetesVersionSetter.
func (c *HelmTemplateConfig) SetKubernetesVersion(version string) { c.KubeVersion = version }

// ensureRendered checks c and renders its chart, once: Generate and
// AugmentLayout share the render (chartRender.render).
func (c *HelmTemplateConfig) ensureRendered() error {
	src, err := c.source()
	if err != nil {
		return err
	}
	return c.render(c.renderChart, helmTemplateType, c.Name, src)
}

// Generate renders the chart and returns every manifest it emits flat, in
// Helm hook execution order (chartRender.objects). Objects in a phase kure
// has no GitOps equivalent for (pre-delete, post-delete, pre-rollback,
// post-rollback, test) are dropped. With HookPhases set, the hooks kept are
// those of the listed events instead.
func (c *HelmTemplateConfig) Generate(_ *stack.Application) ([]*client.Object, error) {
	if err := c.ensureRendered(); err != nil {
		return nil, err
	}
	return c.objects(), nil
}

// RenderedObjects implements oam.ObjectRenderer with copies of the objects
// Generate emits, those of every hook phase it keeps included. It does not call
// chartRender.objects, which records its own copies as the ones AugmentLayout
// partitions.
func (c *HelmTemplateConfig) RenderedObjects() (oam.RenderedObjects, bool, error) {
	if err := c.ensureRendered(); err != nil {
		return oam.RenderedObjects{}, false, err
	}
	var objects []*client.Object
	for _, g := range c.hookGroups {
		for _, obj := range g.Resources {
			o, _ := obj.DeepCopyObject().(client.Object)
			objects = append(objects, &o)
		}
	}
	return oam.RenderedObjects{Objects: objects, Sensitive: len(c.SecretValues) > 0}, true, nil
}

// RenderWithoutSensitiveValues implements oam.SensitiveRenderer: with
// SecretValues set, the objects of the chart rendered without them, in Generate's
// order, and none when it does not render that way. It renders on each call and
// caches nothing, so it costs a fetch; the transform calls it only to report a
// refusal.
func (c *HelmTemplateConfig) RenderWithoutSensitiveValues() ([]client.Object, bool) {
	if len(c.SecretValues) == 0 {
		return nil, false
	}
	groups, err := c.groupsWithoutSecretValues()
	if err != nil {
		return nil, true
	}
	var objects []client.Object
	for _, g := range groups {
		objects = append(objects, g.Resources...)
	}
	return objects, true
}

// groupsWithoutSecretValues is renderWithoutSecretValues for c.
func (c *HelmTemplateConfig) groupsWithoutSecretValues() ([]helm.HookGroup, error) {
	src, err := c.source()
	if err != nil {
		return nil, err
	}
	return renderWithoutSecretValues(c.renderChart, helmTemplateType, c.Name, src)
}

// reportableHookGroupName returns refusal, hookGroupNaming.check's refusal of a
// hook-group name, as it may be reported. The name ends in a slug of the hook
// phase the chart wrote (hookGroupDir), so with SecretValues set the refusal is
// returned as it came only when the hook groups of the render without them are
// refused in the same words. A withheld over-long refusal stays an
// *oam.HookGroupNameError (go-kure/launcher#1784). A nil refusal stays nil.
func (c *HelmTemplateConfig) reportableHookGroupName(refusal error) error {
	if refusal == nil || len(c.SecretValues) == 0 {
		return refusal
	}
	if plain, err := c.groupsWithoutSecretValues(); err == nil {
		without := chartRender{hookGroups: plain}
		if same := c.hookGroupNaming().check(without.childSuffixes()); same != nil && same.Error() == refusal.Error() {
			return refusal
		}
	}
	withheld := fmt.Sprintf("%s: component %q: a hook-group name of the chart rendered with %s is refused, and not the same way without them; the name and the cause are withheld because they can repeat a sensitive value", helmTemplateType, c.Name, helmSecretValuesKey)
	var tooLong *oam.HookGroupNameError
	if errors.As(refusal, &tooLong) {
		return tooLong.Withheld(withheld)
	}
	return errors.New(withheld)
}

// SetApplicationName implements oam.ApplicationNameSetter: the transform hands
// over the name of the application the component belongs to, which the
// hook-group child layout names then begin with.
func (c *HelmTemplateConfig) SetApplicationName(name string) { c.Application = name }

// AuthoredHookGroupNamePrefix implements oam.HookGroupNamePrefixSetter: the
// prefix the author wrote in hookGroupNamePrefix. A config built directly with
// HookGroupNamePrefix set answers as if its builder were the author, so a
// transform it is handed to checks and claims that prefix and asks no hook.
func (c *HelmTemplateConfig) AuthoredHookGroupNamePrefix() (string, bool) {
	return c.HookGroupNamePrefix, c.prefixAuthored || c.HookGroupNamePrefix != ""
}

// SetHookGroupNamePrefix implements oam.HookGroupNamePrefixSetter: the
// transform hands over the prefix it resolved when that is not the default.
func (c *HelmTemplateConfig) SetHookGroupNamePrefix(prefix string) { c.HookGroupNamePrefix = prefix }

// AuthoredLayoutKustomizationName implements oam.LayoutKustomizationNameSetter:
// the name the author wrote in layoutKustomizationName. A config built
// directly with LayoutKustomizationName set answers as if its builder were the
// author, so a transform it is handed to checks and claims that name and asks
// no hook.
func (c *HelmTemplateConfig) AuthoredLayoutKustomizationName() (string, bool) {
	return c.LayoutKustomizationName, c.layoutNameAuthored || c.LayoutKustomizationName != ""
}

// SetLayoutKustomizationName implements oam.LayoutKustomizationNameSetter:
// the transform hands over the name it resolved when that is not the base
// library's own default.
func (c *HelmTemplateConfig) SetLayoutKustomizationName(name string) {
	c.LayoutKustomizationName = name
}

// AugmentLayout repartitions the render Generate returned flat into one child
// layout per Helm hook group, chained in execution order
// (chartRender.partition) and named after c.HookGroupNamePrefix, or by default
// after c.Application and ml. A chart with at most one hook group is not
// partitioned. A child name built from c.HookGroupNamePrefix that cannot be a
// Flux Kustomization's is refused, and ml is then left as it was: one over 63
// characters with an *oam.HookGroupNameError. A transform returns that refusal
// before any layout is built (CheckHookGroupNames), so this one is met by a
// config built directly, or one whose prefix was set after its transform.
//
// With more than one hook group, a layout whose Resources hold an object the
// chart did not render is refused before it is partitioned, and ml is left as
// it was (chartRender.onlyEmitted, go-kure/launcher#1852): the partition
// would drop that object. A consumer that adds an object of its own takes it
// out of ml.Resources before AugmentLayout and places it after. The refusal is
// returned as it is, never as a hook-group-name refusal; with SecretValues set
// it withholds the object's kind, namespace and name.
//
// Whatever the number of hook groups, c.LayoutKustomizationName, when set,
// becomes ml's KustomizationName, unless ml already carries one.
//
// A render that keeps a group of an event with no place in a GitOps lifecycle,
// which only c.HookPhases can ask for, is refused and ml left as it was, also
// when that group is the only one: applying the layout would run that hook.
// The refusal does not name the event, which a chart can write from a value.
func (c *HelmTemplateConfig) AugmentLayout(ml *layout.ManifestLayout) error {
	if err := c.ensureRendered(); err != nil {
		return err
	}
	for _, g := range c.hookGroups {
		if excludedHookPhases[g.Phase] {
			// The event is not named: the chart can write its hook annotation
			// from a sensitive value.
			return errors.Errorf("%s %q: the render keeps a test, delete or rollback hook, which has no place in a GitOps lifecycle: applying the layout would run it; leave those events out of HookPhases to build a layout", helmTemplateType, c.Name)
		}
	}
	if err := c.onlyEmitted(helmTemplateType, c.Name, len(c.SecretValues) > 0, ml); err != nil {
		return err
	}
	// partition refuses a child name and nothing else.
	if err := c.partition(c.hookGroupNaming(), ml); err != nil {
		return c.reportableHookGroupName(err)
	}
	if c.LayoutKustomizationName != "" && ml.KustomizationName == "" {
		ml.KustomizationName = c.LayoutKustomizationName
	}
	return nil
}

// hookGroupNaming is what c names its hook-group child layouts by.
func (c *HelmTemplateConfig) hookGroupNaming() hookGroupNaming {
	return hookGroupNaming{component: c.Name, application: c.Application, prefix: c.HookGroupNamePrefix}
}

// CheckHookGroupNames implements oam.HookGroupNameChecker: the refusal
// AugmentLayout would return for a child name built from
// c.HookGroupNamePrefix, once the chart is rendered. It renders nothing, and
// returns nil while nothing is rendered. The transform calls it after
// ApplyPolicy, which has rendered the chart: the transform's policy is never
// nil. A caller that applied a nil policy itself, which renders nothing, gets
// nil here and the refusal from AugmentLayout.
func (c *HelmTemplateConfig) CheckHookGroupNames() error {
	if !c.rendered {
		return nil
	}
	return c.reportableHookGroupName(c.hookGroupNaming().check(c.childSuffixes()))
}

// GenerateCoversAugmentLayout implements oam.LayoutAugmentationCoverage and is
// always true: AugmentLayout only repartitions Generate's own flat union into
// hook-ordered children and adds no resource, so a consumer that never walks a
// layout.ManifestLayout (pkg/cmd/kurel's build guard) loses nothing by
// skipping it.
func (c *HelmTemplateConfig) GenerateCoversAugmentLayout() bool { return true }

var (
	_ layout.LayoutAugmenter         = (*HelmTemplateConfig)(nil)
	_ oam.LayoutAugmentationCoverage = (*HelmTemplateConfig)(nil)
	_ oam.ApplicationNameSetter      = (*HelmTemplateConfig)(nil)
	_ oam.HookGroupNamePrefixSetter  = (*HelmTemplateConfig)(nil)
	_ oam.HookGroupNameChecker       = (*HelmTemplateConfig)(nil)
	_ oam.SensitiveRenderer          = (*HelmTemplateConfig)(nil)

	_ oam.LayoutKustomizationNameSetter = (*HelmTemplateConfig)(nil)
)
