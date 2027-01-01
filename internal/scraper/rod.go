package scraper

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
	"github.com/go-rod/stealth"
	"github.com/rs/zerolog"
)

const (
	rodDefaultTimeout     = 30 * time.Second
	rodDefaultWaitTimeout = 10 * time.Second
	rodDefaultRateLimit   = time.Second
	rodCloseTimeout       = 5 * time.Second  // bound graceful browser shutdown
	rodExitTimeout        = 5 * time.Second  // bound waiting for launcher exit
	rodTimeoutOverhead    = 30 * time.Second // overhead for browser launch, navigation, extraction per page
	rodUserAgent          = ScraperUserAgent // reuse from jsonld.go
)

// rodHardTimeout calculates the hard context timeout for a Rod scrape operation.
// It accommodates the configured wait timeout plus overhead for browser launch,
// navigation, and extraction. For multi-page scrapes, the per-page wait time
// is multiplied by the number of pages.
func rodHardTimeout(config SourceConfig) time.Duration {
	waitTimeout := rodDefaultWaitTimeout
	if config.Headless.WaitTimeoutMs > 0 {
		waitTimeout = time.Duration(config.Headless.WaitTimeoutMs) * time.Millisecond
	}

	pages := 1
	if config.MaxPages > 1 {
		pages = config.MaxPages
	} else if config.MaxPages <= 0 && config.Selectors.LoadMore != nil {
		// Match the default page limit used by scrapePages and collectLoadMore.
		pages = 10
	}

	rateLimit := rodDefaultRateLimit
	if config.Headless.RateLimitMs > 0 {
		rateLimit = time.Duration(config.Headless.RateLimitMs) * time.Millisecond
	}

	// Per-page budget: wait timeout + rate limit between pages.
	perPage := waitTimeout + rateLimit
	total := perPage*time.Duration(pages) + rodTimeoutOverhead
	if lm := config.Selectors.LoadMore; lm != nil && lm.ExpandButton != "" && lm.MaxEvents > 0 {
		total += waitTimeout * time.Duration(lm.MaxEvents)
	}

	// Never go below the default timeout.
	if total < rodDefaultTimeout {
		return rodDefaultTimeout
	}
	return total
}

// ErrHeadlessDisabled is returned when SCRAPER_HEADLESS_ENABLED is false.
var ErrHeadlessDisabled = fmt.Errorf("headless scraping is disabled (set SCRAPER_HEADLESS_ENABLED=true)")

// RodExtractor performs Tier 2 JS-rendered scraping using go-rod (Chromium).
type RodExtractor struct {
	logger      zerolog.Logger
	maxConc     int           // max concurrent browser sessions
	sem         chan struct{} // semaphore
	chromePath  string        // override SCRAPER_CHROME_PATH; "" = download-on-demand
	headlessEnv bool          // mirrors SCRAPER_HEADLESS_ENABLED env var
	blocklist   []*net.IPNet  // SSRF blocklist; nil = use package-level blockedCIDRs default; empty (non-nil) = allow all
}

// NewRodExtractor returns a RodExtractor with the given max concurrency.
// chromePath overrides the Chromium binary path; "" = Rod download-on-demand.
// headlessEnabled must be true for ScrapeWithBrowser to proceed; when false,
// all calls return ErrHeadlessDisabled.
func NewRodExtractor(logger zerolog.Logger, maxConc int, chromePath string, headlessEnabled bool, opts ...RodOption) *RodExtractor {
	if maxConc <= 0 {
		maxConc = 2
	}
	e := &RodExtractor{
		logger:      logger,
		maxConc:     maxConc,
		sem:         make(chan struct{}, maxConc),
		chromePath:  chromePath,
		headlessEnv: headlessEnabled,
	}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// RodOption configures a RodExtractor. Pass to NewRodExtractor.
type RodOption func(*RodExtractor)

// DateSelectorProbe records what a single date_selector found in one event
// container. Used by quality diagnostics to give the scraper-worker agent
// visibility into why a selector failed.
type DateSelectorProbe struct {
	Selector string // the CSS selector
	Matched  bool   // did goquery find any element?
	Text     string // trimmed text content (empty if not matched or empty element)
}

// WithBlocklist overrides the default SSRF blocklist. Pass a non-nil empty
// slice to disable blocking (useful in tests against httptest on 127.0.0.1).
func WithBlocklist(bl []*net.IPNet) RodOption {
	return func(e *RodExtractor) { e.blocklist = bl }
}

// RodExtractorFromEnv reads SCRAPER_HEADLESS_ENABLED and SCRAPER_CHROME_PATH
// env vars and constructs a default RodExtractor (maxConc=2).
func RodExtractorFromEnv(logger zerolog.Logger) *RodExtractor {
	headlessEnabled := os.Getenv("SCRAPER_HEADLESS_ENABLED") == "true"
	chromePath := os.Getenv("SCRAPER_CHROME_PATH")
	return NewRodExtractor(logger, 2, chromePath, headlessEnabled)
}

// ScrapeWithBrowser renders config.URL in a headless Chromium browser,
// waits for config.Headless.WaitSelector (defaulting to "body"), extracts
// events using config.Selectors (Colly-compatible CSS selectors applied
// against the rendered DOM), and handles JS-pagination via PaginationBtn.
//
// Returns RawEvents suitable for the existing NormalizeRawEvent pipeline,
// and DateSelectorProbes from the first page for quality diagnostics.
func (e *RodExtractor) ScrapeWithBrowser(ctx context.Context, config SourceConfig) ([]RawEvent, []DateSelectorProbe, error) {
	if !e.headlessEnv {
		return nil, nil, ErrHeadlessDisabled
	}

	// Robots.txt check — reuse existing helper.
	// Also checked internally by RodExtractor; early check here provides clearer UX.
	robotsClient := robotsClientFrom(&http.Client{Timeout: fetchTimeout})
	allowed, robotsErr := RobotsAllowed(ctx, config.URL, ScraperUserAgent, robotsClient)
	if robotsErr != nil {
		e.logger.Warn().Err(robotsErr).Str("url", config.URL).Msg("rod: robots.txt check failed, proceeding as allowed")
	} else if !allowed {
		return nil, nil, fmt.Errorf("rod: scraping disallowed by robots.txt for %q", config.URL)
	}

	// Acquire semaphore.
	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}

	return e.scrapePages(ctx, config)
}

// launchBrowser builds a Rod launcher, launches the browser, and returns the
// connected *rod.Browser with ctx bound (so cancellation is respected) and a
// cleanup func that must be deferred by the caller. The browser's context is
// set to ctx so all page operations inherit the same deadline/cancellation.
//
// Design note — one browser process per scrape call (no persistent pool):
// Each ScrapeWithBrowser / RenderHTML call launches a fresh Chromium process
// and closes it when done. This is intentional: it provides strong isolation
// between scrape operations (no shared cookies, cache, or session state), avoids
// the need for browser-level cleanup or crash-recovery logic, and keeps memory
// bounded (a crashed browser never affects subsequent calls). The concurrency
// semaphore (maxConc) limits simultaneous launches, so the startup cost (~300ms)
// is acceptable for background scraping where throughput matters more than
// per-call latency. If cold-start latency becomes a bottleneck (e.g. interactive
// use, high-frequency scheduled scrapes), replace with a long-lived browser pool
// and open a new page per call instead.
func (e *RodExtractor) launchBrowser(ctx context.Context) (*rod.Browser, func(), error) {
	return e.launchBrowserWithPopupPolicy(ctx, false)
}

func (e *RodExtractor) launchBrowserWithPopupPolicy(ctx context.Context, blockPopups bool) (*rod.Browser, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	l := launcher.New().
		Context(ctx).
		RemoteDebuggingPort(0).
		Headless(true).
		Set("no-sandbox", "").
		Set("disable-dev-shm-usage", "")
	if blockPopups {
		l.Delete("disable-popup-blocking")
	}

	if e.chromePath != "" {
		l = l.Bin(e.chromePath)
	}

	// Give every scrape its own profile, including when Rod defaults specify
	// a shared directory. Never launch without an owned profile to clean up.
	tmpDir, err := os.MkdirTemp("", "rod-userdata-*")
	if err != nil {
		return nil, nil, fmt.Errorf("rod: creating user-data dir: %w", err)
	}
	l = l.UserDataDir(tmpDir)

	u, launchErr := l.Launch()
	// Capture the process handle as soon as Rod reports a launched PID. On
	// Linux os.Process uses pidfds where supported, so shutdown can target
	// this process even if its numeric PID is later recycled.
	var process *os.Process
	if l.PID() != 0 {
		process, err = os.FindProcess(l.PID())
		if err != nil {
			e.logger.Debug().Err(err).Msg("rod: could not open browser process handle")
		} else if (launchErr != nil || runtime.GOOS == "linux") && !ownsBrowserProfile(l.PID(), tmpDir) {
			// A browser may exit immediately after launch; Rod may also
			// have killed and reaped it before reporting a launch error.
			// On Linux confirm the process still owns this unique profile.
			// Without procfs, do not signal a PID from a failed launch.
			_ = process.Release()
			process = nil
		}
	}
	if launchErr != nil {
		if l.PID() == 0 {
			// No browser was started. Launcher.Cleanup would wait on an
			// exit channel that may never close in this case.
			_ = os.RemoveAll(tmpDir)
		} else {
			e.closeBrowser(l, nil, process)
		}
		return nil, nil, fmt.Errorf("rod: failed to launch browser: %w", launchErr)
	}

	browser := rod.New().ControlURL(u).Context(ctx)
	if connectErr := browser.Connect(); connectErr != nil {
		e.closeBrowser(l, nil, process)
		return nil, nil, fmt.Errorf("rod: failed to connect to browser: %w", connectErr)
	}

	return browser, func() { e.closeBrowser(l, browser, process) }, nil
}

