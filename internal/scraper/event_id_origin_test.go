package scraper

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestSelectorEventIDOrigin(t *testing.T) {
	var source SourceConfig
	require.NoError(t, yaml.Unmarshal([]byte(`
name: concert-source
url: https://old.example/concerts/
urls:
  - https://new.example/concerts/
tier: 1
license: CC0-1.0
selectors:
  event_list: article
  url: a
  event_id_origin:
    from: https://new.example
    to: https://old.example
`), &source))
	require.NoError(t, ValidateConfig(source))

	// Confirm the mapping survives the JSON round trip used by database configs.
	encoded, err := json.Marshal(source)
	require.NoError(t, err)
	source = SourceConfig{}
	require.NoError(t, json.Unmarshal(encoded, &source))

	for _, tc := range []struct {
		name, url, explicitID, wantID string
	}{
		{"publisher URL", "https://new.example/events/x%2Fy?b=2&a=1#anchor", "", "https://old.example/events/x%2Fy?b=2&a=1#anchor"},
		{"foreign URL", "https://new.example.other/events/x", "", "https://new.example.other/events/x"},
		{"other scheme", "http://new.example/events/x", "", "http://new.example/events/x"},
		{"explicit ID", "https://new.example/events/x", "publisher-id", "publisher-id"},
		{"credentials", "https://user@new.example/events/x", "", "https://user@new.example/events/x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := RawEvent{Name: "Concert", StartDate: "2030-01-04T20:00:00Z", URL: tc.url, SourceEventID: tc.explicitID}
			event, err := NormalizeRawEvent(raw, source, time.Date(2029, 12, 1, 0, 0, 0, 0, time.UTC))
			require.NoError(t, err)
			require.Equal(t, tc.wantID, event.Source.EventID)
			require.Equal(t, tc.url, event.URL)
			require.Equal(t, source.URL, event.Source.URL)
		})
	}
}

func TestValidateSelectorEventIDOrigin(t *testing.T) {
	source := SourceConfig{
		Name:      "concert-source",
		URL:       "https://new.example/concerts/",
		Tier:      1,
		License:   "CC0-1.0",
		Selectors: SelectorConfig{EventList: "article", URL: "a"},
	}
	for _, origin := range []string{
		"", "//example.org", "ftp://example.org", "https://",
		"https://user@example.org", "https://example.org/", "https://example.org/path",
		"https://example.org?", "https://example.org?key=value", "https://example.org#",
	} {
		t.Run(origin, func(t *testing.T) {
			source.Selectors.EventIDOrigin = &EventIDOriginConfig{From: origin, To: "https://old.example"}
			require.ErrorContains(t, ValidateConfig(source), "selectors.event_id_origin.from:")
			source.Selectors.EventIDOrigin = &EventIDOriginConfig{From: "https://new.example", To: origin}
			require.ErrorContains(t, ValidateConfig(source), "selectors.event_id_origin.to:")
		})
	}

	source.Selectors.EventIDOrigin = &EventIDOriginConfig{From: "https://new.example:8443", To: "https://old.example"}
	require.NoError(t, ValidateConfig(source))
	source.Tier = 0
	require.ErrorContains(t, ValidateConfig(source), "requires tier 1 or tier 2 CSS extraction")
	source.Tier = 1
	source.Selectors.URL = ""
	require.ErrorContains(t, ValidateConfig(source), "requires selectors.url")
}
