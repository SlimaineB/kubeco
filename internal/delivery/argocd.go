package delivery

import (
	"context"
	"errors"
	"fmt"

	"github.com/slim/kubeco/internal/argocd"
)

type ArgoCDProvider struct {
	Manager *argocd.Manager
}

func NewArgoCDProvider(manager *argocd.Manager) *ArgoCDProvider {
	return &ArgoCDProvider{Manager: manager}
}

func (p *ArgoCDProvider) ID() string {
	return "argocd"
}

func (p *ArgoCDProvider) Label() string {
	return "ArgoCD"
}

func (p *ArgoCDProvider) Direct() bool {
	return false
}

func (p *ArgoCDProvider) Enabled() bool {
	return p != nil && p.Manager != nil && p.Manager.Enabled()
}

func (p *ArgoCDProvider) Capabilities() Capabilities {
	return Capabilities{Scale: true, Rightsize: true, GitOps: true}
}

func (p *ArgoCDProvider) List(ctx context.Context) ([]Workload, error) {
	if p == nil || p.Manager == nil || !p.Manager.Enabled() {
		return nil, nil
	}
	items, err := p.Manager.List(ctx)
	if err != nil {
		return nil, err
	}
	cfg := p.Manager.Config()
	reverse := make(map[string]string, len(cfg.ClusterMap))
	for cluster, providerCluster := range cfg.ClusterMap {
		if current, ok := reverse[providerCluster]; !ok || cluster < current {
			reverse[providerCluster] = cluster
		}
	}
	out := make([]Workload, 0, len(items))
	for i := range items {
		item := &items[i]
		cluster := item.Cluster
		if mapped, ok := reverse[item.Cluster]; ok {
			cluster = mapped
		}
		workload := Workload{
			Provider: p.ID(), ProviderLabel: p.Label(),
			Cluster: cluster, ProviderCluster: item.Cluster,
			Namespace: item.Namespace, Kind: item.Kind, Name: item.Name,
			Application: item.App, URL: item.ArgoURL,
			Repository: item.RepoURL, RepositoryLink: item.RepoLink, Path: item.Path, Revision: item.Revision,
			SyncStatus: item.SyncStatus, HealthStatus: item.HealthStatus,
			AutoSync: item.AutoSync, SelfHeal: item.SelfHeal,
			Warning: warningFromResolved(item),
			Handle:  item,
		}
		if live, err := argocd.ParseWorkload(item.LiveState, ""); err == nil {
			workload.Current = currentFromWorkload(live)
		}
		out = append(out, workload)
	}
	return out, nil
}

func (p *ArgoCDProvider) Resolve(ctx context.Context, cluster, namespace, workload, kind string) (*Workload, error) {
	if p == nil || p.Manager == nil || !p.Manager.Enabled() {
		return nil, ErrNotFound
	}
	resolved, err := p.Manager.Resolve(ctx, cluster, namespace, workload, kind)
	if err != nil {
		if errors.Is(err, argocd.ErrNotFound) {
			return nil, fmt.Errorf("%w: %v", ErrNotFound, err)
		}
		return nil, err
	}
	live, _, err := p.Manager.Workload(ctx, resolved)
	if err != nil {
		return nil, fmt.Errorf("load live workload: %w", err)
	}
	cfg := p.Manager.Config()
	clusterID := resolved.Cluster
	for id, argoCluster := range cfg.ClusterMap {
		if argoCluster == resolved.Cluster {
			clusterID = id
			break
		}
	}
	return &Workload{
		Provider: p.ID(), ProviderLabel: p.Label(),
		Cluster: clusterID, ProviderCluster: resolved.Cluster,
		Namespace: resolved.Namespace, Kind: resolved.Kind, Name: resolved.Name,
		Application: resolved.App, URL: resolved.ArgoURL,
		Repository: resolved.RepoURL, RepositoryLink: resolved.RepoLink, Path: resolved.Path, Revision: resolved.Revision,
		SyncStatus: resolved.SyncStatus, HealthStatus: resolved.HealthStatus,
		AutoSync: resolved.AutoSync, SelfHeal: resolved.SelfHeal,
		Warning: warningFromResolved(resolved),
		Current: currentFromWorkload(live),
		Handle:  resolved,
	}, nil
}

func (p *ArgoCDProvider) Patch(ctx context.Context, workload *Workload, patchType, patch string) error {
	if p == nil || p.Manager == nil {
		return fmt.Errorf("argoCD integration is not configured")
	}
	resolved, ok := workload.Handle.(*argocd.Resolved)
	if !ok {
		return fmt.Errorf("missing ArgoCD resource handle")
	}
	return p.Manager.Patch(ctx, resolved, patchType, patch)
}

func warningFromResolved(item *argocd.Resolved) string {
	switch {
	case item.SelfHeal:
		return "ArgoCD self-heal is enabled: it may revert this live change. Use a Git PR for a durable change."
	case item.AutoSync:
		return "ArgoCD auto-sync is enabled: a future Git change may override this live change."
	default:
		return ""
	}
}

func currentFromWorkload(live argocd.Workload) *Current {
	var replicas *int32
	if live.Spec.Replicas != nil {
		value := *live.Spec.Replicas
		replicas = &value
	}
	out := &Current{Replicas: replicas, Containers: make([]Container, 0, len(live.Spec.Template.Spec.Containers))}
	for _, container := range live.Spec.Template.Spec.Containers {
		out.Containers = append(out.Containers, Container{
			Name:            container.Name,
			CPURequest:      argocd.ParseCPU(container.Resources.Requests["cpu"]),
			RAMRequestBytes: argocd.ParseMemory(container.Resources.Requests["memory"]),
			CPULimit:        argocd.ParseCPU(container.Resources.Limits["cpu"]),
			RAMLimitBytes:   argocd.ParseMemory(container.Resources.Limits["memory"]),
		})
	}
	return out
}