// ownsBrowserProfile verifies a Linux process belongs to this launch. On
// platforms without procfs a failed launch is left to Rod's existing waiter
// rather than risk signalling a recycled PID.
func ownsBrowserProfile(pid int, profile string) bool {
	args, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	return slices.Contains(strings.Split(string(args), "\x00"), "--user-data-dir="+profile)
}

// closeBrowser waits for Rod's own process waiter before removing the profile.
// The launcher's Cleanup waits for the launched command (the leakless guard
// on supported platforms) and removes the owned user-data directory.
func (e *RodExtractor) closeBrowser(l *launcher.Launcher, browser *rod.Browser, process *os.Process) {
	if process != nil {
		defer func() { _ = process.Release() }()
	}

	done := make(chan struct{})
	go func() {
		l.Cleanup()
		close(done)
	}()

	if browser != nil {
		// A scrape may have exhausted its own deadline. Browser.Close still
		// needs a live context to send the browser-level CDP shutdown command.
		ctx, cancel := context.WithTimeout(context.Background(), rodCloseTimeout)
		if closeErr := browser.Context(ctx).Close(); closeErr != nil {
			e.logger.Debug().Err(closeErr).Msg("rod: browser close error")
		}
		cancel()
		select {
		case <-done:
			return
		case <-time.After(rodExitTimeout):
		}
	}

	// A failed connection or stalled shutdown has no usable CDP connection.
	// Terminate the known browser process and allow Rod to wait for it. The
	// Docker init process reaps any exited orphaned Chromium descendants.
	// Do not signal a numeric process group after the owned browser exits;
	// that group ID may have been recycled. Descendants that survive root
	// termination will require container shutdown to clear them.
	select {
	case <-done:
		return
	default:
	}
	if process != nil {
		if killErr := process.Kill(); killErr != nil {
			e.logger.Debug().Err(killErr).Msg("rod: browser termination error")
		}
	}
	select {
	case <-done:
	case <-time.After(rodExitTimeout):
		e.logger.Warn().Int("pid", l.PID()).Msg("rod: timed out waiting for browser exit")
	}
}

