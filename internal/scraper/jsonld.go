package scraper

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/rs/zerolog"
	"github.com/temoto/robotstxt"
)

const (
	fetchTimeout  = 30 * time.Second
	robotsTimeout = 10 * time.Second

	retryMaxAttempts = 3
	retryBaseDelay   = 2 * time.Second
)

// robotsClientFrom derives an HTTP client for robots.txt fetching from the
// given client. It reuses the transport (so caching is preserved) but applies
// the shorter robotsTimeout. If client is nil, a plain client is returned.
func robotsClientFrom(client *http.Client) *http.Client {
	var transport http.RoundTripper
	if client != nil {
		transport = client.Transport
	}
	if transport == nil {
		transport = http.DefaultTransport
	}
	return &http.Client{
		Timeout:   robotsTimeout,
		Transport: transport,
	}
}

// FetchAndExtractJSONLD fetches the page at rawURL, parses all JSON-LD script
// blocks, and returns every recognized schema.org Event and subtype found within them.
// client is the HTTP client to use; pass nil to use a default client with
// fetchTimeout and redirect-disabled settings.
func FetchAndExtractJSONLD(ctx context.Context, rawURL string, client *http.Client) ([]json.RawMessage, error) {
	// 1. Parse and validate URL.
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("invalid URL %q: %w", rawURL, err)
	}
	if parsedURL.Scheme == "" || parsedURL.Host == "" {
		return nil, fmt.Errorf("invalid URL %q: missing scheme or host", rawURL)
	}

	// 2. Check robots.txt compliance.
	// Build a robots client: reuse the transport from the main client (for
	// caching) but apply the shorter robotsTimeout.
	robotsClient := robotsClientFrom(client)
	allowed, robotsErr := RobotsAllowed(ctx, rawURL, ScraperUserAgent, robotsClient)
	if robotsErr != nil {
		// Non-fatal: treat as allowed when robots.txt is unreachable, but log.
		zerolog.Ctx(ctx).Warn().Err(robotsErr).Str("url", rawURL).Msg("scraper: robots.txt check failed, proceeding as allowed")
		allowed = true
	}
	if !allowed {
		return nil, fmt.Errorf("scraping disallowed by robots.txt for %q", rawURL)
	}

	// 3. HTTP GET with timeout. Redirects are disabled to prevent SSRF via
	// redirect chains to internal/private addresses.
	if client == nil {
		client = &http.Client{
			Timeout: fetchTimeout,
		}
	}
	client = safeClient(client, blockRedirects)

	resp, err := fetchWithRetry(ctx, client, rawURL)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	// 5. Parse HTML with goquery (body capped at 10 MiB to prevent OOM).
	limitedBody := io.LimitReader(resp.Body, 10*1024*1024) // 10 MiB
	doc, err := goquery.NewDocumentFromReader(limitedBody)
	if err != nil {
		return nil, fmt.Errorf("parsing HTML from %q: %w", rawURL, err)
	}

	return extractFromDocument(doc)
}

// fetchWithRetry performs an HTTP GET for rawURL, retrying up to
// retryMaxAttempts times on transient errors (network errors, 429, 503).
// Delays between attempts grow linearly: retryBaseDelay * attempt.
// Context cancellation stops the retry loop immediately.
func fetchWithRetry(ctx context.Context, client *http.Client, rawURL string) (*http.Response, error) {
	var lastErr error
	for attempt := 1; attempt <= retryMaxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, fmt.Errorf("creating request for %q: %w", rawURL, err)
		}
		req.Header.Set("User-Agent", ScraperUserAgent)

		resp, err := client.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("fetching %q (attempt %d): %w", rawURL, attempt, err)
		} else {
			// Retry on 429 Too Many Requests and 503 Service Unavailable.
			if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
				_ = resp.Body.Close()
				lastErr = fmt.Errorf("unexpected status %d fetching %q (attempt %d)", resp.StatusCode, rawURL, attempt)
			} else if resp.StatusCode != http.StatusOK {
				// Non-retryable HTTP error — return immediately.
				return nil, fmt.Errorf("unexpected status %d fetching %q", resp.StatusCode, rawURL)
			} else {
				return resp, nil
			}
		}

		if attempt < retryMaxAttempts {
			delay := retryBaseDelay * time.Duration(attempt)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}
	}
	return nil, lastErr
}

