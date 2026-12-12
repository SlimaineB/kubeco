# How kubeco works

This document follows the data from the Kubernetes cluster to the web UI, then
through the actions kubeco can apply. It describes the current code path, not a
future design.

kubeco does not calculate Kubernetes cost allocation itself. OpenCost computes
the allocations, assets and efficiency inputs; kubeco normalizes them, stores
them in ClickHouse, serves queries and optionally applies workload changes.

## End-to-end flow

```text
Kubernetes clusters + Prometheus/Mimir
                  │
                  ▼
        OpenCost per cluster or tenant
          /allocation   /assets   /metrics
                  │
                  ▼
        kubeco collector
          normalize → labels/commitments → rollups
                  │
                  ▼
        ClickHouse
          raw samples | rollups | assets | settings | audit
             │                 │
             │                 ├── alert engine → budgets / alerts
             │                 └── scheduler → delivery provider
             ▼
        kubeco API + embedded UI
             │
             └── actions → ArgoCD or Kubernetes API
```

The main runtime roles are:

| Command | Starts | Typical use |
| --- | --- | --- |
| `kubeco all` | API/UI, collector, alert engine, and the workload scheduler when a delivery provider is enabled | Single-binary or single-container deployment |
| `kubeco server` | API/UI only | Scale the read API independently |
| `kubeco collector` | Collector only | Separate ingestion role; add `-once` for a one-shot run |
| `kubeco collector -once` | One scrape cycle for every configured cluster, then exit | CronJob or debugging |

`kubeco server` runs only the read path. `kubeco collector` runs only ingestion.
The alert engine and workload scheduler are started only by `kubeco all`. The
API is stateless apart from ClickHouse; the collector is the only component that
writes cost data.

## 1. What OpenCost provides

For every configured cluster, kubeco talks to one OpenCost base URL. It uses
three OpenCost surfaces:

| OpenCost endpoint | Used for | Frequency |
| --- | --- | --- |
| `GET /allocation` | Pod/container or aggregated cost allocations for an explicit time window | Every completed collection window |
| `GET /assets?window=60m` | PV claim metadata, storage class and capacity | Every cycle, when available |
| `GET /metrics` | Unmounted PVC capacity and pricing from OpenCost's Prometheus metrics | Every cycle, when available |

The allocation request uses:

- `window=<start>,<end>` in RFC3339. If OpenCost returns HTTP 400, kubeco
  retries with separate `start` and `end` parameters for older versions.
- `format=json`, `accumulate=false`, and `includeIdle=true`.
- `aggregate=pod`, `namespace` or `workload`, from
  `collector.aggregate`.
- `filter=<OpenCost V2 filter>` when configured.

The client accepts allocations returned as an array or as an allocation-name
map, and also accepts a single allocation object. That tolerates differences
between OpenCost versions.

### Pricing provider is an OpenCost concern

kubeco does not fetch AWS or GCP price lists itself. The OpenCost deployment
selects the provider with `CLOUD_PROVIDER` and either uses public provider
prices (`customPricing.enabled=false`) or a custom cost model
(`customPricing.enabled=true`). kubeco consumes the resulting allocation costs
and applies Savings Plans/discounts on top. The committed deployment overlays
are `opencost-values.aws.yaml`, `opencost-values.gcp.yaml` and
`opencost-values.custom.yaml` under `deploy/k8s/real/`.

### Source scoping is an OpenCost concern

`collector.clusters[].filter` and `namespaces` are ingestion filters. In
OpenCost 1.121.x they are applied after allocations have been computed, so they
do **not** reduce the PromQL/Mimir query scope. They are still useful for
storing only a subset of an OpenCost response.

For true source-side scoping, run one OpenCost instance per Mimir tenant and
cluster and set:

```yaml
PROMETHEUS_HEADER_X_SCOPE_ORGID: <mimir-tenant>
CURRENT_CLUSTER_ID_FILTER_ENABLED: "true"
CLUSTER_ID: <cluster-id>
PROM_CLUSTER_ID_LABEL: cluster_id
```

