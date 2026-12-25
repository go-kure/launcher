package oam

import (
	"regexp"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"

	"github.com/go-kure/launcher/pkg/errors"
)

// ImageReference is one image reference a config holds, with where it came
// from. Field is the text a refusal puts in front of the reference's own
// ("containers[0] \"app\"", "volumes[1] \"ext\" image.reference"), and is ""
// for the one image of a component, where the refusal needs no field.
type ImageReference struct {
	Field     string
	Reference string
}

// ImageReferenced is an optional interface of an ApplicationConfig: the image
// references it holds (go-kure/launcher#1644). After a handler builds a config,
// the Transformer holds each of them to the level of the policy, so a level
// stricter than the handler knows is enforced whatever the handler implements.
type ImageReferenced interface {
	ImageReferences() []ImageReference
}

// ImagePicker is an optional interface of a ComponentLoweringRule that chooses
// an image for a component that names none, as postgresql does from its version
// (docs/kurel/design.md §3.3.1).
type ImagePicker interface {
	// PickedImage returns the image the rule chooses for comp, and "" where it
	// chooses none, as for a comp that names its own.
	PickedImage(comp *Component) (string, error)
}

// PickedImage returns the image that the lowering rule of comp's type chooses
// for it, and "" where the type has no rule that chooses one. It builds nothing.
// The rule is handed comp under the name it is registered under, as for an
// output query.
func (t *Transformer) PickedImage(comp *Component) (string, error) {
	if comp == nil {
		return "", nil
	}
	key, ok := t.componentKey(comp.Type)
	if !ok {
		return "", nil
	}
	picker, ok := t.componentLoweringRules[key].(ImagePicker)
	if !ok {
		return "", nil
	}
	named := *comp
	named.Type = key
	return picker.PickedImage(t.traitsByKey(&named))
}

// versionTag is the tag the version level accepts: an optional v, one to three
// numeric parts, and an optional suffix of what an OCI tag can hold after a
// separator (v1.2, 1.2.3-alpine, 1.2.3-rc.1). Loose on purpose; it is no
// semver validator.
var versionTag = regexp.MustCompile(`^v?[0-9]+(\.[0-9]+){0,2}([-_.][A-Za-z0-9._-]*)?$`)

// CheckImageReference holds one image reference to a level. At ImageLevelTagged
// it is the rule as it was before there was a level: no untagged image and no
// :latest, including a digest reference that still carries an explicit :latest
// tag (`repo:latest@sha256:...`). The digest pins the content, but the tag
// stays part of the reference and a cluster is free to read it. At the other
// levels a refusal names the reference and the level; a caller names the field.
// A reference the parser refuses is refused at every level, and a level that is
// not one of the four is refused, never read as the default: a misspelt level
// must not loosen the rule.
func CheckImageReference(image string, level ImageReferenceLevel) error {
	if !level.Valid() {
		return errors.Errorf("image %q rejected: %q is not an image reference level (any, tagged, version or digest)", image, string(level))
	}
	ref, err := name.ParseReference(image)
	if err != nil {
		return errors.Wrapf(err, "image %q rejected", image)
	}
	switch level {
	case ImageLevelAny:
		// Syntax only: the parser accepted it.
	case ImageLevelTagged:
		switch r := ref.(type) {
		case name.Digest:
			if hasExplicitLatestTag(image) {
				return errors.Errorf("image %q rejected: :latest tag not allowed; use an explicit version tag or digest", image)
			}
		case name.Tag:
			if r.TagStr() != "latest" {
				return nil
			}
			if hasExplicitLatestTag(image) {
				return errors.Errorf("image %q rejected: :latest tag not allowed; use an explicit version tag or digest", image)
			}
			return errors.Errorf("image %q rejected: no tag or digest specified; use an explicit version tag or digest", image)
		}
	case ImageLevelDigest:
		if _, ok := ref.(name.Digest); !ok {
			return errors.Errorf("image %q rejected: level %q requires a digest (name@sha256:...)", image, string(level))
		}
	case ImageLevelVersion:
		if !versionTag.MatchString(SplitImageReference(image).Tag) {
			return errors.Errorf("image %q rejected: level %q requires a version tag, such as v1.2 or 1.2.3-alpine", image, string(level))
		}
	}
	return nil
}

