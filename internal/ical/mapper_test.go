package ical

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
)

// defaultMapperOpts returns MapperOptions for tests with sensible defaults.
// The fixed clock keeps spring 2026 fixture dates inside the default horizon.
// Tests that need a different reference time set opts.Now explicitly.
func defaultMapperOpts() MapperOptions {
	return MapperOptions{
		SourceURL:   "https://example.com/feed.ics",
		SourceName:  "test-source",
		TrustLevel:  5,
		License:     "CC0-1.0",
		Timezone:    "America/Toronto",
		CountryCode: "CA",
		Now:         time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
	}
}

func TestMapToEventInputs_BasicFieldMapping(t *testing.T) {
	t.Parallel()

	toronto, _ := time.LoadLocation("America/Toronto")
	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:            "basic-001",
				Summary:        "Community Meetup",
				Description:    "A great gathering",
				Location:       "Toronto Public Library",
				URL:            "https://example.com/meetup",
				Start:          time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:            time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
				Organizer:      "Jane Smith",
				OrganizerEmail: "jane@example.com",
				Categories:     []string{"Community", "Social"},
				GeoLat:         43.6532,
				GeoLon:         -79.3832,
				HasGeo:         true,
				Status:         "CONFIRMED",
			},
		},
	}

	opts := defaultMapperOpts()
	_ = toronto

	results, warnings, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warnings) != 0 {
		t.Errorf("unexpected warnings: %v", warnings)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	ei := results[0]

	// Name
	if ei.Name != "Community Meetup" {
		t.Errorf("Name = %q, want %q", ei.Name, "Community Meetup")
	}

	// Description
	if ei.Description != "A great gathering" {
		t.Errorf("Description = %q, want %q", ei.Description, "A great gathering")
	}

	// StartDate / EndDate
	wantStart := "2026-04-15T19:00:00Z"
	if ei.StartDate != wantStart {
		t.Errorf("StartDate = %q, want %q", ei.StartDate, wantStart)
	}
	wantEnd := "2026-04-15T21:00:00Z"
	if ei.EndDate != wantEnd {
		t.Errorf("EndDate = %q, want %q", ei.EndDate, wantEnd)
	}

	// URL
	if ei.URL != "https://example.com/meetup" {
		t.Errorf("URL = %q", ei.URL)
	}

	// Location
	if ei.Location == nil {
		t.Fatal("Location is nil")
	}
	if ei.Location.Name != "Toronto Public Library" {
		t.Errorf("Location.Name = %q", ei.Location.Name)
	}
	if ei.Location.Latitude != 43.6532 {
		t.Errorf("Location.Latitude = %f", ei.Location.Latitude)
	}
	if ei.Location.Longitude != -79.3832 {
		t.Errorf("Location.Longitude = %f", ei.Location.Longitude)
	}

	// Organizer
	if ei.Organizer == nil {
		t.Fatal("Organizer is nil")
	}
	if ei.Organizer.Name != "Jane Smith" {
		t.Errorf("Organizer.Name = %q", ei.Organizer.Name)
	}
	if ei.Organizer.Email != "jane@example.com" {
		t.Errorf("Organizer.Email = %q", ei.Organizer.Email)
	}

	// Keywords
	if len(ei.Keywords) != 2 || ei.Keywords[0] != "Community" || ei.Keywords[1] != "Social" {
		t.Errorf("Keywords = %v, want [Community Social]", ei.Keywords)
	}

	// Source
	if ei.Source == nil {
		t.Fatal("Source is nil")
	}
	if ei.Source.EventID != "basic-001" {
		t.Errorf("Source.EventID = %q, want %q", ei.Source.EventID, "basic-001")
	}
	if ei.Source.URL != "https://example.com/feed.ics" {
		t.Errorf("Source.URL = %q", ei.Source.URL)
	}
	if ei.Source.Name != "test-source" {
		t.Errorf("Source.Name = %q", ei.Source.Name)
	}
	if ei.Source.License != "CC0-1.0" {
		t.Errorf("Source.License = %q", ei.Source.License)
	}

	// License
	if ei.License != "CC0-1.0" {
		t.Errorf("License = %q", ei.License)
	}

	// Timed event must not be marked all-day.
	if ei.AllDay {
		t.Error("AllDay = true, want false for a timed event")
	}
}

func TestMapToEventInputs_FloatingTimeWithFallback(t *testing.T) {
	t.Parallel()

	// Floating time: parsed in time.Local, should be re-interpreted in the
	// configured fallback timezone.
	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "float-001",
				Summary: "Floating Event",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.Local),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.Local),
			},
		},
	}

	opts := defaultMapperOpts()
	opts.Timezone = "America/Toronto"

	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	ei := results[0]

	// The time should be 19:00 in America/Toronto, not UTC or Local.
	toronto, _ := time.LoadLocation("America/Toronto")
	wantStart := time.Date(2026, 4, 15, 19, 0, 0, 0, toronto).Format(time.RFC3339)
	if ei.StartDate != wantStart {
		t.Errorf("StartDate = %q, want %q", ei.StartDate, wantStart)
	}
}

