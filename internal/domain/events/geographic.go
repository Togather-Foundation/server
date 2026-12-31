package events

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/Togather-Foundation/server/internal/config"
)

func normalizeLocationName(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func boundaryWarning(err error, mode string) ValidationWarning {
	return ValidationWarning{
		Field: "location", Message: err.Error(), Code: "outside_geo_boundary",
		Details: map[string]any{"mode": mode},
	}
}

func checkPlaceBoundary(place *PlaceRecord, cfg config.GeographicBoundaryConfig) error {
	if place == nil {
		return nil
	}
	return CheckGeographicBoundary(EventInput{Location: &PlaceInput{
		AddressLocality: place.AddressLocality,
		AddressRegion:   place.AddressRegion,
	}}, cfg)
}

// checkResolvedVenueBoundary validates the stored geography of every referenced
// physical venue without creating rows. It runs before feed-ID and hash dedup
// paths, which can otherwise return before the normal place resolution step.
func (s *IngestService) checkResolvedVenueBoundary(ctx context.Context, input EventInput) error {
	if len(s.geoBoundaryConfig.Regions) == 0 && len(s.geoBoundaryConfig.Localities) == 0 {
		return nil
	}
	if input.Location != nil {
		place, _, err := s.resolvePrimaryEventPlace(ctx, s.repo, nil, *input.Location)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		if boundaryErr := checkPlaceBoundary(place, s.geoBoundaryConfig); boundaryErr != nil {
			return boundaryErr
		}
	}
	for _, occurrence := range input.Occurrences {
		if occurrence.VenueID == "" {
			continue
		}
		place, err := s.resolveCanonicalEventPlace(ctx, s.repo, PlaceInput{ID: occurrence.VenueID})
		if err != nil {
			// A missing or malformed occurrence venue is reported by the normal
			// occurrence writer with its index. Feed-ID dedup historically skips
			// occurrence writes, so do not make that path fail early.
			continue
		}
		if boundaryErr := checkPlaceBoundary(place, s.geoBoundaryConfig); boundaryErr != nil {
			return boundaryErr
		}
	}
	return nil
}

func CheckGeographicBoundary(input EventInput, cfg config.GeographicBoundaryConfig) error {
	if len(cfg.Regions) == 0 && len(cfg.Localities) == 0 {
		return nil
	}
	var city, region string
	switch {
	case input.Location != nil:
		city, region = input.Location.AddressLocality, input.Location.AddressRegion
	case input.VenueDisclosure == VenueDisclosureRegistrationRequired && input.PublicLocality != nil:
		city, region = input.PublicLocality.AddressLocality, input.PublicLocality.AddressRegion
	default:
		return nil
	}

	normalizedRegions := make(map[string]struct{}, len(cfg.Regions))
	for _, r := range cfg.Regions {
		// Regions are compared as ISO 3166-2 codes: events carry the code
		// (e.g. "ON" after normalizeRegion), so the boundary config is
		// normalized through the same mapping to accept full names too
		// (e.g. "Ontario" → "ON").
		normalizedRegions[normalizeRegion(r)] = struct{}{}
	}
	normalizedLocalities := make(map[string]struct{}, len(cfg.Localities))
	for _, l := range cfg.Localities {
		normalizedLocalities[normalizeLocationName(l)] = struct{}{}
	}

	if len(cfg.Regions) > 0 && region != "" {
		normRegion := normalizeRegion(region)
		if _, ok := normalizedRegions[normRegion]; !ok {
			return &ErrOutsideGeographicBoundary{
				Field:       "region",
				Value:       region,
				AllowedList: cfg.Regions,
			}
		}
	}

	if len(cfg.Localities) > 0 && city != "" {
		normLocality := normalizeLocationName(city)
		if _, ok := normalizedLocalities[normLocality]; !ok {
			return &ErrOutsideGeographicBoundary{
				Field:       "locality",
				Value:       city,
				AllowedList: cfg.Localities,
			}
		}
	}

	return nil
}
