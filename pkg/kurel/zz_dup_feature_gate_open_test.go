package kurel

import (
	"fmt"
	"slices"
	"strings"
)

// indentLines prefixes every non-empty line of s with n spaces.
func indentLines(s string, n int) string {
	pad := strings.Repeat(" ", n)
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString(pad + line + "\n")
	}
	return b.String()
}

// The cnpg-pooler kind takes a pod template under `template` too, decoded into the
// CloudNativePG pod template type (go-kure/launcher#1321). openGateCaseKinds adds it to
// the kinds a case runs on, and podTemplateGateKinds adds it to the kinds that take a
// pod template, which are the only open schemas a pod spec's own fields
// (hostnameOverride, resources) can be authored under. The pod kind declares them as
// typed gated properties of its own.
var (
	openGateCaseKinds    = append(slices.Clone(openGateKinds), "cnpg-pooler")
	podTemplateGateKinds = append(slices.Clone(templateKinds), "cnpg-pooler")
)

// openGateDoc is an Application with one component of the given kind whose pod spec
// is spec, and the prefix the kind puts before a pod spec field's path ("" for pod,
// "template.spec." for the kinds that take a pod template).
func openGateDoc(kind, spec string) (doc, prefix string) {
	var props string
	switch kind {
	case "pod":
		props = indentLines(spec, 8)
	case "podtemplate", "job":
		props = "        template:\n          spec:\n" + indentLines(spec, 12)
		prefix = "template.spec."
	case "cronjob":
		props = "        schedule: \"0 2 * * *\"\n        jobTemplate:\n          spec:\n            template:\n              spec:\n" + indentLines(spec, 16)
		prefix = "jobTemplate.spec.template.spec."
	case "replicaset", "deployment", "daemonset", "statefulset":
		props = "        selector:\n          matchLabels:\n            tier: web\n" +
			"        template:\n          metadata:\n            labels:\n              tier: web\n          spec:\n" + indentLines(spec, 12)
		prefix = "template.spec."
	case "replicationcontroller":
		props = "        selector:\n          tier: web\n" +
			"        template:\n          metadata:\n            labels:\n              tier: web\n          spec:\n" + indentLines(spec, 12)
		prefix = "template.spec."
	case "cnpg-pooler":
		props = "        cluster:\n          name: db\n        pgbouncer: {}\n" +
			"        template:\n          spec:\n" + indentLines(spec, 12)
		prefix = "template.spec."
	default:
		panic("openGateDoc: unknown kind " + kind)
	}
	doc = fmt.Sprintf(`apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: gates
  namespace: default
spec:
  components:
    - name: web
      type: %s
      properties:
%s`, kind, props)
	return doc, prefix
}

// openGateKinds are the component types whose containers or pod template are open
// schemas. pod takes a PodSpec's fields at its top level; the others take them under
// template.spec, and a cronjob under jobTemplate.spec.template.spec.
var openGateKinds = []string{"pod", "podtemplate", "replicaset", "replicationcontroller", "deployment", "daemonset", "statefulset", "job", "cronjob"}

var templateKinds = []string{"podtemplate", "replicaset", "replicationcontroller", "deployment", "daemonset", "statefulset", "job"}
