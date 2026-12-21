package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetWithProblemDetailSurfacesSourceError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"https://sel.events/problems/validation-error","title":"Invalid request","status":400,"detail":"source: must be a source name or UUID","instance":"/api/v1/admin/events/series-candidates"}`))
	}))
	defer srv.Close()

	_, err := getWithProblemDetail(srv.Client(), srv.URL, "")
	if err == nil {
		t.Fatal("expected an error from a 400 response")
	}
	for _, want := range []string{"server returned status 400", "Invalid request", "must be a source name or UUID"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q: %v", want, err)
		}
	}
}

func TestPrintSeriesCandidates(t *testing.T) {
	resp := SeriesCandidatesResponse{
		TotalClusters: 1,
		Items: []SeriesCandidateItem{
			{
				SuggestedCanonicalULID: "01HEVENT000000000000000001",
				Name:                   "Family Storytime",
				Venue:                  SeriesCandidateVenue{ID: "01HPLACE000000000000000001", Name: "Main Branch"},
				DayOfWeek:              2,
				LocalStartTime:         "18:00",
				EventCount:             3,
				OccurrenceCount:        3,
				FirstDate:              "2026-11-10",
				LastDate:               "2026-11-24",
				Members: []SeriesCandidateMember{
					{ULID: "01HEVENT000000000000000001", Name: "Family Storytime", StartDate: "2026-11-10", OccurrenceCount: 1, LifecycleState: "published"},
					{ULID: "01HEVENT000000000000000002", Name: "Family Storytime", StartDate: "2026-11-17", OccurrenceCount: 1, LifecycleState: "published"},
					{ULID: "01HEVENT000000000000000003", Name: "Family Storytime (Toddler)", StartDate: "2026-11-24", OccurrenceCount: 1, LifecycleState: "published"},
				},
			},
		},
	}

	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 0)
	got := out.String()

	for _, want := range []string{
		"1) Family Storytime — Main Branch — Tue 18:00 — 3 events — 2026-11-10..2026-11-24",
		"names differ: inspect carefully",
		"canonical: 01HEVENT000000000000000001",
		"members:",
		"* 01HEVENT000000000000000001  2026-11-10  Family Storytime",
		"  01HEVENT000000000000000003  2026-11-24  Family Storytime (Toddler)",
		"next: server review consolidate 01HEVENT000000000000000001 01HEVENT000000000000000002 01HEVENT000000000000000003 --transfer-occurrences --dry-run",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q\n---\n%s", want, got)
		}
	}
}

func TestPrintSeriesCandidatesPagingHeader(t *testing.T) {
	items := make([]SeriesCandidateItem, 20)
	for i := range items {
		items[i] = SeriesCandidateItem{
			SuggestedCanonicalULID: "01HEVENT000000000000000001",
			Name:                   "Family Storytime",
			Venue:                  SeriesCandidateVenue{Name: "Main Branch"},
			DayOfWeek:              2,
			LocalStartTime:         "18:00",
			EventCount:             2,
			FirstDate:              "2026-11-10",
			LastDate:               "2026-11-17",
			Members: []SeriesCandidateMember{
				{ULID: "01HEVENT000000000000000001", Name: "Family Storytime", StartDate: "2026-11-10"},
				{ULID: "01HEVENT000000000000000002", Name: "Family Storytime", StartDate: "2026-11-17"},
			},
		}
	}

	resp := SeriesCandidatesResponse{TotalClusters: 526, Truncated: true, Items: items}
	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 200)

	want := "526 series candidate(s) (showing 201-220 of 526; next: --offset 220)"
	if !strings.Contains(out.String(), want) {
		t.Errorf("paging header missing %q\n---\n%s", want, out.String())
	}
	if !strings.Contains(out.String(), "\n201) Family Storytime") {
		t.Errorf("cluster numbering should be global on page 2 (start at 201):\n%s", out.String())
	}
}

func TestPrintSeriesCandidatesOffsetPastEnd(t *testing.T) {
	resp := SeriesCandidatesResponse{TotalClusters: 526}
	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 600)

	want := "526 series candidate(s) (offset 600 is past the end)"
	if !strings.Contains(out.String(), want) {
		t.Errorf("past-the-end output missing %q\n---\n%s", want, out.String())
	}
}

func TestPrintSeriesCandidatesNextOffsetRespectsMax(t *testing.T) {
	// A page ending at 10200 would suggest an offset the CLI's own validator
	// rejects, so the header keeps the range and omits the hint.
	items := make([]SeriesCandidateItem, 10)
	for i := range items {
		items[i] = SeriesCandidateItem{
			SuggestedCanonicalULID: "01HEVENT000000000000000001",
			Name:                   "Family Storytime",
			Members: []SeriesCandidateMember{
				{ULID: "01HEVENT000000000000000001", Name: "Family Storytime"},
				{ULID: "01HEVENT000000000000000002", Name: "Family Storytime"},
			},
		}
	}
	resp := SeriesCandidatesResponse{TotalClusters: 10300, Truncated: true, Items: items}
	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 10190)

	if !strings.Contains(out.String(), "(showing 10191-10200 of 10300)") {
		t.Errorf("range header missing:\n%s", out.String())
	}
	if strings.Contains(out.String(), "next: --offset") {
		t.Errorf("must not suggest an offset above seriesMaxOffset:\n%s", out.String())
	}
}

func TestPrintSeriesCandidatesLastPageHeader(t *testing.T) {
	resp := SeriesCandidatesResponse{
		TotalClusters: 205,
		Items: []SeriesCandidateItem{{
			SuggestedCanonicalULID: "01HEVENT000000000000000001",
			Name:                   "Family Storytime",
			EventCount:             2,
			Members: []SeriesCandidateMember{
				{ULID: "01HEVENT000000000000000001", Name: "Family Storytime"},
				{ULID: "01HEVENT000000000000000002", Name: "Family Storytime"},
			},
		}},
	}
	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 204)

	want := "205 series candidate(s) (showing 205-205 of 205)"
	if !strings.Contains(out.String(), want) {
		t.Errorf("last-page header missing %q\n---\n%s", want, out.String())
	}
	if strings.Contains(out.String(), "next: --offset") {
		t.Errorf("last page must not suggest a next offset:\n%s", out.String())
	}
}

func TestValidateSeriesFlagsOffset(t *testing.T) {
	old := seriesOffset
	defer func() { seriesOffset = old }()

	for _, invalid := range []int{-1, 10001} {
		seriesOffset = invalid
		if err := validateSeriesFlags(); err == nil {
			t.Errorf("offset %d should fail client-side validation", invalid)
		}
	}

	for _, valid := range []int{0, 1, 10000} {
		seriesOffset = valid
		if err := validateSeriesFlags(); err != nil {
			t.Errorf("offset %d should be accepted: %v", valid, err)
		}
	}
}

func TestPrintSeriesCandidatesUniformNames(t *testing.T) {
	resp := SeriesCandidatesResponse{
		TotalClusters: 1,
		Items: []SeriesCandidateItem{{
			SuggestedCanonicalULID: "01HEVENT000000000000000001",
			Name:                   "Family Storytime",
			Venue:                  SeriesCandidateVenue{Name: "Main Branch"},
			EventCount:             2,
			Members: []SeriesCandidateMember{
				{ULID: "01HEVENT000000000000000001", Name: "Family Storytime", StartDate: "2026-11-10"},
				{ULID: "01HEVENT000000000000000002", Name: " family storytime ", StartDate: "2026-11-17"},
			},
		}},
	}
	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 0)
	if strings.Contains(out.String(), "names differ") {
		t.Errorf("trimmed/case-insensitive names must not trigger the divergence warning:\n%s", out.String())
	}
}

func TestPrintSeriesCandidatesDescriptionDivergence(t *testing.T) {
	resp := SeriesCandidatesResponse{
		TotalClusters: 1,
		Items: []SeriesCandidateItem{{
			SuggestedCanonicalULID:   "01HEVENT000000000000000001",
			Name:                     "Family Storytime",
			Venue:                    SeriesCandidateVenue{Name: "Main Branch"},
			EventCount:               2,
			DistinctDescriptions:     []string{"Weekly storytime for toddlers", "Weekly storytime for babies"},
			DescribedMemberCount:     2,
			DistinctDescriptionCount: 2,
			ContentVaries:            true,
			Members: []SeriesCandidateMember{
				{ULID: "01HEVENT000000000000000001", Name: "Family Storytime", StartDate: "2026-11-10"},
				{ULID: "01HEVENT000000000000000002", Name: "Family Storytime", StartDate: "2026-11-17"},
			},
		}},
	}
	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 0)

	for _, want := range []string{
		"descriptions differ (2 distinct, 2/2 members described): decide, do not skip",
		"     - Weekly storytime for toddlers",
		"     - Weekly storytime for babies",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q\n---\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "undescribed:") {
		t.Errorf("fully described cluster must not print the undescribed note:\n%s", out.String())
	}
	if strings.Contains(out.String(), "names differ") {
		t.Errorf("identical names must not trigger the name warning:\n%s", out.String())
	}
}

func TestPrintSeriesCandidatesDescriptionsUniform(t *testing.T) {
	resp := SeriesCandidatesResponse{
		TotalClusters: 1,
		Items: []SeriesCandidateItem{{
			SuggestedCanonicalULID:   "01HEVENT000000000000000001",
			Name:                     "Family Storytime",
			Venue:                    SeriesCandidateVenue{Name: "Main Branch"},
			EventCount:               2,
			DistinctDescriptionCount: 1,
			ContentVaries:            false,
			Members: []SeriesCandidateMember{
				{ULID: "01HEVENT000000000000000001", Name: "Family Storytime", StartDate: "2026-11-10"},
				{ULID: "01HEVENT000000000000000002", Name: "Family Storytime", StartDate: "2026-11-17"},
			},
		}},
	}
	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 0)
	if strings.Contains(out.String(), "descriptions differ") {
		t.Errorf("uniform descriptions must not trigger the divergence warning:\n%s", out.String())
	}
}

func TestPrintSeriesCandidatesDescriptionsPartialCoverage(t *testing.T) {
	// Only some members described: one distinct description but the flag still
	// fires because consolidation keeps only the canonical event's text.
	resp := SeriesCandidatesResponse{
		TotalClusters: 1,
		Items: []SeriesCandidateItem{{
			SuggestedCanonicalULID:   "01HEVENT000000000000000001",
			Name:                     "Family Storytime",
			Venue:                    SeriesCandidateVenue{Name: "Main Branch"},
			EventCount:               3,
			DistinctDescriptions:     []string{"Weekly storytime for toddlers"},
			DescribedMemberCount:     2,
			DescriptionsTruncated:    true,
			DistinctDescriptionCount: 1,
			ContentVaries:            true,
			Members: []SeriesCandidateMember{
				{ULID: "01HEVENT000000000000000001", Name: "Family Storytime", StartDate: "2026-11-10"},
				{ULID: "01HEVENT000000000000000002", Name: "Family Storytime", StartDate: "2026-11-17"},
				{ULID: "01HEVENT000000000000000003", Name: "Family Storytime", StartDate: "2026-11-24"},
			},
		}},
	}
	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 0)

	for _, want := range []string{
		"descriptions differ (1 distinct, 2/3 members described): decide, do not skip",
		"undescribed: 1 of 3 members have no description; fetch their events before deciding",
		fmt.Sprintf("[descriptions shortened to %d chars for display; full text on the event]", seriesDescriptionDisplayLimit),
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q\n---\n%s", want, out.String())
		}
	}
}

func TestFormatSeriesDescription(t *testing.T) {
	got, truncated := formatSeriesDescription("  line one\nline two  ")
	if got != "line one line two" || truncated {
		t.Errorf("formatSeriesDescription must flatten whitespace without truncating, got %q truncated=%v", got, truncated)
	}
	long := strings.Repeat("a", seriesDescriptionDisplayLimit+5)
	got, truncated = formatSeriesDescription(long)
	if !truncated {
		t.Fatal("expected long description to be truncated")
	}
	runes := []rune(got)
	if len(runes) != seriesDescriptionDisplayLimit+1 {
		t.Fatalf("formatted length = %d runes, want %d", len(runes), seriesDescriptionDisplayLimit+1)
	}
	if runes[len(runes)-1] != '…' {
		t.Errorf("shortened description must end with an ellipsis, got %q", got)
	}
}

func TestSeriesCandidatesResponseJSONIncludesDescriptionFields(t *testing.T) {
	raw, err := json.Marshal(SeriesCandidateItem{
		DistinctDescriptions:     []string{"one", "two"},
		DescribedMemberCount:     6,
		DescriptionsTruncated:    true,
		DistinctDescriptionCount: 6,
		ContentVaries:            true,
	})
	if err != nil {
		t.Fatalf("marshal series candidate: %v", err)
	}
	for _, want := range []string{
		`"distinct_descriptions":["one","two"]`,
		`"described_member_count":6`,
		`"descriptions_truncated":true`,
		`"distinct_description_count":6`,
		`"content_varies":true`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("--json payload missing %s: %s", want, raw)
		}
	}
}

func TestPrintSeriesCandidatesLongDescriptionFooter(t *testing.T) {
	resp := SeriesCandidatesResponse{
		TotalClusters: 1,
		Items: []SeriesCandidateItem{{
			SuggestedCanonicalULID:   "01HEVENT000000000000000001",
			Name:                     "Family Storytime",
			Venue:                    SeriesCandidateVenue{Name: "Main Branch"},
			EventCount:               1,
			DistinctDescriptions:     []string{strings.Repeat("a", seriesDescriptionDisplayLimit+1)},
			DescribedMemberCount:     1,
			DistinctDescriptionCount: 1,
			ContentVaries:            true,
			Members: []SeriesCandidateMember{
				{ULID: "01HEVENT000000000000000001", Name: "Family Storytime", StartDate: "2026-11-10"},
			},
		}},
	}
	var out bytes.Buffer
	printSeriesCandidates(&out, resp, 0)

	for _, want := range []string{
		"…",
		fmt.Sprintf("[descriptions shortened to %d chars for display; full text on the event]", seriesDescriptionDisplayLimit),
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output missing %q\n---\n%s", want, out.String())
		}
	}
}

func TestPrintSeriesCandidatesEmpty(t *testing.T) {
	var out bytes.Buffer
	printSeriesCandidates(&out, SeriesCandidatesResponse{}, 0)

	got := out.String()
	if !strings.Contains(got, "No series candidates found") {
		t.Errorf("empty output should explain the result, got:\n%s", got)
	}
	if !strings.Contains(got, "published events") || !strings.Contains(got, "conservative") {
		t.Errorf("empty output should explain scope and conservatism, got:\n%s", got)
	}
}

func TestWeekdayName(t *testing.T) {
	cases := map[int]string{1: "Mon", 2: "Tue", 3: "Wed", 4: "Thu", 5: "Fri", 6: "Sat", 7: "Sun", 0: "?"}
	for isodow, want := range cases {
		if got := weekdayName(isodow); got != want {
			t.Errorf("weekdayName(%d) = %q, want %q", isodow, got, want)
		}
	}
}

func TestReviewSeriesGapDays(t *testing.T) {
	reviewTestMu.Lock()
	defer reviewTestMu.Unlock()

	originalServer, originalToken := reviewServerURL, reviewTokenFlag
	originalJSON := reviewJSON
	defer func() {
		reviewServerURL, reviewTokenFlag, reviewJSON = originalServer, originalToken, originalJSON
	}()
	flag := reviewSeriesCmd.Flags().Lookup("gap-days")
	require.NotNil(t, flag)
	require.Equal(t, "7", flag.DefValue)

	for _, tc := range []struct {
		name    string
		args    []string
		wantGap string
	}{
		{name: "default", wantGap: "7"},
		{name: "opt-in", args: []string{"--gap-days", "35"}, wantGap: "35"},
		{name: "nonmultiple", args: []string{"--gap-days", "8"}, wantGap: "8"},
		{name: "below minimum", args: []string{"--gap-days", "6"}},
		{name: "above maximum", args: []string{"--gap-days", "36"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			originalValue := flag.Value.String()
			originalChanged := flag.Changed
			require.NoError(t, flag.Value.Set(flag.DefValue))
			t.Cleanup(func() {
				require.NoError(t, flag.Value.Set(originalValue))
				flag.Changed = originalChanged
			})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("gap_days") != tc.wantGap || tc.wantGap == "" {
					t.Errorf("unexpected gap_days in request: %s", r.URL.RawQuery)
					http.Error(w, "unexpected request", http.StatusBadRequest)
					return
				}
				_, _ = fmt.Fprintf(w, `{"items":[{"gap_bridged":%t}],"total_clusters":1}`, tc.wantGap == "35")
			}))
			defer srv.Close()
			reviewServerURL, reviewTokenFlag = srv.URL, "test-jwt"
			root, out, _ := setupReviewCmd(t, append([]string{"review", "series", "--json"}, tc.args...))
			err := root.Execute()
			if tc.wantGap == "" {
				require.ErrorContains(t, err, "--gap-days must be between 7 and 35")
				return
			}
			require.NoError(t, err)
			require.Contains(t, out.String(), fmt.Sprintf(`"gap_bridged": %t`, tc.wantGap == "35"))
		})
	}
}

func TestPrintSeriesCandidatesGapBridged(t *testing.T) {
	for _, bridged := range []bool{false, true} {
		resp := SeriesCandidatesResponse{
			TotalClusters: 1,
			Items:         []SeriesCandidateItem{{GapBridged: bridged}},
		}
		var out bytes.Buffer
		printSeriesCandidates(&out, resp, 0)
		if strings.Contains(out.String(), "lower confidence") != bridged {
			t.Errorf("gap warning should only appear for bridged clusters: %s", out.String())
		}
	}
}
