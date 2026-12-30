package kurel_test

import (
	"slices"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/kure/pkg/stack"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/netpol"
)

// These tests pin that a networkpolicy trait which would select no pod of its
// component refuses the build (go-kure/launcher#2276).

const (
	denyPolicy = `{ingress: []}`

	noPodRefusal       = `component "db" runs no pods, so the policy would select none`
	operatorRefusal    = `the policy would select no pod of component "db": an operator makes them`
	cannotTellRefusal  = `launcher cannot tell which labels the pods of component "db" carry`
	elsewhereRefusal   = `component "db" runs a release in namespace "elsewhere"`
	remoteRefusal      = `component "db" runs a release on another cluster`
	writeComponent     = `write a component of type "networkpolicy"`
	bothLabels         = `{gokure.dev/application: shop, gokure.dev/component: db}`
	oneLabel           = `{gokure.dev/component: db}`
	widgetObject       = `apiVersion: example.test/v1\nkind: Widget\nmetadata: {name: a, namespace: shop}\n`
	clusterSpec        = `storage: {size: 1Gi}`
	labelledCluster    = `{storage: {size: 1Gi}, inheritedMetadata: {labels: ` + bothLabels + `}}`
	vmClusterObject    = `apiVersion: operator.victoriametrics.com/v1beta1\nkind: VMCluster\nmetadata: {name: a}\nspec: {retentionPeriod: '1'}\n`
	clusterObject      = `apiVersion: postgresql.cnpg.io/v1\nkind: Cluster\nmetadata: {name: a, namespace: shop}\nspec: {instances: 1, storage: {size: 1Gi}}\n`
	elsewhereCluster   = `apiVersion: postgresql.cnpg.io/v1\nkind: Cluster\nmetadata: {name: b, namespace: elsewhere}\nspec: {instances: 1, storage: {size: 1Gi}, inheritedMetadata: {labels: {gokure.dev/application: shop, gokure.dev/component: db}}}\n`
	mariadbJob         = `mariaDbRef: {name: db}, storage: {volume: {emptyDir: {}}}`
	passthroughRawPods = `{object: {apiVersion: apps/v1, kind: Deployment, spec: {selector: {matchLabels: {app: raw}}, template: {metadata: {labels: {app: raw}}, spec: {containers: [{name: c, image: 'registry.example.test/raw:1'}]}}}}}`

	// A distributed object's agents and vmauth are parts of what it runs.
	zoneA = `zones: [{name: a}]`

	// A backup of volume snapshots runs no Job; one to a bucket runs one.
	snapshotBackup = `mariaDbRef: {name: db}, storage: {volumeSnapshot: {volumeSnapshotClassName: c}}`
	bucketStorage  = `s3: {bucket: b, endpoint: s3.example.test}`
	bucketBackup   = `mariaDbRef: {name: db}, storage: {` + bucketStorage + `}`
	podLabels      = `podMetadata: {labels: ` + bothLabels + `}`
)

// snapshotObject is a PhysicalBackup of volume snapshots that states both labels.
func snapshotObject(namespace string) string {
	return `apiVersion: k8s.mariadb.com/v1alpha1\nkind: PhysicalBackup\nmetadata: {name: p, namespace: ` + namespace +
		`}\nspec: {` + snapshotBackup + `, ` + podLabels + `}\n`
}

// netpolApp is an Application "shop" whose component "db", of type typ, carries
// a networkpolicy trait.
func netpolApp(typ, properties string) string {
	return `apiVersion: launcher.gokure.dev/v1alpha1
kind: Application
metadata:
  name: shop
  namespace: shop
spec:
  components:
    - name: db
      type: ` + typ + `
      properties: ` + properties + `
      traits:
        - type: networkpolicy
          properties: ` + denyPolicy + "\n"
}

// pairRule lowers a component of type pair to a webservice of the same name and
// a database beside it.
type pairRule struct{ database map[string]any }

func (pairRule) ComponentType() string { return "pair" }

func (r pairRule) LowerComponent(c *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{
		{Name: c.Name, Type: "webservice", Properties: map[string]any{"image": "registry.example.test/web:1", "port": 8080}, Traits: c.Traits},
		{Name: c.Name + "-data", Type: "cnpg-cluster", Properties: r.database},
	}}, nil
}

