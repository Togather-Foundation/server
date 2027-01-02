package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Togather-Foundation/server/internal/storage/postgres"
	"github.com/spf13/cobra"
)

func init() {
	var options postgres.SourceMoveOptions
	var repairPath string
	cmd := &cobra.Command{
		Use:   "move",
		Short: "Preview or apply an identity-preserving feed URL move",
		Long: `Preview an identity-preserving feed URL move and print a JSON report.
Use --confirm only after verifying publisher and upstream ID continuity.
Apply retains the origin as an alias and changes the canonical feed URL.
Update the fetch configuration separately after apply. Supply --repairs to
repair explicitly verified broken links for individual active events.`,
		Example: "server source move --source-id UUID --from https://publisher.example/old --to https://publisher.example/new",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			input := options
			if repairPath != "" {
				repairs, err := readSourceMoveRepairs(repairPath)
				if err != nil {
					return err
				}
				input.Repairs = repairs
			}
			return runSourceMove(cmd, input)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&options.SourceID, "source-id", "", "Existing canonical provenance source UUID")
	flags.StringVar(&options.FromURL, "from", "", "Expected current canonical feed URL")
	flags.StringVar(&options.ToURL, "to", "", "New canonical feed URL")
	flags.StringArrayVar(&options.ObservedUpstreamIDs, "upstream-id", nil, "Upstream event ID observed at the destination (repeatable)")
	flags.StringVar(&repairPath, "repairs", "", "Path to a JSON array of operator-verified event link repairs")
	flags.BoolVar(&options.Apply, "confirm", false, "Apply after verifying publisher and upstream ID continuity")
	cmd.MarkFlagsRequiredTogether("source-id", "from", "to")
	_ = cmd.MarkFlagRequired("source-id")
	sourceCmd.AddCommand(cmd)
}

func runSourceMove(cmd *cobra.Command, input postgres.SourceMoveOptions) error {
	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Minute)
	defer cancel()

	pool, err := sourceAuditPool(ctx)
	if err != nil {
		return err
	}
	defer pool.Close()

	report, moveErr := postgres.MoveSource(ctx, pool, input)
	if report != nil {
		encoder := json.NewEncoder(cmd.OutOrStdout())
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			return errors.Join(moveErr, fmt.Errorf("write source move report: %w", err))
		}
	}
	return moveErr
}

func readSourceMoveRepairs(path string) ([]postgres.SourceMoveLinkRepair, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open source move link repairs: %w", err)
	}
	defer func() { _ = file.Close() }()

	return decodeSourceMoveRepairs(file)
}

func decodeSourceMoveRepairs(input io.Reader) ([]postgres.SourceMoveLinkRepair, error) {
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	var repairs []postgres.SourceMoveLinkRepair
	if err := decoder.Decode(&repairs); err != nil {
		return nil, fmt.Errorf("decode source move link repairs: %w", err)
	}
	if repairs == nil {
		return nil, errors.New("source move link repairs must be a JSON array")
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("source move link repairs must contain exactly one JSON array")
	}
	return repairs, nil
}
