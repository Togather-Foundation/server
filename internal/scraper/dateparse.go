package scraper

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	dps "github.com/markusmobius/go-dateparser"
)

// assembleDateTimeParts takes a list of text strings extracted from CSS
// selectors (via date_selectors) and attempts to assemble RFC 3339 start
// and end datetimes. Each string may contain a date, a time, both, or a
// date range. The function classifies each part and combines them.
//
// Supported input patterns (non-exhaustive — go-dateparser handles 200+ locales):
//   - "Thu 5th March"           → date-only
//   - "9:30 PM"                 → time-only
//   - "Thu 5th March 9:30 PM"   → date+time
//   - "March 5, 2026"           → date-only with year
//   - "2026-03-05"              → ISO date
//   - "2026-03-05T21:30:00"     → ISO datetime
//   - "Feb 3 - Mar 8, 2026"    → date range (split on dash/en-dash)
//   - "March 5-7"              → short date range
//
// When year is missing, the current year is assumed. If the resulting date
// is more than 30 days in the past, the next year is used instead.
//
// The timezone parameter provides the IANA timezone for the source venue
// (e.g. "America/Toronto"). If empty, UTC is used.
//
// Returns startDate, endDate as RFC 3339 strings. endDate may be empty if
// no end information was found.
func assembleDateTimeParts(parts []string, timezone string, now time.Time) (startDate, endDate string, yearWasInferred bool) {
	if len(parts) == 0 {
		return "", "", false
	}

	loc := loadTimezone(timezone)

	// Pre-process: expand pipe-separated date|time parts so the date
	// and time halves are parsed independently.
	var processed []string
	for _, part := range parts {
		part = normalizeWhitespace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "|") {
			subParts := strings.Split(part, "|")
			for _, sp := range subParts {
				sp = strings.TrimSpace(sp)
				if sp != "" {
					processed = append(processed, sp)
				}
			}
		} else {
			processed = append(processed, part)
		}
	}

	var dates []parsedDate
	var times []parsedTime

	for _, part := range processed {
		part = normalizeWhitespace(part)
		if part == "" {
			continue
		}

		// Recognize full timestamps first to avoid false matches
		// from the time/date extractors on ISO strings.
		if timestamp := normalizeZonedTimestamp(part); timestamp != "" {
			return timestamp, "", false
		}

		// Partial ISO 8601 (e.g. "2026-03-05T19:00:00", "2026-03-05"):
		// apply the source timezone to produce a full RFC 3339 string.
		// Passing through bare would fail RFC 3339 validation downstream.
		if isPartialISO8601(strings.TrimSpace(part)) {
			return applyTimezoneToPartialISO8601(strings.TrimSpace(part), timezone), "", false
		}

		// Try splitting date ranges ("Feb 3 - Mar 8, 2026", "March 5-7").
		if rangeParts := splitDateRange(part); len(rangeParts) == 2 {
			for _, rp := range rangeParts {
				d, t, ok := parseFuzzy(rp, loc, now)
				if ok {
					if d != nil {
						dates = append(dates, *d)
					}
					if t != nil {
						times = append(times, *t)
					}
				}
			}
			continue
		}

		// Try splitting time ranges ("1 - 3:30 pm", "7:00 - 9:00 PM").
		if timeRangeParts := splitTimeRange(part, loc, now); len(timeRangeParts) > 0 {
			times = append(times, timeRangeParts...)
			continue
		}

		// Single value — parse via go-dateparser.
		d, t, ok := parseFuzzy(part, loc, now)
		if ok {
			if d != nil {
				dates = append(dates, *d)
			}
			if t != nil {
				times = append(times, *t)
			}
		}
	}

	// Propagate explicit years across date ranges: if one date in a pair
	// has an explicit year and the other doesn't, copy the year forward.
	// This handles "Feb 3 - Mar 8, 2026" where "Feb 3" has no year.
	if len(dates) == 2 {
		if dates[0].year == 0 && dates[1].year != 0 {
			dates[0].year = dates[1].year
		} else if dates[1].year == 0 && dates[0].year != 0 {
			dates[1].year = dates[0].year
		}
	}

	// Detect whether any parsed date still has year==0 after propagation.
	// year==0 means buildDateTime will call inferYear — the year is a guess.
	for _, d := range dates {
		if d.year == 0 {
			yearWasInferred = true
			break
		}
	}

	// Assemble: first date + first time → startDate.
	// If a second time exists, use first date + second time → endDate.
	now = now.In(loc)

	if len(dates) == 0 && len(times) == 0 {
		return "", "", false
	}

	// Build start datetime.
	startDT := buildDateTime(dates, times, 0, now, loc)
	if startDT.IsZero() {
		return "", "", false
	}
	startDate = startDT.Format(time.RFC3339)

	// Build end datetime if there's a second time or second date.
	if len(times) > 1 || len(dates) > 1 {
		endDT := buildDateTime(dates, times, 1, now, loc)
		if !endDT.IsZero() {
			// End should be after start — if same day and end time < start time,
			// assume end is next day.
			if endDT.Before(startDT) {
				endDT = endDT.Add(24 * time.Hour)
			}
			endDate = endDT.Format(time.RFC3339)
		}
	}

	return startDate, endDate, yearWasInferred
}

