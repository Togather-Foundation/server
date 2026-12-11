package schema

import (
	"testing"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/stretchr/testify/require"
)

func TestEventLicensingChecksLegacyLicenceConsistency(t *testing.T) {
	const (
		cc0     = "https://creativecommons.org/publicdomain/zero/1.0/"
		ccby    = "https://creativecommons.org/licenses/by/4.0/"
		toronto = "https://open.toronto.ca/open-data-licence/"
	)
	for _, tc := range []struct {
		name, status, url, wantStatus, wantURL string
	}{
		{"legacy default", "cc0", "", "cc0", cc0},
		{"historical CC0 URL canonicalized", "cc0", "http://creativecommons.org/publicdomain/zero/1.0", "cc0", cc0},
		{"contradictory CC0 status", "cc0", ccby, "unknown", ""},
		{"legacy CC BY default URL", "cc-by", cc0, "cc-by", ""},
		{"legacy proprietary default URL", "proprietary", cc0, "proprietary", ""},
		{"attribution required default URL", "attribution_required", cc0, "attribution_required", ""},
		{"legacy verified CC BY", "cc-by", ccby, "cc-by", ccby},
		{"Toronto", "attribution_required", toronto, "attribution_required", toronto},
		{"mixed placeholder URL", "mixed", cc0, "mixed", ""},
		{"unknown placeholder URL", "unknown", cc0, "unknown", ""},
		{"missing class", "", cc0, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			licensing := EventLicensingFromEvent(&events.Event{LicenseStatus: tc.status, LicenseURL: tc.url})
			require.Equal(t, tc.wantStatus, licensing.LicenseStatus)
			require.Equal(t, tc.wantURL, licensing.License)
		})
	}
}

func TestEventLicensingChecksStoredContributionLinks(t *testing.T) {
	const cc0 = "https://creativecommons.org/publicdomain/zero/1.0/"
	licensing := EventLicensingFromEvent(&events.Event{
		LicenseStatus: "cc0",
		LicenseURL:    cc0,
		Attributions: []events.LicenseAttribution{
			{
				License:         "CC-BY-4.0",
				LicenseURL:      cc0,
				AttributionText: "Credit to the publisher.",
				AttributionURL:  "https://private:token@example.com/credits",
				SourceURL:       "javascript:alert(1)",
			},
		},
	})
	require.Equal(t, "unknown", licensing.LicenseStatus)
	require.Empty(t, licensing.License)
	require.Equal(t, []EventAttribution{
		{LicenseID: "unknown", AttributionText: "Credit to the publisher."},
	}, licensing.Attributions)
}