// extractFromDocument extracts Event objects from all JSON-LD script tags in the
// parsed document. Exported for use in tests via httptest servers.
func extractFromDocument(doc *goquery.Document) ([]json.RawMessage, error) {
	var events []json.RawMessage

	// 6. Find all <script type="application/ld+json"> elements.
	doc.Find(`script[type="application/ld+json"]`).Each(func(_ int, s *goquery.Selection) {
		raw := strings.TrimSpace(s.Text())
		if raw == "" {
			return
		}

		// 7. Parse JSON, extract Event objects. Log and skip malformed blocks
		// rather than aborting — a single bad script tag shouldn't discard
		// all events on the page.
		extracted, err := extractEvents([]byte(raw))
		if err != nil {
			// Use the discard logger — no logger is available here; the error
			// is recoverable so we skip and continue.
			_ = err
			return
		}
		events = append(events, extracted...)
	})

	// 8. Return all extracted raw JSON events.
	return events, nil
}

// extractEvents inspects a single JSON-LD block and returns all schema.org
// Event objects, including recognized subtypes, found within it:
//
//   - Single top-level Event object or subtype
//   - Top-level JSON array of objects
//   - Object with an @graph array
//   - ItemList with itemListElement containing ListItem→item Events
func extractEvents(data []byte) ([]json.RawMessage, error) {
	// Detect whether we have an array or an object at the top level.
	trimmed := strings.TrimSpace(string(data))
	if len(trimmed) == 0 {
		return nil, nil
	}

	if trimmed[0] == '[' {
		return extractFromArray(data)
	}
	return extractFromObject(data)
}

// extractFromArray handles a top-level JSON array.
func extractFromArray(data []byte) ([]json.RawMessage, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(data, &items); err != nil {
		return nil, err
	}

	var events []json.RawMessage
	for _, item := range items {
		extracted, err := extractFromObject(item)
		if err != nil {
			return nil, err
		}
		events = append(events, extracted...)
	}
	return events, nil
}

