ALTER TABLE scraper_sources
  ADD COLUMN job_timeout_seconds INTEGER NOT NULL DEFAULT 0 CHECK (job_timeout_seconds >= 0);
