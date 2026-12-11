package jsonld

import (
	"testing"

	"github.com/piprate/json-gold/ld"
	"github.com/stretchr/testify/require"
)

func TestExpandEventAttribution(t *testing.T) {
	ctx, err := LoadDefaultContext()
	require.NoError(t, err)
	document := map[string]any{
		"@context":          ctx["@context"],
		"@id":               "https://example.org/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP",
		"sel:licenseStatus": "mixed",
		"sel:attributions": []any{
			map[string]any{
				"sel:licenseId":       "OGL-Toronto",
				"license":             "https://open.toronto.ca/open-data-licence/",
				"sel:attributionText": "Contains information licensed under the Open Government Licence – Toronto.",
			},
			map[string]any{
				"sel:licenseId":       "CC-BY-4.0",
				"license":             "https://creativecommons.org/licenses/by/4.0/",
				"sel:attributionText": "Credit to the source",
				"sel:attributionURL":  "https://example.org/credits",
				"sel:sourceUrl":       "https://example.org/events",
			},
		},
	}

	expanded, err := ld.NewJsonLdProcessor().Expand(document, ld.NewJsonLdOptions(""))
	require.NoError(t, err)
	require.Len(t, expanded, 1)
	entity := expanded[0].(map[string]any)
	const sel = "https://schema.togather.foundation/ns#"
	credits := entity[sel+"attributions"].([]any)
	require.Len(t, credits, 2)
	require.Equal(t, []any{map[string]any{"@id": "https://open.toronto.ca/open-data-licence/"}},
		credits[0].(map[string]any)["https://schema.org/license"])
	ccby := credits[1].(map[string]any)
	require.Equal(t, []any{map[string]any{"@id": "https://example.org/credits"}}, ccby[sel+"attributionURL"])
	require.Equal(t, []any{map[string]any{"@id": "https://example.org/events"}}, ccby[sel+"sourceUrl"])
}
