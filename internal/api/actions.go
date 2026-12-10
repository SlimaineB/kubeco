package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/argocd"
	"github.com/slim/kubeco/internal/delivery"
)

type actionArgo struct {
	Application  string `json:"application"`
	URL          string `json:"url"`
	RepoURL      string `json:"repoUrl"`
	RepoLink     string `json:"repoLink"`
	Path         string `json:"path,omitempty"`
	Revision     string `json:"revision,omitempty"`
	SyncStatus   string `json:"syncStatus,omitempty"`
	HealthStatus string `json:"healthStatus,omitempty"`
	AutoSync     bool   `json:"autoSync"`
	SelfHeal     bool   `json:"selfHeal"`
}

type actionResource struct {
	Cluster   string `json:"cluster"`
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Scalable  bool   `json:"scalable"`
}

type actionContainer struct {
	Name            string  `json:"name"`
	CPURequest      float64 `json:"cpuRequest"`
	RAMRequestBytes float64 `json:"ramRequestBytes"`
	CPULimit        float64 `json:"cpuLimit"`
	RAMLimitBytes   float64 `json:"ramLimitBytes"`
}

type actionCurrent struct {
	Replicas   *int32            `json:"replicas"`
	Containers []actionContainer `json:"containers"`
}

type actionEconomics struct {
	Currency            string  `json:"currency"`
	MonthlyHours        float64 `json:"monthlyHours"`
	CPUPricePerCoreHour float64 `json:"cpuPricePerCoreHour"`
	RAMPricePerByteHour float64 `json:"ramPricePerByteHour"`
}

type actionPreviewResponse struct {
	Available     bool                 `json:"available"`
	Reason        string               `json:"reason,omitempty"`
	Provider      string               `json:"provider,omitempty"`
	ProviderLabel string               `json:"providerLabel,omitempty"`
	Argo          *actionArgo          `json:"argo,omitempty"`
	Resource      *actionResource      `json:"resource,omitempty"`
	Current       *actionCurrent       `json:"current,omitempty"`
	Pods          *delivery.PodSummary `json:"pods,omitempty"`
	Warning       string               `json:"warning,omitempty"`
	Schedule      *scheduleView        `json:"schedule,omitempty"`
	Economics     *actionEconomics     `json:"economics,omitempty"`
}

type scaleRequest struct {
	Cluster   string `json:"cluster"`
	Namespace string `json:"namespace"`
	Workload  string `json:"workload"`
	Kind      string `json:"kind"`
	Replicas  *int32 `json:"replicas"`
}

type rightsizeRequest struct {
	Cluster   string  `json:"cluster"`
	Namespace string  `json:"namespace"`
	Workload  string  `json:"workload"`
	Kind      string  `json:"kind"`
	CPUCores  float64 `json:"cpuCores"`
	RAMBytes  float64 `json:"ramBytes"`
}

type actionApplied struct {
	Name            string  `json:"name"`
	CPURequest      float64 `json:"cpuRequest"`
	RAMRequestBytes float64 `json:"ramRequestBytes"`
}

type actionRightsizeSnapshot struct {
	Replicas   int32           `json:"replicas"`
	Containers []actionApplied `json:"containers"`
}

type actionScaleSnapshot struct {
	Replicas        int32   `json:"replicas"`
	CPURequest      float64 `json:"cpuRequest"`
	RAMRequestBytes float64 `json:"ramRequestBytes"`
}

func scaleAuditSnapshot(current *delivery.Current, replicas int32) actionScaleSnapshot {
	cpu, ram := current.RequestTotals()
	return actionScaleSnapshot{
		Replicas:        replicas,
		CPURequest:      cpu * float64(replicas),
		RAMRequestBytes: ram * float64(replicas),
	}
}

type actionAppliedResponse struct {
	OK              bool            `json:"ok"`
	Message         string          `json:"message"`
	Provider        string          `json:"provider,omitempty"`
	ProviderLabel   string          `json:"providerLabel,omitempty"`
	Argo            *actionArgo     `json:"argo,omitempty"`
	Resource        *actionResource `json:"resource,omitempty"`
	Applied         []actionApplied `json:"applied,omitempty"`
	InPlace         bool            `json:"inPlace,omitempty"`
	TemplateUpdated bool            `json:"templateUpdated,omitempty"`
	ResizedPods     int             `json:"resizedPods,omitempty"`
	SkippedPods     int             `json:"skippedPods,omitempty"`
}

