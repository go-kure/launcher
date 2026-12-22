package components

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	utiljson "k8s.io/apimachinery/pkg/util/json"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// The pod specs a passthrough object holds inside a custom kind
// (go-kure/launcher#1705). The pod check reads the pod of the workload kinds kure's
// scheme registers, so a kind it does not know passes with whatever pod its
// controller will create. A component definition states where those pods sit, as
// PassthroughConfig.PodSpecPaths, and each node found there is held to what a
// native Pod is held to: it is read as the spec of a v1 Pod, in the same order and
// with the same errors.

// PodSpecStep is one segment of a pod spec path: a key of an object, and what to
// step into below it.
type PodSpecStep struct {
	Key string
	// Items steps into every item of the array the key holds, written "[]".
	Items bool
	// Values steps into every value of the map the key holds, written "{}".
	Values bool
}

// ParsePodSpecPath reads a path to a node of the emitted object, from its root
// and dotted: `spec.template.spec`, `spec.workers[].template.spec`,
// `spec.groups{}.template.spec`. It must start with `spec` and name a node below
// it. A key holding a dot, a bracket or a brace cannot be written. It is the one
// grammar of the nodes a component definition names: the pod specs of podSpecs and
// the fields of markers (go-kure/launcher#1818), so its errors say "pod spec path"
// for both.
func ParsePodSpecPath(path string) ([]PodSpecStep, error) {
	segments := strings.Split(path, ".")
	if len(segments) < 2 || segments[0] != "spec" {
		return nil, errors.New("a pod spec path must start with spec. and name a node below it")
	}
	steps := make([]PodSpecStep, 0, len(segments))
	for _, segment := range segments {
		step := PodSpecStep{Key: segment}
		switch {
		case strings.HasSuffix(segment, "[]"):
			step.Key, step.Items = strings.TrimSuffix(segment, "[]"), true
		case strings.HasSuffix(segment, "{}"):
			step.Key, step.Values = strings.TrimSuffix(segment, "{}"), true
		}
		if step.Key == "" || strings.ContainsAny(step.Key, "[]{}") {
			return nil, errors.Errorf("segment %q of a pod spec path is not a key with an optional [] or {}", segment)
		}
		steps = append(steps, step)
	}
	if steps[0].Items || steps[0].Values {
		return nil, errors.New("a pod spec path must start with the plain key spec")
	}
	return steps, nil
}

// PodSpecBounds are the classes of the refusals a pod spec held through
// PassthroughConfig.PodSpecPaths can cause: those of a pod written as the API
// type, and an unreadable node. A definition publishes them on the property that
// holds a path (oam.PropertySchema.BoundedBy).
func PodSpecBounds() []oam.RefusalClass {
	return slices.Concat(podTemplateBoundsOn("pod", false)["pod"], []oam.RefusalClass{oam.RefusalUnreadableObject})
}

// podSpecNode is one node found at a pod spec path: where, as a path with the
// index or key of every array item and map value on the way, and what it holds.
type podSpecNode struct {
	path string
	spec map[string]any
}

// parsePodSpecPaths reads the paths as ParsePodSpecPath does. A path the config
// holds that does not read is a defect of whoever set the field, so it is refused
// whether or not a policy is applied.
func parsePodSpecPaths(paths []string) ([][]PodSpecStep, error) {
	parsed := make([][]PodSpecStep, 0, len(paths))
	for _, path := range paths {
		steps, err := ParsePodSpecPath(path)
		if err != nil {
			return nil, errors.Wrapf(err, "pod spec path %q", path)
		}
		parsed = append(parsed, steps)
	}
	return parsed, nil
}

// podSpecNodes finds the nodes of u that the paths name. A path that leads to
// nothing (a key u does not have, an empty array) names no node, since the field is
// optional. A value of the wrong kind on the way, or a node that is no object, is
// an unreadable object: the first such refusal is returned, with every node that
// could be read.
//
// It reads u as the JSON the object is emitted as, so a Go value the caller built
// (a []map[string]any, a map[string]string) is read as the document it becomes.
func podSpecNodes(u *unstructured.Unstructured, parsed [][]PodSpecStep, view func(map[string]any)) ([]podSpecNode, error) {
	var nodes []podSpecNode
	err := walkPaths(u, parsed, "pod", view, func(path string, value any, unreadable unreadableFunc) error {
		node, ok := value.(map[string]any)
		if !ok {
			return unreadable("%s is not an object", path)
		}
		nodes = append(nodes, podSpecNode{path: path, spec: node})
		return nil
	})
	return nodes, err
}

// unreadableFunc builds the refusal of a value the build cannot read, from a format and its
// arguments.
type unreadableFunc = func(format string, args ...any) error

// walkPaths follows every path of parsed through u, read as the JSON the object is emitted as,
// and calls leaf with the path and the value of each non-null node a path ends on; the path
// has the index or key of every array item and map value on the way. what names what the
// node holds in the refusal of an object that cannot be read ("pod", "field"). A value of
// the wrong kind on the way, or a leaf that returns an error, does not hide the other nodes:
// every node is visited and the first error is returned.
//
// Both users of the paths go through here, the pod specs a definition lists (podSpecNodes)
// and the field markers it lists (go-kure/launcher#1818), so one reading decides what a path
// names.
func walkPaths(u *unstructured.Unstructured, parsed [][]PodSpecStep, what string, view func(map[string]any), leaf func(path string, value any, unreadable unreadableFunc) error) error {
	if len(parsed) == 0 {
		return nil
	}
	object, unreadable, err := readableObject(u, what, view)
	if err != nil {
		return err
	}
	return walkObject(object, parsed, leaf, unreadable)
}

