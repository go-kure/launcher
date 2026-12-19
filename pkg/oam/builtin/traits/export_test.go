package traits

import (
	"strings"

	"github.com/go-kure/kure/pkg/stack"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/go-kure/launcher/pkg/oam"
)

// TargetProbe is a trait that stands for the traits of go-kure/launcher#102 items 3 to 5:
// it reads workload and container with parseTargets in Apply, resolves them in the Generate
// of its decorator, and records what it found, as "<Kind>/<name>:<container>,<container>"
// per target, in the order resolved. Only the last generation is kept.
type TargetProbe struct {
	// NoContainer is a trait with no container property, as sidecar is.
	NoContainer bool
	Got         *[]string
}

func (TargetProbe) CanHandle(typ string) bool { return typ == "targetprobe" }

func (p TargetProbe) Apply(trait *oam.Trait, app *stack.Application, _ *stack.Bundle) error {
	spec, err := parseTargets("targetprobe", trait.Properties, !p.NoContainer)
	if err != nil {
		return err
	}
	app.Config = &targetProbeConfig{ApplicationConfig: app.Config, spec: spec, componentType: trait.ComponentType(), got: p.Got}
	return nil
}

type targetProbeConfig struct {
	stack.ApplicationConfig
	spec          targetSpec
	componentType string
	got           *[]string
}

func (c *targetProbeConfig) Generate(app *stack.Application) ([]*client.Object, error) {
	objs, err := c.ApplicationConfig.Generate(app)
	if err != nil {
		return nil, err
	}
	targets, err := c.spec.resolve(targetContext{
		trait: "targetprobe", component: app.Name, componentType: c.componentType,
		mainContainer: app.Name, what: []string{"container"},
	}, objs)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, t := range targets {
		var names []string
		for _, ct := range t.containers {
			names = append(names, ct.Name)
		}
		found = append(found, t.workload.kind+"/"+t.workload.name+":"+strings.Join(names, ","))
	}
	*c.got = found
	return objs, nil
}
