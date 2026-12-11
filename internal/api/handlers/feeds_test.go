package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/federation"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
)

type mockChangeFeedRepo struct {
	rows      []federation.ListEventChangesRow
	lastArgs  federation.ListEventChangesParams
	returnErr error
}

func (m *mockChangeFeedRepo) ListEventChanges(_ context.Context, arg federation.ListEventChangesParams) ([]federation.ListEventChangesRow, error) {
	m.lastArgs = arg
	if m.returnErr != nil {
		return nil, m.returnErr
	}
	return m.rows, nil
}

func TestFeedsHandlerListChangesSuccess(t *testing.T) {
	id := uuid.MustParse("550e8400-e29b-41d4-a716-446655440000")
	eventID := uuid.MustParse("6ba7b810-9dad-11d1-80b4-00c04fd430c8")
	now := time.Now().UTC()

	row := federation.ListEventChangesRow{
		ID:                pgtype.UUID{Bytes: id, Valid: true},
		EventID:           pgtype.UUID{Bytes: eventID, Valid: true},
		Action:            "create",
		ChangedFields:     json.RawMessage(`{}`),
		Snapshot:          json.RawMessage(`{"ulid":"01J0KXMQZ8RPXJPN8J9Q6TK0WP","name":"Jazz Fest"}`),
		ChangedAt:         pgtype.Timestamptz{Time: now, Valid: true},
		SequenceNumber:    pgtype.Int8{Int64: 42, Valid: true},
		EventUlid:         "01J0KXMQZ8RPXJPN8J9Q6TK0WP",
		FederationUri:     pgtype.Text{String: "https://example.org/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", Valid: true},
		LicenseUrl:        "https://creativecommons.org/publicdomain/zero/1.0/",
		LicenseStatus:     "cc0",
		SourceTimestamp:   pgtype.Timestamptz{Time: now.Add(-time.Hour), Valid: true},
		ReceivedTimestamp: pgtype.Timestamptz{Time: now, Valid: true},
	}

	repo := &mockChangeFeedRepo{rows: []federation.ListEventChangesRow{row}}
	service := federation.NewChangeFeedService(repo, zerolog.Nop(), "https://example.org")
	h := NewFeedsHandler(service, "test", "https://example.org")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/feeds/changes?include_snapshot=true", nil)
	res := httptest.NewRecorder()

	h.ListChanges(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))
	changesValue, ok := payload["changes"].([]any)
	require.True(t, ok)
	require.Len(t, changesValue, 1)
	change, ok := changesValue[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, map[string]any{}, change["changed_fields"])
	require.Equal(t, now.Add(-time.Hour).Format(time.RFC3339Nano), change["source_timestamp"])
	snapshot, ok := change["snapshot"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "Event", snapshot["@type"])
	require.Equal(t, "https://example.org/events/01J0KXMQZ8RPXJPN8J9Q6TK0WP", snapshot["@id"])
}

