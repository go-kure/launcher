package kurel

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// follows reads from the text of a refusal whether a key is required whatever
// else is written. These are the refusals of the real check.
func TestFollows_ReadsTheRealRefusals(t *testing.T) {
	object := func(props map[string]oam.PropertySchema) map[string]oam.PropertySchema {
		return map[string]oam.PropertySchema{"o": {Type: oam.PropertyTypeObject, Properties: props}}
	}
	text := oam.PropertySchema{Type: oam.PropertyTypeString}
	for name, tc := range map[string]struct {
		schema map[string]oam.PropertySchema
		want   bool
	}{
		// Another key of the object was taken out: what is required whatever
		// is written is still missing, what a condition requires may not be.
		"required": {object(map[string]oam.PropertySchema{
			"mode": text, "host": {Type: oam.PropertyTypeString, Required: true},
		}), false},
		"required when": {object(map[string]oam.PropertySchema{
			"mode": text, "host": {Type: oam.PropertyTypeString, RequiredWhen: &oam.RequiredWhen{Key: "mode"}},
		}), true},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := oam.ValidateInputValues(tc.schema, nil, map[string]any{"o": map[string]any{"mode": "x"}})
			var pe *oam.PropertyError
			if !errors.As(err, &pe) || pe.Kind != oam.PropertyErrorRequired {
				t.Fatalf("not a refusal of a required key: %v", err)
			}
			if got := follows(pe, []string{"o.other"}); got != tc.want {
				t.Errorf("follows(%q) = %v, want %v", pe.Error(), got, tc.want)
			}
		})
	}
}

// A refused component with a short name hides no component whose name only
// holds it.
func TestBuild_ARefusedShortNameHidesNoLongerOne(t *testing.T) {
	named := func(id, name string) string {
		return strings.Replace(buildWeb(id, withTraits(host(name+".other.net"))),
			"- id: "+id+"\n", "- id: "+id+"\n      name: "+name+"\n", 1)
	}
	spec := "  components:\n" + named("a", "web") + named("b", "web-admin")
	wantRefusals(t, buildRefused(t, spec, ""), `host "web.other.net"`, `host "web-admin.other.net"`)
}

const ownTrait = `apiVersion: launcher.gokure.dev/v1alpha1
kind: Trait
metadata:
  name: stamp.acme.example
  version: v1
spec:
  supports: [webservice]
  inputs:
    tier: {type: string, default: web}
  carrierTraits:
    - id: stamp
      type: metadata.launcher.gokure.dev@v1
      properties:
        labels:
          tier: "${ inputs.tier }"
`

// The later rounds know the types the package declares itself.
func TestBuild_AllRefusalsOfAPackageWithItsOwnTrait(t *testing.T) {
	stamp := refusingTrait("stamp.acme.example@v1", "tier: web")
	for name, first := range map[string]string{
		"refused at the build":     buildWeb("a", withTraits(host("a.other.net"))),
		"refused at the expansion": buildWeb("a", "        replicas: two\n"),
	} {
		t.Run(name, func(t *testing.T) {
			doc := buildPkgHead + "  components:\n" + first +
				buildWeb("b", withTraits(stamp, host("b.other.net"))) +
				"---\n" + ownTrait
			_, err := Build(context.Background(), BuildInput{
				Package: valuesPkg(t, doc), Name: "shop", Namespace: "prod", Profile: prodProfile(t),
			})
			got := refusalsOf(t, err)
			if len(got) != 2 || !strings.Contains(got[1].Error(), `host "b.other.net"`) {
				t.Errorf("want two refusals, the second of component b:\n%v", err)
			}
		})
	}
}

// Every required input that no file writes is listed.
func TestBuild_EveryMissingInput(t *testing.T) {
	doc := buildPkgHead + "  inputs:\n    a: {type: string, required: true}\n    b: {type: string, required: true}\n" +
		"  components:\n" + buildWeb("web", "")
	_, err := Build(context.Background(), BuildInput{Package: valuesPkg(t, doc), Name: "shop"})
	wantRefusals(t, err, `"a" is required`, `"b" is required`)
}

// countdown is a context that is stopped from its n-th question on.
type countdown struct {
	context.Context
	n     int64
	asked atomic.Int64
}

func (c *countdown) Err() error {
	if c.asked.Add(1) > c.n {
		return context.Canceled
	}
	return nil
}

// A caller that stops while the refusals are listed gets the stop, never a part
// of the list.
func TestBuild_StoppedBetweenTheRounds(t *testing.T) {
	for name, spec := range map[string]string{
		"at the expansion": buildWeb("a", "        replicas: two\n") + buildWeb("b", "        replicas: two\n") +
			buildWeb("c", "        replicas: two\n"),
		"at the build": buildWeb("a", withTraits(host("a.other.net"))) + buildWeb("b", withTraits(host("b.other.net"))) +
			buildWeb("c", withTraits(host("c.other.net"))),
	} {
		t.Run(name, func(t *testing.T) {
			build := func(ctx context.Context) error {
				_, err := Build(ctx, BuildInput{
					Package: valuesPkg(t, buildPkgHead+"  components:\n"+spec), Name: "shop", Namespace: "prod",
					Profile: prodProfile(t),
				})
				return err
			}
			whole := &countdown{Context: context.Background(), n: 1 << 40}
			full := build(whole)
			asked := whole.asked.Load()
			stopped := 0
			for _, n := range []int64{asked / 4, asked / 2, asked * 3 / 4, asked - 2} {
				err := build(&countdown{Context: context.Background(), n: n})
				switch {
				case errors.Is(err, context.Canceled):
					stopped++
					if strings.Contains(err.Error(), "\n") {
						t.Errorf("stopped after %d of %d: a list:\n%v", n, asked, err)
					}
				case err.Error() != full.Error():
					t.Errorf("stopped after %d of %d: a part of the list:\n%v", n, asked, err)
				}
			}
			if stopped == 0 {
				t.Errorf("no run was stopped, of %d questions", asked)
			}
		})
	}
}
