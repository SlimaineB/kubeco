package clickhouse

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/slim/kubeco/internal/model"
)

const workloadSchedulesKey = "schedules"

func (s *Store) GetWorkloadSchedules(ctx context.Context) ([]model.WorkloadSchedule, error) {
	schedules := []model.WorkloadSchedule{}
	rows, err := s.conn.Query(ctx, "SELECT value FROM app_settings FINAL WHERE key = ?", workloadSchedulesKey)
	if err != nil {
		return schedules, fmt.Errorf("query workload schedules: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return schedules, rows.Err()
	}
	var raw string
	if err := rows.Scan(&raw); err != nil {
		return schedules, fmt.Errorf("scan workload schedules: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &schedules); err != nil {
		return schedules, fmt.Errorf("decode workload schedules: %w", err)
	}
	if schedules == nil {
		schedules = []model.WorkloadSchedule{}
	}
	return schedules, rows.Err()
}

func (s *Store) SaveWorkloadSchedules(ctx context.Context, schedules []model.WorkloadSchedule) error {
	if schedules == nil {
		schedules = []model.WorkloadSchedule{}
	}
	data, err := json.Marshal(schedules)
	if err != nil {
		return fmt.Errorf("encode workload schedules: %w", err)
	}
	if err := s.conn.Exec(ctx, "INSERT INTO app_settings (key, value, updated_at) VALUES (?, ?, ?)",
		workloadSchedulesKey, string(data), time.Now().UTC()); err != nil {
		return fmt.Errorf("save workload schedules: %w", err)
	}
	return nil
}