// CheckSourceVersion holds the version of an OCI source component, which is a
// tag or sha256:<digest> and no image reference, to level
// (go-kure/launcher#1644):
//
//   - any: nothing.
//   - tagged: a tag or a digest, as for an image: not empty and not latest.
//   - version: a version tag (the pattern CheckImageReference's version level
//     reads) or a digest.
//   - digest: sha256:<digest> only.
//
// A level that is not one of the four is refused, as CheckImageReference
// refuses it.
func CheckSourceVersion(version string, level ImageReferenceLevel) error {
	if !level.Valid() {
		return errors.Errorf("version %q rejected: %q is not an image reference level (any, tagged, version or digest)", version, string(level))
	}
	digest := len(version) > len(sourceDigestPrefix) && strings.HasPrefix(version, sourceDigestPrefix)
	switch level {
	case ImageLevelAny:
		// Nothing is held.
	case ImageLevelTagged:
		if version == "" {
			return errors.Errorf("version rejected: level %q requires a tag or a digest", string(level))
		}
		if version == "latest" {
			return errors.Errorf("version %q rejected: level %q refuses the latest tag; use an explicit version tag or a digest", version, string(level))
		}
	case ImageLevelVersion:
		if !digest && !versionTag.MatchString(version) {
			return errors.Errorf("version %q rejected: level %q requires a version tag, such as v1.2 or 1.2.3-alpine, or a digest", version, string(level))
		}
	case ImageLevelDigest:
		if !digest {
			return errors.Errorf("version %q rejected: level %q requires a digest (sha256:<digest>)", version, string(level))
		}
	}
	return nil
}

// sourceDigestPrefix starts the digest form an OCI source's version takes. The
// component reads any value with this prefix as a digest and leaves its shape
// to the source controller, and so does this check.
const sourceDigestPrefix = "sha256:"

func hasExplicitLatestTag(image string) bool {
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	return strings.HasSuffix(image, ":latest")
}

// ImageParts is one image reference as its parts, "" for a part it does not
// write.
type ImageParts struct {
	Registry, Repository, Tag, Digest string
}

// SplitImageReference splits ref as written: it adds no default registry,
// repository prefix or tag, and it checks no part. The digest follows the first
// "@". The tag follows the first ":" after the last "/", so a registry port is
// no tag. The first segment is the registry where it holds "." or ":" or is
// "localhost".
func SplitImageReference(ref string) ImageParts {
	var p ImageParts
	ref, p.Digest, _ = strings.Cut(ref, "@")
	last := strings.LastIndex(ref, "/") + 1
	if i := strings.Index(ref[last:], ":"); i >= 0 {
		ref, p.Tag = ref[:last+i], ref[last+i+1:]
	}
	if host, rest, ok := strings.Cut(ref, "/"); ok && (strings.ContainsAny(host, ".:") || host == "localhost") {
		p.Registry, ref = host, rest
	}
	p.Repository = ref
	return p
}

// String is the reference the parts that are set compose.
func (p ImageParts) String() string {
	ref := p.Repository
	if p.Registry != "" {
		ref = p.Registry + "/" + ref
	}
	if p.Tag != "" {
		ref += ":" + p.Tag
	}
	if p.Digest != "" {
		ref += "@" + p.Digest
	}
	return ref
}

// checkImageReferences holds the references config names to level. The text of
// a refusal is the field, when there is one, then the refusal.
func checkImageReferences(config any, level ImageReferenceLevel) error {
	imaged, ok := config.(ImageReferenced)
	if !ok {
		return nil
	}
	for _, r := range imaged.ImageReferences() {
		if err := CheckImageReference(r.Reference, level); err != nil {
			if r.Field != "" {
				return errors.Wrap(err, r.Field)
			}
			return err
		}
	}
	return nil
}
