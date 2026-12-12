# kubeco

Open-source Kubernetes cost analytics — a free, scalable alternative to Kubecost,
built on top of [OpenCost](https://opencost.io) and ClickHouse. Written in Go.

kubeco does **not** re-implement cost allocation. It consumes OpenCost's
allocation API from every cluster, normalizes the data, stores it efficiently in
ClickHouse, and exposes fast aggregation APIs plus a built-in web UI.

The name is a nod to both sides of the same problem: **economy × ecology**.
Dashboard views cover spend, waste attribution, drill-downs and an estimated
energy / carbon / water footprint.

For the full path from OpenCost scraping to storage, API, UI views and workload
actions, read [`docs/how-it-works.md`](docs/how-it-works.md).

```
                 ┌─────────────────────┐
   cluster A ───▶│  OpenCost (API)      │──┐
                 └─────────────────────┘  │     ┌──────────────┐     ┌──────────────┐
                 ┌─────────────────────┐  ├────▶│  kubeco      │────▶│  ClickHouse  │
   cluster B ───▶│  OpenCost (API)      │──┤     │  collector   │     │  raw+rollup  │
                 └─────────────────────┘  │     └──────────────┘     └──────┬───────┘
                 ┌─────────────────────┐  │     ┌──────────────┐            │
   cluster C ───▶│  OpenCost (API)      │──┘     │  kubeco API  │◀───────────┘
                 └─────────────────────┘        │  + web UI    │
                                                └──────────────┘
```

## Why it scales

- **Two storage tiers.** The collector writes pod-level *raw* samples **and**
  pre-aggregated *rollups* (cluster / namespace / workload). Single-label
  grouping and filtering are served from a dedicated `label_rollups` table, so
  dashboards and “who wastes what” stay fast even without raw history.
- **Label rollups at scale.** Each label key/value is aggregated per workload
  window with a configurable allowlist and a noisy-key denylist
  (`pod-template-hash`, controller revisions, pod UIDs, …). Raw samples remain
  optional and short-lived; label drill-downs keep working in `store_raw: false`
  deployments.
- **Aligned, immutable windows.** The collector checks on every interval but
  only queries OpenCost when a new completed, interval-aligned window exists.
  Re-scraping the same window is idempotent thanks to
  `ReplacingMergeTree` + `FINAL`, so restarts and multiple collector replicas do
  not double-count.
- **ClickHouse-native layout.** Monthly partitions, `LowCardinality` dimensions,
  and a `(cluster, window_start, …)` sort key so queries prune by cluster and
  time before touching data.
- **Stateless services.** `kubeco server` can be scaled horizontally behind a
  load balancer; one `kubeco collector` (or one per group of clusters) handles
  ingestion.
- **Bounded output.** Collector aggregation reduces millions of pods to a few
  thousand workload rollups per window before they reach the API path.
- **Retention control.** Raw samples expire quickly (default 30 days), rollups
  are kept long term (default 400 days). Both are configurable.

> For very large fleets (millions of pods), set `collector.aggregate` to
> `namespace` or `workload` and `collector.store_raw: false`. Dashboards and
> single-label drill-downs keep working from rollups. Enable `store_raw` only
> where pod- or container-level history matters.

## Quick start (demo, no Kubernetes required)

```bash
docker compose up --build
```

Then open <http://localhost:8080>. The compose stack starts ClickHouse, a
synthetic OpenCost server (`mock-opencost`) generating 2,000 pods across 40
namespaces, and kubeco. Data appears after the first collector cycle (~30s).

## Simulated AWS cluster with KWOK

For a Kubernetes-shaped demo with fake AWS nodes, 80 Deployments, node/PV assets,
actions and KRR data, use the KWOK overlay instead of a real cluster:

```bash
KUBE_CONTEXT=default ./deploy/k8s/sim/install.sh
kubectl --context default -n kubeco-sim port-forward svc/kubeco 18143:80
# open http://localhost:18143
```

The simulation is isolated in the `kubeco-sim` namespace and exposes NodePort
`30086`, leaving the existing `kubeco` stack untouched. KWOK creates the fake
nodes and pods; `mock-opencost` serves both OpenCost allocations/assets and the
fake Prometheus API used by KRR and PV usage. See
[`deploy/k8s/sim/README.md`](deploy/k8s/sim/README.md) for the architecture,
verification, reset and removal commands, and the known differences from a real
EKS cluster.

## Connect real clusters

1. Deploy OpenCost in each cluster (or one scoped OpenCost per Mimir
   tenant/cluster) and make its API reachable from kubeco.
2. Point the collector at each OpenCost endpoint in `config.yaml`:

```yaml
collector:
  clusters:
    - name: prod
      cluster_id: prod
      opencost_url: http://opencost.opencost.svc.cluster.local:9003
      token: ""            # optional bearer token
      timeout: 30s
      # Optional Prometheus endpoint for the KRR/Robusta cross-check.
      # prometheus_url: http://prometheus-server.prometheus-system.svc.cluster.local:80
      # Optional OpenCost V2 filter for shared/multi-tenant clusters:
      # filter: 'cluster:"prod"+namespace:"team-a"'
      # Or a namespace allowlist (used when filter is empty):
      # namespaces: [team-a, team-b]
```

`filter` and `namespaces` scope what kubeco ingests. They do **not** reduce the
Prometheus/Mimir query scope in OpenCost 1.121.x: OpenCost computes allocations
first, then applies the filter. For real source-side scoping, run one OpenCost
per Mimir tenant/cluster with `PROMETHEUS_HEADER_X_SCOPE_ORGID` and
`CURRENT_CLUSTER_ID_FILTER_ENABLED=true`, then point each kubeco cluster entry at
its scoped OpenCost. See `deploy/k8s/multi-tenant/opencost-values.example.yaml`
for Kubernetes and `deploy/docker/opencost-multi-tenant/README.md` for a
minimal single-cluster Docker test or a central multi-tenant Compose setup.

3. Run a single binary (API + collector + alerts) or split the roles:

```bash
kubeco all       -config config.yaml   # default
kubeco server    -config config.yaml   # API + UI only
kubeco collector -config config.yaml   # ingestion only (add -once for cron)
kubeco proxy     -config config.yaml   # Prometheus/Mimir gateway only
```

## Real mode on Kubernetes

The demo manifest runs a synthetic OpenCost server. For real data, install
Prometheus and OpenCost in your cluster, then deploy the real overlay which
removes `mock-opencost` and points kubeco at the in-cluster OpenCost service.
Prebuilt provider overlays cover AWS, GCP and custom pricing.

```bash
# 1. Prometheus (skip if you already run one and adapt the OpenCost values)
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
helm repo update
helm upgrade --install prometheus prometheus-community/prometheus \
  --namespace prometheus-system --create-namespace \
  --set prometheus-pushgateway.enabled=false \
  --set alertmanager.enabled=false \
  -f https://raw.githubusercontent.com/opencost/opencost/develop/kubernetes/prometheus/extraScrapeConfigs.yaml

# 2. OpenCost
helm repo add opencost https://opencost.github.io/opencost-helm-chart
helm repo update
# Pick one: opencost-values.aws.yaml, opencost-values.gcp.yaml or
# opencost-values.custom.yaml. The AWS/GCP overlays use public price lists.
PROVIDER_OVERLAY=deploy/k8s/real/opencost-values.custom.yaml
helm upgrade --install opencost opencost/opencost \
  --namespace opencost --create-namespace \
  -f deploy/k8s/real/opencost-values.yaml \
  -f "$PROVIDER_OVERLAY"

# Verify the OpenCost API before deploying kubeco
kubectl -n opencost port-forward svc/opencost 9003:9003
curl 'http://localhost:9003/allocation/compute?window=60m' | head

# 3. Build and import the kubeco image into k3s (or push to your registry)
docker build --target kubeco -t kubeco-kubeco:local .
docker save kubeco-kubeco:local | sudo k3s ctr images import -

# 4. Deploy kubeco + ClickHouse, without the mock OpenCost
kubectl apply -k deploy/k8s/real
kubectl -n kubeco rollout status deploy/clickhouse --timeout=180s
kubectl -n kubeco rollout status deploy/kubeco --timeout=180s

# 5. Open the UI
kubectl -n kubeco port-forward svc/kubeco 8080:80
# http://localhost:8080
```

`deploy/k8s/real/kustomization.yaml` points at
`http://opencost.opencost.svc.cluster.local:9003` and uses `cluster_id: k3s`.
If OpenCost runs in another namespace, use an external URL, or you want a
different cluster name, edit those values and re-apply:

```bash
kubectl apply -k deploy/k8s/real
```

The OpenCost values point at `prometheus-server.prometheus-system:80` (the
Prometheus chart Service port, not 9090). If you already have Prometheus,
update `deploy/k8s/real/opencost-values.yaml` before installing OpenCost.

See [`deploy/k8s/real/README.md`](deploy/k8s/real/README.md) for the complete
procedure: Prometheus + OpenCost installation, selecting the AWS, GCP or custom
pricing provider, applying Savings Plans/discounts in kubeco, image import,
switching from the demo to real mode (remove `mock-opencost` and reset
ClickHouse), verification, and troubleshooting.

The real overlay collects completed **5-minute** windows, so the first costs
appear within ~5 minutes and the UI stays close to real time. The collector
wakes every 30 seconds but calls OpenCost only when a new 5-minute window is
complete. OpenCost only computes recent allocations; ClickHouse keeps the
long-term history.

## Configuration

See [`config.example.yaml`](config.example.yaml). Environment overrides:

| Variable | Description |
| --- | --- |
| `KUBECO_CONFIG` | Config file path (default `config.yaml`) |
| `KUBECO_LOG_LEVEL` | `debug`, `info`, `warn`, `error` |
| `KUBECO_SERVER_ADDR` | Listen address, e.g. `:8080` |
| `KUBECO_CLICKHOUSE_DSN` | ClickHouse DSN |
| `KUBECO_CLICKHOUSE_DATABASE` | Database name |
| `KUBECO_CURRENCY` | Display/collector currency |
| `KUBECO_ARGOCD_URL` | ArgoCD API URL, e.g. `https://argocd.example.com` |
| `KUBECO_ARGOCD_TOKEN` | ArgoCD API token (Bearer) |
| `KUBECO_ARGOCD_TOKEN_FILE` | Read the ArgoCD token from a file instead |
| `KUBECO_ARGOCD_INSECURE` | Skip TLS verification (`true`/`false`) |
| `KUBECO_ARGOCD_CLUSTER_MAP` | Kubeco→Argo cluster mapping, e.g. `kubeco=in-cluster,prod=arn:...` |

The schema is created automatically at startup. The database is created if
missing (when the ClickHouse user has permission).

## API

| Method | Path | Description |
| --- | --- | --- |
| `GET` | `/healthz` | Liveness + version |
| `GET` | `/readyz` | Readiness (pings ClickHouse) |
| `GET` | `/metrics` | Prometheus metrics |
| `GET` | `/api/v1/costs` | Time series, grouped |
| `GET` | `/api/v1/summary` | Totals for a range, grouped |
| `GET` | `/api/v1/clusters` | Known clusters + last seen |
| `GET` | `/api/v1/efficiency` | Requests vs usage, efficiency, waste attribution and unmounted-PVC waste |
| `GET` | `/api/v1/savings` | Rightsizing, abandoned-workload and unmounted-PVC savings |
| `GET` | `/api/v1/recommendations/krr` | Independent KRR/Robusta workload targets from Prometheus (CPU/RAM) |
| `GET` | `/api/v1/assets/nodes` | Node-level cost and efficiency |
| `GET` | `/api/v1/assets/pvs` | Persistent volume cost, claim metadata, capacity and observed usage from Prometheus |
| `GET` | `/api/v1/eco` | Estimated energy, CO₂e, water and tree-years |
| `GET` | `/api/v1/labels` | Discovered pod label keys |
| `GET` | `/api/v1/label-values?key=team` | Values for a pod label key |
| `GET` | `/api/v1/filter-values?field=namespace` | Searchable values for a filter field |
| `GET` | `/api/v1/settings/labels` | Hidden label keys and merge aliases |
| `PUT` | `/api/v1/settings/labels` | Replace hidden label keys and merge aliases |
| `GET` | `/api/v1/settings/exclusions` | Cluster/namespace/workload/pod/node/label exclusions |
| `PUT` | `/api/v1/settings/exclusions` | Replace exclusion rules |
| `GET` | `/api/v1/settings/savings` | Savings calculator assumptions and cloud commitments |
| `PUT` | `/api/v1/settings/savings` | Replace savings assumptions and commitments |
| `GET` | `/api/v1/settings/schedules` | Workload operating schedules with current state |
| `POST` | `/api/v1/settings/schedules` | Create or update a workload operating schedule |
| `DELETE` | `/api/v1/settings/schedules/{id}` | Delete a workload operating schedule |
| `GET` | `/api/v1/admin/overview` | Runtime summary for the Admin screen |
| `GET` | `/api/v1/admin/argocd` | ArgoCD settings (token never returned) |
| `PUT` | `/api/v1/admin/argocd` | Save ArgoCD settings and reload the resolver live |
| `POST` | `/api/v1/admin/argocd/test` | Test an ArgoCD URL/token and count applications |
| `DELETE` | `/api/v1/admin/argocd` | Reset stored ArgoCD settings to environment/config values |
| `GET` | `/api/v1/actions/preview` | Resolve a workload through ArgoCD (`cluster`, `namespace`, `workload`, optional `kind`) |
| `POST` | `/api/v1/actions/scale` | Scale a Deployment/StatefulSet/Rollout through ArgoCD |
| `POST` | `/api/v1/actions/rightsize` | Patch workload templates; direct provider can resize standalone pods in place when `direct.in_place_resize` is enabled |
| `GET` | `/api/v1/budgets` | List budgets |
| `POST` | `/api/v1/budgets` | Create/update a budget |
| `DELETE` | `/api/v1/budgets/{id}` | Delete a budget |
| `GET` | `/api/v1/alerts` | Recent alerts |

Query parameters for `/costs`, `/summary`, `/efficiency`, `/savings` and `/eco`:

- `window` — relative window (`10m`, `1h`, `6h`, `24h`, `7d`, `30d`), default `24h`
- `from` / `to` — RFC3339 bounds or `YYYY-MM-DD`
- `step` — bucket size (`5m`, `1h`, `1d`) or `auto`
- `groupBy` — comma list of `cluster`, `namespace`, `workload`, `workload_kind`,
  `node`, `pod`, `container`, `label:<key>`
- `cluster`, `namespace`, `workload`, `pod`, `node` — comma lists
- `label` — repeatable `key=value`
- `limit`, `offset`, `sort`, `order` — server-side pagination/sorting for
  `/summary`, `/efficiency`, `/eco`, `/savings`, `/assets/nodes`, `/assets/pvs`,
  `/labels`, `/label-values` and `/filter-values`

`/api/v1/recommendations/krr` accepts `window` / `from` / `to`, `cluster`,
`namespace`, `workload`, `kind`, plus `cpu_percentile` (default `95`),
`memory_buffer` (default `15`), `points_required` (default `100`),
`oom_bump_up_ratio` (default `1.2`), `oom_min_bump_up` (default `104857600`
bytes) and `step` (default derived from the selected history).

The web UI uses the same parameters for drill-downs: click a namespace to move
to workloads, then to pods. The group-by picker is a searchable command palette
over every dimension and discovered pod label (e.g. `team`, `app`) — focus it
with `Ctrl K` / `⌘K` or `/`, then type and press Enter. The **Filters** builder
adds chips for `namespace`, `workload`, `node`, `pod` or any label key; values
are searched server-side, so thousands of namespaces and high-cardinality label
values stay responsive. Data tables have sortable headers and pagers. Each main
view also has a bubble map that makes the biggest spend, waste, carbon, node or
savings item obvious at a glance; bubbles are sized by the active metric and
clickable for drill-down where relevant. The **History** view adds stacked trend
charts, composition donuts, legend toggles and a top-movers table for spend,
carbon, CPU or memory. Light and dark themes
are both supported and the choice is persisted locally.

Label grouping is served from `label_rollups` for a single key (and single
`label` filter). Pod, container, node, multi-label and mixed queries fall back
to `cost_samples`. Configure cardinality with:

```yaml
collector:
  label_keys: [team, app, cost-center]   # optional allowlist
  exclude_label_keys: [my-high-cardinality-key]
```

The **Config** screen in the UI is the runtime counterpart, with **Labels &
aliases**, **Exclusions**, **Savings plans** and **Schedules** tabs. Hide noisy label keys,
merge equivalent keys into a canonical label (first non-empty source wins), and
exclude clusters, namespaces, workloads, pods, nodes or label values from
totals, history, breakdowns, filters and label suggestions. Label rules are
applied by the collector to new scrapes and recent lookback windows; exclusions
are applied at query time. Historical rows are not rewritten.

The **Savings plans** tab controls the savings calculator and cloud
commitments:

- **Assumptions** — target headroom (usage multiplier), rightsizing deadband,
  abandoned-workload CPU/RAM thresholds, monthly hours and minimum monthly
  savings. Monthly hours can be entered manually or derived from operating
  days, a daily start/end window (overnight windows supported) and a timezone.
- **Commitments** — AWS Savings Plans / Reserved Instances, GCP CUD or Azure
  RI modeled as discounts with a provider, scope (`global`, `cluster`,
  `namespace`, `workload`, `node` or `label:key=value`), validity dates and an
  enabled flag. The collector applies the first active match to new scrapes and
  recent lookback windows, and to node/PV assets, so all cost, efficiency,
  savings and budget views use the discounted rates. Changing a commitment does
  not rewrite older history.
- The **Savings** view lists configured commitments with their scope, discount
  and active status.

```bash
# Configure calculator assumptions and a label-scoped savings plan
curl -X PUT localhost:8080/api/v1/settings/savings \
  -H 'Content-Type: application/json' \
  -d '{
    "targetHeadroomPercent": 20,
    "deadbandPercent": 10,
    "abandonedCpuThresholdCores": 0.01,
    "abandonedRamThresholdBytes": 1000000,
    "monthlyHours": 730,
    "minMonthlySavings": 0.01,
    "commitments": [{
      "name": "AWS compute 2026",
      "provider": "aws",
      "scopeType": "label",
      "scopeValue": "team=platform",
      "discountPercent": 30,
      "startDate": "2026-01-01",
      "endDate": "2026-12-31",
      "enabled": true
    }]
  }'
```

### KRR / Robusta cross-check

The **Savings** view also has an on-demand **KRR cross-check** button. It
re-queries Prometheus directly and compares KRR/Robusta-style targets with the
OpenCost recommendation. OpenCost remains the source of truth for stored cost
and savings; KRR never rewrites cost rows.

Configure one Prometheus endpoint per cluster:

```yaml
collector:
  clusters:
    - name: prod
      cluster_id: prod
      opencost_url: http://opencost.opencost.svc.cluster.local:9003
      prometheus_url: http://prometheus-server.prometheus-system.svc.cluster.local:80
      # prometheus_token: ""
      # prometheus_tenant: ""          # sent as X-Scope-OrgID
      # prometheus_cluster_label: cluster
      # prometheus_headers:
      #   X-Scope-OrgID: tenant-a
```

The engine follows KRR's simple strategy: CPU is the sum of per-container
`quantile_over_time(0.95, max by (namespace,pod,container) (rate(...)))`; RAM is
the sum of per-container peak working set plus the configured memory buffer
(15% by default). Each container needs at least `points_required` samples.
Workloads are resolved through `kube_pod_owner` and `kube_replicaset_owner`, so
Prometheus must scrape kube-state-metrics. If a container's last termination
reason was `OOMKilled` in the selected window, its RAM target is raised like
VPA: `max(basis + 100Mi, basis × 1.2)`, where `basis` is the larger of the
container request and observed peak. The endpoint returns warnings rather than
failing the Savings page when a cluster has no Prometheus URL or no data.

```bash
curl 'localhost:8080/api/v1/recommendations/krr?window=7d&cpu_percentile=95&memory_buffer=15&points_required=100'
```

KRR uses the `namespace`, `pod` and `container` labels on cAdvisor metrics. The
default step scales from 75s over 24h to 15m over 30d so a 14-day cross-check
stays bounded. For Mimir, use `prometheus_tenant` or an explicit
`X-Scope-OrgID` header.

In the Act modal, KRR is first queried for the resolved action target (for
example the Deployment returned by the Direct or ArgoCD provider). If the cost
and KRR data are still stored at pod level, kubeco retries with the original pod
target and shows `KRR matched the underlying pod <name>` instead of an empty
result. This fallback only affects the cross-check; it does not rewrite cost
rows or change the action target.

### Prometheus/Mimir gateway

Some managed Prometheus/Mimir tenants do not expose every metric OpenCost
expects (`kube_pod_container_status_running`, `pod_info`, `pod_pvc_volume`,
`container_memory_allocations_bytes`, ...). The optional `kubeco proxy` is a
stateless reverse proxy that renames those metric identifiers in PromQL and
injects the tenant/auth headers before forwarding. Point OpenCost (and KRR) at
it instead of Prometheus directly.

```bash
kubeco proxy -config config.yaml
curl localhost:8081/healthz
curl localhost:8081/prometheus/api/v1/query?query=pod_info
```

It proxies every path except the reserved local endpoints `/healthz`, `/readyz`
and `/metrics`, matches routes by longest `path_prefix`, strips that prefix,
and preserves the upstream URL path. It rewrites `query` and `match[]` values in
both GET query strings and `application/x-www-form-urlencoded` POST bodies.
PromQL strings and label keys are not rewritten. Aliases only rename existing
metrics: the target metric must already be scraped and must expose compatible
labels/values.

```yaml
prometheus_proxy:
  addr: ":8081"
  routes:
    - name: prod
      path_prefix: /prometheus
      upstream_url: http://mimir.monitoring.svc.cluster.local:8080/prometheus
      headers:
        X-Scope-OrgID: prod
      basic_auth:
        username: kubeco
        password_file: /etc/prometheus-proxy/auth/password
      metric_aliases:
        kube_pod_container_status_running: kube_pod_container_info
        pod_info: kube_pod_info
        pod_pvc_volume: kube_pod_spec_volumes_persistentvolumeclaims_info
        container_memory_allocations_bytes: container_memory_working_set_bytes
```

Routes, headers and aliases are independent, so one Deployment can serve
several Mimir tenants/clusters or several upstreams. The proxy keeps no state,
which makes it safe to run multiple replicas behind a Service and scale with an
HPA. See [`config.example.yaml`](config.example.yaml) for all options and
[`deploy/k8s/prometheus-proxy.yaml`](deploy/k8s/prometheus-proxy.yaml) for a
two-replica example. That manifest includes an HPA, so install
`metrics-server` if the cluster does not already provide resource metrics.

### Operating schedules

The **Schedules** tab defines per-workload operating days/hours, timezone,
active replica count and whether to scale to zero outside those hours. The
scheduler runs in `all` mode and reconciles schedules every minute through
ArgoCD: it patches replicas to the configured count inside the window and to
zero outside when `scaleToZero` is enabled; when it is disabled, the workload
stays at the configured replica count. Disable a schedule to leave its workload
alone. The action preview also shows whether a schedule is currently
active and when the next transition occurs. Schedules save immediately; they do
not require the main **Save configuration** button.

The **Assets** screen has **Nodes** and **Persistent volumes** tabs. The PV view
joins OpenCost allocation volume costs with `/assets` claim metadata (claim name,
namespace, storage class, capacity) and aggregates one row per PV. PV rows store
the pod's node and normalized labels, so exclusions on `node` and `label:<key>`
apply to the PV view as well as the cost views.

When Prometheus is configured, the PV view also shows **observed used** bytes
and a **usage** percentage from `kubelet_volume_stats_used_bytes`,
`kubelet_volume_stats_capacity_bytes` and `kubelet_volume_stats_available_bytes`.
Metrics are grouped by namespace and claim and filtered by
`prometheus_cluster_label` when set. Clusters without kubelet volume stats
(for example some kind/local-path setups) keep the cost and capacity data and
show usage as unavailable.

### ArgoCD actions

The **Waste** and **Savings** tables expose an **Act** button for workloads that
belong to an ArgoCD application. The preview resolves the live resource through
ArgoCD's managed-resources API, shows the current requests, and offers:

- **Scale to zero** for Deployments, StatefulSets and Argo Rollouts.
- **Rightsize** using the Savings recommendation as the initial CPU/RAM target;
  both values stay editable before applying.

Changes are patched on the live resource through the ArgoCD API. Warnings are
shown when the application has automated sync/self-heal, since ArgoCD may revert
a live-only patch until the manifest is updated. Repository and ArgoCD links are
included in the preview; opening a Git pull request from the UI is not automated
yet. The Waste table needs grouping by both `cluster` and `workload` to offer
actions; Savings recommendations already carry the cluster and workload.

Configure the integration with the environment variables above, preferably from
a Secret so the token is never committed. The base deployment reads an optional
`argocd-auth` Secret and stays disabled when it is absent:

```bash
kubectl -n kubeco create secret generic argocd-auth \
  --from-literal=url=https://argocd.example.com \
  --from-literal=token="$ARGOCD_TOKEN" \
  --from-literal=insecure=false \
  --from-literal=cluster-map=kubeco=in-cluster
```

`cluster-map` maps Kubeco cluster IDs to ArgoCD destination names or server
URLs. Without a mapping, Kubeco uses the workload's cluster name directly. The
token must be allowed to read applications/managed resources and patch the
target resources in ArgoCD.

### Admin screen

The **Admin** tab edits the same ArgoCD integration at runtime. Settings saved
there are stored under the `argocd` key in `app_settings`, take precedence over
environment/config values on restart, and reload the ArgoCD resolver used by
actions and workload schedules immediately. Tokens are write-only through the
API: responses only report whether one is configured. Leave the token field
blank to keep an existing stored token; when no stored token exists, Kubeco can
fall back to the environment token without copying it into ClickHouse. Use
**Test connection** to validate URL, token and TLS options before saving.
**Reset to environment** discards the stored settings and reloads the original
environment/config integration.

The **Waste** and **Savings** views also surface **unmounted PVCs**. The
collector reads OpenCost's Prometheus metrics (`pod_pvc_allocation` with
`pod="unmounted-pvs"`, `pv_hourly_cost`, `kubecost_pv_info` and
`kube_persistentvolumeclaim_info`), stores one `pv_waste` row per claim window
and prices it from the PV hourly rate. Monthly savings use
`capacityGiB × pricePerGBHour × monthlyHours` (730 by default), so they stay
accurate even when the selected window has a few missing scrapes. Only unattached PVCs are reported in this waste figure:
mounted-volume usage is shown in **Assets → Persistent volumes** when kubelet
volume stats are available, but it is not counted as a separate waste line.

