package components

import (
	"strings"

	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// What HelmTemplateConfig.HookPhases does to a render (go-kure/launcher#2231).

// lateHookPrefix marks, in a grouping copy only, a kept event with no place in a
// GitOps lifecycle (excludedHookPhases). kure's split drops those names as they
// are, and sorts a name it does not know after post-upgrade, so the marked name
// is kept and grouped last. parseChartManifests takes the mark off again.
const lateHookPrefix = "late:"

// helmHookEvent reads one token of a helm.sh/hook annotation as Helm does
// (helm pkg/release/v1/util/manifest_sorter.go): lower-cased, trimmed, and
// "test-success" read as "test". ok is false for a token that is no event, the
// empty one included.
func helmHookEvent(token string) (event string, ok bool) {
	event = strings.ToLower(strings.TrimSpace(token))
	if event == "test-success" {
		event = "test"
	}
	_, ordered := hookPhaseOrder[event]
	return event, ordered || excludedHookPhases[event]
}

// keptHookEvents reads HelmTemplateConfig.HookPhases: nil when it is nil, else
// the set of its events. An entry that is no event is refused, since a list that
// silently matched nothing would leave a hook unchecked.
func keptHookEvents(phases []string) (map[string]bool, error) {
	if phases == nil {
		return nil, nil
	}
	events := make(map[string]bool, len(phases))
	for _, phase := range phases {
		event, ok := helmHookEvent(phase)
		if !ok {
			return nil, errors.Errorf("%s: HookPhases entry %q is no Helm hook event", helmTemplateType, phase)
		}
		events[event] = true
	}
	return events, nil
}

// keptHookGrouping decides what a render under events does with obj. An object
// with no helm.sh/hook annotation is returned as it is. A hook is kept only when
// every token of its annotation is an event, as Helm skips a resource with one
// that is not, and at least one of them is in events. Only those listed events
// decide its group: the earliest install or upgrade one, else the first by name
// of the others, marked with lateHookPrefix. grouping is then a copy carrying
// that one event.
func keptHookGrouping(obj client.Object, events map[string]bool) (grouping client.Object, keep bool) {
	ann := obj.GetAnnotations()
	hook, isHook := ann[helmHookAnnotation]
	if !isHook {
		return obj, true
	}
	first, late := "", ""
	for _, token := range strings.Split(hook, ",") {
		event, ok := helmHookEvent(token)
		switch {
		case !ok:
			return nil, false
		case !events[event]:
		case excludedHookPhases[event]:
			if late == "" || event < late {
				late = event
			}
		case first == "" || hookPhaseOrder[event] < hookPhaseOrder[first]:
			first = event
		}
	}
	switch {
	case first != "":
		return cloneWithHookAnnotation(obj, ann, first), true
	case late != "":
		return cloneWithHookAnnotation(obj, ann, lateHookPrefix+late), true
	}
	return nil, false
}