// scrapePages performs the actual browser-based scraping across potentially
// multiple pages. Called after the semaphore is acquired.
func (e *RodExtractor) scrapePages(ctx context.Context, config SourceConfig) ([]RawEvent, []DateSelectorProbe, error) {
	// Apply a hard timeout for the entire scrape operation, accommodating the
	// configured wait timeout and page count.
	ctx, cancel := context.WithTimeout(ctx, rodHardTimeout(config))
	defer cancel()

	browser, cleanup, err := e.launchBrowser(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()

	// Resolve settings with defaults.
	waitSelector := config.Headless.WaitSelector
	if waitSelector == "" {
		waitSelector = "body"
	}

	waitTimeout := rodDefaultWaitTimeout
	if config.Headless.WaitTimeoutMs > 0 {
		waitTimeout = time.Duration(config.Headless.WaitTimeoutMs) * time.Millisecond
	}

	rateLimit := rodDefaultRateLimit
	if config.Headless.RateLimitMs > 0 {
		rateLimit = time.Duration(config.Headless.RateLimitMs) * time.Millisecond
	}

	maxPages := config.MaxPages
	if maxPages <= 0 {
		maxPages = 10
	}

	pageURL := config.URL
	var events []RawEvent
	var firstProbes []DateSelectorProbe

	for pageNum := 0; pageNum < maxPages; pageNum++ {
		// Rate limiting: delay between page loads (skip on first page).
		if pageNum > 0 {
			select {
			case <-ctx.Done():
				return events, firstProbes, nil
			case <-time.After(rateLimit):
			}
		}

		pageEvents, pageProbes, nextURL, pageErr := e.scrapeSinglePage(ctx, browser, config, pageURL, waitSelector, waitTimeout)
		if pageErr != nil {
			e.logger.Warn().
				Err(pageErr).
				Str("source", config.Name).
				Str("url", pageURL).
				Int("page", pageNum+1).
				Msg("rod: error scraping page, stopping pagination")
			// Propagate the error so callers can distinguish failures from zero-result scrapes.
			return events, firstProbes, pageErr
		}

		// Capture probes from the first page only.
		if pageNum == 0 {
			firstProbes = pageProbes
		}

		events = append(events, pageEvents...)
		e.logger.Debug().
			Str("source", config.Name).
			Str("url", pageURL).
			Int("page", pageNum+1).
			Int("events", len(pageEvents)).
			Msg("rod: scraped page")

		// Pagination: only continue if we have a pagination button config and a next URL.
		if nextURL == "" {
			break
		}
		pageURL = nextURL
	}

	return events, firstProbes, nil
}

// scrapeSinglePage opens a page, navigates to pageURL, waits for waitSelector,
// extracts events using CSS selectors, and optionally clicks a pagination button.
// Returns the events found, DateSelectorProbes from the first container, the
// next page URL (if pagination clicked), and any error.
func (e *RodExtractor) scrapeSinglePage(
	ctx context.Context,
	browser *rod.Browser,
	config SourceConfig,
	pageURL string,
	waitSelector string,
	waitTimeout time.Duration,
) (events []RawEvent, probes []DateSelectorProbe, nextURL string, retErr error) {
	// Validate the navigation URL to prevent SSRF via non-http(s) schemes.
	if err := validateNavigationURL(pageURL, e.effectiveBlocklist()); err != nil {
		return nil, nil, "", err
	}

	var page *rod.Page
	var err error
	if config.Headless.Undetected {
		page, err = stealth.Page(browser)
	} else {
		page, err = browser.Page(proto.TargetCreateTarget{})
	}
	if err != nil {
		return nil, nil, "", fmt.Errorf("rod: failed to open new page: %w", err)
	}
	defer func() {
		if closeErr := page.Close(); closeErr != nil {
			e.logger.Debug().Err(closeErr).Msg("rod: page close error")
		}
	}()

	// Capture screenshot on failure for debugging.
	defer func() {
		if retErr != nil {
			e.captureScreenshot(page, config.Name)
		}
	}()

	// Set page timeout.
	pageTimeout := rodDefaultTimeout
	if config.Selectors.LoadMore != nil {
		// Unlike URL pagination, every click uses the same page and its timer.
		// Budget for all configured waits; the scrape context remains the cap.
		pageTimeout = rodHardTimeout(config)
	}
	page = page.Timeout(pageTimeout)

	// Override the browser's default user-agent with the scraper UA.
	if err := page.SetUserAgent(&proto.NetworkSetUserAgentOverride{
		UserAgent: rodUserAgent,
	}); err != nil {
		e.logger.Warn().Err(err).Str("source", config.Name).Msg("rod: failed to set user agent")
	}

	// Apply extra headers if configured.
	if len(config.Headless.Headers) > 0 {
		headers := make([]string, 0, len(config.Headless.Headers)*2)
		for k, v := range config.Headless.Headers {
			headers = append(headers, k, v)
		}
		if _, err := page.SetExtraHeaders(headers); err != nil {
			e.logger.Warn().Err(err).Str("source", config.Name).Msg("rod: failed to set extra headers")
		}
	}

	// Set up network intercept BEFORE navigation so we capture all matching requests.
	var interceptedBodies []string
	var interceptMu sync.Mutex
	var interceptRouter *rod.HijackRouter
	if ic := config.Headless.Intercept; ic != nil {
		re, reErr := regexp.Compile(ic.URLPattern)
		if reErr != nil {
			// Should not happen after config validation, but be defensive.
			e.logger.Warn().Err(reErr).Str("source", config.Name).Str("url_pattern", ic.URLPattern).Msg("rod: intercept url_pattern is invalid regex, skipping intercept")
		} else {
			interceptRouter = page.HijackRequests()
			if addErr := interceptRouter.Add("*", "", func(ctx *rod.Hijack) {
				reqURL := ctx.Request.URL().String()
				if !re.MatchString(reqURL) {
					ctx.ContinueRequest(&proto.FetchContinueRequest{})
					return
				}
				// Load the full response so we can read the body.
				// Use LoadResponse (not MustLoadResponse) to avoid panicking on
				// transient network errors (DNS failure, timeout, connection refused).
				if loadErr := ctx.LoadResponse(http.DefaultClient, true); loadErr != nil {
					e.logger.Debug().Err(loadErr).
						Str("source", config.Name).
						Str("url", reqURL).
						Msg("rod: intercept failed to load response, skipping")
					ctx.ContinueRequest(&proto.FetchContinueRequest{})
					return
				}
				body := ctx.Response.Body()
				if ic.CacheEndpoint {
					e.logger.Info().
						Str("source", config.Name).
						Str("intercepted_url", reqURL).
						Msg("rod: intercept captured API endpoint (cache_endpoint=true)")
				}
				interceptMu.Lock()
				interceptedBodies = append(interceptedBodies, body)
				interceptMu.Unlock()
			}); addErr != nil {
				e.logger.Warn().Err(addErr).Str("source", config.Name).Msg("rod: intercept router.Add failed, skipping intercept")
				interceptRouter = nil
			}
			if interceptRouter != nil {
				go interceptRouter.Run()
				defer func() {
					if stopErr := interceptRouter.Stop(); stopErr != nil {
						e.logger.Debug().Err(stopErr).Str("source", config.Name).Msg("rod: intercept router stop error")
					}
				}()
			}
		}
	}

	// Navigate to the page.
	if err := page.Navigate(pageURL); err != nil {
		return nil, nil, "", fmt.Errorf("rod: navigate to %q: %w", pageURL, err)
	}

	// Wait for the target selector to appear.
	waitErr := page.Timeout(waitTimeout).WaitElementsMoreThan(waitSelector, 0)
	if waitErr != nil {
		// Soft failure: log and attempt extraction anyway (selector may still be absent
		// for sites that progressively render content).
		e.logger.Warn().
			Err(waitErr).
			Str("source", config.Name).
			Str("selector", waitSelector).
			Msg("rod: wait selector timed out, attempting extraction anyway")
	}

	// Optionally wait for in-flight XHR/fetch requests to settle before
	// extracting HTML. The idle window is 500 ms (no new requests for 500 ms).
	// This is the key fix for async widget embeds (eventscalendar.co etc.) that
	// populate the DOM after the initial selector is present.
	if config.Headless.WaitNetworkIdle {
		waitIdle := page.Timeout(waitTimeout).WaitRequestIdle(500*time.Millisecond, nil, nil, nil)
		waitIdle()
	}

	// Extract rendered HTML.
	html, err := page.HTML()
	if err != nil {
		return nil, nil, "", fmt.Errorf("rod: getting HTML from %q: %w", pageURL, err)
	}

	// If iframe extraction is configured, navigate into the iframe's execution
	// context and extract HTML from there instead of the parent page.
	if config.Headless.Iframe != nil {
		iframeHTML, iframeErr := e.extractIframeHTML(page, config)
		if iframeErr != nil {
			e.logger.Warn().Err(iframeErr).
				Str("source", config.Name).
				Str("iframe_selector", config.Headless.Iframe.Selector).
				Msg("rod: iframe extraction failed, falling back to parent HTML")
		} else {
			html = iframeHTML
		}
	}

	// Extract events from rendered HTML using goquery + selectors.
	pageEvents, pageProbes, extractErr := extractEventsFromHTML(html, config, pageURL)
	if extractErr != nil && (config.Selectors.LoadMore == nil || config.Selectors.LoadMore.ExpandButton == "") {
		logLevel := e.logger.Warn()
		if strings.Contains(extractErr.Error(), "FATAL") {
			logLevel = e.logger.Error()
		}
		logLevel.Err(extractErr).Str("source", config.Name).Msg("rod: event extraction diagnostic")
	}

	if config.Selectors.LoadMore != nil {
		pageEvents, err = e.collectLoadMore(ctx, page, config, pageURL, pageEvents, waitTimeout)
		if err != nil {
			return pageEvents, pageProbes, "", err
		}
		if config.Selectors.LoadMore.ExpandButton != "" {
			pageEvents, pageProbes, err = e.extractExpandedCards(ctx, page, config, pageURL, waitTimeout)
			if err != nil {
				return nil, pageProbes, "", err
			}
		}
		return pageEvents, pageProbes, "", nil
	}

	// If intercept is configured, parse captured JSON responses and merge events.
	if ic := config.Headless.Intercept; ic != nil {
		interceptMu.Lock()
		bodies := make([]string, len(interceptedBodies))
		copy(bodies, interceptedBodies)
		interceptMu.Unlock()

		for _, body := range bodies {
			interceptEvents := e.parseInterceptedBody(body, ic, config.Name)
			pageEvents = append(pageEvents, interceptEvents...)
		}
	}

	// Handle JS pagination: click a "next page" button if configured.
	if config.Headless.PaginationBtn != "" {
		btnEl, findErr := page.Timeout(3 * time.Second).Element(config.Headless.PaginationBtn)
		if findErr == nil && btnEl != nil {
			// Try to read href before clicking (for <a> elements).
			href, _ := btnEl.Attribute("href")

			if clickErr := btnEl.Click(proto.InputMouseButtonLeft, 1); clickErr != nil {
				e.logger.Debug().Err(clickErr).Str("source", config.Name).Msg("rod: pagination button click failed")
			} else {
				// Resolve the next URL.
				if href != nil && *href != "" && !strings.HasPrefix(*href, "javascript:") {
					nextURL = resolveURL(pageURL, *href)
				} else {
					// Button click may trigger navigation — get current URL.
					if curURL, urlErr := page.Eval(`() => window.location.href`); urlErr == nil {
						candidate := curURL.Value.String()
						if candidate != pageURL {
							nextURL = candidate
						}
					}
				}
			}
		}
	}

	return pageEvents, pageProbes, nextURL, nil
}

// extractExpandedCards opens each bounded card individually and reads its
// expanded content before closing it. Fail rather than emit incomplete dates.
func (e *RodExtractor) extractExpandedCards(ctx context.Context, page *rod.Page, config SourceConfig, pageURL string, wait time.Duration) ([]RawEvent, []DateSelectorProbe, error) {
	lm := config.Selectors.LoadMore
	cards, err := page.Elements(config.Selectors.EventList)
	if err != nil {
		return nil, nil, fmt.Errorf("rod: find cards to expand: %w", err)
	}
	var events []RawEvent
	var firstProbes []DateSelectorProbe
	seen := make(map[string]bool)
	for i := 0; i < len(cards) && i < lm.MaxEvents; i++ {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		// Reacquire the card because expanding a React widget may replace nodes.
		cards, err = page.Elements(config.Selectors.EventList)
		if err != nil {
			return nil, nil, fmt.Errorf("rod: find cards while expanding: %w", err)
		}
		if i >= len(cards) {
			return nil, nil, fmt.Errorf("rod: cards changed while expanding card %d", i+1)
		}
		card := cards[i]
		button, err := card.Timeout(wait).Element(lm.ExpandButton)
		if err != nil {
			return nil, nil, fmt.Errorf("rod: find expand button on card %d: %w", i+1, err)
		}
		// The publisher's cookie banner can obscure cards from mouse clicks;
		// invoking the configured button directly still runs its normal handler.
		if _, err = button.Eval(`function() { this.click() }`); err != nil {
			return nil, nil, fmt.Errorf("rod: expand card %d: %w", i+1, err)
		}
		deadline := time.NewTimer(wait)
		ticker := time.NewTicker(100 * time.Millisecond)
		ready := false
		for !ready {
			matches, findErr := card.Elements(lm.ExpandWaitSelector)
			if findErr != nil {
				ticker.Stop()
				deadline.Stop()
				return nil, nil, fmt.Errorf("rod: inspect expanded card %d: %w", i+1, findErr)
			}
			ready = len(matches) > 0
			if ready {
				break
			}
			select {
			case <-ctx.Done():
				ticker.Stop()
				deadline.Stop()
				return nil, nil, ctx.Err()
			case <-deadline.C:
				ticker.Stop()
				return nil, nil, fmt.Errorf("rod: wait for expanded card %d: timed out", i+1)
			case <-ticker.C:
			}
		}
		ticker.Stop()
		deadline.Stop()
		html, err := card.HTML()
		if err != nil {
			return nil, nil, fmt.Errorf("rod: read expanded card %d: %w", i+1, err)
		}
		clone := config
		clone.Selectors.EventList = ".togather-expanded-card"
		batch, probes, extractErr := extractEventsFromHTML(`<div class="togather-expanded-card">`+html+`</div>`, clone, pageURL)
		if extractErr != nil || len(batch) != 1 {
			return nil, nil, fmt.Errorf("rod: extract expanded card %d: %v", i+1, extractErr)
		}
		if i == 0 {
			firstProbes = probes
		}
		key, _ := json.Marshal(batch[0])
		if !seen[string(key)] {
			events = append(events, batch[0])
			seen[string(key)] = true
		}
		if lm.ExpandCloseButton != "" {
			closeButton, err := card.Timeout(wait).Element(lm.ExpandCloseButton)
			if err != nil {
				return nil, nil, fmt.Errorf("rod: find close button on card %d: %w", i+1, err)
			}
			if _, err := closeButton.Eval(`function() { this.click() }`); err != nil {
				return nil, nil, fmt.Errorf("rod: close card %d: %w", i+1, err)
			}
		}
	}
	return events, firstProbes, nil
}

// collectLoadMore keeps the same page alive while a site appends cards. The
// page limit includes the initial listing; the event limit applies to distinct
// extracted cards. A click that adds no distinct cards ends pagination.
func (e *RodExtractor) collectLoadMore(ctx context.Context, page *rod.Page, config SourceConfig, pageURL string, initial []RawEvent, wait time.Duration) ([]RawEvent, error) {
	limit := config.Selectors.LoadMore.MaxEvents
	maxPages := config.MaxPages
	if maxPages <= 0 {
		maxPages = 10
	}
	seen := make(map[string]bool)
	var events []RawEvent
	add := func(batch []RawEvent) {
		for _, event := range batch {
			// Include all extracted fields so separate occurrences sharing a URL
			// remain distinct and exact repeated cards are discarded.
			key, _ := json.Marshal(event)
			if !seen[string(key)] && len(events) < limit {
				seen[string(key)] = true
				events = append(events, event)
			}
		}
	}
	add(initial)
	for n := 1; n < maxPages && len(events) < limit; n++ {
		if err := ctx.Err(); err != nil {
			return events, err
		}
		button, err := page.Timeout(250 * time.Millisecond).Element(config.Headless.PaginationBtn)
		if err != nil {
			if ctx.Err() != nil {
				return events, ctx.Err()
			}
			e.logger.Debug().Err(err).Str("source", config.Name).Msg("rod: load more button not found")
			break
		}
		disabled, err := button.Attribute("disabled")
		if err != nil {
			return events, fmt.Errorf("rod: inspect load more button: %w", err)
		}
		ariaDisabled, err := button.Attribute("aria-disabled")
		if err != nil {
			return events, fmt.Errorf("rod: inspect load more button: %w", err)
		}
		if disabled != nil || (ariaDisabled != nil && strings.EqualFold(*ariaDisabled, "true")) {
			e.logger.Debug().Str("source", config.Name).Msg("rod: load more button disabled")
			break
		}
		if err := button.Click(proto.InputMouseButtonLeft, 1); err != nil {
			if ctx.Err() != nil {
				return events, ctx.Err()
			}
			e.logger.Debug().Err(err).Str("source", config.Name).Msg("rod: load more click failed")
			break
		}
		e.logger.Debug().Str("source", config.Name).Int("events", len(events)).Msg("rod: clicked load more")
		before := len(events)
		deadline := time.NewTimer(wait)
		ticker := time.NewTicker(100 * time.Millisecond)
		grew := false
		var lastExtractErr error
		lastBatchSize := 0
		for !grew {
			select {
			case <-ctx.Done():
				ticker.Stop()
				deadline.Stop()
				return events, ctx.Err()
			case <-deadline.C:
				ticker.Stop()
				e.logger.Debug().Str("source", config.Name).Int("events", len(events)).Int("extracted", lastBatchSize).Msg("rod: load more produced no new cards")
				if lastExtractErr != nil && config.Selectors.LoadMore.ExpandButton == "" {
					e.logger.Warn().Err(lastExtractErr).Str("source", config.Name).Msg("rod: load more extraction diagnostic")
				}
				return events, nil
			case <-ticker.C:
				html, err := page.HTML()
				if err != nil {
					ticker.Stop()
					deadline.Stop()
					return events, fmt.Errorf("rod: read load more page: %w", err)
				}
				batch, _, extractErr := extractEventsFromHTML(html, config, pageURL)
				lastExtractErr = extractErr
				lastBatchSize = len(batch)
				add(batch)
				grew = len(events) > before
				if grew {
					e.logger.Debug().Str("source", config.Name).Int("events", len(events)).Msg("rod: load more added cards")
				}
			}
		}
		ticker.Stop()
		deadline.Stop()
		if n+1 < maxPages && len(events) < limit {
			delay := rodDefaultRateLimit
			if config.Headless.RateLimitMs > 0 {
				delay = time.Duration(config.Headless.RateLimitMs) * time.Millisecond
			}
			select {
			case <-ctx.Done():
				return events, ctx.Err()
			case <-time.After(delay):
			}
		}
	}
	return events, nil
}

// captureScreenshot saves a PNG screenshot to the OS temp dir for debugging.
func (e *RodExtractor) captureScreenshot(page *rod.Page, sourceName string) {
	ts := time.Now().Unix()
	path := filepath.Clean(fmt.Sprintf("%s/rod-screenshot-%s-%d.png", os.TempDir(), sanitizeName(sourceName), ts))
	if data, err := page.Screenshot(false, nil); err == nil {
		if writeErr := os.WriteFile(path, data, 0o644); writeErr == nil {
			e.logger.Info().Str("path", path).Msg("rod: failure screenshot saved")
		}
	}
}

// saveScreenshot saves a PNG screenshot to a user-specified path. Used by
// diagnostic CLI flags (e.g. scrape capture --screenshot). Errors are non-fatal:
// a warning is logged but the caller's render continues.
func (e *RodExtractor) saveScreenshot(page *rod.Page, path string) {
	if path == "" {
		return
	}
	path = filepath.Clean(path)
	data, err := page.Screenshot(false, nil)
	if err != nil {
		e.logger.Warn().Err(err).Str("path", path).Msg("rod: screenshot capture failed")
		return
	}
	if writeErr := os.WriteFile(path, data, 0o644); writeErr != nil {
		e.logger.Warn().Err(writeErr).Str("path", path).Msg("rod: failed to write screenshot")
		return
	}
	e.logger.Info().Str("path", path).Msg("rod: screenshot saved")
}

// parseInterceptedBody parses a captured JSON response body using the
// InterceptConfig and returns the mapped RawEvents. Returns nil on parse error
// (non-fatal; the caller already has the DOM events as a fallback).
func (e *RodExtractor) parseInterceptedBody(body string, ic *InterceptConfig, sourceName string) []RawEvent {
	if body == "" {
		return nil
	}

	// Decode the top-level JSON object.
	var root map[string]any
	if err := json.Unmarshal([]byte(body), &root); err != nil {
		e.logger.Warn().Err(err).Str("source", sourceName).Msg("rod: intercept: failed to decode JSON response body")
		return nil
	}

	// Navigate to the results array using dot-notation ResultsPath.
	segments := strings.Split(ic.ResultsPath, ".")
	current := root
	for _, seg := range segments[:len(segments)-1] {
		next, ok := current[seg]
		if !ok {
			e.logger.Warn().Str("source", sourceName).Str("results_path", ic.ResultsPath).Str("missing_segment", seg).Msg("rod: intercept: results_path segment not found in JSON")
			return nil
		}
		nested, ok := next.(map[string]any)
		if !ok {
			e.logger.Warn().Str("source", sourceName).Str("results_path", ic.ResultsPath).Str("segment", seg).Msg("rod: intercept: results_path segment is not an object")
			return nil
		}
		current = nested
	}

	leaf := segments[len(segments)-1]
	raw, ok := current[leaf]
	if !ok {
		e.logger.Debug().Str("source", sourceName).Str("results_path", ic.ResultsPath).Msg("rod: intercept: results_path leaf not found — empty response")
		return nil
	}

	// The leaf should be an array of objects.
	items, ok := raw.([]any)
	if !ok {
		e.logger.Warn().Str("source", sourceName).Str("results_path", ic.ResultsPath).Msg("rod: intercept: results_path does not resolve to an array")
		return nil
	}

	// Pre-parse the field_map resolver (shared with the REST extractor).
	// Intercept field_map values are plain dot-notation paths; an invalid
	// template (unexpected) degrades to plain-key resolution.
	resolver, err := newFieldMapResolver(ic.FieldMap)
	if err != nil {
		e.logger.Warn().Err(err).Str("source", sourceName).Msg("rod: intercept: invalid field_map template — treating as plain keys")
		resolver = &fieldMapResolver{fieldMap: ic.FieldMap}
	}

	events := make([]RawEvent, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		// Reuse the REST field-mapping helper (same package); pass nil urlTmpl
		// since intercept does not support URL templates.
		ev := mapRESTItemToRawEvent(m, resolver, nil, e.logger)
		if name := decodeEventText(ev.Name); name != ev.Name {
			ev.originalName = ev.Name
			ev.Name = name
		}
		ev.Description = decodeEventText(ev.Description)
		events = append(events, ev)
	}

	return events
}

// extractIframeHTML navigates into a cross-origin iframe and extracts its rendered HTML.
// It uses Rod's CDP frame navigation to enter the iframe's execution context.
func (e *RodExtractor) extractIframeHTML(page *rod.Page, config SourceConfig) (string, error) {
	iframeCfg := config.Headless.Iframe

	// Find the iframe element in the parent page.
	el, err := page.Timeout(5 * time.Second).Element(iframeCfg.Selector)
	if err != nil {
		return "", fmt.Errorf("iframe element %q not found: %w", iframeCfg.Selector, err)
	}

	// Enter the iframe's execution context. Rod's Element.Frame() returns a
	// *Page representing the frame, which supports the same API as any page.
	// The frame page shares the parent page's browser lifecycle — closing the
	// parent page cleans up all child frames, so we do NOT defer frame.Close().
	// Adding an explicit frame.Close() would cause double-free issues.
	// See: https://pkg.go.dev/github.com/go-rod/rod#Element.Frame
	frame, err := el.Frame()
	if err != nil {
		return "", fmt.Errorf("entering iframe frame context: %w", err)
	}

	// Wait for the target content inside the iframe.
	iframeTimeout := time.Duration(iframeCfg.WaitTimeoutMs) * time.Millisecond
	if iframeTimeout == 0 {
		iframeTimeout = 10 * time.Second
	}
	waitErr := frame.Timeout(iframeTimeout).WaitElementsMoreThan(iframeCfg.WaitSelector, 0)
	if waitErr != nil {
		e.logger.Warn().
			Err(waitErr).
			Str("source", config.Name).
			Str("iframe_wait_selector", iframeCfg.WaitSelector).
			Msg("rod: iframe wait selector timed out, attempting extraction anyway")
	}

	// Extract rendered HTML from the iframe.
	html, err := frame.HTML()
	if err != nil {
		return "", fmt.Errorf("extracting iframe HTML: %w", err)
	}

	return html, nil
}

// extractEventsFromHTML parses an HTML string with goquery and applies the
// CSS selectors from config to collect RawEvents. pageURL is used to resolve
// relative URLs (href/src attributes). Returns an error if config.Selectors.EventList
// is empty — callers should ensure the config is validated before calling.
//
// DateSelectorProbes are captured from the FIRST event container only and
// record what each date_selector found (or failed to find) for quality diagnostics.
func extractEventsFromHTML(html string, config SourceConfig, pageURL string) ([]RawEvent, []DateSelectorProbe, error) {
	if config.Selectors.EventList == "" {
		return nil, nil, fmt.Errorf("rod: extractEventsFromHTML: selectors.event_list is required but empty (source %q)", config.Name)
	}

	locationPattern, err := compileLocationPattern(config.Selectors)
	if err != nil {
		return nil, nil, err
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, nil, fmt.Errorf("rod: parsing HTML: %w", err)
	}

	var events []RawEvent
	var firstProbes []DateSelectorProbe

	// Per-field miss counters for diagnostic reporting.
	var totalContainers int
	var missName, missDate, missURL int

	doc.Find(config.Selectors.EventList).Each(func(_ int, s *goquery.Selection) {
		totalContainers++
		raw := RawEvent{}
		if config.Selectors.OccurrenceID != "" {
			raw.OccurrenceID = extractTextOrAttrFromSelection(s, config.Selectors.OccurrenceID)
		}

		if config.Selectors.Name != "" {
			raw.Name = extractTextOrAttrFromSelection(s, config.Selectors.Name)
		}

		// Date extraction: prefer date_selectors (smart assembler) over
		// start_date/end_date (single-selector legacy path).
		if config.Selectors.ExplicitDate != nil {
			raw.ExplicitDate = extractExplicitDate(s, config.Selectors.ExplicitDate)
		} else if len(config.Selectors.DateSelectors) > 0 {
			captureProbes := totalContainers == 1 // only for the first container
			for _, sel := range config.Selectors.DateSelectors {
				el := s.Find(sel).First()
				text := ""
				matched := el.Length() > 0
				if matched {
					text = strings.TrimSpace(el.Text())
				}
				// Always append to DateParts (empty string for misses) so that
				// index i reliably corresponds to DateSelectors[i].
				// assembleDateTimeParts already skips empty strings.
				raw.DateParts = append(raw.DateParts, text)
				if captureProbes {
					firstProbes = append(firstProbes, DateSelectorProbe{
						Selector: sel,
						Matched:  matched,
						Text:     text,
					})
				}
			}
		} else {
			if config.Selectors.StartDate != "" {
				raw.StartDate = extractDateFromSelection(s, config.Selectors.StartDate)
			}

			if config.Selectors.EndDate != "" {
				raw.EndDate = extractDateFromSelection(s, config.Selectors.EndDate)
			}
		}

		if locationPattern != nil {
			raw.Location = extractLocationCapture(s, config.Selectors.Location, locationPattern)
		} else if config.Selectors.Location != "" {
			raw.Location = extractTextOrAttrFromSelection(s, config.Selectors.Location)
		}

		// Description extraction: use DescriptionSelectors (array) if set; fallback
		// to legacy single Description if not. Note: during config loading,
		// normalizeDescriptionSelectors promotes Description to DescriptionSelectors
		// when Description is set, so the DescriptionSelectors path will be taken
		// for configs using either field — this ensures a single extraction code path.
		if len(config.Selectors.DescriptionSelectors) > 0 {
			raw.Description = extractDescriptionFromSelection(s, config.Selectors.DescriptionSelectors)
		} else if config.Selectors.Description != "" {
			// Fallback to legacy single Description selector (rare; prefer DescriptionSelectors).
			raw.Description = extractTextOrAttrFromSelection(s, config.Selectors.Description)
		}

		if config.Selectors.URL != "" {
			href, exists := s.Find(config.Selectors.URL).First().Attr("href")
			if (!exists || href == "") && s.Is(config.Selectors.URL) {
				href, exists = s.Attr("href")
			}
			if exists && href != "" {
				raw.URL = resolveURL(pageURL, href)
			}
		}

		if config.Selectors.RegistrationURL != "" {
			raw.RegistrationURL = registrationLink(s, config.Selectors.RegistrationURL, pageURL)
		}

		if config.Selectors.Image != "" {
			src, exists := s.Find(config.Selectors.Image).First().Attr("src")
			if exists && src != "" {
				raw.Image = resolveURL(pageURL, src)
			}
		}

		// Track per-field misses.
		missingName := raw.Name == "" && !config.Selectors.DetailPages.canFillListingName(raw.URL)
		if missingName {
			missName++
		}
		// DateParts with always-indexed entries: a non-empty DateParts slice
		// only counts as "has date" if at least one entry is non-empty.
		hasDate := raw.StartDate != "" || raw.EndDate != "" || (raw.ExplicitDate != nil && raw.ExplicitDate.Date != "")
		if !hasDate {
			for _, dp := range raw.DateParts {
				if dp != "" {
					hasDate = true
					break
				}
			}
		}
		if !hasDate {
			missDate++
		}
		if raw.URL == "" {
			missURL++
		}

		// Retain URL-only cards when the detail page can supply their name.
		if missingName {
			return
		}

		events = append(events, raw)
	})

	// Build a diagnostic error when selectors miss fields.
	// This gives the scraper-worker agent actionable feedback to fix configs.
	if diagErr := extractionDiagnostic(config, totalContainers, missName, missDate, missURL, firstProbes); diagErr != nil {
		return events, firstProbes, diagErr
	}

	return events, firstProbes, nil
}

// extractionDiagnostic builds an actionable error when CSS selectors miss fields
// during event extraction. Returns nil when there are no problems.
//
// firstProbes contains DateSelectorProbe data from the first event container
// and is used to enrich date-miss diagnostic messages. Pass nil when unavailable.
//
// Error severity:
//   - All containers have empty names → fatal (events returned as nil).
//     The name selector is almost certainly wrong; the agent should inspect the
//     DOM and try a different selector.
//   - Some containers have empty names → warning (partial events returned).
//   - All containers missing dates or URLs → warning appended.
//
// The error messages are intentionally verbose and prescriptive so that the
// scraper-worker agent can self-correct without human intervention.
func extractionDiagnostic(config SourceConfig, total, missName, missDate, missURL int, firstProbes []DateSelectorProbe) error {
	if total == 0 {
		// No containers matched — the event_list selector is likely wrong, or
		// the page hasn't finished rendering (common with JS-heavy sites).
		return fmt.Errorf("rod: extractEventsFromHTML (source %q): "+
			"event_list=%q matched 0 containers — "+
			"the selector may be wrong, or the page content may not have loaded yet; "+
			"try 'scrape capture --wait-selector %q --wait-timeout 30000' to inspect the rendered DOM",
			config.Name, config.Selectors.EventList, config.Selectors.EventList)
	}

	var parts []string

	// Name misses.
	if missName > 0 && missName == total {
		parts = append(parts, fmt.Sprintf(
			"FATAL: all %d containers matched by event_list=%q had empty names using name=%q — "+
				"this selector likely targets a child element that does not exist. "+
				"Hint: check whether the title element IS the selector target (e.g. <a class=\"title\">) "+
				"rather than a descendant of it (e.g. .title a when <a> has the class itself)",
			total, config.Selectors.EventList, config.Selectors.Name))
	} else if missName > 0 {
		parts = append(parts, fmt.Sprintf(
			"WARNING: %d of %d containers had empty names using name=%q — "+
				"some events were skipped; the selector may be too specific for certain card variants",
			missName, total, config.Selectors.Name))
	}

	// Date misses (only report if a date selector was configured).
	hasDateSelector := config.Selectors.StartDate != "" || config.Selectors.EndDate != "" || len(config.Selectors.DateSelectors) > 0
	if hasDateSelector && missDate > 0 && missDate == total {
		dateSel := config.Selectors.StartDate
		if dateSel == "" && len(config.Selectors.DateSelectors) > 0 {
			dateSel = fmt.Sprintf("date_selectors=%v", config.Selectors.DateSelectors)
		}
		msg := fmt.Sprintf(
			"WARNING: all %d containers had empty dates using %s — "+
				"events will lack start times; check for datetime attributes, "+
				"data-utc-date attributes, or different text containers",
			total, dateSel)
		// Enrich with first-container probe detail when available.
		if len(firstProbes) > 0 {
			msg += probesSummary(firstProbes)
		}
		parts = append(parts, msg)
	} else if hasDateSelector && missDate > 0 {
		msg := fmt.Sprintf("WARNING: %d of %d containers had empty dates", missDate, total)
		if len(firstProbes) > 0 {
			msg += probesSummary(firstProbes)
		}
		parts = append(parts, msg)
	}

	// URL misses (only report if a URL selector was configured).
	if config.Selectors.URL != "" && missURL > 0 && missURL == total {
		parts = append(parts, fmt.Sprintf(
			"WARNING: all %d containers had empty URLs using url=%q — "+
				"events will lack detail links; check for href attributes on <a> tags "+
				"within the container or try a broader selector",
			total, config.Selectors.URL))
	} else if config.Selectors.URL != "" && missURL > 0 {
		parts = append(parts, fmt.Sprintf(
			"WARNING: %d of %d containers had empty URLs", missURL, total))
	}

	if len(parts) == 0 {
		return nil
	}

	prefix := fmt.Sprintf("rod: extractEventsFromHTML (source %q): ", config.Name)
	return fmt.Errorf("%s%s", prefix, strings.Join(parts, "; "))
}

// probesSummary returns a human-readable summary of DateSelectorProbe results
// for appending to diagnostic messages.
func probesSummary(probes []DateSelectorProbe) string {
	var sb strings.Builder
	sb.WriteString(" (first container:")
	for _, p := range probes {
		if !p.Matched {
			fmt.Fprintf(&sb, " %q→no element;", p.Selector)
		} else if p.Text == "" {
			fmt.Fprintf(&sb, " %q→empty text;", p.Selector)
		} else {
			fmt.Fprintf(&sb, " %q→%q;", p.Selector, p.Text)
		}
	}
	sb.WriteString(")")
	return sb.String()
}

// extractDateFromSelection finds a child element matching selector in the goquery
// selection and returns the value of its datetime attribute, falling back to an
// ISO 8601 date extracted from its id attribute (e.g. id="date-2026-03-04"),
// then falling back to its text content.
func extractDateFromSelection(s *goquery.Selection, selector string) string {
	el := s.Find(selector).First()
	if el.Length() == 0 {
		return ""
	}
	// Prefer datetime attribute (standard HTML5 time element).
	if dt, exists := el.Attr("datetime"); exists && dt != "" {
		return strings.TrimSpace(dt)
	}
	// Some sites encode the date in the element's id attribute with a well-known
	// prefix, e.g. id="date-2026-03-04". Extract the ISO date portion.
	if id, exists := el.Attr("id"); exists && strings.HasPrefix(id, "date-") {
		candidate := strings.TrimPrefix(id, "date-")
		// Validate it looks like YYYY-MM-DD before returning.
		if len(candidate) == 10 && candidate[4] == '-' && candidate[7] == '-' {
			return candidate
		}
	}
	return strings.TrimSpace(el.Text())
}

// resolveURL resolves href/src relative to baseURL. Returns href unchanged if
// parsing fails or href is already absolute.
func resolveURL(baseURL, href string) string {
	if href == "" {
		return ""
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return href
	}
	ref, err := url.Parse(href)
	if err != nil {
		return href
	}
	return base.ResolveReference(ref).String()
}

// sanitizeName replaces characters unsafe for filenames with underscores.
func sanitizeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			b.WriteRune('_')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// effectiveBlocklist returns the SSRF blocklist to use for this extractor.
// If the extractor was constructed with a custom blocklist (e.g. in tests), it
// is returned; otherwise the package-level blockedCIDRs default is used.
func (e *RodExtractor) effectiveBlocklist() []*net.IPNet {
	if e.blocklist != nil {
		return e.blocklist
	}
	return blockedCIDRs
}

// blockedCIDRs is the set of private/loopback/link-local ranges blocked for
// headless navigation URLs to prevent SSRF (srv-tbg24). Mirrors the list in
// internal/jobs/validate_submissions.go (newSSRFBlockingTransport).
var blockedCIDRs = func() []*net.IPNet {
	cidrs := []string{
		"127.0.0.0/8",    // IPv4 loopback
		"10.0.0.0/8",     // RFC 1918 private
		"172.16.0.0/12",  // RFC 1918 private
		"192.168.0.0/16", // RFC 1918 private
		"169.254.0.0/16", // link-local / cloud metadata
		"::1/128",        // IPv6 loopback
		"fc00::/7",       // IPv6 ULA
		"fe80::/10",      // IPv6 link-local
	}
	nets := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, ipNet, err := net.ParseCIDR(cidr)
		if err != nil {
			panic(fmt.Sprintf("rod: invalid blocked CIDR %q: %v", cidr, err))
		}
		nets = append(nets, ipNet)
	}
	return nets
}()

