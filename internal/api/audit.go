package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/slim/kubeco/internal/delivery"
	"github.com/slim/kubeco/internal/model"
)

func (s *Server) handleListActionAudits(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid limit", err)
			return
		}
		limit = parsed
	}
	query := r.URL.Query()
	items, err := s.store.ListActionAudits(r.Context(), model.ActionAuditQuery{
		Cluster:   strings.TrimSpace(query.Get("cluster")),
		Namespace: strings.TrimSpace(query.Get("namespace")),
		Kind:      strings.TrimSpace(query.Get("kind")),
		Workload:  strings.TrimSpace(query.Get("workload")),
		Limit:     limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list action history failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) recordActionAudit(ctx context.Context, audit model.ActionAudit) {
	if s.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.store.InsertActionAudit(ctx, audit); err != nil {
		s.logger.Error("record action audit", "error", err)
	}
}

func actionAuditFromRequest(r *http.Request, item *delivery.Workload, action, status, message string, before, after any) model.ActionAudit {
	cluster := item.Cluster
	if cluster == "" {
		cluster = strings.TrimSpace(r.URL.Query().Get("cluster"))
	}
	return model.ActionAudit{
		ID:        uuid.NewString(),
		Timestamp: time.Now().UTC(),
		Actor:     actorFromRequest(r),
		Provider:  item.Provider,
		Action:    action,
		Cluster:   cluster,
		Namespace: item.Namespace,
		Kind:      item.Kind,
		Workload:  item.Name,
		Status:    status,
		Message:   message,
		Before:    auditJSON(before),
		After:     auditJSON(after),
	}
}

func actorFromRequest(r *http.Request) string {
	for _, header := range []string{"X-Kubeco-Actor", "X-Forwarded-User", "X-Remote-User"} {
		if value := strings.TrimSpace(r.Header.Get(header)); value != "" {
			return value
		}
	}
	return "ui"
}

func auditJSON(value any) string {
	if value == nil {
		return ""
	}
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(data)
}
