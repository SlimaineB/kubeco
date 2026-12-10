package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/slim/kubeco/internal/argocd"
	"github.com/slim/kubeco/internal/config"
)

type DirectProvider struct {
	client        kubernetes.Interface
	clusterID     string
	inPlaceResize bool
	logger        *slog.Logger
}

func NewDirectProvider(cfg config.DirectConfig, logger *slog.Logger) (*DirectProvider, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	restConfig, err := directRESTConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("load Kubernetes config: %w", err)
	}
	client, err := kubernetes.NewForConfig(restConfig)
	if err != nil {
		return nil, fmt.Errorf("create Kubernetes client: %w", err)
	}
	clusterID := strings.TrimSpace(cfg.ClusterID)
	if clusterID == "" {
		clusterID = "in-cluster"
	}
	return &DirectProvider{client: client, clusterID: clusterID, inPlaceResize: cfg.InPlaceResize, logger: logger}, nil
}

func directRESTConfig(cfg config.DirectConfig) (*rest.Config, error) {
	if cfg.Kubeconfig != "" {
		rules := clientcmd.NewDefaultClientConfigLoadingRules()
		rules.ExplicitPath = cfg.Kubeconfig
		overrides := &clientcmd.ConfigOverrides{}
		if cfg.Context != "" {
			overrides.CurrentContext = cfg.Context
		}
		return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, overrides).ClientConfig()
	}
	if restConfig, err := rest.InClusterConfig(); err == nil {
		return restConfig, nil
	}
	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(),
		&clientcmd.ConfigOverrides{},
	).ClientConfig()
}

func (p *DirectProvider) ID() string {
	return "direct"
}

func (p *DirectProvider) Label() string {
	return "Direct"
}

func (p *DirectProvider) Direct() bool {
	return true
}

func (p *DirectProvider) Enabled() bool {
	return p != nil && p.client != nil
}

func (p *DirectProvider) Capabilities() Capabilities {
	return Capabilities{Scale: true, Rightsize: true, InPlaceResize: p.inPlaceResize}
}

func (p *DirectProvider) List(ctx context.Context) ([]Workload, error) {
	if p == nil || p.client == nil {
		return nil, nil
	}
	var out []Workload
	var errs []error
	allPods := []corev1.Pod{}
	pods, podErr := p.client.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if podErr != nil {
		errs = append(errs, fmt.Errorf("list pods: %w", podErr))
	} else {
		allPods = pods.Items
		for i := range allPods {
			pod := &allPods[i]
			if metav1.GetControllerOf(pod) != nil {
				continue
			}
			if _, mirror := pod.Annotations[corev1.MirrorPodAnnotationKey]; mirror {
				continue
			}
			out = append(out, p.workloadFromPod(pod))
		}
	}
	deployments, err := p.client.AppsV1().Deployments(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		errs = append(errs, fmt.Errorf("list deployments: %w", err))
	} else {
		for i := range deployments.Items {
			item := &deployments.Items[i]
			selector, selectorErr := metav1.LabelSelectorAsSelector(item.Spec.Selector)
			if selectorErr != nil {
				errs = append(errs, fmt.Errorf("parse deployment selector %s/%s: %w", item.Namespace, item.Name, selectorErr))
				selector = labels.Nothing()
			}
			out = append(out, p.workloadFromDeployment(item, podsMatching(allPods, selector)))
		}
	}
	statefulSets, err := p.client.AppsV1().StatefulSets(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		errs = append(errs, fmt.Errorf("list statefulsets: %w", err))
	} else {
		for i := range statefulSets.Items {
			item := &statefulSets.Items[i]
			selector, selectorErr := metav1.LabelSelectorAsSelector(item.Spec.Selector)
			if selectorErr != nil {
				errs = append(errs, fmt.Errorf("parse statefulset selector %s/%s: %w", item.Namespace, item.Name, selectorErr))
				selector = labels.Nothing()
			}
			out = append(out, p.workloadFromStatefulSet(item, podsMatching(allPods, selector)))
		}
	}
	daemonSets, err := p.client.AppsV1().DaemonSets(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		errs = append(errs, fmt.Errorf("list daemonsets: %w", err))
	} else {
		for i := range daemonSets.Items {
			item := &daemonSets.Items[i]
			selector, selectorErr := metav1.LabelSelectorAsSelector(item.Spec.Selector)
			if selectorErr != nil {
				errs = append(errs, fmt.Errorf("parse daemonset selector %s/%s: %w", item.Namespace, item.Name, selectorErr))
				selector = labels.Nothing()
			}
			out = append(out, p.workloadFromDaemonSet(item, podsMatching(allPods, selector)))
		}
	}
	return out, errors.Join(errs...)
}

