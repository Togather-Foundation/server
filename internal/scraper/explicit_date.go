package scraper

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// DateFieldSelector extracts one explicitly typed date or time value. A capture
// pattern, when provided, must contain exactly one capturing group.
type DateFieldSelector struct {
	Selector string `yaml:"selector" json:"selector"`
	Pattern  string `yaml:"pattern,omitempty" json:"pattern,omitempty"`
}

type ExplicitDateConfig struct {
	Date            DateFieldSelector `yaml:"date" json:"date"`
	StartTime       DateFieldSelector `yaml:"start_time,omitempty" json:"start_time,omitempty"`
	EndTime         DateFieldSelector `yaml:"end_time,omitempty" json:"end_time,omitempty"`
	DoorsTime       DateFieldSelector `yaml:"doors_time,omitempty" json:"doors_time,omitempty"`
	UseDoorsAsStart bool              `yaml:"use_doors_as_start,omitempty" json:"use_doors_as_start,omitempty"`
}

type ExplicitDateValues struct {
	Date, StartTime, EndTime, DoorsTime string
	UseDoorsAsStart                     bool
	StartTimeRequired                   bool
}

func extractExplicitDate(s *goquery.Selection, cfg *ExplicitDateConfig) *ExplicitDateValues {
	if cfg == nil {
		return nil
	}
	get := func(f DateFieldSelector) string {
		if f.Selector == "" {
			return ""
		}
		value := extractTextOrAttrFromSelection(s, f.Selector)
		if f.Pattern != "" {
			re, err := regexp.Compile(f.Pattern)
			if err != nil {
				return ""
			}
			match := re.FindStringSubmatch(value)
			if len(match) != 2 {
				return ""
			}
			value = match[1]
		}
		return strings.TrimSpace(value)
	}
	return &ExplicitDateValues{Date: get(cfg.Date), StartTime: get(cfg.StartTime), EndTime: get(cfg.EndTime), DoorsTime: get(cfg.DoorsTime), UseDoorsAsStart: cfg.UseDoorsAsStart, StartTimeRequired: cfg.StartTime.Selector != ""}
}

var malformedMeridiem = regexp.MustCompile(`(?i)\b(\d{1,2}):\s*(am|pm)\b`)

func explicitTime(value string, loc *time.Location, now time.Time) *parsedTime {
	value = malformedMeridiem.ReplaceAllString(value, "${1}:00 ${2}")
	_, t, ok := parseFuzzy(value, loc, now)
	if !ok {
		return nil
	}
	return t
}

func normalizeExplicitDate(v *ExplicitDateValues, timezone string, now time.Time) (string, string, bool) {
	loc := loadTimezone(timezone)
	dateText := strings.TrimSpace(v.Date)
	var d *parsedDate
	if dt, err := time.Parse("20060102", dateText); err == nil {
		d = &parsedDate{year: dt.Year(), month: dt.Month(), day: dt.Day()}
	} else if dt, err := time.Parse("2006-01-02", dateText); err == nil {
		d = &parsedDate{year: dt.Year(), month: dt.Month(), day: dt.Day()}
	} else {
		d, _, _ = parseFuzzy(dateText, loc, now)
	}
	if d == nil {
		return "", "", false
	}
	startText := v.StartTime
	if startText == "" && v.UseDoorsAsStart {
		startText = v.DoorsTime
	}
	if startText == "" && (v.StartTimeRequired || v.UseDoorsAsStart) {
		return "", "", false
	}
	start := explicitTime(startText, loc, now)
	if startText != "" && start == nil {
		return "", "", false
	}
	var times []parsedTime
	if start != nil {
		times = append(times, *start)
	}
	startDT := buildDateTime([]parsedDate{*d}, times, 0, now.In(loc), loc)
	end := explicitTime(v.EndTime, loc, now)
	endString := ""
	if end != nil && start != nil {
		endDT := time.Date(startDT.Year(), startDT.Month(), startDT.Day(), end.hour, end.minute, 0, 0, loc)
		if endDT.Before(startDT) {
			endDT = endDT.AddDate(0, 0, 1)
		}
		endString = endDT.Format(time.RFC3339)
	}
	return startDT.Format(time.RFC3339), endString, d.year == 0
}

func explicitDoorTime(raw RawEvent, timezone string, now time.Time) string {
	if raw.ExplicitDate == nil || raw.ExplicitDate.DoorsTime == "" {
		return ""
	}
	v := *raw.ExplicitDate
	v.StartTime = v.DoorsTime
	v.EndTime = ""
	start, _, _ := normalizeExplicitDate(&v, timezone, now)
	return start
}

func validateExplicitDate(c *ExplicitDateConfig) []string {
	if c == nil {
		return nil
	}
	var errs []string
	if strings.TrimSpace(c.Date.Selector) == "" {
		errs = append(errs, "selectors.explicit_date.date.selector: required")
	}
	for name, field := range map[string]DateFieldSelector{"date": c.Date, "start_time": c.StartTime, "end_time": c.EndTime, "doors_time": c.DoorsTime} {
		if field.Pattern == "" {
			continue
		}
		re, err := regexp.Compile(field.Pattern)
		if err != nil || re.NumSubexp() != 1 {
			errs = append(errs, fmt.Sprintf("selectors.explicit_date.%s.pattern: must be a valid regex with exactly one capture group", name))
		}
	}
	return errs
}
