# Real mode on k3s

This overlay runs kubeco against a real OpenCost instance instead of the
synthetic `mock-opencost` used by the demo manifest.

```
Prometheus ──▶ OpenCost ──▶ kubeco collector ──▶ ClickHouse ──▶ kubeco API/UI
```

The overlay reuses `deploy/k8s/base` and:

- removes the `mock-opencost` Deployment and Service;
- points the collector at `http://opencost.opencost.svc.cluster.local:9003`;
- sets `cluster_id: k3s`.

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

helm upgrade --install opencost opencost/opencost \
  --namespace opencost --create-namespace \
  -f deploy/k8s/real/opencost-values.yaml
```

`deploy/k8s/real/opencost-values.yaml` contains three important settings:

- **Prometheus endpoint** — the chart's `prometheus-server` Service exposes port
  **80**, not 9090. Pointing OpenCost at `:9090` makes its startup probe fail
  with `connection refused`.
- **Custom pricing** — `customPricing.enabled: true` writes a local pricing
  ConfigMap. Without it, OpenCost may fail to download `default.json` (for
  example in an air-gapped or restricted container) and fall back to zero
  prices. The values use the OpenCost on-prem defaults.
- **Cluster ID** — `exporter.defaultClusterId: k3s`. This value is copied into
  every allocation and must match the collector's `cluster_id`.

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
    - name: prod-us
      cluster_id: prod-us
      opencost_url: http://opencost-prod-us.opencost-prod-us.svc.cluster.local:9003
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

### Custom pricing

Edit the `costModel` block in `opencost-values.yaml` to match your hardware or
internal chargeback rates, then upgrade OpenCost:

```bash
helm upgrade --install opencost opencost/opencost \
  --namespace opencost \
  -f deploy/k8s/real/opencost-values.yaml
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
OpenCost logs. Enable `customPricing` in `opencost-values.yaml` and re-run the
Helm upgrade. Also check that the OpenCost pod is not failing to write
`/var/configs`; custom pricing avoids the download and write path.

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
