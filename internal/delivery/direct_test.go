package delivery

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/slim/kubeco/internal/argocd"
)

func TestDirectProviderListResolvePatch(t *testing.T) {
	replicas := int32(1)
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "web"},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{{
						Name: "web",
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("100m"),
								corev1.ResourceMemory: resource.MustParse("128Mi"),
							},
						},
					}},
				},
			},
		},
	}
	client := fake.NewSimpleClientset(deployment)
	provider := &DirectProvider{client: client, clusterID: "k3s", logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	items, err := provider.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 workload, got %d", len(items))
	}
	if items[0].Provider != "direct" || items[0].Name != "web" || items[0].Current == nil || items[0].Current.Replicas == nil || *items[0].Current.Replicas != 1 {
		t.Fatalf("unexpected workload: %#v", items[0])
	}

	resolved, err := provider.Resolve(context.Background(), "k3s", "demo", "web", "Deployment")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := provider.Resolve(context.Background(), "k3s", "demo", "web", "deployment"); err != nil {
		t.Fatalf("resolve lowercase kind: %v", err)
	}
	if _, ok := resolved.Handle.(argocd.Workload); !ok {
		t.Fatalf("expected live workload handle, got %T", resolved.Handle)
	}

	if err := provider.Patch(context.Background(), resolved, "merge", `{"spec":{"replicas":2}}`); err != nil {
		t.Fatalf("patch: %v", err)
	}
	updated, err := client.AppsV1().Deployments("demo").Get(context.Background(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if updated.Spec.Replicas == nil || *updated.Spec.Replicas != 2 {
		t.Fatalf("expected 2 replicas, got %#v", updated.Spec.Replicas)
	}

	if _, err := provider.Resolve(context.Background(), "other", "demo", "web", "Deployment"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected not found for other cluster, got %v", err)
	}
}

func TestDirectProviderResizeInPlaceBarePod(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "standalone", Labels: map[string]string{"app": "standalone"}},
		Spec: corev1.PodSpec{
			Containers: []corev1.Container{{
				Name: "app",
				Resources: corev1.ResourceRequirements{
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("500m"),
						corev1.ResourceMemory: resource.MustParse("1Gi"),
					},
				},
			}},
		},
		Status: corev1.PodStatus{
			Phase: corev1.PodRunning,
			Conditions: []corev1.PodCondition{{
				Type: corev1.PodReady, Status: corev1.ConditionTrue,
			}},
		},
	}
	client := fake.NewSimpleClientset(pod)
	provider := &DirectProvider{client: client, clusterID: "k3s", inPlaceResize: true, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}

	items, err := provider.List(context.Background())
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 || items[0].Kind != "Pod" || items[0].Name != "standalone" {
		t.Fatalf("expected bare pod workload, got %#v", items)
	}
	resolved, err := provider.Resolve(context.Background(), "k3s", "demo", "standalone", "Pod")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.Pods == nil || resolved.Pods.Ready != 1 || resolved.Pods.Phase != "Running" {
		t.Fatalf("unexpected pod summary: %#v", resolved.Pods)
	}
	if resolved.Current == nil || len(resolved.Current.Containers) != 1 || resolved.Current.Containers[0].CPURequest != 0.5 {
		t.Fatalf("unexpected pod current resources: %#v", resolved.Current)
	}
	result, err := provider.Resize(context.Background(), resolved, []ResizeTarget{{
		Name: "app", CPURequest: 0.1, RAMRequestBytes: 128 * 1024 * 1024,
	}})
	if err != nil {
		t.Fatalf("resize: %v", err)
	}
	if result.Resized != 1 || result.TemplateUpdated {
		t.Fatalf("unexpected resize result: %#v", result)
	}
	updatedPod, err := client.CoreV1().Pods("demo").Get(context.Background(), "standalone", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get pod: %v", err)
	}
	if got := updatedPod.Spec.Containers[0].Resources.Requests.Cpu().String(); got != "100m" {
		t.Fatalf("expected pod CPU request 100m, got %s", got)
	}
}

func TestDirectProviderResizeRejectsManagedWorkload(t *testing.T) {
	controller := true
	replicas := int32(1)
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "db"},
		Spec: appsv1.StatefulSetSpec{
			Replicas:       &replicas,
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{Type: appsv1.OnDeleteStatefulSetStrategyType},
			Selector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": "db"}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "db"}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "db"}}},
			},
		},
	}
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "demo", Name: "db-0", Labels: map[string]string{"app": "db"},
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "apps/v1", Kind: "StatefulSet", Name: "db", UID: "sts-uid", Controller: &controller,
			}},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "db"}}},
	}
	client := fake.NewSimpleClientset(sts, pod)
	provider := &DirectProvider{client: client, clusterID: "k3s", inPlaceResize: true, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	resolved, err := provider.Resolve(context.Background(), "k3s", "demo", "db", "StatefulSet")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := provider.Resize(context.Background(), resolved, []ResizeTarget{{Name: "db", CPURequest: 0.1, RAMRequestBytes: 128 * 1024 * 1024}}); !errors.Is(err, ErrResizeUnsupported) {
		t.Fatalf("expected ErrResizeUnsupported, got %v", err)
	}
}

func TestDirectProviderResizeDisabledFallsBack(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Namespace: "demo", Name: "standalone"},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{
			Name: "app",
			Resources: corev1.ResourceRequirements{Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("500m"),
				corev1.ResourceMemory: resource.MustParse("1Gi"),
			}},
		}}},
	}
	client := fake.NewSimpleClientset(pod)
	provider := &DirectProvider{client: client, clusterID: "k3s", logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	resolved, err := provider.Resolve(context.Background(), "k3s", "demo", "standalone", "Pod")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := provider.Resize(context.Background(), resolved, []ResizeTarget{{Name: "app", CPURequest: 0.1, RAMRequestBytes: 128 * 1024 * 1024}}); !errors.Is(err, ErrResizeUnsupported) {
		t.Fatalf("expected ErrResizeUnsupported, got %v", err)
	}
}
