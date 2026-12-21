package kurel

import (
	"github.com/go-kure/launcher/pkg/oam"
)

// builtinCapPolicy is a Policy whose capability lists are set per test.
type builtinCapPolicy struct {
	oam.NoopPolicy
	forbidden, allowed, required []string
}

func (p *builtinCapPolicy) ForbiddenCapabilities() []string { return p.forbidden }

func (p *builtinCapPolicy) AllowedCapabilities() []string { return p.allowed }

func (p *builtinCapPolicy) RequiredCapabilities() []string { return p.required }
