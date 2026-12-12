# Full AWS simulation with KWOK

This overlay creates a self-contained demo environment that looks like an AWS
EKS cluster without running real workloads:

```
KWOK fake AWS nodes + Deployments
        │
        │ usage annotations
        ▼
mock-opencost ── OpenCost allocations + assets + fake Prometheus API
        │
kubeco collector ── ClickHouse ── kubeco UI
```

Everything runs in the `kubeco-sim` namespace. Fake nodes are tainted with
`kwok.x-k8s.io/node=fake:NoSchedule`, so real workloads are not scheduled on
them. All AWS references are synthetic: no AWS account, API key or bill is used.

The overlay is intentionally separate from the normal local demo in
`deploy/k8s/kubeco.yaml`:

| Item | Normal local demo | KWOK simulation |
| --- | --- | --- |
| Namespace | `kubeco` | `kubeco-sim` |
| NodePort | `30085` | `30086` |
| Cluster ID | `mock-prod` | `aws-sim` |
| Compute | mock OpenCost only | 8 KWOK nodes + 80 fake Deployments |
| Metrics | mock OpenCost | mock OpenCost + fake Prometheus API |
| Actions | Direct in `mock` mode | Direct against fake Deployments |

Installing the simulation does not patch or restart the normal `kubeco`
deployment. Both can run side by side.

## What is simulated

- 8 nodes named `node-00` … `node-07` with AWS labels:
  region `us-east-1`, three availability zones, EC2 instance types, node groups,
  and `type=kwok`.
- 80 Deployments across 8 realistic namespaces and 10 workload names.
- KWOK resource-usage annotations on the fake pods. `kubectl top` depends on the
  cluster metrics API; on clusters that already run a real metrics-server (such
  as k3s) it will not report fake nodes. kubeco does not depend on it: the fake
  Prometheus API supplies the metrics used by every screen.
- Deterministic fake Prometheus metrics for:
  - workload CPU/RAM usage, requests, owners and OOM events (KRR);
  - mounted PVC used/capacity/available bytes (Assets → Persistent volumes).
- OpenCost allocation history, node assets, mounted and unmounted PVC assets,
  and priced unmounted-PVC waste.
- 30 hourly windows are backfilled on the first collector scrape, so History,
  Overview and Savings have meaningful data immediately.

## How the pieces connect

`mock-opencost` is the only data source for kubeco in this overlay. It exposes:

| Endpoint | Used for |
| --- | --- |
| `/allocation` | Spend, workloads, namespaces, savings and rightsizing |
| `/assets` | Node assets, node efficiency, PV assets and unmounted-PVC waste |
| `/metrics` | Fallback asset/PV pricing inputs |
| `/api/v1/query`, `/api/v1/query_range` | KRR CPU/RAM series and mounted PV usage |

The fake Prometheus responses cover only the PromQL shapes used by kubeco:
container CPU rate, working set, requests, pod/ReplicaSet owners, OOM events and
kubelet volume stats. They are deterministic rather than a full metrics store.

The collector uses `cluster_id: aws-sim`, `aggregate: pod`, `lookback: 30` and a
one-hour window. That gives pod-level cost rows, so the UI can drill from
namespace to workload to pod. The Direct provider is enabled for the same
`aws-sim` cluster; its API resolves the fake Deployments and powers the Act
preview.

For KRR, action targets follow the same resolution path as the UI: a Savings row
can be stored at pod level while the Direct provider resolves it to a
Deployment. The KRR cross-check first tries the resolved target, then falls back
to the underlying pod and labels the result `KRR matched the underlying pod …`.
This is expected in environments where OpenCost/KRR data is pod-scoped.

## Prerequisites

- A cluster where you can install CRDs and cluster-wide RBAC (the local k3s
  cluster works).
- `kubectl`, `python3` and network access to GitHub releases.
- The local images `kubeco-kubeco:local` and `kubeco-mock-opencost:local`
  available to the cluster.

Build and import the images:

```bash
docker build --target kubeco -t kubeco-kubeco:local .
docker build --target mock -t kubeco-mock-opencost:local .

# k3s
docker save kubeco-kubeco:local | sudo k3s ctr images import -
docker save kubeco-mock-opencost:local | sudo k3s ctr images import -

# kind
kind load docker-image kubeco-kubeco:local kubeco-mock-opencost:local
```

## Install

```bash
KUBE_CONTEXT=default ./deploy/k8s/sim/install.sh
kubectl --context default -n kubeco-sim port-forward svc/kubeco 18143:80
# open http://localhost:18143
```

