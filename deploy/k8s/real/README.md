# Real mode on Kubernetes

This overlay runs kubeco against a real OpenCost instance instead of the
synthetic `mock-opencost` used by the demo manifest. The examples default to
the `k3s` cluster ID; change it when targeting AWS, GCP or another cluster.

```
Prometheus ──▶ OpenCost ──▶ kubeco collector ──▶ ClickHouse ──▶ kubeco API/UI
```

The overlay reuses `deploy/k8s/base` and:

- removes the `mock-opencost` Deployment and Service;
- points the collector at `http://opencost.opencost.svc.cluster.local:9003`;
- sets `cluster_id: k3s` (change it for AWS/GCP or another cluster).

## Prerequisites

- A reachable Kubernetes cluster (k3s, k3d, kind, ...).
- `kubectl` and Helm 3.
- The kubeco image available to the cluster (see below).
- Enough resources for Prometheus, OpenCost, ClickHouse and kubeco. On a small
  lab node, expect roughly 500 MiB–1 GiB of memory for the observability stack.

## 1. Install Prometheus

OpenCost reads Kubernetes metrics from Prometheus. The Prometheus chart installs
`kube-state-metrics` and `node-exporter` by default, which OpenCost needs.

```bash
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts
helm repo update

helm upgrade --install prometheus prometheus-community/prometheus \
  --namespace prometheus-system --create-namespace \
  --set prometheus-pushgateway.enabled=false \
  --set alertmanager.enabled=false \
  -f https://raw.githubusercontent.com/opencost/opencost/develop/kubernetes/prometheus/extraScrapeConfigs.yaml
```

If you already run Prometheus, skip this step and adapt the OpenCost values.

## 2. Install OpenCost

```bash
helm repo add opencost https://opencost.github.io/opencost-helm-chart
helm repo update
```

Choose a pricing provider overlay and add it to the command:

| Overlay | Pricing source |
| --- | --- |
| `opencost-values.aws.yaml` | AWS public on-demand price list |
| `opencost-values.gcp.yaml` | GCP Cloud Billing catalog (API key or Workload Identity) |
| `opencost-values.custom.yaml` | Custom cost model committed in the file |

For example, AWS:

```bash
helm upgrade --install opencost opencost/opencost \
  --namespace opencost --create-namespace \
  -f deploy/k8s/real/opencost-values.yaml \
  -f deploy/k8s/real/opencost-values.aws.yaml
```

For GCP, provide the catalog API key or rely on GKE Workload Identity:

```bash
helm upgrade --install opencost opencost/opencost \
  --namespace opencost --create-namespace \
  -f deploy/k8s/real/opencost-values.yaml \
  -f deploy/k8s/real/opencost-values.gcp.yaml \
  --set opencost.exporter.cloudProviderApiKey="$GCP_PRICING_API_KEY"
```

The base `deploy/k8s/real/opencost-values.yaml` contains the common settings:

- **Prometheus endpoint** — the chart's `prometheus-server` Service exposes port
  **80**, not 9090. Pointing OpenCost at `:9090` makes its startup probe fail
  with `connection refused`.
- **Cluster ID** — `exporter.defaultClusterId: k3s`. This value is copied into
  every allocation and must match the collector's `cluster_id`.
- **Pricing provider** — supplied by exactly one overlay above. Keep exactly
  one pricing mode: do not enable `customPricing` with the AWS or GCP overlay.

Wait for both containers (OpenCost API and UI) to be ready:

```bash
kubectl -n opencost rollout status deploy/opencost --timeout=300s
kubectl -n opencost get pods
```

## 3. Verify OpenCost

```bash
kubectl -n opencost port-forward svc/opencost 9003:9003
curl 'http://localhost:9003/allocation/compute?window=60m' | head -c 500
```

A healthy response is HTTP 200 with a JSON `data` array. If the array is empty,
wait for one or two completed windows (about 5–10 minutes) for Prometheus and
OpenCost to collect metrics.

Confirm that costs are non-zero:

```bash
curl -s 'http://localhost:9003/allocation/compute?window=60m' \
  | jq -r '.data[0] | to_entries[] | [.value.properties.namespace, .value.totalCost] | @tsv' \
  | sort -k2 -nr | head
```

