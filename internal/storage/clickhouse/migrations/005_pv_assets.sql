CREATE TABLE IF NOT EXISTS pv_assets
(
    cluster LowCardinality(String),
    pv String,
    claim_name String,
    claim_namespace LowCardinality(String),
    storage_class LowCardinality(String),
    namespace LowCardinality(String),
    workload LowCardinality(String),
    workload_kind LowCardinality(String),
    pod String,
    node LowCardinality(String),
    labels Map(String, String),
    provider_id String,
    currency LowCardinality(String),
    byte_hours Float64,
    capacity_bytes Float64,
    cost Float64,
    window_start DateTime64(3, 'UTC'),
    window_end DateTime64(3, 'UTC'),
    ingested_at DateTime64(3, 'UTC') DEFAULT now64(3)
)
ENGINE = ReplacingMergeTree(ingested_at)
PARTITION BY toYYYYMM(window_start)
ORDER BY (cluster, window_start, namespace, workload, workload_kind, pod, pv);
