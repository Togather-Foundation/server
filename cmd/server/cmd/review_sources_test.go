package cmd

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReviewSourcesJSON(t *testing.T) {
	reviewTestMu.Lock()
	defer reviewTestMu.Unlock()

	const response = `[{"id":"70ef88e7-5b1f-470f-9df4-eafd677a087c","name":"Library","feed_url":"https://library.example/calendar","published_event_count":2,"latest_event_date":"2026-12-03"}]` // fixed-date: wire format fixture
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/admin/events/provenance-sources" ||
			r.URL.RawQuery != "days=30&include_empty=true&limit=5&offset=10" ||
			r.Header.Get("Authorization") != "Bearer test-jwt" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(response))
	}))
	defer srv.Close()

	originalServer, originalToken := reviewServerURL, reviewTokenFlag
	originalJSON := reviewJSON
	defer func() {
		reviewServerURL, reviewTokenFlag, reviewJSON = originalServer, originalToken, originalJSON
	}()
	reviewServerURL, reviewTokenFlag = srv.URL, "test-jwt"

	root, out, _ := setupReviewCmd(t, []string{"review", "sources", "--json", "--days", "30", "--include-empty", "--limit", "5", "--offset", "10"})
	require.NoError(t, root.Execute())
	require.JSONEq(t, response, out.String())
}
