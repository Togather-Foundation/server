<!-- AGENT:NAV
purpose:~bloodbrowser;browser;chromium;run;bytes;local;rod;scraper
lines:129
nav[5]{s,n,name,about}:
12,118,#BloodBrowser Tier 2 evaluation,~bloodbrowser;browser;chromium;run;tier
19,34,##Versions and host,~bloodbrowser;bytes;chromium;context;image
53,38,##Local workload and timing,~run;browser;chromium;scraper;bloodbrowser
91,11,##Recorded and offline coverage,~http;tier;returned;browser;corpus
102,28,##Compatibility and recommendation,~bloodbrowser;popup;chromium;local;backend
-->

# BloodBrowser Tier 2 evaluation

This evaluation covers Togather's Rod-based Tier 2 scraper at
`577a91ef`, including the detail-page navigation guard. The browser workloads
use loopback fixture servers. The HTTP regression corpus runs separately
through the configured-source dry run. AGO live access is outside the scope.

## Versions and host

The evaluation ran on Linux 7.0.0-56-generic, x86-64, with an Intel Core
i5-1240P, 16 logical CPUs, 31 GiB RAM, and glibc 2.39. The test runner used
Go 1.26.12 and the repository's Rod v0.116.2. Tier 2 defaults to two
concurrent browser sessions.

| Browser artifact | Version | Executable bytes | Unpacked distribution bytes |
| --- | --- | ---: | ---: |
| BloodBrowser Linux x64 | 0.1.14 | 28,570,368 | 28,570,368 (single executable) |
| Rod cached Chromium snapshot | 128.0.6568.0, revision 1321438 | 407,074,624 | 557,961,038 |

The BloodBrowser archive was 14,058,673 bytes and matched the
release's `SHA256SUMS` entry. The Chromium distribution bytes are the
apparent size of the Rod cache directory. These local artifacts quantify
payload size. Togather's runtime image installs Alpine's Chromium package,
and BloodBrowser's Linux release uses the glibc loader. A full deployable
BloodBrowser image would require a runtime packaging decision and its own
measurement.

Release and artifact: [BloodBrowser v0.1.14](https://github.com/context-dot-dev/blood-browser/releases/tag/v0.1.14).
CDP support and caveats: [BloodBrowser CDP](https://bloodbrowser.context.dev/docs/cdp)
and [known limitations](https://bloodbrowser.context.dev/docs/about/limitations).

Docker 29.10.2 reported 156,556,659 bytes for a packaging probe consisting
of the verified executable on `debian:bookworm-slim` at digest
`sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c`.
The base alone reported 113,558,553 bytes. The probe ran `--version` as UID
65534 with networking disabled. For context, the cached
`togather-server:9834769` Alpine image reported 1,277,007,878 bytes, with
801,681,408 bytes in its Chromium, CA certificates, and tzdata install
layer. The containers include different components. The probe does not
establish a replacement server-image size or production packaging parity.

## Local workload and timing

Run from the repository root with both absolute binary paths. The candidate
uses its native CDP server on an ephemeral loopback port. Chromium uses
Togather's existing launcher. Both are driven by the same Rod client and
use the same event extractor.

```bash
export SCRAPER_BROWSER_EVAL=true
export SCRAPER_EVAL_CHROMIUM_PATH="$HOME/.cache/rod/browser/chromium-1321438/chrome"
export SCRAPER_EVAL_BLOODBROWSER_PATH=/absolute/path/to/blood-browser
TMPDIR=/tmp scripts/agent-run.sh go test -v ./internal/scraper -run '^TestBloodBrowser' -count=1 -timeout 4m
scripts/agent-run.sh go test ./internal/scraper -run '^TestScraperRegressionCorpus$' -count=1
```

The timing fixture inserts two event cards after a 40 ms JavaScript timer.
Each candidate launches three fresh processes. Cold launch stops at Rod
connection readiness. Page latency starts after connection and includes
navigation, a five-second cap for the card selector, and HTML serialization.
Event extraction follows the timed interval. The concurrency check starts two independent browser sessions
and compares the extracted events with the sequential sample. The load-more
fixture allows two seconds for the next card after a click.

| Browser | Cold launch median (range) | Page latency median (range) | Peak sampled browser RSS at concurrency up to 2 |
| --- | ---: | ---: | ---: |
| Chromium | 149.6 ms (141.2–165.3 ms) | 319.8 ms (309.0–337.7 ms) | 1,369,700 KiB across 14 processes |
| BloodBrowser | 5.4 ms (2.5–5.7 ms) | 222.7 ms (218.9–226.5 ms) | 104,268 KiB across 6 processes |

The RSS measurements were separate runs of the rendered-page workload at
concurrency up to two, before the interaction fixtures were added, filtered
with `-run '^TestBloodBrowserEvaluation$/^Chromium$'` or
`-run '^TestBloodBrowserEvaluation$/^BloodBrowser$'`. A host sampler polled
`/proc` every 20 ms, matched the pinned browser executable within the test
process tree, summed `VmRSS`, and took the largest observed sum per run.
Shared pages can be counted multiple times, and separate executables such
as Chromium's crash handler are outside that sum. These measurements
describe a small local fixture on one host.

## Recorded and offline coverage

All 17 existing HTTP regression corpus cases passed at the measured baseline.
The recorded browser replay uses the [Images Festival archive fragment](../../internal/scraper/testdata/browser-evaluation/README.md).
It exercises a real Tier 2 source's empty structure. A populated live Tier 2
recording was unavailable from the sampled sites. The replay also renders
The Rex's populated HTTP corpus capture through Tier 2 as a DOM parity
control. That source normally uses Tier 1. Massey Hall returned HTTP 403, History
Toronto returned HTTP 429, the Toronto Symphony Orchestra response contained
an unpopulated client template, and Electric Island returned HTTP 404.

## Compatibility and recommendation

- Both candidates extracted the same two delayed DOM events at concurrency
  two. Both produced the expected events from the load-more and next-page
  fixtures and returned a context cancellation from an in-flight navigation.
  The Chromium launcher removed its owned user-data directory. The
  evaluation adapter explicitly reaped the BloodBrowser server process.
- BloodBrowser captured the configured local API response and excluded a
  parallel nonmatching response. Local counters confirmed both requests
  occurred. Togather's Go-side robots and scheme checks rejected the
  disallowed inputs before the browser launch path.
- The detail guard reached both local redirecting documents on BloodBrowser.
  Navigation failed and neither redirect destination received a request.
  These observations exercise the document request guard. They do not
  independently verify the effect of service-worker bypass.
- The cross-origin popup control did not observe the click handler's marker
  on BloodBrowser. The reviewer independently observed that the handler
  continued after a same-origin popup and stopped at the cross-origin popup. Chromium's existing end-to-end detail test rendered the
  fixture and kept the popup destination request count at zero. The
  Togather popup setting is applied through the Chromium launcher, so the
  native CDP comparison does not establish an equivalent BloodBrowser policy.

Keep Chromium as the Tier 2 backend. The local measurements justify
revisiting BloodBrowser if its popup behavior can be verified with a
working control and populated Tier 2 recordings show parity. An optional
backend would also need an explicit packaging and lifecycle design for
the native CDP process. This evaluation adds no runtime backend or
deployment changes.
