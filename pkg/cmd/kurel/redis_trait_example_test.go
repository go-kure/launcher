package kurel

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	appsv1 "k8s.io/api/apps/v1"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/shipped"
)

// These tests pin examples/redis-trait (go-kure/launcher#102, work item 6): a trait document of
// the author's own package asks for the built-in `sidecar` trait on its carrier. They read the
// example from disk, so the package and its proofs stay one. kurel build takes no policy flag,
// so the two refusals go through the loader and a transformer that holds a Policy.

const redisExampleDir = "../../../examples/redis-trait"

// redisExampleDeployments loads the example's trait document, parses its app.yaml with
// traitProps set on the trait it writes, transforms it under policy and generates it. It returns
// the container names of each Deployment by name. An error is the transform's or the
// generation's, where the pod check runs.
func redisExampleDeployments(t *testing.T, policy oam.Policy, traitProps map[string]any) (map[string][]string, error) {
	t.Helper()
	tr := newBuiltinTransformer()
	ships, err := shipped.Load(tr)
	if err != nil {
		t.Fatal(err)
	}
	if err := loadModels(tr, filepath.Join(redisExampleDir, "models"), nil, ships); err != nil {
		t.Fatalf("loadModels: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(redisExampleDir, "app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	app, err := oam.ParseWithExtraTypes(raw, nil, tr.LowerableTypes())
	if err != nil {
		t.Fatalf("parsing: %v", err)
	}
	trait := &app.Spec.Components[0].Traits[0]
	if trait.Type != "redis.example.org@v1" {
		t.Fatalf("the example's first trait is %q, want the redis trait document", trait.Type)
	}
	for k, v := range traitProps {
		trait.Properties[k] = v
	}
	cluster, _, err := tr.TransformWithPolicy(app, oam.TransformContext{Domain: kurelDomain, Policy: policy})
	if err != nil {
		return nil, err
	}
	generated, err := oam.GenerateApplications(cluster)
	if err != nil {
		return nil, err
	}
	deployments := map[string][]string{}
	for _, a := range generated {
		for _, o := range a.Objects {
			if d, ok := (*o).(*appsv1.Deployment); ok {
				for _, c := range d.Spec.Template.Spec.Containers {
					deployments[d.Name] = append(deployments[d.Name], c.Name)
				}
			}
		}
	}
	return deployments, nil
}

// The example builds with `kurel build`: the document's sidecar is a second container of the
// carrier's Deployment, with the image and the argument the document passes it.
func TestBuildCommand_RedisTraitExample(t *testing.T) {
	out, err := runKurel(t, "build", redisExampleDir, "--profile", "../../../examples/cluster-profiles/minimal.yaml")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	dep, ok := buildObjects(t, out)["Deployment/web"]
	if !ok {
		t.Fatalf("no Deployment web:\n%s", out)
	}
	spec, _ := dep["spec"].(map[string]any)
	template, _ := spec["template"].(map[string]any)
	pod, _ := template["spec"].(map[string]any)
	containers, _ := pod["containers"].([]any)
	if len(containers) != 2 {
		t.Fatalf("Deployment web has %d containers, want 2:\n%s", len(containers), out)
	}
	redis, _ := containers[1].(map[string]any)
	if redis["name"] != "redis" || redis["image"] != "docker.io/library/redis:7.4-alpine" {
		t.Errorf("second container = %v, want redis with the document's default image", redis)
	}
	if args, _ := redis["args"].([]any); !slices.Equal(args, []any{"--maxmemory", "128mb"}) {
		t.Errorf("redis args = %v, want the input the application wrote (--maxmemory 128mb)", args)
	}
}

// Proof 2 of item 6: a forbid list that names `sidecar` refuses the package, naming `sidecar`,
// by the plain name and by the full identity. The controls: no list, and a list for a trait
// the package does not use, build it.
func TestRedisTraitExample_ForbidListRefusesNamingSidecar(t *testing.T) {
	for name, tc := range map[string]struct {
		forbidden []string
		refused   bool
	}{
		"no list":                         {},
		"forbids an unrelated trait":      {forbidden: []string{"expose"}},
		"forbids sidecar":                 {forbidden: []string{"sidecar"}, refused: true},
		"forbids sidecar by its identity": {forbidden: []string{"sidecar.launcher.gokure.dev@v1"}, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			deployments, err := redisExampleDeployments(t, &builtinCapPolicy{forbidden: tc.forbidden}, nil)
			if !tc.refused {
				if err != nil {
					t.Fatalf("unexpected refusal: %v", err)
				}
				if got := deployments["web"]; !slices.Equal(got, []string{"web", "redis"}) {
					t.Errorf("Deployment web containers = %v, want [web redis]", got)
				}
				return
			}
			requireRefused(t, err, "sidecar")
		})
	}
}

// Proof 3 of item 6: a sidecar image outside the allowed registries is refused by the pod check,
// naming the `sidecar` trait and the document that asked for it. The control: the same policy
// with an image from an allowed registry builds.
func TestRedisTraitExample_ImageOutsideRegistriesRefusedByThePodCheck(t *testing.T) {
	policy := registryPolicy{NoopPolicy: &oam.NoopPolicy{}, registries: []string{"ghcr.io"}}

	_, err := redisExampleDeployments(t, policy, nil)
	requireRefused(t, err, `trait "sidecar"`, "redis.example.org", "docker.io")

	deployments, err := redisExampleDeployments(t, policy, map[string]any{"image": "ghcr.io/example/redis:7.4-alpine"})
	if err != nil {
		t.Fatalf("an image from an allowed registry was refused: %v", err)
	}
	if got := deployments["web"]; !slices.Equal(got, []string{"web", "redis"}) {
		t.Errorf("Deployment web containers = %v, want [web redis]", got)
	}
}
