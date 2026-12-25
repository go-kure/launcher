package kurel_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/go-kure/launcher/pkg/kurel"
	"github.com/go-kure/launcher/pkg/oam"
)

// TestExpand_PlatformDomainMissingClass: `platform.domain` without a default,
// asked for an alias no route class serves, is refused with an
// oam.ErrMissingClass that Expand keeps. A class that serves it and has no
// domain lacks a setting, and a class input that is left out names no alias:
// neither is one (go-kure/launcher#2139).
func TestExpand_PlatformDomainMissingClass(t *testing.T) {
	const (
		byAlias = `  locals:
    - name: host
      expr: "${ 'shop.' + platform.domain('public') }"
`
		byInput = `  inputs:
    exposure:
      type: class
      of: [gateway.networking.k8s.io/v1/Gateway, networking.k8s.io/v1/IngressClass]
  locals:
    - name: host
      expr: "${ 'shop.' + platform.domain(inputs.exposure) }"
`
		web = `  components:
    - id: web
      type: webservice@v1
      properties:
        image: "${ locals.host }"
        port: 8080
`
	)
	edge := kurel.ProfileSource{Name: "prod.yaml", Profile: &oam.ClusterProfile{Spec: oam.ClusterProfileSpec{
		Classes: []oam.ClusterClass{{Name: "edge", Type: "gateway.networking.k8s.io/v1/Gateway", Serves: []string{"public"}}},
	}}}
	for _, tc := range []struct {
		name    string
		locals  string
		profile kurel.ProfileSource
		missing bool
	}{
		{"no profile", byAlias, kurel.ProfileSource{}, true},
		{"a class that serves it and has no domain", byAlias, edge, false},
		{"a class input that is left out", byInput, kurel.ProfileSource{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkg := load(t, map[string]string{"package.yaml": packageHead + tc.locals + web})
			_, err := kurel.Expand(context.Background(), kurel.NewBuiltinTransformer(), pkg, "shop", "apps", kurel.Values{}, tc.profile)
			if err == nil {
				t.Fatal("Expand succeeded, want a refusal")
			}
			if got := errors.Is(err, oam.ErrMissingClass); got != tc.missing {
				t.Fatalf("errors.Is(%v, ErrMissingClass) = %v, want %v", err, got, tc.missing)
			}
			if !tc.missing {
				return
			}
			var missing *oam.MissingClassError
			if !errors.As(err, &missing) || missing.Name != "public" || !slices.Equal(missing.Kinds, oam.RouteClassTypes()) {
				t.Errorf("err = %v, want an *oam.MissingClassError for %q of the route classes", err, "public")
			}
		})
	}
}
