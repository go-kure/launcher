package oam

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	appsv1 "k8s.io/api/apps/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// Restart on change (go-kure/launcher#2078, docs/kurel/design.md §8.4): the pod
// template of a Deployment, StatefulSet or DaemonSet that reads a ConfigMap or
// Secret of the same build carries a checksum of its content, so a changed
// value changes the template and the pods restart. The caller is the package
// build's Build.
//
// An object is read from the JSON it is written as, so a typed object and one
// written as it stands are read alike, and no value a typed decoder would
// refuse stops a build.

// restartAnnotationPrefix is what every checksum annotation starts with.
const restartAnnotationPrefix = "checksum/"

// WorkloadRef names one workload of a build.
type WorkloadRef struct{ Kind, Name string }

// UnrestartedSecret is a Secret whose change restarts no pod of the workloads
// listed. Workloads is empty when launcher reads no workload that names it.
type UnrestartedSecret struct {
	SecretName string
	Workloads  []WorkloadRef
}

// RestartReport says what a change to a ConfigMap or Secret does not restart.
type RestartReport struct {
	// UnrestartedSecrets are sorted by name, their workloads by kind and name.
	UnrestartedSecrets []UnrestartedSecret
	// ReadsEachRun are the Jobs and CronJobs that read a ConfigMap or Secret,
	// sorted by kind and name: each run reads the current content.
	ReadsEachRun []WorkloadRef
}

// contentRef names a ConfigMap or a Secret.
type contentRef struct{ kind, name string }

// builtContent is one ConfigMap or Secret the build writes.
type builtContent struct {
	checksum string
	withheld bool
}

// restartObject is one object of the build, as Flux applies it.
type restartObject struct {
	object          client.Object
	written         map[string]any
	component       string
	group, kind     string
	position        int
	contentWithheld func() bool
}

// where names the object in a refusal: by its position alone where the
// component's output is withheld.
func (o restartObject) where(withheld bool) string {
	if withheld {
		return fmt.Sprintf("object %d of its output", o.position)
	}
	return fmt.Sprintf("%s %q", o.kind, o.object.GetName())
}

// SetRestartChecksums writes a `checksum/<name>` annotation on the pod template
// of each Deployment, StatefulSet and DaemonSet of apps for every ConfigMap and
// Secret of apps that the template reads, and reports what a change does not
// restart. declared are the Secrets filled outside the build.
//
// It changes the objects of apps, so it runs after every check of them and
// before they are encoded. References are matched by name: the caller has held
// apps to one namespace (CheckPackageObjects). It refuses a template that
// already holds an annotation it would write, and a template where two objects
// need one key; no refusal quotes what an object holds.
//
// Not read, so neither restarted nor reported: a custom resource, a
// PodTemplate, and any kind but Deployment, StatefulSet, DaemonSet, Job,
// CronJob, Pod, ReplicaSet and ReplicationController.
func SetRestartChecksums(apps []GeneratedApplication, declared []RequiredSecret) (RestartReport, error) {
	objects, err := restartObjects(apps)
	if err != nil {
		return RestartReport{}, err
	}
	built := map[contentRef]builtContent{}
	for _, o := range objects {
		if o.group != "" || (o.kind != "ConfigMap" && o.kind != "Secret") {
			continue
		}
		sum, err := contentChecksum(o.kind, o.written)
		if err != nil {
			return RestartReport{}, errors.Errorf("component %q: %s: its content cannot be encoded for its checksum", o.component, o.where(o.contentWithheld()))
		}
		built[contentRef{o.kind, o.object.GetName()}] = builtContent{sum, o.contentWithheld()}
	}

	// The Secrets to report, and by name the readers a change does not restart.
	listed := map[string]bool{}
	for _, secret := range declared {
		listed[secret.SecretName] = true
	}
	readers := map[string][]WorkloadRef{}
	var eachRun []WorkloadRef
	var refusals []error
	for _, o := range objects {
		path, rolls, runs := podSpecPath(o.group, o.kind)
		if path == nil {
			continue
		}
		reads := podReads(nested(o.written, path...))
		ref := WorkloadRef{Kind: o.kind, Name: o.object.GetName()}
		if runs && len(reads) > 0 {
			eachRun = append(eachRun, ref)
		}
		for _, read := range reads {
			// A Secret the build writes restarts what rolls, by its annotation,
			// and a Job reads it anew.
			if _, written := built[read]; read.kind != "Secret" || written && (rolls || runs) {
				continue
			}
			readers[read.name] = append(readers[read.name], ref)
			// A Job alone does not list a Secret: ReadsEachRun names the Job.
			if !runs {
				listed[read.name] = true
			}
		}
		if rolls {
			if err := stampChecksums(o, path, reads, built); err != nil {
				refusals = append(refusals, err)
			}
		}
	}
	if err := stderrors.Join(refusals...); err != nil {
		return RestartReport{}, err
	}

	report := RestartReport{ReadsEachRun: sortedWorkloads(eachRun)}
	for _, name := range slices.Sorted(maps.Keys(listed)) {
		report.UnrestartedSecrets = append(report.UnrestartedSecrets, UnrestartedSecret{SecretName: name, Workloads: sortedWorkloads(readers[name])})
	}
	return report, nil
}