```bash
# Hide a key and merge owner/squad into team
curl -X PUT localhost:8080/api/v1/settings/labels \
  -H 'Content-Type: application/json' \
  -d '{"hidden":["noisy"],"aliases":[{"canonical":"team","sources":["owner","squad"]}]}'

# Exclude system namespaces and a label value
curl -X PUT localhost:8080/api/v1/settings/exclusions \
  -H 'Content-Type: application/json' \
  -d '{"rules":[{"field":"namespace","values":["kube-system"]},{"field":"label:team","values":["platform"]}]}'
```

Use `includeHidden=true` on `/labels` to list every discovered key in the
configuration screen, including hidden and merged source keys.

Examples:

```bash
curl 'localhost:8080/api/v1/summary?window=7d&groupBy=namespace'
curl 'localhost:8080/api/v1/costs?window=24h&groupBy=namespace&step=1h'
curl 'localhost:8080/api/v1/summary?window=30d&groupBy=workload&cluster=prod'
curl 'localhost:8080/api/v1/summary?window=7d&groupBy=label:app&label=team=platform'
curl 'localhost:8080/api/v1/efficiency?window=7d&groupBy=label:team'
curl 'localhost:8080/api/v1/eco?window=30d&groupBy=namespace'
curl 'localhost:8080/api/v1/labels?window=7d&q=team&limit=20'
curl 'localhost:8080/api/v1/label-values?window=7d&key=team&q=plat&limit=20'
curl 'localhost:8080/api/v1/filter-values?window=7d&field=namespace&q=prod&limit=20'
curl 'localhost:8080/api/v1/summary?window=7d&groupBy=namespace&limit=25&offset=25&sort=totalCost&order=desc'
```

