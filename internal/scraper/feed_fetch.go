package scraper

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/rs/zerolog"
)

// defaultFeedPageDelay is the minimum interval between the starts of page requests.
const defaultFeedPageDelay = 500 * time.Millisecond

const (
	feedPageMaxAttempts = 3
	feedPageRetryDelay  = 250 * time.Millisecond
)

// defaultFeedMaxBodyBytes caps a single feed page (real pages are ~75 KB).
const defaultFeedMaxBodyBytes int64 = 5 * 1024 * 1024

type feedFetcher struct {
	logger       zerolog.Logger
	client       *http.Client
	maxBodyBytes int64
	pageDelay    time.Duration
}

func newFeedFetcher(client *http.Client, maxBodyBytes int64) feedFetcher {
	if maxBodyBytes <= 0 {
		maxBodyBytes = defaultFeedMaxBodyBytes
	}
	return feedFetcher{client: client, maxBodyBytes: maxBodyBytes, pageDelay: defaultFeedPageDelay}
}

func feedPageLimit(maxPages int) int {
	if maxPages <= 0 {
		return 10
	}
	return maxPages
}

func feedPageCapWarning(maxPages int) string {
	return fmt.Sprintf("max_pages_reached: stopped at max_pages=%d; results may be truncated (raise max_pages to collect more)", feedPageLimit(maxPages))
}

type fetchedFeedPage struct {
	started time.Time
	data    []byte
	address *url.URL
}

// walkFeed delivers each successfully fetched page to its decoder. A decoder
// reports the raw item count and whether the page repeats previous items.
func (e feedFetcher) walkFeed(ctx context.Context, cfg SourceConfig, base *url.URL, pageParam string, minCapItems int, decode func(fetchedFeedPage) (int, bool, error)) (bool, error) {
	maxPages := feedPageLimit(cfg.MaxPages)
	if pageParam == "" {
		maxPages = 1
	}

	start := time.Now()
	var fetchTime, decodeTime, pacingTime time.Duration
	var pages, items int
	var nextRequest time.Time
	defer func() {
		e.logger.Debug().Str("source", cfg.Name).Int("pages", pages).Int("items", items).
			Dur("fetch_duration", fetchTime).Dur("decode_duration", decodeTime).
			Dur("pacing_duration", pacingTime).Dur("elapsed", time.Since(start)).
			Msg("Feed pagination timing")
	}()

	for page := 1; page <= maxPages; page++ {
		if delay := time.Until(nextRequest); delay > 0 {
			waitStart := time.Now()
			select {
			case <-ctx.Done():
				pacingTime += time.Since(waitStart)
				return false, ctx.Err()
			case <-time.After(delay):
				pacingTime += time.Since(waitStart)
			}
		}

		address := *base
		if pageParam != "" {
			query := address.Query()
			query.Set(pageParam, strconv.Itoa(page))
			address.RawQuery = query.Encode()
		}
		fetchStart := time.Now()
		response, err := e.fetchFeedPage(ctx, &address, cfg.Headers)
		fetchTime += time.Since(fetchStart)
		if err != nil {
			return false, fmt.Errorf("%s page %d: %w", cfg.ExtractionMethod, page, err)
		}
		nextRequest = response.started.Add(e.pageDelay)
		decodeStart := time.Now()
		count, repeated, err := decode(response)
		decodeTime += time.Since(decodeStart)
		pages++
		items += count
		if err != nil {
			return false, fmt.Errorf("%s page %d: %w", cfg.ExtractionMethod, page, err)
		}
		if count == 0 || repeated {
			return false, nil
		}
		if page == maxPages {
			return pageParam != "" && count >= minCapItems, nil
		}
	}
	return false, nil
}

func (e feedFetcher) fetchFeedPage(ctx context.Context, address *url.URL, extraHeaders map[string]string) (fetchedFeedPage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return fetchedFeedPage{}, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml;q=0.9, text/xml;q=0.8")
	req.Header.Set("User-Agent", ScraperUserAgent)
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	client := safeClient(e.client, limitRedirects(10))
	for attempt := 1; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return fetchedFeedPage{}, err
		}
		started := time.Now()
		feed, retryable, err := e.fetchFeedPageAttempt(client, req.Clone(ctx))
		if err == nil || !retryable || attempt == feedPageMaxAttempts {
			feed.started = started
			return feed, err
		}
		select {
		case <-ctx.Done():
			return fetchedFeedPage{}, ctx.Err()
		case <-time.After(feedPageRetryDelay * time.Duration(attempt)):
		}
	}
}

func (e feedFetcher) fetchFeedPageAttempt(client *http.Client, req *http.Request) (fetchedFeedPage, bool, error) {
	resp, err := client.Do(req)
	if err != nil {
		return fetchedFeedPage{}, resp == nil, fmt.Errorf("fetch: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // best-effort close on HTTP response body

	if resp.StatusCode != http.StatusOK {
		retryable := resp.StatusCode == http.StatusRequestTimeout ||
			(resp.StatusCode >= 500 && resp.StatusCode < 600)
		return fetchedFeedPage{}, retryable, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, e.maxBodyBytes+1))
	if err != nil {
		return fetchedFeedPage{}, true, fmt.Errorf("read body: %w", err)
	}
	if int64(len(data)) > e.maxBodyBytes {
		return fetchedFeedPage{}, false, fmt.Errorf("body exceeds %d bytes limit", e.maxBodyBytes)
	}

	address := req.URL
	if resp.Request != nil && resp.Request.URL != nil {
		address = resp.Request.URL
	}
	return fetchedFeedPage{data: data, address: address}, false, nil
}

func feedResultLimitWarning(total, kept int) string {
	return fmt.Sprintf(
		"result_truncated_by_limit: extracted %d events but limit is %d; keeping the first %d (scheduled runs set this from scraper_config.max_batch_size)",
		total, kept, kept)
}