func (p *DirectProvider) Resolve(ctx context.Context, cluster, namespace, workload, kind string) (*Workload, error) {
	if p == nil || p.client == nil {
		return nil, ErrNotFound
	}
	if cluster != "" && cluster != p.clusterID {
		return nil, ErrNotFound
	}
	kind = canonicalWorkloadKind(kind)
	kinds := []string{kind}
	if kind == "" {
		kinds = []string{"Deployment", "StatefulSet", "DaemonSet", "Pod"}
	}
	for _, candidate := range kinds {
		item, err := p.resolveKind(ctx, namespace, workload, candidate)
		if err == nil {
			return item, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
	}
	return nil, ErrNotFound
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

func (p *DirectProvider) Patch(ctx context.Context, workload *Workload, patchType, patch string) error {
	if p == nil || p.client == nil {
		return fmt.Errorf("direct provider is not configured")
	}
	var patchKind types.PatchType
	switch patchType {
	case "merge", "application/merge-patch+json":
		patchKind = types.MergePatchType
	case "json", "application/json-patch+json":
		patchKind = types.JSONPatchType
	default:
		return fmt.Errorf("unsupported patch type %q", patchType)
	}
	data := []byte(patch)
	switch workload.Kind {
	case "Deployment":
		_, err := p.client.AppsV1().Deployments(workload.Namespace).Patch(ctx, workload.Name, patchKind, data, metav1.PatchOptions{})
		return err
	case "StatefulSet":
		_, err := p.client.AppsV1().StatefulSets(workload.Namespace).Patch(ctx, workload.Name, patchKind, data, metav1.PatchOptions{})
		return err
	case "DaemonSet":
		_, err := p.client.AppsV1().DaemonSets(workload.Namespace).Patch(ctx, workload.Name, patchKind, data, metav1.PatchOptions{})
		return err
	default:
		return fmt.Errorf("direct provider cannot patch %s", workload.Kind)
	}
}

func (p *DirectProvider) Resize(ctx context.Context, workload *Workload, targets []ResizeTarget) (ResizeResult, error) {
	result := ResizeResult{}
	if p == nil || p.client == nil || workload == nil {
		return result, fmt.Errorf("direct provider is not configured")
	}
	if workload.Kind != "Pod" {
		return result, fmt.Errorf("%w: in-place resize is reserved for standalone pods", ErrResizeUnsupported)
	}
	if !p.inPlaceResize {
		return result, fmt.Errorf("%w: direct provider has in_place_resize disabled", ErrResizeUnsupported)
	}
	targetByName := make(map[string]ResizeTarget, len(targets))
	for _, target := range targets {
		targetByName[target.Name] = target
	}
	pods, err := p.podsForWorkload(ctx, workload)
	if err != nil {
		return result, err
	}
	var errs []error
	for i := range pods {
		pod := &pods[i]
		if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			result.Skipped++
			continue
		}
		updated := pod.DeepCopy()
		changed := false
		for j := range updated.Spec.Containers {
			container := &updated.Spec.Containers[j]
			target, ok := targetByName[container.Name]
			if !ok {
				continue
			}
			requests := container.Resources.Requests.DeepCopy()
			if requests == nil {
				requests = corev1.ResourceList{}
			}
			if _, ok := requests[corev1.ResourceCPU]; ok {
				requests[corev1.ResourceCPU] = resource.MustParse(argocd.FormatCPU(target.CPURequest))
				changed = true
			}
			if _, ok := requests[corev1.ResourceMemory]; ok {
				requests[corev1.ResourceMemory] = resource.MustParse(argocd.FormatMemory(target.RAMRequestBytes))
				changed = true
			}
			container.Resources.Requests = requests
		}
		if !changed {
			result.Skipped++
			continue
		}
		if _, err := p.client.CoreV1().Pods(workload.Namespace).UpdateResize(ctx, pod.Name, updated, metav1.UpdateOptions{}); err != nil {
			errs = append(errs, fmt.Errorf("resize pod %s: %w", pod.Name, err))
			continue
		}
		result.Resized++
	}
	message := fmt.Sprintf("resized %d standalone pod(s) in place", result.Resized)
	if result.Skipped > 0 {
		message += fmt.Sprintf(", skipped %d", result.Skipped)
	}
	result.Message = message
	return result, errors.Join(errs...)
}

func (p *DirectProvider) podsForWorkload(ctx context.Context, workload *Workload) ([]corev1.Pod, error) {
	if workload == nil {
		return nil, ErrNotFound
	}
	var selector *metav1.LabelSelector
	switch workload.Kind {
	case "Deployment":
		item, err := p.client.AppsV1().Deployments(workload.Namespace).Get(ctx, workload.Name, metav1.GetOptions{})
		if err != nil {
			return nil, notFound(err)
		}
		selector = item.Spec.Selector
	case "StatefulSet":
		item, err := p.client.AppsV1().StatefulSets(workload.Namespace).Get(ctx, workload.Name, metav1.GetOptions{})
		if err != nil {
			return nil, notFound(err)
		}
		selector = item.Spec.Selector
	case "DaemonSet":
		item, err := p.client.AppsV1().DaemonSets(workload.Namespace).Get(ctx, workload.Name, metav1.GetOptions{})
		if err != nil {
			return nil, notFound(err)
		}
		selector = item.Spec.Selector
	case "Pod":
		pod, err := p.client.CoreV1().Pods(workload.Namespace).Get(ctx, workload.Name, metav1.GetOptions{})
		if err != nil {
			return nil, notFound(err)
		}
		if metav1.GetControllerOf(pod) != nil {
			return nil, fmt.Errorf("%w: pod is managed by a controller", ErrResizeUnsupported)
		}
		return []corev1.Pod{*pod}, nil
	default:
		return nil, fmt.Errorf("direct provider cannot resize %s", workload.Kind)
	}
	parsed, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		return nil, fmt.Errorf("parse %s selector: %w", strings.ToLower(workload.Kind), err)
	}
	pods, err := p.client.CoreV1().Pods(workload.Namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	return podsMatching(pods.Items, parsed), nil
}

func podsMatching(pods []corev1.Pod, selector labels.Selector) []corev1.Pod {
	out := make([]corev1.Pod, 0, len(pods))
	if selector == nil || selector.Empty() {
		return out
	}
	for i := range pods {
		if selector.Matches(labels.Set(pods[i].Labels)) {
			out = append(out, pods[i])
		}
	}
	return out
}

func (p *DirectProvider) podsForObject(ctx context.Context, namespace string, selector *metav1.LabelSelector) ([]corev1.Pod, error) {
	parsed, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		return nil, fmt.Errorf("parse selector: %w", err)
	}
	pods, err := p.client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	return podsMatching(pods.Items, parsed), nil
}