func TestMapToEventInputs_AllDayEvent(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "allday-001",
				Summary: "Conference Day",
				Start:   time.Date(2026, 4, 15, 0, 0, 0, 0, time.Local),
				End:     time.Date(2026, 4, 16, 0, 0, 0, 0, time.Local),
				AllDay:  true,
			},
		},
	}

	opts := defaultMapperOpts()
	opts.Timezone = "America/Toronto"

	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	ei := results[0]

	// All-day marker must be preserved through the mapper.
	if !ei.AllDay {
		t.Errorf("AllDay = false, want true")
	}

	// All-day: floating time re-interpreted in source TZ.
	// Should produce midnight in America/Toronto as RFC 3339.
	toronto, _ := time.LoadLocation("America/Toronto")
	wantStart := time.Date(2026, 4, 15, 0, 0, 0, 0, toronto).Format(time.RFC3339)
	if ei.StartDate != wantStart {
		t.Errorf("StartDate = %q, want %q", ei.StartDate, wantStart)
	}
}

func TestMapToEventInputs_HTMLStripping(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:         "html-001",
				Summary:     "HTML <b>Event</b>",
				Description: "<h1>Welcome</h1><p>This is <strong>bold</strong>.</p><script>alert('xss')</script>",
				Start:       time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:         time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	ei := results[0]

	// sanitize.Text strips all HTML.
	if ei.Name != "HTML Event" {
		t.Errorf("Name = %q, want %q", ei.Name, "HTML Event")
	}
	// Description should have HTML tags stripped.
	if containsHTML(ei.Description) {
		t.Errorf("Description still contains HTML: %q", ei.Description)
	}
}

func TestMapToEventInputs_GEOParsing(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "geo-001",
				Summary: "GEO Event",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
				GeoLat:  43.6532,
				GeoLon:  -79.3832,
				HasGeo:  true,
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	if results[0].Location == nil {
		t.Fatal("Location is nil")
	}
	if results[0].Location.Latitude != 43.6532 {
		t.Errorf("Latitude = %f, want 43.6532", results[0].Location.Latitude)
	}
	if results[0].Location.Longitude != -79.3832 {
		t.Errorf("Longitude = %f, want -79.3832", results[0].Location.Longitude)
	}
}

func TestMapToEventInputs_CategoriesMultiValueFiltering(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:        "cat-001",
				Summary:    "Category Event",
				Start:      time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:        time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
				Categories: []string{"Music", "Jazz", "", "  ", "Blues"},
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	// Empty strings and whitespace-only should be filtered.
	wantKeywords := []string{"Music", "Jazz", "Blues"}
	if len(results[0].Keywords) != len(wantKeywords) {
		t.Fatalf("Keywords = %v, want %v", results[0].Keywords, wantKeywords)
	}
	for i, kw := range results[0].Keywords {
		if kw != wantKeywords[i] {
			t.Errorf("Keywords[%d] = %q, want %q", i, kw, wantKeywords[i])
		}
	}
}

func TestMapToEventInputs_CancelledSkipped(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "cancel-001",
				Summary: "Cancelled Event",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
				Status:  "CANCELLED",
			},
			{
				UID:     "active-001",
				Summary: "Active Event",
				Start:   time.Date(2026, 4, 16, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 16, 21, 0, 0, 0, time.UTC),
				Status:  "CONFIRMED",
			},
		},
	}

	results, warnings, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Cancelled events are debug-logged, not warned.
	if len(results) != 1 {
		t.Fatalf("expected 1 result (cancelled skipped), got %d", len(results))
	}
	if results[0].Name != "Active Event" {
		t.Errorf("Name = %q, want %q", results[0].Name, "Active Event")
	}
	// No warnings for cancelled events.
	for _, w := range warnings {
		if contains(w, "CANCELLED") || contains(w, "cancel") {
			t.Errorf("unexpected warning about cancelled event: %s", w)
		}
	}
}

func TestMapToEventInputs_DefaultLocation(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "noloc-001",
				Summary: "No Location Event",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
				// No Location, no GEO.
			},
		},
	}

	opts := defaultMapperOpts()
	opts.DefaultLocation = &events.PlaceInput{
		Name:            "Default Venue",
		AddressLocality: "Toronto",
		AddressRegion:   "ON",
	}

	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	if results[0].Location == nil {
		t.Fatal("Location is nil, expected default")
	}
	if results[0].Location.Name != "Default Venue" {
		t.Errorf("Location.Name = %q, want %q", results[0].Location.Name, "Default Venue")
	}
}

func TestMapToEventInputs_URLNonHTTP(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "url-001",
				Summary: "FTP URL Event",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
				URL:     "ftp://example.com/event",
			},
		},
	}

	results, warnings, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	// Non-http(s) URL should be skipped.
	if results[0].URL != "" {
		t.Errorf("URL = %q, want empty (non-http skipped)", results[0].URL)
	}
	if len(warnings) == 0 {
		t.Error("expected warning for non-http URL")
	}
}

func TestMapToEventInputs_WebcalNormalization(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "webcal-001",
				Summary: "Webcal Event",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
				URL:     "webcal://example.com/events.ics",
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	// webcal:// should be normalized to https://.
	if results[0].URL != "https://example.com/events.ics" {
		t.Errorf("URL = %q, want %q", results[0].URL, "https://example.com/events.ics")
	}
}

func TestMapToEventInputs_OrganizerCNAndEmail(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:            "org-001",
				Summary:        "Organizer Event",
				Start:          time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:            time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
				Organizer:      "Jane Smith",
				OrganizerEmail: "jane@example.com",
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	org := results[0].Organizer
	if org == nil {
		t.Fatal("Organizer is nil")
	}
	if org.Name != "Jane Smith" {
		t.Errorf("Organizer.Name = %q", org.Name)
	}
	if org.Email != "jane@example.com" {
		t.Errorf("Organizer.Email = %q", org.Email)
	}
}

