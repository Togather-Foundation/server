package scraper

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"golang.org/x/net/html/charset"
)

const (
	ExtractionMethodEventFeed = "event_feed"
	atomNamespace             = "http://www.w3.org/2005/Atom"
	xmlNamespace              = "http://www.w3.org/XML/1998/namespace"
)

// EventFeedConfig maps event times independently of feed publication metadata.
// Paths are relative to the item or entry, and match expanded XML names.
type EventFeedConfig struct {
	Profile    string            `yaml:"profile,omitempty" json:"profile,omitempty"`
	Namespaces map[string]string `yaml:"namespaces,omitempty" json:"namespaces,omitempty"`
	StartDate  string            `yaml:"start_date,omitempty" json:"start_date,omitempty"`
	EndDate    string            `yaml:"end_date,omitempty" json:"end_date,omitempty"`
	DateLayout string            `yaml:"date_layout,omitempty" json:"date_layout,omitempty"`
	PageParam  string            `yaml:"page_param,omitempty" json:"page_param,omitempty"`
}

func isEventFeedMethod(method string) bool {
	return method == ExtractionMethodEventFeed || method == ExtractionMethodBiblioCommonsRSS
}

var feedPathPart = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_.-]*:)?[A-Za-z_][A-Za-z0-9_.-]*$`)

func validateEventFeed(cfg SourceConfig) []string {
	feed := cfg.Feed
	if cfg.ExtractionMethod != ExtractionMethodEventFeed {
		if feed != nil {
			return []string{"feed: requires extraction_method event_feed"}
		}
		return nil
	}
	if len(cfg.URLs) > 0 || cfg.Sitemap != nil {
		return []string{"event_feed requires a single url; urls and sitemap are unsupported"}
	}
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return []string{"event_feed requires a valid HTTP(S) url"}
	}
	if feed == nil {
		return []string{"feed: required for extraction_method event_feed"}
	}
	switch feed.Profile {
	case "bibliocommons":
		if len(feed.Namespaces) > 0 || feed.StartDate != "" || feed.EndDate != "" || feed.DateLayout != "" || feed.PageParam != "" {
			return []string{"feed: the bibliocommons profile defines its own mappings and page parameter"}
		}
		return nil
	case "":
	default:
		return []string{fmt.Sprintf("feed.profile: unsupported profile %q", feed.Profile)}
	}

	var errs []string
	if feed.StartDate == "" {
		errs = append(errs, "feed.start_date: required")
	}
	if feed.PageParam != "" && strings.TrimSpace(feed.PageParam) != feed.PageParam {
		errs = append(errs, "feed.page_param: expected a query parameter name")
	}
	for _, field := range []struct{ key, path string }{{"start_date", feed.StartDate}, {"end_date", feed.EndDate}} {
		if field.path == "" {
			continue
		}
		for _, part := range strings.Split(field.path, "/") {
			prefix, _, qualified := strings.Cut(part, ":")
			if !feedPathPart.MatchString(part) || (qualified && strings.TrimSpace(feed.Namespaces[prefix]) == "") {
				errs = append(errs, fmt.Sprintf("feed.%s: invalid path segment %q or unknown namespace prefix", field.key, part))
			}
		}
	}
	return errs
}

type feedNode struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Text     string     `xml:",chardata"`
	InnerXML []byte     `xml:",innerxml"`
	Children []feedNode `xml:",any"`
}

func (n feedNode) attr(space, local string) string {
	for _, a := range n.Attrs {
		if a.Name.Space == space && a.Name.Local == local {
			return a.Value
		}
	}
	return ""
}

func (n feedNode) child(space, local string) feedNode {
	for _, c := range n.Children {
		if c.XMLName.Space == space && c.XMLName.Local == local {
			return c
		}
	}
	return feedNode{}
}

func (n feedNode) mappedText(path string, namespaces map[string]string) string {
	for _, part := range strings.Split(path, "/") {
		prefix, local, qualified := strings.Cut(part, ":")
		if qualified {
			n = n.child(namespaces[prefix], local)
		} else {
			n = n.child("", part)
		}
	}
	return strings.TrimSpace(n.Text)
}

func (n feedNode) base(parent *url.URL) *url.URL {
	if v := n.attr(xmlNamespace, "base"); v != "" {
		if parsed, err := parent.Parse(v); err == nil {
			return parsed
		}
	}
	return parent
}

func eventFeedLink(link string, base *url.URL) string {
	if strings.TrimSpace(link) == "" {
		return ""
	}
	u, err := base.Parse(strings.TrimSpace(link))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.String()
}

func feedEntryMetadata(item feedNode, base *url.URL) (string, string, string) {
	if item.XMLName.Space == "" {
		id := strings.TrimSpace(item.child("", "guid").Text)
		linkNode := item.child("", "link")
		link := eventFeedLink(linkNode.Text, linkNode.base(base))
		return id, link, htmlToPlainText(item.child("", "description").Text)
	}
	var link string
	for _, candidate := range item.Children {
		rel := candidate.attr("", "rel")
		if candidate.XMLName == (xml.Name{Space: atomNamespace, Local: "link"}) && (rel == "" || rel == "alternate") {
			link = eventFeedLink(candidate.attr("", "href"), candidate.base(base))
			if link != "" {
				break
			}
		}
	}
	description := item.child(atomNamespace, "summary")
	if description.XMLName.Local == "" {
		description = item.child(atomNamespace, "content")
	}
	return strings.TrimSpace(item.child(atomNamespace, "id").Text), link, atomText(description)
}

func atomText(n feedNode) string {
	switch n.attr("", "type") {
	case "html":
		return htmlToPlainText(n.Text)
	case "xhtml":
		return htmlToPlainText(string(n.InnerXML))
	default:
		return strings.TrimSpace(n.Text)
	}
}

func parseEventFeedTime(value, layout string, loc *time.Location) (string, bool) {
	if value == "" {
		return "", false
	}
	if layout == "" {
		if parsed, err := time.Parse(time.RFC3339, value); err == nil {
			return parsed.Format(time.RFC3339Nano), true
		}
		return parseFeedLocalTime(value, loc)
	}
	parsed, err := time.ParseInLocation(layout, value, loc)
	if err != nil {
		return "", false
	}
	return parsed.Format(time.RFC3339Nano), true
}

func parseFeedLocalTime(value string, loc *time.Location) (string, bool) {
	for _, layout := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05"} {
		if parsed, err := time.ParseInLocation(layout, value, loc); err == nil {
			return parsed.Format(time.RFC3339), true
		}
	}
	return "", false
}

func mapFeedEntry(item feedNode, cfg SourceConfig, base *url.URL, loc *time.Location) (events.EventInput, []string) {
	id, link, description := feedEntryMetadata(item, item.base(base))
	if id == "" {
		id = link
	}
	title := item.child(item.XMLName.Space, "title")
	name := strings.TrimSpace(title.Text)
	if item.XMLName.Space == atomNamespace {
		name = atomText(title)
	}
	in := events.EventInput{
		Name: name, Description: description, URL: link, Location: cfg.DefaultLocation.ToPlaceInput(),
		EventDomain: cfg.Domain, License: cfg.License,
		AttributionText: cfg.AttributionText, AttributionURL: cfg.AttributionURL,
		SuppressReviewWarnings: cfg.SuppressReviewWarnings,
		Source: &events.SourceInput{
			URL: cfg.URL, EventID: id, Name: cfg.Name, License: cfg.License,
			AttributionText: cfg.AttributionText, AttributionURL: cfg.AttributionURL,
		},
	}
	var warnings []string
	value := item.mappedText(cfg.Feed.StartDate, cfg.Feed.Namespaces)
	var ok bool
	in.StartDate, ok = parseEventFeedTime(value, cfg.Feed.DateLayout, loc)
	if !ok {
		warnings = append(warnings, feedDateWarning(name, id, "start", value))
	}
	if cfg.Feed.EndDate != "" {
		value = item.mappedText(cfg.Feed.EndDate, cfg.Feed.Namespaces)
		if value != "" {
			in.EndDate, ok = parseEventFeedTime(value, cfg.Feed.DateLayout, loc)
			if !ok {
				warnings = append(warnings, feedDateWarning(name, id, "end", value))
			}
		}
	}
	if id == "" || name == "" {
		warnings = append(warnings, fmt.Sprintf("skipping feed item %q (%s): title and ID or link are required", name, id))
	}
	return in, warnings
}

func feedDateWarning(name, id, field, value string) string {
	if value == "" {
		return fmt.Sprintf("feed item %q (%s): missing event %s date", name, id, field)
	}
	return fmt.Sprintf("feed item %q (%s): invalid event %s date %q", name, id, field, value)
}

func (e feedFetcher) extractMappedFeed(ctx context.Context, cfg SourceConfig) ([]events.EventInput, []string, error) {
	base, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, nil, fmt.Errorf("event_feed: parse URL: %w", err)
	}
	loc, err := time.LoadLocation(cfg.GetTimezone())
	if err != nil {
		return nil, nil, fmt.Errorf("event_feed: load timezone: %w", err)
	}
	var out []events.EventInput
	var warnings []string
	seen := make(map[string]bool)
	capped, err := e.walkFeed(ctx, cfg, base, cfg.Feed.PageParam, 1, func(page fetchedFeedPage) (int, bool, error) {
		var root feedNode
		decoder := xml.NewDecoder(bytes.NewReader(page.data))
		decoder.CharsetReader = charset.NewReaderLabel
		if err := decoder.Decode(&root); err != nil {
			return 0, false, fmt.Errorf("parse XML feed: %w", err)
		}
		container, itemName, err := feedEntries(root)
		if err != nil {
			return 0, false, err
		}
		pageBase := root.base(page.address)
		if itemName.Space == "" {
			pageBase = container.base(pageBase)
		}
		count := 0
		repeated := true
		for _, item := range container.Children {
			if item.XMLName != itemName {
				continue
			}
			count++
			in, itemWarnings := mapFeedEntry(item, cfg, pageBase, loc)
			id := in.Source.EventID
			if id != "" && seen[id] {
				continue
			}
			repeated = false
			warnings = append(warnings, itemWarnings...)
			if id != "" && in.Name != "" && in.StartDate != "" {
				seen[id] = true
				out = append(out, in)
			}
		}
		return count, repeated, nil
	})
	if capped {
		warnings = append(warnings, feedPageCapWarning(cfg.MaxPages))
	}
	return out, warnings, err
}

func feedEntries(root feedNode) (feedNode, xml.Name, error) {
	switch root.XMLName {
	case xml.Name{Local: "rss"}:
		channel := root.child("", "channel")
		if channel.XMLName.Local != "" {
			return channel, xml.Name{Local: "item"}, nil
		}
		return feedNode{}, xml.Name{}, fmt.Errorf("RSS feed is missing its channel")
	case xml.Name{Space: atomNamespace, Local: "feed"}:
		return root, xml.Name{Space: atomNamespace, Local: "entry"}, nil
	default:
		return feedNode{}, xml.Name{}, fmt.Errorf("expected an RSS channel or Atom feed, got {%s}%s", root.XMLName.Space, root.XMLName.Local)
	}
}

// scrapeEventFeed handles direct event-feed extraction.
func (s *Scraper) scrapeEventFeed(ctx context.Context, source SourceConfig, opts ScrapeOptions) (ScrapeResult, error) {
	result := ScrapeResult{
		SourceName: source.Name,
		SourceURL:  source.URL,
		Tier:       source.Tier,
		DryRun:     opts.DryRun,
	}

	eventFeed := source.ExtractionMethod == ExtractionMethodEventFeed
	if eventFeed {
		result.feedSubmissionLimit = opts.Limit
	}
	return s.runWithTracking(ctx, &result, func(ctx context.Context) (int, []events.EventInput, []string, error) {
		timeout := fetchTimeout
		if source.RequestTimeoutSeconds > 0 {
			timeout = time.Duration(source.RequestTimeoutSeconds) * time.Second
		}
		opts.TLSFingerprint = source.TLSFingerprint
		extractor := NewBiblioCommonsRSSExtractor(opts.HTTPClient(timeout), source.MaxBodyBytes, s.logger)
		if s.bcPageDelay != nil {
			extractor.pageDelay = *s.bcPageDelay
		}

		extract := extractor.Extract
		if eventFeed && source.Feed.Profile == "" {
			extract = extractor.extractMappedFeed
		}
		eventInputs, warnings, err := extract(ctx, source)
		if err != nil {
			return 0, nil, warnings, err
		}
		if !eventFeed && opts.Limit > 0 && len(eventInputs) > opts.Limit {
			total := len(eventInputs)
			kept := opts.Limit
			eventInputs = eventInputs[:kept]
			warnings = append(warnings, feedResultLimitWarning(total, kept))
		}
		return len(eventInputs), eventInputs, warnings, nil
	}, source), nil
}
