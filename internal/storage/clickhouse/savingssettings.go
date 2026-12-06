package clickhouse

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/slim/kubeco/internal/model"
)

const savingsSettingsKey = "savings"

func (s *Store) GetSavingsSettings(ctx context.Context) (model.SavingsSettings, error) {
	settings := model.DefaultSavingsSettings()
	rows, err := s.conn.Query(ctx, "SELECT value FROM app_settings FINAL WHERE key = ?", savingsSettingsKey)
	if err != nil {
		return settings, fmt.Errorf("query savings settings: %w", err)
	}
	defer rows.Close()
	var raw string
	if !rows.Next() {
		return settings, rows.Err()
	}
	if err := rows.Scan(&raw); err != nil {
		return settings, fmt.Errorf("scan savings settings: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return settings, fmt.Errorf("decode savings settings: %w", err)
	}
	defaults := model.DefaultSavingsSettings()
	if settings.MonthlyHours <= 0 {
		settings.MonthlyHours = defaults.MonthlyHours
	}
	if len(settings.OperatingDays) == 0 {
		settings.OperatingDays = defaults.OperatingDays
	}
	if settings.OperatingStart == "" {
		settings.OperatingStart = defaults.OperatingStart
	}
	if settings.OperatingEnd == "" {
		settings.OperatingEnd = defaults.OperatingEnd
	}
	if settings.OperatingTimezone == "" {
		settings.OperatingTimezone = defaults.OperatingTimezone
	}
	if settings.Commitments == nil {
		settings.Commitments = []model.Commitment{}
	}
	if settings.UseOperatingHours {
		settings.MonthlyHours = settings.EffectiveMonthlyHours()
	}
	return settings, rows.Err()
}

func (s *Store) SaveSavingsSettings(ctx context.Context, settings model.SavingsSettings) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("encode savings settings: %w", err)
	}
	if err := s.conn.Exec(ctx, "INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)",
		savingsSettingsKey, string(data), time.Now().UTC()); err != nil {
		return fmt.Errorf("save savings settings: %w", err)
	}
	return nil
}