func TestMapToEventInputs_OrganizerNoCN(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:            "org-nocn-001",
				Summary:        "No CN Event",
				Start:          time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:            time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
				OrganizerEmail: "jane@example.com",
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	org := results[0].Organizer
	if org == nil {
		t.Fatal("Organizer is nil")
	}
	// Fallback: use email local-part as name.
	if org.Name != "jane" {
		t.Errorf("Organizer.Name = %q, want %q (email local-part fallback)", org.Name, "jane")
	}
}

func TestMapToEventInputs_DurationEndDate(t *testing.T) {
	t.Parallel()

	// Start + Duration computed by parse.go → End is already set.
	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:      "dur-001",
				Summary:  "Duration Event",
				Start:    time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:      time.Date(2026, 4, 15, 21, 30, 0, 0, time.UTC),
				Duration: 2*time.Hour + 30*time.Minute,
			},
		},
	}

	opts := defaultMapperOpts()
	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantEnd := "2026-04-15T21:30:00Z"
	if results[0].EndDate != wantEnd {
		t.Errorf("EndDate = %q, want %q", results[0].EndDate, wantEnd)
	}
}

func TestMapToEventInputs_RecurrenceIDException(t *testing.T) {
	t.Parallel()

	masterStart := time.Date(2026, 5, 5, 10, 0, 0, 0, time.UTC) // a Tuesday
	exceptionOriginal := masterStart.AddDate(0, 0, 7)           // second occurrence
	exceptionNew := exceptionOriginal.Add(4 * time.Hour)        // rescheduled 4h later

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "rec-001",
				Summary: "Weekly Meeting",
				Start:   masterStart,
				End:     masterStart.Add(time.Hour),
				RRULE:   "FREQ=WEEKLY;COUNT=3",
			},
			{
				UID:          "rec-001",
				Summary:      "Rescheduled Meeting",
				RecurrenceID: exceptionOriginal,
				Start:        exceptionNew,
				End:          exceptionNew.Add(time.Hour),
			},
		},
	}

	opts := defaultMapperOpts()

	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should have 3 occurrences (COUNT=3), with the second replaced by exception.
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	// All should have composite Source.EventID (UID:startDate).
	for _, r := range results {
		if r.Source.EventID == "rec-001" {
			t.Errorf("Source.EventID should be composite, got bare UID %q", r.Source.EventID)
		}
	}

	// Find the rescheduled one.
	var found bool
	for _, r := range results {
		if r.Name == "Rescheduled Meeting" {
			found = true
			wantStart := exceptionNew.Format(time.RFC3339)
			if r.StartDate != wantStart {
				t.Errorf("exception StartDate = %q, want %q", r.StartDate, wantStart)
			}
		}
	}
	if !found {
		t.Error("expected to find rescheduled meeting in results")
	}
}

// TestMapToEventInputs_RecurrenceIDException_PastReschedule verifies that a
// RECURRENCE-ID exception rescheduled to a past time is filtered out, while
// the remaining future occurrences are still included.
func TestMapToEventInputs_RecurrenceIDException_PastReschedule(t *testing.T) {
	t.Parallel()

	anchor := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	// Master weekly event starting after anchor; three occurrences.
	masterStart := time.Date(2026, 6, 3, 10, 0, 0, 0, time.UTC) // a Wednesday
	secondOccurrence := masterStart.AddDate(0, 0, 7)

	// Exception reschedules the second occurrence to a time before anchor.
	exceptionPastStart := anchor.Add(-48 * time.Hour)

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "reschedule-past-001",
				Summary: "Weekly Event",
				Start:   masterStart,
				End:     masterStart.Add(time.Hour),
				RRULE:   "FREQ=WEEKLY;COUNT=3",
			},
			{
				UID:          "reschedule-past-001",
				Summary:      "Moved To Past",
				RecurrenceID: secondOccurrence,
				Start:        exceptionPastStart,
				End:          exceptionPastStart.Add(time.Hour),
			},
		},
	}

	opts := defaultMapperOpts()
	opts.Now = anchor

	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The exception (rescheduled to the past) should be excluded.
	// Occurrences 1 and 3 are future — expect 2 results.
	if len(results) != 2 {
		t.Fatalf("expected 2 results (past exception excluded), got %d", len(results))
	}
	for _, r := range results {
		if r.Name == "Moved To Past" {
			t.Error("past-rescheduled exception should have been filtered out")
		}
	}
}

// TestMapToEventInputs_RRuleParseFailure_PastFiltered verifies that when RRULE
// expansion fails (malformed rule), the event falls back to single-event
// treatment and is still subject to the past-event filter.
func TestMapToEventInputs_RRuleParseFailure_PastFiltered(t *testing.T) {
	t.Parallel()

	anchor := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "bad-rrule-past-001",
				Summary: "Past Event With Bad RRULE",
				Start:   anchor.Add(-48 * time.Hour),
				End:     anchor.Add(-24 * time.Hour),
				RRULE:   "FREQ=NOTVALID",
			},
			{
				UID:     "bad-rrule-future-001",
				Summary: "Future Event With Bad RRULE",
				Start:   anchor.Add(24 * time.Hour),
				End:     anchor.Add(26 * time.Hour),
				RRULE:   "FREQ=NOTVALID",
			},
		},
	}

	opts := defaultMapperOpts()
	opts.Now = anchor

	results, warnings, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(warnings) != 2 {
		t.Errorf("expected 2 RRULE warnings, got %d: %v", len(warnings), warnings)
	}
	// Past event should be filtered; future event should be included.
	if len(results) != 1 {
		t.Fatalf("expected 1 result (future only), got %d", len(results))
	}
	if results[0].Source.EventID != "bad-rrule-future-001" {
		t.Errorf("expected bad-rrule-future-001, got %q", results[0].Source.EventID)
	}
}

