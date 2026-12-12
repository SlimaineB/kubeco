#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

KWOK_VERSION="${KWOK_VERSION:-v0.8.0}"
KWOK_BASE="https://github.com/kubernetes-sigs/kwok/releases/download/${KWOK_VERSION}"
NAMESPACE="${NAMESPACE:-kubeco-sim}"
KCTL=(kubectl)
if [[ -n "${KUBE_CONTEXT:-}" ]]; then
  KCTL+=(--context "${KUBE_CONTEXT}")
fi

echo "==> Installing KWOK ${KWOK_VERSION}"
"${KCTL[@]}" apply -f "${KWOK_BASE}/kwok.yaml"
"${KCTL[@]}" -n kube-system rollout status deploy/kwok-controller --timeout=180s
"${KCTL[@]}" apply -f "${KWOK_BASE}/stage-fast.yaml"
"${KCTL[@]}" apply -f "${KWOK_BASE}/metrics-usage.yaml"

echo "==> Deploying kubeco simulation stack in ${NAMESPACE}"
"${KCTL[@]}" apply -k .

echo "==> Creating fake AWS nodes"
"${KCTL[@]}" apply -f kwok/nodes.yaml
"${KCTL[@]}" wait --for=condition=Ready node -l type=kwok --timeout=180s

echo "==> Creating fake AWS workloads"
python3 kwok/generate-workloads.py | "${KCTL[@]}" apply -f -

echo "==> Waiting for ClickHouse and kubeco"
"${KCTL[@]}" -n "${NAMESPACE}" rollout status deploy/clickhouse --timeout=300s
"${KCTL[@]}" -n "${NAMESPACE}" rollout status deploy/mock-opencost --timeout=120s
"${KCTL[@]}" -n "${NAMESPACE}" rollout status deploy/kubeco --timeout=300s

cat <<MSG

Simulation is ready.
  kubectl${KUBE_CONTEXT:+ --context ${KUBE_CONTEXT}} -n ${NAMESPACE} port-forward svc/kubeco 18143:80
  open http://localhost:18143
  NodePort: http://<node-ip>:30086

Initial history is backfilled for 30 hourly windows by the collector.
MSG
