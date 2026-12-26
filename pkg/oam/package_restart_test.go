package oam

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	kureio "github.com/go-kure/kure/pkg/io"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

// The expected checksums are of these two texts, byte for byte: what
// restartConfigMap and restartSecret hold.
var (
	restartConfigMapSum = sha256Hex(`{"binaryData":{"b":"AAE="},"data":{"a":"1","h":"<&>"}}`)
	restartSecretSum    = sha256Hex(`{"binaryData":{},"data":{"p":"aHVudGVyMg=="}}`)
)

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func restartApps(objects ...client.Object) []GeneratedApplication {
	app := GeneratedApplication{Name: "web"}
	for i := range objects {
		app.Objects = append(app.Objects, &objects[i])
	}
	return []GeneratedApplication{app}
}

func restartConfigMap(name string) *corev1.ConfigMap {
	return &corev1.ConfigMap{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "ConfigMap"},
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Data:       map[string]string{"a": "1", "h": "<&>"},
		BinaryData: map[string][]byte{"b": {0, 1}},
	}
}

func restartSecret(name string) *corev1.Secret {
	return &corev1.Secret{
		TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"},
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Data:       map[string][]byte{"p": []byte("hunter2")},
	}
}

func restartDeployment(name string, spec corev1.PodSpec) *appsv1.Deployment {
	return &appsv1.Deployment{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: spec}},
	}
}

func envFromConfigMap(name string) corev1.EnvFromSource {
	return corev1.EnvFromSource{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}
}

func envFromSecret(name string) corev1.EnvFromSource {
	return corev1.EnvFromSource{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: name}}}
}

func readingSpec(sources ...corev1.EnvFromSource) corev1.PodSpec {
	return corev1.PodSpec{Containers: []corev1.Container{{Name: "c", EnvFrom: sources}}}
}

func mustRestart(t *testing.T, apps []GeneratedApplication, declared ...RequiredSecret) RestartReport {
	t.Helper()
	report, err := SetRestartChecksums(apps, declared)
	if err != nil {
		t.Fatalf("SetRestartChecksums: %v", err)
	}
	return report
}

func TestSetRestartChecksums_Values(t *testing.T) {
	d := restartDeployment("web", readingSpec(envFromConfigMap("settings"), envFromSecret("login")))
	mustRestart(t, restartApps(d, restartConfigMap("settings"), restartSecret("login")))
	want := map[string]string{"checksum/settings": restartConfigMapSum, "checksum/login": restartSecretSum}
	if got := d.Spec.Template.Annotations; !maps.Equal(got, want) {
		t.Errorf("annotations = %v, want %v", got, want)
	}
}

// Every form that reads content counts, `optional` ones too; a reference that
// only serves the kubelet or a volume driver does not.
func TestSetRestartChecksums_References(t *testing.T) {
	ref := func(name string) corev1.LocalObjectReference { return corev1.LocalObjectReference{Name: name} }
	optional := true
	spec := corev1.PodSpec{
		InitContainers: []corev1.Container{{Name: "i", EnvFrom: []corev1.EnvFromSource{envFromConfigMap("init-cm")}}},
		Containers: []corev1.Container{{
			Name:    "c",
			EnvFrom: []corev1.EnvFromSource{envFromConfigMap("envfrom-cm"), envFromSecret("envfrom-s")},
			Env: []corev1.EnvVar{
				{Name: "A", ValueFrom: &corev1.EnvVarSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{LocalObjectReference: ref("env-cm"), Key: "a"}}},
				{Name: "B", ValueFrom: &corev1.EnvVarSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: ref("env-s"), Key: "p", Optional: &optional}}},
			},
		}},
		Volumes: []corev1.Volume{
			{Name: "a", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: ref("vol-cm")}}},
			{Name: "b", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: "vol-s"}}},
			{Name: "c", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{Sources: []corev1.VolumeProjection{
				{ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: ref("proj-cm")}},
				{Secret: &corev1.SecretProjection{LocalObjectReference: ref("proj-s")}},
			}}}},
			{Name: "d", VolumeSource: corev1.VolumeSource{CSI: &corev1.CSIVolumeSource{Driver: "d", NodePublishSecretRef: &corev1.LocalObjectReference{Name: "driver-s"}}}},
		},
		ImagePullSecrets: []corev1.LocalObjectReference{ref("pull-s")},
	}
	d := restartDeployment("web", spec)
	objects := []client.Object{d}
	for _, name := range []string{"init-cm", "envfrom-cm", "env-cm", "vol-cm", "proj-cm"} {
		objects = append(objects, restartConfigMap(name))
	}
	for _, name := range []string{"envfrom-s", "env-s", "vol-s", "proj-s", "driver-s", "pull-s"} {
		objects = append(objects, restartSecret(name))
	}
	report := mustRestart(t, restartApps(objects...))

	want := []string{
		"checksum/env-cm", "checksum/env-s", "checksum/envfrom-cm", "checksum/envfrom-s", "checksum/init-cm",
		"checksum/proj-cm", "checksum/proj-s", "checksum/vol-cm", "checksum/vol-s",
	}
	if got := slices.Sorted(maps.Keys(d.Spec.Template.Annotations)); !slices.Equal(got, want) {
		t.Errorf("annotations = %q, want %q", got, want)
	}
	if len(report.UnrestartedSecrets) != 0 || len(report.ReadsEachRun) != 0 {
		t.Errorf("report = %+v, want it empty", report)
	}
}

