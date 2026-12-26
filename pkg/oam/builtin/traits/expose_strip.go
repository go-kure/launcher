package traits

import (
	"fmt"

	"github.com/go-kure/launcher/pkg/oam"
)

// stripsPath says that the trait is written with stripPath: true, so the path is
// cut off before a request reaches the component.
func stripsPath(props map[string]any) bool {
	strip, _ := props["stripPath"].(bool)
	return strip
}

// checkStripPath refuses a stripPath that is no boolean and, where it is true,
// rules or a redirectTo beside it and a trait with no path to cut off.
func checkStripPath(props map[string]any, component string) error {
	value := props["stripPath"]
	if oam.IsNullValue(value) {
		return nil
	}
	refuse := func(message string) error {
		_, err := refuseExpose(component, "stripPath", message)
		return err
	}
	if _, ok := value.(bool); !ok {
		return refuse("stripPath must be true or false")
	}
	if !stripsPath(props) {
		return nil
	}
	// Before rules: the answer to the rules refusal is a filter in the rules,
	// which no redirect filter may stand beside.
	if !oam.IsNullValue(props["redirectTo"]) {
		return refuse("stripPath and redirectTo cannot both be set: a redirect sends no request to the component")
	}
	if !oam.IsNullValue(props["rules"]) {
		return refuse("stripPath and rules are not written together: on a Gateway class write a URLRewrite filter " +
			"in the rules, or leave `rules` out, write `path` and name the hosts in `hostnames`")
	}
	if exposePath(props) == "" {
		return refuse("stripPath cuts path off the request: set path")
	}
	return nil
}

// checkClassStripPath refuses a stripPath that class cannot build. Gateway API
// has a filter for it; an Ingress has no field, and the translation for a
// controller is not built.
func checkClassStripPath(class oam.ClusterClass, strip bool, component string) error {
	if !strip || class.Type == gatewayClassType {
		return nil
	}
	_, err := refuseExpose(component, "stripPath", fmt.Sprintf(
		"stripPath is not built for an IngressClass yet: choose a Gateway class, or leave stripPath out (class %q)", class.Name))
	return err
}

// stripFilter is the Gateway API filter that replaces the matched path prefix
// with "/".
func stripFilter() map[string]any {
	return map[string]any{"type": "URLRewrite", "urlRewrite": map[string]any{
		"path": map[string]any{"type": "ReplacePrefixMatch", "replacePrefixMatch": "/"},
	}}
}