OpenCost then injects `cluster_id="<cluster-id>"` into its Prometheus queries.
The cluster label must exist on the metrics in Mimir; otherwise allocations are
empty. kubeco's `cluster_id` must match OpenCost's `CLUSTER_ID` exactly.

OpenCost does not only need Mimir. It also needs read access to the target
Kubernetes API through a kubeconfig or in-cluster configuration, because it
reads the cluster UID and builds a cluster cache at startup. One OpenCost
process handles one cluster: the kubeconfig context, `CLUSTER_ID` and cluster
filter are process-wide.

See:

- [`deploy/k8s/multi-tenant/opencost-values.example.yaml`](../deploy/k8s/multi-tenant/opencost-values.example.yaml)
- [`deploy/docker/opencost-multi-tenant/README.md`](../deploy/docker/opencost-multi-tenant/README.md)

## 2. Ingestion: completed windows only

The collector starts one goroutine per configured cluster. Each goroutine has
its own OpenCost client and repeats the same cycle:

1. Compute `latest` as the current time truncated to `collector.window`.
   This is the end of the most recently completed, aligned window.
2. Skip the cycle if `latest` is not newer than the last successfully scraped
   window end.
3. For `collector.lookback` windows, scrape:
   `[latest - i*window, latest - (i-1)*window)`.
   The default lookback of 2 re-reads the two most recent completed windows.
4. Fetch PV metadata from `/assets` and unmounted PVCs from `/metrics`.
5. Fetch allocations for each window.
6. Normalize and enrich them, then write the derived tables.

The lookback is deliberate: OpenCost can revise a recent window, and a restart
may lose the in-memory `lastWindowEnd`. Re-ingesting a window is safe because
the cost tables use `ReplacingMergeTree` and reads use `FINAL`.

`collector.interval` is only a scheduler tick. For a 5-minute window, the
collector can wake every 30 seconds but only calls OpenCost when a new
5-minute window is complete. `collector.window` should stay within the range
that OpenCost still computes from its recent allocation cache. The demo uses a
larger window because its mock OpenCost is synthetic.

### Normalization

For each allocation, the collector derives:

- `cluster`: OpenCost allocation property, falling back to the configured
  cluster ID.
- `namespace`, `workload` and `workload_kind`: normalized from the allocation
  properties. Idle allocations become `__idle__`; missing or unallocated
  identities become `__unallocated__`.
- `pod`, `container`, `node` and labels.
- Request and usage hours. OpenCost's request/usage averages are multiplied
  by the allocation duration. Raw `cpuHours`/`ramByteHours` stay separate and
  are preserved even when usage is zero (for example a stuck pod).
- CPU, RAM and total efficiency, clamped to `[0, 1]`. Total efficiency is
  weighted by CPU and RAM cost.
- Cost components and total cost. If OpenCost's `totalCost` is zero, the
  components are summed.

Then it applies:

- **Label aliases and hidden keys** from Settings. These rewrite labels on new
  scrapes and recent lookback windows. Historical rows are not rewritten.
- **Cloud commitments** from Savings plans. Each plan carries a provider
  (`aws`, `gcp`, `azure` or `custom`), a scope and a discount. The first active
  matching commitment discounts CPU, RAM, GPU, PV, network, load-balancer,
  shared and external costs on new scrapes and recent lookback windows. A
  global plan applies one discount to the whole cluster. Historical rows are
  not rewritten.
- **Unmounted PVC filtering**: `namespaces` also filters unmounted PVC rows.
  A bare `filter` does not.

### What gets written

For every window, the collector writes:

| Table | Content |
| --- | --- |
| `cost_samples` | Pod/container-level normalized samples; only when `collector.store_raw=true` |
| `cost_rollups` | Cluster/namespace/workload aggregates for dashboards and budgets |
| `label_rollups` | One row per workload, label key and value; used for single-label grouping and label budgets |
| `node_assets` | Node-level cost, usage and pod count |
| `pv_assets` | PV cost plus claim metadata from OpenCost assets |
| `pv_waste` | Unmounted PVC capacity and priced waste |

Label rollups never include idle or unallocated rows. With
`collector.label_keys` set, only those keys are rolled up. Without it, every
label is rolled up except a built-in denylist for noisy keys such as
`pod-template-hash`, controller revisions, pod UIDs, job names and Helm
metadata. `collector.exclude_label_keys` adds more exclusions.