// parsedDate holds the components of a parsed human-readable date.
type parsedDate struct {
	year  int // 0 means "not specified"
	month time.Month
	day   int
}

// parsedTime holds the components of a parsed human-readable time.
type parsedTime struct {
	hour   int
	minute int
}

// ── go-dateparser integration ─────────────────────────────────────────

// yearPattern detects whether the input string contains an explicit 4-digit
// year. When absent, parseFuzzy sets parsedDate.year = 0 so the caller's
// inferYear logic can apply its own heuristic (current year, bump if >30
// days in the past).
var yearPattern = regexp.MustCompile(`\b(19|20)\d{2}\b`)
var bareDayPattern = regexp.MustCompile(`^\d{1,2}$`)

// parseFuzzy uses go-dateparser to extract a date and/or time from a
// human-readable string. Returns pointers to parsedDate and parsedTime
// (nil if not found). The ok return is true if anything was extracted.
//
// Only calendar components (year, month, day, hour, minute) are extracted
// from go-dateparser's result — timezone handling is left to the caller's
// buildDateTime / loadTimezone logic.
func parseFuzzy(s string, loc *time.Location, now time.Time) (d *parsedDate, t *parsedTime, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil, false
	}
	// A bare one- or two-digit value is ambiguous and go-dateparser treats it
	// as a day in the current month. Require a month or other date context.
	if bareDayPattern.MatchString(s) {
		return nil, nil, false
	}

	cfg := &dps.Configuration{
		// Use the venue timezone so go-dateparser resolves "today/tomorrow"
		// relative to the venue, but we only extract the calendar fields.
		DefaultTimezone: loc,
		CurrentTime:     now.In(loc),
	}

	dt, err := dps.Parse(cfg, s)
	if err != nil {
		return nil, nil, false
	}

	// Extract calendar components in the venue timezone so DST boundaries
	// don't shift the date/time values we pull out.
	local := dt.Time.In(loc)

	// Detect if the input is a time-only string (e.g. "9:30 PM", "21:30").
	// In this case go-dateparser fills in today's date, but we should only
	// return the time component so the assembly logic doesn't get a spurious
	// date.
	timeOnly := isTimeOnly(s)

	hasTime := hasTimePattern(s) ||
		(local.Hour() != 0 || local.Minute() != 0)

	if timeOnly {
		if !hasTime {
			return nil, nil, false
		}
		pt := parsedTime{
			hour:   local.Hour(),
			minute: local.Minute(),
		}
		return nil, &pt, true
	}

	pd := parsedDate{
		month: local.Month(),
		day:   local.Day(),
	}

	// If the input contained an explicit year, use it. Otherwise leave
	// year = 0 so inferYear applies the "current year, bump if stale" rule.
	if yearPattern.MatchString(s) {
		pd.year = local.Year()
	}

	if hasTime {
		pt := parsedTime{
			hour:   local.Hour(),
			minute: local.Minute(),
		}
		return &pd, &pt, true
	}

	return &pd, nil, true
}

// timeIndicator detects explicit time patterns in text. Used to distinguish
// "date with midnight time" from "date without time" since go-dateparser
// returns 00:00 for both.
var timeIndicator = regexp.MustCompile(
	`(?i)(\d{1,2}:\d{2}|\d{1,2}\s*(?:AM|PM|a\.m\.|p\.m\.))`,
)

// hasTimePattern reports whether s contains an explicit time reference.
func hasTimePattern(s string) bool {
	return timeIndicator.MatchString(s)
}

