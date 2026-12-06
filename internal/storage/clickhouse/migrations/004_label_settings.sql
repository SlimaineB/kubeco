CREATE TABLE IF NOT EXISTS app_settings
(
    key LowCardinality(String),
    value String,
    updated_at DateTime64(3, 'UTC')
)
ENGINE = ReplacingMergeTree(updated_at)
ORDER BY key;
