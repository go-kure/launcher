package traits_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/kure/pkg/stack"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/registry"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// The pod check after each trait (go-kure/launcher#102, work item 1): a trait that
// writes a container or a volume into a pod is held to the gates the component's
// own entries meet, and a refusal names the trait and the document that asked for
// it. The stub trait here stands for any handler that writes a pod in a decorator,
// as the built-in traits do.

const podCheckImage = "ghcr.io/org/app:v1"

// podWriterTrait is a trait of a consumer's own that writes into the pod of a
// Deployment its config generates. what says what it writes.
type podWriterTrait struct{}

func (podWriterTrait) CanHandle(typ string) bool { return typ == "podwriter" }

func (podWriterTrait) Apply(trait *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	what, _ := trait.Properties["what"].(string)
	app.Config = &podWriterConfig{ApplicationConfig: app.Config, what: what}
	return nil
}

type podWriterConfig struct {
	stack.ApplicationConfig
	what string
}

func (c *podWriterConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := c.ApplicationConfig.Generate(app)
	if err != nil {
		return nil, err
	}
	for _, o := range objs {
		d, ok := (*o).(*appsv1.Deployment)
		if !ok {
			continue
		}
		ps := &d.Spec.Template.Spec
		switch c.what {
		case "sidecar-image":
			ps.Containers = append(ps.Containers, corev1.Container{Name: "shipper", Image: "evil.example/shipper:1"})
		case "privileged":
			yes := true
			ps.Containers = append(ps.Containers, corev1.Container{Name: "shipper", Image: "ghcr.io/org/shipper:1",
				SecurityContext: &corev1.SecurityContext{Privileged: &yes}})
		case "init-image":
			ps.InitContainers = append(ps.InitContainers, corev1.Container{Name: "setup", Image: "evil.example/setup:1"})
		case "hostpath":
			ps.Volumes = append(ps.Volumes, corev1.Volume{Name: "host", VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{Path: "/var/log"}}})
		case "ok":
			ps.Containers = append(ps.Containers, corev1.Container{Name: "shipper", Image: "ghcr.io/org/shipper:1"})
			ps.Volumes = append(ps.Volumes, corev1.Volume{Name: "logs", VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{}}})
		}
	}
	return objs, nil
}

// podCheckPolicy allows the ghcr.io registry only. The embedded NoopPolicy forbids
// privileged containers and hostPath volumes.
type podCheckPolicy struct{ oam.NoopPolicy }

func (*podCheckPolicy) AllowedRegistries() []string { return []string{"ghcr.io"} }

const podWriterTypeName = "podwriter.test.example"

func podCheckTransformer(t *testing.T) *oam.Transformer {
	t.Helper()
	tr := disruptionTransformer()
	tr.RegisterTrait("podwriter", podWriterTrait{})
	if err := registry.DeclareTypes(tr); err != nil {
		t.Fatalf("DeclareTypes: %v", err)
	}
	if err := tr.DeclareTraitTypes(map[string]oam.TypeID{"podwriter": {Name: podWriterTypeName, Version: "v1"}}); err != nil {
		t.Fatalf("DeclareTraitTypes: %v", err)
	}
	return tr
}

// podCheckDocument asks for the stub trait on its carrier, as a cache trait asks
// for a sidecar.
const podCheckDocument = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: redis.example.org
  version: v1
spec:
  celEnv: "1"
  supports: ["*"]
  carrierTraits:
    - id: writer
      type: ` + podWriterTypeName + `@v1
      properties:
        what: %WHAT%
