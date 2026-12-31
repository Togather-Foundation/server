package events

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/rs/zerolog"
)

func TestNeedsReview(t *testing.T) {
	tests := []struct {
		name         string
		input        EventInput
		linkStatuses map[string]int
		expected     bool
	}{
		{
			name: "complete event",
			input: EventInput{
				Name:        "Complete Event",
				Description: "Full description",
				Image:       "https://example.com/image.jpg",
				StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			linkStatuses: nil,
			expected:     false,
		},
		{
			name: "missing description",
			input: EventInput{
				Name:      "Event Name",
				Image:     "https://example.com/image.jpg",
				StartDate: time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			linkStatuses: nil,
			expected:     true,
		},
		{
			name: "missing image",
			input: EventInput{
				Name:        "Event Name",
				Description: "Description",
				StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			linkStatuses: nil,
			expected:     true,
		},
		{
			name: "too far in future (>730 days)",
			input: EventInput{
				Name:        "Event Name",
				Description: "Description",
				Image:       "https://example.com/image.jpg",
				StartDate:   time.Now().Add(800 * 24 * time.Hour).Format(time.RFC3339),
			},
			linkStatuses: nil,
			expected:     true,
		},
		{
			name: "broken link",
			input: EventInput{
				Name:        "Event Name",
				Description: "Description",
				Image:       "https://example.com/image.jpg",
				StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			linkStatuses: map[string]int{"https://example.com/image.jpg": 404},
			expected:     true,
		},
		{
			name: "all good links",
			input: EventInput{
				Name:        "Event Name",
				Description: "Description",
				Image:       "https://example.com/image.jpg",
				StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			linkStatuses: map[string]int{"https://example.com/image.jpg": 200},
			expected:     false,
		},
		{
			name: "zero-value config (RequireImage=false) - missing image should pass",
			input: EventInput{
				Name:        "Event Name",
				Description: "Description",
				StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			linkStatuses: nil,
			expected:     false, // Should NOT need review when RequireImage is false
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Most tests use RequireImage: true, but the last test uses zero-value (RequireImage: false)
			var cfg config.ValidationConfig
			if tt.name != "zero-value config (RequireImage=false) - missing image should pass" {
				cfg = config.ValidationConfig{RequireImage: true}.WithDefaults()
			} else {
				cfg = config.ValidationConfig{}.WithDefaults() // zero-value config with RequireImage: false
			}

			result := qualityNeedsReviewForTest(tt.input, tt.linkStatuses, cfg)
			if result != tt.expected {
				t.Errorf("qualityNeedsReviewForTest() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestReviewConfidence(t *testing.T) {
	tests := []struct {
		name     string
		input    EventInput
		flagged  bool
		expected float64
	}{
		{
			name: "complete event not flagged",
			input: EventInput{
				Name:        "Complete Event",
				Description: "Full description",
				Image:       "https://example.com/image.jpg",
				StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			flagged:  false,
			expected: 0.9,
		},
		{
			name: "complete event flagged",
			input: EventInput{
				Name:        "Complete Event",
				Description: "Full description",
				Image:       "https://example.com/image.jpg",
				StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			flagged:  true,
			expected: 0.8,
		},
		{
			name: "missing description",
			input: EventInput{
				Name:      "Event Name",
				Image:     "https://example.com/image.jpg",
				StartDate: time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			flagged:  false,
			expected: 0.7,
		},
		{
			name: "missing image",
			input: EventInput{
				Name:        "Event Name",
				Description: "Description",
				StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			flagged:  false,
			expected: 0.7,
		},
		{
			name: "too far in future",
			input: EventInput{
				Name:        "Event Name",
				Description: "Description",
				Image:       "https://example.com/image.jpg",
				StartDate:   time.Now().Add(800 * 24 * time.Hour).Format(time.RFC3339),
			},
			flagged:  false,
			expected: 0.7,
		},
		{
			name: "missing all optional fields",
			input: EventInput{
				Name:      "Event Name",
				StartDate: time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			flagged:  false,
			expected: 0.5,
		},
		{
			name: "missing all optional fields and flagged",
			input: EventInput{
				Name:      "Event Name",
				StartDate: time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			flagged:  true,
			expected: 0.4,
		},
		{
			name: "extremely low confidence",
			input: EventInput{
				Name:      "Event Name",
				StartDate: time.Now().Add(800 * 24 * time.Hour).Format(time.RFC3339),
			},
			flagged:  true,
			expected: 0.2, // 0.9 - 0.2 (no desc) - 0.2 (no image) - 0.2 (too far) - 0.1 (flagged)
		},
		{
			name: "zero-value config (RequireImage=false) - missing image should not reduce confidence",
			input: EventInput{
				Name:        "Event Name",
				Description: "Description",
				StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			},
			flagged:  false,
			expected: 0.9, // Should be full confidence when RequireImage is false
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Most tests use RequireImage: true, but the last test uses zero-value (RequireImage: false)
			var cfg config.ValidationConfig
			if tt.name != "zero-value config (RequireImage=false) - missing image should not reduce confidence" {
				cfg = config.ValidationConfig{RequireImage: true}.WithDefaults()
			} else {
				cfg = config.ValidationConfig{}.WithDefaults() // zero-value config with RequireImage: false
			}

			result := reviewConfidenceForTest(tt.input, tt.flagged, cfg)
			// Use epsilon for floating point comparison
			epsilon := 0.0001
			if result < tt.expected-epsilon || result > tt.expected+epsilon {
				t.Errorf("reviewConfidenceForTest() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestNeedsReview_AmbiguousYear(t *testing.T) {
	tests := []struct {
		name     string
		input    EventInput
		expected bool
	}{
		{
			name: "YearWasInferred=true + date within AmbiguousDateMaxFutureDays (30d out, threshold 60) - NOT flagged",
			input: EventInput{
				Name:            "Future event within threshold",
				Description:     "Description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(30 * 24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: true,
			},
			expected: false,
		},
		{
			name: "YearWasInferred=true + date beyond AmbiguousDateMaxFutureDays (90d out, threshold 60) - FLAGGED",
			input: EventInput{
				Name:            "Far future ambiguous year event",
				Description:     "Description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(90 * 24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: true,
			},
			expected: true,
		},
		{
			name: "YearWasInferred=false + date beyond MaxFutureDays (800d) - flagged for regular too_far_future",
			input: EventInput{
				Name:            "Far future explicit year event",
				Description:     "Description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(800 * 24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: false,
			},
			expected: true,
		},
		{
			name: "YearWasInferred=false + date beyond AmbiguousDateMaxFutureDays but within MaxFutureDays (90d) - NOT flagged",
			input: EventInput{
				Name:            "Explicit year 90d future",
				Description:     "Description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(90 * 24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: false,
			},
			expected: false,
		},
		{
			name: "YearWasInferred=true + empty date - NOT flagged",
			input: EventInput{
				Name:            "No date event",
				Description:     "Description",
				Image:           "https://example.com/image.jpg",
				StartDate:       "",
				YearWasInferred: true,
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.ValidationConfig{RequireImage: true}.WithDefaults()
			result := qualityNeedsReviewForTest(tt.input, nil, cfg)
			if result != tt.expected {
				t.Errorf("qualityNeedsReviewForTest() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestReviewConfidence_AmbiguousYear(t *testing.T) {
	tests := []struct {
		name     string
		input    EventInput
		flagged  bool
		expected float64
	}{
		{
			name: "YearWasInferred=true - confidence reduced by 0.15",
			input: EventInput{
				Name:            "Complete Event with inferred year",
				Description:     "Full description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: true,
			},
			flagged:  false,
			expected: 0.75, // 0.9 - 0.15
		},
		{
			name: "YearWasInferred=true + flagged - confidence reduced by 0.25 total",
			input: EventInput{
				Name:            "Complete Event with inferred year, flagged",
				Description:     "Full description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: true,
			},
			flagged:  true,
			expected: 0.65, // 0.9 - 0.15 - 0.1
		},
		{
			name: "YearWasInferred=false - no reduction",
			input: EventInput{
				Name:            "Complete Event with explicit year",
				Description:     "Full description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: false,
			},
			flagged:  false,
			expected: 0.9,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.ValidationConfig{RequireImage: true}.WithDefaults()
			result := reviewConfidenceForTest(tt.input, tt.flagged, cfg)
			epsilon := 0.0001
			if result < tt.expected-epsilon || result > tt.expected+epsilon {
				t.Errorf("reviewConfidenceForTest() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestAppendQualityWarnings_AmbiguousYear(t *testing.T) {
	tests := []struct {
		name        string
		input       EventInput
		wantWarning bool
		wantCode    string
	}{
		{
			name: "YearWasInferred=true + date beyond threshold - warning generated",
			input: EventInput{
				Name:            "Far future ambiguous",
				Description:     "Description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(90 * 24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: true,
			},
			wantWarning: true,
			wantCode:    "ambiguous_year_far_future",
		},
		{
			name: "YearWasInferred=true + date within threshold - no ambiguous warning",
			input: EventInput{
				Name:            "Near future ambiguous",
				Description:     "Description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(30 * 24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: true,
			},
			wantWarning: false,
		},
		{
			name: "YearWasInferred=false + date beyond threshold - no ambiguous warning",
			input: EventInput{
				Name:            "Far future explicit",
				Description:     "Description",
				Image:           "https://example.com/image.jpg",
				StartDate:       time.Now().Add(90 * 24 * time.Hour).Format(time.RFC3339),
				YearWasInferred: false,
			},
			wantWarning: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.ValidationConfig{RequireImage: true}.WithDefaults()
			warnings := qualityWarningsForTest([]ValidationWarning{}, tt.input, nil, cfg, zerolog.Nop())

			found := false
			for _, w := range warnings {
				if w.Code == tt.wantCode {
					found = true
					// Verify details are populated
					if w.Details == nil {
						t.Error("warning Details should not be nil")
					}
					break
				}
			}

			if tt.wantWarning && !found {
				t.Errorf("expected warning code %q, got %v", tt.wantCode, warnings)
			}
			if !tt.wantWarning && found {
				t.Errorf("unexpected warning code %q found: %v", tt.wantCode, warnings)
			}
		})
	}
}

func TestTimedStartDateReviewBoundaries(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name      string
		startDate string
		days      int
		expected  bool
	}{
		{
			name:      "empty start date",
			startDate: "",
			days:      730,
			expected:  false,
		},
		{
			name:      "within threshold (30 days)",
			startDate: now.Add(30 * 24 * time.Hour).Format(time.RFC3339),
			days:      730,
			expected:  false,
		},
		{
			name:      "exactly at threshold",
			startDate: now.Add(730 * 24 * time.Hour).Format(time.RFC3339),
			days:      730,
			expected:  false,
		},
		{
			name:      "just over threshold",
			startDate: now.Add(731 * 24 * time.Hour).Format(time.RFC3339),
			days:      730,
			expected:  true,
		},
		{
			name:      "way in future (1000 days)",
			startDate: now.Add(1000 * 24 * time.Hour).Format(time.RFC3339),
			days:      730,
			expected:  true,
		},
		{
			name:      "in the past",
			startDate: now.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
			days:      730,
			expected:  false,
		},
		{
			name:      "invalid date format",
			startDate: "not-a-date",
			days:      730,
			expected:  false,
		},
		{
			name:      "custom threshold (100 days)",
			startDate: now.Add(150 * 24 * time.Hour).Format(time.RFC3339),
			days:      100,
			expected:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ahead, err := startDateLeadTime(tt.startDate, "UTC", false, now)
			result := err == nil && ahead > time.Duration(tt.days)*24*time.Hour
			if result != tt.expected {
				t.Errorf("beyond horizon = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestFloatPtr(t *testing.T) {
	tests := []struct {
		name  string
		input float64
	}{
		{name: "zero", input: 0.0},
		{name: "positive", input: 42.5},
		{name: "negative", input: -10.3},
		{name: "large", input: 999999.99},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := floatPtr(tt.input)
			if result == nil {
				t.Error("floatPtr() returned nil")
				return
			}
			if *result != tt.input {
				t.Errorf("floatPtr() = %v, want %v", *result, tt.input)
			}
		})
	}
}

func TestHashInput(t *testing.T) {
	tests := []struct {
		name    string
		input   EventInput
		wantErr bool
	}{
		{
			name: "simple event",
			input: EventInput{
				Name:      "Test Event",
				StartDate: "2024-01-01T10:00:00Z",
			},
			wantErr: false,
		},
		{
			name:    "empty event",
			input:   EventInput{},
			wantErr: false,
		},
		{
			name: "complex event",
			input: EventInput{
				Name:        "Tech Conference 2024",
				Description: "A comprehensive technology conference",
				StartDate:   "2024-06-15T09:00:00Z",
				Location:    &PlaceInput{Name: "Convention Center"},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hash, err := hashInput(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("hashInput() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr {
				// Check hash format (SHA256 hex = 64 characters)
				if len(hash) != 64 {
					t.Errorf("hashInput() hash length = %d, want 64", len(hash))
				}
				// Verify hex encoding
				for _, c := range hash {
					if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
						t.Errorf("hashInput() contains non-hex character: %c", c)
					}
				}
			}
		})
	}

	// Test determinism
	t.Run("determinism", func(t *testing.T) {
		input := EventInput{Name: "Test", StartDate: "2024-01-01T00:00:00Z"}
		hash1, _ := hashInput(input)
		hash2, _ := hashInput(input)
		hash3, _ := hashInput(input)

		if hash1 != hash2 || hash2 != hash3 {
			t.Errorf("hashInput() not deterministic: got %v, %v, %v", hash1, hash2, hash3)
		}
	})

	// Test uniqueness
	t.Run("uniqueness", func(t *testing.T) {
		input1 := EventInput{Name: "Event A", StartDate: "2024-01-01T00:00:00Z"}
		input2 := EventInput{Name: "Event B", StartDate: "2024-01-01T00:00:00Z"}
		input3 := EventInput{Name: "Event A", StartDate: "2024-01-02T00:00:00Z"}

		hash1, _ := hashInput(input1)
		hash2, _ := hashInput(input2)
		hash3, _ := hashInput(input3)

		if hash1 == hash2 || hash2 == hash3 || hash1 == hash3 {
			t.Errorf("hashInput() produced duplicate hashes")
		}
	})
}

func TestNewIngestService(t *testing.T) {
	service := NewIngestService(nil, "https://example.com", "America/Toronto", config.ValidationConfig{RequireImage: true}, zerolog.Nop())

	if service == nil {
		t.Fatal("NewIngestService() returned nil")
	}

	if service.nodeDomain != "https://example.com" {
		t.Errorf("NewIngestService() nodeDomain = %v, want https://example.com", service.nodeDomain)
	}

	if service.defaultTZ != "America/Toronto" {
		t.Errorf("NewIngestService() defaultTZ = %v, want America/Toronto", service.defaultTZ)
	}
}

func TestIngestService_DateReviewSchedule(t *testing.T) {
	now := time.Now().UTC()
	civil := func(days int) string { return now.AddDate(0, 0, days).Format(time.DateOnly) }
	timed := func(days int) string { return now.AddDate(0, 0, days).Format(time.RFC3339) }

	tests := []struct {
		name        string
		start       string
		inferred    bool
		occurrences []OccurrenceInput
		warningCode string
		field       string
		confidence  float64
	}{
		{name: "historical all-day", start: civil(-120), confidence: 0.9},
		{name: "standalone all-day inside the horizon", start: civil(10), confidence: 0.9},
		{name: "standalone all-day outside the horizon", start: civil(120), warningCode: "too_far_future", field: "startDate", confidence: 0.6},
		{name: "standalone inferred all-day", start: civil(60), inferred: true, warningCode: "ambiguous_year_far_future", field: "startDate", confidence: 0.65},
		{
			name:        "occurrence-only all-day inside the horizon",
			occurrences: []OccurrenceInput{{StartDate: civil(10), Timezone: "Pacific/Auckland"}},
			confidence:  0.9,
		},
		{
			name:        "occurrence-only all-day outside the horizon",
			occurrences: []OccurrenceInput{{StartDate: civil(120), EndDate: civil(122), Timezone: "Pacific/Auckland"}},
			warningCode: "too_far_future", field: "occurrences[0].startDate", confidence: 0.6,
		},
		{
			name:        "later timed occurrences exceed the horizon once",
			start:       timed(5),
			occurrences: []OccurrenceInput{{StartDate: timed(5)}, {StartDate: timed(120)}, {StartDate: timed(130)}},
			warningCode: "too_far_future", field: "occurrences[1].startDate", confidence: 0.6,
		},
		{
			name:  "only inferred occurrences use the shorter horizon",
			start: timed(50), inferred: true,
			occurrences: []OccurrenceInput{{StartDate: timed(50)}, {StartDate: timed(10), YearWasInferred: true}, {StartDate: timed(11), YearWasInferred: true}},
			confidence:  0.75,
		},
		{
			name:        "later inferred occurrence exceeds the shorter horizon",
			occurrences: []OccurrenceInput{{StartDate: timed(5)}, {StartDate: civil(50), YearWasInferred: true}},
			warningCode: "ambiguous_year_far_future", field: "occurrences[1].startDate", confidence: 0.65,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			repo := NewMockRepository()
			cfg := config.ValidationConfig{MaxFutureDays: 90, AmbiguousDateMaxFutureDays: 30, ReviewConfidenceThreshold: 0.1}
			svc := NewIngestService(repo, "https://example.org", "America/Toronto", cfg, zerolog.Nop())
			input := EventInput{
				Name: "Schedule under review", Description: "A complete description", StartDate: tt.start,
				YearWasInferred: tt.inferred, Occurrences: tt.occurrences,
				Location: &PlaceInput{Name: "Centennial Park", AddressLocality: "Toronto", AddressRegion: "ON"},
			}

			result, err := svc.Ingest(ctx, input)
			if err != nil {
				t.Fatalf("Ingest() error = %v", err)
			}
			if result.NeedsReview != (tt.warningCode != "") {
				t.Errorf("NeedsReview = %v, warnings = %+v", result.NeedsReview, result.Warnings)
			}
			if result.Event.Confidence == nil {
				t.Fatal("event has no confidence score")
			}
			if got := *result.Event.Confidence; math.Abs(got-tt.confidence) > 1e-9 {
				t.Errorf("confidence = %v, want %v", got, tt.confidence)
			}

			if tt.warningCode == "" {
				if len(result.Warnings) != 0 {
					t.Errorf("warnings = %+v, want none", result.Warnings)
				}
				return
			}
			if len(result.Warnings) != 1 || result.Warnings[0].Code != tt.warningCode || result.Warnings[0].Field != tt.field {
				t.Fatalf("warnings = %+v, want %s on %s", result.Warnings, tt.warningCode, tt.field)
			}
			if tt.start == "" {
				review, err := repo.GetPendingReviewByEventUlid(ctx, result.Event.ULID)
				if review == nil || err != nil {
					t.Fatalf("GetPendingReviewByEventUlid() = %v, %v, want a pending review", review, err)
				}
				first := repo.occurrences[result.Event.ID][0]
				if !review.EventStartTime.Equal(first.StartTime) || !sameInstant(review.EventEndTime, first.EndTime) || review.EventAllDay != first.IsAllDay {
					t.Errorf("review snapshot = (%v, %v, all-day %v), want first occurrence (%v, %v, all-day %v)",
						review.EventStartTime, review.EventEndTime, review.EventAllDay, first.StartTime, first.EndTime, first.IsAllDay)
				}
			}
		})
	}
}

func qualityWarningsForTest(warnings []ValidationWarning, input EventInput, links map[string]int, cfg config.ValidationConfig, logger zerolog.Logger) []ValidationWarning {
	dates := reviewEventDates(input, "UTC", time.Now(), cfg)
	return appendQualityWarnings(warnings, input, dates, links, cfg, logger)
}

func qualityNeedsReviewForTest(input EventInput, links map[string]int, cfg config.ValidationConfig) bool {
	warnings := qualityWarningsForTest(nil, input, links, cfg, zerolog.Nop())
	return warningsRequireReview(warnings, suppressedWarningSet(input.SuppressReviewWarnings))
}

func reviewConfidenceForTest(input EventInput, flagged bool, cfg config.ValidationConfig) float64 {
	dates := reviewEventDates(input, "UTC", time.Now(), cfg)
	return reviewConfidence(input, dates, flagged, cfg)
}

func TestCivilStartDateReviewBoundaries(t *testing.T) {
	// UTC is already April 1, Auckland is April 1, Toronto is still March 31.
	now := time.Date(2026, time.April, 1, 1, 0, 0, 0, time.UTC)
	cfg := config.ValidationConfig{MaxFutureDays: 10}

	tests := []struct {
		name  string
		input EventInput
		want  string
	}{
		{name: "node zone finds bare date beyond horizon", input: EventInput{StartDate: "2026-04-11"}, want: "startDate"},
		{name: "explicit occurrence inherits node zone", input: EventInput{Occurrences: []OccurrenceInput{{StartDate: "2026-04-11"}}}, want: "occurrences[0].startDate"},
		{name: "padded occurrence timezone finds date beyond horizon", input: EventInput{Occurrences: []OccurrenceInput{{StartDate: "2026-04-11", Timezone: " America/Toronto "}}}, want: "occurrences[0].startDate"},
		{name: "occurrence civil date exactly at horizon", input: EventInput{Occurrences: []OccurrenceInput{{StartDate: "2026-04-11", Timezone: "Pacific/Auckland"}}}},
		{name: "marked all-day timestamp uses its written date", input: EventInput{StartDate: "2026-04-11T00:15:00+14:00", AllDay: true}, want: "startDate"},
		{name: "timed timestamp uses its offset instant", input: EventInput{StartDate: "2026-04-11T00:15:00+14:00"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dates := reviewEventDates(tt.input, "America/Toronto", now, cfg)
			got := ""
			if dates.farFuture != nil {
				got = dates.farFuture.field
			}
			if got != tt.want {
				t.Errorf("far-future field = %q, want %q", got, tt.want)
			}
		})
	}
}
