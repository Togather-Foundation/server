# GTA Event Source Candidates — To Test

Candidate scrape sources identified via research agents (2026-08-11). These have
**not** been validated with `server scrape inspect` / `/configure-source`. Work them
in priority order, then update this file with the verdict.

Test command per candidate:

```bash
./server scrape inspect <URL>
# then, once viable:
/configure-source <URL>
```

---

## Tier 0 / Tier 1 quick wins (recommended first)

| Name | URL (listing) | Platform | Est. tier | Est. events | Notes |
|------|---------------|----------|-----------|-------------|-------|
| Scotiabank Arena | `https://www.scotiabankarena.com/events` | carbonhouse (MLSE) | 1 | ~20+ | Server-rendered HTML, Ticketmaster deep links. High volume. **DONE 2026-08-15** — config `scotiabank-arena.yaml` (Tier 1, 9 events, dates correct; no times on listing, no sitemap/JSON-LD — times stay midnight). |
| Danforth Music Hall | `https://www.livenation.com/en-ca/venue/KovZpa3yBe/the-danforth-music-hall-events` | Live Nation (Next.js) | 1 | 62 future | **DONE 2026-12-06**. The original `https://www.thedanforth.com/shows` returned HTTP 429. A `the-danforth.yaml` dry run across both Live Nation pages found 65 cards and kept 63 events after excluding two ticket add-ons. A single listing URL with the automatic next-page selector returned the same shows and retained their published start times. |
| History Toronto | `https://www.historytoronto.com/events` | carbonhouse (Live Nation) | 1 | ~8 | Same platform as Scotiabank Arena. |
| The Rex Jazz Bar | `https://www.therex.ca` | Squarespace | 1 | ~10–15 | Active venue (2–3 shows/day). Squarespace events module. **DONE 2026-08-15** — config `the-rex.yaml` (Tier 1, 102 events, real datetimes; no site-wide ICS feed, Tier 0 unavailable) |
| Yuk Yuk's Toronto | `https://www.yukyuks.com/toronto` | Laravel custom | 1 | ~10/mo | Server-rendered. Unlocks 27+ city pages same template. **DONE 2026-08-15** — config `yuk-yuks-toronto.yaml` (Tier 1, 10 events, dates verified against site REST API) |
| Paradise Theatre | `https://paradiseonbloor.com/home/` | WordPress | 0 | ~2/day | JSON-LD `ScreeningEvent`. Also `/live-events/`. **DONE 2026-08-15** — config `paradise-theatre.yaml` (Tier 1 on /live-events/, 5 events; /home/ films not Tier-1 viable — dates JS-populated) |
| SummerWorks | `https://summerworks.ca` | WP + The Events Calendar | 0 | 27+ | WP REST API + JSON-LD. Immediate win. **DONE 2026-08-15** — config `summerworks.yaml` (Tier 1, 38 events; Tribe calendar empty despite plugin, so no Tier 0) |
| Pride Toronto | `https://pridetoronto.com/events/` | WP + Elementor | 0–1 | 100+ | Events RSS feed at `/events/feed/`. **DONE 2026-08-15** — config `pride-toronto.yaml` (Tier 1, 4 events, JetEngine grid scoped via data-nav; RSS not a supported extraction method) |
| TIFA (Festival of Authors) | `https://festivalofauthors.ca` | WordPress | 0–1 | ~80+ | Yoast JSON-LD + RSS + `/wp-json/`. |
| AGO Events | `https://ago.ca/events/browse` | Drupal 11 | 0–1 | 50+ | Drupal JSON:API at `/jsonapi/`. |
| Toronto Fringe | `https://fringetoronto.com` | Drupal 10 | 1 | ~150 | June–July festival. CSS scrapable. **BLOCKED 2026-08-15** — config `fringe-toronto.yaml` (disabled): Cloudflare 403 wall, off-season (festival ended 2026-07-12, next 2027), in-season cards carry no dates. Needs headless pass + re-check June 2027 |
| The Power Plant | `https://thepowerplant.org/whats-on/` | WordPress | 0 | ~10–15 | Major gallery, known gap. **DONE 2026-08-15** — config `the-power-plant.yaml` (Tier 1, 6 events; Next.js+Strapi, no JSON-LD on listing) |
| Bata Shoe Museum | `https://batashoemuseum.ca` | WordPress | 0 | ~5–8 | Exhibitions + workshops. **DONE 2026-08-15** — config `bata-shoe-museum.yaml` (Tier 0 ICS at /events/?ical=1, 3 events) |
| The Theatre Centre | `https://theatrecentre.org` | WordPress | 0 | ~3–5 | Hub — captures resident co. events. **DONE 2026-08-15** — config `theatre-centre.yaml` (Tier 1, 6 events) |
| Nightwood Theatre | `https://nightwoodtheatre.net` | WordPress | 0 | ~4–6 | Major feminist theatre. **DONE 2026-08-15** — config `nightwood-theatre.yaml` (Tier 1, 4 events, sitemap path on season overview) |
| Toronto Dance Theatre | `https://tdt.org` | Custom | 1 | ~2–4 | Contemporary dance. **BLOCKED 2026-08-15** — config `toronto-dance-theatre.yaml` (disabled): between seasons, listing cards have no dates. Revisit when 2026/27 season announced |
| Liberty Village BIA | `https://libertyvillagebia.com/events/` | Squarespace | 0 | ~8 | Per-event ICS links. **DONE 2026-08-15** — config `liberty-village-bia.yaml` (Tier 1, 14 events, Squarespace native block) |
| Downtown Yonge BIA | `https://downtownyonge.com/events/` | WordPress | 1 | ~14+ | Rich dated listings. **DONE 2026-08-15** — config `downtown-yonge-bia.yaml` (Tier 1, 10 events, WordPress+Divi) |
| UofT University College | `https://www.uc.utoronto.ca/about-connect-us-events` | Drupal | 1 | 12+ | Public lectures. **BLOCKED 2026-08-15** — config `uc-utoronto.yaml` (disabled): Cloudflare managed challenge. Needs headless/undetected pass |
| Toronto Field Naturalists | `https://torontofieldnaturalists.org/events/` | WordPress | 1 | seasonal | Nature walks. **DONE 2026-08-15** — config `toronto-field-naturalists.yaml` (Tier 0 ICS, Google Calendar embed, 21 events) |
| Istituto Italiano di Cultura | `https://iictoronto.esteri.it/en/gli_eventi/calendario/` | Italian gov CMS | 1 | ~2 | Clean HTML. **BLOCKED 2026-08-15** — config `istituto-italiano-di-cultura.yaml` (disabled): both dates concatenate in one span (svg separator not handled by date parser). Needs engine fix (svg-as-separator) |
| Caribana / Toronto Carnival | `https://caribanatoronto.com/events` | Custom | 1 | ~40 | Structured listing. **DONE 2026-08-15** — config `caribanatoronto.yaml` (Tier 1, 29 events) |
| CNE (The Ex) | `https://theex.com/schedule/` | WordPress | 1 | 100+ | Aug–Sep schedule page. **BLOCKED 2026-08-15** — config `the-ex.yaml` (disabled): React SPA schedule; public REST API is per-day only and numeric timestamps unreadable by T3 field_map. Needs T3 date-range support |