// goType is a consumer's component type that emits objects and implements no
// interface that says what they are.
type goType struct{ object client.Object }

func (goType) CanHandle(typ string) bool { return typ == "go-type" }

func (g goType) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return g, nil
}

func (g goType) Generate(*stack.Application) ([]*client.Object, error) {
	object := g.object.DeepCopyObject().(client.Object)
	return []*client.Object{&object}, nil
}

func TestNetworkPolicyTrait_SelectsNoPod(t *testing.T) {
	manifests := func(inline ...string) string { return `{inline: "` + strings.Join(inline, `---\n`) + `"}` }
	for _, tc := range []struct {
		name string
		typ  string
		spec string
		want string // "" builds
	}{
		{"a webservice", "webservice", `{image: "registry.example.test/web:1", port: 8080}`, ""},
		{"a deployment", "deployment", `{template: {spec: {containers: [{name: c, image: "registry.example.test/web:1"}]}}}`, ""},
		{"passthrough of a workload", "passthrough", passthroughRawPods, ""},
		{"manifests of a workload beside a custom resource", "manifests", manifests(workloadObject, widgetObject), ""},
		{"manifests of a release", "manifests", manifests(releaseObject("")), ""},
		{"a release", "helmrelease", `{` + helmReleaseChart + `}`, ""},
		{"a release with endpoints", "helmrelease", `{` + helmReleaseChart + `, ` + chartEndpoint + `}`, ""},
		{"a database that hands on both labels", "cnpg-cluster", labelledCluster, ""},
		{"a postgresql that hands on both labels", "postgresql", `{version: "16", storageSize: 1Gi, inheritedMetadata: {labels: ` + bothLabels + `}}`, ""},
		{"a mariadb that hands on both labels", "mariadb", `{storage: {size: 1Gi}, inheritMetadata: {labels: ` + bothLabels + `}}`, ""},
		// A sectioned kind takes no flag: beside a labelled part it is not seen.
		{"a VMCluster beside a workload", "manifests", manifests(workloadObject, vmClusterObject), ""},
		{"a database beside a workload", "manifests", manifests(workloadObject, clusterObject), ""},
		{"a database beside a custom resource", "manifests", manifests(clusterObject, widgetObject),
			`the policy would miss pods an operator makes for component "db"`},

		{"a postgresql", "postgresql", `{version: "16", storageSize: 1Gi}`, operatorRefusal},
		{"a database", "cnpg-cluster", `{` + clusterSpec + `}`, operatorRefusal},
		{"a database that hands on one label", "cnpg-cluster", `{storage: {size: 1Gi}, inheritedMetadata: {labels: ` + oneLabel + `}}`, operatorRefusal},
		{"a pooler", "cnpg-pooler", `{cluster: {name: other}, pgbouncer: {}}`, operatorRefusal},
		{"a mariadb", "mariadb", `{storage: {size: 1Gi}}`, operatorRefusal},
		{"a mariadb that labels its instance pods only", "mariadb", `{storage: {size: 1Gi}, podMetadata: {labels: ` + bothLabels + `}}`, cannotTellRefusal},
		{"a mariadb backup", "mariadb-backup", `{` + mariadbJob + `}`, operatorRefusal},
		{"a mariadb physical backup", "mariadb-physicalbackup", `{` + mariadbJob + `}`, operatorRefusal},
		{"a mariadb restore", "mariadb-restore", `{mariaDbRef: {name: db}, backupRef: {name: backup}}`, operatorRefusal},
		{"a mariadb sql job", "mariadb-sqljob", `{mariaDbRef: {name: db}, username: app, passwordSecretKeyRef: {name: s, key: password}, sql: SELECT 1}`, operatorRefusal},
		{"a mariadb backup that hands on both labels", "mariadb-backup", `{` + mariadbJob + `, podMetadata: {labels: ` + bothLabels + `}}`, ""},
		{"a vm anomaly", "vm-anomaly", `{reader: {datasourceURL: "http://vm.example:8428", samplingPeriod: 1m}, writer: {datasourceURL: "http://vm.example:8428"}}`, operatorRefusal},
		{"a database in another namespace", "manifests", manifests(workloadObject, elsewhereCluster), `Cluster/b is in namespace "elsewhere"`},
		{"a prometheus", "prometheus", `{serviceMonitorSelector: {matchLabels: {team: a}}, externalLabels: {cluster: a}}`, operatorRefusal},
		{"an alertmanager", "alertmanager", `{version: v0.28.1, replicas: 1}`, operatorRefusal},
		{"a thanos ruler", "thanosruler", `{queryEndpoints: ["dnssrv+_http._tcp.q.monitoring.svc"], externalLabels: {cluster: a}}`, operatorRefusal},
		{"a vm single", "vm-single", `{}`, operatorRefusal},
		{"a vl single", "vl-single", `{}`, operatorRefusal},
		// Their fields reach part of what the operator runs, or nothing launcher reads.
		{"a vm cluster", "vm-cluster", `{}`, cannotTellRefusal},
		{"a gateway", "gateway", `{gatewayClassName: public, listeners: [{name: http, port: 80, protocol: HTTP}]}`, cannotTellRefusal},

		{"oci", "oci", `{source: {url: "oci://registry.example.test/manifests/app"}, version: "0.3.0"}`, cannotTellRefusal},
		{"passthrough of a custom resource", "passthrough", `{object: {apiVersion: example.test/v1, kind: Widget}}`, cannotTellRefusal},
		{"manifests of a custom resource", "manifests", manifests(widgetObject), cannotTellRefusal},

		{"a configmap", "configmap", `{data: {a: b}}`, noPodRefusal},
		{"an image catalog", "cnpg-imagecatalog", `{images: [{image: "registry.example.test/pg:17.2", major: 17}]}`, noPodRefusal},
		{"a bucket", "garage-bucket", `{clusterRef: {name: garage}, globalAlias: app-data}`, noPodRefusal},
		// An endpoint does not make pods of a component that holds none.
		{"a service", "service", `{ports: [{port: 80}]}`, noPodRefusal},

		{"a release in another namespace", "helmrelease", `{` + helmReleaseChart + `, targetNamespace: elsewhere}`, elsewhereRefusal},
		{"a release on another cluster", "helmrelease", `{` + helmReleaseChart + `, kubeConfig: {secretRef: {name: remote}}}`, remoteRefusal},
		{"a release object in another namespace", "manifests", manifests(workloadObject, releaseObject(", targetNamespace: elsewhere")), elsewhereRefusal},

		{"a snapshot backup", "mariadb-physicalbackup", `{` + snapshotBackup + `}`, noPodRefusal},
		{"a snapshot backup that states both labels", "mariadb-physicalbackup", `{` + snapshotBackup + `, ` + podLabels + `}`, noPodRefusal},
		{"a bucket backup that hands on both labels", "mariadb-physicalbackup", `{` + bucketBackup + `, ` + podLabels + `}`, ""},
		{"a backup whose snapshot is null", "mariadb-physicalbackup",
			`{mariaDbRef: {name: db}, storage: {` + bucketStorage + `, volumeSnapshot: null}, ` + podLabels + `}`, ""},
		{"a snapshot backup beside a database", "manifests", manifests(clusterObject, snapshotObject("shop")), operatorRefusal},
		{"a snapshot backup elsewhere, beside a workload", "manifests", manifests(workloadObject, snapshotObject("elsewhere")), ""},

		// No field of a distributed object reaches all it runs.
		{"a vm distributed", "vm-distributed", `{` + zoneA + `}`, cannotTellRefusal},
		{"a vm distributed, labels on the common agents", "vm-distributed",
			`{` + zoneA + `, zoneCommon: {vmagent: {spec: {` + podLabels + `}}}}`, cannotTellRefusal},
		{"a vm distributed, labels on one zone's agent", "vm-distributed",
			`{zones: [{name: a, vmagent: {spec: {` + podLabels + `}}}, {name: b}]}`, cannotTellRefusal},
		{"a vm distributed, labels on a disabled vmauth", "vm-distributed",
			`{` + zoneA + `, vmauth: {enabled: false, spec: {` + podLabels + `}}}`, cannotTellRefusal},
		{"a vl distributed", "vl-distributed", `{` + zoneA + `}`, cannotTellRefusal},
		{"a vl distributed, labels on the common agents", "vl-distributed",
			`{` + zoneA + `, zoneCommon: {vlagent: {spec: {` + podLabels + `}}}}`, cannotTellRefusal},
		{"a vl distributed, labels on one zone's agent", "vl-distributed",
			`{zones: [{name: a, vlagent: {spec: {` + podLabels + `}}}, {name: b}]}`, cannotTellRefusal},
		{"a vl distributed, labels on a disabled vmauth", "vl-distributed",
			`{` + zoneA + `, vmauth: {enabled: false, spec: {` + podLabels + `}}}`, cannotTellRefusal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := transformPeers(t, kurel.NewBuiltinTransformer(), netpolApp(tc.typ, tc.spec), oam.TransformContext{})
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("err = %v, want it built", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("err = %v, want it to hold %q", err, tc.want)
			case tc.want != "" && !strings.Contains(err.Error(), `component "db" trait "networkpolicy"`):
				t.Errorf("err = %v, want the trait named", err)
			}
		})
	}
}

