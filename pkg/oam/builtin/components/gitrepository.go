package components

import (
	"strings"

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

// GitRepositoryHandler handles the kind-named `gitrepository` component: a 1:1
// projection of Flux's GitRepositorySpec. It emits one GitRepository named after
// the component. See fluxsource.go for what the source components share.
type GitRepositoryHandler struct{}

// gitRepositoryDurations are GitRepositorySpec's duration fields. timeout takes no h unit.
var gitRepositoryDurations = []fluxDurationField[sourcev1.GitRepositorySpec]{
	{path: []string{"interval"}, form: fluxduration.Interval, get: func(s *sourcev1.GitRepositorySpec) *metav1.Duration { return &s.Interval }},
	{path: []string{"timeout"}, form: fluxduration.SourceTimeout, get: func(s *sourcev1.GitRepositorySpec) *metav1.Duration { return s.Timeout }},
}

// CanHandle returns true for the gitrepository component type.
func (h *GitRepositoryHandler) CanHandle(componentType string) bool {
	return componentType == "gitrepository"
}

// PropertySchema declares every top-level key of sourcev1.GitRepositorySpec. A
// test ties this key set to the struct.
func (h *GitRepositoryHandler) PropertySchema() map[string]oam.PropertySchema {
	return derivedSchema("gitrepository", h.schema)
}

// schema derives what PropertySchema publishes.
func (h *GitRepositoryHandler) schema() map[string]oam.PropertySchema {
	return withAPIDepth("gitrepository", oam.DeclareBounds(withNestedEnums("gitrepository", map[string]oam.PropertySchema{
		"url":                fluxSourceRequiredString("GitRepository spec.url: an http://, https:// or ssh:// URL. Its host (the user of an ssh:// URL dropped) must be in the policy's allowed registries when that list is non-empty. A user or password in an http(s):// URL, and a password in an ssh:// URL, is refused: put the credential in a Secret named by secretRef. The user of an ssh:// URL is the SSH login, which Flux reads from the URL alone, so it is kept."),
		"secretRef":          fluxSourceObject("GitRepository spec.secretRef: the Secret holding the credentials, in the namespace the GitRepository lands in."),
		"provider":           withEnum(fluxSourceString("GitRepository spec.provider for authentication: generic, aws, azure or github."), orEmpty(gitProviders)...),
		"serviceAccountName": fluxSourceString("GitRepository spec.serviceAccountName that authenticates the clone (azure and aws providers)."),
		"interval":           fluxSourceString("GitRepository spec.interval as a Flux duration: unsigned, units ms, s, m, h, e.g. 10m or 1h30m; 0s or at least 1ms. Defaults to 60m when unset or zero."),
		"timeout":            fluxSourceString("GitRepository spec.timeout for Git operations, as a Flux duration: unsigned, units ms, s, m (no h), e.g. 30s or 5m; 0s or at least 1ms. An hour or more is emitted in minutes, 90m as 90m0s."),
		"ref":                fluxSourceObject("GitRepository spec.ref: the branch, tag, semver range, reference name or commit to check out."),
		"verify":             fluxSourceObject("GitRepository spec.verify: commit signature verification."),
		"proxySecretRef":     fluxSourceObject("GitRepository spec.proxySecretRef: the Secret holding the proxy configuration."),
		"ignore":             fluxSourceString("GitRepository spec.ignore: exclusion patterns in .sourceignore format."),
		"suspend":            fluxSourceBool("GitRepository spec.suspend: stop reconciling the source."),
		"recurseSubmodules":  fluxSourceBool("GitRepository spec.recurseSubmodules: initialise submodules in the clone."),
		"include": {
			Type:        oam.PropertyTypeArray,
			Description: "GitRepository spec.include: other GitRepositories, in the same namespace, whose artifacts are copied into this one.",
			Items:       &oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Description: "One include (repository, fromPath, toPath)."},
		},
		"sparseCheckout": {
			Type:        oam.PropertyTypeArray,
			Description: "GitRepository spec.sparseCheckout: the directories to check out.",
			Items:       &oam.PropertySchema{Type: oam.PropertyTypeString, Description: "One directory."},
		},
	}), registryBounds("url")))
}

