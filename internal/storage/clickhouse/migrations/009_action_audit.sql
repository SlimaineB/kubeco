CREATE TABLE IF NOT EXISTS action_audit
(
    id String,
    timestamp DateTime64(3, 'UTC'),
    actor LowCardinality(String),
    provider LowCardinality(String),
    action LowCardinality(String),
    cluster LowCardinality(String),
    namespace LowCardinality(String),
    kind LowCardinality(String),
    workload String,
    status LowCardinality(String),
    message String,
    before String,
    after String
)
ENGINE = MergeTree
ORDER BY (timestamp, id);