// What the refusal says to write, for the pods of each case.
func TestNetworkPolicyTrait_RefusalSaysWhatToWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		typ, spec string
		want      []string
	}{
		"an operator that hands labels on": {"cnpg-cluster", `{` + clusterSpec + `}`, []string{
			`"gokure.dev/application: shop"`, `"gokure.dev/component: db"`,
			"spec.inheritedMetadata.labels of its Cluster", writeComponent, "let the operator in"}},
		"an operator that does not": {"vm-cluster", `{}`, []string{writeComponent, "let an operator that manages them in"}},
		"cannot tell":               {"passthrough", `{object: {apiVersion: example.test/v1, kind: Widget}}`, []string{writeComponent}},
		"no pods":                   {"configmap", `{data: {a: b}}`, []string{"remove the trait", writeComponent}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := transformPeers(t, kurel.NewBuiltinTransformer(), netpolApp(tc.typ, tc.spec), oam.TransformContext{})
			for _, want := range tc.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("err = %v, want it to hold %q", err, want)
				}
			}
		})
	}
}

// A component of two parts builds when one is labelled, and warns where the
// policy misses the pods an operator makes for the other.
func TestNetworkPolicyTrait_MixedParts(t *testing.T) {
	labelled := map[string]any{"storage": map[string]any{"size": "1Gi"}, "inheritedMetadata": map[string]any{"labels": map[string]any{
		"gokure.dev/application": "shop", "gokure.dev/component": "db"}}}
	missed := `component "db" trait "networkpolicy": the policy misses pods an operator makes, which lack launcher's labels`
	for name, tc := range map[string]struct {
		database map[string]any
		want     []string
	}{
		"an operator's part":          {map[string]any{"storage": map[string]any{"size": "1Gi"}}, []string{missed}},
		"a part that hands labels on": {labelled, nil},
	} {
		t.Run(name, func(t *testing.T) {
			tr := kurel.NewBuiltinTransformer()
			tr.RegisterComponentLowering(pairRule{tc.database})
			var warnings []string
			tr.SetWarningHandler(func(line string) { warnings = append(warnings, line) })
			app, err := oam.ParseWithExtraTypes([]byte(netpolApp("pair", "{}")), nil, tr.LowerableTypes())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if _, err := tr.Transform(app, oam.TransformContext{}); err != nil {
				t.Fatalf("Transform: %v", err)
			}
			if !slices.Equal(warnings, tc.want) {
				t.Errorf("warnings = %q, want %q", warnings, tc.want)
			}
		})
	}
}

