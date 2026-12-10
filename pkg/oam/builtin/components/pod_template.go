package components

import (
	"maps"
	"reflect"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

// This file holds what the kind components share whose spec carries a pod
// template as its `template` property (go-kure/launcher#790): the pod spec in
// it is held to what the pod kind holds its own to, and the pods a controller
// creates from it carry the `app` label.

// podTemplateSchema is the schema of a `template` property: an open object
// decoded strictly into corev1.PodTemplateSpec, with the fields of the template
// declared (podTemplateFields). leftOut are the pod spec fields the kind
// refuses. It names the gated paths of the pod spec under it
// (podTemplateGatedPaths and podTemplateValueGatedPaths); the fields below it
// carry no gate of their own.
func podTemplateSchema(desc string, leftOut ...string) oam.PropertySchema {
	s := podObjectSchema(desc, "PodTemplateSpec")
	s.GatedPaths = podTemplateGatedPaths()
	s.ValueGatedPaths = podTemplateValueGatedPaths()
	s.Properties, s.GoValue = podTemplateFields(leftOut...), true
	return s
}

// podTemplateFields are the fields of a pod template: its metadata, and the pod
// spec as the pod kind publishes it (podFields) without leftOut. No field below
// the spec is required here: what a template must hold stays the kind's own
// refusal.
func podTemplateFields(leftOut ...string) map[string]oam.PropertySchema {
	typ := reflect.TypeFor[corev1.PodTemplateSpec]()
	spec := podFields()
	for _, name := range leftOut {
		delete(spec, name)
	}
	for name, prop := range spec {
		spec[name] = nestedPodField(prop)
	}
	return map[string]oam.PropertySchema{
		"metadata": apiMetadata(apiFieldDoc(typ, "metadata")),
		"spec": {
			Type: oam.PropertyTypeObject, AdditionalProperties: true, GoValue: true,
			Description: apiFieldDoc(typ, "spec"),
			Properties:  spec,
		},
	}
}

// nestedPodField is a property of the pod kind as a template holds it: not
// required, and with no gate of its own, since the template names the gated
// paths.
func nestedPodField(prop oam.PropertySchema) oam.PropertySchema {
	prop.Required, prop.Gate, prop.GoValue = false, "", true
	prop.GatedPaths, prop.ValueGatedPaths, prop.ValueGates = nil, nil, nil
	if prop.Items != nil {
		item := *prop.Items
		item.GatedPaths, item.ValueGatedPaths = nil, nil
		prop.Items = &item
	}
	return prop
}

// podTemplateDefaultedZeros is the defaulted-zero list of a spec whose pod
// template is its `template` property: the pod spec's list
// (podSpecDefaultedZeros) under template.spec, for tmpl, the decoded template
// (nil when none is authored).
// TestPodTemplateKindsDefaultedZeros_MatchFieldDocs holds its numbers to the
// linked types of each kind that uses it.
func podTemplateDefaultedZeros(tmpl *corev1.PodTemplateSpec) defaultedZeroFields {
	var ps *corev1.PodSpec
	if tmpl != nil {
		ps = &tmpl.Spec
	}
	return podSpecDefaultedZeros("template.spec.", ps)
}

// podTemplateLabelSelectorRequired is the required list of the label selectors
// of a spec whose pod template is its `template` property: the key and the
// operator of each match expression (labelSelectorRequired) of the pod spec's
// selectors (podSpecLabelSelectors) under template.spec.
func podTemplateLabelSelectorRequired() map[string]string {
	return labelSelectorRequired(podSpecLabelSelectors("template.spec.")...)
}

// validateBatchPodTemplateAt refuses what the pod template of a Job, or of a
// CronJob's job template, may not hold: what a pod authored through a kind
// component may not (validateAuthoredPodSpecAt), with its images held to level
// (go-kure/launcher#1644). activeDeadlineSeconds is allowed, as on a pod, since
// a Job's pods run to completion. prefix is the path of the template in the
// component's properties, with its trailing dot. The API's other value rules,
// restartPolicy among them, are left to the API server.
func validateBatchPodTemplateAt(prefix string, t *corev1.PodTemplateSpec, level oam.ImageReferenceLevel) error {
	return validateAuthoredPodSpecAt(prefix+"spec.", &t.Spec, false, level)
}

// jobTemplateSchema is the schema of a `jobTemplate` property: an open object
// decoded strictly into batchv1.JobTemplateSpec. It names the gated paths of
// the pod spec beneath its spec.template. Its fields are those of the API type,
// the pod template among them (podTemplateFields), less the selector, which a
// CronJob's job template may not set.
func jobTemplateSchema(desc string) oam.PropertySchema {
	s := podObjectSchema(desc, "JobTemplateSpec")
	s.GatedPaths = podTemplateGatedPathsUnder("spec.template.")
	s.ValueGatedPaths = podTemplateValueGatedPathsUnder("spec.template.")
	s.Properties, s.GoValue = apiFields(reflect.TypeFor[batchv1.JobTemplateSpec]()), true
	// apiFields builds a new map each time, so the spec's is this schema's own.
	spec := s.Properties["spec"].Properties
	delete(spec, "selector")
	manual := spec["manualSelector"]
	manual.Description = "Job spec.manualSelector: false or unset on a CronJob's job template. true is refused, since the API server generates the selector."
	spec["manualSelector"] = manual
	template := spec["template"]
	template.Properties = podTemplateFields()
	spec["template"] = template
	return s
}

// jobTemplateDefaultedZeros is the defaulted-zero list of a spec whose pod
// sits below a `jobTemplate` property: the pod spec's list
// (podSpecDefaultedZeros) under jobTemplate.spec.template.spec, for jt, the
// decoded job template. The map is the caller's own.
func jobTemplateDefaultedZeros(jt *batchv1.JobTemplateSpec) defaultedZeroFields {
	var ps *corev1.PodSpec
	if jt != nil {
		ps = &jt.Spec.Template.Spec
	}
	return podSpecDefaultedZeros("jobTemplate.spec.template.spec.", ps)
}

// jobTemplateLabelSelectorRequired is podTemplateLabelSelectorRequired for the
// pod below a `jobTemplate` property.
func jobTemplateLabelSelectorRequired() map[string]string {
	return labelSelectorRequired(podSpecLabelSelectors("jobTemplate.spec.template.spec.")...)
}

// controllerActiveDeadlineReason is the error text, after the path of the pod
// spec, for an activeDeadlineSeconds on the pod template of a controller that
// keeps its pods running.
const controllerActiveDeadlineReason = "activeDeadlineSeconds: not supported — the API server forbids it on the pod template of a Deployment, ReplicaSet, ReplicationController, DaemonSet or StatefulSet, whose pods are restarted and replaced for as long as the controller exists; a pod or a Job may set it"

// validateControllerPodTemplateAt refuses, with or without an environment
// policy, what the pod template of a Deployment, ReplicaSet,
// ReplicationController, DaemonSet or StatefulSet may not hold: what a pod
// authored through a kind component may not (validateAuthoredPodSpecAt), with
// its images held to level (go-kure/launcher#1644), and activeDeadlineSeconds,
// which the API server's validation of each of them forbids, as cnpg-pooler
// refuses it on its template. The API's other value rules, restartPolicy among
// them, are left to the API server.
func validateControllerPodTemplateAt(t *corev1.PodTemplateSpec, level oam.ImageReferenceLevel) error {
	if err := validateAuthoredPodSpecAt("template.spec.", &t.Spec, false, level); err != nil {
		return err
	}
	if t.Spec.ActiveDeadlineSeconds != nil {
		return errors.New("template.spec." + controllerActiveDeadlineReason)
	}
	return nil
}

// podTemplateAppLabels returns the labels of the pods a controller component
// creates: the authored template labels and the `app` label every workload
// kind gives its pods (appLabels), which launcher's traits and Services select
// on. The map is the caller's own; authored is not written.
//
// An authored `app` with another value is refused: kept, the component's
// NetworkPolicies and a Service fronting it would select no pod of it, and
// overwritten, an authored selector on that label would stop matching the
// template. An authored `app` with the component's value is the label itself.
func podTemplateAppLabels(component string, authored map[string]string) (map[string]string, error) {
	return podTemplateAppLabelsAt("template", component, authored)
}

// podTemplateAppLabelsAt is podTemplateAppLabels for a pod template that sits
// at the path template in the component's properties: the refusal names
// template.metadata.labels.app under it.
func podTemplateAppLabelsAt(template, component string, authored map[string]string) (map[string]string, error) {
	want := appLabels(component)
	if got, ok := authored["app"]; ok && got != want["app"] {
		return nil, errors.Errorf("%s.metadata.labels.app: %q is not the `app` label of component %q (%q): launcher sets that label on the component's pods, and its traits and Services select them by it; remove the label, or write that value", template, got, component, want["app"])
	}
	maps.Copy(want, authored)
	return want, nil
}

// refuseSelectorAgainstAppLabel refuses a label selector that matches the
// authored template labels and stops matching once the `app` label is added:
// one that requires `app` to be absent or to have another value. The
// controller would be refused by the API server for a label the author did not
// write. A selector that does not match the authored labels either is the API
// server's to refuse. One that cannot be read as a selector at all (an unknown
// operator, a key or value that is no label) cannot be compared, and is
// refused with the reason apimachinery gives.
func refuseSelectorAgainstAppLabel(component string, selector *metav1.LabelSelector, authored, labelled map[string]string) error {
	sel, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		return errors.Wrap(err, "selector")
	}
	if !sel.Matches(labels.Set(authored)) || sel.Matches(labels.Set(labelled)) {
		return nil
	}
	return errors.Errorf("selector: rules out the label `app: %s`, which launcher sets on the pods of component %q, so the selector would not match the pod template; select on other labels", labelled["app"], component)
}
