package places

import (
	"context"
	"testing"

	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/stretchr/testify/require"
)

type boundaryPlaceRepo struct {
	Repository
	place       Place
	updateCalls int
}

func (r *boundaryPlaceRepo) GetByULID(_ context.Context, _ string) (*Place, error) {
	copy := r.place
	return &copy, nil
}

func (r *boundaryPlaceRepo) Update(_ context.Context, _ string, params UpdatePlaceParams) (*Place, error) {
	r.updateCalls++
	if params.City != nil {
		r.place.City = *params.City
	}
	if params.Region != nil {
		r.place.Region = *params.Region
	}
	if params.Description != nil {
		r.place.Description = *params.Description
	}
	return &r.place, nil
}

func TestUpdatePlaceBoundaryAfterPublication(t *testing.T) {
	for _, mode := range []string{"reject", "review"} {
		t.Run(mode, func(t *testing.T) {
			// A published event can already refer to this addressless place.
			// A later place edit must not give that event an outside address.
			repo := &boundaryPlaceRepo{place: Place{ULID: "01JPLACE", City: "", Region: ""}}
			service := NewService(repo).WithGeographicBoundaryConfig(config.GeographicBoundaryConfig{
				Localities: []string{"Toronto"}, Regions: []string{"ON"}, Mode: mode,
			})
			outsideCity, insideRegion := "Montreal", "ON"
			_, err := service.Update(context.Background(), repo.place.ULID, UpdatePlaceParams{City: &outsideCity, Region: &insideRegion})
			var outside *events.ErrOutsideGeographicBoundary
			require.ErrorAs(t, err, &outside)
			require.Equal(t, "locality", outside.Field)
			require.Zero(t, repo.updateCalls)
			require.Empty(t, repo.place.City)
			require.Empty(t, repo.place.Region)

			insideCity, outsideRegion := "Toronto", "QC"
			_, err = service.Update(context.Background(), repo.place.ULID, UpdatePlaceParams{City: &insideCity, Region: &outsideRegion})
			require.ErrorAs(t, err, &outside)
			require.Equal(t, "region", outside.Field)
			require.Zero(t, repo.updateCalls)

			_, err = service.Update(context.Background(), repo.place.ULID, UpdatePlaceParams{City: &insideCity, Region: &insideRegion})
			require.NoError(t, err)
			require.Equal(t, 1, repo.updateCalls)
			require.Equal(t, "Toronto", repo.place.City)
			require.Equal(t, "ON", repo.place.Region)
		})
	}
}

func TestUpdatePlaceBoundaryOnlyChecksAddressChanges(t *testing.T) {
	repo := &boundaryPlaceRepo{place: Place{ULID: "01JPLACE", City: "Montreal", Region: "QC"}}
	service := NewService(repo).WithGeographicBoundaryConfig(config.GeographicBoundaryConfig{
		Localities: []string{"Toronto"}, Regions: []string{"ON"},
	})
	description := "Curated description"
	_, err := service.Update(context.Background(), repo.place.ULID, UpdatePlaceParams{Description: &description})
	require.NoError(t, err)
	require.Equal(t, 1, repo.updateCalls)
	require.Equal(t, description, repo.place.Description)

	city := "Toronto"
	_, err = service.Update(context.Background(), repo.place.ULID, UpdatePlaceParams{City: &city})
	var outside *events.ErrOutsideGeographicBoundary
	require.ErrorAs(t, err, &outside) // unchanged QC still lies outside the configured region
	require.Equal(t, 1, repo.updateCalls)

	street := "1 Outside Street"
	_, err = service.Update(context.Background(), repo.place.ULID, UpdatePlaceParams{StreetAddress: &street})
	require.ErrorAs(t, err, &outside)
	require.Equal(t, 1, repo.updateCalls)
}
