package delivery

import (
	"context"
	"errors"
	"testing"
)

type fakeProvider struct {
	id    string
	label string
	items []Workload
	err   error
}

func (f fakeProvider) ID() string                 { return f.id }
func (f fakeProvider) Label() string              { return f.label }
func (f fakeProvider) Direct() bool               { return false }
func (f fakeProvider) Capabilities() Capabilities { return Capabilities{} }
func (f fakeProvider) List(context.Context) ([]Workload, error) {
	return f.items, f.err
}
func (f fakeProvider) Resolve(context.Context, string, string, string, string) (*Workload, error) {
	return nil, ErrNotFound
}
func (f fakeProvider) Patch(context.Context, *Workload, string, string) error { return nil }

func TestServiceAggregatesProviders(t *testing.T) {
	service := New(
		fakeProvider{id: "argocd", label: "ArgoCD", items: []Workload{{Provider: "argocd", Cluster: "k3s", Namespace: "demo", Kind: "Deployment", Name: "api"}}},
		fakeProvider{id: "flux", label: "Flux", items: []Workload{{Provider: "flux", Cluster: "k3s", Namespace: "demo", Kind: "Deployment", Name: "web"}}},
	)
	items, err := service.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 workloads, got %d", len(items))
	}
	if items[0].Provider != "argocd" || items[1].Provider != "flux" {
		t.Fatalf("unexpected order: %#v", items)
	}
}

func TestServiceKeepsResultsWhenOneProviderFails(t *testing.T) {
	service := New(
		fakeProvider{id: "argocd", label: "ArgoCD", items: []Workload{{Provider: "argocd", Name: "api"}}},
		fakeProvider{id: "flux", label: "Flux", err: errors.New("unavailable")},
	)
	items, err := service.List(context.Background())
	if err == nil {
		t.Fatal("expected provider error")
	}
	if len(items) != 1 || items[0].Provider != "argocd" {
		t.Fatalf("unexpected workloads: %#v", items)
	}
}
