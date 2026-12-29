package scraper

import (
	"fmt"
	"iter"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

// DetailCalendarConfig selects times nested inside day cells and month groups
// on a detail page. DateRange supplies the published year for each month.
type DetailCalendarConfig struct {
	DateRange string `yaml:"date_range" json:"date_range"`
	Month     string `yaml:"month" json:"month"`
	MonthAttr string `yaml:"month_attr,omitempty" json:"month_attr,omitempty"`
	Day       string `yaml:"day" json:"day"`
	Time      string `yaml:"time" json:"time"`
}

func validateDetailCalendar(source SourceConfig) []string {
	detail := source.Selectors.DetailPages
	calendar := detail.Calendar
	var errs []string
	for _, field := range []struct{ name, selector string }{
		{"date_range", calendar.DateRange}, {"month", calendar.Month},
		{"day", calendar.Day}, {"time", calendar.Time},
	} {
		if _, err := cascadia.Compile(field.selector); err != nil {
			errs = append(errs, fmt.Sprintf("detail_pages.calendar.%s: valid CSS selector required", field.name))
		}
	}
	if detail.Selectors != nil {
		errs = append(errs, "detail_pages.calendar cannot be combined with detail_pages.selectors")
	}
	if source.Selectors.OccurrenceID != "" || source.Selectors.OccurrenceIDFromStart {
		errs = append(errs, "detail_pages.calendar cannot be combined with occurrence ID selectors")
	}
	if source.Enrich != nil {
		errs = append(errs, "detail_pages.calendar cannot be combined with enrich")
	}
	return errs
}

func extractDetailCalendar(doc *goquery.Document, cfg DetailCalendarConfig, timezone string, now time.Time) ([]RawEvent, error) {
	rangeSelection := doc.Find(cfg.DateRange)
	if rangeSelection.Length() != 1 {
		return nil, fmt.Errorf("calendar date range selector must match one element")
	}
	loc := loadTimezone(timezone)
	years, err := calendarMonthYears(calendarText(rangeSelection.Nodes[0].Descendants()), loc, now)
	if err != nil {
		return nil, err
	}

	starts := map[time.Time]struct{}{}
	for _, monthSelection := range doc.Find(cfg.Month).EachIter() {
		monthText := directCalendarText(monthSelection)
		if cfg.MonthAttr != "" {
			monthText, _ = monthSelection.Attr(cfg.MonthAttr)
		}
		month := calendarMonth(monthText)
		year := years[month]
		for _, daySelection := range monthSelection.Find(cfg.Day).EachIter() {
			times := daySelection.Find(cfg.Time)
			if times.Length() == 0 {
				continue
			}
			day, err := strconv.Atoi(directCalendarText(daySelection))
			if err != nil || year == 0 || day < 1 || day > 31 {
				return nil, fmt.Errorf("calendar has a day without an unambiguous date")
			}
			for _, showTime := range times.EachIter() {
				start, err := calendarStart(year, month, day, calendarText(showTime.Nodes[0].Descendants()), loc)
				if err != nil {
					return nil, err
				}
				starts[start] = struct{}{}
			}
		}
	}
	if len(starts) == 0 {
		return nil, fmt.Errorf("calendar has no selected showtimes")
	}
	sorted := make([]time.Time, 0, len(starts))
	for start := range starts {
		sorted = append(sorted, start)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Before(sorted[j]) })
	rows := make([]RawEvent, 0, len(sorted))
	for _, start := range sorted {
		rows = append(rows, RawEvent{StartDate: start.Format(time.RFC3339)})
	}
	return rows, nil
}

// Preserve text-node boundaries so an adjacent badge cannot turn "7:00 pm"
// into "7:00 pmPreview" and obscure its meridiem.
func calendarText(nodes iter.Seq[*html.Node]) string {
	var text []string
	for node := range nodes {
		if node.Type == html.TextNode {
			text = append(text, node.Data)
		}
	}
	return normalizeWhitespace(strings.Join(text, " "))
}