func (s *Server) handleActionPreview(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	cluster, namespace, workload, kind := p.Get("cluster"), p.Get("namespace"), p.Get("workload"), p.Get("kind")
	if err := validateActionTarget(cluster, namespace, workload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid action target", err)
		return
	}
	preview := s.actionPreview(r.Context(), cluster, namespace, workload, kind)
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) actionPreview(ctx context.Context, cluster, namespace, workload, kind string) actionPreviewResponse {
	if s.delivery == nil || !s.delivery.Enabled() {
		return actionPreviewResponse{Available: false, Reason: "no delivery provider is configured"}
	}
	item, err := s.delivery.Resolve(ctx, cluster, namespace, workload, kind)
	if err != nil {
		return actionPreviewResponse{Available: false, Reason: err.Error()}
	}
	preview := actionPreviewResponse{
		Available:     true,
		Provider:      item.Provider,
		ProviderLabel: item.ProviderLabel,
		Argo:          actionArgoInfo(item),
		Resource:      actionResourceInfo(item),
		Current:       actionCurrentFromDelivery(item.Current),
		Pods:          item.Pods,
		Warning:       item.Warning,
		Economics:     s.actionEconomics(ctx, item.Cluster),
	}
	if schedules, err := s.store.GetWorkloadSchedules(ctx); err == nil {
		if schedule, ok := matchSchedule(schedules, cluster, namespace, workload, item.Kind); ok {
			view := buildScheduleView(schedule, time.Now())
			preview.Schedule = &view
		}
	}
	return preview
}

func (s *Server) handleActionScale(w http.ResponseWriter, r *http.Request) {
	if s.delivery == nil || !s.delivery.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "no delivery provider is configured", nil)
		return
	}
	var req scaleRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body", err)
		return
	}
	if err := validateActionTarget(req.Cluster, req.Namespace, req.Workload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid action target", err)
		return
	}
	if req.Replicas == nil || *req.Replicas < 0 || *req.Replicas > 1000 {
		writeError(w, http.StatusBadRequest, "invalid replicas", fmt.Errorf("replicas must be between 0 and 1000"))
		return
	}
	item, err := s.delivery.Resolve(r.Context(), req.Cluster, req.Namespace, req.Workload, req.Kind)
	if err != nil {
		writeError(w, http.StatusNotFound, "workload not found", err)
		return
	}
	if !scalableKind(item.Kind) {
		writeError(w, http.StatusUnprocessableEntity, "workload cannot be scaled", fmt.Errorf("%s is not a scalable workload", item.Kind))
		return
	}
	previous := int32(0)
	if item.Current != nil && item.Current.Replicas != nil {
		previous = *item.Current.Replicas
	}
	beforeScale := scaleAuditSnapshot(item.Current, previous)
	afterScale := scaleAuditSnapshot(item.Current, *req.Replicas)
	patch, _ := json.Marshal(map[string]any{"spec": map[string]any{"replicas": *req.Replicas}})
	if err := s.delivery.Patch(r.Context(), item, "merge", string(patch)); err != nil {
		s.recordActionAudit(r.Context(), actionAuditFromRequest(r, item, "scale", "error", err.Error(), beforeScale, afterScale))
		writeError(w, http.StatusBadGateway, item.ProviderLabel+" scale failed", err)
		return
	}
	s.recordActionAudit(r.Context(), actionAuditFromRequest(r, item, "scale", "success", fmt.Sprintf("scaled to %d replica(s)", *req.Replicas), beforeScale, afterScale))
	s.logger.Info("workload scaled",
		"provider", item.Provider, "cluster", req.Cluster, "namespace", req.Namespace, "workload", req.Workload,
		"application", item.Application, "previous", previous, "replicas", *req.Replicas)
	message := fmt.Sprintf("scaled %s/%s to %d replica(s)", req.Namespace, req.Workload, *req.Replicas)
	writeJSON(w, http.StatusOK, actionAppliedResponse{
		OK: true, Message: message, Provider: item.Provider, ProviderLabel: item.ProviderLabel,
		Argo: actionArgoInfo(item), Resource: actionResourceInfo(item),
	})
}

