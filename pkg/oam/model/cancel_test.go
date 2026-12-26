package model_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// A caller's cancel that stops a comprehension is reported as the cancel, not as
// a limit of the build (go-kure/launcher#1559). In both tests the context is
// cancelled when the first component is named, so the comprehension of the
// second one runs under a done context.

const quickThenSlow = `
    - id: first
      type: configmap@v1
      properties:
        data:
          k: v
    - id: slow
      type: configmap@v1
      properties:
        data:
          k: "${ string(lists.range(5000).map(i, i).size()) }"
`

func wantCanceled(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if errors.Is(err, model.ErrLimit) || strings.Contains(err.Error(), "deadline of the build") {
		t.Errorf("error %q reads as a limit of the build", err)
	}
}

func TestCancellation_AModelOfATransform(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr, _ := registered(t, modelHeader+quickThenSlow)
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: orders()},
	}
	_, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Cancellation: ctx, Naming: func(oam.NameRequest) (string, bool) {
		cancel()
		return "", false
	}})
	wantCanceled(t, err)
}

func TestCancellation_PackageExpand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := compilePackage(t, model.PackageDocument{Components: []model.Component{
		configMapEntry("first", "", "v"),
		configMapEntry("slow", "", "${ string(lists.range(5000).map(i, i).size()) }"),
	}})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	comps, ids, err := p.Expand(ctx, expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps"}, func(name string) (string, error) {
		cancel()
		return name, nil
	})
	wantCanceled(t, err)
	if comps != nil || ids != nil {
		t.Errorf("a stopped expansion returned %v %v", comps, ids)
	}
}