// validateNavigationURL returns an error if rawURL is not a safe http/https URL.
// This prevents SSRF via file://, chrome://, javascript:, or other schemes, as
// well as navigation to private/loopback/link-local IP addresses (srv-tbg24).
//
// blocklist is the set of CIDRs to check against. Pass the package-level
// blockedCIDRs for production use; tests may pass a custom (e.g. empty) list to
// allow local test-server addresses without mutating the global variable.
func validateNavigationURL(rawURL string, blocklist []*net.IPNet) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return fmt.Errorf("rod: invalid URL %q: %w", rawURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("rod: navigation URL must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("rod: navigation URL missing host: %q", rawURL)
	}

	// Resolve hostname and block private/loopback/link-local addresses.
	host := u.Hostname()
	// If the host is already an IP literal (e.g. [::1] or 1.2.3.4), check directly.
	if ip := net.ParseIP(host); ip != nil {
		for _, blocked := range blocklist {
			if blocked.Contains(ip) {
				return fmt.Errorf("rod: SSRF check: navigation URL %q resolves to blocked address %s", rawURL, ip)
			}
		}
		return nil
	}

	// Resolve hostname to IPs.
	ips, resolveErr := net.LookupHost(host)
	if resolveErr != nil {
		return fmt.Errorf("rod: SSRF check: resolve %q: %w", host, resolveErr)
	}
	for _, ipStr := range ips {
		ip := net.ParseIP(ipStr)
		if ip == nil {
			continue
		}
		for _, blocked := range blocklist {
			if blocked.Contains(ip) {
				return fmt.Errorf("rod: SSRF check: %s resolves to blocked address %s", host, ip)
			}
		}
	}
	return nil
}

