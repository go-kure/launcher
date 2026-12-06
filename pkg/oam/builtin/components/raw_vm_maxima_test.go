package components_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// rawMaximaPolicy bounds cpu, memory and the replica count only.
type rawMaximaPolicy struct {
	oam.NoopPolicy
	maxReplicas int32
}

func (p *rawMaximaPolicy) MaxCPU() string      { return "100m" }
func (p *rawMaximaPolicy) MaxMemory() string   { return "64Mi" }
func (p *rawMaximaPolicy) MaxReplicas() *int32 { return &p.maxReplicas }

// A raw VictoriaMetrics object is a custom resource the document carries, which
// passes whatever it holds (go-kure/launcher#1883): neither the resources and
// replica count it writes nor those the operator fills where it writes none are
// held to the maxima. The typed kinds hold both.
func TestRawObjects_VMMaximaNotHeld(t *testing.T) {
	for name, spec := range map[string]map[string]any{
		"nothing written":    {},
		"over every maximum": {"replicaCount": 5, "resources": map[string]any{"limits": map[string]any{"cpu": "64", "memory": "64Gi"}}},
	} {
		for _, route := range rawRoutes {
			t.Run(name+"/"+route.name, func(t *testing.T) {
				objs, err := route.build(t, rawObject("operator.victoriametrics.com/v1beta1", "VMSingle", spec), &rawMaximaPolicy{})
				rawWantBuilt(t, objs, err)
			})
		}
	}
}
