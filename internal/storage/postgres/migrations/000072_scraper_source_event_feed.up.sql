ALTER TABLE scraper_sources
  ADD COLUMN feed_config JSONB,
  DROP CONSTRAINT scraper_sources_extraction_method_check,
  ADD CONSTRAINT scraper_sources_extraction_method_check
    CHECK (extraction_method IN ('', 'scraper', 'ics', 'bibliocommons_rss', 'civic_tech_toronto', 'event_feed'));