func TestSetRestartChecksums_Report(t *testing.T) {
	spec := readingSpec(envFromSecret("db"), envFromConfigMap("settings"))
	job := &batchv1.Job{TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"}, ObjectMeta: metav1.ObjectMeta{Name: "migrate"}}
	job.Spec.Template.Spec = readingSpec(envFromSecret("db"), envFromSecret("job-only"), envFromConfigMap("settings"))
	cron := &batchv1.CronJob{TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "CronJob"}, ObjectMeta: metav1.ObjectMeta{Name: "nightly"}}
	cron.Spec.JobTemplate.Spec.Template.Spec = readingSpec(envFromConfigMap("elsewhere"))
	pod := &corev1.Pod{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Pod"}, ObjectMeta: metav1.ObjectMeta{Name: "one"}, Spec: readingSpec(envFromSecret("login"))}
	d := restartDeployment("web", spec)
	login := restartDeployment("auth", readingSpec(envFromSecret("login")))

	report := mustRestart(t, restartApps(job, d, cron, pod, login, restartConfigMap("settings"), restartSecret("login")),
		RequiredSecret{SecretName: "unread"}, RequiredSecret{SecretName: "db"})

	want := []UnrestartedSecret{
		// The Job is in ReadsEachRun, not here.
		{SecretName: "db", Workloads: []WorkloadRef{{"Deployment", "web"}}},
		// The build writes login: the Deployment restarts, the Pod does not.
		{SecretName: "login", Workloads: []WorkloadRef{{"Pod", "one"}}},
		{SecretName: "unread"},
	}
	if !slices.EqualFunc(report.UnrestartedSecrets, want, func(a, b UnrestartedSecret) bool {
		return a.SecretName == b.SecretName && slices.Equal(a.Workloads, b.Workloads)
	}) {
		t.Errorf("unrestarted = %+v, want %+v", report.UnrestartedSecrets, want)
	}
	if want := []WorkloadRef{{"CronJob", "nightly"}, {"Job", "migrate"}}; !slices.Equal(report.ReadsEachRun, want) {
		t.Errorf("reads each run = %+v, want %+v", report.ReadsEachRun, want)
	}
	if job.Spec.Template.Annotations != nil || cron.Spec.JobTemplate.Spec.Template.Annotations != nil || pod.Annotations != nil {
		t.Error("a Job, a CronJob or a Pod got an annotation")
	}
}

func restartUnstructured(t *testing.T, text string) *unstructured.Unstructured {
	t.Helper()
	u := &unstructured.Unstructured{}
	if err := yaml.Unmarshal([]byte(text), &u.Object); err != nil {
		t.Fatal(err)
	}
	return u
}

// An object written as it stands is read like a typed one, and no value a typed
// decoder would refuse stops the build.
func TestSetRestartChecksums_Unstructured(t *testing.T) {
	d := restartUnstructured(t, `
apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  replicas: "3"
  template:
    spec:
      containers:
        - name: c
          env: [{name: N, value: 1}]
          ports: [{containerPort: 8080}]
          resources: {limits: {cpu: 1, memory: 1.5}}
          readinessProbe: {httpGet: {port: 8080}}
          envFrom: [{configMapRef: {name: settings}}, {secretRef: {name: login}}]
`)
	// Go numbers as a handler may leave them.
	d.Object["spec"].(map[string]any)["revisionHistoryLimit"] = int(2)
	secret := restartUnstructured(t, "apiVersion: v1\nkind: Secret\nmetadata: {name: login}\ndata: {p: b3RoZXI=}\nstringData: {p: hunter2}\n")
	cm := restartUnstructured(t, "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: settings}\ndata: {h: '<&>', a: '1'}\nbinaryData: {b: AAE=}\n")
	apps := restartApps(d, cm, secret)
	mustRestart(t, apps)

	stamped, ok := (*apps[0].Objects[0]).(*unstructured.Unstructured)
	if !ok {
		t.Fatalf("the entry is a %T", *apps[0].Objects[0])
	}
	got, _, err := unstructured.NestedStringMap(stamped.Object, "spec", "template", "metadata", "annotations")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"checksum/settings": restartConfigMapSum, "checksum/login": restartSecretSum}
	if !maps.Equal(got, want) {
		t.Errorf("annotations = %v, want %v", got, want)
	}
}