// A consumer's component type that says nothing of its objects is judged by
// what it emits.
func TestNetworkPolicyTrait_GoType(t *testing.T) {
	service := &corev1.Service{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Service"}}
	for name, tc := range map[string]struct {
		object   client.Object
		declares bool // an endpoint that selects app: chart
		want     string
	}{
		"a workload":                          {&appsv1.Deployment{TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"}}, false, ""},
		"a typed workload with no TypeMeta":   {&appsv1.Deployment{}, false, ""},
		"a typed workload with no apiVersion": {&appsv1.Deployment{TypeMeta: metav1.TypeMeta{Kind: "Deployment"}}, false, ""},
		"an unknown object":                   {unknownObject(), false, cannotTellRefusal},
		"a workload in another namespace": {&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: "elsewhere"}}, false,
			`Deployment/a is in namespace "elsewhere"`},
		// A declared selector does not say which labels pods launcher cannot read lack.
		"an unknown object with a declared endpoint": {unknownObject(), true, cannotTellRefusal},
		// An endpoint does not make pods of a component that holds none.
		"a Service with a declared endpoint": {service, true, noPodRefusal},
	} {
		t.Run(name, func(t *testing.T) {
			tr := kurel.NewBuiltinTransformer()
			var handler oam.ComponentHandler = goType{tc.object}
			if tc.declares {
				handler = endpointType{goType{tc.object}}
			}
			tr.RegisterComponent("go-type", handler)
			app, err := oam.ParseWithExtraTypes([]byte(netpolApp("configmap", "{}")), nil, tr.LowerableTypes())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			app.Spec.Components[0].Type = "go-type"
			_, err = tr.Transform(app, oam.TransformContext{})
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// endpointType is goType that declares an endpoint.
type endpointType struct{ goType }

func (e endpointType) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return e, nil
}

func (endpointType) Endpoints(*oam.Component) ([]netpol.Endpoint, error) {
	return renderedOnly{}.Endpoints(nil)
}

// renderedType is goType that hands its objects over as rendered ones.
type renderedType struct{ goType }

func (r renderedType) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return r, nil
}

func (r renderedType) RenderedObjects() (oam.RenderedObjects, bool, error) {
	objects, err := r.Generate(nil)
	return oam.RenderedObjects{Objects: objects}, true, err
}

// apartRule lowers an "apart" component into a part that carries the trait and a
// manifests part whose workload is in another namespace.
type apartRule struct{}

func (apartRule) ComponentType() string { return "apart" }

func (apartRule) LowerComponent(c *oam.Component, _ oam.LoweringContext) (oam.LoweringResult, error) {
	return oam.LoweringResult{Components: []oam.Component{
		{Name: c.Name, Type: "configmap", Properties: map[string]any{"data": map[string]any{"a": "b"}}, Traits: c.Traits},
		{Name: c.Name + "-work", Type: "manifests", Properties: map[string]any{"inline": "apiVersion: apps/v1\nkind: Deployment\n" +
			"metadata: {name: api, namespace: elsewhere}\nspec: {selector: {matchLabels: {a: b}}, " +
			"template: {metadata: {labels: {a: b}}, spec: {containers: [{name: a, image: \"registry.example.test/a:1\"}]}}}\n"}},
	}}, nil
}

// The check of the generated objects reads the typed workloads of the trait's own
// application alone, so any other workload elsewhere is refused here.
func TestNetworkPolicyTrait_RenderedElsewhere(t *testing.T) {
	raw := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "api", "namespace": "elsewhere"}}}
	for name, typ := range map[string]string{"an unstructured workload": "go-type", "a workload in another part": "apart"} {
		t.Run(name, func(t *testing.T) {
			tr := kurel.NewBuiltinTransformer()
			tr.RegisterComponent("go-type", renderedType{goType{raw}})
			tr.RegisterComponentLowering(apartRule{})
			app, err := oam.ParseWithExtraTypes([]byte(netpolApp("configmap", "{}")), nil, tr.LowerableTypes())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			app.Spec.Components[0].Type = typ
			if typ == "apart" {
				app.Spec.Components[0].Properties = nil
			}
			_, err = tr.Transform(app, oam.TransformContext{})
			if want := `Deployment/api is in namespace "elsewhere"`; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want it to hold %q", err, want)
			}
		})
	}
}