// RenderHTML navigates to rawURL in a headless Chromium browser, waits for
// waitSelector to appear (default "body"), and returns the fully rendered HTML.
// waitTimeoutMs controls the wait deadline (0 = 10 000 ms default).
//
// This is intended for CLI tooling (scrape capture) that needs the rendered
// HTML for further analysis or selector discovery, without extracting events.
func (e *RodExtractor) RenderHTML(ctx context.Context, rawURL, waitSelector string, waitTimeoutMs int) (string, error) {
	html, _, err := e.RenderHTMLWithNetwork(ctx, rawURL, waitSelector, waitTimeoutMs, "")
	return html, err
}

// NetworkRequest records a single HTTP request/response observed during
// headless page rendering. Used for diagnostic output (scrape capture --network).
type NetworkRequest struct {
	URL          string `json:"url"`
	Method       string `json:"method"`
	ResourceType string `json:"resource_type"` // "XHR", "Fetch", "Script", "Document", etc.
	Status       int    `json:"status"`        // HTTP status code (0 if no response yet)
	ContentType  string `json:"content_type"`  // Response Content-Type header
	BodySize     int    `json:"body_size"`     // Response body size in bytes (encoded/wire size from CDP EncodedDataLength)
	TimingMs     int    `json:"timing_ms"`     // Time from request start to response received (ms), 0 if unknown
	IsAPI        bool   `json:"is_api"`        // True if this looks like an API call (XHR/Fetch + JSON content type)
}

