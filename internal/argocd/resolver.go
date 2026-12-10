package argocd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

var ErrNotFound = errors.New("argoCD application not found")

var workloadKinds = map[string]bool{
	"Deployment":  true,
	"StatefulSet": true,
	"DaemonSet":   true,
	"Rollout":     true,
}

var kindPriority = map[string]int{
	"Deployment":  0,
	"StatefulSet": 1,
	"Rollout":     2,
	"DaemonSet":   3,
}

type Resolved struct {
	Cluster      string
	Namespace    string
	Kind         string
	Name         string
	App          string
	Ref          ResourceRef
	LiveState    string
	RepoURL      string
	RepoLink     string
	Path         string
	Revision     string
	ArgoURL      string
	AutoSync     bool
	SelfHeal     bool
	SyncStatus   string
	HealthStatus string
}

type Resolver struct {
	client  *Client
	logger  *slog.Logger
	ttl     time.Duration
	mu      sync.Mutex
	expires time.Time
	items   []Resolved
}

func NewResolver(client *Client, ttl time.Duration, logger *slog.Logger) *Resolver {
	if client == nil {
		return nil
	}
	if ttl <= 0 {
		ttl = 30 * time.Second
	}
	return &Resolver{client: client, logger: logger, ttl: ttl}
}

func (r *Resolver) List(ctx context.Context) ([]Resolved, error) {
	if r == nil {
		return nil, fmt.Errorf("argoCD integration is not configured")
	}
	if err := r.ensure(ctx); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Resolved, len(r.items))
	copy(out, r.items)
	return out, nil
}

func (r *Resolver) Resolve(ctx context.Context, cluster, namespace, workload, kind string) (*Resolved, error) {
	if r == nil {
		return nil, fmt.Errorf("argoCD integration is not configured")
	}
	kind = canonicalWorkloadKind(kind)
	if err := r.ensure(ctx); err != nil {
		return nil, err
	}
	argoCluster := r.client.ClusterName(cluster)
	var matches []Resolved
	for _, item := range r.items {
		if item.Namespace != namespace || item.Name != workload {
			continue
		}
		if kind != "" && item.Kind != kind {
			continue
		}
		matches = append(matches, item)
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("%w for %s/%s", ErrNotFound, namespace, workload)
	}
	preferred := matches[0]
	best := kindPriority[preferred.Kind]
	for _, item := range matches[1:] {
		priority := kindPriority[item.Kind]
		if item.Cluster == argoCluster && preferred.Cluster != argoCluster {
			preferred, best = item, priority
			continue
		}
		if item.Cluster == argoCluster && preferred.Cluster == argoCluster && priority < best {
			preferred, best = item, priority
		}
	}
	if preferred.Cluster != argoCluster && len(matches) > 1 {
		return nil, fmt.Errorf("multiple ArgoCD applications match %s/%s; configure argocd.cluster_map", namespace, workload)
	}
	out := preferred
	return &out, nil
}

func canonicalWorkloadKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "deployment":
		return "Deployment"
	case "statefulset":
		return "StatefulSet"
	case "daemonset":
		return "DaemonSet"
	case "pod":
		return "Pod"
	case "rollout":
		return "Rollout"
	default:
		return strings.TrimSpace(kind)
	}
}

func (r *Resolver) ensure(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.items) > 0 && time.Now().Before(r.expires) {
		return nil
	}
	apps, err := r.client.Applications(ctx)
	if err != nil {
		if len(r.items) > 0 {
			r.logger.Warn("argoCD application refresh failed; using stale cache", "err", err)
			return nil
		}
		return err
	}
	items := make([]Resolved, 0, len(apps)*4)
	for _, app := range apps {
		resources, err := r.client.ManagedResources(ctx, app.Metadata.Name)
		if err != nil {
			r.logger.Debug("argoCD managed resources failed", "app", app.Metadata.Name, "err", err)
			continue
		}
		cluster := app.Spec.Destination.Name
		if cluster == "" {
			cluster = app.Spec.Destination.Server
		}
		source := pickSource(app)
		autoSync, selfHeal := syncFlags(app)
		for _, res := range resources {
			if !workloadKinds[res.Kind] || res.Name == "" {
				continue
			}
			item := Resolved{
				Cluster: cluster, Namespace: res.Namespace, Kind: res.Kind, Name: res.Name,
				App: app.Metadata.Name, LiveState: res.LiveState,
				Ref:      ResourceRef{Group: res.Group, Version: res.Version, Kind: res.Kind, Namespace: res.Namespace, Name: res.Name},
				ArgoURL:  r.client.WebURL(app.Metadata.Name),
				AutoSync: autoSync, SelfHeal: selfHeal,
				SyncStatus: app.Status.Sync.Status, HealthStatus: app.Status.Health.Status,
			}
			if source != nil {
				item.RepoURL = source.RepoURL
				item.Path = source.Path
				item.Revision = source.TargetRevision
				item.RepoLink = RepoLink(source.RepoURL, source.TargetRevision, source.Path)
			}
			items = append(items, item)
		}
	}
	r.items = items
	r.expires = time.Now().Add(r.ttl)
	return nil
}