// isTimeOnly reports whether s contains only a time (no date content).
// Examples: "9:30 PM", "21:30", "7:00 PM" → true.
// Examples: "March 5 9:30 PM", "Thu 5th March" → false.
func isTimeOnly(s string) bool {
	if !hasTimePattern(s) {
		return false
	}
	// Strip the time pattern and see if anything date-like remains.
	stripped := timeIndicator.ReplaceAllString(s, "")
	stripped = strings.TrimSpace(stripped)
	// If nothing substantial remains, or only non-date words remain
	// (e.g. "Doors open at ... sharp"), treat as time-only.
	// Check for month names or digit sequences that look like dates.
	if stripped == "" {
		return true
	}
	// If what remains contains a month name or date-like number, it's not time-only.
	return !monthNamePattern.MatchString(stripped) && !yearPattern.MatchString(stripped) &&
		!dateDigitPattern.MatchString(stripped)
}

// dateDigitPattern matches standalone day-of-month numbers (1-31) that
// aren't part of a time pattern.
var dateDigitPattern = regexp.MustCompile(`\b([1-9]|[12]\d|3[01])\b`)

// ── Date range splitting ──────────────────────────────────────────────

// rangeSeparator matches date range separators between two date fragments:
//   - " - " or " – " (with surrounding spaces)
//   - "–" (en-dash without spaces — common in institutional listings like AGA Khan Museum)
//   - " to " (word separator)
//
// Regular hyphen without spaces is NOT matched because it appears inside ISO
// dates (2026-03-05) and day-of-month abbreviations. En-dash (–, U+2013) is
// safe to match without spaces since it never appears in ISO date strings.
const monthNameAlternation = "January|February|March|April|May|June|July|August|September|October|November|December|" +
	"Jan|Feb|Mar|Apr|Jun|Jul|Aug|Sep|Sept|Oct|Nov|Dec"

var rangeSeparator = regexp.MustCompile(
	`\s+[-–]\s+|–|\s+to\s+`,
)

// shortRangePattern matches compact ranges like "March 5-7" or "March 5–7"
// where a month name is followed by day-dash-day.
var shortRangePattern = regexp.MustCompile(
	`(?i)((?:` + monthNameAlternation + `)\.?\s+\d{1,2})(?:st|nd|rd|th)?\s*[-–]\s*(\d{1,2})(?:st|nd|rd|th)?(?:\s*,?\s*(\d{4}))?`,
)

// dayFirstRangePattern matches ranges where one month name applies to both
// days, such as "26 - 28 Jun. 2026" or "13–15 Mar".
var dayFirstRangePattern = regexp.MustCompile(
	`(?i)^(\d{1,2})(?:st|nd|rd|th)?\s*[-–]\s*(\d{1,2})(?:st|nd|rd|th)?\s+` +
		`(` + monthNameAlternation + `)\.?(?:\s*,?\s*(\d{4}))?$`,
)

// splitDateRange splits a text containing a date range into two parts.
// Returns nil if the text is not a date range.
//
// Handles:
//   - "Feb 3, 2026 - Mar 8, 2026"  → ["Feb 3, 2026", "Mar 8, 2026"]
//   - "Feb 3 – Mar 8, 2026"        → ["Feb 3", "Mar 8, 2026"]
//   - "March 5-7"                   → ["March 5", "March 7"]
//   - "March 5-7, 2026"            → ["March 5, 2026", "March 7, 2026"]
func splitDateRange(s string) []string {
	// Same-month day-first ranges put the shared month after both days.
	if m := dayFirstRangePattern.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
		monthName := m[3]
		startPart := m[1] + " " + monthName
		endPart := m[2] + " " + monthName
		if m[4] != "" {
			startPart += " " + m[4]
			endPart += " " + m[4]
		}
		return []string{startPart, endPart}
	}

	// Try short range first: "March 5-7" or "March 5-7, 2026"
	if m := shortRangePattern.FindStringSubmatch(s); m != nil {
		startPart := m[1] // e.g. "March 5"
		endDay := m[2]    // e.g. "7"
		year := m[3]      // e.g. "2026" or ""

		// Extract month name from the start for the end date.
		monthName := extractMonthName(startPart)
		endPart := monthName + " " + endDay

		if year != "" {
			startPart += ", " + year
			endPart += ", " + year
		}
		return []string{startPart, endPart}
	}

	// Try long-form range: "Feb 3 - Mar 8, 2026"
	parts := rangeSeparator.Split(s, 2)
	if len(parts) == 2 {
		left := strings.TrimSpace(parts[0])
		right := strings.TrimSpace(parts[1])
		// Reject splits where neither side has a month name — these are
		// time ranges (e.g. "1 - 3:30 pm") or other non-date splits.
		if left != "" && right != "" &&
			(monthNamePattern.MatchString(left) || monthNamePattern.MatchString(right)) {
			return []string{left, right}
		}
	}

	return nil
}

