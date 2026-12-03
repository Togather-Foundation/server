-- NULL keeps the default horizons. Zero explicitly removes the future cutoff.
ALTER TABLE scraper_sources
    ADD COLUMN horizon_days INTEGER CHECK (horizon_days >= 0);
