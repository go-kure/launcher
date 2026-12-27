package oam_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// namedChildRule is an out-of-package ComponentLoweringRule of the shape a consumer
// writes: it derives its one generated child name through lctx.Namer, with no nil
// fallback.
type namedChildRule struct{}

func (namedChildRule) ComponentType() string { return "named-child" }

func (namedChildRule) LowerComponent(comp *oam.Component, lctx oam.LoweringContext) (oam.LoweringResult, error) {
	name, err := lctx.Namer.Name(comp.Name, "svc", lctx.Origin)
	if err != nil {
		return oam.LoweringResult{}, err
	}
	return oam.LoweringResult{Components: []oam.Component{{Name: name, Type: "webservice"}}}, nil
}

var _ oam.ComponentLoweringRule = namedChildRule{}

// TestNewNameAllocator_DrivesOutOfPackageRule is go-kure/launcher#380: a consumer
// driving its own rule outside this package (a unit test, a pre-pass, a fixture
// generator) must be able to build a LoweringContext whose Namer allocates names the
// way the engine does: one reservation table, scoped by namespace, that refuses a
// name taken twice. The caller here shares it across two documents.
func TestNewNameAllocator_DrivesOutOfPackageRule(t *testing.T) {
	rule := namedChildRule{}
	namer := oam.NewNameAllocator()
	lower := func(docName, namespace string) (oam.LoweringResult, error) {
		return rule.LowerComponent(&oam.Component{Name: "app", Type: rule.ComponentType()}, oam.LoweringContext{
			Origin: oam.Origin{Document: docName, DocumentKind: "Application", Namespace: namespace},
			Namer:  namer,
		})
	}

	res, err := lower("first", "team-a")
	if err != nil {
		t.Fatalf("first document: unexpected error: %v", err)
	}
	if got := res.Components[0].Name; got != "app-svc" {
		t.Fatalf("first document: generated name = %q, want %q", got, "app-svc")
	}

	// A second document in the same namespace generating the same child name must
	// collide against the shared reservation table, naming both origins.
	_, err = lower("second", "team-a")
	if err == nil {
		t.Fatal("second document in the same namespace: expected a generated-name collision, got nil")
	}
	if !strings.Contains(err.Error(), `"app-svc" collides`) || !strings.Contains(err.Error(), "first") || !strings.Contains(err.Error(), "second") {
		t.Fatalf("collision error does not name the name and both origins: %v", err)
	}

	// The same child name in a different namespace is not a collision (reservations
	// are namespace-scoped).
	if _, err := lower("third", "team-b"); err != nil {
		t.Fatalf("document in another namespace: unexpected error: %v", err)
	}
}

// TestNewNameAllocator_Independent pins that each call returns a fresh reservation
// table: a harness that builds one allocator per run must not inherit another run's
// claims.
func TestNewNameAllocator_Independent(t *testing.T) {
	origin := oam.Origin{Document: "doc", DocumentKind: "Application"}
	if _, err := oam.NewNameAllocator().Name("app", "svc", origin); err != nil {
		t.Fatalf("first allocator: %v", err)
	}
	other := oam.Origin{Document: "other", DocumentKind: "Application"}
	if _, err := oam.NewNameAllocator().Name("app", "svc", other); err != nil {
		t.Fatalf("second allocator saw the first allocator's claim: %v", err)
	}
}
