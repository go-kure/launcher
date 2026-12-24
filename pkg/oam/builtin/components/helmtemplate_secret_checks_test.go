package components_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
	"github.com/go-kure/launcher/pkg/oam/builtin/traits"
)

// What reads a chart's objects after the render, under secretValues
// (go-kure/launcher#1784): a trait's refusal, the in-document collision check
// and the forced-volume warnings, through a real chart and the real traits.

// hscToken stands for a sensitive value the chart builds names and fields from.
const hscToken = "s3cr3t-sentinel"

// hscValue is the template expression of the value, "plain" without it.
const hscValue = `{{ .Values.token | default "plain" }}`

// hscWorkload is a workload of kind named name, whose pod spec ends in pod and
// whose spec ends in spec.
func hscWorkload(kind, name, pod, spec string) string {
	return "apiVersion: apps/v1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n" +
		"spec:\n  selector:\n    matchLabels:\n      app: web\n  template:\n    metadata:\n      labels:\n        app: web\n" +
		"    spec:\n" + pod + spec
}

const (
	hscImage     = "          image: registry.example/team/app:1.2.3\n"
	hscContainer = "      containers:\n        - name: app\n" + hscImage
)

// hscComponent is a helmtemplate component of the chart at url, with the token in
// secretValues when secret is set and in values otherwise: the render is the same.
func hscComponent(name, url string, secret bool, traitList ...oam.Trait) oam.Component {
	key := "values"
	if secret {
		key = "secretValues"
	}
	return oam.Component{
		Name: name,
		Type: "helmtemplate",
		Properties: map[string]any{
			"chart":   "testchart",
			"version": "0.1.0",
			"source":  map[string]any{"url": url},
			key:       map[string]any{"token": hscToken},
		},
		Traits: traitList,
	}
}

// hscGenerate transforms components with the built-in traits and generates every
// application once.
func hscGenerate(t *testing.T, comps ...oam.Component) (*oam.Transformer, []oam.GeneratedApplication, error) {
	t.Helper()
	tr := oam.NewTransformer(
		map[string]oam.ComponentHandler{"helmtemplate": &components.HelmTemplateHandler{}},
		map[string]oam.TraitHandler{
			"configmap":        &traits.ConfigMapHandler{},
			"external-secret":  &traits.ExternalSecretHandler{},
			"security-context": &traits.SecurityContextHandler{},
			"topology-spread":  &traits.TopologySpreadHandler{},
		})
	cluster, err := tr.Transform(&oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "shop"},
		Spec:       oam.ApplicationSpec{Components: comps},
	}, oam.TransformContext{Classes: []oam.ClusterClass{{Name: "store", Type: "external-secrets.io/v1/ClusterSecretStore", Default: true}}})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	apps, err := oam.GenerateApplications(cluster)
	return tr, apps, err
}