func directCalendarText(selection *goquery.Selection) string {
	return calendarText(selection.Nodes[0].ChildNodes())
}

func calendarMonth(text string) time.Month {
	text = strings.TrimSuffix(strings.TrimSpace(text), ".")
	if month, err := strconv.Atoi(text); err == nil && month >= 1 && month <= 12 {
		return time.Month(month)
	}
	if strings.EqualFold(text, "Sept") {
		return time.September
	}
	for month := time.January; month <= time.December; month++ {
		name := month.String()
		if strings.EqualFold(text, name) || strings.EqualFold(text, name[:3]) {
			return month
		}
	}
	return 0
}

var calendarDate = regexp.MustCompile(`\b` + monthNamePattern.String() + `\.?\s+\d{1,2}(?:st|nd|rd|th)?(?:\s*,?\s+\d{4})?\b`)

func calendarMonthYears(value string, loc *time.Location, now time.Time) (map[time.Month]int, error) {
	parts := calendarDate.FindAllString(value, -1)
	if len(parts) < 2 {
		if compact := splitDateRange(value); len(compact) == 2 {
			parts = compact
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("calendar requires a published date or date range")
	}
	dates := make([]parsedDate, 0, len(parts))
	for _, part := range parts {
		date, _, _ := parseFuzzy(calendarDate.FindString(part), loc, now)
		if date == nil {
			return nil, fmt.Errorf("calendar requires a published date or date range")
		}
		dates = append(dates, *date)
	}
	first, last := dates[0], dates[len(dates)-1]
	if first.year == 0 && last.year == 0 {
		return nil, fmt.Errorf("calendar date range requires an explicit year")
	}
	if first.year == 0 {
		first.year = last.year
		if first.month > last.month {
			first.year--
		}
	}
	if last.year == 0 {
		last.year = first.year
		if last.month < first.month {
			last.year++
		}
	}
	monthCount := (last.year-first.year)*12 + int(last.month-first.month) + 1
	if monthCount < 1 || monthCount > 12 || (monthCount == 1 && first.day > last.day) {
		return nil, fmt.Errorf("calendar date range does not uniquely identify each month")
	}
	years := make(map[time.Month]int, monthCount)
	month := time.Date(first.year, first.month, 1, 0, 0, 0, 0, loc)
	for i := 0; i < monthCount; i++ {
		years[month.Month()] = month.Year()
		month = month.AddDate(0, 1, 0)
	}
	for _, date := range dates {
		if date.year != 0 && years[date.month] != date.year {
			return nil, fmt.Errorf("calendar dates disagree on the year of %s", date.month)
		}
	}
	return years, nil
}

var calendarClock = regexp.MustCompile(`(?i)\b(?:([0-9]{1,2})(?::([0-9]{2}))?\s*([ap])\.?m\.?|([0-9]{1,2}):([0-9]{2}))\b`)

func calendarStart(year int, month time.Month, day int, value string, loc *time.Location) (time.Time, error) {
	matches := calendarClock.FindAllStringSubmatch(normalizeWhitespace(value), 2)
	if len(matches) != 1 {
		return time.Time{}, fmt.Errorf("calendar showtime must contain one time")
	}
	match := matches[0]
	hour, minute := match[4], match[5]
	if match[3] != "" {
		hour, minute = match[1], match[2]
	}
	h, _ := strconv.Atoi(hour)
	m, _ := strconv.Atoi(minute)
	if h > 23 || m > 59 || (match[3] != "" && (h < 1 || h > 12)) {
		return time.Time{}, fmt.Errorf("calendar showtime is invalid")
	}
	if match[3] != "" {
		h %= 12
		if strings.EqualFold(match[3], "p") {
			h += 12
		}
	}
	start := time.Date(year, month, day, h, m, 0, 0, loc)
	if start.Day() != day || start.Month() != month || start.Hour() != h || start.Minute() != m {
		return time.Time{}, fmt.Errorf("calendar date or local showtime is invalid")
	}
	return start, nil
}
