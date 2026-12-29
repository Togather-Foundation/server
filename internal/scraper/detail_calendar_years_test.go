package scraper

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCalendarMonthYearsUsesPublishedDates(t *testing.T) {
	for _, test := range []struct {
		name string
		text string
		want map[time.Month]int
	}{
		{"year on end", "Dec. 20 – Jan. 3, 2027", map[time.Month]int{time.December: 2026, time.January: 2027}},
		{"year on start", "Dec. 20, 2027 – Jan. 3", map[time.Month]int{time.December: 2027, time.January: 2028}},
		{"separate dates", "Sept. 26, 2026 (sold out) Family Day, Feb. 15, 2027", map[time.Month]int{
			time.September: 2026, time.October: 2026, time.November: 2026, time.December: 2026,
			time.January: 2027, time.February: 2027,
		}},
		{"separate periods", "Sept. 20, 2026 – Oct. 25, 2026. Session 2: Jan. 31, 2027 – Mar. 7, 2027", map[time.Month]int{
			time.September: 2026, time.October: 2026, time.November: 2026, time.December: 2026,
			time.January: 2027, time.February: 2027, time.March: 2027,
		}},
		{"repeated month across years", "Mar. 16, 2026 – Apr. 18, 2027", nil},
		{"conflicting interior year", "Sept. 20, 2026 – Oct. 25, 2028. Session 2: Jan. 31, 2027 – Mar. 7, 2027", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			years, err := calendarMonthYears(test.text, time.UTC, time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC))
			if test.want == nil {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, test.want, years)
		})
	}
}

func TestValidateDetailCalendarSelectors(t *testing.T) {
	detail := DetailPagesConfig{
		MaxPages: 1,
		Name:     "h1",
		Calendar: &DetailCalendarConfig{DateRange: ".range", Month: "table", Day: "td", Time: "time"},
	}
	source := SourceConfig{
		Name: "test",
		URL:  "https://example.org/shows/",
		Tier: 1,
		Selectors: SelectorConfig{
			EventList: ".show", Name: "h2", URL: "a", DetailPages: &detail,
		},
	}
	for _, test := range []struct {
		field     string
		value     *string
		errorText string
	}{
		{"detail title", &detail.Name, "detail_pages.name: valid CSS selector required"},
		{"calendar range", &detail.Calendar.DateRange, "detail_pages.calendar.date_range: valid CSS selector required"},
	} {
		t.Run(test.field, func(t *testing.T) {
			valid := *test.value
			*test.value = "["
			defer func() { *test.value = valid }()
			require.ErrorContains(t, ValidateConfig(source), test.errorText)
		})
	}
}