// monthNamePattern extracts the first month name from a string.
var monthNamePattern = regexp.MustCompile(
	`(?i)(` + monthNameAlternation + `)`,
)

// extractMonthName returns the first month name found in s, or "".
func extractMonthName(s string) string {
	m := monthNamePattern.FindString(s)
	return m
}

// ── Time range splitting ──────────────────────────────────────────────

// ampmPattern extracts AM/PM markers from time strings.
var ampmPattern = regexp.MustCompile(`(?i)\b(am|pm|a\.m\.|p\.m\.)\b`)

// splitTimeRange detects and extracts time ranges like "1 - 3:30 pm" or
// "7:00 - 9:00 PM". Returns parsedTime values for both sides of the range,
// propagating AM/PM markers from one side to the other when needed.
// Returns nil if the string does not look like a time range.
func splitTimeRange(s string, loc *time.Location, now time.Time) []parsedTime {
	// If the string has a month name, it might be a date range — don't
	// treat it as a time range.
	if monthNamePattern.MatchString(s) {
		return nil
	}

	parts := rangeSeparator.Split(s, 2)
	if len(parts) != 2 {
		return nil
	}
	left := strings.TrimSpace(parts[0])
	right := strings.TrimSpace(parts[1])
	if left == "" || right == "" {
		return nil
	}

	// At least one side must have a recognizable time pattern.
	if !hasTimePattern(left) && !hasTimePattern(right) {
		return nil
	}

	// Propagate AM/PM from the side that has it to the side that doesn't.
	leftAMPM := ampmPattern.FindString(left)
	rightAMPM := ampmPattern.FindString(right)
	if leftAMPM == "" && rightAMPM != "" {
		left = left + " " + rightAMPM
	} else if rightAMPM == "" && leftAMPM != "" {
		right = right + " " + leftAMPM
	}

	var times []parsedTime
	for _, ts := range []string{left, right} {
		_, t, ok := parseFuzzy(ts, loc, now)
		if ok && t != nil {
			times = append(times, *t)
		}
	}
	if len(times) == 0 {
		return nil
	}
	return times
}

// ── Assembly helpers ──────────────────────────────────────────────────

// buildDateTime constructs a time.Time from the idx-th date/time pair.
// For idx=0, uses first date + first time. For idx=1, uses second date (or
// first date if only one) + second time (or no time).
func buildDateTime(dates []parsedDate, times []parsedTime, idx int, now time.Time, loc *time.Location) time.Time {
	var d parsedDate
	var t parsedTime
	hasTime := false

	// Pick date: use idx-th if available, else first.
	if idx < len(dates) {
		d = dates[idx]
	} else if len(dates) > 0 {
		d = dates[0]
	} else {
		return time.Time{} // No date at all.
	}

	// Pick time: use idx-th if available.
	if idx < len(times) {
		t = times[idx]
		hasTime = true
	} else if idx == 0 && len(times) > 0 {
		t = times[0]
		hasTime = true
	}

	year := d.year
	if year == 0 {
		year = inferYear(d.month, d.day, now)
	}

	if hasTime {
		return time.Date(year, d.month, d.day, t.hour, t.minute, 0, 0, loc)
	}
	return time.Date(year, d.month, d.day, 0, 0, 0, 0, loc)
}

// inferYear guesses the year for a date with no year specified. Uses the
// current year unless the resulting date would be more than 30 days in the
// past, in which case next year is used.
func inferYear(month time.Month, day int, now time.Time) int {
	candidate := time.Date(now.Year(), month, day, 0, 0, 0, 0, now.Location())
	if candidate.Before(now.AddDate(0, 0, -30)) {
		return now.Year() + 1
	}
	return now.Year()
}

// loadTimezone returns the *time.Location for a timezone name, falling back to UTC.
func loadTimezone(tz string) *time.Location {
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

// ── Utility functions ─────────────────────────────────────────────────

// normalizeWhitespace collapses multiple whitespace chars to a single space
// and trims leading/trailing whitespace.
func normalizeWhitespace(s string) string {
	var b strings.Builder
	inSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteRune(' ')
				inSpace = true
			}
		} else {
			b.WriteRune(r)
			inSpace = false
		}
	}
	return strings.TrimSpace(b.String())
}

// ── Fuzzy RFC 3339 normalization ──────────────────────────────────────