## 3. Storage model

The schema is created automatically at startup. ClickHouse migrations are
embedded in the binary and executed in filename order. The database is created
when the ClickHouse user has permission.

| Table | Engine | Purpose |
| --- | --- | --- |
| `cost_samples` | `ReplacingMergeTree` | Pod/container drill-down |
| `cost_rollups` | `ReplacingMergeTree` | Dashboards, budgets, cluster summaries |
| `label_rollups` | `ReplacingMergeTree` | Single-label grouping and label budgets |
| `node_assets` | `ReplacingMergeTree` | Node assets and node efficiency |
| `pv_assets` | `ReplacingMergeTree` | PV cost, claim metadata, node and labels |
| `pv_waste` | `ReplacingMergeTree` | Unmounted PVC capacity and waste |
| `app_settings` | `ReplacingMergeTree` | Label rules, exclusions, savings settings, schedules |
| `budgets` | `ReplacingMergeTree` | Budget definitions |
| `alerts` | `MergeTree` | Fired budget alerts |
| `action_audit` | `MergeTree` | Scale/rightsize actions, including scheduler actions |

Cost reads use `FINAL` to remove re-ingested duplicates. Monthly partitions and
`(cluster, window_start, ...)` sorting keys keep cluster and time pruning cheap.

Retention is applied as ClickHouse TTLs:

- `clickhouse.raw_retention_days` (default 30) applies to `cost_samples`.
- `clickhouse.rollup_retention_days` (default 400) applies to `cost_rollups`,
  `label_rollups`, `node_assets`, `pv_assets` and `pv_waste`.

If raw samples expire, pod-level drill-downs stop working but namespace,
workload and single-label dashboards continue from rollups.

## 4. Read path: API queries and the UI

All UI data comes from the same `/api/v1` endpoints. The UI is embedded in the
server binary and served from `/`.

### Range, grouping and filters

Cost endpoints accept:

- `window=10m|1h|6h|24h|7d|30d` (default `24h`), or `from`/`to` as RFC3339 or
  `YYYY-MM-DD`.
- `step` as a duration, `auto`, or day/week units. Auto chooses 5m, 1h, 6h or
  1d depending on the selected span.
- `groupBy` with `cluster`, `namespace`, `workload`, `workload_kind`, `node`,
  `pod`, `container` and `label:<key>`.
- Repeated or comma-separated `cluster`, `namespace`, `workload`, `pod` and
  `node` filters.
- Repeatable `label=key=value` filters.
- `limit`, `offset`, `sort` and `order` on paginated endpoints.

### Query planning

The store chooses the cheapest table that can answer a query:

- `pod`, `container`, `node`, multi-label groups or multi-label filters use
  `cost_samples`.
- A single label group or a single label filter uses `label_rollups`.
- Everything else uses `cost_rollups`.

This is why `store_raw: false` still supports dashboards and single-label
drill-downs, but not pod/container history.

### Exclusions

Exclusions are query-time rules. Unlike label aliases and commitment discounts,
they do not rewrite stored rows. They apply to cost totals, history,
breakdowns, filters, label suggestions, the efficiency view, savings, assets
and cluster lists. Supported fields are `cluster`, `namespace`, `workload`,
`pod`, `node` and `label:<key>`.

There is one important exception: budget spend queries read the stored rollups
directly and do not apply query-time exclusions. A budget can therefore include
traffic that an exclusion hides from dashboards.

### KPI calculations

The views are not independent calculations. They share stored cost, usage and
request hours:

- **CPU efficiency** = CPU usage hours / CPU request hours, clamped to `[0,1]`.
- **RAM efficiency** = RAM usage byte-hours / RAM request byte-hours, clamped
  to `[0,1]`.
- **Workload efficiency** = cost-weighted CPU/RAM efficiency, or a
  usage/request fallback when costs are zero.
- **Overall efficiency** = `(total spend - non-storage waste) / total spend`,
  clamped to `[0,1]`. Non-storage waste is workload waste plus idle and
  unallocated cost; unmounted-PV waste is reported separately.