Budgets are evaluated by the alert engine. A budget fires a `warning` at its
own `warnRatio` of the amount (`0.8` = 80%) and a `critical` at 100%, with a
per-budget cooldown. The UI labels the threshold as `Warn at (%)` and shows an
**At this pace** projection for daily/monthly budgets:

```bash
curl -X POST localhost:8080/api/v1/budgets \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "prod monthly",
    "scopeType": "namespace",
    "scopeValue": "prod",
    "amount": 5000,
    "currency": "USD",
    "period": "monthly",
    "warnRatio": 0.8
  }'
```

`scopeType` is one of `global`, `cluster`, `namespace`, `workload`, `label`
(`scopeValue` = `key=value`). `period` is `daily`, `monthly` or `rolling30d`.

## Storage model

| Table | Engine | Retention | Purpose |
| --- | --- | --- | --- |
| `cost_samples` | `ReplacingMergeTree` | short | Pod/container drill-down |
| `cost_rollups` | `ReplacingMergeTree` | long | Dashboards, budgets, clusters |
| `label_rollups` | `ReplacingMergeTree` | long | Single-label grouping, drill-down and label budgets |
| `node_assets` | `ReplacingMergeTree` | long | Node-level assets and efficiency |
| `pv_assets` | `ReplacingMergeTree` | long | PV cost, claim metadata, node and labels |
| `pv_waste` | `ReplacingMergeTree` | long | Unmounted PVC capacity and priced waste |
| `app_settings` | `ReplacingMergeTree` | — | Label rules and exclusions |
| `budgets` | `ReplacingMergeTree` | — | Budget definitions |
| `alerts` | `MergeTree` | — | Fired alerts |