func TestHelmTemplate_TraitRefusalWithholdsSecretValues(t *testing.T) {
	const withheld = `component "web": a trait refuses the manifests rendered with secretValues; the cause is withheld because it can quote a rendered object, which can repeat a sensitive value; render with placeholder values in values to read it`
	configMap := oam.Trait{Type: "configmap", Properties: map[string]any{"name": "cfg", "data": map[string]any{"k": "v"}, "mountPath": "/etc/cfg", "container": "app"}}
	externalSecret := oam.Trait{Type: "external-secret", Properties: map[string]any{
		"secretName": "creds", "store": "store",
		"data": []any{map[string]any{"secretKey": "k"}}, "mountPath": "/etc/cfg", "container": "app",
	}}
	securityContext := oam.Trait{Type: "security-context", Properties: map[string]any{"psaLevel": "baseline", "runAsUser": 1000}}
	mounted := hscContainer + "          volumeMounts:\n            - name: " + hscValue + "\n              mountPath: /etc/cfg\n" +
		"      volumes:\n        - name: " + hscValue + "\n          emptyDir: {}\n"
	claim := func(name string) string {
		return "  serviceName: web\n  volumeClaimTemplates:\n    - metadata:\n        name: " + name + "\n" +
			"      spec:\n        accessModes: [ReadWriteOnce]\n        resources:\n          requests:\n            storage: 1Gi\n"
	}

	for _, tc := range []struct {
		name     string
		template string
		trait    oam.Trait
		// quoted is what the refusal says of the chart's object when no value is
		// sensitive.
		quoted string
	}{
		{
			name:     "configmap, claim template",
			template: hscWorkload("StatefulSet", hscValue, hscContainer, claim("cfg")),
			trait:    configMap,
			quoted:   `claim template of StatefulSet "` + hscToken + `"`,
		},
		{
			name:     "external-secret, claim template",
			template: hscWorkload("StatefulSet", hscValue, hscContainer, claim("creds")),
			trait:    externalSecret,
			quoted:   `claim template of StatefulSet "` + hscToken + `"`,
		},
		{
			name:     "configmap, volume of the trait's name",
			template: hscWorkload("Deployment", "web", hscContainer+"      volumes:\n        - name: cfg\n          emptyDir: {}\n", ""),
			trait:    configMap,
			// Nothing of the chart's is quoted: the refusal is withheld all the same.
			quoted: `volume "cfg" already exists on the workload`,
		},
		{
			name:     "configmap, mount path",
			template: hscWorkload("Deployment", "web", mounted, ""),
			trait:    configMap,
			quoted:   `is already used by volume "` + hscToken + `"`,
		},
		{
			name:     "external-secret, mount path",
			template: hscWorkload("Deployment", "web", mounted, ""),
			trait:    externalSecret,
			quoted:   `is already used by volume "` + hscToken + `"`,
		},
		{
			name: "configmap, block device path",
			template: hscWorkload("Deployment", "web", hscContainer+"          volumeDevices:\n            - name: "+hscValue+"\n              devicePath: /etc/cfg\n"+
				"      volumes:\n        - name: "+hscValue+"\n          persistentVolumeClaim:\n            claimName: data\n", ""),
			trait:  configMap,
			quoted: `devicePath of block volume "` + hscToken + `"`,
		},
		{
			name:     "security-context, workload name",
			template: hscWorkload("Deployment", hscValue, "      securityContext:\n        runAsUser: 2000\n"+hscContainer, ""),
			trait:    securityContext,
			quoted:   `Deployment "` + hscToken + `", pod: runAsUser`,
		},
		{
			name:     "security-context, container name",
			template: hscWorkload("Deployment", "web", "      containers:\n        - name: "+hscValue+"\n"+hscImage+"          securityContext:\n            runAsUser: 2000\n", ""),
			trait:    securityContext,
			quoted:   `container "` + hscToken + `"`,
		},
		{
			name:     "security-context, level check",
			template: hscWorkload("Deployment", "web", "      securityContext:\n        seLinuxOptions:\n          type: "+hscValue+"\n"+hscContainer, ""),
			trait:    securityContext,
			quoted:   `seLinuxOptions.type: ` + hscToken,
		},
		{
			name: "topology-spread",
			template: hscWorkload("Deployment", hscValue, hscContainer+"      topologySpreadConstraints:\n        - maxSkew: 1\n          topologyKey: kubernetes.io/hostname\n"+
				"          whenUnsatisfiable: ScheduleAnyway\n          labelSelector:\n            matchLabels:\n              app: web\n", ""),
			trait:  oam.Trait{Type: "topology-spread"},
			quoted: `Deployment "` + hscToken + `" already carries 1 topologySpreadConstraints`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url := startMinimalHelmChartServer(t, "testchart", "0.1.0", map[string]string{"workload.yaml": tc.template})

			t.Run("secretValues", func(t *testing.T) {
				_, _, err := hscGenerate(t, hscComponent("web", url, true, tc.trait))
				if err == nil || err.Error() != withheld {
					t.Errorf("err = %v, want %q", err, withheld)
				}
			})

			t.Run("no secretValues", func(t *testing.T) {
				_, _, err := hscGenerate(t, hscComponent("web", url, false, tc.trait))
				if err == nil || !strings.Contains(err.Error(), tc.quoted) || strings.Contains(err.Error(), "withheld") {
					t.Errorf("err = %v, want the refusal as it came, saying %q", err, tc.quoted)
				}
			})
		})
	}
}