// countedType is a consumer's component type that counts how often it is asked
// about sensitive values, which may cost a render.
type countedType struct {
	objects []client.Object
	asked   *int
}

func (countedType) CanHandle(typ string) bool { return typ == "go-type" }

func (c countedType) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return c, nil
}

func (c countedType) Generate(*stack.Application) ([]*client.Object, error) {
	var objects []*client.Object
	for _, o := range c.objects {
		object := o.DeepCopyObject().(client.Object)
		objects = append(objects, &object)
	}
	return objects, nil
}

func (c countedType) RenderWithoutSensitiveValues() ([]client.Object, bool) {
	*c.asked++
	return nil, false
}

// The trait asks that only to word a refusal, so a check that passes adds none.
func TestNetworkPolicyTrait_NoRenderWhenItPasses(t *testing.T) {
	workload := &appsv1.Deployment{TypeMeta: metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"}}
	cluster := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "postgresql.cnpg.io/v1", "kind": "Cluster",
		"metadata": map[string]any{"name": "a"}, "spec": map[string]any{}}}
	for name, objects := range map[string][]client.Object{
		"a workload":                   {workload},
		"a workload beside a database": {workload, cluster},
	} {
		t.Run(name, func(t *testing.T) {
			asked := func(traits bool) int {
				count := 0
				tr := kurel.NewBuiltinTransformer()
				tr.RegisterComponent("go-type", countedType{objects, &count})
				app, err := oam.ParseWithExtraTypes([]byte(netpolApp("configmap", "{}")), nil, tr.LowerableTypes())
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				app.Spec.Components[0].Type = "go-type"
				if !traits {
					app.Spec.Components[0].Traits = nil
				}
				if _, err := tr.Transform(app, oam.TransformContext{}); err != nil {
					t.Fatalf("Transform: %v", err)
				}
				return count
			}
			if with, without := asked(true), asked(false); with != without {
				t.Errorf("asked %d times with the trait and %d without, want the same", with, without)
			}
		})
	}
}

