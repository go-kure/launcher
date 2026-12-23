package components_test

import (
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
	"github.com/go-kure/launcher/pkg/oam/builtin/components"
)

func TestWebserviceHandler_Endpoints(t *testing.T) {
	h := webserviceViaRule{}

	tests := []struct {
		name     string
		props    map[string]any
		wantPort int32
	}{
		{name: "default port", props: map[string]any{"image": "ghcr.io/example/api:1.0"}, wantPort: 80},
		{name: "explicit port", props: map[string]any{"image": "ghcr.io/example/api:1.0", "port": 8080}, wantPort: 8080},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			eps, err := h.Endpoints(&oam.Component{Name: "api", Type: "webservice", Properties: tt.props})
			if err != nil {
				t.Fatalf("Endpoints: %v", err)
			}
			if len(eps) != 1 {
				t.Fatalf("expected 1 endpoint, got %d", len(eps))
			}
			sel := eps[0].PodSelector
			if sel == nil || sel.MatchLabels[clComponentKey] != "api" || len(sel.MatchLabels) != 1 {
				t.Errorf("selector = %v, want component api", sel)
			}
			if len(eps[0].Ports) != 1 || eps[0].Ports[0].IntVal != tt.wantPort {
				t.Errorf("ports = %v, want [%d]", eps[0].Ports, tt.wantPort)
			}
		})
	}
}

// TestWorker_NotEndpointProvider documents the go-kure/launcher#225 decision: worker declares no
// in-cluster port and emits no Service, so it deliberately provides no endpoints
// (ComponentEndpoints then returns (nil,nil) for a worker component). Worker is a
// lowering rule, so the rule may not provide them. The role-deployment handler it
// lowers into does provide endpoints, from the main container's `ports`; a worker
// declares none, so what it lowers into reports none.
func TestWorker_NotEndpointProvider(t *testing.T) {
	for name, v := range map[string]any{
		"WorkerRule": components.WorkerRule{},
	} {
		if _, ok := v.(oam.EndpointProvider); ok {
			t.Errorf("%s should not implement oam.EndpointProvider (worker has no in-cluster port)", name)
		}
	}
	// A role-deployment with no main-container ports, which is what a worker lowers
	// into, reports no endpoint.
	eps, err := (&components.RoleDeploymentHandler{}).Endpoints(&oam.Component{
		Name: "jobs", Type: roleMemberType,
		Properties: map[string]any{"image": "ghcr.io/example/worker:1.0"},
	})
	if err != nil || len(eps) != 0 {
		t.Errorf("a role-deployment without ports: endpoints = %v, err = %v; want none", eps, err)
	}
	// The raw deployment kind reads the ports of its template's first container
	// (go-kure/launcher#1629); with none it reports none.
	eps, err = (&components.DeploymentHandler{}).Endpoints(&oam.Component{
		Name: "jobs", Type: "deployment",
		Properties: rawDeploymentProps("ghcr.io/example/worker:1.0"),
	})
	if err != nil || len(eps) != 0 {
		t.Errorf("a raw deployment without ports: endpoints = %v, err = %v; want none", eps, err)
	}
}

func TestPostgresqlHandler_Endpoints(t *testing.T) {
	h := postgresqlViaRule{}
	eps, err := h.Endpoints(&oam.Component{Name: "orders-db", Type: "postgresql"})
	if err != nil {
		t.Fatalf("Endpoints: %v", err)
	}
	if len(eps) != 1 {
		t.Fatalf("expected 1 endpoint, got %d", len(eps))
	}
	sel := eps[0].PodSelector
	if sel == nil || sel.MatchLabels["cnpg.io/cluster"] != "orders-db" || len(sel.MatchLabels) != 1 {
		t.Errorf("selector = %v, want cnpg.io/cluster=orders-db", sel)
	}
	if len(eps[0].Ports) != 1 || eps[0].Ports[0].IntVal != 5432 {
		t.Errorf("ports = %v, want [5432]", eps[0].Ports)
	}
}

func TestPostgresqlHandler_Endpoints_Pooler(t *testing.T) {
	h := postgresqlViaRule{}

	// Pooler disabled (or absent) → only the direct-cluster endpoint.
	eps, err := h.Endpoints(&oam.Component{Name: "orders-db", Type: "postgresql",
		Properties: map[string]any{"pooler": map[string]any{"enabled": false}}})
	if err != nil {
		t.Fatalf("Endpoints: %v", err)
	}
	if len(eps) != 1 {
		t.Fatalf("pooler disabled: expected 1 endpoint, got %d", len(eps))
	}

	// Pooler enabled → a second endpoint on the pooler pods.
	eps, err = h.Endpoints(&oam.Component{Name: "orders-db", Type: "postgresql",
		Properties: map[string]any{"pooler": map[string]any{"enabled": true}}})
	if err != nil {
		t.Fatalf("Endpoints: %v", err)
	}
	if len(eps) != 2 {
		t.Fatalf("pooler enabled: expected 2 endpoints, got %d", len(eps))
	}
	// First is the direct cluster endpoint; second is the pooler.
	if eps[0].PodSelector.MatchLabels["cnpg.io/cluster"] != "orders-db" {
		t.Errorf("endpoint[0] selector = %v, want cnpg.io/cluster=orders-db", eps[0].PodSelector)
	}
	pooler := eps[1].PodSelector
	if pooler == nil || pooler.MatchLabels["cnpg.io/poolerName"] != "orders-db-pooler" || len(pooler.MatchLabels) != 1 {
		t.Errorf("endpoint[1] selector = %v, want cnpg.io/poolerName=orders-db-pooler", pooler)
	}
	if len(eps[1].Ports) != 1 || eps[1].Ports[0].IntVal != 5432 {
		t.Errorf("pooler ports = %v, want [5432]", eps[1].Ports)
	}
}
