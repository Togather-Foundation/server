package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/validation"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
)

// SourceMoveOptions identifies the exact ownership transition to preview or apply.
// ObservedUpstreamIDs and Repairs contain operator-verified destination evidence.
type SourceMoveOptions struct {
	SourceID            string
	FromURL             string
	ToURL               string
	ObservedUpstreamIDs []string
	Repairs             []SourceMoveLinkRepair
	Apply               bool
}

type SourceMoveLinkRepair struct {
	EventULID           string `json:"eventUlid"`
	SourceEventID       string `json:"sourceEventId"`
	OldURL              string `json:"oldUrl"`
	NewURL              string `json:"newUrl"`
	OldHTTPStatus       int16  `json:"oldStatus"`
	ReplacementVerified bool   `json:"replacementVerified"`
}

type SourceMoveReport struct {
	SourceID               string                               `json:"sourceId"`
	FromURL                string                               `json:"fromUrl"`
	ToURL                  string                               `json:"toUrl"`
	CanonicalURL           string                               `json:"canonicalUrl"`
	DestinationOwner       string                               `json:"destinationOwner,omitempty"`
	Applied                bool                                 `json:"applied"`
	MoveAlreadyApplied     bool                                 `json:"moveAlreadyApplied"`
	ContinuitySamples      int                                  `json:"continuitySamples"`
	ContinuityMatches      int64                                `json:"continuityMatches"`
	IdentityConflicts      []ListSourceMoveIdentityConflictsRow `json:"identityConflicts"`
	Blockers               []string                             `json:"blockers"`
	ProposedRepairs        []SourceMoveLinkResult               `json:"proposedRepairs"`
	UnresolvedLinkRepairs  []SourceMoveLinkResult               `json:"unresolvedLinkRepairs"`
	ActiveLinksUnassessed  []SourceMoveLinkResult               `json:"activeLinksUnassessed"`
	AppliedLinkRepairs     []SourceMoveLinkResult               `json:"appliedLinkRepairs"`
	PreviouslyAppliedLinks []SourceMoveLinkResult               `json:"previouslyAppliedLinks"`
}

