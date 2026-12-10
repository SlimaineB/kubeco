# Scoped OpenCost with Docker Compose

This example runs one OpenCost container per Mimir tenant/cluster outside the
target Kubernetes clusters. It is the Docker equivalent of the Kubernetes
multi-tenant setup in `deploy/k8s/multi-tenant/`.

The important part is that OpenCost applies the scope at query time:

- `PROMETHEUS_HEADER_X_SCOPE_ORGID` selects the Mimir tenant.
- `CURRENT_CLUSTER_ID_FILTER_ENABLED=true` injects
  `cluster_id="<CLUSTER_ID>"` into OpenCost's PromQL queries.

kubeco's `filter` and `namespaces` options remain post-compute ingestion
filters. They do not reduce the Prometheus/Mimir query scope.

## Minimal test: one cluster

If you just want to test kubeco against one cluster, ignore the multi-tenant
compose and use the single-service file:

```bash
cd deploy/docker/opencost-multi-tenant

mkdir -p kubeconfigs
kubectl config view --flatten --minify --context prod-eu \
  > kubeconfigs/prod-eu.yaml

# Edit the Mimir URL, tenant, and CLUSTER_ID in docker-compose.single.yaml
docker compose -f docker-compose.single.yaml up -d
curl http://localhost:9003/healthz
```

The rest of this document covers the multi-tenant compose: one OpenCost
container per tenant/cluster, each with its own kubeconfig and Mimir scope.

## Architecture

```text
Mimir tenant-a ──▶ OpenCost prod-eu ─┐
Mimir tenant-b ──▶ OpenCost prod-us ─┼──▶ kubeco collector ──▶ ClickHouse
Mimir tenant-c ──▶ OpenCost prod-c  ─┘
```

Each OpenCost container needs two things:

1. Mimir/Prometheus query access, with the tenant header when applicable.
2. Read access to the target cluster's Kubernetes API through a kubeconfig.

OpenCost does not need to run inside the target cluster, but it does need the
Kubernetes API. On startup OpenCost loads the kubeconfig, reads the
`kube-system` namespace to determine the cluster UID, and starts a cluster
cache. Mimir access alone is not enough for the upstream OpenCost image.

One OpenCost process handles one cluster: the kubeconfig context, `CLUSTER_ID`
and the cluster query filter are process-wide.

## Prerequisites

- Docker Engine with Compose v2.
- One kubeconfig per target cluster.
- A reachable Kubernetes API server for each cluster.
- A reachable Mimir query endpoint, for example
  `http://mimir-query-frontend.mimir.svc.cluster.local:8080/prometheus`.
- The cluster label present on all relevant metrics. The default is
  `cluster_id`; change `CLUSTER_ID_LABEL` if your Mimir uses another label.
- Network access from the Docker host to both the Kubernetes API and Mimir.

## 1. Prepare the kubeconfigs

Create one kubeconfig per cluster with the target context as `current-context`.
OpenCost does not accept a context flag; it uses the kubeconfig's current
context.

```bash
mkdir -p kubeconfigs

kubectl config view --flatten --minify --context prod-eu \
  > kubeconfigs/prod-eu.yaml

kubectl config view --flatten --minify --context prod-us \
  > kubeconfigs/prod-us.yaml
```

Check that the API server URL is reachable from the Docker host:

```bash
grep server kubeconfigs/prod-eu.yaml
```

The API server must not be `https://kubernetes.default.svc` when OpenCost runs
outside the cluster. Use the real API server address, for example
`https://10.0.0.10:6443`.

The kubeconfig user needs read permissions for namespaces, nodes, pods,
services, deployments, replica sets, stateful sets, daemon sets, jobs,
persistent volumes, and related resources. The ClusterRole created by the
OpenCost Helm chart is a good reference.