func TestMapToEventInputs_RecurringCompositeEventID(t *testing.T) {
	t.Parallel()

	// Start one day into the default RRULE window.
	dtstart := time.Date(2026, 4, 2, 9, 0, 0, 0, time.UTC)

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "daily-001",
				Summary: "Daily Standup",
				Start:   dtstart,
				End:     dtstart.Add(30 * time.Minute),
				RRULE:   "FREQ=DAILY;COUNT=3",
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}

	// Each should have UID:startDate composite.
	for i, r := range results {
		expectedStart := dtstart.AddDate(0, 0, i).Format(time.RFC3339)
		expectedID := "daily-001:" + expectedStart
		if r.Source.EventID != expectedID {
			t.Errorf("result %d: Source.EventID = %q, want %q", i, r.Source.EventID, expectedID)
		}
	}
}

func TestMapToEventInputs_DefaultLicense(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "lic-001",
				Summary: "License Test",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
			},
		},
	}

	opts := defaultMapperOpts()
	opts.License = "" // Should default to CC0-1.0.

	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if results[0].License != "CC0-1.0" {
		t.Errorf("License = %q, want %q", results[0].License, "CC0-1.0")
	}
}

func TestMapToEventInputs_ContextCancellation(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: make([]ParsedEvent, 100),
	}
	for i := range cal.Events {
		cal.Events[i] = ParsedEvent{
			UID:     fmt.Sprintf("ctx-%03d", i),
			Summary: fmt.Sprintf("Event %d", i),
			Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
			End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately.

	results, _, err := MapToEventInputs(ctx, cal, defaultMapperOpts())
	if err == nil {
		t.Fatal("expected context.Canceled error")
	}
	// May have partial results.
	_ = results
}

func TestMapToEventInputs_URLFallback(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "urlfallback-001",
				Summary: "Event With URL Only",
				URL:     "https://example.com/event-details",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
			},
		},
	}

	opts := defaultMapperOpts()
	opts.DefaultLocation = nil

	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	ei := results[0]
	if ei.Location != nil {
		t.Errorf("Location = %+v, want nil", ei.Location)
	}
	if ei.VirtualLocation == nil {
		t.Fatal("VirtualLocation is nil, expected URL fallback")
	}
	if ei.VirtualLocation.URL != "https://example.com/event-details" {
		t.Errorf("VirtualLocation.URL = %q, want %q", ei.VirtualLocation.URL, "https://example.com/event-details")
	}
}

func TestMapToEventInputs_NoLocationNoDefault(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "noloc-001",
				Summary: "No Location",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
			},
		},
	}

	opts := defaultMapperOpts()
	opts.DefaultLocation = nil

	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if results[0].Location != nil {
		t.Errorf("Location = %+v, want nil", results[0].Location)
	}
	if results[0].VirtualLocation != nil {
		t.Errorf("VirtualLocation = %+v, want nil", results[0].VirtualLocation)
	}
}

// containsHTML checks if a string contains HTML-like tags.
func containsHTML(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '<' {
			for j := i + 1; j < len(s); j++ {
				if s[j] == '>' {
					return true
				}
			}
		}
	}
	return false
}

// TestMapToEventInputs_RRULECappedWarning verifies that a warning is emitted
// when the MaxOccurrences cap truncates an RRULE expansion.
func TestMapToEventInputs_RRULECappedWarning(t *testing.T) {
	t.Parallel()

	// Start one day into the default RRULE window.
	dtstart := time.Date(2026, 4, 2, 9, 0, 0, 0, time.UTC)
	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "rrule-cap-test",
				Summary: "Daily Event",
				Start:   dtstart,
				End:     dtstart.Add(time.Hour),
				RRULE:   "FREQ=DAILY", // infinite daily — will hit cap
			},
		},
	}

	opts := defaultMapperOpts()
	opts.HorizonDays = 365  // large window
	opts.MaxOccurrences = 5 // small cap to trigger warning

	results, warnings, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should produce exactly MaxOccurrences events.
	if len(results) != 5 {
		t.Fatalf("expected 5 events (capped), got %d", len(results))
	}

	// Should contain the capped warning.
	found := false
	for _, w := range warnings {
		if len(w) > 0 && w[0] == 'R' {
			// Check for "RRULE capped at 5 occurrences"
			if fmt.Sprintf("RRULE capped at %d occurrences (UID: %s)", 5, "rrule-cap-test") == w {
				found = true
				break
			}
		}
	}
	if !found {
		t.Errorf("expected 'RRULE capped' warning, got warnings: %v", warnings)
	}
}

func TestMapToEventInputs_RecurringBeyondHorizonWarning(t *testing.T) {
	t.Parallel()

	dtstart := time.Now().Add(120 * 24 * time.Hour).Truncate(time.Second)
	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "beyond-horizon-test",
				Summary: "Far Future Event",
				Start:   dtstart,
				End:     dtstart.Add(time.Hour),
				RRULE:   "FREQ=WEEKLY",
			},
		},
	}

	opts := defaultMapperOpts()
	opts.Now = time.Now()
	opts.HorizonDays = 90

	results, warnings, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(results) != 0 {
		t.Fatalf("expected 0 events, got %d", len(results))
	}

	found := false
	for _, w := range warnings {
		if len(w) > 0 && w[0] == 'R' {
			if fmt.Sprintf("RRULE expanded to zero occurrences (UID: %s) — all outside the %d-day horizon or in the past", "beyond-horizon-test", 90) == w {
				found = true
				break
			}
		}
	}
	if !found {
		t.Errorf("expected 'zero occurrences' warning, got warnings: %v", warnings)
	}
}

