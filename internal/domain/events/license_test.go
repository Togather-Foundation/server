package events

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEventLicenseAttributions(t *testing.T) {
	t.Run("omitted licence defaults to CC0", func(t *testing.T) {
		input, err := ValidateEventInput(validEventInput(), "")
		require.NoError(t, err)
		require.Equal(t, []LicenseAttribution{contribution(LicenseCC0, "", "", "")}, eventLicenseAttributions(input))
	})

	t.Run("Toronto source supplies official fallback", func(t *testing.T) {
		input := validEventInput()
		input.Source = &SourceInput{URL: "https://open.toronto.ca/dataset/festivals-events/", License: LicenseToronto, EventID: "festival-1"}
		validated, err := ValidateEventInput(input, "")
		require.NoError(t, err)
		entries := eventLicenseAttributions(validated)
		require.Len(t, entries, 1)
		require.Equal(t, LicenseToronto, entries[0].License)
		require.Equal(t, torontoAttribution, entries[0].AttributionText)
		require.Equal(t, "https://open.toronto.ca/open-data-licence/", entries[0].LicenseURL)
		require.Equal(t, input.Source.URL, entries[0].SourceURL)
	})

	t.Run("event and feed credit decode and remain distinct", func(t *testing.T) {
		var input EventInput
		require.NoError(t, json.Unmarshal([]byte(`{
			"license":"CC-BY-4.0",
			"attributionText":"Theatre programme by Example Arts",
			"attributionURL":"https://example.org/credit",
			"source":{"license":"OGL-Toronto","url":"https://open.toronto.ca/dataset/festivals-events/",
				"attributionText":"Credit requested by the City","attributionURL":"https://open.toronto.ca/"}
		}`), &input))
		require.NoError(t, validateEventLicenses(&input))
		entries := eventLicenseAttributions(input)
		require.Len(t, entries, 2)
		require.Equal(t, LicenseCCBY, entries[0].License)
		require.Equal(t, "Theatre programme by Example Arts", entries[0].AttributionText)
		require.Equal(t, "https://example.org/credit", entries[0].AttributionURL)
		require.Equal(t, LicenseToronto, entries[1].License)
		require.Equal(t, "Credit requested by the City", entries[1].AttributionText)
		require.Equal(t, "https://open.toronto.ca/", entries[1].AttributionURL)
	})

	t.Run("unsupported terms and unsafe attribution links fail validation", func(t *testing.T) {
		for _, source := range []SourceInput{
			{License: "CC-BY-NC-4.0", AttributionText: "Credit"},
			{License: LicenseCCBY},
			{License: LicenseToronto, AttributionURL: "javascript:alert(1)"},
		} {
			input := validEventInput()
			input.Source = &source
			_, err := ValidateEventInput(input, "")
			var validationErr ValidationError
			require.ErrorAs(t, err, &validationErr)
			require.Equal(t, "source.license", validationErr.Field)
		}
	})
}

func TestEventInputRejectsProjectedAttributions(t *testing.T) {
	for _, payload := range []string{
		`{"name":"Merged event","sel:licenseStatus":"mixed"}`,
		`{"name":"Merged event","sel:attributions":[{"sel:licenseId":"CC-BY-4.0"}]}`,
		`{"name":"Merged event","https://schema.togather.foundation/ns#licenseStatus":"unknown"}`,
		`{"name":"Merged event","https://schema.togather.foundation/ns#attributions":[{}]}`,
	} {
		var input EventInput
		require.Error(t, json.Unmarshal([]byte(payload), &input))
	}
}