Queries use `FINAL` to deduplicate re-ingested windows. On monitored rollups the
cost is low; on raw drill-downs it stays bounded by cluster/time filters and the
shorter retention.

## Deployment

Build an image:

```bash
docker build --target kubeco -t kubeco:dev .
```

### Published images

The `Publish images` workflow builds multi-arch images on pushes to `main`,
`v*` tags, and manual runs:

| Image | Docker target |
| --- | --- |
| `ghcr.io/slimaineb/kubeco` | `kubeco` |
| `ghcr.io/slimaineb/kubeco-mock-opencost` | `mock` |

`main` publishes `latest`, `main`, and `sha-*` tags. A `vX.Y.Z` tag publishes
`vX.Y.Z`, `X.Y.Z`, `X.Y`, and `sha-*` tags. The same tags apply to both images.

Use the API image from Helm values:

```yaml
image:
  repository: ghcr.io/slimaineb/kubeco
  tag: v0.1.0 # or latest
```

#### Deploy a released version

The `deploy/k8s/release` overlay builds on the real-mode overlay and replaces
the locally imported image with `ghcr.io/slimaineb/kubeco:<tag>`. Set `newTag`
in `deploy/k8s/release/kustomization.yaml` to a published version, then apply:

```bash
# Example: set newTag: v0.1.0 in deploy/k8s/release/kustomization.yaml
kubectl apply -k deploy/k8s/release
kubectl -n kubeco rollout status deploy/kubeco --timeout=300s
```