// Two components render one ConfigMap named after the value.
func TestHelmTemplate_CollisionWithholdsSecretValues(t *testing.T) {
	url := startMinimalHelmChartServer(t, "testchart", "0.1.0", map[string]string{
		"cm.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + hscValue + "\ndata:\n  k: v\n",
	})
	check := func(t *testing.T, secret bool) error {
		t.Helper()
		_, apps, err := hscGenerate(t, hscComponent("one", url, secret), hscComponent("two", url, secret))
		if err != nil {
			t.Fatalf("GenerateApplications: %v", err)
		}
		return oam.CheckInDocumentCollisions(apps)
	}

	t.Run("secretValues", func(t *testing.T) {
		const want = `generated-object collision: a generated object is generated more than once; its name and producers are withheld because they can repeat a sensitive value of component "one" or component "two" (render with placeholder values in values to read them); rename one so that each object has one producer`
		err := check(t, true)
		if err == nil || err.Error() != want {
			t.Errorf("err = %v, want %q", err, want)
		}
		var refusal *oam.GeneratedObjectCollisionError
		if !errors.As(err, &refusal) || !errors.Is(err, oam.ErrGeneratedObjectCollision) {
			t.Fatalf("err = %T, want a *oam.GeneratedObjectCollisionError", err)
		}
		if len(refusal.Collisions) != 1 || refusal.Collisions[0].Name != "" || refusal.Collisions[0].Producers != nil {
			t.Errorf("collisions = %+v, want one with nothing of the object", refusal.Collisions)
		}
	})

	t.Run("no secretValues", func(t *testing.T) {
		const want = `generated-object collision: ConfigMap "default/` + hscToken + `" is generated by both component "one" and component "two"; rename one so that each object has one producer`
		if err := check(t, false); err == nil || err.Error() != want {
			t.Errorf("err = %v, want %q", err, want)
		}
	})
}

// A claim the chart annotates for force, named after the value.
func TestHelmTemplate_ForcedVolumeWarningWithholdsSecretValues(t *testing.T) {
	url := startMinimalHelmChartServer(t, "testchart", "0.1.0", map[string]string{
		"pvc.yaml": "apiVersion: v1\nkind: PersistentVolumeClaim\nmetadata:\n  name: " + hscValue + "\n  annotations:\n    kustomize.toolkit.fluxcd.io/force: enabled\n" +
			"spec:\n  accessModes: [ReadWriteOnce]\n  resources:\n    requests:\n      storage: 1Gi\n",
	})
	warnings := func(t *testing.T, secret bool) []string {
		t.Helper()
		tr, apps, err := hscGenerate(t, hscComponent("web", url, secret))
		if err != nil {
			t.Fatalf("GenerateApplications: %v", err)
		}
		var got []string
		tr.SetWarningHandler(func(w string) { got = append(got, w) })
		tr.WarnForcedVolumes(apps)
		return got
	}

	t.Run("secretValues", func(t *testing.T) {
		const want = `a PersistentVolumeClaim of component "web" is force-applied or to be: an update to an immutable field can delete and recreate it and lose its data; its name is withheld because it can repeat a sensitive value`
		if got := warnings(t, true); len(got) != 1 || got[0] != want {
			t.Errorf("warnings = %q, want %q", got, want)
		}
	})

	t.Run("no secretValues", func(t *testing.T) {
		got := warnings(t, false)
		if len(got) != 1 || !strings.HasPrefix(got[0], `PersistentVolumeClaim default/`+hscToken+` (component "web") is force-applied`) {
			t.Errorf("warnings = %q, want the claim named", got)
		}
	})
}
