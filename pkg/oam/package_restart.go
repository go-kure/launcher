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
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/errors"
)

// Restart on change (go-kure/launcher#2078, docs/kurel/design.md §8.4): the pod
// template of a Deployment, StatefulSet or DaemonSet that reads a ConfigMap or
// Secret of the same build carries a checksum of its content, so a changed
// value changes the template and the pods restart. A service account token
// Secret is the exception: the cluster fills it. The caller is the package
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
// listed.
type UnrestartedSecret struct {
	SecretName string
	// Workloads are the Deployments, StatefulSets, DaemonSets, Pods,
	// ReplicaSets and ReplicationControllers that read the Secret and do not
	// restart, empty when launcher reads none. A Job or CronJob that reads it
	// is in RestartReport.ReadsEachRun.
	Workloads []WorkloadRef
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
	// name is the object's own name, from which its annotation key is built.
	name     string
	checksum string
	withheld bool
}

// restartObject is one object of the build, as Flux applies it.
type restartObject struct {
	object  client.Object
	written map[string]any
	// entry is where the application holds the object, or the list it is a
	// member of; root is the JSON form of what it holds, and written is root or
	// a member map of it.
	entry           *client.Object
	root            map[string]any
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
// Secret of apps that the template reads, a service account token Secret
// excepted, and reports what a change does not restart. declared are the Secrets
// of the `secret` traits.
//
// It changes apps, so it runs after every check of them and before they are
// encoded: a typed workload gets the annotation on itself, and an entry written
// as it stands, or a list, that gets one is replaced by an unstructured copy
// (annotate). References are matched by name: the caller has held apps to one namespace
// (CheckPackageObjects). It refuses a template that already holds an annotation
// it would write, and a template where two objects need one key, and then
// changes nothing; no refusal quotes what an object holds.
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
		// The cluster fills a service account token, so the build does not know
		// its content.
		if o.kind == "Secret" && o.written["type"] == string(corev1.SecretTypeServiceAccountToken) {
			continue
		}
		sum, err := contentChecksum(o.kind, o.written)
		if err != nil {
			return RestartReport{}, errors.Errorf("component %q: %s: its content cannot be encoded for its checksum", o.component, o.where(o.contentWithheld()))
		}
		name := o.object.GetName()
		built[contentRef{o.kind, name}] = builtContent{name, sum, o.contentWithheld()}
	}

	// The Secrets to report, each with the readers a change does not restart.
	unrestarted := map[string][]WorkloadRef{}
	for _, secret := range declared {
		if _, written := built[contentRef{"Secret", secret.SecretName}]; !written {
			unrestarted[secret.SecretName] = nil
		}
	}
	type stamp struct {
		object restartObject
		add    map[string]string
	}
	var stamps []stamp
	var eachRun []WorkloadRef
	var refusals []error
	for _, o := range objects {
		path, stamped, runs := podSpecPath(o.group, o.kind)
		if path == nil {
			continue
		}
		reads := podReads(nested(o.written, path...))
		ref := WorkloadRef{Kind: o.kind, Name: o.object.GetName()}
		if runs && len(reads) > 0 {
			eachRun = append(eachRun, ref)
		}
		// OnDelete keeps the pods until somebody deletes them.
		restarts := stamped && nested(o.written, "spec", "updateStrategy")["type"] != string(appsv1.OnDeleteStatefulSetStrategyType)
		for _, read := range reads {
			// A Job or CronJob reads the content at each run: ReadsEachRun
			// names it.
			if read.kind != "Secret" || runs {
				continue
			}
			if _, written := built[read]; written && restarts {
				continue
			}
			unrestarted[read.name] = append(unrestarted[read.name], ref)
		}
		if !stamped {
			continue
		}
		add, err := templateChecksums(o, path, reads, built)
		if err != nil {
			refusals = append(refusals, err)
		} else if len(add) > 0 {
			stamps = append(stamps, stamp{o, add})
		}
	}
	if err := stderrors.Join(refusals...); err != nil {
		return RestartReport{}, err
	}
	for _, s := range stamps {
		annotate(s.object, s.add)
	}

	report := RestartReport{ReadsEachRun: sortedWorkloads(eachRun)}
	for _, name := range slices.Sorted(maps.Keys(unrestarted)) {
		report.UnrestartedSecrets = append(report.UnrestartedSecrets, UnrestartedSecret{SecretName: name, Workloads: sortedWorkloads(unrestarted[name])})
	}
	return report, nil
}

