package scraper

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBloodBrowserEvaluation is an opt-in, localhost-only comparison harness.
// Both candidates use Rod's CDP client and the same extraction path. Chromium
// uses the production launcher; BloodBrowser uses its native CDP server mode.
// Set SCRAPER_BROWSER_EVAL=true and provide both executable paths to run it.
func TestBloodBrowserEvaluation(t *testing.T) {
	if os.Getenv("SCRAPER_BROWSER_EVAL") != "true" {
		t.Skip("set SCRAPER_BROWSER_EVAL=true to run browser evaluation")
	}
	if runtime.GOOS != "linux" {
		t.Skip("browser evaluation is currently scoped to Linux")
	}
	paths := []struct{ label, env string }{
		{"Chromium", "SCRAPER_EVAL_CHROMIUM_PATH"},
		{"BloodBrowser", "SCRAPER_EVAL_BLOODBROWSER_PATH"},
	}
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>Local evaluation fixture</title></head><body>
		<div id="status">booting</div><main id="events"></main>
		<script>setTimeout(()=>{document.querySelector('#status').textContent='ready';document.querySelector('#events').innerHTML='<article class="event"><h2>Fixture One</h2><time datetime="2027-02-03T19:30:00-05:00">Feb 3</time></article><article class="event"><h2>Fixture Two</h2><time datetime="2027-02-04T20:00:00-05:00">Feb 4</time></article>'},40)</script>
		</body></html>`)
	}))
	defer fixture.Close()

	loadMoreFixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<div id="events"><article class="event"><h2>Load One</h2><time datetime="2027-03-01">Mar 1</time></article></div>
		<button id="more" onclick="setTimeout(() => { let d=document.createElement('div'); d.innerHTML='<article class=event><h2>Load Two</h2><time>2027-03-02</time></article>'; document.querySelector('#events').append(...d.children); }, 150)">More</button>`)
	}))
	defer loadMoreFixture.Close()
	paginationFixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/page2" {
			_, _ = fmt.Fprint(w, `<article class="event"><h2>Page Two</h2><time datetime="2027-04-02">Apr 2</time></article>`)
			return
		}
		_, _ = fmt.Fprint(w, `<article class="event"><h2>Page One</h2><time datetime="2027-04-01">Apr 1</time></article><a class="next" href="/page2">Next</a>`)
	}))
	defer paginationFixture.Close()
	stallEntered := make(chan struct{}, 1)
	stallFixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case stallEntered <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer stallFixture.Close()

	type result struct {
		label string
		path  string
	}
	var candidates []result
	for _, p := range paths {
		path := strings.TrimSpace(os.Getenv(p.env))
		if path == "" {
			t.Fatalf("%s is required when SCRAPER_BROWSER_EVAL=true", p.env)
		}
		info, err := os.Stat(path)
		require.NoError(t, err, "%s", p.env)
		require.False(t, info.IsDir(), "%s must be an executable file", p.env)
		require.NotEqual(t, os.FileMode(0), info.Mode().Perm()&0111, "%s must be executable", p.env)
		candidates = append(candidates, result{p.label, path})
	}

	profileRoot := t.TempDir()
	t.Setenv("TMPDIR", profileRoot)
	config := SourceConfig{
		Name: "browser-evaluation-local-fixture", URL: fixture.URL, Tier: 2, MaxPages: 1,
		Headless:  HeadlessConfig{WaitSelector: ".event", WaitTimeoutMs: 5000, RateLimitMs: 1},
		Selectors: SelectorConfig{EventList: ".event", Name: "h2", StartDate: "time"},
	}
	var baseline []RawEvent
	for _, candidate := range candidates {
		t.Run(candidate.label, func(t *testing.T) {
			ext := NewRodExtractor(zerolog.Nop(), 2, candidate.path, true, WithBlocklist([]*net.IPNet{}))
			launch := func(ctx context.Context) (*rod.Browser, func(), error) {
				if candidate.label == "Chromium" {
					return ext.launchBrowserWithPopupPolicy(ctx, false)
				}
				return launchBloodBrowserCDP(ctx, candidate.path)
			}

			// Repeated fresh processes provide cold launch measurements. The
			// rendered fixture is local and has deterministic JS-populated cards.
			var elapsed []time.Duration
			var pageElapsed []time.Duration
			var current []RawEvent
			for i := 0; i < 3; i++ {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				start := time.Now()
				browser, cleanup, err := launch(ctx)
				if err != nil {
					cancel()
					t.Fatalf("cold launch %d: %v", i+1, err)
				}
				cleanupOnce := sync.Once{}
				clean := func() { cleanupOnce.Do(cleanup) }
				t.Cleanup(clean)
				elapsed = append(elapsed, time.Since(start))
				pageStart := time.Now()
				page, err := browser.Page(proto.TargetCreateTarget{URL: fixture.URL})
				require.NoError(t, err)
				_, err = page.Timeout(5 * time.Second).Element(".event")
				require.NoError(t, err)
				html, err := page.HTML()
				require.NoError(t, err)
				pageElapsed = append(pageElapsed, time.Since(pageStart))
				events, _, err := extractEventsFromHTML(html, config, fixture.URL)
				require.NoError(t, err)
				require.Len(t, events, 2)
				if current == nil {
					current = events
				}
				clean()
				cancel()
			}
			sort.Slice(elapsed, func(i, j int) bool { return elapsed[i] < elapsed[j] })
			t.Logf("cold launch durations: %v (median %s)", elapsed, elapsed[len(elapsed)/2])
			sort.Slice(pageElapsed, func(i, j int) bool { return pageElapsed[i] < pageElapsed[j] })
			t.Logf("page render durations: %v (median %s)", pageElapsed, pageElapsed[len(pageElapsed)/2])
			if baseline == nil {
				baseline = current
			} else {
				require.Equal(t, baseline, current, "event extraction should match Chromium")
			}

			// Exercise production concurrency (two simultaneous browser sessions)
			// and ensure each result matches the sequential rendered page.
			var wg sync.WaitGroup
			results := make(chan []RawEvent, 2)
			errs := make(chan error, 2)
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					defer cancel()
					events, _, err := evalScrape(ctx, ext, launch, config)
					if err != nil {
						errs <- err
						return
					}
					results <- events
				}()
			}
			wg.Wait()
			close(results)
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}
			for events := range results {
				require.Equal(t, current, events)
			}
			t.Run("interaction", func(t *testing.T) {
				evalInteractionFixtures(t, ext, launch, loadMoreFixture.URL, paginationFixture.URL)
			})

			// Cancel a navigation while its loopback response is still pending.
			ctx, cancel := context.WithCancel(context.Background())
			browser, cleanup, err := launch(ctx)
			require.NoError(t, err)
			t.Cleanup(cancel)
			cleanupOnce := sync.Once{}
			clean := func() { cleanupOnce.Do(cleanup) }
			t.Cleanup(clean)
			page, err := browser.Page(proto.TargetCreateTarget{URL: "about:blank"})
			require.NoError(t, err)
			navigateDone := make(chan error, 1)
			go func() { navigateDone <- page.Navigate(stallFixture.URL) }()
			select {
			case <-stallEntered:
			case <-time.After(10 * time.Second):
				t.Fatal("stalled fixture was not requested")
			}
			cancel()
			select {
			case err := <-navigateDone:
				require.ErrorIs(t, err, context.Canceled)
			case <-time.After(10 * time.Second):
				t.Fatal("navigation did not return after context cancellation")
			}
			clean()
			if candidate.label == "Chromium" {
				profiles, err := filepath.Glob(filepath.Join(profileRoot, "rod-userdata-*"))
				require.NoError(t, err)
				require.Empty(t, profiles, "cancelled browser profile should be removed")
			}
		})
	}
}