- **Waste row** = `(1 - CPU efficiency) * CPU cost +
  (1 - RAM efficiency) * RAM cost`. The total is computed from aggregate
  usage/request/cost values, not by summing rows, so it does not drift when the
  group-by changes. Row attribution is normalized to that aggregate workload
  waste. The efficiency view also adds idle, unallocated and unmounted-PV waste
  to its total.
- **Rightsize savings**: `target = usage * (1 + headroom)`. CPU or RAM is
  reduced when the request exceeds `target * (1 + deadband)`. The saved amount
  is the unused request hours multiplied by the observed cost per request
  hour.
- **Abandoned workload**: when the workload has CPU requests, CPU usage is
  below `abandonedCpuThresholdCores` and RAM usage is below
  `abandonedRamThresholdBytes`, the workload's full window cost is counted as
  savings.
- **Observed coverage**: request/usage averages divide by the time span
  actually covered by stored windows for that group, not the full selected
  range. On a fresh install a 7-day selection with 2 hours of data therefore
  shows 2-hour averages, and the UI labels it as `2h of 7d data`. The API
  returns `windowHours` (selected) and `coverageHours` (observed).
- **Monthly savings** use `monthlyHours / coverageHours` as the multiplier.
  Unmounted PVC monthly savings use
  `capacityGiB * pricePerGBHour * monthlyHours`.
- **Savings total (monthly potential)**: rightsizing and abandoned-workload
  recommendations plus unmounted PVC waste. Unused cluster capacity is
  displayed separately because it is not reclaimable from a workload resize.
- **Energy** = CPU usage hours × 0.03 kWh + RAM GB-hours × 0.005 kWh.
- **Carbon** = energy × 0.4 kg CO2e/kWh.
- **Water** = energy × 1.8 L/kWh.
- **Tree-years** = carbon / 21 kg CO2/year.

These eco factors are constants in the API code, not per-region configuration
yet. Currency is a display and rollup label; kubeco performs no FX conversion.

### KRR cross-check

`GET /api/v1/recommendations/krr` is an independent check, not a second cost
engine. kubeco queries the Prometheus endpoint configured on each cluster and
runs KRR/Robusta's simple strategy directly:

- CPU target = sum over containers of
  `quantile_over_time(p, max by (namespace,pod,container) (rate(container_cpu_usage_seconds_total[step]))[history:step])`.
- RAM target = sum over containers of
  `max_over_time(max by (namespace,pod,container) (container_memory_working_set_bytes)[history:step])`
  multiplied by `1 + memoryBufferPercent/100`.
- Each container must have at least `points_required` samples; the default is
  `100`. Workload ownership comes from `kube_pod_owner` and
  `kube_replicaset_owner`, so kube-state-metrics must be scraped.
- OOM bump: containers whose last termination reason was `OOMKilled` anywhere
  in the window use `max(basis + 100Mi, basis × 1.2)` as their RAM target,
  where `basis = max(memory request, observed peak)`. This mirrors VPA's
  `oomBumpUpRatio` / `oomMinBumpUp` behavior. The request comes from
  `kube_pod_container_resource_requests{resource="memory"}`; the reason comes
  from `kube_pod_container_status_last_terminated_reason{reason="OOMKilled"}`.
- Defaults are CPU p95, a 15% RAM buffer and a step that grows from 75s for 24h
  to 15m for 30d.

The response maps KRR targets back to stored OpenCost workload rows and compares
CPU/RAM targets (`agree`, `krr-lower`, `opencost-lower`, `mixed` or `missing`).
It also prices the KRR target with the observed OpenCost $/core-hour and
$/byte-hour from the selected window. Stored costs and the `/savings` response
stay unchanged; the UI renders both recommendations side by side with CPU/RAM
bars. Clusters without `prometheus_url` are skipped with a warning.

In the Act modal, the first query uses the resolved delivery target. Direct and
ArgoCD can resolve a pod-level Savings row to its Deployment or ReplicaSet, but
older OpenCost/KRR data may still be keyed by pod. When the resolved target
returns no row, the UI retries with the original pod target and labels the
result `KRR matched the underlying pod <name>`. This is a display fallback only:
the action still targets the resolved workload and stored cost rows are not
modified.

