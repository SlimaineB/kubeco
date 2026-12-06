ALTER TABLE cost_samples
    ADD COLUMN IF NOT EXISTS is_idle Bool DEFAULT false,
    ADD COLUMN IF NOT EXISTS cpu_request_hours Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cpu_usage_hours Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS ram_request_byte_hours Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS ram_usage_byte_hours Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cpu_efficiency Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS ram_efficiency Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS total_efficiency Float64 DEFAULT 0;

ALTER TABLE cost_rollups
    ADD COLUMN IF NOT EXISTS is_idle Bool DEFAULT false,
    ADD COLUMN IF NOT EXISTS cpu_request_hours Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cpu_usage_hours Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS ram_request_byte_hours Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS ram_usage_byte_hours Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS cpu_efficiency Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS ram_efficiency Float64 DEFAULT 0,
    ADD COLUMN IF NOT EXISTS total_efficiency Float64 DEFAULT 0;

CREATE TABLE IF NOT EXISTS node_assets
(
    cluster LowCardinality(String),
    node LowCardinality(String),
    currency LowCardinality(String),
    window_start DateTime64(3, 'UTC'),
    window_end DateTime64(3, 'UTC'),
    pod_count UInt32,
    cpu_request_hours Float64,
    cpu_usage_hours Float64,
    ram_request_byte_hours Float64,
    ram_usage_byte_hours Float64,
    cpu_efficiency Float64,
    ram_efficiency Float64,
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
ORDER BY (cluster, window_start, node);
