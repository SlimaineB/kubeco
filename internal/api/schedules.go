package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/model"
)

type scheduleView struct {
	model.WorkloadSchedule
	Managed         bool   `json:"managed"`
	Active          bool   `json:"active"`
	DesiredReplicas int32  `json:"desiredReplicas"`
	NextChange      string `json:"nextChange,omitempty"`
}

func (s *Server) handleGetSchedules(w http.ResponseWriter, r *http.Request) {
	schedules, err := s.store.GetWorkloadSchedules(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "workload schedules query failed", err)
		return
	}
	now := time.Now()
	views := make([]scheduleView, 0, len(schedules))
	for _, schedule := range schedules {
		views = append(views, buildScheduleView(schedule, now))
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedules": views})
}

func (s *Server) handleSaveSchedule(w http.ResponseWriter, r *http.Request) {
	var req model.WorkloadSchedule
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body", err)
		return
	}
	schedule, err := normalizeWorkloadSchedule(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid workload schedule", err)
		return
	}
	schedules, err := s.store.GetWorkloadSchedules(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "workload schedules query failed", err)
		return
	}
	replaced := false
	if schedule.ID != "" {
		for i := range schedules {
			if schedules[i].ID == schedule.ID {
				schedules[i] = schedule
				replaced = true
				break
			}
		}
	}
	if !replaced {
		for i := range schedules {
			if scheduleTargetKey(schedules[i]) == scheduleTargetKey(schedule) {
				schedule.ID = schedules[i].ID
				schedules[i] = schedule
				replaced = true
				break
			}
		}
	}
	if !replaced {
		schedules = append(schedules, schedule)
	}
	if err := s.store.SaveWorkloadSchedules(r.Context(), schedules); err != nil {
		writeError(w, http.StatusBadGateway, "workload schedules write failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"schedule": buildScheduleView(schedule, time.Now())})
}

func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "schedule id is required", nil)
		return
	}
	schedules, err := s.store.GetWorkloadSchedules(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "workload schedules query failed", err)
		return
	}
	out := schedules[:0]
	found := false
	for _, schedule := range schedules {
		if schedule.ID == id {
			found = true
			continue
		}
		out = append(out, schedule)
	}
	if !found {
		writeError(w, http.StatusNotFound, "schedule not found", nil)
		return
	}
	if err := s.store.SaveWorkloadSchedules(r.Context(), out); err != nil {
		writeError(w, http.StatusBadGateway, "workload schedules write failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func normalizeOperatingWindow(days []int, start, end, timezone string) ([]int, string, string, string, error) {
	defaults := model.DefaultSavingsSettings()
	for _, day := range days {
		if day < 1 || day > 7 {
			return nil, "", "", "", fmt.Errorf("operating days must be between 1 (Monday) and 7 (Sunday)")
		}
	}
	days = model.NormalizeOperatingDays(days)
	if len(days) == 0 {
		days = model.NormalizeOperatingDays(defaults.OperatingDays)
	}
	start = strings.TrimSpace(start)
	if start == "" {
		start = defaults.OperatingStart
	}
	end = strings.TrimSpace(end)
	if end == "" {
		end = defaults.OperatingEnd
	}
	if _, err := model.ParseClock(start); err != nil {
		return nil, "", "", "", err
	}
	if _, err := model.ParseClock(end); err != nil {
		return nil, "", "", "", err
	}
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		timezone = defaults.OperatingTimezone
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return nil, "", "", "", fmt.Errorf("invalid timezone %q", timezone)
	}
	return days, start, end, timezone, nil
}

func normalizeWorkloadSchedule(in model.WorkloadSchedule) (model.WorkloadSchedule, error) {
	out := in
	out.ID = strings.TrimSpace(out.ID)
	out.Name = strings.TrimSpace(out.Name)
	out.Cluster = strings.TrimSpace(out.Cluster)
	out.Namespace = strings.TrimSpace(out.Namespace)
	out.Workload = strings.TrimSpace(out.Workload)
	out.Kind = strings.TrimSpace(out.Kind)
	if out.Cluster == "" || out.Namespace == "" || out.Workload == "" {
		return out, fmt.Errorf("cluster, namespace and workload are required")
	}
	switch out.Kind {
	case "", "Deployment", "StatefulSet", "Rollout":
	default:
		return out, fmt.Errorf("kind must be Deployment, StatefulSet or Rollout")
	}
	if out.Replicas <= 0 {
		out.Replicas = 1
	}
	if out.Replicas > 1000 {
		return out, fmt.Errorf("replicas must be between 1 and 1000")
	}
	days, start, end, timezone, err := normalizeOperatingWindow(out.OperatingDays, out.OperatingStart, out.OperatingEnd, out.OperatingTimezone)
	if err != nil {
		return out, err
	}
	out.OperatingDays = days
	out.OperatingStart = start
	out.OperatingEnd = end
	out.OperatingTimezone = timezone
	if out.Name == "" {
		out.Name = out.Namespace + "/" + out.Workload
	}
	if out.ID == "" {
		out.ID = fmt.Sprintf("sched-%d", time.Now().UnixNano())
	}
	return out, nil
}

func scheduleTargetKey(schedule model.WorkloadSchedule) string {
	return strings.Join([]string{schedule.Cluster, schedule.Namespace, schedule.Workload, schedule.Kind}, "\x00")
}

func matchSchedule(schedules []model.WorkloadSchedule, cluster, namespace, workload, kind string) (model.WorkloadSchedule, bool) {
	for _, schedule := range schedules {
		if schedule.Cluster != cluster || schedule.Namespace != namespace || schedule.Workload != workload {
			continue
		}
		if kind != "" && schedule.Kind != "" && schedule.Kind != kind {
			continue
		}
		return schedule, true
	}
	return model.WorkloadSchedule{}, false
}

func buildScheduleView(schedule model.WorkloadSchedule, now time.Time) scheduleView {
	view := scheduleView{WorkloadSchedule: schedule}
	if !schedule.Enabled {
		return view
	}
	view.Managed = true
	view.Active = schedule.ActiveAt(now)
	if schedule.ActiveAt(now) || !schedule.ScaleToZero {
		view.DesiredReplicas = schedule.Replicas
	} else {
		view.DesiredReplicas = 0
	}
	if next, ok := schedule.NextChange(now); ok {
		view.NextChange = next.UTC().Format(time.RFC3339)
	}
	return view
}