func TestDeriveSeriesEnd(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		rrule   string
		wantNil bool
		want    string
	}{
		{
			name:    "empty string returns nil",
			rrule:   "",
			wantNil: true,
		},
		{
			name:  "UNTIL with Z suffix",
			rrule: "FREQ=WEEKLY;UNTIL=20260831T235959Z",
			want:  "2026-08-31T23:59:59Z",
		},
		{
			name:  "UNTIL date-only",
			rrule: "FREQ=WEEKLY;UNTIL=20260831",
			want:  "2026-08-31T00:00:00Z",
		},
		{
			name:  "UNTIL local time without Z",
			rrule: "FREQ=WEEKLY;UNTIL=20260831T235959",
			want:  "2026-08-31T23:59:59Z",
		},
		{
			name:  "UNTIL with RFC3339 format",
			rrule: "FREQ=WEEKLY;UNTIL=2026-08-31T23:59:59Z",
			want:  "2026-08-31T23:59:59Z",
		},
		{
			name:    "COUNT-only returns nil",
			rrule:   "FREQ=WEEKLY;COUNT=10",
			wantNil: true,
		},
		{
			name:    "FREQ-only infinite returns nil",
			rrule:   "FREQ=DAILY",
			wantNil: true,
		},
		{
			name:  "UNTIL with RRULE: prefix",
			rrule: "RRULE:FREQ=WEEKLY;UNTIL=20260831T235959Z",
			want:  "2026-08-31T23:59:59Z",
		},
		{
			name:  "UNTIL before COUNT",
			rrule: "FREQ=WEEKLY;UNTIL=20260831T235959Z;COUNT=10",
			want:  "2026-08-31T23:59:59Z",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := deriveSeriesEnd(tt.rrule)
			if tt.wantNil {
				if got != nil {
					t.Errorf("deriveSeriesEnd(%q) = %v, want nil", tt.rrule, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("deriveSeriesEnd(%q) = nil, want %s", tt.rrule, tt.want)
			}
			if got.Format(time.RFC3339) != tt.want {
				t.Errorf("deriveSeriesEnd(%q) = %v, want %s", tt.rrule, got.Format(time.RFC3339), tt.want)
			}
		})
	}
}

func TestMapToEventInputs_RecurrenceInput(t *testing.T) {
	t.Parallel()

	toronto, _ := time.LoadLocation("America/Toronto")
	masterStart := time.Date(2026, 7, 6, 19, 0, 0, 0, toronto)

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "weekly-workshop",
				Summary: "Weekly Workshop",
				Start:   masterStart,
				End:     masterStart.Add(2 * time.Hour),
				RRULE:   "FREQ=WEEKLY;BYDAY=MO,WE;UNTIL=20260831T235959Z",
				ExDates: []time.Time{time.Date(2026, 7, 6, 19, 0, 0, 0, toronto)},
				TZID:    "America/Toronto",
			},
		},
	}

	opts := defaultMapperOpts()
	opts.HorizonDays = 180 // include the entire summer schedule

	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected at least one result")
	}

	rec := results[0].Recurrence
	if rec == nil {
		t.Fatal("expected Recurrence to be non-nil for recurring event")
	}

	if rec.ExternalKey != "test-source:weekly-workshop" {
		t.Errorf("ExternalKey = %q, want %q", rec.ExternalKey, "test-source:weekly-workshop")
	}

	if rec.SeriesName != "Weekly Workshop" {
		t.Errorf("SeriesName = %q, want %q", rec.SeriesName, "Weekly Workshop")
	}

	if rec.RRule != "FREQ=WEEKLY;BYDAY=MO,WE;UNTIL=20260831T235959Z" {
		t.Errorf("RRule = %q, want %q", rec.RRule, "FREQ=WEEKLY;BYDAY=MO,WE;UNTIL=20260831T235959Z")
	}

	if rec.TZID != "America/Toronto" {
		t.Errorf("TZID = %q, want %q", rec.TZID, "America/Toronto")
	}

	if len(rec.ExDates) != 1 {
		t.Errorf("ExDates length = %d, want 1", len(rec.ExDates))
	}

	seriesStartYear := rec.SeriesStart.Year()
	if seriesStartYear != 2026 {
		t.Errorf("SeriesStart year = %d, want 2026", seriesStartYear)
	}

	if rec.SeriesEnd == nil {
		t.Fatal("SeriesEnd should not be nil when UNTIL is present")
	}
	if rec.SeriesEnd.Year() != 2026 {
		t.Errorf("SeriesEnd year = %d, want 2026", rec.SeriesEnd.Year())
	}

	// All occurrences should share the same RecurrenceInput pointer.
	for i := 1; i < len(results); i++ {
		if results[i].Recurrence != rec {
			t.Errorf("result %d: Recurrence is not the same pointer as result 0", i)
		}
	}
}

func TestMapToEventInputs_RecurrenceInput_CountOnly_NilEnd(t *testing.T) {
	t.Parallel()

	// Start one day into the default RRULE window.
	dtstart := time.Date(2026, 4, 2, 10, 0, 0, 0, time.UTC)

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "count-only",
				Summary: "Count Only Series",
				Start:   dtstart,
				End:     dtstart.Add(time.Hour),
				RRULE:   "FREQ=WEEKLY;COUNT=5",
				TZID:    "UTC",
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("expected at least one result")
	}

	rec := results[0].Recurrence
	if rec == nil {
		t.Fatal("expected Recurrence to be non-nil")
	}

	if rec.SeriesEnd != nil {
		t.Errorf("SeriesEnd should be nil for COUNT-only series, got %v", rec.SeriesEnd)
	}
}

