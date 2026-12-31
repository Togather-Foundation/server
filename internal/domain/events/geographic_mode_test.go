package events

import (
	"context"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/rs/zerolog"
)

func TestIngestService_GeographicBoundaryMode(t *testing.T) {
	t.Parallel()

	insideBoundary := config.GeographicBoundaryConfig{
		Localities: []string{"Toronto"},
		Mode:       "review",
	}

	rejectBoundary := config.GeographicBoundaryConfig{
		Localities: []string{"Toronto"},
		Mode:       "reject",
	}

	wellFormedEvent := func(locality string) EventInput {
		return EventInput{
			Name:        "Test Event",
			Description: "Test description",
			Image:       "https://example.com/image.jpg",
			StartDate:   time.Now().Add(24 * time.Hour).Format(time.RFC3339),
			License:     "CC0-1.0",
			Location:    &PlaceInput{Name: "Test Venue", AddressLocality: locality},
		}
	}

	tests := []struct {
		name            string
		cfg             config.GeographicBoundaryConfig
		input           EventInput
		wantErr         bool
		wantWarningCode string
		wantNeedsReview bool
	}{
		{
			name:            "review mode: outside boundary -> warning, needs review",
			cfg:             insideBoundary,
			input:           wellFormedEvent("Vancouver"),
			wantErr:         false,
			wantWarningCode: "outside_geo_boundary",
			wantNeedsReview: true,
		},
		{
			name:            "review mode: inside boundary -> no boundary warning, not flagged for review",
			cfg:             insideBoundary,
			input:           wellFormedEvent("Toronto"),
			wantErr:         false,
			wantNeedsReview: false,
		},
		{
			name:    "reject mode (default): outside boundary -> hard error",
			cfg:     rejectBoundary,
			input:   wellFormedEvent("Vancouver"),
			wantErr: true,
		},
		{
			name: "reject mode (default with empty Mode): outside boundary -> hard error",
			cfg: config.GeographicBoundaryConfig{
				Localities: []string{"Toronto"},
			},
			input:   wellFormedEvent("Vancouver"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := NewMockRepository()
			service := NewIngestService(repo, "https://test.com", "America/Toronto", config.ValidationConfig{RequireImage: true, AllowTestDomains: true}, zerolog.Nop())
			service.WithGeographicBoundaryConfig(tt.cfg)

			result, err := service.Ingest(context.Background(), tt.input)

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if result == nil {
				t.Fatal("Ingest() returned nil result")
			}

			if tt.wantWarningCode != "" {
				found := false
				for _, w := range result.Warnings {
					if w.Code == tt.wantWarningCode {
						found = true
						if w.Field != "location" {
							t.Errorf("warning field = %q, want %q", w.Field, "location")
						}
						break
					}
				}
				if !found {
					t.Errorf("expected warning code %q, got warnings: %v", tt.wantWarningCode, result.Warnings)
				}
			} else {
				for _, w := range result.Warnings {
					if w.Code == "outside_geo_boundary" {
						t.Errorf("unexpected outside_geo_boundary warning: %+v", w)
					}
				}
			}

			if result.NeedsReview != tt.wantNeedsReview {
				t.Errorf("NeedsReview = %v, want %v", result.NeedsReview, tt.wantNeedsReview)
			}
		})
	}
}

