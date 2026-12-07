package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/argocd"
	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/model"
	"github.com/slim/kubeco/internal/version"
)

type argoAdminRequest struct {
	Enabled                bool              `json:"enabled"`
	URL                    string            `json:"url"`
	Token                  string            `json:"token"`
	Insecure               bool              `json:"insecure"`
	TimeoutSeconds         int               `json:"timeoutSeconds"`
	RefreshIntervalSeconds int               `json:"refreshIntervalSeconds"`
	ClusterMap             map[string]string `json:"clusterMap"`
}

type argoAdminView struct {
	Configured             bool              `json:"configured"`
	Enabled                bool              `json:"enabled"`
	RuntimeEnabled         bool              `json:"runtimeEnabled"`
	URL                    string            `json:"url"`
	Insecure               bool              `json:"insecure"`
	TimeoutSeconds         int               `json:"timeoutSeconds"`
	RefreshIntervalSeconds int               `json:"refreshIntervalSeconds"`
	ClusterMap             map[string]string `json:"clusterMap"`
	HasToken               bool              `json:"hasToken"`
	TokenFile              bool              `json:"tokenFile"`
	Source                 string            `json:"source"`
}

func (s *Server) handleGetArgoSettings(w http.ResponseWriter, r *http.Request) {
	view, err := s.argoAdminView(r)
	if err != nil {
		writeError(w, http.StatusBadGateway, "argoCD settings query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": view})
}

func (s *Server) handleSaveArgoSettings(w http.ResponseWriter, r *http.Request) {
	var req argoAdminRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body", err)
		return
	}
	stored, found, err := s.store.GetArgoSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "argoCD settings query failed", err)
		return
	}
	runtimeCfg := s.argoRuntimeConfig()
	cfg, settings, err := buildArgoConfig(req, stored, found, runtimeCfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid argoCD settings", err)
		return
	}
	if s.argo != nil {
		if err := s.argo.Reload(cfg); err != nil {
			writeError(w, http.StatusBadRequest, "argoCD settings are not usable", err)
			return
		}
	}
	if err := s.store.SaveArgoSettings(r.Context(), settings); err != nil {
		writeError(w, http.StatusBadGateway, "argoCD settings write failed", err)
		return
	}
	view, err := s.argoAdminView(r)
	if err != nil {
		writeError(w, http.StatusBadGateway, "argoCD settings query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": view, "applied": true})
}

func (s *Server) handleTestArgoSettings(w http.ResponseWriter, r *http.Request) {
	var req argoAdminRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body", err)
		return
	}
	stored, found, err := s.store.GetArgoSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "argoCD settings query failed", err)
		return
	}
	cfg, _, err := buildArgoConfig(req, stored, found, s.argoRuntimeConfig())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid argoCD settings", err)
		return
	}
	cfg.Enabled = true
	client, err := argocd.New(cfg, s.logger)
	if err != nil {
		writeError(w, http.StatusBadRequest, "argoCD client could not be created", err)
		return
	}
	apps, err := client.Applications(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "argoCD connection failed", err)
		return
	}
	version, _ := client.ServerVersion(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"applications": len(apps),
		"version":      version,
		"url":          cfg.URL,
	})
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	schedules, err := s.store.GetWorkloadSchedules(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "workload schedules query failed", err)
		return
	}
	savings, err := s.store.GetSavingsSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "savings settings query failed", err)
		return
	}
	view, err := s.argoAdminView(r)
	if err != nil {
		writeError(w, http.StatusBadGateway, "argoCD settings query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version":     version.String(),
		"addr":        s.cfg.Addr,
		"currency":    s.cfg.Currency,
		"schedules":   len(schedules),
		"commitments": len(savings.Commitments),
		"argoCD":      view,
		"direct": func() map[string]any {
			runtimeEnabled, inPlaceResize := false, false
			if s.delivery != nil {
				runtimeEnabled, inPlaceResize = s.delivery.DirectStatus()
			}
			return map[string]any{
				"runtimeEnabled": runtimeEnabled,
				"inPlaceResize":  inPlaceResize,
			}
		}(),
		"generatedAt": time.Now().UTC(),
	})
}

func (s *Server) argoRuntimeConfig() config.ArgoCDConfig {
	if s.argo == nil {
		return config.ArgoCDConfig{}
	}
	return s.argo.Config()
}

