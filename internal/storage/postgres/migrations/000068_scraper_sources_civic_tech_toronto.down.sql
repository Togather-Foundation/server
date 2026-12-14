UPDATE scraper_sources
   SET enabled = false, extraction_method = ''
 WHERE extraction_method = 'civic_tech_toronto';

ALTER TABLE scraper_sources
  DROP CONSTRAINT IF EXISTS scraper_sources_extraction_method_check;

ALTER TABLE scraper_sources
  ADD CONSTRAINT scraper_sources_extraction_method_check
  CHECK (extraction_method IN ('', 'scraper', 'ics', 'bibliocommons_rss'));