// evalScrape follows the production semaphore and single-page extraction path
// while allowing the harness to substitute BloodBrowser's native CDP process.
func evalScrape(ctx context.Context, ext *RodExtractor, launch func(context.Context) (*rod.Browser, func(), error), config SourceConfig) ([]RawEvent, []DateSelectorProbe, error) {
	select {
	case ext.sem <- struct{}{}:
		defer func() { <-ext.sem }()
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	browser, cleanup, err := launch(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer cleanup()
	waitSelector := config.Headless.WaitSelector
	if waitSelector == "" {
		waitSelector = "body"
	}
	wait := time.Duration(config.Headless.WaitTimeoutMs) * time.Millisecond
	if wait <= 0 {
		wait = rodDefaultWaitTimeout
	}
	events, probes, _, err := ext.scrapeSinglePage(ctx, browser, config, config.URL, waitSelector, wait)
	return events, probes, err
}

func evalInteractionFixtures(t *testing.T, ext *RodExtractor, launch func(context.Context) (*rod.Browser, func(), error), loadMoreURL, paginationURL string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	browser, cleanup, err := launch(ctx)
	require.NoError(t, err)
	defer cleanup()

	loadCfg := SourceConfig{
		Name: "browser-evaluation-load-more", URL: loadMoreURL, Tier: 2, MaxPages: 3,
		Headless:  HeadlessConfig{WaitSelector: "body", WaitTimeoutMs: 5000, PaginationBtn: "#more", RateLimitMs: 1},
		Selectors: SelectorConfig{EventList: ".event", Name: "h2", StartDate: "time", LoadMore: &LoadMoreConfig{MaxEvents: 4}},
	}
	events, _, _, err := ext.scrapeSinglePage(ctx, browser, loadCfg, loadMoreURL, "body", 500*time.Millisecond)
	require.NoError(t, err)
	assert.Equal(t, []string{"Load One", "Load Two"}, eventNames(events), "interactive load-more parity")

	pageCfg := SourceConfig{
		Name: "browser-evaluation-pagination", URL: paginationURL, Tier: 2, MaxPages: 2,
		Headless:  HeadlessConfig{WaitSelector: ".event", WaitTimeoutMs: 5000, PaginationBtn: ".next"},
		Selectors: SelectorConfig{EventList: ".event", Name: "h2", StartDate: "time"},
	}
	first, _, nextURL, err := ext.scrapeSinglePage(ctx, browser, pageCfg, paginationURL, ".event", 5*time.Second)
	require.NoError(t, err)
	require.Equal(t, []string{"Page One"}, eventNames(first))
	require.Equal(t, strings.TrimRight(paginationURL, "/")+"/page2", nextURL)
	second, _, _, err := ext.scrapeSinglePage(ctx, browser, pageCfg, nextURL, ".event", 5*time.Second)
	require.NoError(t, err)
	require.Equal(t, []string{"Page Two"}, eventNames(second))
}

func eventNames(events []RawEvent) []string {
	names := make([]string, 0, len(events))
	for _, event := range events {
		names = append(names, event.Name)
	}
	return names
}

var bloodDevToolsURL = regexp.MustCompile(`DevTools listening on (ws://\S+)`)

// launchBloodBrowserCDP uses BloodBrowser's native CDP mode and returns the
// same Rod client type used by the production Chromium launcher.
func launchBloodBrowserCDP(ctx context.Context, executable string) (*rod.Browser, func(), error) {
	cmd := exec.CommandContext(ctx, executable, "serve", "--cdp", "--host", "127.0.0.1", "--port", "0")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	ready := make(chan string, 1)
	go func() {
		s := bufio.NewScanner(stderr)
		for s.Scan() {
			if match := bloodDevToolsURL.FindStringSubmatch(s.Text()); len(match) == 2 {
				ready <- match[1]
				return
			}
		}
		ready <- ""
	}()
	var wsURL string
	select {
	case wsURL = <-ready:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, nil, ctx.Err()
	}
	if wsURL == "" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, nil, fmt.Errorf("BloodBrowser did not report its CDP URL")
	}
	browser := rod.New().ControlURL(wsURL).Context(ctx)
	if err := browser.Connect(); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, nil, fmt.Errorf("connect BloodBrowser CDP: %w", err)
	}
	cleanup := func() {
		_ = browser.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	return browser, cleanup, nil
}
