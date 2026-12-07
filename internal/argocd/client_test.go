package argocd

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/slim/kubeco/internal/config"
)

func TestResolveAndPatch(t *testing.T) {
	var patchBody string
	var patchQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Fatalf("unexpected auth header %q", r.Header.Get("Authorization"))
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/applications":
			io.WriteString(w, `{"items":[{"metadata":{"name":"web-app"},"spec":{"source":{"repoURL":"git@github.com:acme/platform.git","path":"apps/web","targetRevision":"main"},"destination":{"name":"in-cluster","namespace":"web"},"syncPolicy":{"automated":{"selfHeal":true}}},"status":{"sync":{"status":"Synced"},"health":{"status":"Healthy"}}}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/applications/web-app/managed-resources":
			io.WriteString(w, `{"items":[{"group":"apps","version":"v1","kind":"Deployment","namespace":"web","name":"web","liveState":"{\"metadata\":{\"name\":\"web\",\"namespace\":\"web\"},\"spec\":{\"replicas\":2,\"template\":{\"spec\":{\"containers\":[{\"name\":\"app\",\"resources\":{\"requests\":{\"cpu\":\"500m\",\"memory\":\"256Mi\"},\"limits\":{\"cpu\":\"1\",\"memory\":\"512Mi\"}}}]}}}}"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/applications/web-app/resource":
			data, _ := io.ReadAll(r.Body)
			patchBody = string(data)
			patchQuery = r.URL.Query()
			io.WriteString(w, `{"manifest":"{}"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := New(config.ArgoCDConfig{Enabled: true, URL: server.URL, Token: "token", Timeout: config.Duration(time.Second)}, slog.Default())
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	resolver := NewResolver(client, time.Minute, slog.Default())
	resolved, err := resolver.Resolve(context.Background(), "k3s", "web", "web", "")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if resolved.App != "web-app" || resolved.Kind != "Deployment" || resolved.Cluster != "in-cluster" {
		t.Fatalf("unexpected resolved workload: %+v", resolved)
	}
	if resolved.RepoLink != "https://github.com/acme/platform/tree/main/apps/web" {
		t.Fatalf("unexpected repo link %q", resolved.RepoLink)
	}
	if !resolved.SelfHeal || !resolved.AutoSync {
		t.Fatal("expected auto-sync/self-heal")
	}
	live, _, err := resolver.Workload(context.Background(), resolved)
	if err != nil {
		t.Fatalf("workload: %v", err)
	}
	if len(live.Spec.Template.Spec.Containers) != 1 || ParseCPU(live.Spec.Template.Spec.Containers[0].Resources.Requests["cpu"]) != 0.5 {
		t.Fatalf("unexpected live workload: %+v", live)
	}
	if err := resolver.Patch(context.Background(), resolved, "merge", `{"spec":{"replicas":0}}`); err != nil {
		t.Fatalf("patch: %v", err)
	}
	var decoded string
	if err := json.Unmarshal([]byte(patchBody), &decoded); err != nil {
		t.Fatalf("patch body is not a JSON string: %v (%q)", err, patchBody)
	}
	if patchQuery.Get("patchType") != "application/merge-patch+json" ||
		patchQuery.Get("namespace") != "web" ||
		patchQuery.Get("resourceName") != "web" ||
		patchQuery.Get("version") != "v1" ||
		patchQuery.Get("kind") != "Deployment" ||
		patchQuery.Get("group") != "apps" {
		t.Fatalf("unexpected patch query: %v", patchQuery)
	}
	if !strings.Contains(decoded, `"replicas":0`) {
		t.Fatalf("unexpected patch body: %q", decoded)
	}
}

func TestRepoLink(t *testing.T) {
	cases := map[string]string{
		"https://github.com/acme/repo.git":      "https://github.com/acme/repo/tree/main/apps/web",
		"git@gitlab.com:acme/repo.git":          "https://gitlab.com/acme/repo/-/tree/main/apps/web",
		"ssh://git@bitbucket.org/acme/repo.git": "https://bitbucket.org/acme/repo/src/main/apps/web",
	}
	for repo, want := range cases {
		if got := RepoLink(repo, "main", "apps/web"); got != want {
			t.Fatalf("RepoLink(%q) = %q, want %q", repo, got, want)
		}
	}
}

func TestQuantity(t *testing.T) {
	if got := ParseCPU("250m"); got != 0.25 {
		t.Fatalf("ParseCPU(250m) = %v", got)
	}
	if got := ParseMemory("128Mi"); got != 128*1024*1024 {
		t.Fatalf("ParseMemory(128Mi) = %v", got)
	}
	if got := FormatCPU(0.256); got != "256m" {
		t.Fatalf("FormatCPU = %q", got)
	}
	if got := FormatMemory(134217728); got != "128Mi" {
		t.Fatalf("FormatMemory = %q", got)
	}
}
