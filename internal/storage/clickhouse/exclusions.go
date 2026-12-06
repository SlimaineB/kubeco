package clickhouse

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/model"
)

const exclusionSettingsKey = "exclusions"

func (s *Store) GetExclusionSettings(ctx context.Context) (model.ExclusionSettings, error) {
	settings := model.ExclusionSettings{Rules: []model.ExclusionRule{}}
	rows, err := s.conn.Query(ctx, "SELECT value FROM app_settings FINAL WHERE key = ?", exclusionSettingsKey)
	if err != nil {
		return settings, fmt.Errorf("query exclusion settings: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return settings, rows.Err()
	}
	var raw string
	if err := rows.Scan(&raw); err != nil {
		return settings, fmt.Errorf("scan exclusion settings: %w", err)
	}
	if raw == "" {
		return settings, nil
	}
	if err := json.Unmarshal([]byte(raw), &settings); err != nil {
		return settings, fmt.Errorf("decode exclusion settings: %w", err)
	}
	if settings.Rules == nil {
		settings.Rules = []model.ExclusionRule{}
	}
	return settings, rows.Err()
}

func (s *Store) SaveExclusionSettings(ctx context.Context, settings model.ExclusionSettings) error {
	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("encode exclusion settings: %w", err)
	}
	if err := s.conn.Exec(ctx, "INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)",
		exclusionSettingsKey, string(data), time.Now().UTC()); err != nil {
		return fmt.Errorf("save exclusion settings: %w", err)
	}
	return nil
}

func appendExclusionClauses(sb *strings.Builder, args *[]any, settings model.ExclusionSettings, allowLabels bool, allowed map[string]bool) {
	for _, rule := range settings.Rules {
		if strings.HasPrefix(rule.Field, "label:") {
			if !allowLabels {
				continue
			}
			key := strings.TrimPrefix(rule.Field, "label:")
			if !labelKeyRe.MatchString(key) || len(rule.Values) == 0 {
				continue
			}
			sb.WriteString(" AND labels[?] NOT IN (")
			sb.WriteString(placeholders(len(rule.Values)))
			sb.WriteString(")")
			*args = append(*args, key)
			for _, value := range rule.Values {
				*args = append(*args, value)
			}
			continue
		}
		if !allowed[rule.Field] {
			continue
		}
		appendExcludeFilter(sb, args, rule.Field, rule.Values)
	}
}

func exclusionsNeedRaw(settings model.ExclusionSettings) bool {
	for _, rule := range settings.Rules {
		if rule.Field == "pod" || rule.Field == "node" || strings.HasPrefix(rule.Field, "label:") {
			return true
		}
	}
	return false
}
