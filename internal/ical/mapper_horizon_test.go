package ical

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMapToEventInputs_DiscreteHorizon(t *testing.T) {
	t.Parallel()
	opts := defaultMapperOpts()

	event := func(uid string, days int) ParsedEvent {
		start := opts.Now.AddDate(0, 0, days)
		return ParsedEvent{UID: uid, Summary: uid, Start: start, End: start.Add(time.Hour)}
	}
	malformed := event("malformed", 121)
	malformed.RRULE = "FREQ=NOTVALID"
	cal := &ParsedCalendar{Events: []ParsedEvent{
		event("within", 119),
		event("at-boundary", 120),
		event("beyond", 121),
		malformed,
	}}

	results, warnings, err := MapToEventInputs(t.Context(), cal, opts)
	require.NoError(t, err)
	require.Len(t, results, 2)
	require.Equal(t, "within", results[0].Source.EventID)
	require.Equal(t, "at-boundary", results[1].Source.EventID)
	require.Contains(t, warnings, "skipped event beyond the 120-day horizon (UID: beyond)")
	require.Contains(t, warnings, "skipped event beyond the 120-day horizon (UID: malformed)")
}

func TestMapToEventInputs_SourceHorizonOverrides(t *testing.T) {
	t.Parallel()
	short, long, disabled := int32(30), int32(150), int32(0)
	for _, tc := range []struct {
		name     string
		global   int
		override *int32
		wantIDs  []string
	}{
		{
			name:    "uses the 90-day RRULE default and 120-day discrete default",
			wantIDs: []string{"discrete-100", "recurring-89"},
		},
		{
			name:    "keeps global RRULE configuration when omitted",
			global:  40,
			wantIDs: []string{"discrete-100"},
		},
		{
			name:     "shorter source window overrides both defaults",
			override: &short,
		},
		{
			name:     "longer source window overrides both defaults",
			override: &long,
			wantIDs:  []string{"discrete-100", "discrete-140", "recurring-89", "recurring-91"},
		},
		{
			name:     "explicit zero disables the horizon for all events",
			override: &disabled,
			wantIDs: []string{
				"discrete-100", "discrete-140", "discrete-200", "recurring-89", "recurring-91", "recurring-200",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := defaultMapperOpts()
			opts.HorizonDays = tc.global
			opts.SourceHorizonDays = tc.override

			event := func(uid string, days int, rule string) ParsedEvent {
				start := opts.Now.AddDate(0, 0, days)
				return ParsedEvent{UID: uid, Summary: uid, Start: start, End: start.Add(time.Hour), RRULE: rule}
			}
			cal := &ParsedCalendar{Events: []ParsedEvent{
				event("discrete-100", 100, ""),
				event("discrete-140", 140, ""),
				event("discrete-200", 200, ""),
				event("recurring-89", 89, "FREQ=DAILY;COUNT=1"),
				event("recurring-91", 91, "FREQ=DAILY;COUNT=1"),
				event("recurring-200", 200, "FREQ=DAILY;COUNT=1"),
			}}

			results, _, err := MapToEventInputs(t.Context(), cal, opts)
			require.NoError(t, err)
			var names []string
			for _, result := range results {
				names = append(names, result.Name)
			}
			require.Equal(t, tc.wantIDs, names)
		})
	}
}

func TestMapToEventInputs_DisabledHorizonRetainsOccurrenceCap(t *testing.T) {
	t.Parallel()
	opts := defaultMapperOpts()
	disabled := int32(0)
	opts.SourceHorizonDays = &disabled
	opts.MaxOccurrences = 2
	start := opts.Now.AddDate(0, 0, 200)
	cal := &ParsedCalendar{Events: []ParsedEvent{{
		UID: "infinite", Summary: "Weekly", Start: start, End: start.Add(time.Hour), RRULE: "FREQ=WEEKLY",
	}}}

	results, warnings, err := MapToEventInputs(t.Context(), cal, opts)
	require.NoError(t, err)
	require.Len(t, results, 2)
	require.Contains(t, warnings, "RRULE capped at 2 occurrences (UID: infinite)")
}

func TestMapToEventInputs_HorizonUsesMappedStart(t *testing.T) {
	t.Parallel()
	opts := defaultMapperOpts()
	horizon := int32(30)
	opts.SourceHorizonDays = &horizon
	limit := opts.Now.AddDate(0, 0, 30)
	original := limit.AddDate(0, 0, -1)
	beyond := limit.Add(time.Hour)
	// On the cutoff date, midnight in Toronto starts after the UTC cutoff.
	floating := time.Date(limit.Year(), limit.Month(), limit.Day(), 0, 0, 0, 0, time.Local)
	cal := &ParsedCalendar{Events: []ParsedEvent{
		{UID: "floating", Summary: "Floating", Start: floating, End: floating.Add(time.Hour)},
		{UID: "moved", Summary: "Original", Start: original, End: original.Add(time.Hour), RRULE: "FREQ=WEEKLY;COUNT=1"},
		{UID: "moved", Summary: "Moved", RecurrenceID: original, Start: beyond, End: beyond.Add(time.Hour)},
	}}

	results, warnings, err := MapToEventInputs(t.Context(), cal, opts)
	require.NoError(t, err)
	require.Empty(t, results)
	require.Contains(t, warnings, "skipped event beyond the 30-day horizon (UID: floating)")
	require.Contains(t, warnings, "skipped event beyond the 30-day horizon (UID: moved)")
}