To change the running image without editing the overlay:

```bash
kubectl -n kubeco set image deploy/kubeco \
  kubeco=ghcr.io/slimaineb/kubeco:v0.1.0
kubectl -n kubeco rollout status deploy/kubeco --timeout=300s
```

The release overlay uses the real-mode configuration and removes
`mock-opencost`. For the demo stack, apply `deploy/k8s/base` and override both
images with `kubectl set image`:

```bash
kubectl apply -k deploy/k8s/base
kubectl -n kubeco set image deploy/kubeco \
  kubeco=ghcr.io/slimaineb/kubeco:v0.1.0
kubectl -n kubeco set image deploy/mock-opencost \
  mock-opencost=ghcr.io/slimaineb/kubeco-mock-opencost:v0.1.0
```

If the GHCR package stays private, add an `imagePullSecret` to the `kubeco`
ServiceAccount or make the package public in its GitHub package settings.

Run with ClickHouse reachable over the network:

```bash
docker run --rm -p 8080:8080 \
  -e KUBECO_CLICKHOUSE_DSN='clickhouse://kubeco:kubeco@clickhouse:9000/kubeco' \
  -v "$PWD/config.yaml:/config.yaml:ro" \
  kubeco:dev all -config /config.yaml
```

### Local Kubernetes (k3s / k3d / kind)

