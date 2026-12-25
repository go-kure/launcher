package kurel

import (
	stderrors "errors"
	"maps"
	"slices"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// imageDefaults are the image inputs of pkg by name, each with the parts its
// default states, nil where it has none.
func imageDefaults(pkg *Package) map[string]map[string]any {
	images := map[string]map[string]any{}
	for name, in := range pkg.Spec.Inputs {
		if in.Type == model.ImageInputType {
			images[name], _ = in.Default.(map[string]any)
		}
	}
	return images
}

// imageWrites follows what the sources write to one image input.
type imageWrites struct {
	// whole says a string replaced every part, so no default part applies.
	whole bool
	// tag and digest say the current source wrote that part.
	tag, digest bool
}

// readImages reads what one source, tree, writes to the image inputs before it
// is merged into m: a string becomes its parts, and replaces what was there.
func (m *merged) readImages(images map[string]map[string]any, tree map[string]any, source string) error {
	for _, name := range slices.Sorted(maps.Keys(images)) {
		value, written := tree[name]
		if !written {
			continue
		}
		writes := m.images[name]
		switch v := value.(type) {
		case string:
			parts := oam.SplitImageReference(v)
			if parts.Repository == "" || parts.String() != v {
				return errors.Errorf("inputs.%s: not an image reference: want [registry/]repository[:tag][@digest] (%s)", name, source)
			}
			split := map[string]any{}
			for key, text := range map[string]string{"registry": parts.Registry, "repository": parts.Repository, "tag": parts.Tag, "digest": parts.Digest} {
				if text != "" {
					split[key] = text
				}
			}
			tree[name] = split
			delete(m.tree, name)
			delete(m.wrote.keys, name)
			writes = imageWrites{whole: true}
		case map[string]any:
			if tag, ok := v["tag"]; ok {
				writes.tag = tag != nil
			}
			if digest, ok := v["digest"]; ok {
				writes.digest = digest != nil
			}
		default:
			writes = imageWrites{}
		}
		m.images[name] = writes
	}
	return nil
}

// endSource refuses a source that wrote a new tag and no digest where a digest
// is still in force: the digest decides the image, so the tag would have no
// effect and nothing would say so.
func (m *merged) endSource(images map[string]map[string]any) error {
	for _, name := range slices.Sorted(maps.Keys(images)) {
		writes := m.images[name]
		m.images[name] = imageWrites{whole: writes.whole}
		parts, ok := m.tree[name].(map[string]any)
		if !ok || !writes.tag || writes.digest {
			continue
		}
		digest, written := parts["digest"]
		if !written && !writes.whole {
			digest = images[name]["digest"]
		}
		if digest != nil {
			return errors.Errorf("inputs.%s.tag: the digest given before this decides the image, so the new tag has no effect; write the digest too, or the whole reference (%s)",
				name, m.at([]string{name, "tag"}))
		}
	}
	return nil
}

// shapeImages refuses a merged value of an image input that is no map of parts,
// and takes out one that states nothing where there is no default.
func (m *merged) shapeImages(images map[string]map[string]any) error {
	for _, name := range slices.Sorted(maps.Keys(images)) {
		value, ok := m.tree[name]
		if !ok {
			continue
		}
		parts, ok := value.(map[string]any)
		if !ok {
			return errors.Errorf("inputs.%s: want a string or a map of registry, repository, tag and digest (%s)", name, m.writer(name))
		}
		if len(parts) == 0 && images[name] == nil {
			delete(m.tree, name)
		}
	}
	return nil
}

// resolveImages puts the value of each image input the values write into
// written and inputs: its default parts, unless a string replaced them, with
// the written parts on top. An unwritten one keeps what the declaration fills.
func (m *merged) resolveImages(images map[string]map[string]any, written, inputs map[string]any) error {
	for _, name := range slices.Sorted(maps.Keys(images)) {
		stated, ok := written[name].(map[string]any)
		if !ok {
			continue
		}
		parts := map[string]any{}
		if !m.images[name].whole {
			maps.Copy(parts, images[name])
		}
		maps.Copy(parts, stated)
		value, err := model.ImageValue(parts)
		var refused *model.ImageError
		if stderrors.As(err, &refused) {
			path := name
			if refused.Part != "" {
				path += "." + refused.Part
			}
			return errors.Errorf("inputs.%s: %s (%s)", path, refused.Reason, m.writer(path))
		}
		written[name], inputs[name] = value, value
	}
	return nil
}
