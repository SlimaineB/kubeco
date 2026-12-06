package api

import (
	"testing"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/model"
)

func TestBuildArgoConfigKeepsStoredToken(t *testing.T) {
	stored := model.ArgoSettings{Configured: true, Token: "stored-token"}
	req := argoAdminRequest{Enabled: true, URL: "https://argo.example.com"}
	cfg, settings, err := buildArgoConfig(req, stored, true, config.ArgoCDConfig{})
	if err != nil {
		t.Fatalf("build config: %v", err)
	}
	if cfg.Token != "stored-token" || settings.Token != "stored-token" {
		t.Fatalf("expected stored token to be preserved, got cfg=%q settings=%q", cfg.Token, settings.Token)
	}
	if !cfg.Enabled || cfg.URL != "https://argo.example.com" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestBuildArgoConfigFallsBackToRuntimeTokenWithoutPersistingIt(t *testing.T) {
	req := argoAdminRequest{Enabled: true, URL: "https://argo.example.com"}
	runtime := config.ArgoCDConfig{Token: "env-token"}
	cfg, settings, err := buildArgoConfig(req, model.ArgoSettings{}, false, runtime)
	if err != nil {
		t.Fatalf("build config: %v", err)
	}
	if cfg.Token != "env-token" {
		t.Fatalf("expected runtime token, got %q", cfg.Token)
	}
	if settings.Token != "" {
		t.Fatalf("environment token must not be persisted, got %q", settings.Token)
	}
}

func TestBuildArgoConfigRequiresTokenWhenEnabled(t *testing.T) {
	req := argoAdminRequest{Enabled: true, URL: "https://argo.example.com"}
	if _, _, err := buildArgoConfig(req, model.ArgoSettings{}, false, config.ArgoCDConfig{}); err == nil {
		t.Fatal("expected token validation error")
	}
}

func TestBuildArgoConfigValidatesURL(t *testing.T) {
	req := argoAdminRequest{Enabled: true, URL: "ftp://argo.example.com", Token: "token"}
	if _, _, err := buildArgoConfig(req, model.ArgoSettings{}, false, config.ArgoCDConfig{}); err == nil {
		t.Fatal("expected URL validation error")
	}
}

func TestBuildArgoConfigAcceptsDisabledWithoutToken(t *testing.T) {
	req := argoAdminRequest{Enabled: false, URL: ""}
	cfg, _, err := buildArgoConfig(req, model.ArgoSettings{}, false, config.ArgoCDConfig{})
	if err != nil {
		t.Fatalf("build disabled config: %v", err)
	}
	if cfg.Enabled {
		t.Fatal("expected disabled config")
	}
}