// ToApplicationConfig decodes the component's properties strictly into a
// sourcev1.GitRepositorySpec: any key GitRepositorySpec does not declare, at any
// depth, and any wrongly typed value is an error. Checks: url is set and starts
// with http://, https:// or ssh://.
func (h *GitRepositoryHandler) ToApplicationConfig(component *oam.Component, namespace string) (stack.ApplicationConfig, error) {
	spec, _, err := builtin.DecodeStrictJSON[sourcev1.GitRepositorySpec](component.Properties)
	if err != nil {
		return nil, errors.Errorf("gitrepository: properties do not decode as a GitRepositorySpec: %w", err)
	}
	if err := checkAuthoredFluxDurations("gitrepository", component.Properties, gitRepositoryDurations); err != nil {
		return nil, err
	}
	cfg := &GitRepositoryConfig{Name: component.Name, ObjectName: componentObjectName(component), Metadata: component.ObjectMetadata(), Namespace: namespace, Spec: *spec}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if err := refuseUnauthoredProperties(component.Properties, gitRepositoryRequired); err != nil {
		return nil, err
	}
	return cfg, nil
}

// gitRepositoryRequired is the required list of the gitrepository kind,
// generated as helmReleaseRequired is and read, as it is, after the kind's own
// checks.
var gitRepositoryRequired = generatedKindRequired("gitrepository")

// GitRepositoryConfig implements stack.ApplicationConfig for gitrepository
// components.
type GitRepositoryConfig struct {
	// Name is the component name, and the GitRepository's name unless
	// ObjectName names it.
	Name string
	// ObjectName names the GitRepository (oam.Component.ObjectName). Empty for
	// Name.
	ObjectName string
	// Metadata is the labels and annotations authored for the GitRepository
	// (oam.Component.ObjectMetadata).
	Metadata oam.ObjectMetadata
	// Namespace is the application namespace. The GitRepository lands here
	// unless a Flux namespace is set (SetFluxNamespace).
	Namespace string
	// Spec is the GitRepository spec as authored. Generate copies it and
	// applies the interval default to the copy.
	Spec sourcev1.GitRepositorySpec

	// fluxNS overrides the GitRepository's namespace. Set by
	// postProcessFluxNamespace via TransformContext.FluxNamespace.
	fluxNS string
}

// validate holds the checks shared by the parse path and Generate, which
// repeats them for a config built directly by a library caller.
func (c *GitRepositoryConfig) validate() error {
	if err := checkFluxDurations("gitrepository", &c.Spec, gitRepositoryDurations); err != nil {
		return err
	}
	if err := checkFluxSourceURL("gitrepository", "url", c.Spec.URL, "http://", "https://", "ssh://"); err != nil {
		return err
	}
	return refuseGitRepositoryUserinfo(&c.Spec)
}

// refuseGitRepositoryUserinfo refuses a user or password in `url`, and in an
// ssh:// url a password only.
func refuseGitRepositoryUserinfo(spec *sourcev1.GitRepositorySpec) error {
	remedy := fluxSourceURLUserinfoRemedy("GitRepository")
	if strings.HasPrefix(spec.URL, "ssh://") {
		// The user of an ssh:// URL is the SSH login, which only the URL carries.
		return refuseSSHFieldPassword("gitrepository", "url", spec.URL, remedy)
	}
	return refuseHostedFieldUserinfo("gitrepository", "url", spec.URL, remedy)
}

// ApplyPolicy rejects a url whose host is not in the policy's allowed
// registries. For an ssh:// URL the user (git@) is not part of the host.
func (c *GitRepositoryConfig) ApplyPolicy(p oam.EnvironmentPolicy) error {
	return enforceFluxSourceHost("gitrepository", "url", c.Spec.URL, p)
}

// SetFluxNamespace moves the GitRepository to ns. Satisfies
// pkg/oam.fluxNamespaceSettable.
func (c *GitRepositoryConfig) SetFluxNamespace(ns string) { c.fluxNS = ns }

// Generate emits the GitRepository.
func (c *GitRepositoryConfig) Generate(_ *stack.Application) ([]*client.Object, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	repo := fluxcd.CreateGitRepository(kindObjectName(c.ObjectName, c.Name), fluxSourceNamespace(c.Namespace, c.fluxNS))
	// A deep copy, so no render shares a pointer or slice with the config.
	repo.Spec = *c.Spec.DeepCopy()
	defaultFluxSourceInterval(&repo.Spec.Interval)
	return emitFluxSource("gitrepository", repo, repo.Spec.Timeout, c.Metadata)
}