func (s *Server) argoAdminView(r *http.Request) (argoAdminView, error) {
	stored, found, err := s.store.GetArgoSettings(r.Context())
	if err != nil {
		return argoAdminView{}, err
	}
	cfg := s.argoRuntimeConfig()
	source := "environment"
	if found && stored.Configured {
		source = "database"
	}
	clusterMap := make(map[string]string, len(cfg.ClusterMap))
	for key, value := range cfg.ClusterMap {
		clusterMap[key] = value
	}
	return argoAdminView{
		Configured:             found && stored.Configured,
		Enabled:                cfg.Enabled,
		RuntimeEnabled:         s.argo != nil && s.argo.Enabled(),
		URL:                    cfg.URL,
		Insecure:               cfg.Insecure,
		TimeoutSeconds:         int(cfg.Timeout.Std() / time.Second),
		RefreshIntervalSeconds: int(cfg.RefreshInterval.Std() / time.Second),
		ClusterMap:             clusterMap,
		HasToken:               cfg.Token != "",
		TokenFile:              cfg.TokenFile != "",
		Source:                 source,
	}, nil
}

func buildArgoConfig(req argoAdminRequest, stored model.ArgoSettings, found bool, runtimeCfg config.ArgoCDConfig) (config.ArgoCDConfig, model.ArgoSettings, error) {
	var out config.ArgoCDConfig
	settings := model.ArgoSettings{Configured: true, ClusterMap: map[string]string{}}
	settings.Enabled = req.Enabled
	settings.URL = strings.TrimRight(strings.TrimSpace(req.URL), "/")
	settings.Insecure = req.Insecure
	settings.TimeoutSeconds = req.TimeoutSeconds
	if settings.TimeoutSeconds <= 0 {
		settings.TimeoutSeconds = 10
	}
	settings.RefreshIntervalSeconds = req.RefreshIntervalSeconds
	if settings.RefreshIntervalSeconds <= 0 {
		settings.RefreshIntervalSeconds = 30
	}
	for key, value := range req.ClusterMap {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key != "" && value != "" {
			settings.ClusterMap[key] = value
		}
	}
	if settings.URL != "" {
		parsed, err := url.Parse(settings.URL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return out, settings, fmt.Errorf("url must be an absolute http or https URL")
		}
	}
	token := strings.TrimSpace(req.Token)
	storedToken := ""
	if found {
		storedToken = strings.TrimSpace(stored.Token)
	}
	settings.Token = token
	if settings.Token == "" {
		settings.Token = storedToken
	}
	effectiveToken := settings.Token
	if effectiveToken == "" {
		effectiveToken = strings.TrimSpace(runtimeCfg.Token)
	}
	tokenFile := runtimeCfg.TokenFile
	if token != "" {
		tokenFile = ""
	}
	if settings.Enabled {
		if settings.URL == "" {
			return out, settings, fmt.Errorf("url is required when argoCD is enabled")
		}
		if effectiveToken == "" && tokenFile == "" {
			return out, settings, fmt.Errorf("token is required when argoCD is enabled")
		}
	}
	out = config.ArgoCDConfig{
		Enabled:         settings.Enabled,
		URL:             settings.URL,
		Token:           effectiveToken,
		TokenFile:       tokenFile,
		Insecure:        settings.Insecure,
		Timeout:         config.Duration(time.Duration(settings.TimeoutSeconds) * time.Second),
		RefreshInterval: config.Duration(time.Duration(settings.RefreshIntervalSeconds) * time.Second),
		ClusterMap:      settings.ClusterMap,
	}
	return out, settings, nil
}

func (s *Server) handleResetArgoSettings(w http.ResponseWriter, r *http.Request) {
	if err := s.store.SaveArgoSettings(r.Context(), model.ArgoSettings{Configured: false, ClusterMap: map[string]string{}}); err != nil {
		writeError(w, http.StatusBadGateway, "argoCD settings reset failed", err)
		return
	}
	if s.argo != nil {
		if err := s.argo.Reload(s.envArgo); err != nil {
			writeError(w, http.StatusInternalServerError, "environment argoCD settings could not be applied", err)
			return
		}
	}
	view, err := s.argoAdminView(r)
	if err != nil {
		writeError(w, http.StatusBadGateway, "argoCD settings query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": view, "applied": true})
}