func (s *Server) handleActionRightsize(w http.ResponseWriter, r *http.Request) {
	if s.delivery == nil || !s.delivery.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "no delivery provider is configured", nil)
		return
	}
	var req rightsizeRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body", err)
		return
	}
	if err := validateActionTarget(req.Cluster, req.Namespace, req.Workload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid action target", err)
		return
	}
	if req.CPUCores <= 0 || req.RAMBytes <= 0 || req.CPUCores > 1024 || req.RAMBytes > 1<<40 {
		writeError(w, http.StatusBadRequest, "invalid requests", fmt.Errorf("CPU must be 0-1024 cores and RAM must be 0-1TiB"))
		return
	}
	item, err := s.delivery.Resolve(r.Context(), req.Cluster, req.Namespace, req.Workload, req.Kind)
	if err != nil {
		writeError(w, http.StatusNotFound, "workload not found", err)
		return
	}
	targets, applied, err := buildRightsizeTargets(item.Current, req.CPUCores, req.RAMBytes)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "rightsize failed", err)
		return
	}
	before := make([]actionApplied, 0, len(item.Current.Containers))
	for _, container := range item.Current.Containers {
		before = append(before, actionApplied{
			Name:            container.Name,
			CPURequest:      container.CPURequest,
			RAMRequestBytes: container.RAMRequestBytes,
		})
	}
	replicas := item.Current.ReplicaCount()
	if replicas <= 0 {
		replicas = 1
	}
	beforeSnapshot := actionRightsizeSnapshot{Replicas: replicas, Containers: before}
	afterSnapshot := actionRightsizeSnapshot{Replicas: replicas, Containers: applied}
	result, resizeErr := s.delivery.Resize(r.Context(), item, targets)
	if errors.Is(resizeErr, delivery.ErrResizeUnsupported) {
		if item.Kind == "Pod" {
			writeError(w, http.StatusUnprocessableEntity, "rightsize failed", fmt.Errorf("in-place resize is disabled for standalone pods"))
			return
		}
		patch, err := buildRightsizePatch(item.Current, targets)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "rightsize failed", err)
			return
		}
		if err := s.delivery.Patch(r.Context(), item, "json", patch); err != nil {
			s.recordActionAudit(r.Context(), actionAuditFromRequest(r, item, "rightsize", "error", err.Error(), beforeSnapshot, afterSnapshot))
			writeError(w, http.StatusBadGateway, item.ProviderLabel+" rightsize failed", err)
			return
		}
		message := fmt.Sprintf("updated resource requests for %s/%s; the workload template changed, so the provider may roll out pods", req.Namespace, req.Workload)
		s.recordActionAudit(r.Context(), actionAuditFromRequest(r, item, "rightsize", "success", message, beforeSnapshot, afterSnapshot))
		s.logger.Info("workload rightsized via template patch",
			"provider", item.Provider, "cluster", req.Cluster, "namespace", req.Namespace, "workload", req.Workload,
			"application", item.Application, "cpu_cores", req.CPUCores, "ram_bytes", req.RAMBytes)
		writeJSON(w, http.StatusOK, actionAppliedResponse{
			OK: true, Message: message, Provider: item.Provider, ProviderLabel: item.ProviderLabel,
			Argo: actionArgoInfo(item), Resource: actionResourceInfo(item), Applied: applied, TemplateUpdated: true,
		})
		return
	}
	if resizeErr != nil && result.Resized == 0 {
		s.recordActionAudit(r.Context(), actionAuditFromRequest(r, item, "rightsize", "error", resizeErr.Error(), beforeSnapshot, afterSnapshot))
		writeError(w, http.StatusBadGateway, item.ProviderLabel+" rightsize failed", resizeErr)
		return
	}
	message := result.Message
	if message == "" {
		message = fmt.Sprintf("resized %d pod(s) in place", result.Resized)
	}
	status := "success"
	if resizeErr != nil {
		message += "; " + resizeErr.Error()
		status = "warning"
	}
	s.recordActionAudit(r.Context(), actionAuditFromRequest(r, item, "rightsize", status, message, beforeSnapshot, afterSnapshot))
	s.logger.Info("workload rightsized in place",
		"provider", item.Provider, "cluster", req.Cluster, "namespace", req.Namespace, "workload", req.Workload,
		"application", item.Application, "cpu_cores", req.CPUCores, "ram_bytes", req.RAMBytes,
		"pods_resized", result.Resized, "pods_skipped", result.Skipped, "template_updated", result.TemplateUpdated)
	writeJSON(w, http.StatusOK, actionAppliedResponse{
		OK: true, Message: message, Provider: item.Provider, ProviderLabel: item.ProviderLabel,
		Argo: actionArgoInfo(item), Resource: actionResourceInfo(item), Applied: applied,
		InPlace: true, TemplateUpdated: result.TemplateUpdated, ResizedPods: result.Resized, SkippedPods: result.Skipped,
	})
}

func validateActionTarget(cluster, namespace, workload string) error {
	if strings.TrimSpace(cluster) == "" {
		return fmt.Errorf("cluster is required")
	}
	if strings.TrimSpace(namespace) == "" {
		return fmt.Errorf("namespace is required")
	}
	if strings.TrimSpace(workload) == "" {
		return fmt.Errorf("workload is required")
	}
	return nil
}

