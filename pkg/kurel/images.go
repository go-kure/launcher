package kurel

import (
	"cmp"
	"context"
	stderrors "errors"
	"maps"
	"slices"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// Image is one container image a package uses, and where it comes from.
type Image struct {
	// Reference is the image as the build writes it.
	Reference string
	// Inputs are the image inputs that give it, sorted.
	Inputs []string
	// Models are the entries of spec.components whose type chooses it, by id,
	// each pair of entry and type once.
	Models []ModelUse
}

// ModelUse is an entry of spec.components whose type chooses an image.
type ModelUse struct {
	// Type is the entry's type as written, and Component its id.
	Type, Component string
}

// InputImages lists the images that the image inputs of pkg give with values and
// profile, each once, sorted by reference. It builds nothing and holds values and
// profile as CheckValues does. An input is listed whether or not a component reads
// it; one that is not set and has no default is left out. An image that a
// component's type chooses, or that a component writes itself, is not listed.
func InputImages(ctx context.Context, pkg *Package, values Values, profile ProfileSource) ([]Image, error) {
	got, err := resolveValues(ctx, NewBuiltinTransformer(), pkg, values, profile)
	if err != nil {
		return nil, err
	}
	return inputImages(pkg, got.inputs).sorted(), nil
}

// Images is InputImages with the images that the types of pkg's components choose
// for them, such as the image postgresql takes from its version. It expands pkg as
// Expand does, so it takes the same arguments, leaves out a component that is
// switched off and fails where Expand fails; it builds no objects. An image that a
// component writes itself, one that is not read from an image input, is not
// listed, and neither is one that a component of a model uses inside the model.
// As Expand, it registers the types of pkg's own documents on t: give it a fresh
// transformer for each package.
func Images(ctx context.Context, t *oam.Transformer, pkg *Package, name, namespace string, values Values, profile ProfileSource) ([]Image, error) {
	got, err := expandPackage(ctx, t, pkg, name, namespace, values, profile)
	if err != nil {
		return nil, err
	}
	images := inputImages(pkg, got.inputs)
	for i := range got.application.Spec.Components {
		component := &got.application.Spec.Components[i]
		ref, err := t.PickedImage(component)
		if err != nil {
			return nil, errors.Errorf("package %s: component id %s: %w", pkg.Metadata.Name, got.ids[i], err)
		}
		if ref == "" {
			continue
		}
		// A looped entry gives one component for each element.
		use := ModelUse{Type: component.Type, Component: got.ids[i]}
		if image := images.at(ref); !slices.Contains(image.Models, use) {
			image.Models = append(image.Models, use)
		}
	}
	return images.sorted(), nil
}

// imageList holds images by their reference.
type imageList map[string]*Image

// at is the image of ref, added where the list has none.
func (l imageList) at(ref string) *Image {
	if l[ref] == nil {
		l[ref] = &Image{Reference: ref}
	}
	return l[ref]
}

// sorted is the list by reference, nil where it holds none.
func (l imageList) sorted() []Image {
	var images []Image
	for _, ref := range slices.Sorted(maps.Keys(l)) {
		images = append(images, *l[ref])
	}
	return images
}

// inputImages are the images of pkg's image inputs, whose values are inputs.
func inputImages(pkg *Package, inputs map[string]any) imageList {
	images := imageList{}
	for _, name := range slices.Sorted(maps.Keys(imageDefaults(pkg))) {
		value, _ := inputs[name].(map[string]any)
		if ref, ok := value["ref"].(string); ok {
			image := images.at(ref)
			image.Inputs = append(image.Inputs, name)
		}
	}
	return images
}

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
			who := m.writer(path)
			if refused.Part == "" {
				// What is missing is a tag or a digest: removing either is why.
				who = cmp.Or(m.remover(name, "tag"), m.remover(name, "digest"), who)
			}
			return errors.Errorf("inputs.%s: %s (%s)", path, refused.Reason, who)
		}
		written[name], inputs[name] = value, value
	}
	return nil
}
