package integration

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Togather-Foundation/server/internal/geocoding"
	"github.com/Togather-Foundation/server/internal/geocoding/nominatim"
	"github.com/Togather-Foundation/server/internal/storage/postgres"
	"github.com/Togather-Foundation/server/tests/testhelpers"
	"github.com/stretchr/testify/require"
)

type geocodingTransportFunc func(*http.Request) (*http.Response, error)

func (f geocodingTransportFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestGeocode_ProviderFailureCache(t *testing.T) {
	initShared(t)
	testhelpers.ResetDatabase(t, sharedPool)
	cache := postgres.NewGeocodingCacheRepository(sharedPool)
	const country = "ca"

	for _, tc := range []struct {
		name          string
		providerError error
		wantError     string
		wantRows      int
	}{
		{name: "deadline", providerError: context.DeadlineExceeded, wantError: "context deadline exceeded"},
		{name: "cancellation", providerError: context.Canceled, wantError: "context canceled"},
		{name: "rate limit", wantError: "rate limited (429)", wantRows: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			query := "Geocoding failure cache test venue: " + tc.name
			// Inject the error at the transport so the database context stays live.
			// With the guard removed, a cache write can then succeed.
			transport := geocodingTransportFunc(func(*http.Request) (*http.Response, error) {
				if tc.providerError != nil {
					return nil, tc.providerError
				}
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			})
			client := nominatim.NewClient("http://geocoder.invalid", "test@example.com", nominatim.WithHTTPClient(&http.Client{Transport: transport}))
			service := geocoding.NewGeocodingService(client, cache, testhelpers.TestLogger(), country)

			result, err := service.Geocode(ctx, query, country)
			require.ErrorIs(t, err, geocoding.ErrGeocodingFailed)
			require.ErrorContains(t, err, tc.wantError)
			require.Nil(t, result)

			var rows int
			err = sharedPool.QueryRow(ctx, `SELECT count(*) FROM geocoding_failures WHERE query_normalized = $1 AND country_codes = $2`,
				postgres.NormalizeQuery(query), country).Scan(&rows)
			require.NoError(t, err)
			require.Equal(t, tc.wantRows, rows, "geocoding_failures rows for %q", query)
		})
	}
}
