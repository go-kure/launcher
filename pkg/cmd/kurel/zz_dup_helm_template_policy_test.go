package kurel

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// registryPolicy is NoopPolicy with a registry allowlist.
type registryPolicy struct {
	*oam.NoopPolicy
	registries []string
}

func (p registryPolicy) AllowedRegistries() []string { return p.registries }
