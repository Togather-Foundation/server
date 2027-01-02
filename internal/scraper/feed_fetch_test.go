package scraper

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestWalkFeedPacesPageStarts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		base := &url.URL{Scheme: "https", Host: "example.com", Path: "/events"}
		var starts []time.Time
		client := &http.Client{Transport: icsTestTransport(func(req *http.Request) (*http.Response, error) {
			starts = append(starts, time.Now())
			if len(starts) == 2 {
				time.Sleep(time.Second)
			} else {
				time.Sleep(200 * time.Millisecond)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		})}
		fetcher := newFeedFetcher(client, 0)
		_, err := fetcher.walkFeed(ctx, SourceConfig{MaxPages: 3}, base, "page", 1, func(fetchedFeedPage) (int, bool, error) {
			time.Sleep(100 * time.Millisecond)
			return 1, false, nil
		})
		if err != nil || len(starts) != 3 {
			t.Fatalf("walkFeed made %d requests, error: %v", len(starts), err)
		}
		if got := starts[1].Sub(starts[0]); got != defaultFeedPageDelay {
			t.Errorf("interval after fast page = %s, want %s", got, defaultFeedPageDelay)
		}
		if got := starts[2].Sub(starts[1]); got != 1100*time.Millisecond {
			t.Errorf("interval after slow page = %s, want 1.1s", got)
		}
	})
}
