package jsonld

import (
	"testing"

	"github.com/piprate/json-gold/ld"
	"github.com/stretchr/testify/require"
)

func TestExpandRegistrationGatedVenue(t *testing.T) {
	ctx, err := LoadDefaultContext()
	require.NoError(t, err)
	const registration = "https://guild.host/register?event=7"
	document := map[string]any{
		"@context":            ctx["@context"],
		"@id":                 "https://example.org/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP",
		"eventAttendanceMode": "https://schema.org/MixedEventAttendanceMode",
		"sel:venueDisclosure": "registration_required",
		"sel:publicLocality":  map[string]any{"@type": "PostalAddress", "addressLocality": "Toronto"},
		"offers":              []any{map[string]any{"@type": "Offer", "url": registration}},
	}
	expanded, err := ld.NewJsonLdProcessor().Expand(document, ld.NewJsonLdOptions(""))
	require.NoError(t, err)
	require.Len(t, expanded, 1)
	entity := expanded[0].(map[string]any)
	const sel = "https://schema.togather.foundation/ns#"
	const schema = "https://schema.org/"
	require.Equal(t, []any{map[string]any{"@value": "registration_required"}}, entity[sel+"venueDisclosure"])
	require.Equal(t, []any{map[string]any{"@id": schema + "MixedEventAttendanceMode"}}, entity[schema+"eventAttendanceMode"])
	require.Equal(t, []any{map[string]any{
		"@type": []any{schema + "PostalAddress"}, schema + "addressLocality": []any{map[string]any{"@value": "Toronto"}},
	}}, entity[sel+"publicLocality"])
	require.Equal(t, []any{map[string]any{
		"@type": []any{schema + "Offer"}, schema + "url": []any{map[string]any{"@id": registration}},
	}}, entity[schema+"offers"])
}