### UI views

| View | Endpoint(s) | What it answers |
| --- | --- | --- |
| Overview | `/summary`, `/costs`, `/clusters`, `/budgets`, `/alerts`, `/labels`, `/delivery/workloads` | Current spend, breakdown, bubble map, budgets and active cluster context |
| History | `/costs` | Spend, carbon, CPU or memory trend; stacked series, composition donut, legend toggles and top movers |
| Impact | `/eco` | Energy, CO2e, water and tree-year estimates by the selected grouping |
| Waste | `/efficiency` | Requests vs usage, CPU/RAM/total efficiency, idle/unallocated/shared/external cost and unmounted PVC waste |
| Savings | `/savings`, `/recommendations/krr` | Rightsizing and abandoned-workload recommendations, idle cost, unmounted PVC savings, commitment status and an on-demand KRR cross-check |
| Budgets | `/budgets`, `/alerts` | Create budgets, inspect thresholds and review recent alerts |
| Assets | `/assets/nodes`, `/assets/pvs` | Node cost/efficiency and PV cost, claim, capacity, observed usage, node and labels |
| Settings | `/settings/*`, `/history/actions`, `/admin/*` | Label rules, exclusions, savings assumptions/commitments, schedules, action history and ArgoCD settings |

The UI uses the same query parameters for drill-downs. A namespace row can
drill to workloads, then pods. Group-by is searchable and supports discovered
pod labels. Filters are server-searched, so high-cardinality values stay
usable. Tables support sorting and pagination. Auto-refresh runs every 30
seconds and can be paused.

## 5. Workload actions

Actions are optional. If no delivery provider is enabled, the UI can still
show costs, waste and savings, but no change can be applied. The preview returns
`available: false` with a reason.

### Delivery providers

kubeco resolves workloads through providers in this order:

1. **ArgoCD** when configured.
2. **Direct Kubernetes** when `direct.enabled=true`.

A workload found through ArgoCD is patched through ArgoCD's API. A workload
found directly is patched through the Kubernetes API.

| Capability | ArgoCD | Direct |
| --- | --- | --- |
| Workload discovery | Applications and managed resources | Deployments, StatefulSets, DaemonSets and standalone Pods |
| Scale | Deployment, StatefulSet, Rollout | Deployment, StatefulSet |
| Rightsize managed workloads | Template patch through ArgoCD | Template patch through Kubernetes API |
| Rightsize standalone Pod | Not applicable | In place only when `direct.in_place_resize=true` |
| Git metadata | Application, repository, path, revision, sync/health | None |
| Auto-sync/self-heal warning | Yes | No |

The preview endpoint (`GET /api/v1/actions/preview`) returns the provider,
resource identity, current replicas, container requests and limits, pod status,
ArgoCD links/status when available, a warning, and any matching schedule.

### Scale

`POST /api/v1/actions/scale` accepts a cluster, namespace, workload, optional
kind and replicas from 0 to 1000. It resolves the workload, verifies that the
kind is scalable, and applies a merge patch to `spec.replicas`. The action is
recorded in `action_audit` on success or error.

### Rightsize

`POST /api/v1/actions/rightsize` accepts total target CPU cores and RAM bytes.
kubeco:

1. Reads current container requests from the live workload.
2. Distributes the target proportionally across containers by their current
   requests.
3. Rejects the request if a resulting value exceeds the container's limit.
4. Tries an in-place resize when the provider supports it. Only the Direct
   provider can do this, and only for standalone Pods when
   `direct.in_place_resize=true`.
5. Otherwise patches the workload template's container requests. Managed
   workloads roll out new pods as a result.

The response distinguishes an in-place resize from a template update and
reports resized/skipped pods where applicable.

### Operating schedules

A schedule defines a workload, operating days, daily start/end, timezone,
inside-hours replica count and whether to scale to zero outside hours.

- Schedules are stored in `app_settings` through `/api/v1/settings/schedules`.
- The scheduler runs only in `all` mode when a delivery provider is enabled.
- It reconciles every minute through the same delivery provider.
- Inside the window, it keeps the configured replica count.
- Outside the window, it scales to zero when `scaleToZero=true`; otherwise it
  keeps the configured replica count.