// readableObject reads u as the JSON the object is emitted as, once, and returns that tree with the
// constructor of the refusal of what cannot be read. A caller that follows several paths reads it
// once and walks the tree for each (walkObject). A view, when there is one, edits the tree
// that was just read, which is the caller's own copy: it is how a check sees the object as the API
// server will store it (PassthroughConfig.PolicyView).
func readableObject(u *unstructured.Unstructured, what string, view func(map[string]any)) (map[string]any, unreadableFunc, error) {
	unreadable := func(format string, args ...any) error {
		return oam.NewPolicyRefusal(oam.RefusalUnreadableObject, fmt.Sprintf(format+", so the "+what+" it holds cannot be checked against environment policy", args...))
	}
	raw, err := json.Marshal(u.Object)
	if err != nil {
		return nil, nil, unreadable("the object does not serialize (%v)", err)
	}
	var object map[string]any
	if err := utiljson.Unmarshal(raw, &object); err != nil {
		return nil, nil, unreadable("the object does not decode (%v)", scrubDecodeError(err))
	}
	if view != nil {
		view(object)
	}
	return object, unreadable, nil
}

// walkObject follows every path of parsed through the tree readableObject returned, as walkPaths
// describes.
func walkObject(object map[string]any, parsed [][]PodSpecStep, leaf func(path string, value any, unreadable unreadableFunc) error, unreadable unreadableFunc) error {
	var first error
	for _, steps := range parsed {
		if err := collectNodes(object, "", steps, leaf, unreadable); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// collectNodes follows steps below the object cur, which sits at path at.
func collectNodes(cur map[string]any, at string, steps []PodSpecStep, leaf func(string, any, unreadableFunc) error, unreadable unreadableFunc) error {
	step := steps[0]
	at = strings.TrimPrefix(at+"."+step.Key, ".")
	value, ok := cur[step.Key]
	if !ok || value == nil {
		return nil
	}
	type child struct {
		path  string
		value any
	}
	var children []child
	switch {
	case step.Items:
		items, ok := value.([]any)
		if !ok {
			return unreadable("%s is not a list", at)
		}
		for i, item := range items {
			children = append(children, child{fmt.Sprintf("%s[%d]", at, i), item})
		}
	case step.Values:
		values, ok := value.(map[string]any)
		if !ok {
			return unreadable("%s is not a map", at)
		}
		keys := make([]string, 0, len(values))
		for key := range values {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			children = append(children, child{fmt.Sprintf("%s[%q]", at, key), values[key]})
		}
	default:
		children = []child{{at, value}}
	}
	// An item that cannot be read does not hide the others: every readable node is
	// visited, and the first refusal is the one returned.
	var first error
	keep := func(err error) {
		if first == nil {
			first = err
		}
	}
	for _, c := range children {
		node, ok := c.value.(map[string]any)
		switch {
		case c.value == nil:
			continue
		case len(steps) == 1:
			keep(leaf(c.path, c.value, unreadable))
		case !ok:
			keep(unreadable("%s is not an object", c.path))
		default:
			if err := collectNodes(node, c.path, steps[1:], leaf, unreadable); err != nil {
				keep(err)
			}
		}
	}
	return first
}

// podOf is the v1 Pod whose spec is the node, named as u is: what a pod spec
// inside a custom kind is read as, so that it meets the code a native Pod meets.
func podOf(u *unstructured.Unstructured, node podSpecNode) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata":   map[string]any{"name": u.GetName(), "namespace": u.GetNamespace()},
		"spec":       node.spec,
	}}
}

// refusePodSpecNodes holds each pod spec node of u to the refusals a native Pod
// meets whatever the policy: a key the pod spec does not declare, a container name
// used twice, and the mount and pod rules of an app.yaml workload. A node that
// cannot be read passes here and is the policy check's to refuse, exactly as an
// unreadable workload is (refuseWorkloadPodRules).
func refusePodSpecNodes(u *unstructured.Unstructured, paths []string) error {
	parsed, err := parsePodSpecPaths(paths)
	if err != nil {
		return err
	}
	// podSpecNodes returns the readable nodes beside its error: an unreadable node is
	// the policy check's to refuse, and must not switch these refusals off for the
	// nodes that can be read.
	nodes, _ := podSpecNodes(u, parsed, nil)
	for _, node := range nodes {
		pod := podOf(u, node)
		for _, refuse := range []func(*unstructured.Unstructured) error{refuseUndeclaredWorkloadFields, refuseWorkloadContainerNames, refuseWorkloadPodRules} {
			if err := refuse(pod); err != nil {
				return errors.Wrap(err, node.path)
			}
		}
	}
	return nil
}

// enforcePodSpecPolicy holds each pod spec node of u to the environment policy
// as a native Pod is held to it (enforceRenderedObjectPolicy): the host
// namespaces, privileged containers, hostPath volumes, capabilities, the registry
// allowlist and image level, the cpu, memory and storage maxima, and the
// refusal of ephemeral containers. A node that cannot be read is refused as an
// unreadable object. Under a policy that forbids explicit secrets a credential
// header in a probe or lifecycle hook is refused too, as on a Pod the document
// carries (enforceExplicitSecretObject).
func enforcePodSpecPolicy(u *unstructured.Unstructured, paths []string, p oam.EnvironmentPolicy, view func(map[string]any)) error {
	parsed, err := parsePodSpecPaths(paths)
	if err != nil {
		return err
	}
	nodes, err := podSpecNodes(u, parsed, view)
	if err != nil {
		return err
	}
	for _, node := range nodes {
		obj, err := policyObject(podOf(u, node))
		if err == nil {
			err = enforceExplicitSecretObject(obj, p)
		}
		if err == nil {
			err = enforceRenderedObjectPolicy(obj, p)
		}
		if err != nil {
			return errors.Wrap(err, node.path)
		}
	}
	return nil
}