// sensitiveType is goType whose objects a secret value took part in.
type sensitiveType struct{ goType }

func (s sensitiveType) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return s, nil
}

func (s sensitiveType) RenderedObjects() (oam.RenderedObjects, bool, error) {
	objects, err := s.Generate(nil)
	return oam.RenderedObjects{Objects: objects, Sensitive: true}, true, err
}

// keptType is goType that says by itself that a secret value takes part in it.
type keptType struct{ goType }

func (k keptType) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return k, nil
}

func (keptType) RenderWithoutSensitiveValues() ([]client.Object, bool) { return nil, true }

// A refusal of a sensitive source quotes nothing read from it.
func TestNetworkPolicyTrait_SensitiveSource(t *testing.T) {
	release := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "helm.toolkit.fluxcd.io/v2", "kind": "HelmRelease",
		"metadata": map[string]any{"name": "hidden"}, "spec": map[string]any{"targetNamespace": "hidden"}}}
	cluster := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "postgresql.cnpg.io/v1", "kind": "Cluster",
		"metadata": map[string]any{"name": "hidden"}, "spec": map[string]any{}}}
	workload := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": "hidden", "namespace": "hidden"}}}
	for name, handler := range map[string]oam.ComponentHandler{
		"a workload elsewhere":           sensitiveType{goType{workload}},
		"a release elsewhere":            sensitiveType{goType{release}},
		"an operator's":                  sensitiveType{goType{cluster}},
		"a release that renders nothing": keptType{goType{release}},
		"an operator's by its own word":  keptType{goType{cluster}},
	} {
		t.Run(name, func(t *testing.T) {
			tr := kurel.NewBuiltinTransformer()
			tr.RegisterComponent("go-type", handler)
			app, err := oam.ParseWithExtraTypes([]byte(netpolApp("configmap", "{}")), nil, tr.LowerableTypes())
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			app.Spec.Components[0].Type = "go-type"
			_, err = tr.Transform(app, oam.TransformContext{})
			if err == nil || !strings.Contains(err.Error(), `component "db"`) {
				t.Fatalf("err = %v, want the component refused", err)
			}
			for _, secret := range []string{"hidden", "Cluster", "Deployment", "inheritedMetadata"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("err = %v, want nothing of the source quoted (%q)", err, secret)
				}
			}
		})
	}
}

func unknownObject() client.Object {
	return &unstructured.Unstructured{Object: map[string]any{"apiVersion": "example.test/v1", "kind": "Widget", "metadata": map[string]any{"name": "a"}}}
}