// isAPIRequest returns true when the resource type is XHR or Fetch AND the
// content type contains "json". Extracted as a package-level helper for easy
// unit testing.
func isAPIRequest(resourceType, contentType string) bool {
	rt := strings.ToUpper(resourceType)
	isXHROrFetch := rt == "XHR" || rt == "FETCH"
	return isXHROrFetch && strings.Contains(strings.ToLower(contentType), "json")
}

// networkCollector accumulates CDP network events in a thread-safe way and
// builds a []NetworkRequest slice once page load is complete.
type networkCollector struct {
	mu       sync.Mutex
	requests map[proto.NetworkRequestID]*NetworkRequest // keyed by CDP request ID
}

func newNetworkCollector() *networkCollector {
	return &networkCollector{
		requests: make(map[proto.NetworkRequestID]*NetworkRequest),
	}
}

// onRequest handles a NetworkRequestWillBeSent event.
func (nc *networkCollector) onRequest(e *proto.NetworkRequestWillBeSent) {
	if e.Request == nil {
		return
	}
	nc.mu.Lock()
	defer nc.mu.Unlock()

	nc.requests[e.RequestID] = &NetworkRequest{
		URL:          e.Request.URL,
		Method:       e.Request.Method,
		ResourceType: string(e.Type),
	}
}

