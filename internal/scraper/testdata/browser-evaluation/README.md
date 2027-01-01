<!-- AGENT:NAV
purpose:~event;empty;browser;images;page;astro;cards;events
lines:21
-->

# Recorded browser evaluation fixtures

`images-festival-empty.html` is an empty-listing structural replay from the
public Images Festival Events page (`https://imagesfestival.com/events`),
captured on 2027-01-01. The ordinary HTTPS GET returned 200. At capture time,
the response contained an empty Astro/React island under `<main>` and no
`a.group` event cards, which is the configured Tier 2 `event_list` selector.
This case records the absence of cards; it does not claim to represent a
populated event listing or a browser-rendered response.

The fixture keeps only the page title and the empty `<main>` application mount.
It removes the original page shell, navigation, footer, text and metadata,
Astro bootstrap and analytics scripts, island component URLs and properties,
forms, styles, images, and every external resource reference. It retains no
event names, dates, or other personal or event details. The local test serves
this file over loopback; the browser cannot make external requests from it.
