package components

import (
	sourcev1 "github.com/fluxcd/source-controller/api/v1"
	"github.com/go-kure/kure/pkg/kubernetes/fluxcd"
	"github.com/go-kure/kure/pkg/stack"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin"
	"github.com/go-kure/launcher/pkg/oam/internal/fluxduration"
)

// OCIRepositoryHandler handles the kind-named `ocirepository` component: a 1:1
// projection of Flux's OCIRepositorySpec. It emits one OCIRepository named after
// the component, and no Kustomization (that is what the `oci` component adds).
// See fluxsource.go for what the source components share.
type OCIRepositoryHandler struct{}

// ociRepositoryDurations are OCIRepositorySpec's duration fields. timeout takes no h unit.
var ociRepositoryDurations = []fluxDurationField[sourcev1.OCIRepositorySpec]{
	{path: []string{"interval"}, form: fluxduration.Interval, get: func(s *sourcev1.OCIRepositorySpec) *metav1.Duration { return s.Interval }},
	{path: []string{"timeout"}, form: fluxduration.SourceTimeout, get: func(s *sourcev1.OCIRepositorySpec) *metav1.Duration { return s.Timeout }},
}

// CanHandle returns true for the ocirepository component type.
func (h *OCIRepositoryHandler) CanHandle(componentType string) bool {
	return componentType == "ocirepository"
}