// A list's members are what Flux applies.
func TestSetRestartChecksums_ListMember(t *testing.T) {
	list := restartUnstructured(t, `
apiVersion: v1
kind: List
items:
  - apiVersion: apps/v1
    kind: Deployment
    metadata: {name: web}
    spec:
      template:
        spec:
          containers: [{name: c, envFrom: [{configMapRef: {name: settings}}]}]
`)
	apps := restartApps(list, restartConfigMap("settings"))
	mustRestart(t, apps)
	out, err := kureio.EncodeObjectsToYAML(apps[0].Objects[:1])
	if err != nil {
		t.Fatal(err)
	}
	if want := "checksum/settings: " + restartConfigMapSum; !strings.Contains(string(out), want) {
		t.Errorf("the output lacks %q:\n%s", want, out)
	}
}

func TestSetRestartChecksums_Keys(t *testing.T) {
	long := "settings-of-a-component-with-a-name-that-is-longer-than-a-label-can-be"
	d := restartDeployment("web", readingSpec(envFromConfigMap(long), envFromConfigMap("same"), envFromSecret("same")))
	mustRestart(t, restartApps(d, restartConfigMap(long), restartConfigMap("same"), restartSecret("same")))
	want := map[string]string{
		"checksum/" + ShortenName(long, 63): restartConfigMapSum,
		"checksum/configmap.same":           restartConfigMapSum,
		"checksum/secret.same":              restartSecretSum,
	}
	if got := d.Spec.Template.Annotations; !maps.Equal(got, want) {
		t.Errorf("annotations = %v, want %v", got, want)
	}

	d = restartDeployment("web", readingSpec(envFromConfigMap("configmap.same"), envFromConfigMap("same"), envFromSecret("same")))
	_, err := SetRestartChecksums(restartApps(d, restartConfigMap("configmap.same"), restartConfigMap("same"), restartSecret("same")), nil)
	if err == nil || !strings.Contains(err.Error(), `"checksum/configmap.same"`) {
		t.Errorf("err = %v, want the refusal of two objects under one key", err)
	}
}

// Two workloads that share one annotations map each get their own keys.
func TestSetRestartChecksums_SharedAnnotations(t *testing.T) {
	shared := map[string]string{"team": "a"}
	one := restartDeployment("one", readingSpec(envFromConfigMap("first")))
	two := restartDeployment("two", readingSpec(envFromConfigMap("second")))
	one.Spec.Template.Annotations, two.Spec.Template.Annotations = shared, shared
	mustRestart(t, restartApps(one, two, restartConfigMap("first"), restartConfigMap("second")))
	if len(one.Spec.Template.Annotations) != 2 || len(two.Spec.Template.Annotations) != 2 || len(shared) != 1 {
		t.Errorf("one = %v, two = %v, shared = %v", one.Spec.Template.Annotations, two.Spec.Template.Annotations, shared)
	}
}

