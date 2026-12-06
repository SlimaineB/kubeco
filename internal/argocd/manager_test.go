package argocd

import (
	"context"
	"log/slog"
	"testing"

	"github.com/slim/kubeco/internal/config"
)

func TestManagerDisabledThenReload(t *testing.T) {
	manager := NewManager(config.ArgoCDConfig{}, slog.Default())
	if manager.Enabled() {
		t.Fatal("expected disabled manager")
	}
	if _, err := manager.Resolve(context.Background(), "c", "n", "w", ""); err == nil {
		t.Fatal("expected not-configured error")
	}
	cfg := config.ArgoCDConfig{Enabled: true, URL: "https://argo.example.com", Token: "token"}
	if err := manager.Reload(cfg); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if !manager.Enabled() {
		t.Fatal("expected enabled manager after reload")
	}
	if got := manager.Config().URL; got != cfg.URL {
		t.Fatalf("unexpected config URL %q", got)
	}
}
