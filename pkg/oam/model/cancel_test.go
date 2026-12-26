package model_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/model"
)

// A caller's cancel that stops a comprehension is reported as the cancel, not as
// a limit of the build (go-kure/launcher#1559). A database that another part
// reads is asked for its name where it is built, from inside the evaluation: the
// hook cancels at "db", before the comprehension of "slow". A stopped evaluation
// builds nothing after it, so the hook is never asked for "db2".

const quickThenSlow = `
    - id: db
      type: ` + pgType + `
      properties: {}
    - id: slow
      type: configmap@v1
      properties:
        data:
          k: "${ string(lists.range(5000).map(i, i).size()) }"
    - id: db2
      type: ` + pgType + `
      properties: {}
    - id: after
      type: configmap@v1
      properties:
        data:
          first: "${ components.db.cluster.name }"
          second: "${ components.db2.cluster.name }"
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

// recordNames is a Naming hook that records the components it is asked about and
// runs ask for each request about a database.
func recordNames(asked *[]string, ask func()) func(oam.NameRequest) (string, bool) {
	return func(req oam.NameRequest) (string, bool) {
		*asked = append(*asked, req.Component)
		if strings.Contains(req.Component, "db") {
			ask()
		}
		return "", false
	}
}

// askedSecond reports whether a name was asked for the database "db2".
func askedSecond(asked []string) bool {
	return slices.ContainsFunc(asked, func(name string) bool { return strings.HasSuffix(name, "db2") })
}

func TestCancellation_AModelOfATransform(t *testing.T) {
	app := &oam.Application{
		APIVersion: oam.SupportedAPIVersion, Kind: "Application",
		Metadata: oam.Metadata{Name: "shop", Namespace: "demo"},
		Spec:     oam.ApplicationSpec{Components: orders()},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Once with no cancel, which shows that "db2" is asked where all is built.
	for _, stop := range []func(){func() {}, cancel} {
		tr, _ := registered(t, modelHeader+quickThenSlow)
		var asked []string
		_, err := tr.Transform(app, oam.TransformContext{Namespace: "demo", Cancellation: ctx, Naming: recordNames(&asked, stop)})
		stopped := ctx.Err() != nil
		if stopped {
			wantCanceled(t, err)
		} else if err != nil {
			t.Fatalf("transform: %v", err)
		}
		if askedSecond(asked) == stopped {
			t.Errorf("stopped = %v, names asked for %v", stopped, asked)
		}
	}
}

// A model that ManifestInlines asks for outputs renders under the context of the
// call.
func TestCancellation_AModelAskedForOutputsByManifestInlines(t *testing.T) {
	inner := outputsDoc("webapp.acme.example", "  outputs:\n    cluster: \"${ components.db.cluster.name }\"\n", quickThenSlow)
	m, err := model.Load([]byte(outputsDoc("shop.acme.example", "  outputs: {}\n", `
    - id: app
      type: `+webappType+`
      properties: {}
    - id: cm
      type: manifests.launcher.gokure.dev@v1`+cmProps(`"${ components.app.cluster.name }"`))))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	outer, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Once with no cancel, which shows that "db2" is asked where all is built.
	for _, stop := range []func(){func() {}, cancel} {
		tr, _ := registered(t, inner)
		var asked []string
		sc := inlineScope
		sc.Ctx = ctx
		_, err := outer.ManifestInlines(tr, sc, recordNames(&asked, stop), nil, 0)
		stopped := ctx.Err() != nil
		if stopped {
			wantCanceled(t, err)
		} else if err != nil {
			t.Fatalf("ManifestInlines: %v", err)
		}
		if askedSecond(asked) == stopped {
			t.Errorf("stopped = %v, names asked for %v", stopped, asked)
		}
	}
}

// A caller that cancels while an entry is named is asked for no further name,
// also where nothing in the entries evaluates long.
func TestCancellation_PackageExpandBetweenEntries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := compilePackage(t, model.PackageDocument{Components: []model.Component{
		configMapEntry("first", "", "v"),
		configMapEntry("second", "", "v"),
	}})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	var named []string
	_, _, err = p.Expand(ctx, expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps"}, func(name string) (string, error) {
		named = append(named, name)
		cancel()
		return name, nil
	})
	wantCanceled(t, err)
	if len(named) != 1 {
		t.Errorf("named %v, want only the first component", named)
	}
}

// compileShop compiles a model of parts that publishes nothing.
func compileShop(t *testing.T, parts string) *model.Compiled {
	t.Helper()
	m, err := model.Load([]byte(outputsDoc("shop.acme.example", "  outputs: {}\n", parts)))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	c, err := model.Compile(m)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	return c
}

const oneDatabase = `
    - id: db
      type: ` + pgType + `
      properties: {}
`

// A cancel is reported also where ManifestInlines has met a limit beside it.
func TestCancellation_ManifestInlinesBesideALimit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc := inlineScope
	sc.Ctx = ctx
	tr, _ := registered(t, outputsDoc("webapp.acme.example", publishedOutputs, pgOnlyParts))
	now := time.Now()
	t.Cleanup(model.SetBuildClock(func() time.Time { return now }))
	// A forEach entry is asked for no output, so the expansion ends well after
	// its one component is named, and the limit is met only after that.
	repeated := compileShop(t, `
    - id: cm
      type: manifests.launcher.gokure.dev@v1
      forEach:
        as: item
        in: "${ ['a'] }"`+cmProps(`text`))
	_, err := repeated.ManifestInlines(tr, sc, nil, func(name string) (string, error) {
		cancel()
		now = now.Add(time.Hour)
		return name, nil
	}, time.Minute)
	wantCanceled(t, err)
}

// A caller that cancels while a component is named is asked for no output.
func TestCancellation_NoQueryAfterANamingCallbackCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sc := inlineScope
	sc.Ctx = ctx
	tr, _ := registered(t, outputsDoc("webapp.acme.example", publishedOutputs, pgOnlyParts))
	var asked []string
	_, err := compileShop(t, oneDatabase).ManifestInlines(tr, sc, recordNames(&asked, func() {}), func(name string) (string, error) {
		cancel()
		return name, nil
	}, 0)
	wantCanceled(t, err)
	if len(asked) != 0 {
		t.Errorf("an output query ran after the cancel, asking for %v", asked)
	}
}

func TestCancellation_PackageExpand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := compilePackage(t, model.PackageDocument{Components: []model.Component{
		configMapEntry("first", "", "v"),
		configMapEntry("slow", "", "${ string(lists.range(5000).map(i, i).size()) }"),
		configMapEntry("after", "", "v"),
	}})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	var named []string
	comps, ids, err := p.Expand(ctx, expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps"}, func(name string) (string, error) {
		named = append(named, name)
		cancel()
		return name, nil
	})
	wantCanceled(t, err)
	if comps != nil || ids != nil {
		t.Errorf("a stopped expansion returned %v %v", comps, ids)
	}
	if len(named) != 1 {
		t.Errorf("named %v, want only the first component", named)
	}

	// A done context is reported before the files of the call are read.
	reading, err := compilePackage(t, model.PackageDocument{
		Files:      map[string]bool{"conf": true},
		Components: []model.Component{configMapEntry("cfg", "", "${ files['conf'] }")},
	})
	if err != nil {
		t.Fatalf("CompilePackage: %v", err)
	}
	_, _, err = reading.Expand(ctx, expandTransformer(t), model.PackageBuild{Name: "shop", Namespace: "apps"}, nil)
	wantCanceled(t, err)
}