// PropertySchema declares every top-level key of sourcev1.OCIRepositorySpec. A
// test ties this key set to the struct.
func (h *OCIRepositoryHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("ocirepository", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *OCIRepositoryHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("ocirepository", h.declaredSchema())
}

// declaredSchema is what the kind declares itself, without the depth of its
// API type: the oci type publishes parts of it.
func (h *OCIRepositoryHandler) declaredSchema() map[string]oam.PropertySchema {
	return oam.DeclareBounds(withNestedEnums("ocirepository", map[string]oam.PropertySchema{
		"url":                fluxSourceRequiredString("OCIRepository spec.url: an oci:// artifact repository URL. When the policy's allowed registries are non-empty, it must be oci://<registry>/<repository> with a registry that is localhost or contains . or : (Flux reads any other first segment as a Docker Hub namespace), and that registry must be in the list. A user or password in it is refused: put the credential in a Secret named by secretRef."),
		"ref":                fluxSourceObject("OCIRepository spec.ref: the tag, semver range or digest to pull (Flux defaults to the latest tag)."),
		"layerSelector":      fluxSourceObject("OCIRepository spec.layerSelector: which artifact layer to extract or copy."),
		"provider":           withEnum(fluxSourceString("OCIRepository spec.provider for authentication: generic, aws, azure or gcp."), orEmpty(ociProviders)...),
		"secretRef":          fluxSourceObject("OCIRepository spec.secretRef: the registry login Secret, in the namespace the OCIRepository lands in."),
		"verify":             fluxSourceObject("OCIRepository spec.verify: signature verification of the artifact."),
		"serviceAccountName": fluxSourceString("OCIRepository spec.serviceAccountName whose image pull secrets authenticate the pull."),
		"certSecretRef":      fluxSourceObject("OCIRepository spec.certSecretRef: the Secret holding a client certificate and/or CA certificate."),
		"proxySecretRef":     fluxSourceObject("OCIRepository spec.proxySecretRef: the Secret holding the proxy configuration."),
		"interval":           fluxSourceString("OCIRepository spec.interval as a Flux duration: unsigned, units ms, s, m, h, e.g. 10m or 1h30m; 0s or at least 1ms. Defaults to 60m when unset or zero."),
		"timeout":            fluxSourceString("OCIRepository spec.timeout for remote operations, as a Flux duration: unsigned, units ms, s, m (no h), e.g. 30s or 5m; 0s or at least 1ms. An hour or more is emitted in minutes, 90m as 90m0s."),
		"ignore":             fluxSourceString("OCIRepository spec.ignore: exclusion patterns in .sourceignore format."),
		"insecure":           fluxSourceBool("OCIRepository spec.insecure: allow a non-TLS registry."),
		"suspend":            fluxSourceBool("OCIRepository spec.suspend: stop reconciling the source."),
	}), registryBounds("url"))
}

// ToApplicationConfig decodes the component's properties strictly into a
// sourcev1.OCIRepositorySpec: any key OCIRepositorySpec does not declare, at any
// depth, and any wrongly typed value is an error. Checks: url is set and starts
// with oci://, and verify.provider is not an authored "".
func (h *OCIRepositoryHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	spec, _, err := builtin.DecodeStrictJSON[sourcev1.OCIRepositorySpec](component.Properties)
	if err != nil {
		return nil, errors.Errorf("ocirepository: properties do not decode as an OCIRepositorySpec: %w", err)
	}
	if err := checkAuthoredFluxDurations("ocirepository", component.Properties, ociRepositoryDurations); err != nil {
		return nil, err
	}
	if err := refuseEmptyFluxVerifyProvider(component.Properties, "verify"); err != nil {
		return nil, err
	}
	cfg := &OCIRepositoryConfig{Name: component.Name, ObjectName: componentObjectName(component), Metadata: component.ObjectMetadata(), Namespace: namespace, Spec: *spec}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := refuseUnauthoredProperties(component.Properties, ociRepositoryRequired); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ociRepositoryRequired is the required list of the ocirepository kind,
// generated as helmReleaseRequired is and read, as it is, after the kind's own
// checks.
var ociRepositoryRequired = generatedKindRequired("ocirepository")

// OCIRepositoryConfig implements stack.ApplicationConfig for ocirepository
// components.
type OCIRepositoryConfig struct {
	// Name is the component name, and the OCIRepository's name unless
	// ObjectName names it.
	Name string
	// ObjectName names the OCIRepository (oam.Component.ObjectName). Empty for
	// Name.
	ObjectName string
	// Metadata is the labels and annotations authored for the OCIRepository
	// (oam.Component.ObjectMetadata).
	Metadata oam.ObjectMetadata
	// Namespace is the application namespace. The OCIRepository lands here
	// unless a Flux namespace is set (SetFluxNamespace).
	Namespace string
	// Spec is the OCIRepository spec as authored. Generate copies it and
	// applies the interval default and the verify.provider default to the copy.
	Spec sourcev1.OCIRepositorySpec

	// fluxNS overrides the OCIRepository's namespace. Set by
	// postProcessFluxNamespace via TransformContext.FluxNamespace.
	fluxNS string
}

// validate holds the checks shared by the parse path and Generate, which
// repeats them for a config built directly by a library caller.
func (c *OCIRepositoryConfig) validate() error {
	if err := checkFluxDurations("ocirepository", &c.Spec, ociRepositoryDurations); err != nil {
		return err
	}
	if err := checkFluxSourceURL("ocirepository", "url", c.Spec.URL, "oci://"); err != nil {
		return err
	}
	return refuseOCIRepositoryUserinfo(&c.Spec)
}

// refuseOCIRepositoryUserinfo refuses a user or password in `url`.
func refuseOCIRepositoryUserinfo(spec *sourcev1.OCIRepositorySpec) error {
	return refuseHostedFieldUserinfo("ocirepository", "url", spec.URL, fluxSourceURLUserinfoRemedy("OCIRepository"))
}

// ApplyPolicy rejects a url whose registry host is not in the policy's allowed
// registries. Under a non-empty allowlist the url must name its registry
// explicitly and a repository after it (enforceFluxSourceOCIHost): Flux reads
// oci://ghcr.io, or oci://registry/app, as a Docker Hub repository.
func (c *OCIRepositoryConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	return enforceFluxSourceOCIHost("ocirepository", "url", c.Spec.URL, true, p)
}

// SetFluxNamespace moves the OCIRepository to ns. Satisfies
// pkg/oam.fluxNamespaceSettable.
func (c *OCIRepositoryConfig) SetFluxNamespace(ns string) { c.fluxNS = ns }

// Generate emits the OCIRepository.
func (c *OCIRepositoryConfig) Generate(_ *stack.Application) ([]*client.Object, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	repo := fluxcd.CreateOCIRepository(kindObjectName(c.ObjectName, c.Name), fluxSourceNamespace(c.Namespace, c.fluxNS))
	// A deep copy, so no render shares a pointer or slice with the config.
	repo.Spec = *c.Spec.DeepCopy()
	// The type leaves an unset interval nil; the API requires the field.
	if repo.Spec.Interval == nil {
		repo.Spec.Interval = &metav1.Duration{}
	}
	defaultFluxSourceInterval(repo.Spec.Interval)
	if repo.Spec.Verify != nil {
		fillFluxVerifyProvider(&repo.Spec.Verify.Provider)
	}
	return emitFluxSource("ocirepository", repo, repo.Spec.Timeout, c.Metadata)
}
