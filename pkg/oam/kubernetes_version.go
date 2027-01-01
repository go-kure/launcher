package oam

import (
	"strconv"
	"strings"

	"github.com/go-kure/launcher/pkg/errors"
)

// KubernetesVersionSetter is an ApplicationConfig whose output depends on the
// Kubernetes release it is built for: a chart it renders
// (go-kure/launcher#2318). On a transform given TransformContext.TargetVersion,
// the transform hands it that release right after ToApplicationConfig, before
// ApplyPolicy renders anything: "major.minor", such as "1.35", or
// "major.minor.patch" where TransformContext.TargetPatch is set too. Without a
// TargetVersion it is not called. A handler that returns a wrapper around such a
// config forwards the method.
type KubernetesVersionSetter interface {
	SetKubernetesVersion(version string)
}

// checkTargetPatch refuses a TargetPatch below zero, which would be written into
// the release a chart is rendered for. It is read only with TargetVersion.
func (ctx TransformContext) checkTargetPatch() error {
	if ctx.TargetVersion == nil || ctx.TargetPatch == nil || *ctx.TargetPatch >= 0 {
		return nil
	}
	return errors.Errorf("invalid TransformContext.TargetPatch %d: a patch level is zero or more", *ctx.TargetPatch)
}

// bindKubernetesVersion hands config the target release, where ctx states one.
func (ctx TransformContext) bindKubernetesVersion(config any) {
	if ctx.TargetVersion == nil {
		return
	}
	setter, ok := config.(KubernetesVersionSetter)
	if !ok {
		return
	}
	release := ctx.TargetVersion.String()
	if ctx.TargetPatch != nil {
		release += "." + strconv.Itoa(*ctx.TargetPatch)
	}
	setter.SetKubernetesVersion(release)
}

// patchLevel is the patch part of a version ParseKubernetesVersion accepts, and
// false where it writes none.
func patchLevel(version string) (int, bool) {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return 0, false
	}
	patch, err := strconv.Atoi(parts[2])
	return patch, err == nil
}
