package events

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRegistrationGatedOnlineValidation(t *testing.T) {
	const registration = "https://guild.host/register?event=1#signup"
	const onlineMode = `"eventAttendanceMode":"https://schema.org/OnlineEventAttendanceMode"`
	const disclosure = `"virtualLocationDisclosure":"registration_required"`
	const offer = `"offers":{"url":"` + registration + `"}`
	for _, tc := range []struct {
		name   string
		fields string
		err    string
	}{
		{"online", onlineMode + "," + disclosure + "," + offer, ""},
		{"no marker", onlineMode + "," + offer, "location"},
		{"no mode", disclosure + "," + offer, "eventAttendanceMode"},
		{"mixed", `"eventAttendanceMode":"https://schema.org/MixedEventAttendanceMode",` + disclosure + "," + offer, "eventAttendanceMode"},
		{"no offer", onlineMode + "," + disclosure + `,"url":"` + registration + `"`, "offers.url"},
		{"credentials", onlineMode + "," + disclosure + `,"offers":{"url":"https://user:secret@guild.host/register"}`, "offers.url"},
		{"scheme must be supplied", onlineMode + "," + disclosure + `,"offers":{"url":"guild.host/register"}`, "offers.url"},
		{"place", onlineMode + "," + disclosure + "," + offer + `,"location":{"name":"Venue"}`, "location"},
		{"public locality", onlineMode + "," + disclosure + "," + offer + `,"publicLocality":{"addressLocality":"Toronto"}`, "publicLocality"},
		{"registration as join URL", onlineMode + "," + disclosure + "," + offer + `,"virtualLocation":{"url":"` + registration + `"}`, "virtualLocation"},
		{"occurrence location", onlineMode + "," + disclosure + "," + offer + `,"occurrences":[{"startDate":"2026-12-15T19:00:00-05:00","virtualUrl":"https://guild.host/join"}]`, "occurrences[0].virtualUrl"},
		{"occurrence inherits disclosure", onlineMode + "," + disclosure + "," + offer + `,"occurrences":[{"startDate":"2026-12-15T19:00:00-05:00"}]`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input EventInput
			require.NoError(t, json.Unmarshal([]byte(`{"name":"Online meetup","startDate":"2026-12-15T19:00:00-05:00",`+tc.fields+`}`), &input))
			result, err := ValidateEventInput(NormalizeEventInput(input), "sel.example")
			if tc.err != "" {
				var validation ValidationError
				require.ErrorAs(t, err, &validation)
				require.Equal(t, tc.err, validation.Field)
				return
			}
			require.NoError(t, err)
			require.Equal(t, AttendanceModeOnline, result.AttendanceMode)
			require.Equal(t, VirtualLocationDisclosureRegistrationRequired, result.VirtualLocationDisclosure)
			require.Equal(t, registration, result.Offers.URL)
			require.Nil(t, result.Location)
			require.Nil(t, result.VirtualLocation)
		})
	}
}
