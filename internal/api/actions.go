package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/argocd"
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

type actionPreviewResponse struct {
	Available bool            `json:"available"`
	Reason    string          `json:"reason,omitempty"`
	Argo      *actionArgo     `json:"argo,omitempty"`
	Resource  *actionResource `json:"resource,omitempty"`
	Current   *actionCurrent  `json:"current,omitempty"`
	Warning   string          `json:"warning,omitempty"`
	Schedule  *scheduleView   `json:"schedule,omitempty"`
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

type actionAppliedResponse struct {
	OK       bool            `json:"ok"`
	Message  string          `json:"message"`
	Argo     *actionArgo     `json:"argo,omitempty"`
	Resource *actionResource `json:"resource,omitempty"`
	Applied  []actionApplied `json:"applied,omitempty"`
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
	if s.argo == nil {
		return actionPreviewResponse{Available: false, Reason: "ArgoCD integration is not configured"}
	}
	resolved, err := s.argo.Resolve(ctx, cluster, namespace, workload, kind)
	if err != nil {
		return actionPreviewResponse{Available: false, Reason: err.Error()}
	}
	live, _, err := s.argo.Workload(ctx, resolved)
	if err != nil {
		return actionPreviewResponse{Available: false, Reason: "load live workload: " + err.Error()}
	}
	preview := actionPreviewResponse{
		Available: true,
		Argo:      actionArgoInfo(resolved),
		Resource:  actionResourceInfo(resolved),
		Current:   actionCurrentInfo(live),
		Warning:   actionWarning(resolved),
	}
	if schedules, err := s.store.GetWorkloadSchedules(ctx); err == nil {
		if schedule, ok := matchSchedule(schedules, cluster, namespace, workload, resolved.Kind); ok {
			view := buildScheduleView(schedule, time.Now())
			preview.Schedule = &view
		}
	}
	return preview
}

func (s *Server) handleActionScale(w http.ResponseWriter, r *http.Request) {
	if s.argo == nil {
		writeError(w, http.StatusServiceUnavailable, "ArgoCD integration is not configured", nil)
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
	resolved, err := s.argo.Resolve(r.Context(), req.Cluster, req.Namespace, req.Workload, req.Kind)
	if err != nil {
		writeError(w, http.StatusNotFound, "workload not found in ArgoCD", err)
		return
	}
	if !scalableKind(resolved.Kind) {
		writeError(w, http.StatusUnprocessableEntity, "workload cannot be scaled", fmt.Errorf("%s is not a scalable workload", resolved.Kind))
		return
	}
	live, _, _ := s.argo.Workload(r.Context(), resolved)
	var previous *int32
	if live.Spec.Replicas != nil {
		v := *live.Spec.Replicas
		previous = &v
	}
	patch, _ := json.Marshal(map[string]any{"spec": map[string]any{"replicas": *req.Replicas}})
	if err := s.argo.Patch(r.Context(), resolved, "merge", string(patch)); err != nil {
		writeError(w, http.StatusBadGateway, "ArgoCD scale failed", err)
		return
	}
	s.logger.Info("workload scaled",
		"cluster", req.Cluster, "namespace", req.Namespace, "workload", req.Workload,
		"app", resolved.App, "previous", previous, "replicas", *req.Replicas)
	message := fmt.Sprintf("scaled %s/%s to %d replica(s)", req.Namespace, req.Workload, *req.Replicas)
	writeJSON(w, http.StatusOK, actionAppliedResponse{
		OK: true, Message: message, Argo: actionArgoInfo(resolved), Resource: actionResourceInfo(resolved),
	})
}

func (s *Server) handleActionRightsize(w http.ResponseWriter, r *http.Request) {
	if s.argo == nil {
		writeError(w, http.StatusServiceUnavailable, "ArgoCD integration is not configured", nil)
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
	resolved, err := s.argo.Resolve(r.Context(), req.Cluster, req.Namespace, req.Workload, req.Kind)
	if err != nil {
		writeError(w, http.StatusNotFound, "workload not found in ArgoCD", err)
		return
	}
	live, _, err := s.argo.Workload(r.Context(), resolved)
	if err != nil {
		writeError(w, http.StatusBadGateway, "load live workload failed", err)
		return
	}
	patch, applied, err := buildRightsizePatch(live, req.CPUCores, req.RAMBytes)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "rightsize failed", err)
		return
	}
	if err := s.argo.Patch(r.Context(), resolved, "json", patch); err != nil {
		writeError(w, http.StatusBadGateway, "ArgoCD rightsize failed", err)
		return
	}
	s.logger.Info("workload rightsized",
		"cluster", req.Cluster, "namespace", req.Namespace, "workload", req.Workload,
		"app", resolved.App, "cpu_cores", req.CPUCores, "ram_bytes", req.RAMBytes)
	message := fmt.Sprintf("updated resource requests for %s/%s", req.Namespace, req.Workload)
	writeJSON(w, http.StatusOK, actionAppliedResponse{
		OK: true, Message: message, Argo: actionArgoInfo(resolved), Resource: actionResourceInfo(resolved), Applied: applied,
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

func actionArgoInfo(item *argocd.Resolved) *actionArgo {
	return &actionArgo{
		Application: item.App, URL: item.ArgoURL, RepoURL: item.RepoURL, RepoLink: item.RepoLink,
		Path: item.Path, Revision: item.Revision, SyncStatus: item.SyncStatus, HealthStatus: item.HealthStatus,
		AutoSync: item.AutoSync, SelfHeal: item.SelfHeal,
	}
}

func actionResourceInfo(item *argocd.Resolved) *actionResource {
	return &actionResource{
		Cluster: item.Cluster, Namespace: item.Namespace, Kind: item.Kind, Name: item.Name,
		Scalable: scalableKind(item.Kind),
	}
}

func actionCurrentInfo(live argocd.Workload) *actionCurrent {
	var replicas *int32
	if live.Spec.Replicas != nil {
		v := *live.Spec.Replicas
		replicas = &v
	}
	out := &actionCurrent{Replicas: replicas, Containers: make([]actionContainer, 0, len(live.Spec.Template.Spec.Containers))}
	for _, c := range live.Spec.Template.Spec.Containers {
		out.Containers = append(out.Containers, actionContainer{
			Name:            c.Name,
			CPURequest:      argocd.ParseCPU(c.Resources.Requests["cpu"]),
			RAMRequestBytes: argocd.ParseMemory(c.Resources.Requests["memory"]),
			CPULimit:        argocd.ParseCPU(c.Resources.Limits["cpu"]),
			RAMLimitBytes:   argocd.ParseMemory(c.Resources.Limits["memory"]),
		})
	}
	return out
}

func actionWarning(item *argocd.Resolved) string {
	switch {
	case item.SelfHeal:
		return "ArgoCD self-heal is enabled: it may revert this live change. Use a Git PR for a durable change."
	case item.AutoSync:
		return "ArgoCD auto-sync is enabled: a future Git change may override this live change."
	default:
		return ""
	}
}

func buildRightsizePatch(live argocd.Workload, cpuCores, ramBytes float64) (string, []actionApplied, error) {
	containers := live.Spec.Template.Spec.Containers
	var totalCPU, totalRAM float64
	for _, c := range containers {
		totalCPU += argocd.ParseCPU(c.Resources.Requests["cpu"])
		totalRAM += argocd.ParseMemory(c.Resources.Requests["memory"])
	}
	if totalCPU <= 0 {
		return "", nil, fmt.Errorf("workload has no CPU requests to resize")
	}
	if totalRAM <= 0 {
		return "", nil, fmt.Errorf("workload has no memory requests to resize")
	}
	cpuFactor := cpuCores / totalCPU
	ramFactor := ramBytes / totalRAM
	ops := make([]map[string]any, 0, len(containers))
	applied := make([]actionApplied, 0, len(containers))
	for i, c := range containers {
		requests := make(map[string]string, len(c.Resources.Requests)+2)
		for key, value := range c.Resources.Requests {
			requests[key] = value
		}
		newCPU := argocd.ParseCPU(c.Resources.Requests["cpu"]) * cpuFactor
		newRAM := argocd.ParseMemory(c.Resources.Requests["memory"]) * ramFactor
		if c.Resources.Requests["cpu"] != "" {
			if limit := argocd.ParseCPU(c.Resources.Limits["cpu"]); limit > 0 && newCPU > limit {
				return "", nil, fmt.Errorf("container %s: new CPU request exceeds its limit", c.Name)
			}
			requests["cpu"] = argocd.FormatCPU(newCPU)
		}
		if c.Resources.Requests["memory"] != "" {
			if limit := argocd.ParseMemory(c.Resources.Limits["memory"]); limit > 0 && newRAM > limit {
				return "", nil, fmt.Errorf("container %s: new memory request exceeds its limit", c.Name)
			}
			requests["memory"] = argocd.FormatMemory(newRAM)
		}
		resources := map[string]any{"requests": requests}
		if len(c.Resources.Limits) > 0 {
			resources["limits"] = c.Resources.Limits
		}
		ops = append(ops, map[string]any{
			"op":    "add",
			"path":  fmt.Sprintf("/spec/template/spec/containers/%d/resources", i),
			"value": resources,
		})
		applied = append(applied, actionApplied{
			Name: c.Name, CPURequest: newCPU, RAMRequestBytes: newRAM,
		})
	}
	patch, err := json.Marshal(ops)
	if err != nil {
		return "", nil, fmt.Errorf("encode rightsize patch: %w", err)
	}
	return string(patch), applied, nil
}
