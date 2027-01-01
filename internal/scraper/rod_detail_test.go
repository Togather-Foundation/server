package scraper

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

func TestRodRenderDetailPage(t *testing.T) {
	if !headlessEnabled() {
		t.Skip("set SCRAPER_HEADLESS_ENABLED=true to run headless browser tests")
	}

	var destinationRequests atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destinationRequests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer destination.Close()

	seen := make(chan string, 10)
	listing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = fmt.Fprintln(w, "User-agent: *\nDisallow: /disallowed")
		case "/favicon.ico":
			http.NotFound(w, r)
		default:
			seen <- r.URL.Path
			switch r.URL.Path {
			case "/redirect-same":
				http.Redirect(w, r, "/detail", http.StatusFound)
			case "/redirect-cross":
				http.Redirect(w, r, destination.URL, http.StatusFound)
			default:
				w.Header().Set("Content-Type", "text/html")
				_, _ = fmt.Fprintf(w, `<script>document.addEventListener("DOMContentLoaded", () => {
					window.open(%q);
					document.body.innerHTML = "<article>Published sessions</article>";
				});</script>`, destination.URL)
			}
		}
	}))
	defer listing.Close()

	origin, err := url.Parse(listing.URL)
	require.NoError(t, err)
	ext := newTestExtractorAllowLocalhost(zerolog.Nop())
	source := SourceConfig{
		Name:     "test-detail-render",
		URL:      listing.URL + "/listing",
		Tier:     2,
		Headless: HeadlessConfig{WaitSelector: ".listing-card", WaitTimeoutMs: 1000},
		Selectors: SelectorConfig{DetailPages: &DetailPagesConfig{
			Selectors: &SelectorConfig{EventList: "article"},
		}},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	doc, err := ext.renderDetailPage(ctx, source, listing.URL+"/detail?view=all", origin)
	require.NoError(t, err)
	require.Equal(t, "Published sessions", doc.Find("article").Text())
	require.Equal(t, listing.URL+"/detail?view=all", doc.Url.String())
	require.Len(t, seen, 1)
	require.Equal(t, "/detail", <-seen)
	require.Zero(t, destinationRequests.Load())

	_, err = ext.renderDetailPage(ctx, source, listing.URL+"/disallowed", origin)
	require.ErrorContains(t, err, "disallowed by robots.txt")
	require.Empty(t, seen)
	_, err = ext.renderDetailPage(ctx, source, destination.URL, origin)
	require.ErrorContains(t, err, "leaves listing origin")
	require.Zero(t, destinationRequests.Load())

	for _, path := range []string{"/redirect-same", "/redirect-cross"} {
		_, err = ext.renderDetailPage(ctx, source, listing.URL+path, origin)
		require.Error(t, err)
		require.Len(t, seen, 1)
		require.Equal(t, path, <-seen)
		require.Zero(t, destinationRequests.Load())
	}
}