const restartReader = `apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    spec:
      containers: [{name: c, envFrom: [{configMapRef: {name: settings}}, {secretRef: {name: db}}]}]
`

// A list is read in the form it is written in, so items of any Go type count,
// and an envelope is not itself an object.
func TestSetRestartChecksums_ListForms(t *testing.T) {
	member := restartUnstructured(t, restartReader)
	typed := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "List", "items": []map[string]any{member.Object},
	}}
	envelope := restartUnstructured(t, "apiVersion: v1\nkind: Secret\nmetadata: {name: db}\nitems: []\n")
	apps := restartApps(typed, envelope, restartConfigMap("settings"))
	report := mustRestart(t, apps)

	out, err := kureio.EncodeObjectsToYAML(apps[0].Objects[:1])
	if err != nil {
		t.Fatal(err)
	}
	if want := "checksum/settings: " + restartConfigMapSum; !strings.Contains(string(out), want) {
		t.Errorf("the output lacks %q:\n%s", want, out)
	}
	if strings.Contains(string(out), "checksum/db") {
		t.Errorf("a list envelope was read as a Secret:\n%s", out)
	}
	if len(report.UnrestartedSecrets) != 1 || report.UnrestartedSecrets[0].SecretName != "db" {
		t.Errorf("unrestarted = %+v, want db", report.UnrestartedSecrets)
	}
}

// Kustomize leaves a local-config object out, so it is no content of the build.
func TestSetRestartChecksums_LocalConfig(t *testing.T) {
	local := restartConfigMap("settings")
	local.Annotations = map[string]string{"config.kubernetes.io/local-config": "true"}
	local.Data = map[string]string{"a": "never applied"}
	d := restartDeployment("web", readingSpec(envFromConfigMap("settings")))
	mustRestart(t, restartApps(d, restartConfigMap("settings"), local))
	if got := d.Spec.Template.Annotations["checksum/settings"]; got != restartConfigMapSum {
		t.Errorf("checksum = %q, want that of the applied ConfigMap", got)
	}
}

// Whatever Go values an object written as it stands holds, stamping it keeps them.
func TestSetRestartChecksums_KeepsWhatItHolds(t *testing.T) {
	d := restartUnstructured(t, "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\n")
	d.Object["spec"] = appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{
		ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"team": "ops"}},
		Spec:       readingSpec(envFromConfigMap("settings")),
	}}
	apps := restartApps(d, restartConfigMap("settings"))
	mustRestart(t, apps)
	out, err := kureio.EncodeObjectsToYAML(apps[0].Objects[:1])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"team: ops", "checksum/settings: " + restartConfigMapSum, "name: c"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("the output lacks %q:\n%s", want, out)
		}
	}
}

// A stamped object holds the very values the application holds, and the
// application's own maps are not written to.
func TestSetRestartChecksums_KeepsValues(t *testing.T) {
	d := restartUnstructured(t, restartReader)
	spec := d.Object["spec"].(map[string]any)
	values := map[string]any{
		"replicas": int(2),
		"digits":   json.Number("9223372036854775809"),
		"unsigned": uint64(18446744073709551615),
		"ratio":    1.5,
		"large":    1e20,
		"rounded":  json.Number("9223372036854776000"),
		"huge":     json.Number("1e400"),
	}
	maps.Copy(spec, values)
	apps := restartApps(d, restartConfigMap("settings"))
	mustRestart(t, apps)

	stamped, ok := (*apps[0].Objects[0]).(*unstructured.Unstructured)
	if !ok || stamped == d {
		t.Fatalf("the entry is not a stamped copy: %T", *apps[0].Objects[0])
	}
	got := stamped.Object["spec"].(map[string]any)
	for key, want := range values {
		if got[key] != want {
			t.Errorf("%s = %T %v, want %T %v", key, got[key], got[key], want, want)
		}
	}
	if _, has := nested(d.Object, "spec", "template")["metadata"]; has {
		t.Error("the application's own object was written to")
	}
}