func summarizePods(pods []corev1.Pod, desired int32) *PodSummary {
	summary := &PodSummary{Desired: desired}
	for i := range pods {
		pod := &pods[i]
		summary.Total++
		switch pod.Status.Phase {
		case corev1.PodRunning:
			summary.Running++
		case corev1.PodPending:
			summary.Pending++
		case corev1.PodFailed:
			summary.Failed++
		case corev1.PodSucceeded:
			summary.Succeeded++
		default:
			summary.Unknown++
		}
		if podReady(pod) {
			summary.Ready++
		}
		for _, status := range pod.Status.ContainerStatuses {
			summary.Restarts += status.RestartCount
		}
		for _, condition := range pod.Status.Conditions {
			switch condition.Type {
			case corev1.PodResizePending:
				if condition.Status != corev1.ConditionTrue {
					continue
				}
				switch condition.Reason {
				case corev1.PodReasonDeferred:
					summary.Deferred++
				case corev1.PodReasonInfeasible:
					summary.Infeasible++
				}
				if summary.Message == "" {
					summary.Message = condition.Message
				}
			case corev1.PodResizeInProgress:
				if condition.Status == corev1.ConditionTrue {
					summary.Resizing++
					if summary.Message == "" {
						summary.Message = condition.Message
					}
				}
			}
		}
		if summary.Message == "" && (pod.Status.Reason != "" || pod.Status.Message != "") {
			summary.Message = strings.TrimSpace(pod.Status.Reason + ": " + pod.Status.Message)
		}
	}
	switch {
	case summary.Desired == 0 && summary.Total == 0:
		summary.Phase = "Scaled to 0"
	case summary.Desired == 0 && summary.Total > 0:
		summary.Phase = "Terminating"
	case summary.Total == 0:
		summary.Phase = "Pending"
	case summary.Failed > 0:
		summary.Phase = "Failed"
	case summary.Pending > 0:
		summary.Phase = "Pending"
	case summary.Desired > 0 && summary.Ready < summary.Desired:
		summary.Phase = "Degraded"
	case summary.Running > 0:
		summary.Phase = "Running"
	case summary.Succeeded > 0:
		summary.Phase = "Succeeded"
	default:
		summary.Phase = "Unknown"
	}
	return summary
}

func podReady(pod *corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func (p *DirectProvider) resolveKind(ctx context.Context, namespace, name, kind string) (*Workload, error) {
	switch kind {
	case "Deployment":
		item, err := p.client.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, notFound(err)
		}
		pods, _ := p.podsForObject(ctx, namespace, item.Spec.Selector)
		workload := p.workloadFromDeployment(item, pods)
		return &workload, nil
	case "StatefulSet":
		item, err := p.client.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, notFound(err)
		}
		pods, _ := p.podsForObject(ctx, namespace, item.Spec.Selector)
		workload := p.workloadFromStatefulSet(item, pods)
		return &workload, nil
	case "DaemonSet":
		item, err := p.client.AppsV1().DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, notFound(err)
		}
		pods, _ := p.podsForObject(ctx, namespace, item.Spec.Selector)
		workload := p.workloadFromDaemonSet(item, pods)
		return &workload, nil
	case "Pod":
		item, err := p.client.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, notFound(err)
		}
		if metav1.GetControllerOf(item) != nil {
			return nil, ErrNotFound
		}
		workload := p.workloadFromPod(item)
		return &workload, nil
	default:
		return nil, ErrNotFound
	}
}