## Tier 2 / headless candidates

| Name | URL (listing) | Platform | Est. events | Notes |
|------|---------------|----------|-------------|-------|
| TIFF | `https://www.tiff.net/films` | AWS WAF | ~200–300 | **Blocked** by WAF challenge; Rod needed. High value. |
| Distillery District | `https://www.thedistillerydistrict.com/events/` | React/JS | unknown | JS-rendered, empty HTML fetch. |
| Goethe-Institut Toronto | `https://www.goethe.de/ins/ca/en/sta/tor/ver.cfm` | Adobe CQ/AEM | ~8+ | CineZeit, talks, installations. |
| Ontario Place | `https://ontarioplace.com/en/whats-on/` | React | ~5 | Sub-page crawling needed. |
| Meridian Hall (TO Live) | `https://www.tolive.com/meridian-hall` | Angular SPA | unknown | Pure `<app-root>`, no SSR. |
| Absolute Comedy Toronto | `https://www.absolutecomedy.ca/toronto` | Ember SSR | ~1 wk | JS-loaded cards. |

## Tier 3 / API candidates

| Name | URL | Platform | Est. events | Notes |
|------|-----|----------|-------------|-------|
| Luma Toronto community calendars | `https://lu.ma/discover?location=toronto` | Luma | 49 | Individual org calendars (happy town, Reading Rhythms, Build Club, Cursor Community). Same pattern as `1rg-space`. |
| Drake Hotel events RSS | `https://www.thedrake.ca/events/?feed=rss2` | WordPress | unknown | WP REST API likely available. |

## Blocked / deferred (skip unless unblocked)

- **TIFF** — AWS WAF (needs Rod; keep on Tier 2 list)
- **George Brown College** — 403 bot blocking
- **events.utoronto.ca** — times out; try ICS feed discovery / sitemap
- **~12 BIAs** — DNS/transport errors (Kensington Market, Little Italy, Corso Italia, Gerrard India Bazaar, Danforth Mosaic, Mount Pleasant, St. Clair West, Bloordale, Hillcrest Village, Ossington, The Beaches, Leslieville) — domains defunct or renamed
- **Canadian Music Week / Canadian Film Festival / Level UP Canada** — sites down/moved
- **Design Exchange** — domain compromised (casino spam); do not scrape
- **El Mocambo** — `.ca` is a content-farm; real venue is social-only
- **Gallery 44, FADO, Revival, Baby G, Rivoli, Lee's Palace, Axis Club, Velvet Underground, Cameron House, Dakota Tavern, Budweiser Stage** — transport errors during research; retry separately

## Low priority / low volume

- Toronto Zoo (12+, but not arts-focused)
- Black Creek Pioneer Village, Casa Loma, A Space Gallery, Prefix ICA, Trinity Square Video, Native Earth Performing Arts, Volcano, Bad Dog Theatre, Aluna Theatre, ProArteDanza, CCDT, fu-GEN, Theatre Gargantua
- Humber / Centennial College (seasonal / admissions-only)
- Toronto History Museums (shared Drupal calendar on toronto.ca — would need a shared config)

---

## Workflow

1. Work the "quick wins" rows via `/configure-source <URL>`.
2. For Tier 2 candidates, use `SCRAPER_HEADLESS_ENABLED=true` during validation.
3. Update this file: move tested rows to `configs/sources/README.md`, mark blocked ones here.
