package scraper

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

func compileLocationPattern(selectors SelectorConfig) (*regexp.Regexp, error) {
	if selectors.LocationPattern == "" {
		return nil, nil
	}
	if strings.TrimSpace(selectors.Location) == "" {
		return nil, fmt.Errorf("selectors.location: required when location_pattern is set")
	}
	pattern, err := regexp.Compile(selectors.LocationPattern)
	if err != nil {
		return nil, fmt.Errorf("selectors.location_pattern: %w", err)
	}
	if pattern.NumSubexp() != 1 {
		return nil, fmt.Errorf("selectors.location_pattern: must contain exactly one capturing group")
	}
	return pattern, nil
}

func extractLocationCapture(container *goquery.Selection, selector string, pattern *regexp.Regexp) string {
	css, attr := parseSelector(selector)
	element := container
	if !container.Is(css) {
		element = container.Find(css).First()
	}

	var value string
	if attr != "" {
		value, _ = element.Attr(attr)
	} else {
		value = selectionTextWithBreaks(element, '\n')
	}
	match := pattern.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return ""
	}
	return strings.TrimSpace(match[1])
}
