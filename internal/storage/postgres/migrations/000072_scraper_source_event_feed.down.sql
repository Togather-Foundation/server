UPDATE scraper_sources
   SET extraction_method = 'bibliocommons_rss'
 WHERE extraction_method = 'event_feed' AND feed_config->>'profile' = 'bibliocommons';

UPDATE scraper_sources
   SET enabled = false, extraction_method = ''
 WHERE extraction_method = 'event_feed';

ALTER TABLE scraper_sources
  DROP COLUMN feed_config,
  DROP CONSTRAINT scraper_sources_extraction_method_check,
  ADD CONSTRAINT scraper_sources_extraction_method_check
    CHECK (extraction_method IN ('', 'scraper', 'ics', 'bibliocommons_rss', 'civic_tech_toronto'));
