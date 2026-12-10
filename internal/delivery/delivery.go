package delivery

import (
	"context"
	"errors"
	"fmt"
	"sort"
)

var (
	ErrNotFound          = errors.New("workload not found")
	ErrResizeUnsupported = errors.New("in-place resize is not supported by this provider")
)

type Capabilities struct {
	Scale         bool
	Rightsize     bool
	GitOps        bool
	InPlaceResize bool
}

type Container struct {
	Name            string  `json:"name"`
	CPURequest      float64 `json:"cpuRequest"`
	RAMRequestBytes float64 `json:"ramRequestBytes"`
	CPULimit        float64 `json:"cpuLimit"`
	RAMLimitBytes   float64 `json:"ramLimitBytes"`
}

type Current struct {
	Replicas   *int32      `json:"replicas"`
	Containers []Container `json:"containers"`
}

func (c *Current) ReplicaCount() int32 {
	if c == nil || c.Replicas == nil || *c.Replicas < 0 {
		return 0
	}
	return *c.Replicas
}

func (c *Current) RequestTotals() (cpu, ram float64) {
	if c == nil {
		return 0, 0
	}
	for _, container := range c.Containers {
		cpu += container.CPURequest
		ram += container.RAMRequestBytes
	}
	return cpu, ram
}

type PodSummary struct {
	Desired    int32  `json:"desired"`
	Total      int32  `json:"total"`
	Ready      int32  `json:"ready"`
	Running    int32  `json:"running"`
	Pending    int32  `json:"pending"`
	Failed     int32  `json:"failed"`
	Succeeded  int32  `json:"succeeded"`
	Unknown    int32  `json:"unknown"`
	Restarts   int32  `json:"restarts"`
	Resizing   int32  `json:"resizing,omitempty"`
	Deferred   int32  `json:"deferred,omitempty"`
	Infeasible int32  `json:"infeasible,omitempty"`
	Phase      string `json:"phase,omitempty"`
	Message    string `json:"message,omitempty"`
}

type ResizeTarget struct {
	Name            string  `json:"name"`
	CPURequest      float64 `json:"cpuRequest"`
	RAMRequestBytes float64 `json:"ramRequestBytes"`
}

type ResizeResult struct {
	Resized         int    `json:"resized"`
	Skipped         int    `json:"skipped"`
	TemplateUpdated bool   `json:"templateUpdated"`
	Message         string `json:"message,omitempty"`
}

type Workload struct {
	Provider        string      `json:"provider"`
	ProviderLabel   string      `json:"providerLabel"`
	Cluster         string      `json:"cluster"`
	ProviderCluster string      `json:"providerCluster,omitempty"`
	Namespace       string      `json:"namespace"`
	Kind            string      `json:"kind"`
	Name            string      `json:"name"`
	Application     string      `json:"application,omitempty"`
	URL             string      `json:"url,omitempty"`
	Repository      string      `json:"repository,omitempty"`
	RepositoryLink  string      `json:"repositoryLink,omitempty"`
	Path            string      `json:"path,omitempty"`
	Revision        string      `json:"revision,omitempty"`
	SyncStatus      string      `json:"syncStatus,omitempty"`
	HealthStatus    string      `json:"healthStatus,omitempty"`
	AutoSync        bool        `json:"autoSync"`
	SelfHeal        bool        `json:"selfHeal"`
	Warning         string      `json:"warning,omitempty"`
	Current         *Current    `json:"current,omitempty"`
	Pods            *PodSummary `json:"pods,omitempty"`
	Handle          any         `json:"-"`
}

type Resizer interface {
	Resize(ctx context.Context, workload *Workload, targets []ResizeTarget) (ResizeResult, error)
}

type Provider interface {
	ID() string
	Label() string
	Direct() bool
	Capabilities() Capabilities
	List(ctx context.Context) ([]Workload, error)
	Resolve(ctx context.Context, cluster, namespace, workload, kind string) (*Workload, error)
	Patch(ctx context.Context, workload *Workload, patchType, patch string) error
}

type Service struct {
	providers []Provider
}

func New(providers ...Provider) *Service {
	return &Service{providers: providers}
}

func (s *Service) DirectStatus() (runtimeEnabled bool, inPlaceResize bool) {
	if s == nil {
		return false, false
	}
	for _, provider := range s.providers {
		if direct, ok := provider.(*DirectProvider); ok {
			return direct.Enabled(), direct.inPlaceResize
		}
	}
	return false, false
}

func (s *Service) Enabled() bool {
	if s == nil || len(s.providers) == 0 {
		return false
	}
	for _, provider := range s.providers {
		if enabled, ok := provider.(interface{ Enabled() bool }); ok {
			if enabled.Enabled() {
				return true
			}
			continue
		}
		return true
	}
	return false
}

func (s *Service) List(ctx context.Context) ([]Workload, error) {
	if s == nil {
		return nil, nil
	}
	var out []Workload
	var errs []error
	seen := make(map[string]bool)
	for _, direct := range []bool{false, true} {
		for _, provider := range s.providers {
			if provider.Direct() != direct {
				continue
			}
			items, err := provider.List(ctx)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", provider.ID(), err))
				continue
			}
			for _, item := range items {
				key := workloadKey(item)
				if seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, item)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Provider != out[j].Provider {
			return out[i].Provider < out[j].Provider
		}
		if out[i].Cluster != out[j].Cluster {
			return out[i].Cluster < out[j].Cluster
		}
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	return out, errors.Join(errs...)
}

func (s *Service) Resolve(ctx context.Context, cluster, namespace, workload, kind string) (*Workload, error) {
	if s == nil {
		return nil, ErrNotFound
	}
	var hardErr error
	for _, direct := range []bool{false, true} {
		for _, provider := range s.providers {
			if provider.Direct() != direct {
				continue
			}
			item, err := provider.Resolve(ctx, cluster, namespace, workload, kind)
			if err == nil {
				return item, nil
			}
			if !errors.Is(err, ErrNotFound) {
				hardErr = errors.Join(hardErr, fmt.Errorf("%s: %w", provider.ID(), err))
			}
		}
		if hardErr != nil {
			return nil, hardErr
		}
	}
	return nil, ErrNotFound
}

func (s *Service) Patch(ctx context.Context, workload *Workload, patchType, patch string) error {
	if workload == nil {
		return fmt.Errorf("workload is required")
	}
	if s == nil {
		return fmt.Errorf("no delivery provider configured")
	}
	for _, provider := range s.providers {
		if provider.ID() == workload.Provider {
			return provider.Patch(ctx, workload, patchType, patch)
		}
	}
	return fmt.Errorf("delivery provider %q is not configured", workload.Provider)
}

func (s *Service) Resize(ctx context.Context, workload *Workload, targets []ResizeTarget) (ResizeResult, error) {
	if workload == nil {
		return ResizeResult{}, fmt.Errorf("workload is required")
	}
	if s == nil {
		return ResizeResult{}, fmt.Errorf("no delivery provider configured")
	}
	for _, provider := range s.providers {
		if provider.ID() != workload.Provider {
			continue
		}
		if resizer, ok := provider.(Resizer); ok {
			return resizer.Resize(ctx, workload, targets)
		}
		return ResizeResult{}, fmt.Errorf("%w: %s", ErrResizeUnsupported, workload.Provider)
	}
	return ResizeResult{}, fmt.Errorf("delivery provider %q is not configured", workload.Provider)
}

func workloadKey(item Workload) string {
	return item.Cluster + "|" + item.Namespace + "|" + item.Kind + "|" + item.Name
}
