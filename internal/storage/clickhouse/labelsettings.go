package clickhouse

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/slim/kubeco/internal/model"
)

const labelSettingsKey = "labels"

func (s *Store) GetLabelSettings(ctx context.Context) (model.LabelSettings, error) {
	settings := model.LabelSettings{Hidden: []string{}, Aliases: []model.LabelAlias{}}
	rows, err := s.conn.Query(ctx, "SELECT value FROM app_settings FINAL WHERE key = ?", labelSettingsKey)
	if err != nil {
		return settings, fmt.Errorf("query label settings: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return settings, rows.Err()
	}
	var raw string
	if err := rows.Scan(&raw); err != nil {
		return settings, fmt.Errorf("scan label settings: %w", err)
	}
	if raw == "" {
		return settings, nil
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return settings, fmt.Errorf("decode label settings: %w", err)
	}
	if settings.Hidden == nil {
		settings.Hidden = []string{}
	}
	if settings.Aliases == nil {
		settings.Aliases = []model.LabelAlias{}
	}
	return settings, rows.Err()
}

func (s *Store) SaveLabelSettings(ctx context.Context, settings model.LabelSettings) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("encode label settings: %w", err)
	}
	if err := s.conn.Exec(ctx, "INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)",
		labelSettingsKey, string(data), time.Now().UTC()); err != nil {
		return fmt.Errorf("save label settings: %w", err)
	}
	return nil
}
