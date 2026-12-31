package ical

import (
	"regexp"
	"strings"
	"sync"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/sanitize"
)

var (
	canadianPostalLocality = regexp.MustCompile(`(?i)^[ABCEGHJ-NPRSTVXY][0-9][ABCEGHJ-NPRSTV-Z][ \t]?[0-9][ABCEGHJ-NPRSTV-Z][0-9][ \t]+(.+)$`)
	descriptionBlockTags   = regexp.MustCompile(`(?i)</?(?:address|blockquote|br|div|h[1-6]|li|p|td|th|tr)(?:[ \t\r\n][^<>]*|/?)>`)

	defaultLocationPatternsOnce sync.Once
	defaultLocationPatterns     []LocationPattern
	plainTextLocationPatterns   []LocationPattern
)

// LocationPattern pairs a named regex with a human-readable label used for debugging
// and error reporting during location extraction.
type LocationPattern struct {
	Name string
	Re   *regexp.Regexp
}

const firstLineLocationPattern = "first-line"

func DefaultLocationPatterns() []LocationPattern {
	defaultLocationPatternsOnce.Do(func() {
		defaultLocationPatterns = locationPatterns(`[ \t]*`)
		plainTextLocationPatterns = locationPatterns(`[ \t]*(?:\r?\n[ \t]*)?`)
	})
	return defaultLocationPatterns
}

func locationPatterns(valueGap string) []LocationPattern {
	return []LocationPattern{
		{Name: "meetup-location-label", Re: regexp.MustCompile(`(?i)meetup\s+location[ \t]*:` + valueGap + `([^\n\r]+)`)},
		{Name: "meetup-point-label", Re: regexp.MustCompile(`(?i)meet\s*up\s+point[ \t]*:` + valueGap + `([^\n\r]+)`)},
		{Name: "location-label", Re: regexp.MustCompile(`(?m)(?i)^location[ \t]*:` + valueGap + `([^\n\r]+)`)},
		{Name: "venue-label", Re: regexp.MustCompile(`(?m)(?i)^venue[ \t]*:` + valueGap + `([^\n\r]+)`)},
		{Name: "address-label", Re: regexp.MustCompile(`(?m)(?i)^address[ \t]*:` + valueGap + `([^\n\r]+)`)},
		{Name: "meeting-point-label", Re: regexp.MustCompile(`(?mi)^meeting[ \t]+(?:location|spot|point)[ \t]*:` + valueGap + `([^\n\r]+)`)},
		{Name: "meet-at-near", Re: regexp.MustCompile(`(?i)\bmeet\s+(?:at|near|in front of|outside|inside)\s+([^.\n\r]+)`)},
		{Name: "starting-point", Re: regexp.MustCompile(`(?i)starting\s+point[ \t]*:` + valueGap + `([^\n\r]+)`)},
		{Name: "start-location", Re: regexp.MustCompile(`(?i)start\s+location[ \t]*:` + valueGap + `([^\n\r]+)`)},
		{Name: firstLineLocationPattern, Re: regexp.MustCompile(`^([^\n\r]+)`)},
	}
}

var virtualSignals = []string{
	"zoom",
	"virtual",
	"online",
	"webinar",
	"livestream",
	"live stream",
	"microsoft teams",
	"google meet",
	"teams meeting",
	"zoom meeting",
}

// IsVirtualDescription returns true if the description contains known virtual event
// signals (zoom, virtual, online, webinar, etc.), indicating the event has no
// physical venue.
func IsVirtualDescription(desc string) bool {
	lower := strings.ToLower(desc)
	for _, signal := range virtualSignals {
		if strings.Contains(lower, signal) {
			return true
		}
	}
	return false
}

// ExtractLocationFromDescription scans the description using DefaultLocationPatterns
// and returns the first match. Returns ("", false) if no pattern matches.
func ExtractLocationFromDescription(desc string) (string, bool) {
	patterns := DefaultLocationPatterns()
	if !descriptionBlockTags.MatchString(desc) {
		return ExtractLocationWithPatterns(desc, plainTextLocationPatterns)
	}

	// Calendar HTML can place several paragraphs on one source line. Preserve
	// each block as a separate line so venue labels stop before unrelated prose.
	desc = strings.TrimSpace(sanitize.Text(descriptionBlockTags.ReplaceAllString(desc, "\n")))
	return extractLocationWithPatterns(desc, patterns, !strings.ContainsAny(desc, "\n\r"))
}

// ExtractLocationWithPatterns scans the description using the provided patterns
// (in order) and returns the first match. Returns ("", false) if no pattern matches.
func ExtractLocationWithPatterns(desc string, patterns []LocationPattern) (string, bool) {
	return extractLocationWithPatterns(desc, patterns, true)
}

