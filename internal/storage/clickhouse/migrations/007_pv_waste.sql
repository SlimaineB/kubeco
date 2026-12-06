CREATE TABLE IF NOT EXISTS pv_waste
(
    cluster LowCardinality(String),
    namespace LowCardinality(String),
    claim_name String,
    pv String,
    storage_class LowCardinality(String),
    currency LowCardinality(String),
    window_start DateTime64(3, 'UTC'),
    window_end DateTime64(3, 'UTC'),
    capacity_bytes Float64,
    price_per_gb_hour Float64,
    cost Float64,
    ingested_at DateTime64(3, 'UTC') DEFAULT now64(3)
)
ENGINE = ReplacingMergeTree(ingested_at)
PARTITION BY toYYYYMM(window_start)
ORDER BY (cluster, window_start, namespace, claim_name);
