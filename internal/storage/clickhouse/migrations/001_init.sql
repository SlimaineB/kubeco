CREATE TABLE IF NOT EXISTS cost_samples
(
    cluster LowCardinality(String),
    namespace LowCardinality(String),
    workload LowCardinality(String),
    workload_kind LowCardinality(String),
    pod String,
    container String,
    node LowCardinality(String),
    labels Map(String, String),
    currency LowCardinality(String),
    window_start DateTime64(3, 'UTC'),
    window_end DateTime64(3, 'UTC'),
    cpu_hours Float64,
    ram_byte_hours Float64,
    gpu_hours Float64,
    pv_byte_hours Float64,
    cpu_cost Float64,
    ram_cost Float64,
    gpu_cost Float64,
    pv_cost Float64,
    network_cost Float64,
    lb_cost Float64,
    shared_cost Float64,
    external_cost Float64,
    total_cost Float64,
    ingested_at DateTime64(3, 'UTC') DEFAULT now64(3)
)
ENGINE = ReplacingMergeTree(ingested_at)
PARTITION BY toYYYYMM(window_start)
ORDER BY (cluster, window_start, namespace, workload, workload_kind, pod, container);

CREATE TABLE IF NOT EXISTS cost_rollups
(
    cluster LowCardinality(String),
    namespace LowCardinality(String),
    workload LowCardinality(String),
    workload_kind LowCardinality(String),
    currency LowCardinality(String),
    window_start DateTime64(3, 'UTC'),
    window_end DateTime64(3, 'UTC'),
    cpu_hours Float64,
    ram_byte_hours Float64,
    gpu_hours Float64,
    pv_byte_hours Float64,
    cpu_cost Float64,
    ram_cost Float64,
    gpu_cost Float64,
    pv_cost Float64,
    network_cost Float64,
    lb_cost Float64,
    shared_cost Float64,
    external_cost Float64,
    total_cost Float64,
    ingested_at DateTime64(3, 'UTC') DEFAULT now64(3)
)
ENGINE = ReplacingMergeTree(ingested_at)
PARTITION BY toYYYYMM(window_start)
ORDER BY (cluster, window_start, namespace, workload, workload_kind);

CREATE TABLE IF NOT EXISTS budgets
(
    id String,
    name String,
    scope_type LowCardinality(String),
    scope_value String,
    amount Float64,
    currency LowCardinality(String),
    period LowCardinality(String),
    warn_ratio Float64,
    created_at DateTime64(3, 'UTC'),
    updated_at DateTime64(3, 'UTC')
)
ENGINE = ReplacingMergeTree(updated_at)
ORDER BY id;

CREATE TABLE IF NOT EXISTS alerts
(
    id String,
    budget_id String,
    name String,
    scope_type LowCardinality(String),
    scope_value String,
    spent Float64,
    amount Float64,
    severity LowCardinality(String),
    message String,
    fired_at DateTime64(3, 'UTC')
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(fired_at)
ORDER BY (fired_at, id);