If the kubeconfig uses an `exec` credential plugin such as
`aws eks get-token` or `gke-gcloud-auth-plugin`, the plugin binary must exist in
the container. The official OpenCost image does not include cloud CLIs. Prefer a
static token or client certificate for this setup, or build a custom image with
the plugin.

Kubeconfigs are credentials. They are ignored by `.gitignore`; do not commit
them and restrict their permissions on the Docker host.

## 2. Prepare Mimir

Confirm that the Mimir endpoint answers and that the cluster label exists for
the tenant:

```bash
curl -s \
  -H 'X-Scope-OrgID: tenant-a' \
  'http://mimir-query-frontend.mimir.svc.cluster.local:8080/prometheus/api/v1/query' \
  --data-urlencode 'query=count({cluster_id="prod-eu"})'
```

A non-empty result means OpenCost can filter on `cluster_id`. If your metrics
use another label, set `CLUSTER_ID_LABEL` and use that label here.

If Mimir is inside Kubernetes and Docker runs on your workstation, a service
DNS name such as `mimir-query-frontend.mimir.svc.cluster.local` will not resolve
from the Docker host. Use a NodePort, LoadBalancer, ingress, or a port-forward:

```bash
kubectl -n mimir port-forward --address 0.0.0.0 \
  svc/mimir-query-frontend 8080:8080
```

Then use `http://host.docker.internal:8080/prometheus` from the containers. The
`--address 0.0.0.0` is important on Linux: a default port-forward binds to
`127.0.0.1`, which is not reachable from the Docker bridge.

## 3. Configure the environment

```bash
cp .env.example .env
$EDITOR .env
```

The important variables:

| Variable | Meaning |
| --- | --- |
| `PROD_EU_KUBECONFIG` | Host path to the prod-eu kubeconfig |
| `PROD_EU_MIMIR_QUERY_URL` | Mimir query endpoint for prod-eu |
| `PROD_EU_MIMIR_TENANT` | Mimir tenant, sent as `X-Scope-OrgID` |
| `PROD_EU_CLUSTER_ID` | OpenCost cluster ID; must match kubeco's `cluster_id` |
| `PROD_EU_PORT` | Host port bound on `127.0.0.1` |
| `CLUSTER_ID_LABEL` | Metric label carrying the cluster ID |

Remove or leave empty `PROMETHEUS_HEADER_X_SCOPE_ORGID` if Mimir is not
multi-tenant. The compose file defaults it to `tenant-a` and `tenant-b`; adjust
those values for your environment.

## 4. Start the containers

```bash
docker compose up -d
docker compose ps
docker compose logs -f opencost-prod-eu
```

The first startup may take a few seconds while OpenCost loads the kubeconfig,
reads the cluster UID, initializes the cluster cache, and checks Mimir.

Stop the stack with:

```bash
docker compose down
```

## 5. Verify the scope

Health endpoints:

```bash
curl -s http://localhost:9003/healthz
curl -s http://localhost:9004/healthz
```

Check that each OpenCost only returns its own cluster:

```bash
curl -s 'http://localhost:9003/allocation/compute?window=5m' \
  | jq -r '.data[0] | to_entries[].value.properties.cluster' | sort -u

curl -s 'http://localhost:9004/allocation/compute?window=5m' \
  | jq -r '.data[0] | to_entries[].value.properties.cluster' | sort -u
```

Expected output is only `prod-eu` for the first and only `prod-us` for the
second. If the response is empty, wait one or two completed windows, then check
that the tenant header and cluster label are correct.

Check the effective container environment:

```bash
docker inspect opencost-prod-eu \
  --format '{{range .Config.Env}}{{println .}}{{end}}' \
  | grep -E 'CLUSTER_ID|X_SCOPE|CURRENT_CLUSTER|PROM_CLUSTER'
```

## 6. Point kubeco at the scoped endpoints

If kubeco runs on the Docker host:

```yaml
collector:
  aggregate: namespace
  store_raw: false
  clusters:
    - name: prod-eu
      cluster_id: prod-eu
      opencost_url: http://localhost:9003
    - name: prod-us
      cluster_id: prod-us
      opencost_url: http://localhost:9004
```

If kubeco runs in another container on the `opencost-scoped` network, use the
service names instead:

```yaml
      opencost_url: http://opencost-prod-eu:9003
      opencost_url: http://opencost-prod-us:9003
```

If kubeco runs inside Kubernetes, `localhost` points at the kubeco pod, not at
the Docker host. Expose the OpenCost ports through an ingress, a NodePort, or a
small TCP proxy, then use that reachable URL.

The `cluster_id` in kubeco must match the OpenCost `CLUSTER_ID` exactly. The
`filter` and `namespaces` fields are optional and only limit what kubeco stores.

## 7. Add another tenant or cluster

Copy one service block in `docker-compose.yaml` and change:

- the service and container name;
- the host port;
- the kubeconfig secret;
- the Mimir URL, tenant, and cluster ID.

Then add the corresponding secret:

```yaml
secrets:
  prod-ap:
    file: ${PROD_AP_KUBECONFIG:-./kubeconfigs/prod-ap.yaml}
```

and the matching variables in `.env`.

If you prefer to keep environment-specific services in a separate file, use a
Compose override:

```bash
docker compose -f docker-compose.yaml -f docker-compose.prod-ap.yaml up -d
```

## Troubleshooting

### `Failed to build Kubernetes client`

OpenCost cannot load or reach the kubeconfig. Check:

- the secret path in `.env`;
- the kubeconfig's `current-context`;
- the API server URL from inside the container:

```bash
docker compose exec opencost-prod-eu \
  wget -qO- --no-check-certificate https://10.0.0.10:6443/version
```

### `Failed to determine cluster UID` or `Forbidden`

The Kubernetes user cannot read the `kube-system` namespace or the cluster
resources. Grant the read-only permissions used by the OpenCost Helm chart.

### Empty allocations

Check the OpenCost logs:

```bash
docker compose logs -f opencost-prod-eu
```

Then verify:

- the Mimir URL includes the correct `/prometheus` path;
- `PROMETHEUS_HEADER_X_SCOPE_ORGID` matches the tenant that contains the data;
- `cluster_id="<CLUSTER_ID>"` returns series in Mimir;
- the metrics are old enough for a completed allocation window;
- the kubeconfig points at the correct cluster.

### `exec plugin not found`

The kubeconfig uses a cloud CLI plugin that is not installed in the OpenCost
image. Use a static token or client certificate, or build a custom image with
the plugin.

### Mimir DNS does not resolve

Docker containers do not use Kubernetes DNS. Use a reachable IP, NodePort,
ingress, LoadBalancer, or a port-forward on the Docker host.

### kind/k3d kubeconfig points at 127.0.0.1

Local cluster kubeconfigs often expose the API server on `127.0.0.1:<port>`.
That address is the Docker host loopback, not the container. Use an API server
address reachable from the container, or run these OpenCost containers with
`network_mode: host` on Linux. The same applies to a Docker Desktop host: a
host-side port-forward or bind on `0.0.0.0` is required.

### Costs are zero

OpenCost may need pricing data. Select a provider overlay as described in
`deploy/k8s/real/README.md`: AWS/GCP public prices, or custom pricing for
on-prem and air-gapped setups. Add the same pricing configuration to each
container. The OpenCost API can run without it, but costs will be zero if no
pricing is available.

## Security notes

- The OpenCost API has no authentication in this setup. The compose file binds
  ports to `127.0.0.1` on purpose. Do not expose them publicly without an
  authenticating proxy.
- Kubeconfigs contain cluster credentials. Keep them out of Git, restrict host
  permissions, and use a dedicated read-only service account per cluster.
- The Docker host needs network access to every target cluster API and Mimir.
  Place it on a trusted management network.