func TestMapToEventInputs_NonRecurring_NoRecurrence(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "single-001",
				Summary: "One-Off Event",
				Start:   time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:     time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	if results[0].Recurrence != nil {
		t.Error("expected Recurrence to be nil for non-recurring event")
	}
}

// TestMapToEventInputs_PastEventsFiltered verifies that non-recurring events
// whose effective end time (or start if no end) is in the past are skipped.
func TestMapToEventInputs_PastEventsFiltered(t *testing.T) {
	t.Parallel()

	// Use a fixed anchor so the test is deterministic regardless of when it runs.
	anchor := time.Date(2030, 6, 1, 12, 0, 0, 0, time.UTC)
	past := anchor.Add(-24 * time.Hour)
	future := anchor.Add(48 * time.Hour)

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:     "past-001",
				Summary: "Stale Event",
				Start:   past.Add(-2 * time.Hour),
				End:     past, // ended before anchor
			},
			{
				UID:     "future-001",
				Summary: "Upcoming Event",
				Start:   future,
				End:     future.Add(2 * time.Hour),
			},
			{
				// Zero-duration event (end == start) in the past.
				UID:     "past-nodur-001",
				Summary: "No Duration Past",
				Start:   past,
				End:     past, // zero-duration: end == start, falls back to start check
			},
		},
	}

	opts := defaultMapperOpts()
	opts.Now = anchor
	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result (future only), got %d", len(results))
	}
	if results[0].Source.EventID != "future-001" {
		t.Errorf("expected future-001, got %q", results[0].Source.EventID)
	}
}

// TestIsOccurrencePast covers the helper directly with a fixed anchor time.
func TestIsOccurrencePast(t *testing.T) {
	t.Parallel()

	anchor := time.Date(2030, 6, 1, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name   string
		start  time.Time
		end    time.Time
		expect bool
	}{
		{"ended before anchor", anchor.Add(-48 * time.Hour), anchor.Add(-24 * time.Hour), true},
		{"ends after anchor", anchor.Add(-1 * time.Hour), anchor.Add(1 * time.Hour), false},
		{"starts after anchor no meaningful end", anchor.Add(1 * time.Hour), anchor.Add(1 * time.Hour), false},
		{"started before anchor no meaningful end", anchor.Add(-1 * time.Hour), anchor.Add(-1 * time.Hour), true},
		// Event ending exactly at anchor is considered past (has just ended).
		{"ends exactly at anchor", anchor.Add(-1 * time.Hour), anchor, true},
		// Zero end time falls back to start time check.
		{"zero end before anchor", anchor.Add(-1 * time.Hour), time.Time{}, true},
		{"zero end after anchor", anchor.Add(1 * time.Hour), time.Time{}, false},
		// Malformed: end before start — falls back to start time check.
		{"malformed end before start past", anchor.Add(-1 * time.Hour), anchor.Add(-2 * time.Hour), true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := isOccurrencePast(tc.start, tc.end, anchor)
			if got != tc.expect {
				t.Errorf("isOccurrencePast(%v, %v) = %v, want %v", tc.start, tc.end, got, tc.expect)
			}
		})
	}
}

func TestMapToEventInputs_VirtualLocation(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:         "virtual-001",
				Summary:     "Zoom Meetup",
				Description: "Join us on Zoom for this event",
				URL:         "https://zoom.us/j/abc123",
				Start:       time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:         time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	ei := results[0]
	if ei.Location != nil {
		t.Errorf("Location = %+v, want nil", ei.Location)
	}
	if ei.VirtualLocation == nil {
		t.Fatal("VirtualLocation is nil, expected populated")
	}
	if ei.VirtualLocation.URL != "https://zoom.us/j/abc123" {
		t.Errorf("VirtualLocation.URL = %q, want %q", ei.VirtualLocation.URL, "https://zoom.us/j/abc123")
	}
}

func TestMapToEventInputs_LocationFromDescription(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:         "locdesc-001",
				Summary:     "Community Walk",
				Description: "Join us for a walk.\nLocation: Finch Station\nBring water.",
				Start:       time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:         time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
			},
		},
	}

	opts := defaultMapperOpts()
	results, _, err := MapToEventInputs(context.Background(), cal, opts)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	ei := results[0]
	if ei.VirtualLocation != nil {
		t.Errorf("VirtualLocation = %+v, want nil", ei.VirtualLocation)
	}
	if ei.Location == nil {
		t.Fatal("Location is nil, expected extracted from description")
	}
	if ei.Location.Name != "Finch Station" {
		t.Errorf("Location.Name = %q, want %q", ei.Location.Name, "Finch Station")
	}
	if ei.Location.AddressCountry != "CA" {
		t.Errorf("Location.AddressCountry = %q, want %q", ei.Location.AddressCountry, "CA")
	}
}

