package model

import (
	stderrors "errors"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/go-kure/launcher/pkg/oam"
)

// ImageInputType is the built-in type of a package input that holds one
// container image. Only CheckInputs takes it: a model and a trait declare no
// input of it, and no input of any document holds one below its top.
const ImageInputType oam.PropertyType = "image"

// imagePartNames are the parts of an image a value may state.
var imagePartNames = []string{"registry", "repository", "tag", "digest"}

// ImageError refuses one part of an image, or the image as a whole where Part
// is "". No Reason holds a value.
type ImageError struct{ Part, Reason string }

func (e *ImageError) Error() string {
	if e.Part == "" {
		return e.Reason
	}
	return e.Part + ": " + e.Reason
}

// ImageValue is the value of an image input whose parts are stated as parts, a
// null being a part left out: every part, null where unset, and ref, the
// reference they compose. A refusal is an *ImageError.
func ImageValue(parts map[string]any) (map[string]any, error) {
	refuse := func(part, reason string) (map[string]any, error) {
		return nil, &ImageError{Part: part, Reason: reason}
	}
	stated := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(parts)) {
		switch {
		case key == "ref":
			return refuse(key, "is computed from the parts and cannot be written")
		case !slices.Contains(imagePartNames, key):
			return refuse(key, "is not a part of an image: want registry, repository, tag or digest")
		case oam.IsNullValue(parts[key]):
			continue
		}
		text, ok := parts[key].(string)
		if !ok {
			return refuse(key, "want a string")
		}
		if text == "" {
			return refuse(key, "a part is a non-empty string; give the whole reference as one string to drop one")
		}
		stated[key] = text
	}
	p := oam.ImageParts{Registry: stated["registry"], Repository: stated["repository"], Tag: stated["tag"], Digest: stated["digest"]}
	if p.Repository == "" {
		return refuse("repository", "required")
	}
	if p.Tag == "" && p.Digest == "" {
		return refuse("", "needs a tag or a digest")
	}
	if err := checkImageParts(p); err != nil {
		return nil, err
	}
	value := map[string]any{"ref": p.String()}
	for _, name := range imagePartNames {
		value[name] = nil
		if text, ok := stated[name]; ok {
			value[name] = text
		}
	}
	return value, nil
}

// checkImageParts refuses parts whose reference reads back as other parts, which
// keeps the registry part the host an allowlist reads, and parts the reference
// parser does not take. The parser's own error is left out: it quotes the value.
func checkImageParts(p oam.ImageParts) error {
	parses := func(q oam.ImageParts) bool {
		return oam.CheckImageReference(q.String(), oam.ImageLevelAny) == nil
	}
	const badRegistry = `not a registry host: it holds "." or ":", or is localhost`
	const badRepository = "not a repository name"
	const badTag = "not a tag"
	if strings.ContainsAny(p.Tag, ":/@") {
		return &ImageError{Part: "tag", Reason: badTag}
	}
	back := oam.SplitImageReference(p.String())
	switch {
	case back.Registry != p.Registry && p.Registry == "":
		return &ImageError{Part: "repository", Reason: "starts like a registry host; write that part in registry"}
	case back.Registry != p.Registry:
		return &ImageError{Part: "registry", Reason: badRegistry}
	case back != p:
		return &ImageError{Part: "repository", Reason: badRepository}
	}
	// Each part is tried with the ones before it, so the refusal names it.
	if p.Registry != "" && !parses(oam.ImageParts{Registry: p.Registry, Repository: "x", Tag: "x"}) {
		return &ImageError{Part: "registry", Reason: badRegistry}
	}
	if !parses(oam.ImageParts{Registry: p.Registry, Repository: p.Repository, Tag: "x"}) {
		return &ImageError{Part: "repository", Reason: badRepository}
	}
	if p.Tag != "" && !parses(oam.ImageParts{Registry: p.Registry, Repository: p.Repository, Tag: p.Tag}) {
		return &ImageError{Part: "tag", Reason: badTag}
	}
	if p.Digest != "" && !parses(oam.ImageParts{Registry: p.Registry, Repository: p.Repository, Digest: p.Digest}) {
		return &ImageError{Part: "digest", Reason: "not a digest: want <algorithm>:<hex>"}
	}
	return nil
}

// lowerImageInputs returns inputs with each image input as what its value is, a
// free-form object, so that everything after the declaration check reads it as
// one. Free-form, since declared properties would make a settings group of it,
// present when nobody wrote it. inputs is not changed.
func lowerImageInputs(inputs map[string]oam.PropertySchema) (map[string]oam.PropertySchema, error) {
	lowered := maps.Clone(inputs)
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		in := inputs[name]
		if in.Type != ImageInputType {
			continue
		}
		path := "spec.inputs." + name
		stated := oam.PropertySchema{Type: in.Type, Default: in.Default, Required: in.Required, Description: in.Description}
		if !reflect.DeepEqual(in, stated) {
			return nil, invalid(path, "an image input states type, default, required and description only")
		}
		out := oam.PropertySchema{Type: oam.PropertyTypeObject, AdditionalProperties: true, Required: in.Required, Description: in.Description}
		if !oam.IsNullValue(in.Default) {
			parts, ok := in.Default.(map[string]any)
			if !ok {
				return nil, invalid(path+".default", "is a map of registry, repository, tag and digest")
			}
			value, err := ImageValue(parts)
			var refused *ImageError
			if stderrors.As(err, &refused) {
				at := path + ".default"
				if refused.Part != "" {
					at += "." + refused.Part
				}
				return nil, invalid(at, "%s", refused.Reason)
			}
			out.Default = value
		}
		lowered[name] = out
	}
	return lowered, nil
}