type SourceMoveLinkResult struct {
	EventULID string `json:"eventUlid"`
	OldURL    string `json:"oldUrl,omitempty"`
	NewURL    string `json:"newUrl,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

var ErrSourceMoveBlocked = errors.New("source move blocked")

// MoveSource uses a read-only snapshot for previews. Apply rechecks ownership
// and attributions under the registry lock before changing canonical ownership
// and applying any explicitly authorized event link repairs.
func MoveSource(ctx context.Context, pool *pgxpool.Pool, input SourceMoveOptions) (*SourceMoveReport, error) {
	if err := normalizeSourceMove(&input); err != nil {
		return nil, err
	}
	txOptions := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	if input.Apply {
		txOptions = pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	}
	tx, err := pool.BeginTx(ctx, txOptions)
	if err != nil {
		return nil, fmt.Errorf("begin source move: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	q := New(tx)
	if input.Apply {
		if err := q.LockSourceRegistryExclusive(ctx); err != nil {
			return nil, fmt.Errorf("lock source registry: %w", err)
		}
		if len(input.Repairs) > 0 {
			ulids := make([]string, 0, len(input.Repairs))
			for _, repair := range input.Repairs {
				ulids = append(ulids, repair.EventULID)
			}
			if _, err := q.LockSourceMoveRepairEvents(ctx, ulids); err != nil {
				return nil, fmt.Errorf("lock event links: %w", err)
			}
		}
		if err := q.LockSourceMoveAttributions(ctx); err != nil {
			return nil, fmt.Errorf("lock source attributions: %w", err)
		}
	}

	report := &SourceMoveReport{
		SourceID: input.SourceID, FromURL: input.FromURL, ToURL: input.ToURL,
		ContinuitySamples: len(input.ObservedUpstreamIDs),
	}
	if err := inspectSourceMoveOwnership(ctx, q, input, report); err != nil {
		return nil, err
	}
	report.IdentityConflicts, err = q.ListSourceMoveIdentityConflicts(ctx, input.SourceID)
	if err != nil {
		return nil, fmt.Errorf("inspect historical event identity conflicts: %w", err)
	}
	if len(report.IdentityConflicts) > 0 && (!report.MoveAlreadyApplied || len(input.Repairs) > 0) {
		report.Blockers = append(report.Blockers, "resolve the listed event identity conflicts before writing")
	}
	if len(input.ObservedUpstreamIDs) > 0 {
		report.ContinuityMatches, err = q.CountSourceMoveContinuityMatches(ctx, CountSourceMoveContinuityMatchesParams{
			SourceID: input.SourceID, UpstreamIds: input.ObservedUpstreamIDs,
		})
		if err != nil {
			return nil, fmt.Errorf("inspect upstream ID continuity: %w", err)
		}
	}

	repairs, err := inspectSourceMoveRepairs(ctx, q, input, report)
	if err != nil {
		return nil, err
	}
	if !input.Apply || len(report.Blockers) > 0 {
		if len(report.Blockers) > 0 {
			return report, ErrSourceMoveBlocked
		}
		return report, nil
	}
	if !report.MoveAlreadyApplied {
		if err := applySourceMove(ctx, q, input, report); err != nil {
			return report, err
		}
	}
	for _, repair := range repairs {
		changed, err := q.ApplySourceMoveLinkRepair(ctx, repair)
		if err != nil {
			return report, fmt.Errorf("apply event link repair: %w", err)
		}
		if changed != 1 {
			return report, fmt.Errorf("event link or active dates changed; run preview again")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return report, fmt.Errorf("commit source move: %w", err)
	}
	report.Applied = !report.MoveAlreadyApplied || len(repairs) > 0
	report.CanonicalURL = input.ToURL
	report.DestinationOwner = input.SourceID
	report.AppliedLinkRepairs = report.ProposedRepairs
	report.ProposedRepairs = nil
	return report, nil
}

func inspectSourceMoveOwnership(ctx context.Context, q *Queries, input SourceMoveOptions, report *SourceMoveReport) error {
	keys := GetSourceMoveURLsParams{SourceID: input.SourceID, FromUrl: input.FromURL, ToUrl: input.ToURL}
	mappings, err := q.GetSourceMoveURLs(ctx, keys)
	if err != nil {
		return fmt.Errorf("inspect source feed ownership: %w", err)
	}
	var originOwner, canonicalURL string
	for _, mapping := range mappings {
		if mapping.SourceID == input.SourceID && mapping.IsCanonical {
			canonicalURL = mapping.FeedUrl
			report.CanonicalURL = publicLinkForSourceMoveReport(canonicalURL)
		}
		switch mapping.FeedUrl {
		case input.FromURL:
			originOwner = mapping.SourceID
		case input.ToURL:
			report.DestinationOwner = mapping.SourceID
		}
	}

	if originOwner != input.SourceID {
		report.Blockers = append(report.Blockers, "origin URL is not owned by the requested source")
	}
	if owner := report.DestinationOwner; owner != "" && owner != input.SourceID {
		report.Blockers = append(report.Blockers, "destination URL is already owned by another source")
	}
	if report.DestinationOwner == "" {
		history, err := q.HasSourceMoveDestinationHistory(ctx, input.ToURL)
		if err != nil {
			return fmt.Errorf("inspect unclaimed destination history: %w", err)
		}
		if history {
			report.Blockers = append(report.Blockers, "unclaimed destination has historical attribution or registry rows")
		}
	}

	if canonicalURL == input.ToURL && originOwner == input.SourceID {
		report.MoveAlreadyApplied, err = q.HasAppliedSourceMove(ctx, HasAppliedSourceMoveParams(keys))
		if err != nil {
			return fmt.Errorf("inspect prior source move: %w", err)
		}
	}
	if canonicalURL != input.FromURL && !report.MoveAlreadyApplied {
		report.Blockers = append(report.Blockers, "the canonical URL differs from the requested origin")
	}
	return nil
}

func inspectSourceMoveRepairs(ctx context.Context, q *Queries, input SourceMoveOptions, report *SourceMoveReport) ([]ApplySourceMoveLinkRepairParams, error) {
	assessed := make(map[string]struct{}, len(input.Repairs))
	repairs := make([]ApplySourceMoveLinkRepairParams, 0, len(input.Repairs))
	for _, repair := range input.Repairs {
		assessed[repair.EventULID] = struct{}{}
		link := SourceMoveLinkResult{EventULID: repair.EventULID, OldURL: repair.OldURL, NewURL: repair.NewURL}
		row, err := q.InspectSourceMoveLink(ctx, InspectSourceMoveLinkParams{
			SourceID: input.SourceID, SourceEventID: repair.SourceEventID, EventUlid: repair.EventULID,
			OldUrl: repair.OldURL, NewUrl: repair.NewURL,
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			link.Reason = "event not found"
		case err != nil:
			return nil, fmt.Errorf("inspect link repair for event %s: %w", repair.EventULID, err)
		case !row.Attributed:
			link.Reason = "event does not match the supplied source and upstream event ID"
		case row.NewLinkMatches && row.AlreadyRepaired:
			report.PreviouslyAppliedLinks = append(report.PreviouslyAppliedLinks, link)
			continue
		case !row.Active:
			link.Reason = "event has ended or is inactive"
		case !row.OldLinkMatches:
			link.Reason = "the current event link differs from the expected old link"
		default:
			report.ProposedRepairs = append(report.ProposedRepairs, link)
			repairs = append(repairs, ApplySourceMoveLinkRepairParams{
				SourceID: input.SourceID, EventID: row.ID, OldUrl: repair.OldURL, NewUrl: repair.NewURL,
				OldHttpStatus: repair.OldHTTPStatus,
			})
			continue
		}
		report.UnresolvedLinkRepairs = append(report.UnresolvedLinkRepairs, link)
	}
	if len(report.UnresolvedLinkRepairs) > 0 {
		report.Blockers = append(report.Blockers, "resolve the requested link repairs or omit them before applying")
	}
	links, err := q.ListSourceMoveActiveLinks(ctx, input.SourceID)
	if err != nil {
		return nil, fmt.Errorf("list active event links: %w", err)
	}
	for _, link := range links {
		if _, ok := assessed[link.Ulid]; !ok {
			report.ActiveLinksUnassessed = append(report.ActiveLinksUnassessed, SourceMoveLinkResult{
				EventULID: link.Ulid, OldURL: publicLinkForSourceMoveReport(link.PublicUrl.String),
			})
		}
	}
	return repairs, nil
}

func applySourceMove(ctx context.Context, q *Queries, input SourceMoveOptions, report *SourceMoveReport) error {
	count, err := q.DemoteSourceMoveOrigin(ctx, DemoteSourceMoveOriginParams{
		SourceID: input.SourceID, FromUrl: input.FromURL,
	})
	if err != nil {
		return fmt.Errorf("retain origin as source alias: %w", err)
	}
	if count != 1 {
		return fmt.Errorf("source origin mapping changed; run preview again")
	}

	// The projection trigger promotes the destination mapping, retaining the
	// alias and using the same registration path as regular source creation.
	count, err = q.UpdateSourceMoveProjection(ctx, UpdateSourceMoveProjectionParams{
		SourceID: input.SourceID, FromUrl: input.FromURL, ToUrl: input.ToURL,
	})
	if err != nil {
		return fmt.Errorf("promote canonical source destination: %w", err)
	}
	if count != 1 {
		return fmt.Errorf("source projection changed; run preview again")
	}
	if err := q.RecordSourceMove(ctx, RecordSourceMoveParams{
		SourceID: input.SourceID, FromUrl: input.FromURL, ToUrl: input.ToURL,
		ContinuitySamples: int32(report.ContinuitySamples), ContinuityMatches: int32(report.ContinuityMatches),
	}); err != nil {
		return fmt.Errorf("record source move: %w", err)
	}
	return nil
}

func normalizeSourceMove(input *SourceMoveOptions) error {
	var id pgtype.UUID
	if err := id.Scan(input.SourceID); err != nil || !id.Valid {
		return errors.New("source move requires a valid source UUID")
	}
	input.SourceID = id.String()

	for _, value := range []*string{&input.FromURL, &input.ToURL} {
		raw := strings.TrimSpace(*value)
		if !validSourceMoveURL(raw) {
			return errors.New("source move requires valid HTTP(S) feed URLs without URL credentials")
		}
		*value = events.NormalizeFeedURL(raw)
	}
	if input.FromURL == input.ToURL {
		return errors.New("origin and destination have the same normalized feed identity")
	}
	if len(input.ObservedUpstreamIDs) > 0 {
		unique := make(map[string]struct{}, len(input.ObservedUpstreamIDs))
		for _, upstreamID := range input.ObservedUpstreamIDs {
			if upstreamID == "" {
				return errors.New("upstream evidence IDs must not be empty")
			}
			unique[upstreamID] = struct{}{}
		}
		input.ObservedUpstreamIDs = make([]string, 0, len(unique))
		for upstreamID := range unique {
			input.ObservedUpstreamIDs = append(input.ObservedUpstreamIDs, upstreamID)
		}
	}

	seen := make(map[string]struct{}, len(input.Repairs))
	input.Repairs = append([]SourceMoveLinkRepair(nil), input.Repairs...)
	for index := range input.Repairs {
		repair := &input.Repairs[index]
		id, err := ulid.ParseStrict(repair.EventULID)
		if err != nil || strings.TrimSpace(repair.SourceEventID) == "" {
			return fmt.Errorf("link repair %d requires a valid event ULID and upstream event ID", index+1)
		}
		repair.EventULID = id.String()
		if _, exists := seen[repair.EventULID]; exists {
			return fmt.Errorf("link repair %d repeats event %s", index+1, repair.EventULID)
		}
		seen[repair.EventULID] = struct{}{}
		if !repair.ReplacementVerified || (repair.OldHTTPStatus != 404 && repair.OldHTTPStatus != 410) {
			return fmt.Errorf("link repair %d requires a verified replacement and HTTP 404 or 410 evidence", index+1)
		}
		if !validSourceMoveURL(repair.OldURL) || !validSourceMoveURL(repair.NewURL) ||
			strings.ContainsAny(repair.OldURL, "?#") || strings.ContainsAny(repair.NewURL, "?#") ||
			repair.OldURL == repair.NewURL {
			return fmt.Errorf("link repair %d requires distinct HTTP(S) URLs without credentials, queries, or fragments", index+1)
		}
	}
	return nil
}

func validSourceMoveURL(value string) bool {
	if value == "" || validation.ValidateURL(value, "url", false) != nil {
		return false
	}
	u, err := url.Parse(value)
	return err == nil && u.Hostname() != "" && u.User == nil
}

func publicLinkForSourceMoveReport(value string) string {
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	u.User = nil
	u.RawQuery, u.Fragment, u.RawFragment = "", "", ""
	u.ForceQuery = false
	return u.String()
}