// normalizeZonedTimestamp preserves RFC 3339 and converts timestamps with a
// compact ISO 8601 offset. An empty result leaves other date forms to the caller.
func normalizeZonedTimestamp(s string) string {
	if _, err := time.Parse(time.RFC3339, s); err == nil {
		return s
	}
	// Compact offsets use HHMM. time.Parse accepts out-of-range zone
	// components in some cases, so check their bounds before converting.
	if len(s) < len("2006-01-02T15:04-0700") {
		return ""
	}
	offset := s[len(s)-5:]
	if offset[1:3] > "23" || offset[3:] > "59" {
		return ""
	}
	for _, layout := range []string{"2006-01-02T15:04:05-0700", "2006-01-02T15:04-0700"} {
		if timestamp, err := time.Parse(layout, s); err == nil {
			return timestamp.Format(time.RFC3339Nano)
		}
	}
	return ""
}

// normalizeDateToRFC3339 attempts to convert a human-readable date/time
// string into RFC 3339 format. If the input is already valid RFC 3339, it
// is returned as-is. Partial ISO 8601 strings (no timezone suffix) are
// converted to full RFC 3339 by applying the source timezone.
//
// Examples:
//
//	"Thu 5th March 9:30 PM"      → "2026-03-05T21:30:00-05:00"
//	"March 5, 2026"              → "2026-03-05T00:00:00-05:00"
//	"2026-03-05T21:30:00Z"       → "2026-03-05T21:30:00Z" (passthrough)
//	"2026-03-05T21:30:00"        → "2026-03-05T21:30:00-05:00" (tz applied)
//	"2026-03-05"                 → "2026-03-05T00:00:00-05:00" (tz applied)
func normalizeDateToRFC3339(s string, timezone string, now time.Time) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	if timestamp := normalizeZonedTimestamp(s); timestamp != "" {
		return timestamp, false
	}

	// ISO 8601 without timezone (e.g. "2026-03-05T19:00:00" or "2026-03-05")?
	// Apply the source timezone to produce a full RFC 3339 string — the
	// downstream validation layer requires RFC 3339 with timezone.
	if isPartialISO8601(s) {
		return applyTimezoneToPartialISO8601(s, timezone), false
	}

	// Try to parse as combined date+time text.
	result, _, yearInferred := assembleDateTimeParts([]string{s}, timezone, now)
	return result, yearInferred
}

// applyTimezoneToPartialISO8601 converts a partial ISO 8601 date or datetime
// string (no timezone suffix) to a full RFC 3339 string by interpreting it in
// the given IANA timezone. If timezone is empty, UTC is assumed.
//
// Examples (timezone = "America/Toronto"):
//
//	"2026-03-05"             → "2026-03-05T00:00:00-05:00"
//	"2026-03-05T19:00:00"    → "2026-03-05T19:00:00-04:00" (EDT)
//	"2026-03-05T19:00"       → "2026-03-05T19:00:00-05:00" (EST)
func applyTimezoneToPartialISO8601(s string, timezone string) string {
	loc := loadTimezone(timezone)

	var t time.Time
	var err error

	switch len(s) {
	case 10: // "2026-03-05"
		t, err = time.ParseInLocation("2006-01-02", s, loc)
	case 16: // "2026-03-05T19:00"
		t, err = time.ParseInLocation("2006-01-02T15:04", s, loc)
	case 19: // "2026-03-05T19:00:00"
		t, err = time.ParseInLocation("2006-01-02T15:04:05", s, loc)
	default:
		return s // unexpected length; return unchanged
	}

	if err != nil {
		return s // parse failed; return unchanged
	}
	return t.Format(time.RFC3339)
}

// combineAndNormalizeDateParts is called from NormalizeRawEvent when
// RawEvent has DateParts populated (from date_selectors config). It
// assembles the parts into RFC 3339 start and end dates.
func combineAndNormalizeDateParts(dateParts []string, timezone string, now time.Time) (startDate, endDate string, yearWasInferred bool) {
	return assembleDateTimeParts(dateParts, timezone, now)
}

// normalizeStartDate is a convenience wrapper used by NormalizeRawEvent.
// It handles three cases in priority order:
//  1. DateParts populated → assemble from parts
//  2. StartDate is already RFC 3339 → passthrough
//  3. StartDate is human-readable → fuzzy parse
//
// Returns the RFC 3339 startDate and endDate (endDate may be empty).
func normalizeStartDate(raw RawEvent, timezone string, now time.Time) (startDate, endDate string, yearWasInferred bool) {
	startDate, endDate, yearWasInferred = normalizePrimaryDates(raw, timezone, now)
	if raw.enrichment.startDate != "" {
		startDate = raw.enrichment.startDate
	}
	if raw.enrichment.endDate != "" {
		endDate = raw.enrichment.endDate
	}
	return startDate, endDate, yearWasInferred
}

