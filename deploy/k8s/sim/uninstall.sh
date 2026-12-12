#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
KCTL=(kubectl)
if [[ -n "${KUBE_CONTEXT:-}" ]]; then
  KCTL+=(--context "${KUBE_CONTEXT}")
fi

"${KCTL[@]}" delete -k . --ignore-not-found
"${KCTL[@]}" delete -f kwok/nodes.yaml --ignore-not-found
python3 kwok/generate-workloads.py | "${KCTL[@]}" delete -f - --ignore-not-found
"${KCTL[@]}" delete -f https://github.com/kubernetes-sigs/kwok/releases/download/v0.8.0/stage-fast.yaml --ignore-not-found
"${KCTL[@]}" delete -f https://github.com/kubernetes-sigs/kwok/releases/download/v0.8.0/kwok.yaml --ignore-not-found
