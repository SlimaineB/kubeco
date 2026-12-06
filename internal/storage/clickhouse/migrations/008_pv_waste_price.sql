ALTER TABLE pv_waste
    ADD COLUMN IF NOT EXISTS price_per_gb_hour Float64 DEFAULT 0;
