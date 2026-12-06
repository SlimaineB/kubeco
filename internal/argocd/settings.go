package argocd

import (
	"time"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/model"
)

func SettingsFromConfig(cfg config.ArgoCDConfig) model.ArgoSettings {
	clusterMap := make(map[string]string, len(cfg.ClusterMap))
	for key, value := range cfg.ClusterMap {
		clusterMap[key] = value
	}
	return model.ArgoSettings{
		Configured:             true,
		Enabled:                cfg.Enabled,
		URL:                    cfg.URL,
		Token:                  cfg.Token,
		Insecure:               cfg.Insecure,
		TimeoutSeconds:         int(cfg.Timeout.Std() / time.Second),
		RefreshIntervalSeconds: int(cfg.RefreshInterval.Std() / time.Second),
		ClusterMap:             clusterMap,
	}
}

func ConfigFromSettings(settings model.ArgoSettings) config.ArgoCDConfig {
	clusterMap := make(map[string]string, len(settings.ClusterMap))
	for key, value := range settings.ClusterMap {
		clusterMap[key] = value
	}
	timeout := time.Duration(settings.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	refresh := time.Duration(settings.RefreshIntervalSeconds) * time.Second
	if refresh <= 0 {
		refresh = 30 * time.Second
	}
	return config.ArgoCDConfig{
		Enabled:         settings.Enabled,
		URL:             settings.URL,
		Token:           settings.Token,
		Insecure:        settings.Insecure,
		Timeout:         config.Duration(timeout),
		RefreshInterval: config.Duration(refresh),
		ClusterMap:      clusterMap,
	}
}