// Each member of a list, a nested list's too, gets its annotation, and the rest
// of the list is what the application holds.
func TestSetRestartChecksums_ListMembers(t *testing.T) {
	one, two := restartUnstructured(t, restartReader), restartUnstructured(t, restartReader)
	two.Object["metadata"].(map[string]any)["name"] = "api"
	two.Object["spec"].(map[string]any)["replicas"] = int(2)
	inner := map[string]any{"apiVersion": "v1", "kind": "List", "items": []any{two.Object}}
	list := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "List", "items": []any{one.Object, inner}}}
	apps := restartApps(list, restartConfigMap("settings"))
	mustRestart(t, apps)

	items := (*apps[0].Objects[0]).(*unstructured.Unstructured).Object["items"].([]any)
	first := items[0].(map[string]any)
	second := items[1].(map[string]any)["items"].([]any)[0].(map[string]any)
	for _, member := range []map[string]any{first, second} {
		if got := nested(member, "spec", "template", "metadata", "annotations")["checksum/settings"]; got != restartConfigMapSum {
			t.Errorf("annotation = %v, want %v", got, restartConfigMapSum)
		}
	}
	if got := second["spec"].(map[string]any)["replicas"]; got != int(2) {
		t.Errorf("replicas = %T %v, want the int the application holds", got, got)
	}
	for _, own := range []*unstructured.Unstructured{one, two} {
		if _, has := nested(own.Object, "spec", "template")["metadata"]; has {
			t.Error("the application's own member was written to")
		}
	}
}

// A refusal leaves every object as it was.
func TestSetRestartChecksums_RefusalChangesNothing(t *testing.T) {
	first := restartDeployment("first", readingSpec(envFromConfigMap("settings")))
	second := restartDeployment("second", readingSpec(envFromConfigMap("settings")))
	second.Spec.Template.Annotations = map[string]string{"checksum/settings": "written-by-hand"}
	if _, err := SetRestartChecksums(restartApps(first, second, restartConfigMap("settings")), nil); err == nil {
		t.Fatal("want a refusal")
	}
	if first.Spec.Template.Annotations != nil {
		t.Errorf("a refused call stamped %v", first.Spec.Template.Annotations)
	}
}

// Two objects under one key: the first one's name is withheld with its
// component's output.
func TestSetRestartChecksums_WithheldFirstOwner(t *testing.T) {
	d := restartDeployment("web", readingSpec(envFromConfigMap("configmap.same"), envFromConfigMap("same"), envFromSecret("same")))
	public := restartApps(d, restartConfigMap("same"), restartSecret("same"))
	withheld := restartApps(restartConfigMap("configmap.same"))
	withheld[0].Name, withheld[0].sensitive = "vault", restartSensitive{}
	_, err := SetRestartChecksums(append(public, withheld...), nil)
	if err == nil {
		t.Fatal("want the refusal of two objects under one key")
	}
	if strings.Contains(err.Error(), "configmap.same") {
		t.Errorf("a withheld output's name is quoted: %v", err)
	}
}

// A null is not an empty value: client-side apply removes a key set to null.
func TestSetRestartChecksums_Null(t *testing.T) {
	for kind, source := range map[string]corev1.EnvFromSource{"ConfigMap": envFromConfigMap("settings"), "Secret": envFromSecret("settings")} {
		sum := func(value string) string {
			held := restartUnstructured(t, "apiVersion: v1\nkind: "+kind+"\nmetadata: {name: settings}\ndata: {p: "+value+"}\n")
			d := restartDeployment("web", readingSpec(source))
			mustRestart(t, restartApps(d, held))
			return d.Spec.Template.Annotations["checksum/settings"]
		}
		if empty, none := sum(`""`), sum("null"); empty == none {
			t.Errorf("%s: an empty value and a null give the same checksum %q", kind, empty)
		}
	}
}