If all costs are zero, see [Troubleshooting](#troubleshooting).

## 4. Provide the kubeco image

### Published image

The `Publish images` workflow publishes `ghcr.io/slimaineb/kubeco`. To deploy a
released version, set `newTag` in `deploy/k8s/release/kustomization.yaml` and
use that overlay in step 5 instead of `deploy/k8s/real`:

```bash
# edit newTag: v0.1.0 in deploy/k8s/release/kustomization.yaml
kubectl apply -k deploy/k8s/release
kubectl -n kubeco rollout status deploy/kubeco --timeout=300s
```

If the GHCR package is private, add an `imagePullSecret` to the `kubeco`
ServiceAccount before applying.

### Local build

Build locally:

```bash
docker build --target kubeco -t kubeco-kubeco:local .
```

Import it into the cluster:

```bash
# k3s
docker save kubeco-kubeco:local | sudo k3s ctr images import -

# k3d
k3d image import -c <cluster> kubeco-kubeco:local

# kind
kind load docker-image --name <cluster> kubeco-kubeco:local

# or push to a registry and update image: in deploy/k8s/base/kubeco.yaml
```

## 5. Switch from the demo to real mode

`kubectl apply` does not delete resources that are absent from the new
manifest. If the demo stack is already running, remove the mock explicitly.

The demo and real modes use the same ClickHouse database. Reset it when
switching so demo allocations do not mix with real allocations:

```bash
# Stop writers
kubectl -n kubeco scale deploy/kubeco --replicas=0
kubectl -n kubeco scale deploy/clickhouse --replicas=0
kubectl -n kubeco wait --for=delete pod -l app=kubeco --timeout=120s || true
kubectl -n kubeco wait --for=delete pod -l app=clickhouse --timeout=120s || true

# Drop demo data (skip this on a fresh install)
kubectl -n kubeco delete pvc clickhouse-data --ignore-not-found

# Deploy real mode (recreates ClickHouse + its PVC)
kubectl apply -k deploy/k8s/real
kubectl -n kubeco delete deploy/mock-opencost svc/mock-opencost --ignore-not-found

kubectl -n kubeco rollout status deploy/clickhouse --timeout=300s
kubectl -n kubeco rollout status deploy/kubeco --timeout=300s
kubectl -n kubeco get pods,svc,pvc
```

On a fresh cluster, `kubectl apply -k deploy/k8s/real` is enough; the delete
commands are harmless. To deploy the published image, replace
`deploy/k8s/real` with `deploy/k8s/release` in the apply command.

## 6. Verify kubeco

```bash
kubectl -n kubeco port-forward svc/kubeco 8080:80
# open http://localhost:8080
```

Or use the NodePort exposed by the base manifest:

```bash
NODE_IP=$(kubectl get node -o jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}')
echo "http://$NODE_IP:30085"
```

Check the API:

```bash
curl 'http://localhost:8080/api/v1/clusters'
curl 'http://localhost:8080/api/v1/summary?window=24h'
```

The collector only ingests **completed, interval-aligned windows**. It wakes
every `interval` (30s in the real overlay) but only calls OpenCost when a new
completed window exists, so the effective OpenCost cadence is one request per
**5-minute window**. Costs appear within ~5 minutes instead of waiting for the
top of the hour. This also matches OpenCost's behavior: its allocation API only
computes recent windows (roughly the last 10 minutes of data). A pod that is
down longer than that cannot backfill the missing windows from OpenCost, even
with a larger lookback. ClickHouse is the long-term store; OpenCost is the
near-real-time source.

Watch the collector:

```bash
kubectl -n kubeco logs deploy/kubeco -f | grep 'ingested window'
```

A healthy line shows non-zero `samples` and `rollups`.

## Configuration

### Change the OpenCost URL or cluster name

Edit `deploy/k8s/real/kustomization.yaml`, then re-apply:

```bash
kubectl apply -k deploy/k8s/real
```

The `cluster_id` in the ConfigMap must match OpenCost's
`exporter.defaultClusterId` (or the `cluster` property returned by OpenCost).
Otherwise allocations still ingest, but the cluster filter in the UI will not
match the configured name.

### Multiple clusters

Add one entry per OpenCost endpoint under `collector.clusters` in the
ConfigMap. Each entry needs a unique `name`/`cluster_id` and its own
`opencost_url`. The collector scrapes clusters concurrently. For true
Prometheus/Mimir isolation, see [Scope filtering](#scope-filtering).

### Scope filtering

There are two different scopes:

- **kubeco ingestion scope** — `filter` or `namespaces` on a cluster entry.
  OpenCost applies the allocation filter after computing the cluster, so this
  reduces what kubeco stores, not what OpenCost asks Prometheus/Mimir.
- **Mimir/Prometheus query scope** — configure OpenCost itself and point each
  kubeco cluster entry at its own scoped OpenCost endpoint.

For a shared multi-tenant Mimir, run one OpenCost release per tenant/cluster:

```bash
helm upgrade --install opencost-prod-eu opencost/opencost \
  --namespace opencost-prod-eu --create-namespace \
  -f deploy/k8s/real/opencost-values.yaml \
  -f deploy/k8s/real/opencost-values.aws.yaml \
  -f deploy/k8s/multi-tenant/opencost-values.example.yaml
```

Then point kubeco at that release:

```yaml
collector:
  aggregate: namespace   # or workload; pod is expensive at large scale
  store_raw: false
  clusters:
    - name: prod-eu
      cluster_id: prod-eu
      opencost_url: http://opencost-prod-eu.opencost-prod-eu.svc.cluster.local:9003
      prometheus_url: http://mimir-query-frontend.mimir.svc.cluster.local:8080/prometheus
      prometheus_tenant: tenant-a
      prometheus_cluster_label: cluster_id
    - name: prod-us
      cluster_id: prod-us
      opencost_url: http://opencost-prod-us.opencost-prod-us.svc.cluster.local:9003
      prometheus_url: http://mimir-query-frontend.mimir.svc.cluster.local:8080/prometheus
      prometheus_tenant: tenant-a
      prometheus_cluster_label: cluster_id
```

The scoped OpenCost release must have:

- `PROMETHEUS_HEADER_X_SCOPE_ORGID=<mimir-tenant>`
- `CURRENT_CLUSTER_ID_FILTER_ENABLED=true`
- `PROM_CLUSTER_ID_LABEL=cluster_id` (or the label that carries the cluster ID)
- `CLUSTER_ID=<cluster>` via `exporter.defaultClusterId`

`CURRENT_CLUSTER_ID_FILTER_ENABLED` injects `cluster_id="<CLUSTER_ID>"` into the
PromQL cost/allocation queries. It only works if the metrics in Mimir actually
carry that label; otherwise OpenCost returns empty allocations. Adjust
`PROM_CLUSTER_ID_LABEL` if your label is not `cluster_id`.

`filter` and `namespaces` remain useful as an ingestion guard, but they are not
a substitute for OpenCost-side scoping. Namespace-level source filtering is not
supported natively by OpenCost 1.121.5; it requires a custom collector or a
patch. The assets and metrics endpoints do not accept the allocation filter in
all OpenCost versions; `namespaces` narrows PV waste after collection.

For a central Docker Compose deployment instead of one Helm release per cluster,
see `deploy/docker/opencost-multi-tenant/README.md`.

### Existing Prometheus

If Prometheus runs elsewhere, update `opencost.prometheus.internal` in
`opencost-values.yaml` (namespace, service name and port), or use
`opencost.prometheus.external` with a full URL. Re-run the Helm upgrade.

If that Prometheus is managed by kube-prometheus-stack, also apply the included
ServiceMonitor so Prometheus scrapes OpenCost's `/metrics`. Without
`kube_pod_labels`, discovered label keys and label rollups stay empty:

```bash
kubectl apply -f deploy/k8s/real/opencost-servicemonitor.yaml
```

### Mimir / missing metric aliases

If the managed Prometheus or Mimir tenant omits metrics OpenCost needs, run the
optional stateless gateway and point OpenCost at it. It rewrites metric names in
PromQL, injects the tenant header and Basic Auth, then forwards to the real
upstream:

```bash
kubectl apply -f deploy/k8s/prometheus-proxy.yaml
# edit the ConfigMap routes first: upstream_url, X-Scope-OrgID, aliases
```

Then set the OpenCost Prometheus endpoint to
`http://prometheus-proxy.kubeco.svc.cluster.local:80/prometheus` (adjust the
route `path_prefix`) and re-run the Helm upgrade. The gateway has no state and
can be scaled independently; its HPA needs `metrics-server`. See the main
[`README.md`](../../../README.md#prometheusmimir-gateway) for the config schema
and alias semantics.

### Pricing provider

OpenCost is the source of truth for prices; kubeco stores and displays the costs
it returns. Provider selection therefore belongs to the OpenCost deployment:

- **AWS** — `CLOUD_PROVIDER=aws`, `customPricing.enabled=false`. OpenCost maps
  each node to its EC2 instance type and region, then downloads the public AWS
  on-demand price list. No AWS credentials are needed for on-demand prices.
  Spot pricing additionally needs node spot labels plus EC2 credentials or a
  spot data feed. This is an estimate, not the CUR invoice.
- **GCP** — `CLOUD_PROVIDER=gcp`, `customPricing.enabled=false`. OpenCost uses
  the Cloud Billing catalog API. Set `exporter.cloudProviderApiKey` or configure
  Workload Identity on GKE.
- **Custom** — `CLOUD_PROVIDER=custom`, `customPricing.enabled=true`. All prices
  come from the `costModel` block, which is useful for on-prem, air-gapped
  clusters or internal chargeback rates.

Do not combine AWS/GCP public pricing with an enabled custom cost model. Each
overlay selects exactly one pricing mode.

### Savings and discounts

Savings Plans, Reserved Instances, CUDs and negotiated discounts are applied by
kubeco after OpenCost returns public prices. Open **Config → Savings plans** and
add a plan with the matching provider (`aws`, `gcp`, `azure` or `custom`), a
scope and a discount percentage. A global plan is enough for a single cluster:

```bash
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
      "name": "AWS savings plan",
      "provider": "aws",
      "scopeType": "global",
      "discountPercent": 30,
      "enabled": true
    }]
  }'
```

The first active matching plan wins. The discount applies to new scrapes and
the recent lookback window, not to historical rows.

### KRR cross-check

The Savings view can also run an on-demand KRR/Robusta cross-check. It reads
Prometheus directly; it does not change OpenCost pricing or stored costs. The
real overlay already points the `k3s` cluster at the in-cluster Prometheus:

```yaml
prometheus_url: http://prometheus-server.prometheus-system.svc.cluster.local:80
# prometheus_token: ""
# prometheus_tenant: ""          # sent as X-Scope-OrgID
# prometheus_cluster_label: cluster
```

For another Prometheus, add these fields to the matching
`collector.clusters[]` entry in `config.yaml` or the `kubeco-config` ConfigMap.
The endpoint must scrape cAdvisor metrics (`container_cpu_usage_seconds_total`,
`container_memory_working_set_bytes`) and kube-state-metrics
(`kube_pod_owner`, `kube_replicaset_owner`,
`kube_pod_container_resource_requests`,
`kube_pod_container_status_last_terminated_reason`). The last two power
VPA-style OOM bumps: a container whose last termination reason was `OOMKilled`
gets `max(request or peak + 100Mi, usage × 1.2)` for RAM. Without
`kube_pod_owner`, KRR cannot map pods to workloads. For Mimir, set
`prometheus_tenant` or an explicit `X-Scope-OrgID` header.

```bash
curl 'localhost:8080/api/v1/recommendations/krr?window=7d&cpu_percentile=95&memory_buffer=15&points_required=100'
```

The response includes warnings when a cluster has no `prometheus_url`, when
Prometheus returns no owner data, when a KRR workload has no matching OpenCost
cost row, or when OOMKilled containers raised RAM targets. The UI shows CPU/RAM
comparison bars, OOM badges and the OpenCost vs KRR table; OpenCost
recommendations remain in the main Savings table.

### Custom pricing

Edit the `costModel` block in `opencost-values.custom.yaml` to match your
hardware or internal chargeback rates, then upgrade OpenCost with the custom
overlay:

```bash
helm upgrade --install opencost opencost/opencost \
  --namespace opencost \
  -f deploy/k8s/real/opencost-values.yaml \
  -f deploy/k8s/real/opencost-values.custom.yaml
```

OpenCost pricing units are `$/core-hour` for CPU, `$/GiB-hour` for RAM,
`$/GiB-hour` for storage and `$/GB` for network egress. The committed values use
the OpenCost on-prem defaults based on GCP `us-central1`.

## Troubleshooting

### OpenCost is not ready / startup probe fails

Check the pod events and logs:

```bash
kubectl -n opencost describe pod -l app.kubernetes.io/name=opencost
kubectl -n opencost logs deploy/opencost -c opencost --tail=100
```

The most common cause is the Prometheus Service port. The chart Service is
`prometheus-server:80`; using `:9090` in the OpenCost values makes OpenCost
unable to reach Prometheus. Verify:

```bash
kubectl -n prometheus-system get svc prometheus-server
kubectl -n prometheus-system exec deploy/prometheus-server -c prometheus-server -- \
  wget -qO- http://localhost:9090/-/ready
```

### All costs are zero

Look for `No pricing found for key=default, setting values to 0` in the
OpenCost logs. Check that the selected provider overlay is applied and that the
node labels contain the expected instance type and region. For AWS/GCP, confirm
OpenCost can reach the public pricing endpoint. For custom pricing, confirm
`customPricing.enabled: true` and that the cost model is non-zero. Also check
that the OpenCost pod can write its config path; public pricing still needs to
cache the downloaded price list.

### kubeco shows no data

1. Confirm OpenCost returns non-zero allocations (step 3).
2. Wait for a completed 5-minute window (first data appears within ~5 minutes).
3. Check the collector logs for `ingested window` and `samples=0`.
4. Verify the cluster ID and URL in the `kubeco-config` ConfigMap.
5. Confirm the collector can resolve the OpenCost Service:

```bash
kubectl -n kubeco exec deploy/kubeco -- wget -qO- \
  http://opencost.opencost.svc.cluster.local:9003/allocation/compute?window=60m | head -c 200
```

### KRR cross-check is empty

1. Confirm `prometheus_url` is set for the selected cluster in `kubeco-config`.
2. Confirm Prometheus scrapes cAdvisor and kube-state-metrics:

```bash
kubectl -n kubeco exec deploy/kubeco -- wget -qO- \
  'http://prometheus-server.prometheus-system.svc.cluster.local:80/api/v1/query?query=kube_pod_owner' | head -c 300
```

3. If the response warns about `kube_pod_owner`, install or fix kube-state-metrics
   scraping. If it warns about too few points, select a longer history or lower
   `points_required`.
4. For Mimir, check the `X-Scope-OrgID` tenant and the optional
   `prometheus_cluster_label`.

### Mock still appears in the UI

`kubectl apply` does not prune removed resources. Delete it explicitly:

```bash
kubectl -n kubeco delete deploy/mock-opencost svc/mock-opencost --ignore-not-found
```

### ImagePullBackOff

The base manifest uses `imagePullPolicy: IfNotPresent` and the local image tag
`kubeco-kubeco:local`. Import the image into the cluster (step 4) or change the
image to a registry reference in `deploy/k8s/base/kubeco.yaml`.

### Reset ClickHouse

```bash
kubectl -n kubeco scale deploy/kubeco --replicas=0
kubectl -n kubeco scale deploy/clickhouse --replicas=0
kubectl -n kubeco delete pvc clickhouse-data
kubectl apply -k deploy/k8s/real
kubectl -n kubeco rollout status deploy/clickhouse --timeout=300s
kubectl -n kubeco rollout status deploy/kubeco --timeout=300s
```

## Uninstall

```bash
kubectl delete -k deploy/k8s/real
helm uninstall opencost -n opencost
helm uninstall prometheus -n prometheus-system
```

The ClickHouse PVC is deleted by `kubectl delete -k` only if it was created by
the same kustomization. If it remains, delete it manually:

```bash
kubectl -n kubeco delete pvc clickhouse-data --ignore-not-found
```

## Security notes

The demo manifest ships static ClickHouse credentials and no TLS. Before
exposing kubeco or ClickHouse outside a trusted network:

- change the `clickhouse-auth` Secret (both `password` and `dsn`);
- terminate TLS in front of the kubeco Service;
- restrict the NodePort / use an Ingress with authentication;
- keep Prometheus and OpenCost on private Services.
