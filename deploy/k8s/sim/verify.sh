#!/usr/bin/env bash
set -euo pipefail
BASE="${KUBECO_URL:-http://127.0.0.1:18143}"

BASE="$BASE" python3 - <<'PY'
import json
import os
import sys
import urllib.parse
import urllib.request

base = os.environ["BASE"].rstrip("/")


def get(path, timeout=120):
    with urllib.request.urlopen(base + path, timeout=timeout) as response:
        return json.load(response)


def check(name, condition, detail=""):
    status = "PASS" if condition else "FAIL"
    print(f"{status} {name}" + (f" ({detail})" if detail else ""))
    if not condition:
        raise AssertionError(name)


health = get("/healthz")
check("api: health", health.get("status") == "ok", health.get("version", ""))

summary = get("/api/v1/summary?window=24h&groupBy=namespace&limit=25")
check("overview: spend", summary.get("totalCost", 0) > 0, f"${summary.get('totalCost', 0):.4f}")
check("overview: namespace rows", summary.get("totalRows", 0) > 0, str(summary.get("totalRows")))

eff = get("/api/v1/efficiency?window=24h&groupBy=workload&limit=25")
check("waste: efficiency rows", eff.get("totalRows", 0) > 0, str(eff.get("totalRows")))
check("waste: total waste", eff.get("totalWaste", 0) > 0, f"${eff.get('totalWaste', 0):.4f}")
check("waste: unmounted PVCs", eff.get("pvWasteCount", 0) > 0, str(eff.get("pvWasteCount")))

history = get("/api/v1/costs?window=24h&groupBy=namespace&step=1h&limit=100")
check("history: hourly buckets", len(history.get("rows", [])) > 1, str(len(history.get("rows", []))))

eco = get("/api/v1/eco?window=24h&groupBy=namespace&limit=25")
check("impact: energy", eco.get("energyKwh", 0) > 0, str(eco.get("energyKwh", 0)))
check("impact: carbon", eco.get("carbonKg", 0) > 0, str(eco.get("carbonKg", 0)))

nodes = get("/api/v1/assets/nodes?window=24h&limit=100")
check("assets: node rows", nodes.get("totalRows", 0) == 8, str(nodes.get("totalRows")))
check("assets: node spend", nodes.get("totalCost", 0) > 0, f"${nodes.get('totalCost', 0):.4f}")

pvs = get("/api/v1/assets/pvs?window=24h&limit=100")
check("assets: PV rows", pvs.get("totalRows", 0) > 0, str(pvs.get("totalRows")))
check("assets: PV usage metrics", pvs.get("usageVolumes", 0) > 0, str(pvs.get("usageVolumes")))
check("assets: PV used bytes", pvs.get("totalUsedBytes", 0) > 0, str(pvs.get("totalUsedBytes")))
with_usage = [row for row in pvs.get("pvs", []) if row.get("usageAvailable")]
check("assets: per-PV usage", len(with_usage) > 0 and with_usage[0].get("usageRatio", 0) > 0,
      f"{len(with_usage)} volumes")

savings = get("/api/v1/savings?window=24h&limit=100")
check("savings: recommendations", len(savings.get("recommendations", [])) > 0,
      str(len(savings.get("recommendations", []))))
check("savings: monthly potential", savings.get("totalMonthlySavings", 0) > 0,
      f"${savings.get('totalMonthlySavings', 0):.2f}")

krr = get("/api/v1/recommendations/krr?window=7d&points_required=100&limit=100", timeout=180)
check("KRR: recommendations", len(krr.get("recommendations", [])) > 0,
      str(len(krr.get("recommendations", []))))
check("KRR: usage points", any(row.get("krrCpuPoints", 0) >= 100 for row in krr.get("recommendations", [])),
      ">=100")

# Actions must resolve to the KWOK Deployments through the Direct provider.
params = urllib.parse.urlencode({
    "cluster": "aws-sim",
    "namespace": "storefront",
    "workload": "frontend",
    "kind": "Deployment",
})
action = get("/api/v1/actions/preview?" + params)
check("actions: direct preview resolves", action.get("provider") == "direct", action.get("provider", ""))

print("\nAll simulation checks passed.")
PY