// The prefix of a key tells that a ConfigMap and a Secret share a name, so it is
// withheld with either of the two.
func TestSetRestartChecksums_WithheldSharedName(t *testing.T) {
	d := restartDeployment("web", readingSpec(envFromConfigMap("db"), envFromSecret("db")))
	d.Spec.Template.Annotations = map[string]string{"checksum/configmap.db": "written-by-hand"}
	public := restartApps(d, restartConfigMap("db"))
	withheld := restartApps(restartSecret("db"))
	withheld[0].Name, withheld[0].sensitive = "vault", restartSensitive{}
	_, err := SetRestartChecksums(append(public, withheld...), nil)
	if err == nil {
		t.Fatal("want the refusal of the authored key")
	}
	if strings.Contains(err.Error(), "db") {
		t.Errorf("a withheld output's name is quoted: %v", err)
	}
}

// What the build writes but does not fill, and what a controller does not roll.
func TestSetRestartChecksums_NotRestarted(t *testing.T) {
	// The cluster fills a service account token.
	token := restartSecret("token")
	token.Type, token.Data = corev1.SecretTypeServiceAccountToken, nil
	d := restartDeployment("web", readingSpec(envFromSecret("token"), envFromSecret("login")))
	// OnDelete keeps the pods until somebody deletes them.
	set := &appsv1.StatefulSet{TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "StatefulSet"}, ObjectMeta: metav1.ObjectMeta{Name: "db"}}
	set.Spec.UpdateStrategy.Type = appsv1.OnDeleteStatefulSetStrategyType
	set.Spec.Template.Spec = readingSpec(envFromSecret("login"))

	// login is declared too: the build writes it, so it is no Secret to fill.
	report := mustRestart(t, restartApps(d, set, token, restartSecret("login")), RequiredSecret{SecretName: "login"})

	want := []UnrestartedSecret{
		{SecretName: "login", Workloads: []WorkloadRef{{"StatefulSet", "db"}}},
		{SecretName: "token", Workloads: []WorkloadRef{{"Deployment", "web"}}},
	}
	if !slices.EqualFunc(report.UnrestartedSecrets, want, func(a, b UnrestartedSecret) bool {
		return a.SecretName == b.SecretName && slices.Equal(a.Workloads, b.Workloads)
	}) {
		t.Errorf("unrestarted = %+v, want %+v", report.UnrestartedSecrets, want)
	}
	if _, has := d.Spec.Template.Annotations["checksum/token"]; has {
		t.Error("a token the cluster fills got a checksum")
	}
	if set.Spec.Template.Annotations["checksum/login"] != restartSecretSum {
		t.Errorf("the StatefulSet's template = %v, want the checksum all the same", set.Spec.Template.Annotations)
	}
}

type restartSensitive struct{}

func (restartSensitive) RenderWithoutSensitiveValues() ([]client.Object, bool) { return nil, true }

// An author's own key is refused, and the refusal quotes no content.
func TestSetRestartChecksums_AuthoredKey(t *testing.T) {
	build := func() []GeneratedApplication {
		d := restartDeployment("web", readingSpec(envFromSecret("login")))
		d.Spec.Template.Annotations = map[string]string{"checksum/login": "written-by-hand", "checksum/other": "kept"}
		return restartApps(d, restartSecret("login"))
	}
	_, err := SetRestartChecksums(build(), nil)
	if err == nil || !strings.Contains(err.Error(), `component "web": Deployment "web"`) || !strings.Contains(err.Error(), `"checksum/login"`) {
		t.Fatalf("err = %v, want the refusal naming the workload and the key", err)
	}
	if strings.Contains(err.Error(), "written-by-hand") || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the refusal quotes content: %v", err)
	}

	apps := build()
	apps[0].sensitive = restartSensitive{}
	_, err = SetRestartChecksums(apps, nil)
	if err == nil || !strings.Contains(err.Error(), "object 1 of its output") {
		t.Fatalf("err = %v, want the object named by its position", err)
	}
	if strings.Contains(err.Error(), "login") {
		t.Errorf("a withheld output's names are quoted: %v", err)
	}
}
