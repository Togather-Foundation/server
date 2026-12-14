package events

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRegistrationGatedVenueValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event string
		mode  string
		err   string
	}{
		{"offline", `"venueDisclosure":"registration_required","publicLocality":{"addressLocality":"Toronto","addressRegion":"Ontario"},"offers":{"url":"https://guild.host/register"}`, AttendanceModeOffline, ""},
		{"hybrid with both locations gated", `"venueDisclosure":"registration_required","publicLocality":{"addressLocality":"Toronto"},"eventAttendanceMode":"https://schema.org/MixedEventAttendanceMode","offers":{"url":"https://guild.host/register"}`, AttendanceModeMixed, ""},
		{"missing city", `"venueDisclosure":"registration_required","offers":{"url":"https://guild.host/register"}`, "", "publicLocality.addressLocality"},
		{"embedded credentials", `"venueDisclosure":"registration_required","publicLocality":{"addressLocality":"Toronto"},"offers":{"url":"https://name:credential@guild.host/register"}`, "", "offers.url"},
		{"missing registration", `"venueDisclosure":"registration_required","publicLocality":{"addressLocality":"Toronto"},"url":"https://guild.host/register"`, "", "offers.url"},
		{"registration used as meeting", `"venueDisclosure":"registration_required","publicLocality":{"addressLocality":"Toronto"},"offers":{"url":"https://guild.host/register"},"virtualLocation":{"url":"https://guild.host/register"}`, "", "virtualLocation.url"},
		{"ordinary missing location", `"url":"https://guild.host/event"`, "", "location"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input EventInput
			err := json.Unmarshal([]byte(`{"name":"Civic meetup","startDate":"2026-12-15T19:00:00-05:00",`+tc.event+`}`), &input)
			require.NoError(t, err)
			result, err := ValidateEventInput(NormalizeEventInput(input), "sel.example")
			if tc.err != "" {
				require.ErrorContains(t, err, tc.err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.mode, result.AttendanceMode)
			require.Equal(t, "Toronto", result.PublicLocality.AddressLocality)
			require.Nil(t, result.VirtualLocation)
			require.Nil(t, result.Location)
		})
	}
}
