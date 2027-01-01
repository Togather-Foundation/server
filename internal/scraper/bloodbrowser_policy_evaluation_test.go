package scraper

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// TestBloodBrowserPolicyEvaluation checks the application's request interception
// and pre-navigation policy with only local HTTP servers. Set
// SCRAPER_EVAL_BLOODBROWSER_PATH to an absolute BloodBrowser executable to opt
// in. The page deliberately makes one matching and one nonmatching API
// request: both counters prove that traffic occurred, while the returned event
// proves that only the configured response was interpreted as an event.
func TestBloodBrowserPolicyEvaluation(t *testing.T) {
	if os.Getenv("SCRAPER_BROWSER_EVAL") != "true" {
		t.Skip("set SCRAPER_BROWSER_EVAL=true to run the opt-in browser evaluation")
	}
	if runtime.GOOS != "linux" {
		t.Skip("browser policy evaluation is currently scoped to Linux")
	}
	browserPath := os.Getenv("SCRAPER_EVAL_BLOODBROWSER_PATH")
	if browserPath == "" {
		t.Skip("set SCRAPER_EVAL_BLOODBROWSER_PATH to an absolute BloodBrowser executable for local policy evaluation")
	}
	require.True(t, filepath.IsAbs(browserPath), "SCRAPER_EVAL_BLOODBROWSER_PATH must be an absolute path")
	require.NoError(t, func() error {
		info, err := os.Stat(browserPath)
		if err != nil {
			return err
		}
		if info.IsDir() {
			return fmt.Errorf("browser path is a directory")
		}
		return nil
	}())

	var matchingRequests atomic.Int32
	var controlRequests atomic.Int32
	var deniedPageRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = fmt.Fprint(w, "User-agent: *\nAllow: /\n")
		case "/events":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, `<html><body><script>
fetch('/api/events');
fetch('/api/control');
</script></body></html>`)
		case "/api/events":
			matchingRequests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"results":[{"title":"Local intercepted event","date":"2030-05-06"}]}`)
		case "/api/control":
			controlRequests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"results":[{"title":"Must not be interpreted","date":"2030-05-07"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ext := NewRodExtractor(zerolog.Nop(), 1, browserPath, true, WithBlocklist([]*net.IPNet{}))
	cfg := SourceConfig{
		Name: server.URL,
		URL:  server.URL + "/events",
		Tier: 2,
		Headless: HeadlessConfig{
			WaitSelector:    "body",
			WaitNetworkIdle: true,
			Intercept: &InterceptConfig{
				URLPattern:  `/api/events(?:\?|$)`,
				ResultsPath: "results",
				FieldMap: map[string]string{
					"name":       "title",
					"start_date": "date",
				},
			},
		},
		Selectors: SelectorConfig{EventList: ".not-present", Name: ".name"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	browser, cleanup, err := launchBloodBrowserCDP(ctx, browserPath)
	require.NoError(t, err)
	defer cleanup()
	events, _, _, err := ext.scrapeSinglePage(ctx, browser, cfg, cfg.URL, "body", 5*time.Second)
	require.NoError(t, err)
	require.Equal(t, int32(1), matchingRequests.Load(), "matching API request must reach the local server")
	require.Equal(t, int32(1), controlRequests.Load(), "nonmatching control request must reach the local server")
	require.Len(t, events, 1, "only the matching response should produce an event")
	require.Equal(t, "Local intercepted event", events[0].Name)

	denied := cfg
	deniedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = fmt.Fprintf(w, "User-agent: %s\nDisallow: /\n", ScraperUserAgent)
			return
		}
		deniedPageRequests.Add(1)
		_, _ = fmt.Fprint(w, "<html><body>denied</body></html>")
	}))
	defer deniedServer.Close()
	denied.URL = deniedServer.URL + "/events"
	_, _, err = ext.RenderHTMLWithConfigAndNetwork(ctx, denied, "")
	require.ErrorContains(t, err, "disallowed")
	require.Zero(t, deniedPageRequests.Load(), "robots policy should stop before requesting the page")

	// URL validation is also part of the application's browser entry path. This
	// invalid scheme is rejected before any browser request can be sent.
	invalid := cfg
	invalid.URL = "file:///tmp/local-policy-evaluation"
	_, _, err = ext.RenderHTMLWithConfigAndNetwork(ctx, invalid, "")
	require.ErrorContains(t, err, "navigation URL must be http or https")

	// Exercise the detail document guard against a local redirect. The initial
	// document is allowed, while the redirected document must never be requested.
	var destinationRequests atomic.Int32
	var popupControlRequests atomic.Int32
	var detailRedirectRequests atomic.Int32
	var sameOriginFinalRequests atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destinationRequests.Add(1)
		if r.URL.Path == "/popup-control" {
			popupControlRequests.Add(1)
		}
		_, _ = fmt.Fprint(w, "<html>unexpected destination</html>")
	}))
	defer destination.Close()
	listing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		}
		if r.URL.Path == "/detail-redirect-cross" {
			detailRedirectRequests.Add(1)
			http.Redirect(w, r, destination.URL, http.StatusFound)
			return
		}
		if r.URL.Path == "/detail-redirect-same" {
			detailRedirectRequests.Add(1)
			http.Redirect(w, r, "/detail-final", http.StatusFound)
			return
		}
		if r.URL.Path == "/detail-final" {
			sameOriginFinalRequests.Add(1)
			_, _ = fmt.Fprint(w, `<article>redirected detail</article>`)
			return
		}
		if r.URL.Path == "/popup-control" {
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, `<button id="open" onclick="const w=window.open(%q);document.body.dataset.popupMarker=w?'returned':'blocked'">Open local control</button>`, destination.URL+"/popup-control")
			return
		}
		_, _ = fmt.Fprint(w, `<article>detail</article>`)
	}))
	defer listing.Close()
	for i, route := range []string{"/detail-redirect-same", "/detail-redirect-cross"} {
		targetRaw := listing.URL + route
		target, parseErr := url.Parse(targetRaw)
		require.NoError(t, parseErr)
		page, pageErr := browser.Page(proto.TargetCreateTarget{})
		require.NoError(t, pageErr)
		require.NoError(t, ext.guardDetailNavigation(page, target))
		navigateErr := page.Navigate(targetRaw)
		_ = page.Close()
		require.Error(t, navigateErr, "blocked detail redirect should fail navigation")
		require.Equal(t, int32(i+1), detailRedirectRequests.Load(), "the requested redirecting document must be reached")
		require.Zero(t, destinationRequests.Load(), "detail guard must block the cross-origin redirect request")
		require.Zero(t, sameOriginFinalRequests.Load(), "detail guard must block the same-origin redirect request")
	}

	t.Run("native popup capability control", func(t *testing.T) {
		// Native BloodBrowser CDP is a transport-only control here. This benign,
		// user-initiated popup checks whether this backend exposes popup behavior;
		// it does not claim Togather's Chromium launcher policy was applied.
		controlPage, err := browser.Page(proto.TargetCreateTarget{})
		require.NoError(t, err)
		defer func() { _ = controlPage.Close() }()
		require.NoError(t, controlPage.Navigate(listing.URL+"/popup-control"))
		button, err := controlPage.Element("#open")
		require.NoError(t, err)
		require.NoError(t, button.Click(proto.InputMouseButtonLeft, 1))
		marker, err := controlPage.Element("body")
		require.NoError(t, err)
		markerValue, err := marker.Attribute("data-popup-marker")
		require.NoError(t, err)
		if markerValue == nil {
			t.Skip("native BloodBrowser CDP did not produce the popup click-handler marker")
		}
		t.Logf("BloodBrowser popup marker=%q; local destination requests=%d", *markerValue, popupControlRequests.Load())
		if popupControlRequests.Load() == 0 {
			t.Skip("native BloodBrowser CDP did not produce the benign popup request; popup behavior is inconclusive")
		}
		require.Equal(t, "returned", *markerValue)
	})

	t.Run("Togather Chromium detail popup policy", func(t *testing.T) {
		chromePath := os.Getenv("SCRAPER_EVAL_CHROMIUM_PATH")
		if chromePath == "" {
			t.Skip("SCRAPER_EVAL_CHROMIUM_PATH is unset; Chromium popup-policy control unavailable")
		}
		var popupDestinationRequests atomic.Int32
		popupDestination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			popupDestinationRequests.Add(1)
			_, _ = fmt.Fprint(w, "<html>unexpected popup destination</html>")
		}))
		defer popupDestination.Close()
		popupListing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/robots.txt" {
				_, _ = fmt.Fprint(w, "User-agent: *\nAllow: /\n")
				return
			}
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, `<script>window.open(%q)</script><article>popup policy fixture</article>`, popupDestination.URL)
		}))
		defer popupListing.Close()
		origin, err := url.Parse(popupListing.URL)
		require.NoError(t, err)
		chrome := NewRodExtractor(zerolog.Nop(), 1, chromePath, true, WithBlocklist([]*net.IPNet{}))
		source := SourceConfig{
			Name: popupListing.URL, URL: popupListing.URL + "/detail", Tier: 2,
			Headless:  HeadlessConfig{WaitSelector: "article", WaitTimeoutMs: 3000},
			Selectors: SelectorConfig{DetailPages: &DetailPagesConfig{Selectors: &SelectorConfig{EventList: "article"}}},
		}
		doc, err := chrome.renderDetailPage(ctx, source, source.URL, origin)
		require.NoError(t, err)
		require.Contains(t, doc.Text(), "popup policy fixture")
		require.Zero(t, popupDestinationRequests.Load(), "Togather's detail popup policy should prevent the popup navigation")
	})
}