func TestFeedsHandlerListChangesPagination(t *testing.T) {
	now := time.Now().UTC()
	mkRow := func(seq int64, action string) federation.ListEventChangesRow {
		return federation.ListEventChangesRow{
			ID:                pgtype.UUID{Bytes: uuid.MustParse("550e8400-e29b-41d4-a716-446655440000"), Valid: true},
			EventID:           pgtype.UUID{Bytes: uuid.MustParse("6ba7b810-9dad-11d1-80b4-00c04fd430c8"), Valid: true},
			Action:            action,
			ChangedAt:         pgtype.Timestamptz{Time: now, Valid: true},
			SequenceNumber:    pgtype.Int8{Int64: seq, Valid: true},
			EventUlid:         "01J0KXMQZ8RPXJPN8J9Q6TK0WP",
			LicenseUrl:        "https://creativecommons.org/publicdomain/zero/1.0/",
			LicenseStatus:     "cc0",
			ReceivedTimestamp: pgtype.Timestamptz{Time: now, Valid: true},
		}
	}

	// Two rows, limit=1: the service fetches limit+1, so has_more must be true and
	// next_cursor must be set. Covers the envelope field that used to be dropped.
	repo := &mockChangeFeedRepo{rows: []federation.ListEventChangesRow{
		mkRow(1, "create"),
		mkRow(2, "update"),
	}}
	service := federation.NewChangeFeedService(repo, zerolog.Nop(), "https://example.org")
	h := NewFeedsHandler(service, "test", "https://example.org")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/feeds/changes?limit=1", nil)
	res := httptest.NewRecorder()
	h.ListChanges(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	hasMore, ok := payload["has_more"].(bool)
	require.True(t, ok, "has_more must be present and boolean")
	require.True(t, hasMore)
	require.NotEmpty(t, payload["next_cursor"])
	require.Len(t, payload["changes"].([]any), 1)
}

func TestFeedsHandlerListChangesFinalPage(t *testing.T) {
	now := time.Now().UTC()
	repo := &mockChangeFeedRepo{rows: []federation.ListEventChangesRow{{
		ID:                pgtype.UUID{Bytes: uuid.MustParse("550e8400-e29b-41d4-a716-446655440000"), Valid: true},
		EventID:           pgtype.UUID{Bytes: uuid.MustParse("6ba7b810-9dad-11d1-80b4-00c04fd430c8"), Valid: true},
		Action:            "create",
		ChangedAt:         pgtype.Timestamptz{Time: now, Valid: true},
		SequenceNumber:    pgtype.Int8{Int64: 1, Valid: true},
		EventUlid:         "01J0KXMQZ8RPXJPN8J9Q6TK0WP",
		LicenseUrl:        "https://creativecommons.org/publicdomain/zero/1.0/",
		LicenseStatus:     "cc0",
		ReceivedTimestamp: pgtype.Timestamptz{Time: now, Valid: true},
	}}}
	service := federation.NewChangeFeedService(repo, zerolog.Nop(), "https://example.org")
	h := NewFeedsHandler(service, "test", "https://example.org")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/feeds/changes", nil)
	res := httptest.NewRecorder()
	h.ListChanges(res, req)

	require.Equal(t, http.StatusOK, res.Code)

	var payload map[string]any
	require.NoError(t, json.NewDecoder(res.Body).Decode(&payload))

	hasMore, ok := payload["has_more"].(bool)
	require.True(t, ok, "has_more must be present and boolean")
	require.False(t, hasMore)
	require.Empty(t, payload["next_cursor"])
	change := payload["changes"].([]any)[0].(map[string]any)
	require.NotContains(t, change, "source_timestamp")
}

func TestChangeEntryOmitsZeroSourceTimestamp(t *testing.T) {
	encoded, err := json.Marshal(federation.ChangeEntry{})
	require.NoError(t, err)
	var entry map[string]any
	require.NoError(t, json.Unmarshal(encoded, &entry))
	require.NotContains(t, entry, "source_timestamp")
}

func TestFeedsHandlerListChangesInvalidLimit(t *testing.T) {
	repo := &mockChangeFeedRepo{}
	service := federation.NewChangeFeedService(repo, zerolog.Nop(), "https://example.org")
	h := NewFeedsHandler(service, "test", "https://example.org")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/feeds/changes?limit=9999", nil)
	res := httptest.NewRecorder()

	h.ListChanges(res, req)

	require.Equal(t, http.StatusBadRequest, res.Code)
}

func TestFeedsHandlerListChangesInvalidCursor(t *testing.T) {
	repo := &mockChangeFeedRepo{}
	service := federation.NewChangeFeedService(repo, zerolog.Nop(), "https://example.org")
	h := NewFeedsHandler(service, "test", "https://example.org")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/feeds/changes?since=invalid-cursor", nil)
	res := httptest.NewRecorder()

	h.ListChanges(res, req)

	require.Equal(t, http.StatusBadRequest, res.Code)
}