The base install uses NodePort `30086` as well:

```bash
NODE_IP=$(kubectl --context default get node -o jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}')
echo "http://${NODE_IP}:30086"
```

Check the fake cluster:

```bash
kubectl --context default get nodes -l type=kwok -L node.kubernetes.io/instance-type,topology.kubernetes.io/zone
kubectl --context default get pods -A -l simulation=aws -o wide
```

## Verify all screens and metrics

After the collector has completed its first scrape (about 30 seconds):

```bash
./deploy/k8s/sim/verify.sh
```

The script checks the API payloads used by Overview, Waste, History, Impact,
Assets/Nodes, Assets/Persistent volumes, Savings and KRR. It also requires
non-zero PV usage and KRR recommendations so a partially populated simulation
does not pass silently. Set `KUBECO_URL` if you use a different port-forward:

```bash
KUBECO_URL=http://127.0.0.1:8080 ./deploy/k8s/sim/verify.sh
```

Expected signs that the environment is healthy:

- `/healthz` returns `{"status":"ok", ...}`.
- Overview shows non-zero spend for `aws-sim`.
- Assets → Nodes lists `node-00` … `node-07`.
- Assets → Persistent volumes shows non-zero used bytes.
- Savings lists rightsizing/abandoned recommendations.
- The KRR cross-check returns recommendations for the fake workloads.

## Reset data

```bash
kubectl --context default -n kubeco-sim scale deploy/kubeco --replicas=0
kubectl --context default -n kubeco-sim scale deploy/clickhouse --replicas=0
kubectl --context default -n kubeco-sim delete pvc clickhouse-data
kubectl --context default apply -k deploy/k8s/sim
kubectl --context default -n kubeco-sim rollout status deploy/clickhouse --timeout=300s
kubectl --context default -n kubeco-sim rollout status deploy/kubeco --timeout=300s
```

## Remove the simulation

```bash
KUBE_CONTEXT=default ./deploy/k8s/sim/uninstall.sh
```

The script removes the simulation stack and fake nodes/workloads. It also
uninstalls the KWOK controller; remove the CRDs only if nothing else uses KWOK.

## Troubleshooting

**No data after install**

Wait for the collector interval, then check the stack:

```bash
kubectl --context default -n kubeco-sim get pods
kubectl --context default -n kubeco-sim logs deploy/kubeco --tail=100
kubectl --context default -n kubeco-sim logs deploy/mock-opencost --tail=50
```

`/readyz` can be healthy before the first collector cycle finishes. Run
`verify.sh` to distinguish an empty database from a broken API.

**`kubectl top` is empty for `node-00` … `node-07`**

Expected on clusters that already run a real metrics-server, including k3s. The
fake nodes are not in that metrics pipeline. kubeco uses the fake Prometheus API
from `mock-opencost`, so Overview, Waste, Savings, KRR and PV usage still work.

**KRR shows no target**

Check whether the selected workload is part of the simulation. Only the
generated fake Deployments have metrics. Also check the KRR window and minimum
point count; the fake series are deterministic but still honor those filters.
If the action target was resolved from a pod to a Deployment, the UI should show
the underlying-pod fallback note.

**Images are stale**

The manifests use `imagePullPolicy: IfNotPresent` with the local tags. After
rebuilding, re-import both images and restart the affected deployment:

```bash
docker build --target kubeco -t kubeco-kubeco:local .
docker build --target mock -t kubeco-mock-opencost:local .
docker save kubeco-kubeco:local | sudo k3s ctr images import -
docker save kubeco-mock-opencost:local | sudo k3s ctr images import -
kubectl --context default -n kubeco-sim rollout restart deploy/mock-opencost deploy/kubeco
```

## Notes and limits

- The fake Prometheus API is served by `mock-opencost`, not a real Prometheus.
  This keeps the environment deterministic and fast. KRR and PV usage queries
  are intentionally implemented for kubeco's PromQL usage, not as a complete
  Prometheus replacement.
- Costs are synthetic. OpenCost public AWS pricing is not called.
- The fake Deployments exist so Act/rightsize previews resolve through the
  Direct provider. Their pod status is generated by KWOK; the metrics shown in
  the UI come from the mock Prometheus API.
- On k3s, the built-in metrics-server may show `kubectl top` values only for the
  real node, not the KWOK nodes. This does not affect kubeco screens.
- Re-running `install.sh` is safe; it updates nodes and workloads in place.