func sortedWorkloads(refs []WorkloadRef) []WorkloadRef {
	slices.SortFunc(refs, func(a, b WorkloadRef) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
	return slices.Compact(refs)
}

// restartObjects returns every object of apps as Flux applies it: a list by
// itself and its members. An entry's kind that cannot be told is no kind the
// pass reads.
func restartObjects(apps []GeneratedApplication) ([]restartObject, error) {
	var out []restartObject
	positions := map[string]int{}
	for _, app := range apps {
		component := app.componentOrName()
		withheld := sync.OnceValue(func() bool {
			if app.sensitive == nil {
				return false
			}
			_, sensitive := app.sensitive.RenderWithoutSensitiveValues()
			return sensitive
		})
		for _, entry := range app.Objects {
			positions[component]++
			if entry == nil || isNullValue(*entry) {
				continue
			}
			for _, obj := range AppliedSelfAndMembers(*entry) {
				gvk, ok := objectGroupVersionKind(obj)
				if !ok {
					continue
				}
				o := restartObject{object: obj, component: component, group: gvk.Group, kind: gvk.Kind, position: positions[component], contentWithheld: withheld}
				data, err := json.Marshal(obj)
				if err == nil {
					err = json.Unmarshal(data, &o.written)
				}
				if err != nil {
					return nil, errors.Errorf("component %q: %s cannot be encoded", component, o.where(withheld()))
				}
				out = append(out, o)
			}
		}
	}
	return out, nil
}

// podSpecPath returns where an object of the kind holds its pod spec, nil for a
// kind that is not read. rolls says its controller replaces the pods when the
// template changes, runs that each run reads the content anew.
func podSpecPath(group, kind string) (path []string, rolls, runs bool) {
	template := []string{"spec", "template", "spec"}
	switch group + "/" + kind {
	case "apps/Deployment", "apps/StatefulSet", "apps/DaemonSet":
		return template, true, false
	case "apps/ReplicaSet", "/ReplicationController":
		return template, false, false
	case "batch/Job":
		return template, false, true
	case "batch/CronJob":
		return []string{"spec", "jobTemplate", "spec", "template", "spec"}, false, true
	case "/Pod":
		return []string{"spec"}, false, false
	}
	return nil, false, false
}

// nested returns the map at path in m, nil where there is none.
func nested(m map[string]any, path ...string) map[string]any {
	for _, key := range path {
		m, _ = m[key].(map[string]any)
	}
	return m
}

// each calls f on every map of the list at m[key].
func each(m map[string]any, key string, f func(map[string]any)) {
	list, _ := m[key].([]any)
	for _, item := range list {
		if entry, ok := item.(map[string]any); ok {
			f(entry)
		}
	}
}

// podReads returns the ConfigMaps and Secrets whose content the pods of spec
// read, each once: through envFrom, env.valueFrom and a configMap, secret or
// projected volume, `optional` ones too. An image pull secret and a volume
// driver's secret reference are not content a pod reads.
func podReads(spec map[string]any) []contentRef {
	var out []contentRef
	add := func(kind string, source map[string]any, key string) {
		if name, ok := source[key].(string); ok && name != "" && !slices.Contains(out, contentRef{kind, name}) {
			out = append(out, contentRef{kind, name})
		}
	}
	container := func(c map[string]any) {
		each(c, "envFrom", func(from map[string]any) {
			add("ConfigMap", nested(from, "configMapRef"), "name")
			add("Secret", nested(from, "secretRef"), "name")
		})
		each(c, "env", func(env map[string]any) {
			add("ConfigMap", nested(env, "valueFrom", "configMapKeyRef"), "name")
			add("Secret", nested(env, "valueFrom", "secretKeyRef"), "name")
		})
	}
	each(spec, "initContainers", container)
	each(spec, "containers", container)
	each(spec, "volumes", func(volume map[string]any) {
		add("ConfigMap", nested(volume, "configMap"), "name")
		add("Secret", nested(volume, "secret"), "secretName")
		each(nested(volume, "projected"), "sources", func(source map[string]any) {
			add("ConfigMap", nested(source, "configMap"), "name")
			add("Secret", nested(source, "secret"), "name")
		})
	})
	return out
}

// stampChecksums writes on the pod template of o a checksum of everything in
// built that reads names. path is where o holds its pod spec.
func stampChecksums(o restartObject, path []string, reads []contentRef, built map[contentRef]builtContent) error {
	present := nested(o.written, append(slices.Clone(path[:len(path)-1]), "metadata", "annotations")...)
	add := map[string]string{}
	owners := map[string]contentRef{}
	for _, read := range reads {
		content, ok := built[read]
		if !ok {
			continue
		}
		withheld := o.contentWithheld() || content.withheld
		part := read.name
		other := contentRef{"ConfigMap", read.name}
		if read.kind == "ConfigMap" {
			other.kind = "Secret"
		}
		if _, both := built[other]; both && slices.Contains(reads, other) {
			part = map[string]string{"ConfigMap": "configmap.", "Secret": "secret."}[read.kind] + read.name
		}
		key := restartAnnotationPrefix + ShortenName(part, ShortenLimitLabel)
		if first, taken := owners[key]; taken {
			if withheld {
				return errors.Errorf("component %q: %s: two objects its pod template reads need one checksum annotation; their names are withheld", o.component, o.where(true))
			}
			return errors.Errorf("component %q: %s: %s %q and %s %q both need the annotation %q on its pod template; rename one", o.component, o.where(false), first.kind, first.name, read.kind, read.name, key)
		}
		if _, set := present[key]; set {
			if withheld {
				return errors.Errorf("component %q: %s already has a checksum annotation that a package build writes; remove it (the key is withheld)", o.component, o.where(true))
			}
			return errors.Errorf("component %q: %s: its pod template already has the annotation %q, which a package build writes for %s %q; remove it", o.component, o.where(false), key, read.kind, read.name)
		}
		owners[key] = read
		add[key] = content.checksum
	}
	if len(add) == 0 {
		return nil
	}
	annotate(o.object, add)
	return nil
}

// annotate adds add to the pod template of a Deployment, StatefulSet or
// DaemonSet. Every map it writes to is copied first, so no other object that
// shares one changes.
func annotate(object client.Object, add map[string]string) {
	merged := func(held map[string]string) map[string]string {
		out := maps.Clone(add)
		maps.Copy(out, held)
		return out
	}
	switch o := object.(type) {
	case *appsv1.Deployment:
		o.Spec.Template.Annotations = merged(o.Spec.Template.Annotations)
	case *appsv1.StatefulSet:
		o.Spec.Template.Annotations = merged(o.Spec.Template.Annotations)
	case *appsv1.DaemonSet:
		o.Spec.Template.Annotations = merged(o.Spec.Template.Annotations)
	case *unstructured.Unstructured:
		// A list shares a member's map with its items, so the member's map is
		// written to and every map below it is copied.
		cloned := func(m map[string]any, key string) map[string]any {
			held, _ := m[key].(map[string]any)
			out := maps.Clone(held)
			if out == nil {
				out = map[string]any{}
			}
			m[key] = out
			return out
		}
		annotations := cloned(cloned(cloned(cloned(o.Object, "spec"), "template"), "metadata"), "annotations")
		for key, value := range add {
			annotations[key] = value
		}
	}
}

// contentChecksum is the SHA-256 of compact JSON with sorted keys of what a
// ConfigMap or Secret holds: {"binaryData":{...},"data":{...}}. A ConfigMap's
// data is text and its binaryData base64. A Secret's data is base64, its
// stringData merged over it as the API server does.
func contentChecksum(kind string, written map[string]any) (string, error) {
	content := struct {
		BinaryData map[string]any `json:"binaryData"`
		Data       map[string]any `json:"data"`
	}{map[string]any{}, map[string]any{}}
	// base64 text is written one way, however the object spells it.
	canonical := func(into map[string]any, from string) {
		for key, value := range nested(written, from) {
			if text, ok := value.(string); ok {
				if decoded, err := base64.StdEncoding.DecodeString(text); err == nil {
					value = base64.StdEncoding.EncodeToString(decoded)
				}
			}
			into[key] = value
		}
	}
	if kind == "Secret" {
		canonical(content.Data, "data")
		for key, value := range nested(written, "stringData") {
			if text, ok := value.(string); ok {
				value = base64.StdEncoding.EncodeToString([]byte(text))
			}
			content.Data[key] = value
		}
	} else {
		maps.Copy(content.Data, nested(written, "data"))
		canonical(content.BinaryData, "binaryData")
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(content); err != nil {
		return "", errors.Wrap(err, "encoding the content")
	}
	sum := sha256.Sum256(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	return hex.EncodeToString(sum[:]), nil
}