func extractLocationWithPatterns(desc string, patterns []LocationPattern, allowFirstLine bool) (string, bool) {
	for _, p := range patterns {
		if !allowFirstLine && p.Name == firstLineLocationPattern {
			continue
		}
		match := p.Re.FindStringSubmatch(desc)
		if len(match) > 1 {
			extracted := strings.TrimSpace(match[1])
			extracted = sanitize.Text(extracted)
			if extracted != "" {
				return extracted, true
			}
		}
	}
	return "", false
}

// DecomposeOpts controls how a raw location name is mapped into structured
// PlaceInput fields. All fields are optional; DecomposeLocation fills missing
// address components from these defaults.
type DecomposeOpts struct {
	DefaultLocality string
	DefaultRegion   string
	DefaultCountry  string
}

// DecomposeLocation converts a raw location name into a PlaceInput.
// For venue names extracted from ICS descriptions (e.g. "Finch Subway Station"),
// there are typically no structured address components to decompose. The name is
// used as StreetAddress, and any missing locality/region/country fields are filled
// from opts defaults (typically sourced from MapperOptions.DefaultLocation).
//
// Before falling back to defaults, the function attempts to extract city (locality)
// and state/province (region) from the raw name string using common address patterns:
//   - Meetup ICS: "Venue\, 123 Main St\, Toronto\, ON M5V 1A1"
//   - General:    "123 Main St, Toronto, ON"
//
// Extracted components override the DefaultLocality/DefaultRegion defaults.
// When defaults are present and extraction fails, defaults are still applied.
func DecomposeLocation(name string, opts DecomposeOpts) events.PlaceInput {
	pi := events.PlaceInput{
		Name: sanitize.Text(name),
	}

	if name != "" {
		pi.StreetAddress = sanitize.Text(name)
	}

	extractedLocality, extractedRegion := extractAddressComponents(name)
	if extractedLocality != "" {
		pi.AddressLocality = extractedLocality
	} else if opts.DefaultLocality != "" {
		pi.AddressLocality = opts.DefaultLocality
	}

	if extractedRegion != "" {
		pi.AddressRegion = extractedRegion
	} else if opts.DefaultRegion != "" {
		pi.AddressRegion = opts.DefaultRegion
	}

	if opts.DefaultCountry != "" {
		pi.AddressCountry = opts.DefaultCountry
	}

	return pi
}

// extractAddressComponents attempts to extract city (locality) and
// state/province (region) from a raw location string.
//
// Handles Meetup ICS escaped-comma format: "Venue\, 123 Main St\, Toronto\, ON"
// and standard comma-separated addresses with 3+ parts: "123 Main St, Toronto, ON".
//
// Returns empty strings when no structured address components can be extracted
// (fewer than 3 comma-separated parts, or no recognizable region code).
// extractAddressComponents extracts a locality and region from an address whose
// components are comma-separated, working from the end.
func extractAddressComponents(raw string) (locality, region string) {
	parts := splitAddressParts(raw)

	// Some feeds append the city a second time after the country. Only
	// remove the duplicate when a postcode-prefixed locality matches it.
	if len(parts) >= 5 && strings.EqualFold(strings.TrimSpace(parts[len(parts)-2]), "Canada") {
		matches := canadianPostalLocality.FindStringSubmatch(strings.TrimSpace(parts[len(parts)-4]))
		region := strings.TrimSpace(parts[len(parts)-3])
		if len(matches) == 2 && strings.EqualFold(matches[1], strings.TrimSpace(parts[len(parts)-1])) && extractRegionFromLastPart(region) != "" {
			return sanitize.Text(matches[1]), sanitize.Text(region)
		}
	}

	// Some feeds append the country: "Venue, 450 Dupont St, Toronto, ON M5R 3P3,
	// Canada". Without this the last component is read as the region (yielding
	// region "Canada", locality "ON M5R 3P3") and the event is rejected by the
	// geographic boundary check.
	//
	// Only strip it when at least three components remain. A short
	// "Venue, London, England" must keep region "England" so it is still
	// rejected as out of boundary, rather than collapsing to two components and
	// silently inheriting the source's default location.
	if len(parts) >= 4 && isCountryComponent(parts[len(parts)-1], parts[len(parts)-2]) {
		parts = parts[:len(parts)-1]
	}

	if len(parts) < 3 {
		return "", ""
	}

	last := strings.TrimSpace(parts[len(parts)-1])
	region = extractRegionFromLastPart(last)
	if region == "" {
		return "", ""
	}

	localityPart := strings.TrimSpace(parts[len(parts)-2])
	// Some feeds include the province name before its code and postal code.
	// Skip the name only when it matches the trailing region code.
	if startsWithRegionCode(last) && canadianRegionNameToCode[strings.ToUpper(localityPart)] == region {
		localityPart = strings.TrimSpace(parts[len(parts)-3])
	}
	locality = sanitize.Text(localityPart)
	if locality == "" {
		return "", ""
	}

	return locality, region
}