// onResponse handles a NetworkResponseReceived event.
func (nc *networkCollector) onResponse(e *proto.NetworkResponseReceived) {
	if e.Response == nil {
		return
	}
	nc.mu.Lock()
	defer nc.mu.Unlock()

	req, ok := nc.requests[e.RequestID]
	if !ok {
		// Response without a prior request — create a new entry.
		req = &NetworkRequest{
			URL:          e.Response.URL,
			ResourceType: string(e.Type),
		}
		nc.requests[e.RequestID] = req
	}

	req.Status = e.Response.Status
	req.ContentType = e.Response.MIMEType
	req.BodySize = int(e.Response.EncodedDataLength)

	// Compute timing from ResourceTiming if available.
	if t := e.Response.Timing; t != nil {
		// ReceiveHeadersEnd is milliseconds from requestTime baseline.
		if t.ReceiveHeadersEnd > 0 {
			req.TimingMs = int(t.ReceiveHeadersEnd)
		}
	}

	req.IsAPI = isAPIRequest(req.ResourceType, req.ContentType)
}

// snapshot returns a copy of the collected requests as a slice, sorted by RequestID.
func (nc *networkCollector) snapshot() []NetworkRequest {
	nc.mu.Lock()
	defer nc.mu.Unlock()

	ids := make([]proto.NetworkRequestID, 0, len(nc.requests))
	for id := range nc.requests {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b proto.NetworkRequestID) int {
		return strings.Compare(string(a), string(b))
	})

	out := make([]NetworkRequest, 0, len(nc.requests))
	for _, id := range ids {
		out = append(out, *nc.requests[id])
	}
	return out
}

// enableNetworkCapture enables the Network domain on the page and subscribes to
// request/response events. Returns the collector and a cleanup function.
// Call the cleanup function after navigation completes to stop listening.
func enableNetworkCapture(page *rod.Page) (*networkCollector, func()) {
	restore := page.EnableDomain(&proto.NetworkEnable{})
	nc := newNetworkCollector()

	// Use a cancellable page copy so the EachEvent goroutine can be stopped
	// cleanly without waiting for the browser to close.
	listenerPage, cancelListener := page.WithCancel()
	wait := listenerPage.EachEvent(
		func(e *proto.NetworkRequestWillBeSent) { nc.onRequest(e) },
		func(e *proto.NetworkResponseReceived) { nc.onResponse(e) },
	)
	// Run the event loop in background. It will exit when cancelListener is called.
	go wait()

	cleanup := func() {
		cancelListener()
		restore()
	}
	return nc, cleanup
}

// RenderHTMLWithNetwork renders a page via headless browser and also captures
// all network activity observed during rendering. Returns the HTML, the captured
// network requests, and any error.
//
// This is the diagnostic variant of RenderHTML — used by `scrape capture --network`
// to help diagnose why pages render empty by showing what API calls the page makes.
func (e *RodExtractor) RenderHTMLWithNetwork(ctx context.Context, rawURL, waitSelector string, waitTimeoutMs int, screenshotPath string) (string, []NetworkRequest, error) {
	if !e.headlessEnv {
		return "", nil, ErrHeadlessDisabled
	}

	if err := validateNavigationURL(rawURL, e.effectiveBlocklist()); err != nil {
		return "", nil, err
	}

	robotsClient := robotsClientFrom(&http.Client{Timeout: fetchTimeout})
	allowed, robotsErr := RobotsAllowed(ctx, rawURL, ScraperUserAgent, robotsClient)
	if robotsErr != nil {
		e.logger.Warn().Err(robotsErr).Str("url", rawURL).Msg("rod: RenderHTMLWithNetwork: robots.txt check failed, proceeding as allowed")
	} else if !allowed {
		return "", nil, fmt.Errorf("rod: scraping disallowed by robots.txt for %q", rawURL)
	}

	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	case <-ctx.Done():
		return "", nil, ctx.Err()
	}

	ctx, cancel := context.WithTimeout(ctx, rodDefaultTimeout)
	defer cancel()

	browser, cleanup, err := e.launchBrowser(ctx)
	if err != nil {
		return "", nil, err
	}
	defer cleanup()

	page, err := browser.Page(proto.TargetCreateTarget{})
	if err != nil {
		return "", nil, fmt.Errorf("rod: failed to open new page: %w", err)
	}
	defer func() {
		if closeErr := page.Close(); closeErr != nil {
			e.logger.Debug().Err(closeErr).Msg("rod: page close error (RenderHTMLWithNetwork)")
		}
	}()

	page = page.Timeout(rodDefaultTimeout)

	if err := page.SetUserAgent(&proto.NetworkSetUserAgentOverride{
		UserAgent: rodUserAgent,
	}); err != nil {
		e.logger.Warn().Err(err).Msg("rod: RenderHTMLWithNetwork: failed to set user agent")
	}

	// Enable network capture before navigation so all requests are seen.
	nc, netCleanup := enableNetworkCapture(page)
	defer netCleanup()

	if navErr := page.Navigate(rawURL); navErr != nil {
		return "", nil, fmt.Errorf("rod: navigate to %q: %w", rawURL, navErr)
	}

	if waitSelector == "" {
		waitSelector = "body"
	}
	waitTimeout := rodDefaultWaitTimeout
	if waitTimeoutMs > 0 {
		waitTimeout = time.Duration(waitTimeoutMs) * time.Millisecond
	}

	if waitErr := page.Timeout(waitTimeout).WaitElementsMoreThan(waitSelector, 0); waitErr != nil {
		e.logger.Warn().
			Err(waitErr).
			Str("url", rawURL).
			Str("selector", waitSelector).
			Msg("rod: RenderHTMLWithNetwork wait selector timed out, continuing anyway")
	}

	e.saveScreenshot(page, screenshotPath)

	html, err := page.HTML()
	if err != nil {
		e.captureScreenshot(page, "render-html-network")
		return "", nil, fmt.Errorf("rod: getting HTML from %q: %w", rawURL, err)
	}

	return html, nc.snapshot(), nil
}

// RenderHTMLWithConfigAndNetwork renders a page using the full SourceConfig and
// also captures all network activity. Returns the HTML, captured requests, and any error.
//
// This is the diagnostic variant of RenderHTMLWithConfig — used by
// `scrape capture --network --source-file config.yaml` to show what API calls
// a JS-widget page makes during rendering.
func (e *RodExtractor) RenderHTMLWithConfigAndNetwork(ctx context.Context, config SourceConfig, screenshotPath string) (string, []NetworkRequest, error) {
	return e.renderHTMLWithConfigAndNetwork(ctx, config, screenshotPath, nil)
}

// renderDetailPage is the Tier 2 transport for CSS date recovery. The
// detail stage sets the request deadline and limits distinct detail pages.
func (e *RodExtractor) renderDetailPage(ctx context.Context, source SourceConfig, target string, origin *url.URL) (*goquery.Document, error) {
	targetURL, err := url.Parse(target)
	if err != nil || !sameOrigin(origin, targetURL) {
		return nil, fmt.Errorf("detail URL leaves listing origin")
	}
	detail := source.Selectors.DetailPages
	if detail == nil || detail.Selectors == nil {
		return nil, fmt.Errorf("rod: detail page selectors are required")
	}
	config := source
	config.URL = target
	config.URLs = nil
	config.MaxPages = 1
	config.Selectors = *detail.Selectors
	config.Headless.WaitSelector = detail.Selectors.EventList
	config.Headless.Iframe = nil

	html, requests, err := e.renderHTMLWithConfigAndNetwork(ctx, config, "", targetURL)
	if err != nil {
		return nil, err
	}
	for _, req := range requests {
		if req.ResourceType == string(proto.NetworkResourceTypeDocument) && sameDetailDocument(targetURL, req.URL) && req.Status >= 400 {
			return nil, fmt.Errorf("rod: detail page returned HTTP %d", req.Status)
		}
	}
	if len(html) > maxHTMLBodyBytes {
		return nil, fmt.Errorf("detail page exceeds the body limit")
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return nil, fmt.Errorf("rod: parse detail HTML: %w", err)
	}
	doc.Url = targetURL
	return doc, nil
}

func sameDetailDocument(target *url.URL, rawURL string) bool {
	u, err := url.Parse(rawURL)
	return err == nil && sameOrigin(target, u) && u.RequestURI() == target.RequestURI()
}

