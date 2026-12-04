package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/spf13/cobra"
)

func newReviewSourcesCommand() *cobra.Command {
	var days, limit, offset int32
	var includeEmpty bool
	cmd := &cobra.Command{
		Use:   "sources",
		Short: "List provenance sources and their published events for scoped review",
		Long: `List provenance source UUIDs, names, published-event counts, latest event
dates, and feed URLs in name and UUID order. Pass a UUID to review series --source.
The window follows the default review series lookback and the requested look-ahead.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			jwt, err := getReviewJWT()
			if err != nil {
				return err
			}

			params := url.Values{
				"days":          {strconv.FormatInt(int64(days), 10)},
				"include_empty": {strconv.FormatBool(includeEmpty)},
				"limit":         {strconv.FormatInt(int64(limit), 10)},
				"offset":        {strconv.FormatInt(int64(offset), 10)},
			}
			requestURL := resolveReviewServerURL() + "/api/v1/admin/events/provenance-sources?" + params.Encode()
			body, err := getWithProblemDetail(newHTTPClient(), requestURL, jwt)
			if err != nil {
				return fmt.Errorf("fetch review sources: %w", err)
			}

			var sources []events.ReviewSource
			if err := json.Unmarshal(body, &sources); err != nil {
				return fmt.Errorf("parse review sources response: %w", err)
			}

			out := cmd.OutOrStdout()
			if reviewJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(sources)
			}
			for _, source := range sources {
				if _, err := fmt.Fprintf(out, "%s\t%q\t%d\t%s\t%s\n", source.ID, source.Name,
					source.PublishedEventCount, source.LatestEventDate, source.FeedURL); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().Int32Var(&days, "days", events.DefaultSeriesCandidateDays, "Look ahead this many days (1–365)")
	cmd.Flags().Int32Var(&limit, "limit", events.DefaultReviewSourceLimit, "Maximum sources per page (1–200)")
	cmd.Flags().Int32Var(&offset, "offset", 0, "Skip this many sources after sorting")
	cmd.Flags().BoolVar(&includeEmpty, "include-empty", false, "Include sources with no published events in the window")
	return cmd
}
