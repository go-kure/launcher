package v1beta1

import (
	"fmt"
	"regexp"
)

// imageDigestTagRegexp matches a tag that is a digest (`sha256:<hex>`): the
// operator writes such a tag after an `@`, not a `:` (operator/v1beta1
// vmextra_types.go in v0.76.0).
var imageDigestTagRegexp = regexp.MustCompile(`^[a-zA-Z0-9-_+.]+:[a-fA-F0-9]{32,}$`)

// Reference is the image the operator starts from the object: repository@tag
// for a digest, repository:tag otherwise. It is the operator's Image.Reference
// at v0.76.0, copied because the registry and image-level checks must read the
// string the kubelet will pull.
func (i Image) Reference() string {
	if imageDigestTagRegexp.MatchString(i.Tag) {
		return fmt.Sprintf("%s@%s", i.Repository, i.Tag)
	}
	return fmt.Sprintf("%s:%s", i.Repository, i.Tag)
}
