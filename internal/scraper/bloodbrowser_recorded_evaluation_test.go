package scraper

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

// TestBloodBrowserRecordedTier2Evaluation replays the captured empty Images
// Festival listing and the populated Rex regression capture through Rod for
// both candidates.
func TestBloodBrowserRecordedTier2Evaluation(t *testing.T) {
	if os.Getenv("SCRAPER_BROWSER_EVAL") != "true" {
		t.Skip("set SCRAPER_BROWSER_EVAL=true to run browser evaluation")
	}
	if runtime.GOOS != "linux" {
		t.Skip("browser evaluation is currently scoped to Linux")
	}

	fixture, err := os.ReadFile(filepath.Join("testdata", "browser-evaluation", "images-festival-empty.html"))
	require.NoError(t, err)
	rexDir := filepath.Join("testdata", "regression", "the-rex")
	rexHTML, err := os.ReadFile(filepath.Join(rexDir, "response-01.html"))
	require.NoError(t, err)
	rexConfig, err := LoadSourceConfig(filepath.Join(rexDir, "source.yaml"), zerolog.Nop())
	require.NoError(t, err)
	rexConfig.Tier = 2

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		switch r.URL.Path {
		case "/":
			body = fixture
		case "/the-rex":
			body = rexHTML
		default:
			http.NotFound(w, r)
			return
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(body)
	}))
	defer server.Close()

	rexConfig.URL = server.URL + "/the-rex"

	paths := []struct{ label, env string }{
		{"BloodBrowser", "SCRAPER_EVAL_BLOODBROWSER_PATH"},
		{"Chromium", "SCRAPER_EVAL_CHROMIUM_PATH"},
	}
	config := SourceConfig{
		Name: "images-festival-recorded-empty",
		URL:  server.URL, Tier: 2, MaxPages: 1,
		Headless:  HeadlessConfig{WaitSelector: "body", WaitTimeoutMs: 5000, RateLimitMs: 1},
		Selectors: SelectorConfig{EventList: "a.group", Name: "h3", StartDate: "div.flex.flex-col.gap-1 div.font-bold"},
	}
	var populatedBaseline []RawEvent
	for _, candidate := range paths {
		t.Run(candidate.label, func(t *testing.T) {
			path := strings.TrimSpace(os.Getenv(candidate.env))
			if path == "" {
				t.Fatalf("%s is required when SCRAPER_BROWSER_EVAL=true", candidate.env)
			}
			info, statErr := os.Stat(path)
			require.NoError(t, statErr, "%s", candidate.env)
			require.False(t, info.IsDir(), "%s must be an executable file", candidate.env)
			require.NotEqual(t, os.FileMode(0), info.Mode().Perm()&0111, "%s must be executable", candidate.env)

			ext := NewRodExtractor(zerolog.Nop(), 1, path, true, WithBlocklist([]*net.IPNet{}))
			launch := ext.launchBrowser
			if candidate.label == "BloodBrowser" {
				launch = func(ctx context.Context) (*rod.Browser, func(), error) {
					return launchBloodBrowserCDP(ctx, path)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			browser, cleanup, launchErr := launch(ctx)
			require.NoError(t, launchErr)
			defer cleanup()
			events, _, _, scrapeErr := ext.scrapeSinglePage(ctx, browser, config, server.URL, "body", 5*time.Second)
			require.NoError(t, scrapeErr)
			require.Empty(t, events, "the recorded fixture contains no configured event cards")

			populated, _, _, err := ext.scrapeSinglePage(ctx, browser, rexConfig, rexConfig.URL, rexConfig.Selectors.EventList, 5*time.Second)
			require.NoError(t, err)
			require.Len(t, populated, 9)
			require.Equal(t, "Tim Derochie Quartet", populated[0].Name)
			if populatedBaseline == nil {
				populatedBaseline = populated
			} else {
				require.Equal(t, populatedBaseline, populated)
			}
		})
	}
	require.Equal(t, int32(4), requests.Load(), "each browser should request both local fixture documents")
}
