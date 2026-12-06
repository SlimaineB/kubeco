CREATE TABLE IF NOT EXISTS label_rollups
(
    cluster LowCardinality(String),
    namespace LowCardinality(String),
    workload LowCardinality(String),
    workload_kind LowCardinality(String),
    label_key LowCardinality(String),
    label_value LowCardinality(String),
    currency LowCardinality(String),
    window_start DateTime64(3, 'UTC'),
    window_end DateTime64(3, 'UTC'),
    pod_count UInt32,
    cpu_hours Float64,
    ram_byte_hours Float64,
    gpu_hours Float64,
    pv_byte_hours Float64,
    cpu_request_hours Float64,
    cpu_usage_hours Float64,
    ram_request_byte_hours Float64,
    ram_usage_byte_hours Float64,
    cpu_efficiency Float64,
    ram_efficiency Float64,
    total_efficiency Float64,
    is_idle Bool DEFAULT false,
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
ORDER BY (cluster, label_key, label_value, window_start, namespace, workload, workload_kind);