func sortedWorkloads(refs []WorkloadRef) []WorkloadRef {
	slices.SortFunc(refs, func(a, b WorkloadRef) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Name, b.Name))
	})
	return slices.Compact(refs)
}

// restartObjects returns the objects of apps that Flux applies: a list stands
// for its members, and what kustomize's build drops is left out
// (keyedObjects). Each is read from a copy of the JSON its entry is written as,
// which shares nothing with apps. An object whose kind cannot be told is none
// the pass reads.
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
			read := *entry
			var written map[string]any
			data, err := json.Marshal(read)
			if err == nil {
				written, err = decodeWritten(data)
			}
			if err != nil {
				o := restartObject{object: read, kind: read.GetObjectKind().GroupVersionKind().Kind, position: positions[component]}
				return nil, errors.Errorf("component %q: %s cannot be encoded", component, o.where(withheld()))
			}
			_, list := written["items"]
			if _, asItStands := read.(*unstructured.Unstructured); asItStands || list {
				read = &unstructured.Unstructured{Object: written}
			}
			for _, obj := range keyedObjects(read) {
				gvk, ok := objectGroupVersionKind(obj)
				if !ok {
					continue
				}
				o := restartObject{object: obj, written: written, entry: entry, root: written, component: component, group: gvk.Group, kind: gvk.Kind, position: positions[component], contentWithheld: withheld}
				if member, ok := obj.(*unstructured.Unstructured); ok {
					o.written = member.Object
				}
				out = append(out, o)
			}
		}
	}
	return out, nil
}

// decodeWritten decodes the JSON an object is written as, each number kept as
// the literal it is.
func decodeWritten(data []byte) (map[string]any, error) {
	var written map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&written); err != nil {
		return nil, errors.Wrap(err, "decoding the object")
	}
	return written, nil
}