// extractFromObject handles a single JSON object, dispatching to the appropriate
// shape handler based on @type and presence of @graph / itemListElement.
func extractFromObject(data []byte) ([]json.RawMessage, error) {
	// Use a minimal struct to peek at top-level fields without full unmarshalling.
	var envelope struct {
		Type            json.RawMessage   `json:"@type"`
		Graph           []json.RawMessage `json:"@graph"`
		ItemListElement []json.RawMessage `json:"itemListElement"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, err
	}

	// Shape 3: @graph container.
	if len(envelope.Graph) > 0 {
		return extractFromGraphArray(envelope.Graph)
	}

	types, err := jsonLDTypes(envelope.Type)
	if err != nil {
		return nil, nil
	}

	// Shape 4: ItemList.
	if len(types) > 0 && stripSchemaPrefix(types[0]) == "ItemList" && len(envelope.ItemListElement) > 0 {
		return extractFromItemList(envelope.ItemListElement)
	}

	// Shape 1: Single Event or subtype.
	if schemaEventType(types) != "" {
		return []json.RawMessage{json.RawMessage(data)}, nil
	}

	// Non-event object — skip silently.
	return nil, nil
}

// extractFromGraphArray recurses into the @graph array.
func extractFromGraphArray(items []json.RawMessage) ([]json.RawMessage, error) {
	var events []json.RawMessage
	for _, item := range items {
		extracted, err := extractFromObject(item)
		if err != nil {
			return nil, err
		}
		events = append(events, extracted...)
	}
	return events, nil
}

// extractFromItemList extracts Events from itemListElement entries.
func extractFromItemList(elements []json.RawMessage) ([]json.RawMessage, error) {
	var events []json.RawMessage
	for _, elem := range elements {
		var listItem struct {
			Item json.RawMessage `json:"item"`
		}
		if err := json.Unmarshal(elem, &listItem); err != nil {
			return nil, err
		}
		if len(listItem.Item) == 0 {
			continue
		}
		extracted, err := extractFromObject(listItem.Item)
		if err != nil {
			return nil, err
		}
		events = append(events, extracted...)
	}
	return events, nil
}

// jsonLDTypes decodes the string and array forms of a JSON-LD @type field.
func jsonLDTypes(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return []string{single}, nil
	}
	var multiple []string
	if err := json.Unmarshal(raw, &multiple); err != nil {
		return nil, err
	}
	return multiple, nil
}

// stripSchemaPrefix removes an optional "https://schema.org/" or
// "http://schema.org/" prefix from a type string.
func stripSchemaPrefix(s string) string {
	for _, prefix := range []string{"https://schema.org/", "http://schema.org/"} {
		if after, ok := strings.CutPrefix(s, prefix); ok {
			return after
		}
	}
	return s
}

// schemaEventType chooses the first recognized schema.org Event subtype,
// with the generic Event as a fallback.
func schemaEventType(types []string) string {
	var event string
	for _, candidate := range types {
		typ := stripSchemaPrefix(candidate)
		switch typ {
		case "Event":
			event = typ
		// https://schema.org/Event and the descendants of PublicationEvent.
		case "BroadcastEvent", "BusinessEvent", "ChildrensEvent", "ComedyEvent",
			"ConferenceEvent", "CourseInstance", "DanceEvent", "DeliveryEvent",
			"EducationEvent", "EventSeries", "ExhibitionEvent", "Festival",
			"FoodEvent", "Hackathon", "LiteraryEvent", "MusicEvent", "OnDemandEvent",
			"PerformingArtsEvent", "PublicationEvent", "SaleEvent", "ScreeningEvent",
			"SocialEvent", "SportsEvent", "TheaterEvent", "VisualArtsEvent":
			return typ
		}
	}
	return event
}

// tribeEventsDescriptionSelectors lists CSS selectors tried in order when
// fetching the full event description from a Tribe Events (WordPress) detail page.
// The first selector that yields more than 50 characters of text wins.
var tribeEventsDescriptionSelectors = []string{
	".tribe-events-content p",            // Tribe Events classic
	".tribe-block__event-description p",  // Tribe Events block editor
	".tribe-events-single-description p", // Tribe Events alt
	".entry-content p",                   // generic WordPress
	"article p",                          // last resort
}

// FetchFullDescription fetches the event detail page at eventURL and extracts
// the full description from the HTML body. It tries Tribe Events selectors in
// order and returns text from the first selector that yields >50 characters.
// client is the HTTP client to use; pass nil to use a default client.
// Returns an empty string on any error (non-fatal — caller uses JSON-LD
// description as fallback). Does NOT check robots.txt; callers are expected
// to have already cleared the domain.
func FetchFullDescription(ctx context.Context, eventURL string, client *http.Client) string {
	if client == nil {
		client = &http.Client{
			Timeout: fetchTimeout,
		}
	}
	client = safeClient(client, blockRedirects)

	resp, err := fetchWithRetry(ctx, client, eventURL)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()

	limitedBody := io.LimitReader(resp.Body, 10*1024*1024) // 10 MiB
	doc, err := goquery.NewDocumentFromReader(limitedBody)
	if err != nil {
		return ""
	}

	for _, sel := range tribeEventsDescriptionSelectors {
		var parts []string
		doc.Find(sel).Each(func(_ int, s *goquery.Selection) {
			if t := strings.TrimSpace(s.Text()); t != "" {
				parts = append(parts, t)
			}
		})
		if len(parts) == 0 {
			continue
		}
		text := strings.Join(parts, "\n\n")
		if len([]rune(text)) > 50 {
			return text
		}
	}

	return ""
}

// RobotsAllowed checks whether the given user agent is permitted to fetch rawURL
// according to the site's robots.txt. A missing (404) robots.txt is treated as
// "allow all". Network errors fetching robots.txt are returned as errors; callers
// should typically treat them as allowed.
// client is the HTTP client to use; pass nil to use a default client.
func RobotsAllowed(ctx context.Context, rawURL string, userAgent string, client *http.Client) (bool, error) {
	// 1. Parse the URL and build the robots.txt URL.
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return false, fmt.Errorf("parsing URL %q: %w", rawURL, err)
	}
	robotsURL := &url.URL{
		Scheme: parsedURL.Scheme,
		Host:   parsedURL.Host,
		Path:   "/robots.txt",
	}

	// 2. Fetch robots.txt. Redirects are disabled to prevent open-redirect abuse.
	if client == nil {
		client = &http.Client{
			Timeout: robotsTimeout,
		}
	}
	client = safeClient(client, blockRedirects)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, robotsURL.String(), nil)
	if err != nil {
		return false, fmt.Errorf("building robots.txt request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("fetching robots.txt from %q: %w", robotsURL.String(), err)
	}
	defer func() { _ = resp.Body.Close() }()

	// 3. 404 (or any 4xx that signals absence) → allow.
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return true, nil
	}

	// Read and parse the robots.txt body.
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return false, fmt.Errorf("reading robots.txt body: %w", err)
	}

	// 4. Parse with temoto/robotstxt.
	data, err := robotstxt.FromBytes(body)
	if err != nil {
		// Malformed robots.txt — treat as allow.
		return true, nil
	}

	// 5. Check if the user agent is allowed for the requested path.
	allowed := data.TestAgent(parsedURL.Path, userAgent)
	return allowed, nil
}