func pickSource(app Application) *Source {
	if app.Spec.Source != nil && app.Spec.Source.RepoURL != "" {
		return app.Spec.Source
	}
	for i := range app.Spec.Sources {
		if app.Spec.Sources[i].RepoURL != "" {
			return &app.Spec.Sources[i]
		}
	}
	return nil
}

func syncFlags(app Application) (autoSync, selfHeal bool) {
	if app.Spec.SyncPolicy.Automated == nil {
		return false, false
	}
	return true, app.Spec.SyncPolicy.Automated.SelfHeal
}

func ParseWorkload(liveState, manifest string) (Workload, error) {
	var w Workload
	if strings.TrimSpace(liveState) != "" && liveState != "null" {
		if err := json.Unmarshal([]byte(liveState), &w); err == nil && len(w.Spec.Template.Spec.Containers) > 0 {
			return w, nil
		}
	}
	if strings.TrimSpace(manifest) != "" {
		var raw any
		if err := yaml.Unmarshal([]byte(manifest), &raw); err != nil {
			return w, fmt.Errorf("parse resource manifest: %w", err)
		}
		data, err := json.Marshal(raw)
		if err != nil {
			return w, fmt.Errorf("convert resource manifest: %w", err)
		}
		if err := json.Unmarshal(data, &w); err != nil {
			return w, fmt.Errorf("decode resource manifest: %w", err)
		}
	}
	if len(w.Spec.Template.Spec.Containers) == 0 {
		return w, fmt.Errorf("resource has no containers")
	}
	return w, nil
}

func RepoLink(repo, revision, subPath string) string {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return ""
	}
	base := repo
	host := ""
	switch {
	case strings.HasPrefix(repo, "git@"):
		rest := strings.TrimPrefix(repo, "git@")
		h, p, ok := strings.Cut(rest, ":")
		if !ok {
			return repo
		}
		host, base = h, "https://"+h+"/"+p
	case strings.HasPrefix(repo, "ssh://"):
		u, err := url.Parse(repo)
		if err != nil {
			return repo
		}
		host, base = u.Hostname(), "https://"+u.Hostname()+"/"+strings.TrimPrefix(u.Path, "/")
	case strings.HasPrefix(repo, "http://"), strings.HasPrefix(repo, "https://"):
		u, err := url.Parse(repo)
		if err != nil {
			return repo
		}
		host, base = u.Hostname(), u.Scheme+"://"+u.Host+strings.TrimSuffix(u.Path, "/")
	default:
		return repo
	}
	base = strings.TrimSuffix(base, ".git")
	rev := strings.TrimSpace(revision)
	if rev == "" {
		rev = "HEAD"
	}
	var prefix string
	switch {
	case strings.Contains(host, "gitlab"):
		prefix = "/-/tree/"
	case strings.Contains(host, "bitbucket"):
		prefix = "/src/"
	case strings.Contains(host, "github"), strings.Contains(host, "codeberg"), strings.Contains(host, "gitea"):
		prefix = "/tree/"
	default:
		return base
	}
	link := base + prefix + escapeSegments(rev)
	if path := strings.Trim(subPath, "/"); path != "" {
		link += "/" + escapeSegments(path)
	}
	return link
}

func escapeSegments(raw string) string {
	parts := strings.Split(raw, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func (r *Resolver) Workload(ctx context.Context, item *Resolved) (Workload, string, error) {
	if r == nil || item == nil {
		return Workload{}, "", fmt.Errorf("argoCD integration is not configured")
	}
	if w, err := ParseWorkload(item.LiveState, ""); err == nil {
		return w, "", nil
	}
	manifest, err := r.client.GetResource(ctx, item.App, item.Ref)
	if err != nil {
		return Workload{}, "", err
	}
	w, err := ParseWorkload("", manifest)
	return w, manifest, err
}

func (r *Resolver) Patch(ctx context.Context, item *Resolved, patchType, patch string) error {
	if r == nil || item == nil {
		return fmt.Errorf("argoCD integration is not configured")
	}
	return r.client.PatchResource(ctx, item.App, item.Ref, patchType, patch)
}