var canadianRegionNameToCode = map[string]string{
	"ALBERTA":                   "AB",
	"BRITISH COLUMBIA":          "BC",
	"MANITOBA":                  "MB",
	"NEW BRUNSWICK":             "NB",
	"NEWFOUNDLAND":              "NL",
	"NEWFOUNDLAND AND LABRADOR": "NL",
	"NORTHWEST TERRITORIES":     "NT",
	"NOVA SCOTIA":               "NS",
	"NUNAVUT":                   "NU",
	"ONTARIO":                   "ON",
	"PRINCE EDWARD ISLAND":      "PE",
	"QUEBEC":                    "QC",
	"QUÉBEC":                    "QC",
	"SASKATCHEWAN":              "SK",
	"YUKON":                     "YT",
}

// knownCountryComponents lists trailing address components that name a country
// rather than a region. Only names are listed: a bare two-letter code is
// ambiguous ("CA" is both Canada and California), so codes are handled
// structurally in isCountryComponent instead.
var knownCountryComponents = map[string]struct{}{
	"CANADA":                   {},
	"UNITED STATES":            {},
	"UNITED STATES OF AMERICA": {},
	"USA":                      {},
	"UNITED KINGDOM":           {},
	"GREAT BRITAIN":            {},
	"ENGLAND":                  {},
	"SCOTLAND":                 {},
	"WALES":                    {},
	"IRELAND":                  {},
	"FRANCE":                   {},
	"GERMANY":                  {},
	"MEXICO":                   {},
	"AUSTRALIA":                {},
	"NEW ZEALAND":              {},
	"INDIA":                    {},
	"CHINA":                    {},
	"JAPAN":                    {},
	"BRAZIL":                   {},
	"NETHERLANDS":              {},
	"SPAIN":                    {},
	"ITALY":                    {},
	"PORTUGAL":                 {},
}

// isCountryComponent reports whether last is the country in an address whose
// preceding component is previous.
func isCountryComponent(last, previous string) bool {
	candidate := strings.Trim(strings.TrimSpace(last), ".,;")
	if candidate == "" {
		return false
	}
	if _, ok := knownCountryComponents[strings.ToUpper(candidate)]; ok {
		return true
	}
	// "... , ON, CA" — a bare two-letter code is the country here because the
	// component before it is a region. "... , Los Angeles, CA" keeps CA as the
	// region. Require upper case so a lowercase word ("on") is never read as a
	// code.
	if len(candidate) == 2 && isAlphaStr(candidate) && candidate == strings.ToUpper(candidate) {
		return startsWithRegionCode(previous)
	}
	return false
}

// startsWithRegionCode reports whether a component begins with an upper-case
// two-letter region code, optionally followed by a postal code ("ON M5R 3P3").
func startsWithRegionCode(component string) bool {
	fields := strings.Fields(strings.TrimSpace(component))
	if len(fields) == 0 {
		return false
	}
	first := strings.TrimRight(fields[0], ".,;:")
	return len(first) == 2 && isAlphaStr(first) && first == strings.ToUpper(first)
}

// splitAddressParts splits a raw address string into comma-separated parts.
// Handles both ICS escaped commas (\, ) and regular commas.
func splitAddressParts(raw string) []string {
	raw = strings.ReplaceAll(raw, "\\,", "\x00")
	parts := strings.Split(raw, "\x00")
	if len(parts) == 1 {
		parts = strings.Split(raw, ",")
	}
	return parts
}

// extractRegionFromLastPart extracts a state/province code from the last
// comma-separated part of an address (e.g. "ON M5V 1A1" → "ON").
func extractRegionFromLastPart(last string) string {
	last = strings.TrimSpace(last)
	if last == "" {
		return ""
	}

	firstWord := strings.Fields(last)[0]
	firstWord = strings.TrimRight(firstWord, ".,;:")

	if len(firstWord) >= 2 && isAlphaStr(firstWord) {
		return firstWord
	}
	return ""
}

func isAlphaStr(s string) bool {
	for _, r := range s {
		if r < 'A' || r > 'z' || (r > 'Z' && r < 'a') {
			return false
		}
	}
	return len(s) > 0
}