`

func podCheckTransform(t *testing.T, tr *oam.Transformer, trait oam.Trait) error {
	t.Helper()
	_, err := podCheckBuild(t, tr, trait)
	return err
}

// podCheckBuild transforms the stub component with trait and returns the objects it
// generates.
func podCheckBuild(t *testing.T, tr *oam.Transformer, trait oam.Trait) ([]oam.GeneratedApplication, error) {
	t.Helper()
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion,
		Kind:       "Application",
		Metadata:   oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "deployment", Properties: rawDeploymentProps("web", podCheckImage), Traits: []oam.Trait{trait},
		}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "default", Policy: &podCheckPolicy{}})
	if err != nil {
		return nil, err
	}
	return oam.GenerateApplications(cluster)
}

func TestPodCheck_TraitWrittenEntriesAreRefusedNamingTheTrait(t *testing.T) {
	for _, tc := range []struct{ what, want string }{
		{"sidecar-image", "evil.example"},
		{"privileged", "privileged"},
		{"hostpath", "hostPath"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			err := podCheckTransform(t, podCheckTransformer(t), oam.Trait{Type: "podwriter", Properties: map[string]any{"what": tc.what}})
			if err == nil {
				t.Fatal("Transform accepted a trait that writes an entry the policy refuses")
			}
			for _, want := range []string{`trait "podwriter"`, tc.want} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestPodCheck_RefusalNamesTheDocumentThatAsked(t *testing.T) {
	for _, what := range []string{"sidecar-image", "privileged", "hostpath"} {
		t.Run(what, func(t *testing.T) {
			tr := podCheckTransformer(t)
			doc, err := model.LoadTrait([]byte(strings.Replace(podCheckDocument, "%WHAT%", what, 1)))
			if err != nil {
				t.Fatalf("LoadTrait: %v", err)
			}
			if err := model.NewRegistry(tr).RegisterTrait(doc); err != nil {
				t.Fatalf("RegisterTrait: %v", err)
			}
			err = podCheckTransform(t, tr, oam.Trait{Type: doc.Key(), Properties: map[string]any{}})
			if err == nil {
				t.Fatal("Transform accepted a document that asks for an entry the policy refuses")
			}
			for _, want := range []string{`trait "podwriter"`, "redis.example.org"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestPodCheck_AllowedEntriesBuild(t *testing.T) {
	apps, err := podCheckBuild(t, podCheckTransformer(t), oam.Trait{Type: "podwriter", Properties: map[string]any{"what": "ok"}})
	if err != nil {
		t.Fatalf("Transform refused a sidecar and a volume the policy allows: %v", err)
	}
	// The real Generate applies the trait once: the throwaway generations of the check
	// leave nothing behind.
	var containers, volumes int
	for _, a := range apps {
		for _, o := range a.Objects {
			if d, ok := (*o).(*appsv1.Deployment); ok {
				containers += len(d.Spec.Template.Spec.Containers)
				volumes += len(d.Spec.Template.Spec.Volumes)
			}
		}
	}
	if containers != 2 || volumes != 1 {
		t.Fatalf("the Deployment has %d containers and %d volumes, want 2 and 1", containers, volumes)
	}
}

// The pod check holds what a trait wrote, and the built-in traits that write a pod
// write nothing a gate refuses: a ConfigMap or Secret volume, an envFrom, a mount,
// topology spread constraints and the restricted security profile. So no document
// the transform accepted without the check is refused with it. The policy refuses
// a registry other than ghcr.io, privileged containers, hostPath volumes and
// explicit secrets; the cpu, memory and capability limits are NoopPolicy's.
func TestPodCheck_BuiltInPodWritersStayAccepted(t *testing.T) {
	traitsOn := []oam.Trait{
		{Type: "configmap", Properties: map[string]any{"name": "cfg", "data": map[string]any{"k": "v"}, "mountPath": "/etc/cfg"}},
		{Type: "external-secret", Properties: map[string]any{
			"secretName":     "db",
			"secretStoreRef": map[string]any{"name": "vault", "kind": "ClusterSecretStore"},
			"data":           []any{map[string]any{"secretKey": "PASSWORD", "remoteRef": map[string]any{"key": "secret/db"}}},
			"envFrom":        true,
			"mountPath":      "/etc/db",
		}},
		{Type: "security-context", Properties: map[string]any{"psaLevel": "restricted"}},
		{Type: "metadata", Properties: map[string]any{"labels": map[string]any{"team": "a"}}},
		{Type: "topology-spread", Properties: map[string]any{}},
	}
	for _, kind := range []string{"webservice", "deployment"} {
		t.Run(kind, func(t *testing.T) {
			comp := oam.Component{Name: "web", Type: kind, Properties: map[string]any{"image": podCheckImage, "port": 8080}, Traits: traitsOn}
			if kind == "deployment" {
				comp.Properties = rawDeploymentProps("web", podCheckImage)
			}
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion, Kind: "Application",
				Metadata: oam.Metadata{Name: "pkg", Namespace: "default"},
				Spec:     oam.ApplicationSpec{Components: []oam.Component{comp}},
			}
			if _, err := disruptionTransformer().Transform(app, oam.TransformContext{Namespace: "default", Policy: &strictPodPolicy{}}); err != nil {
				t.Fatalf("Transform refused the built-in traits under the strictest policy: %v", err)
			}
		})
	}
}

// strictPodPolicy is every gate the pod check reads, closed: one registry, no
// privileged containers, no hostPath volumes, no host namespaces, no explicit
// secrets.
type strictPodPolicy struct{ oam.NoopPolicy }

func (*strictPodPolicy) AllowedRegistries() []string { return []string{"ghcr.io"} }
func (*strictPodPolicy) AllowExplicitSecrets() bool  { return false }

// A trait-written init container is held like a container, and the refusal keeps the
// class of the gate that refused it.
func TestPodCheck_InitContainerRefusedWithTheGatesClass(t *testing.T) {
	tr := podCheckTransformer(t)
	err := podCheckTransform(t, tr, oam.Trait{Type: "podwriter", Properties: map[string]any{"what": "init-image"}})
	if err == nil {
		t.Fatal("Transform accepted an init container from a forbidden registry")
	}
	var v *oam.ViolationError
	if !errors.As(err, &v) || v.Class != oam.RefusalRegistry {
		t.Fatalf("error %v is not a ViolationError of class %q: %#v", err, oam.RefusalRegistry, v)
	}
}

// A component whose Generate hands out the objects it keeps, with a trait that changes
// them in place, would apply the trait twice once the check generated them again: the
// check refuses it, naming the trait.
func TestPodCheck_ComponentThatKeepsItsObjectsIsRefused(t *testing.T) {
	tr := podCheckTransformer(t)
	tr.RegisterComponent("keeper", keepingHandler{})
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "keeper",
			Traits: []oam.Trait{{Type: "podwriter", Properties: map[string]any{"what": "ok"}}},
		}}},
	}
	_, err := tr.Transform(app, oam.TransformContext{Namespace: "default", Policy: &podCheckPolicy{}})
	if err == nil || !strings.Contains(err.Error(), "keeps") || !strings.Contains(err.Error(), `trait "podwriter"`) {
		t.Fatalf("Transform = %v, want a refusal that names the trait and says Generate keeps its objects", err)
	}
}

type keepingHandler struct{}

func (keepingHandler) CanHandle(typ string) bool { return typ == "keeper" }

func (keepingHandler) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	var dep client.Object = &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: podCheckImage}}},
	}}}
	dep.SetName("web")
	return &keepingConfig{objs: []*client.Object{&dep}}, nil
}

type keepingConfig struct{ objs []*client.Object }

func (c *keepingConfig) Generate(*stack.Application) ([]*client.Object, error) { return c.objs, nil }

// A component whose Generate fails the first time and succeeds after it (a URL source
// does not keep a failed fetch) must not let the check skip a pod: the generation the
// build runs returns the failure the check saw.
func TestPodCheck_GenerateThatFailsOnceFailsAtGenerationToo(t *testing.T) {
	tr := podCheckTransformer(t)
	tr.RegisterComponent("flaky", &flakyHandler{})
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "pkg", Namespace: "default"},
		Spec: oam.ApplicationSpec{Components: []oam.Component{{
			Name: "web", Type: "flaky",
			Traits: []oam.Trait{{Type: "podwriter", Properties: map[string]any{"what": "sidecar-image"}}},
		}}},
	}
	cluster, err := tr.Transform(app, oam.TransformContext{Namespace: "default", Policy: &podCheckPolicy{}})
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if _, err := oam.GenerateApplications(cluster); err == nil || !strings.Contains(err.Error(), "flaky: first generation") {
		t.Fatalf("GenerateApplications = %v, want the failure the check saw", err)
	}
}

type flakyHandler struct{}

func (*flakyHandler) CanHandle(typ string) bool { return typ == "flaky" }

func (*flakyHandler) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return &flakyConfig{}, nil
}

type flakyConfig struct{ calls int }

func (c *flakyConfig) Generate(*stack.Application) ([]*client.Object, error) {
	c.calls++
	if c.calls == 1 {
		return nil, errors.New("flaky: first generation")
	}
	return freshDeployment(), nil
}

func freshDeployment() []*client.Object {
	var dep client.Object = &appsv1.Deployment{Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: podCheckImage}}},
	}}}
	dep.SetName("web")
	return []*client.Object{&dep}
}

// A generator that reuses its result slice, with a new object in it on every call, keeps
// nothing: it is not refused for keeping its objects, and a forbidden entry a trait
// writes in it is still refused.
func TestPodCheck_ReusedResultSliceWithFreshObjects(t *testing.T) {
	for what, wantErr := range map[string]bool{"ok": false, "sidecar-image": true} {
		t.Run(what, func(t *testing.T) {
			tr := podCheckTransformer(t)
			tr.RegisterComponent("reuser", reuserHandler{})
			app := &oam.Application{
				APIVersion: oam.SupportedAPIVersion, Kind: "Application",
				Metadata: oam.Metadata{Name: "pkg", Namespace: "default"},
				Spec: oam.ApplicationSpec{Components: []oam.Component{{
					Name: "web", Type: "reuser",
					Traits: []oam.Trait{{Type: "podwriter", Properties: map[string]any{"what": what}}},
				}}},
			}
			_, err := tr.Transform(app, oam.TransformContext{Namespace: "default", Policy: &podCheckPolicy{}})
			if wantErr != (err != nil) || (err != nil && strings.Contains(err.Error(), "keeps")) {
				t.Fatalf("Transform = %v, want an error: %v, and not the one for kept objects", err, wantErr)
			}
		})
	}
}

type reuserHandler struct{}

func (reuserHandler) CanHandle(typ string) bool { return typ == "reuser" }

func (reuserHandler) ToApplicationConfig(*oam.Component, string) (stack.ApplicationConfig, error) {
	return &reuserConfig{slice: make([]*client.Object, 1)}, nil
}

type reuserConfig struct{ slice []*client.Object }

func (c *reuserConfig) Generate(*stack.Application) ([]*client.Object, error) {
	c.slice[0] = freshDeployment()[0]
	return c.slice, nil
}
