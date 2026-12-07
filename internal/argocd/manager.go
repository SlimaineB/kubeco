package argocd

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/model"
)

type Manager struct {
	mu       sync.RWMutex
	cfg      config.ArgoCDConfig
	client   *Client
	resolver *Resolver
	logger   *slog.Logger
}

func NewManager(cfg config.ArgoCDConfig, logger *slog.Logger) *Manager {
	m := &Manager{logger: logger}
	if err := m.Reload(cfg); err != nil && logger != nil {
		logger.Warn("argoCD integration disabled", "err", err)
	}
	return m
}

func (m *Manager) Reload(cfg config.ArgoCDConfig) error {
	client, err := New(cfg, m.logger)
	if err != nil {
		return err
	}
	resolver := NewResolver(client, cfg.RefreshInterval.Std(), m.logger)
	m.mu.Lock()
	m.cfg = cfg
	m.client = client
	m.resolver = resolver
	m.mu.Unlock()
	return nil
}

func (m *Manager) Enabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.resolver != nil
}

func (m *Manager) Config() config.ArgoCDConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	clusterMap := make(map[string]string, len(m.cfg.ClusterMap))
	for key, value := range m.cfg.ClusterMap {
		clusterMap[key] = value
	}
	cfg := m.cfg
	cfg.ClusterMap = clusterMap
	return cfg
}

func (m *Manager) Settings() model.ArgoSettings {
	return SettingsFromConfig(m.Config())
}

func (m *Manager) Resolver() *Resolver {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.resolver
}

func (m *Manager) List(ctx context.Context) ([]Resolved, error) {
	resolver := m.Resolver()
	if resolver == nil {
		return nil, fmt.Errorf("argoCD integration is not configured")
	}
	return resolver.List(ctx)
}

func (m *Manager) Resolve(ctx context.Context, cluster, namespace, workload, kind string) (*Resolved, error) {
	resolver := m.Resolver()
	if resolver == nil {
		return nil, fmt.Errorf("argoCD integration is not configured")
	}
	return resolver.Resolve(ctx, cluster, namespace, workload, kind)
}

func (m *Manager) Workload(ctx context.Context, item *Resolved) (Workload, string, error) {
	resolver := m.Resolver()
	if resolver == nil {
		return Workload{}, "", fmt.Errorf("argoCD integration is not configured")
	}
	return resolver.Workload(ctx, item)
}

func (m *Manager) Patch(ctx context.Context, item *Resolved, patchType, patch string) error {
	resolver := m.Resolver()
	if resolver == nil {
		return fmt.Errorf("argoCD integration is not configured")
	}
	return resolver.Patch(ctx, item, patchType, patch)
}