func TestIngestService_ResolvedVenueBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, mode, city, region      string
		occurrence, allowed, withheld bool
	}{
		{"primary reject Campbellton", "reject", "Campbellton", "NB", false, false, false},
		{"primary reject Laval", "reject", "Laval", "QC", false, false, false},
		{"primary review", "review", "Laval", "QC", false, false, false},
		{"occurrence reject", "reject", "Laval", "QC", true, false, false},
		{"occurrence review", "review", "Laval", "QC", true, false, false},
		{"allowed existing", "reject", "Toronto", "ON", false, true, false},
		{"withheld venue", "reject", "Laval", "QC", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := NewMockRepository()
			const ulid = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
			repo.SeedPlaceByULIDWithName(ulid, "place-id", "Existing Venue")
			repo.mu.Lock()
			repo.places["ulid:"+ulid].AddressLocality = tc.city
			repo.places["ulid:"+ulid].AddressRegion = tc.region
			repo.mu.Unlock()
			service := NewIngestService(repo, "https://test.com", "America/Toronto", config.ValidationConfig{AllowTestDomains: true}, zerolog.Nop())
			service.WithGeographicBoundaryConfig(config.GeographicBoundaryConfig{Regions: []string{"ON"}, Localities: []string{"Toronto"}, Mode: tc.mode})
			input := EventInput{Name: "Boundary venue", Description: "Description", StartDate: time.Now().Add(24 * time.Hour).Format(time.RFC3339), License: "CC0-1.0"}
			uri := "https://test.com/places/" + ulid
			if tc.occurrence {
				input.VirtualLocation = &VirtualLocationInput{URL: "https://example.com/watch"}
				input.Occurrences = []OccurrenceInput{{StartDate: input.StartDate, VenueID: uri}}
			} else if tc.withheld {
				input.VenueDisclosure = VenueDisclosureRegistrationRequired
				input.PublicLocality = &PublicLocality{AddressLocality: "Toronto", AddressRegion: "ON"}
				input.Offers = &OfferInput{URL: "https://example.com/register"}
				input.VirtualLocation = &VirtualLocationInput{URL: "https://example.com/watch"}
			} else {
				input.Location = &PlaceInput{ID: uri}
			}
			result, err := service.Ingest(context.Background(), input)
			if !tc.allowed && tc.mode == "reject" {
				if err == nil {
					t.Fatal("expected boundary rejection")
				}
				if len(repo.events) != 0 {
					t.Fatal("event created outside boundary")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !tc.allowed && tc.mode == "review" {
				if !result.NeedsReview || result.Event.LifecycleState != "pending_review" {
					t.Fatalf("outside venue published: %+v", result.Event)
				}
				found := false
				for _, warning := range result.Warnings {
					if warning.Code == "outside_geo_boundary" {
						found = true
					}
				}
				if !found {
					t.Fatal("missing outside_geo_boundary warning")
				}
			} else if result.Event.LifecycleState != "published" {
				t.Fatalf("expected published, got %s", result.Event.LifecycleState)
			}
		})
	}
}

func TestIngestService_ResolvedVenueBoundaryBeforeDedup(t *testing.T) {
	repo := NewMockRepository()
	const ulid = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
	repo.SeedPlaceByULIDWithName(ulid, "place-id", "Existing Venue")
	repo.mu.Lock()
	repo.places["ulid:"+ulid].AddressLocality = "Laval"
	repo.places["ulid:"+ulid].AddressRegion = "QC"
	repo.mu.Unlock()
	service := NewIngestService(repo, "https://test.com", "America/Toronto", config.ValidationConfig{AllowTestDomains: true}, zerolog.Nop())
	input := EventInput{
		Name: "Feed event", Description: "Description", StartDate: time.Now().Add(24 * time.Hour).Format(time.RFC3339), License: "CC0-1.0",
		Location: &PlaceInput{ID: "https://test.com/places/" + ulid},
		Source:   &SourceInput{URL: "https://example.com/feed", EventID: "feed-event-1"},
	}
	if _, err := service.Ingest(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	service.WithGeographicBoundaryConfig(config.GeographicBoundaryConfig{Regions: []string{"ON"}, Mode: "reject"})
	if _, err := service.Ingest(context.Background(), input); err == nil {
		t.Fatal("feed-ID duplicate bypassed resolved venue boundary")
	}
	if len(repo.events) != 1 {
		t.Fatalf("want one original event, got %d", len(repo.events))
	}
}

func TestIngestService_ResolvedNamedVenueBoundary(t *testing.T) {
	repo := NewMockRepository()
	repo.mu.Lock()
	repo.places["Existing Venue"] = &PlaceRecord{ID: "place-id", ULID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", Name: "Existing Venue", AddressLocality: "Campbellton", AddressRegion: "NB"}
	repo.mu.Unlock()
	service := NewIngestService(repo, "https://test.com", "America/Toronto", config.ValidationConfig{AllowTestDomains: true}, zerolog.Nop())
	service.WithGeographicBoundaryConfig(config.GeographicBoundaryConfig{Regions: []string{"ON"}, Mode: "reject"})
	input := EventInput{Name: "Named venue", Description: "Description", StartDate: time.Now().Add(24 * time.Hour).Format(time.RFC3339), License: "CC0-1.0", Location: &PlaceInput{Name: "Existing Venue"}}
	if _, err := service.Ingest(context.Background(), input); err == nil {
		t.Fatal("name-resolved outside venue passed boundary")
	}
	if len(repo.events) != 0 {
		t.Fatal("event created outside boundary")
	}
}
