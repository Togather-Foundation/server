# Sitemap hints

If the user mentions "sitemap" or the URL points to a sitemap XML, or you have prior
knowledge that the site's listing page is unscrapeable (Wix, Duda, etc.), include a
**sitemap hint** in the worker dispatch prompt. This tells the worker to check for a
sitemap before attempting regular listing-page scraping.

The scraper-worker already knows how to discover and configure sitemaps — you just
need to trigger the path by adding to the prompt:

```
Sitemap hint: the listing page may be unscrapeable. Check for a sitemap at
<DOMAIN>/sitemap.xml and /robots.txt before attempting listing-page scraping.
If a sitemap with event URLs exists, use sitemap-based config (see Sitemap Config
section in your instructions).
```