func TestMapToEventInputs_VirtualOverridesPhysical(t *testing.T) {
	t.Parallel()

	cal := &ParsedCalendar{
		Events: []ParsedEvent{
			{
				UID:         "virtphys-001",
				Summary:     "Virtual Event",
				Description: "Join the Zoom meeting.\nLocation: Finch Station",
				URL:         "https://zoom.us/j/abc123",
				Start:       time.Date(2026, 4, 15, 19, 0, 0, 0, time.UTC),
				End:         time.Date(2026, 4, 15, 21, 0, 0, 0, time.UTC),
			},
		},
	}

	results, _, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}

	ei := results[0]
	if ei.Location != nil {
		t.Errorf("Location = %+v, want nil (virtual should win)", ei.Location)
	}
	if ei.VirtualLocation == nil {
		t.Fatal("VirtualLocation is nil, expected populated")
	}
	if ei.VirtualLocation.URL != "https://zoom.us/j/abc123" {
		t.Errorf("VirtualLocation.URL = %q, want %q", ei.VirtualLocation.URL, "https://zoom.us/j/abc123")
	}
}

func TestBuildLocation_GeoOnly(t *testing.T) {
	t.Parallel()

	opts := defaultMapperOpts()
	ev := ParsedEvent{
		HasGeo: true,
		GeoLat: 43.6532,
		GeoLon: -79.3832,
	}

	loc, virtual := buildLocation(ev, opts)
	if virtual != nil {
		t.Errorf("VirtualLocation = %+v, want nil", virtual)
	}
	if loc == nil {
		t.Fatal("Location is nil")
	}
	if loc.Latitude != 43.6532 {
		t.Errorf("Latitude = %f, want 43.6532", loc.Latitude)
	}
	if loc.Longitude != -79.3832 {
		t.Errorf("Longitude = %f, want -79.3832", loc.Longitude)
	}
	if loc.Name != "" {
		t.Errorf("Name = %q, want empty", loc.Name)
	}
}

func TestBuildLocation_FullGeo(t *testing.T) {
	t.Parallel()

	opts := defaultMapperOpts()
	ev := ParsedEvent{
		Location: "Toronto Reference Library",
		HasGeo:   true,
		GeoLat:   43.6718,
		GeoLon:   -79.3868,
	}

	loc, virtual := buildLocation(ev, opts)
	if virtual != nil {
		t.Errorf("VirtualLocation = %+v, want nil", virtual)
	}
	if loc == nil {
		t.Fatal("Location is nil")
	}
	if loc.Name != "Toronto Reference Library" {
		t.Errorf("Name = %q, want %q", loc.Name, "Toronto Reference Library")
	}
	if loc.Latitude != 43.6718 {
		t.Errorf("Latitude = %f, want 43.6718", loc.Latitude)
	}
	if loc.Longitude != -79.3868 {
		t.Errorf("Longitude = %f, want -79.3868", loc.Longitude)
	}
}

func TestBuildLocation_MeetupEscapedCommas(t *testing.T) {
	t.Parallel()

	opts := defaultMapperOpts()
	opts.CountryCode = "CA"
	ev := ParsedEvent{
		Location: `100 King St W\, Toronto\, ON M5X 1A9`,
	}

	loc, virtual := buildLocation(ev, opts)
	if virtual != nil {
		t.Errorf("VirtualLocation = %+v, want nil", virtual)
	}
	if loc == nil {
		t.Fatal("Location is nil")
	}
	if loc.AddressLocality != "Toronto" {
		t.Errorf("AddressLocality = %q, want Toronto", loc.AddressLocality)
	}
	if loc.AddressRegion != "ON" {
		t.Errorf("AddressRegion = %q, want ON", loc.AddressRegion)
	}
	if loc.AddressCountry != "CA" {
		t.Errorf("AddressCountry = %q, want CA", loc.AddressCountry)
	}
}

func TestBuildLocation_NonTorontoCity(t *testing.T) {
	t.Parallel()

	opts := defaultMapperOpts()
	ev := ParsedEvent{
		Location: `Dance Studio\, 123 Main St\, New York\, NY 10001`,
	}

	loc, virtual := buildLocation(ev, opts)
	if virtual != nil {
		t.Errorf("VirtualLocation = %+v, want nil", virtual)
	}
	if loc == nil {
		t.Fatal("Location is nil")
	}
	if loc.AddressLocality != "New York" {
		t.Errorf("AddressLocality = %q, want New York", loc.AddressLocality)
	}
	if loc.AddressRegion != "NY" {
		t.Errorf("AddressRegion = %q, want NY", loc.AddressRegion)
	}
}

func TestBuildLocation_VenueAndCityOnly(t *testing.T) {
	t.Parallel()

	opts := defaultMapperOpts()
	ev := ParsedEvent{
		Location: `High Park\, Toronto\, ON`,
	}

	loc, virtual := buildLocation(ev, opts)
	if virtual != nil {
		t.Errorf("VirtualLocation = %+v, want nil", virtual)
	}
	if loc == nil {
		t.Fatal("Location is nil")
	}
	if loc.AddressLocality != "Toronto" {
		t.Errorf("AddressLocality = %q, want Toronto", loc.AddressLocality)
	}
	if loc.AddressRegion != "ON" {
		t.Errorf("AddressRegion = %q, want ON", loc.AddressRegion)
	}
}