func scalableKind(kind string) bool {
	return kind == "Deployment" || kind == "StatefulSet" || kind == "Rollout"
}

func actionArgoInfo(item *delivery.Workload) *actionArgo {
	return &actionArgo{
		Application: item.Application, URL: item.URL, RepoURL: item.Repository, RepoLink: item.RepositoryLink,
		Path: item.Path, Revision: item.Revision, SyncStatus: item.SyncStatus, HealthStatus: item.HealthStatus,
		AutoSync: item.AutoSync, SelfHeal: item.SelfHeal,
	}
}

func actionResourceInfo(item *delivery.Workload) *actionResource {
	return &actionResource{
		Cluster: item.Cluster, Namespace: item.Namespace, Kind: item.Kind, Name: item.Name,
		Scalable: scalableKind(item.Kind),
	}
}

func actionCurrentFromDelivery(current *delivery.Current) *actionCurrent {
	if current == nil {
		return nil
	}
	out := &actionCurrent{Replicas: current.Replicas, Containers: make([]actionContainer, 0, len(current.Containers))}
	for _, container := range current.Containers {
		out.Containers = append(out.Containers, actionContainer{
			Name:            container.Name,
			CPURequest:      container.CPURequest,
			RAMRequestBytes: container.RAMRequestBytes,
			CPULimit:        container.CPULimit,
			RAMLimitBytes:   container.RAMLimitBytes,
		})
	}
	return out
}

func buildRightsizeTargets(current *delivery.Current, cpuCores, ramBytes float64) ([]delivery.ResizeTarget, []actionApplied, error) {
	if current == nil || len(current.Containers) == 0 {
		return nil, nil, fmt.Errorf("workload has no container requests to resize")
	}
	var totalCPU, totalRAM float64
	for _, container := range current.Containers {
		totalCPU += container.CPURequest
		totalRAM += container.RAMRequestBytes
	}
	if totalCPU <= 0 {
		return nil, nil, fmt.Errorf("workload has no CPU requests to resize")
	}
	if totalRAM <= 0 {
		return nil, nil, fmt.Errorf("workload has no memory requests to resize")
	}
	cpuFactor := cpuCores / totalCPU
	ramFactor := ramBytes / totalRAM
	targets := make([]delivery.ResizeTarget, 0, len(current.Containers))
	applied := make([]actionApplied, 0, len(current.Containers))
	for _, container := range current.Containers {
		newCPU := container.CPURequest * cpuFactor
		newRAM := container.RAMRequestBytes * ramFactor
		if container.CPULimit > 0 && newCPU > container.CPULimit {
			return nil, nil, fmt.Errorf("container %s: new CPU request exceeds its limit", container.Name)
		}
		if container.RAMLimitBytes > 0 && newRAM > container.RAMLimitBytes {
			return nil, nil, fmt.Errorf("container %s: new memory request exceeds its limit", container.Name)
		}
		targets = append(targets, delivery.ResizeTarget{
			Name:            container.Name,
			CPURequest:      newCPU,
			RAMRequestBytes: newRAM,
		})
		applied = append(applied, actionApplied{
			Name:            container.Name,
			CPURequest:      newCPU,
			RAMRequestBytes: newRAM,
		})
	}
	return targets, applied, nil
}

func buildRightsizePatch(current *delivery.Current, targets []delivery.ResizeTarget) (string, error) {
	targetByName := make(map[string]delivery.ResizeTarget, len(targets))
	for _, target := range targets {
		targetByName[target.Name] = target
	}
	ops := make([]map[string]any, 0, len(targets)*2)
	for i, container := range current.Containers {
		target, ok := targetByName[container.Name]
		if !ok {
			continue
		}
		if container.CPURequest > 0 {
			ops = append(ops, map[string]any{
				"op":    "add",
				"path":  fmt.Sprintf("/spec/template/spec/containers/%d/resources/requests/cpu", i),
				"value": argocd.FormatCPU(target.CPURequest),
			})
		}
		if container.RAMRequestBytes > 0 {
			ops = append(ops, map[string]any{
				"op":    "add",
				"path":  fmt.Sprintf("/spec/template/spec/containers/%d/resources/requests/memory", i),
				"value": argocd.FormatMemory(target.RAMRequestBytes),
			})
		}
	}
	if len(ops) == 0 {
		return "", fmt.Errorf("workload has no container requests to resize")
	}
	patch, err := json.Marshal(ops)
	if err != nil {
		return "", fmt.Errorf("encode rightsize patch: %w", err)
	}
	return string(patch), nil
}
