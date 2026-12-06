package clickhouse

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/slim/kubeco/internal/model"
)

const argoSettingsKey = "argocd"

func (s *Store) GetArgoSettings(ctx context.Context) (model.ArgoSettings, bool, error) {
	settings := model.ArgoSettings{ClusterMap: map[string]string{}}
	rows, err := s.conn.Query(ctx, "SELECT value FROM app_settings FINAL WHERE key = ?", argoSettingsKey)
	if err != nil {
		return settings, false, fmt.Errorf("query argoCD settings: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return settings, false, rows.Err()
	}
	var raw string
	if err := rows.Scan(&raw); err != nil {
		return settings, false, fmt.Errorf("scan argoCD settings: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return settings, false, fmt.Errorf("decode argoCD settings: %w", err)
	}
	if settings.ClusterMap == nil {
		settings.ClusterMap = map[string]string{}
	}
	return settings, true, rows.Err()
}

func (s *Store) SaveArgoSettings(ctx context.Context, settings model.ArgoSettings) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("encode argoCD settings: %w", err)
	}
	if err := s.conn.Exec(ctx, "INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)",
		argoSettingsKey, string(data), time.Now().UTC()); err != nil {
		return fmt.Errorf("save argoCD settings: %w", err)
	}
	return nil
}