- Disabled schedules are ignored.
- Scheduler changes are audited with actor `scheduler`.
- The action preview shows whether a schedule is active now and the next
  transition.

Because this is a live patch, ArgoCD automated sync or self-heal can revert it
until the manifest is updated in Git.

### Action history and actor attribution

Every scale/rightsize and scheduler action is written to `action_audit` with
before/after values, status, provider, message and timestamp. The UI can show
per-workload history. The API exposes:

- `GET /api/v1/history/actions`
- `GET /api/v1/audit/actions`

Both accept `cluster`, `namespace`, `kind`, `workload` and `limit`. The actor is
taken from `X-Kubeco-Actor`, `X-Forwarded-User` or `X-Remote-User`; otherwise it
is `ui`. Put a trusted authenticating proxy in front of kubeco if actor
identity matters.

## 6. Budgets and alerts

Budgets are definitions, not cost data. A budget has:

- scope `global`, `cluster`, `namespace`, `workload` or `label`
  (`label` uses `key=value`);
- amount, currency and period (`daily`, `monthly` or `rolling30d`);
- a warning ratio (`0.8` = 80%) used by the UI and the alert engine.

The alert engine evaluates budgets on `alerts.eval_interval`. Spend comes from
`cost_rollups`, or `label_rollups` for label scopes. A budget fires:

- `warning` when spend reaches its `warnRatio`;
- `critical` when spend reaches 100% of the amount.

A per-budget cooldown prevents repeated alerts for the same budget. Fired alerts
are stored in `alerts` and shown in the UI. Budget spend does not apply
query-time exclusions.

The UI shows the threshold as `Warn at (%)`. For `daily` and `monthly` budgets
it also shows an **At this pace** projection: `spent / elapsed fraction of the
current period`, compared with the budget amount. The marker on the progress
bar is that projected end-of-period position. `rolling30d` budgets show spend
to date without a forward projection.

## 7. Practical test paths

### Demo, no Kubernetes

```bash
docker compose up --build
# http://localhost:8080
```

This starts ClickHouse, the synthetic `mock-opencost` server and kubeco. Data
appears after the first collector interval (about 30 seconds in the demo
composition).

### Simulated AWS cluster with KWOK

The KWOK overlay is a Kubernetes-shaped alternative to the Docker demo:

```bash
KUBE_CONTEXT=default ./deploy/k8s/sim/install.sh
kubectl --context default -n kubeco-sim port-forward svc/kubeco 18143:80
# http://localhost:18143
```

The flow is:

```text
KWOK nodes + Deployments + usage annotations
        │
        ▼
mock-opencost  /allocation  /assets  /metrics  /api/v1/query*
        │
        ▼
kubeco collector → ClickHouse → kubeco API/UI
```

- The stack lives in `kubeco-sim`, uses NodePort `30086`, and does not alter the
  normal `kubeco` deployment.
- Fake nodes are tainted `kwok.x-k8s.io/node=fake:NoSchedule` and labelled with
  synthetic AWS region, zone, instance type and node-group metadata.
- `mock-opencost` supplies deterministic OpenCost allocations, node/PV assets,
  workload/PV Prometheus metrics and KRR owner data. It is not a complete
  Prometheus replacement.
- The Direct provider is enabled for `aws-sim`, so Act/rightsize previews and
  KRR work against the fake Deployments.
- `kubectl top` may remain empty on clusters such as k3s because the real
  metrics-server does not know the KWOK nodes. kubeco reads the fake Prometheus
  API instead, so its screens are unaffected.

Use `./deploy/k8s/sim/verify.sh` after the first scrape and
`KUBE_CONTEXT=default ./deploy/k8s/sim/uninstall.sh` to remove the simulation.
See [`deploy/k8s/sim/README.md`](../deploy/k8s/sim/README.md) for details.

### Real mode, one cluster

1. Install OpenCost and point it at your Prometheus/Mimir.
2. Make the OpenCost API reachable from kubeco.
3. Configure one cluster in `config.yaml`:

```yaml
collector:
  interval: 30s
  window: 5m
  lookback: 2
  aggregate: pod
  store_raw: true
  clusters:
    - name: prod
      cluster_id: prod
      opencost_url: http://opencost.opencost.svc.cluster.local:9003
```

4. Run `kubeco all -config config.yaml`.
5. Verify `/healthz`, `/readyz`, `/api/v1/clusters` and the UI.

The full Kubernetes procedure is in
[`deploy/k8s/real/README.md`](../deploy/k8s/real/README.md).

### Scoped Mimir, multiple tenants or clusters

Run one OpenCost per tenant/cluster, then add one kubeco cluster entry per
scoped endpoint. Do not point one OpenCost at a shared Mimir tenant and expect
kubeco's `filter` to reduce the Prometheus query scope. The Docker and
Kubernetes examples above show the exact environment variables and kubeconfig
requirements.

### Quick checks when data is missing

- `collector.window` must be large enough for a completed OpenCost window.
- OpenCost `/allocation?window=...` must return data for the same cluster ID.
- A scoped OpenCost must have the right tenant header and a cluster label that
  exists in Mimir.
- If all costs are zero, check OpenCost pricing.
- If pod drill-down is empty, check `store_raw` and raw retention.
- If actions are unavailable, configure ArgoCD or the Direct provider and
  group the table by both cluster and workload.
- If unmounted PVC waste is empty, verify OpenCost's `/metrics` exposes
  `pod_pvc_allocation` with `pod="unmounted-pvs"` and PV pricing metrics.
- If persistent volume usage is unavailable, verify Prometheus exposes
  `kubelet_volume_stats_used_bytes` and `kubelet_volume_stats_capacity_bytes`
  with `namespace` and `persistentvolumeclaim` labels. Some kind/local-path
  clusters do not publish these metrics.
- If ArgoCD actions are reverted, inspect auto-sync/self-heal; update Git for a
  durable change.

## 8. Current limits

- kubeco has no built-in authentication or RBAC. Put it behind an
  authenticating proxy before exposing it outside a trusted network.
- Actions patch live resources. Opening a Git pull request from the UI is not
  automated; ArgoCD auto-sync/self-heal can revert live-only changes.
- OpenCost `filter` is post-compute in the supported version line. Namespace-
  level source filtering is not native and requires a custom collector or
  patch.
- OpenCost `/assets` and `/metrics` do not accept the allocation filter. PV
  metadata is joined by PV name, and `namespaces` is the only collector-side
  filter applied to unmounted PVC rows.
- Only unattached PVCs are counted as storage waste. Mounted-volume usage is
  shown separately in Assets/Persistent volumes when kubelet volume stats are
  available; it is not added to the storage waste total.
- KRR is an optional Prometheus cross-check. It needs cAdvisor and
  kube-state-metrics data per cluster and does not change OpenCost cost rows.
  Its target is a usage recommendation, not a billing calculation. OOM bumps
  use the last termination reason, not full termination history, so a pod that
  was OOMKilled and later restarted cleanly can be missed.
- Eco factors are fixed constants, not per-region/provider configuration.
- There is no cloud billing reconciliation, CSV export, scheduled report,
  multi-tenant API key or query cache yet; these are roadmap items.
- VPA is not integrated. kubeco's rightsizing is an action based on stored
  requests/usage, not a VPA object.

## 9. Code map

| Area | Main files |
| --- | --- |
| Entrypoint and roles | `cmd/kubeco/main.go` |
| OpenCost client | `internal/opencost/client.go`, `assets.go`, `metrics.go` |
| Collector and rollups | `internal/collector/collector.go` |
| ClickHouse schema and queries | `internal/storage/clickhouse/` |
| API routes and handlers | `internal/api/server.go`, `handlers.go`, `insights.go` |
| Actions and audit | `internal/api/actions.go`, `audit.go` |
| Delivery providers | `internal/delivery/` |
| Workload scheduler | `internal/scheduler/scheduler.go` |
| Budget alerts | `internal/alerts/engine.go` |
| Embedded UI | `internal/api/ui/` |
| KWOK simulation | `deploy/k8s/sim/` |
| Synthetic OpenCost/Prometheus | `cmd/mock-opencost/main.go` |