[`deploy/k8s/kubeco.yaml`](deploy/k8s/kubeco.yaml) deploys a complete single-node
stack in the `kubeco` namespace: ClickHouse on a 10Gi PVC, the kubeco API +
collector, and a synthetic OpenCost demo (`mock-opencost`). The UI is exposed as
a NodePort on **30085**.

Build and load both images into your local cluster:

```bash
docker build --target kubeco -t kubeco-kubeco:local .
docker build --target mock -t kubeco-mock-opencost:local .

# k3d
k3d image import -c <cluster> kubeco-kubeco:local kubeco-mock-opencost:local

# kind
kind load docker-image --name <cluster> kubeco-kubeco:local kubeco-mock-opencost:local

# or push both images to a registry and update image: in the manifest
```

Apply and wait for the stack:

```bash
kubectl apply -f deploy/k8s/kubeco.yaml
kubectl -n kubeco rollout status deploy/clickhouse --timeout=180s
kubectl -n kubeco rollout status deploy/mock-opencost --timeout=120s
kubectl -n kubeco rollout status deploy/kubeco --timeout=180s
```

Open the UI with a port-forward:

```bash
kubectl -n kubeco port-forward svc/kubeco 8080:80
# http://localhost:8080
```

Or use the NodePort directly:

```bash
NODE_IP=$(kubectl get node -o jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}')
echo "http://$NODE_IP:30085"
```

