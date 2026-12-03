package integration

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAdminBulkReviewDecisions(t *testing.T) {
	env := setupTestEnv(t)
	insertAdminUser(t, env, "admin", "admin-password-123", "admin@togather.test", "admin")
	token := adminLogin(t, env, "admin", "admin-password-123")
	key := insertAPIKey(t, env, "agent-bulk-review")

	first := eventIDFromPayload(createTestEvent(t, env, key,
		"Brass Masterclass", "https://example.com/brass"))
	second := eventIDFromPayload(createTestEvent(t, env, key,
		"Garden Tours", "https://example.com/garden"))
	firstReview := insertPendingReviewDirect(t, env, first, []byte("[]"), nil)
	secondReview := insertPendingReviewDirect(t, env, second, []byte("[]"), nil)
	setEventLifecycle(t, env, first, "pending_review")
	setEventLifecycle(t, env, second, "pending_review")

	type item struct {
		ID     int    `json:"id"`
		Status string `json:"status"`
	}
	batch := func(ids []int, action string, preview bool, reason string) []item {
		t.Helper()
		payload, err := json.Marshal(map[string]any{
			"ids": ids, "action": action, "dry_run": preview, "reason": reason,
		})
		require.NoError(t, err)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
			env.Server.URL+"/api/v1/admin/review-queue/batch", bytes.NewReader(payload))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := env.Server.Client().Do(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		require.Equal(t, http.StatusOK, resp.StatusCode)

		var response struct {
			DryRun  bool   `json:"dry_run"`
			Results []item `json:"results"`
		}
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&response))
		require.Equal(t, preview, response.DryRun)
		return response.Results
	}

	require.Equal(t, []item{{firstReview, "eligible"}, {secondReview, "eligible"}},
		batch([]int{firstReview, secondReview}, "approve", true, ""))
	require.Equal(t, "pending", getReviewStatus(t, env, firstReview))
	require.Equal(t, "pending", getReviewStatus(t, env, secondReview))

	require.Equal(t, []item{{math.MaxInt32, "not_found"}, {firstReview, "approved"}},
		batch([]int{math.MaxInt32, firstReview}, "approve", false, ""))
	require.Equal(t, "approved", getReviewStatus(t, env, firstReview))
	require.Equal(t, "published", getEventLifecycle(t, env, first))

	require.Equal(t, []item{{firstReview, "skipped"}, {secondReview, "rejected"}},
		batch([]int{firstReview, secondReview}, "reject", false, "Event cancelled"))
	require.Equal(t, "rejected", getReviewStatus(t, env, secondReview))
	require.Equal(t, "deleted", getEventLifecycle(t, env, second))
	require.Equal(t, []item{{secondReview, "skipped"}},
		batch([]int{secondReview}, "reject", false, "Event cancelled"))

	// A pending row can outlive an independent admin deletion.
	deletedReview := insertPendingReviewDirect(t, env, second, []byte("[]"), nil)
	require.Equal(t, []item{{deletedReview, "conflict"}},
		batch([]int{deletedReview}, "approve", false, ""))
	require.Equal(t, "pending", getReviewStatus(t, env, deletedReview))
	require.Equal(t, "deleted", getEventLifecycle(t, env, second))
}