// guardDetailNavigation allows one GET to the requested document. Redirects
// and further document navigations fail in Chromium before making a request.
func (e *RodExtractor) guardDetailNavigation(page *rod.Page, target *url.URL) error {
	if err := (proto.NetworkSetBypassServiceWorker{Bypass: true}).Call(page); err != nil {
		return fmt.Errorf("rod: disable service workers for detail page: %w", err)
	}
	enable := proto.FetchEnable{Patterns: []*proto.FetchRequestPattern{{ResourceType: proto.NetworkResourceTypeDocument}}}
	if err := enable.Call(page); err != nil {
		return fmt.Errorf("rod: guard detail navigation: %w", err)
	}

	var started bool
	go page.EachEvent(func(event *proto.FetchRequestPaused) {
		if !started && event.FrameID == page.FrameID && event.RedirectedRequestID == "" &&
			event.Request != nil && event.Request.Method == http.MethodGet && sameDetailDocument(target, event.Request.URL) {
			started = true
			if err := (proto.FetchContinueRequest{RequestID: event.RequestID}).Call(page); err != nil {
				e.logger.Debug().Err(err).Msg("rod: continue guarded detail navigation")
			}
			return
		}
		if err := (proto.FetchFailRequest{RequestID: event.RequestID, ErrorReason: proto.NetworkErrorReasonBlockedByClient}).Call(page); err != nil {
			e.logger.Debug().Err(err).Msg("rod: block unexpected detail navigation")
		}
	})()
	return nil
}

func (e *RodExtractor) renderHTMLWithConfigAndNetwork(ctx context.Context, config SourceConfig, screenshotPath string, detailTarget *url.URL) (string, []NetworkRequest, error) {
	if !e.headlessEnv {
		return "", nil, ErrHeadlessDisabled
	}

	pageURL := config.URL
	if pageURL == "" {
		return "", nil, fmt.Errorf("rod: RenderHTMLWithConfigAndNetwork: source %q has no URL", config.Name)
	}

	if err := validateNavigationURL(pageURL, e.effectiveBlocklist()); err != nil {
		return "", nil, err
	}

	robotsClient := robotsClientFrom(&http.Client{Timeout: fetchTimeout})
	allowed, robotsErr := RobotsAllowed(ctx, pageURL, ScraperUserAgent, robotsClient)
	if robotsErr != nil {
		e.logger.Warn().Err(robotsErr).Str("url", pageURL).Msg("rod: RenderHTMLWithConfigAndNetwork: robots.txt check failed, proceeding as allowed")
	} else if !allowed {
		return "", nil, fmt.Errorf("rod: scraping disallowed by robots.txt for %q", pageURL)
	}

	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	case <-ctx.Done():
		return "", nil, ctx.Err()
	}

	ctx, cancel := context.WithTimeout(ctx, rodHardTimeout(config))
	defer cancel()

	browser, cleanup, err := e.launchBrowserWithPopupPolicy(ctx, detailTarget != nil)
	if err != nil {
		return "", nil, err
	}
	defer cleanup()

	var page *rod.Page
	if config.Headless.Undetected {
		page, err = stealth.Page(browser)
	} else {
		page, err = browser.Page(proto.TargetCreateTarget{})
	}
	if err != nil {
		return "", nil, fmt.Errorf("rod: failed to open new page: %w", err)
	}
	defer func() {
		if closeErr := page.Close(); closeErr != nil {
			e.logger.Debug().Err(closeErr).Msg("rod: page close error (RenderHTMLWithConfigAndNetwork)")
		}
	}()

	page = page.Timeout(rodDefaultTimeout)

	if uaErr := page.SetUserAgent(&proto.NetworkSetUserAgentOverride{
		UserAgent: rodUserAgent,
	}); uaErr != nil {
		e.logger.Warn().Err(uaErr).Str("source", config.Name).Msg("rod: RenderHTMLWithConfigAndNetwork: failed to set user agent")
	}

	if len(config.Headless.Headers) > 0 {
		headers := make([]string, 0, len(config.Headless.Headers)*2)
		for k, v := range config.Headless.Headers {
			headers = append(headers, k, v)
		}
		if _, setErr := page.SetExtraHeaders(headers); setErr != nil {
			e.logger.Warn().Err(setErr).Str("source", config.Name).Msg("rod: RenderHTMLWithConfigAndNetwork: failed to set extra headers")
		}
	}

	// Enable network capture before navigation.
	nc, netCleanup := enableNetworkCapture(page)
	defer netCleanup()

	if detailTarget != nil {
		if err := e.guardDetailNavigation(page, detailTarget); err != nil {
			return "", nil, err
		}
	}
	if navErr := page.Navigate(pageURL); navErr != nil {
		return "", nil, fmt.Errorf("rod: navigate to %q: %w", pageURL, navErr)
	}

	waitSelector := config.Headless.WaitSelector
	if waitSelector == "" {
		waitSelector = "body"
	}
	waitTimeout := rodDefaultWaitTimeout
	if config.Headless.WaitTimeoutMs > 0 {
		waitTimeout = time.Duration(config.Headless.WaitTimeoutMs) * time.Millisecond
	}
	if waitErr := page.Timeout(waitTimeout).WaitElementsMoreThan(waitSelector, 0); waitErr != nil {
		if detailTarget != nil {
			return "", nil, fmt.Errorf("rod: wait for detail event container: %w", waitErr)
		}
		e.logger.Warn().Err(waitErr).Str("source", config.Name).Str("selector", waitSelector).
			Msg("rod: RenderHTMLWithConfigAndNetwork: wait selector timed out, continuing anyway")
	}

	if config.Headless.WaitNetworkIdle {
		waitIdle := page.Timeout(waitTimeout).WaitRequestIdle(500*time.Millisecond, nil, nil, nil)
		waitIdle()
	}

	e.saveScreenshot(page, screenshotPath)

	html, htmlErr := page.HTML()
	if htmlErr != nil {
		e.captureScreenshot(page, config.Name)
		return "", nil, fmt.Errorf("rod: getting HTML from %q: %w", pageURL, htmlErr)
	}

	if detailTarget != nil {
		info, err := page.Info()
		if err != nil {
			return "", nil, fmt.Errorf("rod: check final detail URL: %w", err)
		}
		if !sameDetailDocument(detailTarget, info.URL) {
			return "", nil, fmt.Errorf("rod: detail document left its requested URL")
		}
	}
	if config.Headless.Iframe != nil {
		iframeHTML, iframeErr := e.extractIframeHTML(page, config)
		if iframeErr != nil {
			e.logger.Warn().Err(iframeErr).
				Str("source", config.Name).
				Str("iframe_selector", config.Headless.Iframe.Selector).
				Msg("rod: RenderHTMLWithConfigAndNetwork: iframe extraction failed, returning parent HTML")
		} else {
			html = iframeHTML
		}
	}

	return html, nc.snapshot(), nil
}

// RenderHTMLWithConfig renders a page using the full SourceConfig — including
// iframe extraction, network-idle waits, and all headless options. This is the
// "capture" equivalent of scrapeSinglePage: it performs the same navigation and
// wait logic but returns the final HTML instead of extracted events.
//
// Use this for debugging selectors: the returned HTML is exactly what
// extractEventsFromHTML would receive, so you can inspect the DOM, check which
// selectors match, and verify date/URL element structure.
func (e *RodExtractor) RenderHTMLWithConfig(ctx context.Context, config SourceConfig) (string, error) {
	html, _, err := e.RenderHTMLWithConfigAndNetwork(ctx, config, "")
	return html, err
}

// extractTextOrAttrFromSelection extracts either an attribute value or text content
// from a goquery selection (Rod-based extraction). If selector contains "::attribute",
// extracts that attribute; otherwise extracts text content.
//
// For self-extraction: if s matches the selector, extract from s itself.
// For child-extraction: if s doesn't match, extract from the first child matching selector.
// This handles cases where the event_list selector IS the container element itself
// (e.g., event_list="span.prices" and name="span.prices::data-event").
func extractTextOrAttrFromSelection(s *goquery.Selection, selector string) string {
	sel, attr := parseSelector(selector)

	// Check if s matches the selector using goquery's Is() method.
	// This handles classes and element names.
	var el *goquery.Selection
	if s.Is(sel) {
		// The selection itself matches the selector.
		el = s
	} else {
		// Look for children matching the selector.
		el = s.Find(sel).First()
	}

	// If nothing matched, return empty string.
	if el.Length() == 0 {
		return ""
	}

	if attr != "" {
		if val, exists := el.Attr(attr); exists {
			return strings.TrimSpace(val)
		}
		return ""
	}
	return strings.TrimSpace(el.Text())
}

// extractDescriptionFromSelection extracts text from multiple CSS selectors and
// concatenates them with spaces. This handles cases where event descriptions are
// split across multiple elements (e.g., summary + full description + more info).
// Empty selector matches are skipped; if all are empty, returns empty string.
func extractDescriptionFromSelection(s *goquery.Selection, selectors []string) string {
	return joinSelectorTexts(selectors, func(sel string) string {
		return extractTextOrAttrFromSelection(s, sel)
	})
}
