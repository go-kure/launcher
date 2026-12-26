package kurel_test

import "github.com/go-kure/launcher/pkg/oam"

// registryPolicy is NoopPolicy with a registry allowlist.
type registryPolicy struct {
	*oam.NoopPolicy
	registries []string
}

func (p registryPolicy) AllowedRegistries() []string { return p.registries }

// builtinCapPolicy is an EnvironmentPolicy whose capability lists are set per test.
type builtinCapPolicy struct {
	oam.NoopPolicy
	forbidden, allowed, required []string
}

func (p *builtinCapPolicy) ForbiddenCapabilities() []string { return p.forbidden }

func (p *builtinCapPolicy) AllowedCapabilities() []string { return p.allowed }

func (p *builtinCapPolicy) RequiredCapabilities() []string { return p.required }