func normalizePrimaryDates(raw RawEvent, timezone string, now time.Time) (startDate, endDate string, yearWasInferred bool) {
	if raw.ExplicitDate != nil {
		return normalizeExplicitDate(raw.ExplicitDate, timezone, now)
	}
	// Case 1: date_selectors produced DateParts.
	if len(raw.DateParts) > 0 {
		return combineAndNormalizeDateParts(raw.DateParts, timezone, now)
	}

	// Case 2+3: traditional start_date selector.
	var startYearInferred, endYearInferred bool
	startDate, startYearInferred = normalizeDateToRFC3339(raw.StartDate, timezone, now)
	endDate, endYearInferred = normalizeDateToRFC3339(raw.EndDate, timezone, now)
	return startDate, endDate, startYearInferred || endYearInferred
}

// formatTimezone returns a timezone-appropriate suffix for constructing
// RFC 3339 strings manually. Exported only for testing.
func formatTimezone(loc *time.Location, refTime time.Time) string {
	_, offset := refTime.In(loc).Zone()
	if offset == 0 {
		return "Z"
	}
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	hours := offset / 3600
	minutes := (offset % 3600) / 60
	return fmt.Sprintf("%s%02d:%02d", sign, hours, minutes)
}

// isPartialISO8601 reports whether s looks like a partial ISO 8601 date or
// datetime that lacks a timezone suffix. These are already understood by the
// downstream pipeline (time.Parse with layout "2006-01-02T15:04:05" or
// "2006-01-02") and must pass through unchanged — no fuzzy parsing.
//
// Recognized patterns:
//
//	"2026-03-05"               → date-only
//	"2026-03-05T19:00:00"      → datetime without tz
//	"2026-03-05T19:00"         → datetime without seconds
//
// Full RFC 3339 strings (with "Z" or "+05:00") are NOT matched here — those
// are caught earlier by the time.Parse(time.RFC3339, ...) check.
func isPartialISO8601(s string) bool {
	// Must start with YYYY-MM-DD (10 chars minimum).
	if len(s) < 10 {
		return false
	}
	// Verify digit pattern for YYYY-MM-DD.
	for i, c := range s[:10] {
		switch i {
		case 4, 7:
			if c != '-' {
				return false
			}
		default:
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	// Date-only: exactly 10 chars.
	if len(s) == 10 {
		return true
	}
	// Must have 'T' separator for datetime portion.
	if s[10] != 'T' {
		return false
	}
	rest := s[11:]
	// HH:MM or HH:MM:SS (no timezone suffix).
	switch len(rest) {
	case 5: // HH:MM
		return rest[2] == ':' && isDigits(rest[:2]) && isDigits(rest[3:5])
	case 8: // HH:MM:SS
		return rest[2] == ':' && rest[5] == ':' &&
			isDigits(rest[:2]) && isDigits(rest[3:5]) && isDigits(rest[6:8])
	default:
		return false
	}
}

// isDigits reports whether every byte in s is an ASCII digit.
func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

// sourceValueIsAllDay reports whether a raw source date value carries no time
// component, i.e. it is a bare calendar date. Such values are normalised to
// local midnight and must be marked all-day rather than treated as a genuine
// midnight instant.
func sourceValueIsAllDay(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	// Full RFC 3339 → timed instant.
	if normalizeZonedTimestamp(s) != "" {
		return false
	}
	// Partial ISO 8601: date-only (len 10) → all-day; datetime → timed.
	if isPartialISO8601(s) {
		return len(s) == 10
	}
	// Human-readable: all-day unless an explicit time pattern is present.
	return !hasTimePattern(s)
}

// datePartsAreAllDay reports whether a set of extracted date parts describes a
// date without a time component. Any part carrying a time makes the event timed.
func datePartsAreAllDay(parts []string) bool {
	if len(parts) == 0 {
		return false
	}
	hasDate := false
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if normalizeZonedTimestamp(p) != "" {
			return false
		}
		if isPartialISO8601(p) {
			if len(p) != 10 {
				return false
			}
			hasDate = true
			continue
		}
		if hasTimePattern(p) {
			return false
		}
		hasDate = true
	}
	return hasDate
}
