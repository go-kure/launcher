package kurel

import (
	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// profilePolicy is the environment policy of a platform file that states
// spec.policy: NoopPolicy but for the five switches it states.
type profilePolicy struct {
	oam.NoopPolicy
	allow oam.ProfilePolicy
}

func (p *profilePolicy) AllowHostNetwork() bool     { return p.allow.AllowHostNetwork }
func (p *profilePolicy) AllowPrivileged() bool      { return p.allow.AllowPrivileged }
func (p *profilePolicy) AllowHostPID() bool         { return p.allow.AllowHostPID }
func (p *profilePolicy) AllowHostIPC() bool         { return p.allow.AllowHostIPC }
func (p *profilePolicy) AllowHostPathVolumes() bool { return p.allow.AllowHostPathVolumes }

// nameProfileField adds to a refusal of host access the field of the platform
// file that allows it. Any other error is returned as it is. Only for a build
// whose policy is the platform file's.
func nameProfileField(err error) error {
	var refusal *oam.PolicyRefusal
	if !errors.As(err, &refusal) {
		return err
	}
	var field string
	switch refusal.Class {
	case oam.RefusalPrivileged:
		field = "allowPrivileged"
	case oam.RefusalHostPath:
		field = "allowHostPathVolumes"
	case oam.RefusalHostNamespace:
		field = hostNamespaceFields[refusal.Accessor]
	default:
		// No switch of the profile allows any other class.
	}
	if field == "" {
		return err
	}
	return errors.Errorf("%w (a platform file allows it with spec.policy.%s: true)", err, field)
}

// hostNamespaceFields names the field of spec.policy for the method that
// refused a host namespace. A handler that is not a built-in may name none.
var hostNamespaceFields = map[string]string{
	"AllowHostNetwork": "allowHostNetwork",
	"AllowHostPID":     "allowHostPID",
	"AllowHostIPC":     "allowHostIPC",
}
