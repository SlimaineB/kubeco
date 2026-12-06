ALTER TABLE pv_assets
    ADD COLUMN IF NOT EXISTS node LowCardinality(String) DEFAULT '',
    ADD COLUMN IF NOT EXISTS labels Map(String, String) DEFAULT map();