The manifest ships demo credentials (`kubeco` / `kubeco`) and a synthetic
OpenCost server. For a real deployment, use the k3s real-mode overlay above or:

1. Replace `mock-opencost` with your OpenCost URL(s) in the `kubeco-config`
   ConfigMap, or create a separate ConfigMap from your own `config.yaml`.
2. Remove the `mock-opencost` Deployment/Service if unused.
3. Change the ClickHouse credentials in the `clickhouse-auth` Secret (and the
   `dsn` key) before exposing the Service.
4. For multi-replica APIs, run the `server` and `collector` roles as separate
   Deployments. Point the collector at the in-cluster OpenCost services; only
   ClickHouse needs persistence.

```bash
kubectl -n kubeco edit configmap kubeco-config
kubectl -n kubeco rollout restart deploy/kubeco
```

## Development

```bash
make build     # builds bin/kubeco and bin/mock-opencost
make test
make vet
make mock      # synthetic OpenCost on :9003
make up        # docker compose demo
```

Layout:

```
cmd/kubeco            service entrypoint (all / server / collector)
cmd/mock-opencost     synthetic OpenCost API for demos and load tests
internal/api          REST handlers, middleware, embedded web UI
internal/collector    multi-cluster OpenCost ingestion + rollup aggregation
internal/opencost     tolerant OpenCost allocation client
internal/storage      ClickHouse schema and queries
internal/alerts       budget evaluation engine
internal/model        domain types
internal/config       YAML + env configuration
deploy/k8s/sim        KWOK AWS simulation overlay and verification script
```

## Roadmap

- Cloud billing reconciliation (AWS/GCP/Azure exports)
- Carbon factors configurable per region / cloud provider
- CSV/JSON exports and scheduled reports
- Multi-tenant API keys and RBAC
- Query result caching for very large dashboards