func notFound(err error) error {
	if apierrors.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

func (p *DirectProvider) workloadFromDeployment(item *appsv1.Deployment, pods []corev1.Pod) Workload {
	desired := int32(1)
	if item.Spec.Replicas != nil {
		desired = *item.Spec.Replicas
	}
	workload := p.workload("Deployment", item.Namespace, item.Name, item.Spec.Replicas, item.Spec.Template.Spec.Containers, item)
	workload.Pods = summarizePods(pods, desired)
	workload.Warning = "Rightsize updates the Deployment template; the controller will roll out new pods."
	return workload
}

func (p *DirectProvider) workloadFromStatefulSet(item *appsv1.StatefulSet, pods []corev1.Pod) Workload {
	desired := int32(1)
	if item.Spec.Replicas != nil {
		desired = *item.Spec.Replicas
	}
	workload := p.workload("StatefulSet", item.Namespace, item.Name, item.Spec.Replicas, item.Spec.Template.Spec.Containers, item)
	workload.Pods = summarizePods(pods, desired)
	if item.Spec.UpdateStrategy.Type != appsv1.OnDeleteStatefulSetStrategyType {
		workload.Warning = "Rightsize updates the StatefulSet template; the controller will roll out new pods."
	}
	return workload
}

func (p *DirectProvider) workloadFromDaemonSet(item *appsv1.DaemonSet, pods []corev1.Pod) Workload {
	desired := item.Status.DesiredNumberScheduled
	if desired == 0 {
		desired = int32(len(pods))
	}
	workload := p.workload("DaemonSet", item.Namespace, item.Name, nil, item.Spec.Template.Spec.Containers, item)
	workload.Pods = summarizePods(pods, desired)
	if item.Spec.UpdateStrategy.Type != appsv1.OnDeleteDaemonSetStrategyType {
		workload.Warning = "Rightsize updates the DaemonSet template; the controller will roll out new pods."
	}
	return workload
}

func (p *DirectProvider) workloadFromPod(item *corev1.Pod) Workload {
	workload := p.workload("Pod", item.Namespace, item.Name, nil, item.Spec.Containers, item)
	workload.Pods = summarizePods([]corev1.Pod{*item}, 1)
	if p.inPlaceResize {
		workload.Warning = "Standalone pod: rightsize is applied in place; no controller will recreate it."
	} else {
		workload.Warning = "Standalone pod: in-place resize is disabled; enable direct.in_place_resize to rightsize it."
	}
	return workload
}

func (p *DirectProvider) workload(kind, namespace, name string, replicas *int32, containers []corev1.Container, object any) Workload {
	live := liveFromObject(object)
	workload := Workload{
		Provider: p.ID(), ProviderLabel: p.Label(),
		Cluster: p.clusterID, Namespace: namespace, Kind: kind, Name: name,
		Current: currentFromWorkload(live),
		Handle:  live,
	}
	if workload.Current == nil || len(workload.Current.Containers) == 0 {
		workload.Current = currentFromSpec(replicas, containers)
	}
	return workload
}

func liveFromObject(object any) argocd.Workload {
	data, err := json.Marshal(object)
	if err != nil {
		return argocd.Workload{}
	}
	live, err := argocd.ParseWorkload(string(data), "")
	if err != nil {
		return argocd.Workload{}
	}
	return live
}

func currentFromSpec(replicas *int32, containers []corev1.Container) *Current {
	var value *int32
	if replicas != nil {
		copy := *replicas
		value = &copy
	}
	out := &Current{Replicas: value, Containers: make([]Container, 0, len(containers))}
	for _, container := range containers {
		cpuRequest := container.Resources.Requests["cpu"]
		ramRequest := container.Resources.Requests["memory"]
		cpuLimit := container.Resources.Limits["cpu"]
		ramLimit := container.Resources.Limits["memory"]
		out.Containers = append(out.Containers, Container{
			Name:            container.Name,
			CPURequest:      argocd.ParseCPU(cpuRequest.String()),
			RAMRequestBytes: argocd.ParseMemory(ramRequest.String()),
			CPULimit:        argocd.ParseCPU(cpuLimit.String()),
			RAMLimitBytes:   argocd.ParseMemory(ramLimit.String()),
		})
	}
	return out
}