func TestMapRealMeetupFixtures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		fixture     string
		wantPlace   bool
		wantVirtual bool
		wantErr     bool
	}{
		{
			name:        "firstline: venue name from first line",
			fixture:     "interop-meetup-real-firstline.ics",
			wantPlace:   true,
			wantVirtual: false,
		},
		{
			name:        "virtual: first line as fallback",
			fixture:     "interop-meetup-real-virtual.ics",
			wantPlace:   true,
			wantVirtual: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			data := loadFixture(t, tt.fixture)
			cal, err := Parse(data)
			if err != nil {
				if tt.wantErr {
					return
				}
				t.Fatalf("parse: %v", err)
			}

			opts := defaultMapperOpts()
			inputs, _, err := MapToEventInputs(t.Context(), cal, opts)
			if err != nil {
				t.Fatalf("map: %v", err)
			}
			if len(inputs) == 0 {
				t.Fatal("no events mapped")
			}

			ei := inputs[0]
			if (ei.Location != nil) != tt.wantPlace {
				t.Errorf("Location = %v, wantPlace=%v", ei.Location != nil, tt.wantPlace)
			}
			if (ei.VirtualLocation != nil) != tt.wantVirtual {
				t.Errorf("VirtualLocation = %v, wantVirtual=%v", ei.VirtualLocation != nil, tt.wantVirtual)
			}
			if ei.Location != nil && ei.Location.Name == "" {
				t.Error("PlaceInput.Name is empty")
			}
		})
	}
}

func TestMapToEventInputs_ICSGeographicEvidence(t *testing.T) {
	t.Parallel()

	boundary := config.GeographicBoundaryConfig{
		Regions: []string{"Ontario"}, Localities: []string{"Toronto", "East York"},
	}
	tests := []struct {
		name            string
		property        string
		wantLocality    string
		wantRegion      string
		wantName        string
		outsideBoundary bool
		unresolved      bool
	}{
		{
			name:         "duplicate locality in publisher address",
			property:     `LOCATION:Arena\, 50 Bay Street\, Suite 500\, M5J 2L2 Toronto\, Ontario\, Canada\, Toronto`,
			wantLocality: "Toronto", wantRegion: "Ontario",
		},
		{
			name:         "East York retained as explicit locality",
			property:     `LOCATION:Leaside Memorial Arena\, 1073 Millwood Rd\, East York\, ON M4G 1X6\, Canada`,
			wantLocality: "East York", wantRegion: "ON",
		},
		{
			name:         "HTML meeting location survives parsing and validation",
			property:     `DESCRIPTION:<header><h1><span>Meeting Location: 44 Beechwood Dr\, Toronto\, ON</span></h1></header><p>Details: Bring water.</p>`,
			wantName:     "44 Beechwood Dr, Toronto, ON",
			wantLocality: "Toronto", wantRegion: "ON",
		},
		{
			name:         "explicit ICS location outranks plain text address",
			property:     "LOCATION:44 Beechwood Dr, Toronto, ON\r\n" + `DESCRIPTION:Address:\n100 Main St\, Buffalo\, NY`,
			wantName:     "44 Beechwood Dr, Toronto, ON",
			wantLocality: "Toronto", wantRegion: "ON",
		},
		{
			name:       "unlabelled HTML has no usable venue",
			property:   `DESCRIPTION:<p>Join us for a walk.</p><p>Details: Bring water.</p>`,
			unresolved: true,
		},
		{
			name:     "named HTML venue retains unconfirmed geography",
			property: `DESCRIPTION:<p><b>Location:</b> Downsview Park</p><p><b>Details:</b> A walk on unpaved but even\, fairly flat surfaces.</p>`,
			wantName: "Downsview Park",
		},
		{
			name:         "unconfirmed route stays outside the boundary",
			property:     `DESCRIPTION:<p><b>Location:</b> Carlton St\, Allan Gardens\, Cabbagetown\, Necropolis</p><p><b>Details:</b> A walk on paved\, fairly flat surfaces.</p>`,
			wantLocality: "Cabbagetown", wantRegion: "Necropolis", outsideBoundary: true,
		},
		{
			name:         "explicit HTML address retains outside geography",
			property:     `DESCRIPTION:<p><b>Location:</b> Garden\, 100 Main St\, Buffalo\, NY 14201</p><p><b>Meeting Spot:</b> Toronto station</p><p><b>Details:</b> Bring water.</p>`,
			wantLocality: "Buffalo", wantRegion: "NY", outsideBoundary: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			data := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:geographic-evidence\r\nDTSTART:20260402T130000Z\r\nSUMMARY:Test event\r\n" + tt.property + "\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
			cal, err := Parse([]byte(data))
			if err != nil {
				t.Fatal(err)
			}
			mapped, warnings, err := MapToEventInputs(context.Background(), cal, defaultMapperOpts())
			if err != nil {
				t.Fatal(err)
			}
			if len(mapped) != 1 {
				t.Fatalf("expected one mapped event, got %v (%v)", mapped, warnings)
			}
			_, validationErr := events.ValidateEventInput(mapped[0], "example.com")
			if tt.unresolved {
				if mapped[0].Location != nil || validationErr == nil {
					t.Fatalf("expected unresolved location to fail validation, got %v (%v)", mapped[0].Location, validationErr)
				}
				return
			}
			if validationErr != nil {
				t.Fatal(validationErr)
			}
			if mapped[0].Location == nil {
				t.Fatalf("expected one mapped physical event, got %v (%v)", mapped, warnings)
			}
			location := mapped[0].Location
			if tt.wantName != "" && location.Name != tt.wantName {
				t.Errorf("place name = %q, want %q", location.Name, tt.wantName)
			}
			if location.AddressLocality != tt.wantLocality || location.AddressRegion != tt.wantRegion {
				t.Errorf("locality and region = %q, %q, want %q, %q", location.AddressLocality, location.AddressRegion, tt.wantLocality, tt.wantRegion)
			}
			if err := events.CheckGeographicBoundary(mapped[0], boundary); (err != nil) != tt.outsideBoundary {
				t.Errorf("CheckGeographicBoundary() = %v, want outside = %v", err, tt.outsideBoundary)
			}
		})
	}
}