// podSpecPath returns where an object of the kind holds its pod spec, nil for a
// kind that is not read. stamped says its controller replaces the pods when the
// template changes, runs that each run reads the content anew.
func podSpecPath(group, kind string) (path []string, stamped, runs bool) {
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
// projected volume, `optional` ones too. A volume counts whether or not a
// container of spec mounts it: a container injected later may. An image pull
// secret and a volume driver's secret reference are not content a pod reads.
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

// templateChecksums returns the annotations that o's pod template gets: a
// checksum of everything in built that reads names. path is where o holds its
// pod spec.
func templateChecksums(o restartObject, path []string, reads []contentRef, built map[contentRef]builtContent) (map[string]string, error) {
	present := nested(o.written, append(slices.Clone(path[:len(path)-1]), "metadata", "annotations")...)
	type owner struct {
		contentRef
		withheld bool
	}
	add := map[string]string{}
	owners := map[string]owner{}
	for _, read := range reads {
		content, ok := built[read]
		if !ok {
			continue
		}
		named := content.withheld
		part := content.name
		other := contentRef{"ConfigMap", read.name}
		if read.kind == "ConfigMap" {
			other.kind = "Secret"
		}
		if second, both := built[other]; both && slices.Contains(reads, other) {
			part = map[string]string{"ConfigMap": "configmap.", "Secret": "secret."}[read.kind] + content.name
			// The prefix tells that both have the name.
			named = named || second.withheld
		}
		withheld := o.contentWithheld() || named
		key := restartAnnotationPrefix + ShortenName(part, ShortenLimitLabel)
		if first, taken := owners[key]; taken {
			if withheld || first.withheld {
				return nil, errors.Errorf("component %q: %s: two objects its pod template reads need one checksum annotation; their names are withheld", o.component, o.where(o.contentWithheld()))
			}
			return nil, errors.Errorf("component %q: %s: %s %q and %s %q both need the annotation %q on its pod template; rename one", o.component, o.where(false), first.kind, first.name, read.kind, read.name, key)
		}
		if _, set := present[key]; set {
			if withheld {
				return nil, errors.Errorf("component %q: %s already has a checksum annotation that a package build writes; remove it (the key is withheld)", o.component, o.where(o.contentWithheld()))
			}
			return nil, errors.Errorf("component %q: %s: its pod template already has the annotation %q, which a package build writes for %s %q; remove it", o.component, o.where(false), key, read.kind, read.name)
		}
		owners[key] = owner{read, named}
		add[key] = content.checksum
	}
	return add, nil
}

// annotate adds add to the pod template of a Deployment, StatefulSet or
// DaemonSet. A typed one is changed itself, its annotations copied first so no
// other object that shares the map changes. Any other entry is replaced by an
// unstructured copy in which only the maps and lists on the way to the
// annotation are new: every other value is the one the application holds, but
// for a typed value on that way, which its written form replaces.
func annotate(o restartObject, add map[string]string) {
	merged := func(held map[string]string) map[string]string {
		out := maps.Clone(add)
		maps.Copy(out, held)
		return out
	}
	switch t := (*o.entry).(type) {
	case *appsv1.Deployment:
		t.Spec.Template.Annotations = merged(t.Spec.Template.Annotations)
	case *appsv1.StatefulSet:
		t.Spec.Template.Annotations = merged(t.Spec.Template.Annotations)
	case *appsv1.DaemonSet:
		t.Spec.Template.Annotations = merged(t.Spec.Template.Annotations)
	default:
		var held any = t
		if u, ok := t.(*unstructured.Unstructured); ok {
			held = u.Object
		}
		out, found := annotated(held, o.root, o.written, add)
		if m, ok := out.(map[string]any); ok && found {
			*o.entry = &unstructured.Unstructured{Object: m}
		}
	}
}

// annotated returns held with add on the pod template of target, and true, where
// target is written itself or a member, at any depth, of the list written is.
// written is the JSON form of held, and stands for it where held is no map.
func annotated(held any, written, target map[string]any, add map[string]string) (any, bool) {
	if sameMap(written, target) {
		return withEntries(held, written, []string{"spec", "template", "metadata", "annotations"}, add), true
	}
	m, ok := held.(map[string]any)
	if !ok {
		m = written
	}
	items, _ := written["items"].([]any)
	list := heldItems(m["items"], items)
	for i, item := range items {
		member, ok := item.(map[string]any)
		if !ok || i >= len(list) {
			continue
		}
		if with, found := annotated(list[i], member, target, add); found {
			list[i] = with
			out := maps.Clone(m)
			out["items"] = list
			return out, true
		}
	}
	return held, false
}

// heldItems returns a new slice of the members held holds, or of written where
// held is a slice of another type.
func heldItems(held any, written []any) []any {
	switch items := held.(type) {
	case []any:
		return slices.Clone(items)
	case []map[string]any:
		out := make([]any, len(items))
		for i := range items {
			out[i] = items[i]
		}
		return out
	}
	return slices.Clone(written)
}

// withEntries returns held with add among the entries at path, copying only the
// maps on the way. written is the JSON form of held, and stands for it where
// held is no map; a value that is written as no map is left for the API server
// to refuse.
func withEntries(held, written any, path []string, add map[string]string) any {
	w, ok := written.(map[string]any)
	if !ok && written != nil {
		return held
	}
	m, ok := held.(map[string]any)
	if !ok {
		m = w
	}
	out := map[string]any{}
	maps.Copy(out, m)
	if len(path) > 0 {
		key, rest := path[0], path[1:]
		out[key] = withEntries(m[key], w[key], rest, add)
		return out
	}
	for key, value := range add {
		out[key] = value
	}
	return out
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
	// put copies the map at from. A null stays one: a key set to null is not a
	// key with an empty value.
	put := func(into map[string]any, from string, as func(string) string) {
		for key, value := range nested(written, from) {
			if text, ok := value.(string); ok {
				value = as(text)
			}
			into[key] = value
		}
	}
	text := func(s string) string { return s }
	encoded := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	// base64 text is written one way, however the object spells it.
	canonical := func(s string) string {
		decoded, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return s
		}
		return base64.StdEncoding.EncodeToString(decoded)
	}
	if kind == "Secret" {
		put(content.Data, "data", canonical)
		put(content.Data, "stringData", encoded)
	} else {
		put(content.Data, "data", text)
		put(content.BinaryData, "binaryData", canonical)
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
