package cmd

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeSourceMoveRepairs(t *testing.T) {
	data := `[{"eventUlid":"01JM3SR3JEM651AHSD92H7KCJC","sourceEventId":"upstream","oldUrl":"https://example.org/old","newUrl":"https://example.org/new","oldStatus":404,"replacementVerified":true}]`
	repairs, err := decodeSourceMoveRepairs(strings.NewReader(data))
	require.NoError(t, err)
	require.Len(t, repairs, 1)
	require.EqualValues(t, 404, repairs[0].OldHTTPStatus)
	require.True(t, repairs[0].ReplacementVerified)

	for _, invalid := range []string{
		"null", "{}", "[{}] []", `[{"replacementVerifed":true}]`,
	} {
		_, err := decodeSourceMoveRepairs(strings.NewReader(invalid))
		require.Error(t, err)
	}
}
