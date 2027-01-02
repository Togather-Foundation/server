package events

// create_event_core.go — shared event-creation pipeline.
//
// createEventCore is a method on IngestService that encapsulates the core logic
// for normalising, validating, deduplicating and persisting a new event.  It is
// called by both:
//
//   - IngestWithIdempotency — the standard ingest path (SkipDedupAutoMerge=false,
//     TxRepo=nil, ExcludeFromNearDup=nil).
//   - AdminService.Consolidate — the admin create path (SkipDedupAutoMerge=true,
//     TxRepo=caller's tx, ExcludeFromNearDup=retire list).
//
// This file only contains the shared types and the createEventCore function.
// The post-commit near-dup cross-linking helper (used by IngestWithIdempotency)
// lives in ingest.go so it can stay close to its only caller there.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/ids"
)

// CreateEventCoreOptions controls behavioural differences between callers.
type CreateEventCoreOptions struct {
	// SkipDedupAutoMerge: when true, a Layer 1 dedup hash match does NOT return
	// the existing event.  Instead, the new event is still created and the match
	// is recorded as an "exact_duplicate" warning.  Used by Consolidate — the
	// admin has explicitly chosen to create this canonical event.
	SkipDedupAutoMerge bool

	// DeferSeriesCompanion leaves detection and cross-linking to the caller,
	// which needs to use the persisted event and its final provenance policy.
	DeferSeriesCompanion bool

	// ExcludeFromNearDup is a set of event ULIDs to filter out of near-dup
	// results.  Used by Consolidate to exclude the events being retired from
	// the near-dup warning list.
	ExcludeFromNearDup []string

	// TxRepo, when non-nil, is used for all DB operations instead of opening a
	// new transaction.  The caller owns commit/rollback.
	// When nil, createEventCore begins and commits its own transaction and
	// returns NearDuplicateCandidates for the caller to cross-link post-commit.
	TxRepo Repository

	// SourceID is a pre-resolved source UUID (same as WithSourceID ingest
	// option).  Ignored when input.Source.URL is present.
	SourceID string

	// IdempotencyKey, when non-empty, is updated with the new event's ID/ULID
	// inside the same transaction as the event creation.  Only meaningful when
	// TxRepo is nil (caller-owned transactions should update the key themselves).
	IdempotencyKey string
}

// CreateEventCoreResult extends IngestResult with additional data that callers
// may need after the function returns.
type CreateEventCoreResult struct {
	*IngestResult
	// NearDuplicateCandidates holds the raw candidates found during Layer 2
	// detection.  When TxRepo is nil, createEventCore performs the post-commit
	// cross-linking itself and this slice is always empty on return.
	// When TxRepo is non-nil, cross-linking is deferred; the caller must use
	// this slice to flag existing events after committing.
	NearDuplicateCandidates []NearDuplicateCandidate
	// DedupHash is the Layer 1 hash computed for the new event.
	DedupHash string
}

func (s *IngestService) validateCreateInput(input EventInput) (*ValidationResult, error) {
	return ValidateEventInputWithWarnings(NormalizeEventInput(input), s.nodeDomain, &input, s.validationConfig)
}

// createEventCore runs the shared event-creation pipeline.
//
// See CreateEventCoreOptions for the behavioural knobs available to callers.
//
// The function returns ErrPreviouslyRejected when the review queue contains a
// rejected entry that still applies to this submission.  Any other non-nil
// error means the event was not created.
func (s *IngestService) createEventCore(
	ctx context.Context,
	input EventInput,
	opts CreateEventCoreOptions,
) (*CreateEventCoreResult, error) {
	if s == nil || s.repo == nil {
		return nil, fmt.Errorf("createEventCore: repository not configured")
	}

	// ── 1. Normalize then validate ───────────────────────────────────────────
	validationResult, err := s.validateCreateInput(input)
	if err != nil {
		return nil, err
	}
	validated := validationResult.Input
	warnings := validationResult.Warnings

	s.logger.Debug().
		Str("event_name", validated.Name).
		Int("validation_warnings", len(warnings)).
		Msg("createEventCore: after validation")

	// ── 1.5. Geographic boundary check ──────────────────────────────────────
	boundaryErr := CheckGeographicBoundary(validated, s.geoBoundaryConfig)
	if boundaryErr != nil {
		switch {
		case s.geoBoundaryConfig.Mode == "review":
			warnings = append(warnings, boundaryWarning(boundaryErr, s.geoBoundaryConfig.Mode))
		case validated.PublicLocality == nil && s.resolveLocationOnBoundaryFailure(ctx, &validated):
			// The offline parse could not place the event, but the geocoder
			// could. Accept with the resolved address instead of rejecting.
			boundaryErr = nil
		default:
			return nil, boundaryErr
		}
	}
	// Resolve existing physical venues before either early dedup return. The
	// submitted location can omit its address while the persisted place is
	// outside the node boundary; occurrence venueIds can differ from the parent.
	resolvedBoundaryErr := s.checkResolvedVenueBoundary(ctx, validated)
	if resolvedBoundaryErr != nil {
		var outside *ErrOutsideGeographicBoundary
		if s.geoBoundaryConfig.Mode != "review" || !errors.As(resolvedBoundaryErr, &outside) {
			return nil, resolvedBoundaryErr
		}
		if boundaryErr == nil {
			warnings = append(warnings, boundaryWarning(resolvedBoundaryErr, s.geoBoundaryConfig.Mode))
		}
	}

	// ── 2. Quality warnings ──────────────────────────────────────────────────
	dateReview := reviewEventDates(validated, s.defaultTZ, time.Now(), s.validationConfig)
	warnings = appendQualityWarnings(warnings, validated, dateReview, nil, s.validationConfig, s.logger)

	s.logger.Debug().
		Str("event_name", validated.Name).
		Int("total_warnings", len(warnings)).
		Msg("createEventCore: after quality warnings")

	// Check if review is needed. Warning codes the source has suppressed (e.g.
	// cross_week_series_companion for legitimate recurring programmes) are
	// ignored for gating but still kept in the warnings slice and returned.
	suppressedWarnings := suppressedWarningSet(validated.SuppressReviewWarnings)
	needsReview := warningsRequireReview(warnings, suppressedWarnings)
	if boundaryErr != nil || resolvedBoundaryErr != nil {
		needsReview = true
	}

	// Honour scraper-set lifecycle hint
	if input.LifecycleState == "review" {
		needsReview = true
	}

	// nearDuplicateCandidates is populated during Layer 2 detection; actual
	// cross-linking is deferred until after the new event is persisted.
	var nearDuplicateCandidates []NearDuplicateCandidate
	var nearDuplicateOfID *string

	var attributions []LicenseAttribution

	// ── 3. Source resolution ─────────────────────────────────────────────────
	sourceID := opts.SourceID
	if validated.Source != nil && validated.Source.URL != "" {
		resolvedID, err := s.repo.GetOrCreateSource(ctx, SourceParamsForFeed(
			sourceName(validated.Source, validated.Name), validated.Source.URL, sourceLicense(validated), 5,
		))
		if err != nil {
			return nil, err
		}
		sourceID = resolvedID
		if err := applySourceLicensePolicy(ctx, s.repo, &validated, sourceID); err != nil {
			return nil, err
		}
		attributions = eventLicenseAttributions(validated)

		existing, err := s.repo.FindByFeedEventID(ctx, validated.Source.URL, validated.Source.EventID, validated.Synthetic)
		if err == nil && existing != nil {
			if opts.SkipDedupAutoMerge {
				// Warn instead of auto-merging
				warnings = append(warnings, ValidationWarning{
					Code:    "exact_duplicate",
					Message: fmt.Sprintf("feed event-ID match with existing event %s — review recommended", existing.ULID),
				})
				needsReview = needsReview || warningRequiresReview("exact_duplicate", suppressedWarnings)
			} else {
				existing, err = s.repo.GetByULID(ctx, existing.ULID)
				if err != nil {
					return nil, fmt.Errorf("load feed-owned event for schedule comparison: %w", err)
				}
				if existing.LifecycleState == "deleted" {
					// A retired feed identity still deduplicates. Do not
					// queue or mutate the tombstone on a repeat observation.
					return &CreateEventCoreResult{IngestResult: &IngestResult{
						Event: existing, IsDuplicate: true, Warnings: warnings,
					}}, nil
				}

				move, err := s.feedScheduleWarning(ctx, existing, validated)
				if err != nil {
					return nil, fmt.Errorf("compare feed-owned event schedule: %w", err)
				}
				if move != nil {
					needsReview, err := s.recordFeedScheduleReview(ctx, existing, input, validated, sourceID, *move)
					if err != nil {
						return nil, err
					}
					if err := s.recordSourceForExisting(ctx, existing, validated, sourceID); err != nil {
						s.logSourceAttributionError(existing, sourceID, err)
					}
					return &CreateEventCoreResult{IngestResult: &IngestResult{
						Event: existing, IsDuplicate: true, NeedsReview: needsReview,
						Warnings: append(warnings, *move),
					}}, nil
				}

				// Standard ingest: auto-merge.
				//
				// Exact identity belongs to this feed's upstream ID namespace,
				// so a rename in the feed renames the same event. Use the
				// standard trust rules for other fields, while preserving a
				// moved feed's recorded link until an explicit repair.
				existingTrust, err := s.repo.GetSourceTrustLevel(ctx, existing.ID)
				if err != nil {
					return nil, fmt.Errorf("get existing source trust for feed event-ID match: %w", err)
				}
				newTrust, err := s.repo.GetSourceTrustLevelBySourceID(ctx, sourceID)
				if err != nil {
					return nil, fmt.Errorf("get new source trust for feed event-ID match: %w", err)
				}
				mergeInput := validated
				if existing.PublicURL != "" && validated.URL != existing.PublicURL && newTrust > existingTrust {
					if registry, ok := s.repo.(interface {
						SourceHasMoved(context.Context, string) (bool, error)
					}); ok {
						moved, err := registry.SourceHasMoved(ctx, sourceID)
						if err != nil {
							return nil, fmt.Errorf("check feed link replacement policy: %w", err)
						}
						if moved {
							mergeInput.URL = ""
						}
					}
				}
				updates, changed := AutoMergeFields(existing, mergeInput, existingTrust, newTrust)

				// AutoMergeFields deliberately never merges Name (the dedup hash
				// was built from it). For a feed-owned event the feed is
				// authoritative for the name, so apply the rename and keep the
				// Layer-1 hash consistent with the stored name — but only when the
				// rest of the incoming identity proves the event did not move.
				if name := strings.TrimSpace(validated.Name); name != "" && name != existing.Name {
					updates.Name = &name
					changed = true

					incomingVenue := NormalizeVenueKey(validated)
					oldHashFromIncoming := BuildDedupHash(DedupCandidate{
						Synthetic: validated.Synthetic,
						Name:      existing.Name,
						VenueID:   incomingVenue,
						StartDate: validated.StartDate,
					})
					newHash := BuildDedupHash(DedupCandidate{
						Synthetic: validated.Synthetic,
						Name:      name,
						VenueID:   incomingVenue,
						StartDate: validated.StartDate,
					})
					// Only rewrite the hash when the incoming payload's non-name
					// identity still reproduces the stored hash, i.e. the feed
					// renamed the event in place. Ingest never updates the venue or
					// the occurrence dates on this path, so a hash built from an
					// incoming venue/date we do not store would drift away from the
					// event's actual identity.
					if existing.DedupHash != "" && oldHashFromIncoming == existing.DedupHash {
						if newHash != "" && newHash != existing.DedupHash {
							updates.DedupHash = &newHash
						}
					} else if existing.DedupHash != "" {
						s.logger.Info().
							Str("event_ulid", existing.ULID).
							Str("previous_name", existing.Name).
							Str("incoming_name", name).
							Msg("feed rename left dedup hash unchanged: incoming venue or start date differs from the stored event")
					}
				}

				updates.Attributions = additionalLicenseAttributions(existing, attributions)
				changed = changed || hasAttributionObligations(updates.Attributions)
				if existing.PublicLocality != nil && validated.Location != nil {
					review := withheldVenueReview{original: input, warnings: warnings, outsideBoundary: boundaryErr != nil || resolvedBoundaryErr != nil}
					published, placeULID, err := s.publishWithheldVenues(ctx, existing, validated, updates, sourceID, opts.IdempotencyKey, review)
					if err != nil {
						return nil, err
					}
					if published != nil {
						return &CreateEventCoreResult{IngestResult: &IngestResult{
							Event: published, PlaceULID: placeULID, IsDuplicate: true, IsMerged: true,
							NeedsReview: published.LifecycleState == "pending_review", Warnings: warnings,
						}}, nil
					}
				}
				if changed || len(updates.Attributions) > 0 {
					existing, err = s.repo.UpdateEvent(ctx, existing.ULID, updates)
					if err != nil {
						return nil, fmt.Errorf("feed event-ID auto-merge update: %w", err)
					}
					if validated.VirtualLocationDisclosure == VirtualLocationDisclosureRegistrationRequired {
						existing, err = s.repo.GetByULID(ctx, existing.ULID)
						if err != nil {
							return nil, fmt.Errorf("load updated registration-gated event: %w", err)
						}
					}
				}
				if err := s.recordSourceForExisting(ctx, existing, validated, sourceID); err != nil {
					s.logSourceAttributionError(existing, sourceID, err)
				}
				return &CreateEventCoreResult{
					IngestResult: &IngestResult{Event: existing, IsDuplicate: true, IsMerged: changed, Warnings: warnings},
				}, nil
			}
		} else if err != nil && err != ErrNotFound {
			return nil, err
		}
	}

	if attributions == nil {
		if err := applySourceLicensePolicy(ctx, s.repo, &validated, sourceID); err != nil {
			return nil, err
		}
		attributions = eventLicenseAttributions(validated)
	}

	// ── 4. Layer 1 dedup hash ────────────────────────────────────────────────
	dedupHash := BuildDedupHash(DedupCandidate{
		Synthetic: validated.Synthetic,
		Name:      validated.Name,
		VenueID:   NormalizeVenueKey(validated),
		StartDate: validated.StartDate,
	})
	isDuplicate := false
	if dedupHash != "" {
		existing, err := s.repo.FindByDedupHash(ctx, dedupHash, validated.Synthetic)
		if err == nil && existing != nil {
			if opts.SkipDedupAutoMerge {
				// Consolidation path: check if the match is one of the excluded ULIDs
				excluded := false
				for _, excl := range opts.ExcludeFromNearDup {
					if excl == existing.ULID {
						excluded = true
						break
					}
				}
				if !excluded {
					isDuplicate = true
					needsReview = needsReview || warningRequiresReview("exact_duplicate", suppressedWarnings)
					warnings = append(warnings, ValidationWarning{
						Code:    "exact_duplicate",
						Message: fmt.Sprintf("exact dedup-hash match with existing event %s — review recommended", existing.ULID),
					})
				}
				// Fall through — create the event anyway
			} else {
				// Standard ingest: auto-merge
				existingTrust, err := s.repo.GetSourceTrustLevel(ctx, existing.ID)
				if err != nil {
					return nil, fmt.Errorf("get existing source trust: %w", err)
				}
				newTrust := 5
				if sourceID != "" {
					newTrust, err = s.repo.GetSourceTrustLevelBySourceID(ctx, sourceID)
					if err != nil {
						return nil, fmt.Errorf("get new source trust: %w", err)
					}
				}
				updates, changed := AutoMergeFields(existing, validated, existingTrust, newTrust)
				updates.Attributions = additionalLicenseAttributions(existing, attributions)
				changed = changed || hasAttributionObligations(updates.Attributions)
				if changed || len(updates.Attributions) > 0 {
					existing, err = s.repo.UpdateEvent(ctx, existing.ULID, updates)
					if err != nil {
						return nil, fmt.Errorf("auto-merge update: %w", err)
					}
				}
				if validated.VirtualLocationDisclosure == VirtualLocationDisclosureRegistrationRequired {
					existing, err = s.repo.GetByULID(ctx, existing.ULID)
					if err != nil {
						return nil, fmt.Errorf("load deduplicated registration-gated event: %w", err)
					}
				}
				if sourceID != "" {
					if err := s.recordSourceForExisting(ctx, existing, validated, sourceID); err != nil {
						s.logSourceAttributionError(existing, sourceID, err)
					}
				}
				return &CreateEventCoreResult{
					IngestResult: &IngestResult{Event: existing, IsDuplicate: true, IsMerged: changed, Warnings: warnings},
					DedupHash:    dedupHash,
				}, nil
			}
		} else if err != nil && err != ErrNotFound {
			return nil, err
		}
	}

	// ── 5. Review queue re-check ─────────────────────────────────────────────
	// Skip for consolidation path (SkipDedupAutoMerge=true): the admin is
	// explicitly creating a canonical replacement; don't block on prior rejections
	// or update stale queue entries.
	if !opts.SkipDedupAutoMerge {
		var externalID *string
		if validated.Source != nil && validated.Source.EventID != "" {
			externalID = &validated.Source.EventID
		}
		var dedupHashPtr *string
		if dedupHash != "" {
			dedupHashPtr = &dedupHash
		}
		var sourceIDPtr *string
		if sourceID != "" {
			sourceIDPtr = &sourceID
		}

		existingReview, err := s.repo.FindReviewByDedup(ctx, sourceIDPtr, externalID, dedupHashPtr, validated.Synthetic)
		if err != nil && err != ErrNotFound {
			return nil, fmt.Errorf("check existing review: %w", err)
		}

		if existingReview != nil {
			switch existingReview.Status {
			case "rejected":
				if !isEventPast(existingReview.EventEndTime) {
					if stillHasSameIssues(existingReview.Warnings, warnings) {
						return nil, ErrPreviouslyRejected{
							Reason:     stringOrEmpty(existingReview.RejectionReason),
							ReviewedAt: timeOrZero(existingReview.ReviewedAt),
							ReviewedBy: stringOrEmpty(existingReview.ReviewedBy),
						}
					}
				}
			case "pending":
				event, err := s.repo.GetByULID(ctx, existingReview.EventULID)
				if err != nil {
					return nil, fmt.Errorf("get event for pending update: %w", err)
				}
				if additions := additionalLicenseAttributions(event, attributions); len(additions) > 0 {
					event, err = s.repo.UpdateEvent(ctx, existingReview.EventULID, UpdateEventParams{Attributions: additions})
					if err != nil {
						return nil, fmt.Errorf("preserve incoming licence for pending event: %w", err)
					}
				}
				if len(warnings) == 0 {
					_, err := s.repo.ApproveReview(ctx, existingReview.ID, "system", stringPtr("Auto-approved: resubmission with no warnings"))
					if err != nil {
						return nil, fmt.Errorf("approve review: %w", err)
					}
					updatedEvent, err := s.repo.UpdateEvent(ctx, existingReview.EventULID, UpdateEventParams{
						LifecycleState: stringPtr("published"),
					})
					if err != nil {
						return nil, fmt.Errorf("update event to published: %w", err)
					}
					return &CreateEventCoreResult{
						IngestResult: &IngestResult{Event: updatedEvent, NeedsReview: false, Warnings: nil},
					}, nil
				}
				originalJSON, err := toJSON(input)
				if err != nil {
					return nil, fmt.Errorf("marshal original for update: %w", err)
				}
				normalizedJSON, err := toJSON(validated)
				if err != nil {
					return nil, fmt.Errorf("marshal normalized for update: %w", err)
				}
				warningsJSON, err := toJSON(warnings)
				if err != nil {
					return nil, fmt.Errorf("marshal warnings for update: %w", err)
				}
				snapshot := reviewSnapshotSchedule(validated)
				_, err = s.repo.UpdateReviewQueueEntry(ctx, existingReview.ID, ReviewQueueUpdateParams{
					OriginalPayload:   &originalJSON,
					NormalizedPayload: &normalizedJSON,
					Warnings:          &warningsJSON,
					EventAllDay:       &snapshot.AllDay,
				})
				if err != nil {
					return nil, fmt.Errorf("update review queue entry: %w", err)
				}
				return &CreateEventCoreResult{
					IngestResult: &IngestResult{Event: event, NeedsReview: true, Warnings: warnings},
				}, nil
			}
		}
	}

	// ── 6. Generate ULID ─────────────────────────────────────────────────────
	ulidValue, err := ids.NewULID()
	if err != nil {
		return nil, fmt.Errorf("generate ulid: %w", err)
	}

	var placeULID, orgULID string
	lifecycleState := "published"
	if needsReview {
		lifecycleState = "pending_review"
	}

	eventDomain := validated.EventDomain
	if eventDomain == "" {
		eventDomain = "arts"
	}
	licenseStatus, canonicalLicenseURL := projectLicense(attributions)
	params := EventCreateParams{
		Synthetic:                 validated.Synthetic,
		ULID:                      ulidValue,
		Name:                      validated.Name,
		Description:               validated.Description,
		LifecycleState:            lifecycleState,
		EventDomain:               eventDomain,
		AttendanceMode:            validated.AttendanceMode,
		VirtualLocationDisclosure: validated.VirtualLocationDisclosure,
		PublicLocality:            validated.PublicLocality,
		OrganizerID:               nil,
		PrimaryVenueID:            nil,
		VirtualURL:                virtualURL(validated),
		ImageURL:                  validated.Image,
		PublicURL:                 validated.URL,
		Keywords:                  validated.Keywords,
		InLanguage:                validated.InLanguage,
		IsAccessibleForFree:       validated.IsAccessibleForFree,
		Attributions:              attributions,
		LicenseURL:                canonicalLicenseURL,
		LicenseStatus:             licenseStatus,
		Confidence:                floatPtr(reviewConfidence(validated, dateReview, len(warnings) > 0, s.validationConfig)),
		OriginNodeID:              nil,
	}

	// ── 7. Place resolution (Layer 1 + 2, optional Layer 3 fuzzy dedup) ──────
	if validated.Location != nil {
		// Check fuzzy targets before inserting a new place. A reject-mode
		// boundary failure must not commit an orphan place row.
		var similar []SimilarPlaceCandidate
		if locationID(validated.Location) == "" && strings.TrimSpace(validated.Location.Name) != "" && s.dedupConfig.PlaceReviewThreshold > 0 {
			exact, _, lookupErr := s.resolvePrimaryEventPlace(ctx, s.repo, nil, *validated.Location)
			if lookupErr != nil && !errors.Is(lookupErr, ErrNotFound) {
				return nil, lookupErr
			}
			if exact == nil {
				similar, err = s.findSimilarEventPlaces(ctx, s.repo, *validated.Location, "")
				if err != nil {
					s.logger.Warn().Err(err).Str("place_name", validated.Location.Name).Msg("Place similarity check failed, continuing")
					similar = nil
				} else if len(similar) > 0 && similar[0].Similarity >= s.dedupConfig.PlaceAutoMergeThreshold {
					best := similar[0]
					mergeTarget := &PlaceRecord{AddressLocality: derefString(best.AddressLocality), AddressRegion: derefString(best.AddressRegion)}
					if boundaryError := checkPlaceBoundary(mergeTarget, s.geoBoundaryConfig); boundaryError != nil {
						if s.geoBoundaryConfig.Mode != "review" {
							return nil, boundaryError
						}
						if boundaryErr == nil && resolvedBoundaryErr == nil {
							warnings = append(warnings, boundaryWarning(boundaryError, s.geoBoundaryConfig.Mode))
						}
						needsReview = true
					}
				}
			}
		}

		// The actual upsert may resolve a different stored place than the
		// read-only preflight. Keep it transactional until its address is checked.
		placeRepo := opts.TxRepo
		var placeTx TxCommitter
		if placeRepo == nil {
			placeRepo, placeTx, err = s.repo.BeginTx(ctx)
			if err != nil {
				return nil, fmt.Errorf("begin place transaction: %w", err)
			}
		}
		place, generatedPlaceULID, err := s.resolvePrimaryEventPlace(ctx, placeRepo, placeRepo, *validated.Location)
		if err != nil {
			if placeTx != nil {
				_ = placeTx.Rollback(ctx)
			}
			return nil, err
		}
		if place != nil {
			if err := checkPlaceBoundary(place, s.geoBoundaryConfig); err != nil {
				if s.geoBoundaryConfig.Mode != "review" {
					if placeTx != nil {
						_ = placeTx.Rollback(ctx)
					}
					return nil, err
				}
				if boundaryErr == nil && resolvedBoundaryErr == nil {
					warnings = append(warnings, boundaryWarning(err, s.geoBoundaryConfig.Mode))
				}
				needsReview = true
			}
		}
		if placeTx != nil {
			if err := placeTx.Commit(ctx); err != nil {
				_ = placeTx.Rollback(ctx)
				return nil, fmt.Errorf("commit place resolution: %w", err)
			}
		}
		if place != nil {
			params.PrimaryVenueID = &place.ID
			placeULID = place.ULID

			// Layer 3: Fuzzy place dedup (only when a NEW place was just created)
			if generatedPlaceULID != "" && place.ULID == generatedPlaceULID && s.dedupConfig.PlaceReviewThreshold > 0 {
				filtered := similar
				if len(filtered) > 0 {
					best := filtered[0]
					if best.Similarity >= s.dedupConfig.PlaceAutoMergeThreshold {
						mergeResult, mergeErr := mergePlacesTombstoned(ctx, s.repo, s.nodeDomain, place.ID, best.ID)
						if mergeErr != nil {
							s.logger.Warn().Err(mergeErr).
								Str("duplicate_place", place.ULID).
								Str("primary_place", best.ULID).
								Msg("Place auto-merge failed, continuing with new place")
						} else {
							if mergeResult.AlreadyMerged {
								s.logger.Info().
									Str("duplicate_place", place.ULID).
									Str("canonical_place", mergeResult.CanonicalID).
									Msg("Place already merged by concurrent operation, using canonical")
							} else {
								s.logger.Info().
									Str("duplicate_place", place.ULID).
									Str("primary_place", best.ULID).
									Float64("similarity", best.Similarity).
									Msg("Auto-merged duplicate place")
							}
							params.PrimaryVenueID = &mergeResult.CanonicalID
						}
					} else {
						matches := make([]map[string]any, 0, len(filtered))
						for _, c := range filtered {
							match := map[string]any{
								"ulid":       c.ULID,
								"name":       c.Name,
								"similarity": c.Similarity,
							}
							if c.AddressStreet != nil {
								match["address_street"] = *c.AddressStreet
							}
							if c.AddressLocality != nil {
								match["address_locality"] = *c.AddressLocality
							}
							if c.AddressRegion != nil {
								match["address_region"] = *c.AddressRegion
							}
							if c.PostalCode != nil {
								match["postal_code"] = *c.PostalCode
							}
							if c.URL != nil {
								match["url"] = *c.URL
							}
							if c.Telephone != nil {
								match["telephone"] = *c.Telephone
							}
							if c.Email != nil {
								match["email"] = *c.Email
							}
							matches = append(matches, match)
						}
						placeDetails := map[string]any{
							"matches":        matches,
							"new_place_ulid": place.ULID,
							"new_place_name": validated.Location.Name,
						}
						if validated.Location.StreetAddress != "" {
							placeDetails["new_place_street"] = validated.Location.StreetAddress
						}
						if validated.Location.AddressLocality != "" {
							placeDetails["new_place_locality"] = validated.Location.AddressLocality
						}
						if validated.Location.AddressRegion != "" {
							placeDetails["new_place_region"] = validated.Location.AddressRegion
						}
						if validated.Location.PostalCode != "" {
							placeDetails["new_place_postal_code"] = validated.Location.PostalCode
						}
						warnings = append(warnings, ValidationWarning{
							Field:   "location.name",
							Message: fmt.Sprintf("Possible duplicate place: found %d similar place(s) in the same area", len(filtered)),
							Code:    "place_possible_duplicate",
							Details: placeDetails,
						})
						needsReview = needsReview || warningRequiresReview("place_possible_duplicate", suppressedWarnings)
					}
				}
			}
		}
	}

	// ── 8. Dedup warning checks (near-dup + cross-week series) ─────────────────
	var dedupWarnings []ValidationWarning
	var seriesCompanion *CrossWeekCompanion
	var dedupStartTime time.Time
	dedupZone := locationOrUTC(s.defaultTZ)
	if params.PrimaryVenueID != nil && validated.StartDate != "" {
		dbRepo := s.repo
		if opts.TxRepo != nil {
			dbRepo = opts.TxRepo
		}
		if len(validated.Occurrences) > 0 {
			dedupZone = occurrenceZone("", validated.Occurrences[0].Timezone, s.defaultTZ)
		}
		var parseErr error
		if validated.AllDay {
			// The lookup uses civil date/time components. A UTC carrier preserves
			// literal all-day midnight regardless of differing host/DB tzdata.
			dedupStartTime, parseErr = parseAllDayCivilDate(validated.StartDate)
		} else {
			dedupStartTime, parseErr = parseEventStartDate(validated.StartDate, dedupZone)
			dedupStartTime = dedupStartTime.In(dedupZone)
		}
		if parseErr == nil {
			dedupWarnings, nearDuplicateCandidates, seriesCompanion, _ = s.runDedupWarningChecks(
				ctx, dbRepo, validated.Name, *params.PrimaryVenueID, dedupStartTime,
				ulidValue, opts.ExcludeFromNearDup, s.dedupConfig.NearDuplicateThreshold, validated.Synthetic, opts.DeferSeriesCompanion,
			)
			warnings = append(warnings, dedupWarnings...)
			if warningsRequireReview(dedupWarnings, suppressedWarnings) {
				needsReview = true
			}
			// Suppressing cross_week_series_companion also suppresses companion
			// cross-linking. Otherwise a suppressed week-2 event publishes while
			// week-1's already-published event gets a fresh pending review row,
			// re-flooding the queue with exactly the entries this policy exists
			// to prevent. Sources that do not suppress the code keep the
			// bidirectional cross-link.
			if !warningRequiresReview("cross_week_series_companion", suppressedWarnings) {
				seriesCompanion = nil
			}
		}
	}

	// ── 9. Organizer resolution (with optional Layer 3 fuzzy dedup) ──────────
	if validated.Organizer != nil && validated.Organizer.Name != "" {
		// Keep the existing organizer merge path until it can share this
		// transaction; its merge helper opens its own transaction.
		orgRepo := s.repo
		if opts.TxRepo != nil {
			orgRepo = opts.TxRepo
		}
		generatedOrgULID, err := ids.NewULID()
		if err != nil {
			return nil, fmt.Errorf("generate organizer ulid: %w", err)
		}
		addressLocality := ""
		addressRegion := ""
		addressCountry := ""
		if validated.Location != nil {
			addressLocality = validated.Location.AddressLocality
			addressRegion = validated.Location.AddressRegion
			addressCountry = validated.Location.AddressCountry
		}
		org, err := orgRepo.UpsertOrganization(ctx, OrganizationCreateParams{
			EntityCreateFields: EntityCreateFields{
				ULID:            generatedOrgULID,
				Name:            validated.Organizer.Name,
				AddressLocality: addressLocality,
				AddressRegion:   addressRegion,
				AddressCountry:  addressCountry,
			},
			URL: validated.Organizer.URL,
		})
		if err != nil {
			return nil, err
		}
		params.OrganizerID = &org.ID
		orgULID = org.ULID

		// Layer 3: Fuzzy org dedup (only when a NEW org was just created)
		if org.ULID == generatedOrgULID && s.dedupConfig.OrgReviewThreshold > 0 {
			orgCandidates, err := s.repo.FindSimilarOrganizations(ctx,
				validated.Organizer.Name,
				addressLocality,
				addressRegion,
				s.dedupConfig.OrgReviewThreshold,
			)
			if err != nil {
				s.logger.Warn().Err(err).
					Str("org_name", validated.Organizer.Name).
					Msg("Organization similarity check failed, continuing")
			} else {
				var filtered []SimilarOrgCandidate
				for _, c := range orgCandidates {
					if c.ID != org.ID {
						filtered = append(filtered, c)
					}
				}
				if len(filtered) > 0 {
					best := filtered[0]
					if best.Similarity >= s.dedupConfig.OrgAutoMergeThreshold {
						mergeResult, mergeErr := mergeOrganizationsTombstoned(ctx, s.repo, s.nodeDomain, org.ID, best.ID)
						if mergeErr != nil {
							s.logger.Warn().Err(mergeErr).
								Str("duplicate_org", org.ULID).
								Str("primary_org", best.ULID).
								Msg("Organization auto-merge failed, continuing with new org")
						} else {
							if mergeResult.AlreadyMerged {
								s.logger.Info().
									Str("duplicate_org", org.ULID).
									Str("canonical_org", mergeResult.CanonicalID).
									Msg("Organization already merged by concurrent operation, using canonical")
							} else {
								s.logger.Info().
									Str("duplicate_org", org.ULID).
									Str("primary_org", best.ULID).
									Float64("similarity", best.Similarity).
									Msg("Auto-merged duplicate organization")
							}
							params.OrganizerID = &mergeResult.CanonicalID
						}
					} else {
						matches := make([]map[string]any, 0, len(filtered))
						for _, c := range filtered {
							match := map[string]any{
								"ulid":       c.ULID,
								"name":       c.Name,
								"similarity": c.Similarity,
							}
							if c.AddressLocality != nil {
								match["address_locality"] = *c.AddressLocality
							}
							if c.AddressRegion != nil {
								match["address_region"] = *c.AddressRegion
							}
							if c.URL != nil {
								match["url"] = *c.URL
							}
							if c.Telephone != nil {
								match["telephone"] = *c.Telephone
							}
							if c.Email != nil {
								match["email"] = *c.Email
							}
							matches = append(matches, match)
						}
						orgDetails := map[string]any{
							"matches":      matches,
							"new_org_ulid": org.ULID,
							"new_org_name": validated.Organizer.Name,
						}
						if addressLocality != "" {
							orgDetails["new_org_locality"] = addressLocality
						}
						if addressRegion != "" {
							orgDetails["new_org_region"] = addressRegion
						}
						if validated.Organizer.URL != "" {
							orgDetails["new_org_url"] = validated.Organizer.URL
						}
						if validated.Organizer.Email != "" {
							orgDetails["new_org_email"] = validated.Organizer.Email
						}
						if validated.Organizer.Telephone != "" {
							orgDetails["new_org_telephone"] = validated.Organizer.Telephone
						}
						warnings = append(warnings, ValidationWarning{
							Field:   "organizer.name",
							Message: fmt.Sprintf("Possible duplicate organization: found %d similar org(s) in the same area", len(filtered)),
							Code:    "org_possible_duplicate",
							Details: orgDetails,
						})
						needsReview = needsReview || warningRequiresReview("org_possible_duplicate", suppressedWarnings)
					}
				}
			}
		}
	}

	// Store the dedup hash on the event params
	params.DedupHash = dedupHash

	// ── 10. Determine or use the caller's transaction ────────────────────────
	var dbRepo Repository
	var tx TxCommitter
	ownTx := opts.TxRepo == nil
	committed := false
	if ownTx {
		dbRepo, tx, err = s.repo.BeginTx(ctx)
		if err != nil {
			return nil, fmt.Errorf("begin transaction: %w", err)
		}
		defer func() {
			if !committed {
				_ = tx.Rollback(ctx)
			}
		}()
	} else {
		dbRepo = opts.TxRepo
	}

	// Re-evaluate lifecycle state: needsReview may have been updated since params were built
	if needsReview {
		params.LifecycleState = "pending_review"
	}

	// ── 10.5. Upsert event_series for recurring events ─────────────────────────
	if validated.Recurrence != nil {
		rec := validated.Recurrence
		seriesResult, err := dbRepo.UpsertEventSeries(ctx, UpsertEventSeriesParams{
			Synthetic:   validated.Synthetic,
			ExternalKey: rec.ExternalKey,
			Name:        rec.SeriesName,
			SeriesStart: rec.SeriesStart,
			SeriesEnd:   rec.SeriesEnd,
			RRule:       rec.RRule,
			ExDates:     rec.ExDates,
			RDates:      rec.RDates,
			TZID:        rec.TZID,
		})
		if err != nil {
			return nil, fmt.Errorf("upsert event series: %w", err)
		}
		params.SeriesID = &seriesResult.SeriesID
	}

	// ── 11. Create event ─────────────────────────────────────────────────────
	event, err := dbRepo.Create(ctx, params)
	if err != nil {
		return nil, err
	}

	// ── 12. Create occurrences ───────────────────────────────────────────────
	if err := s.createOccurrencesWithRepo(ctx, dbRepo, event, validated); err != nil {
		return nil, err
	}

	// ── 13. Record source ────────────────────────────────────────────────────
	if err := s.recordSourceWithRepo(ctx, dbRepo, event, validated, sourceID); err != nil {
		return nil, err
	}

	// Capture first near-duplicate candidate's UUID for cross-linking in the
	// new event's review entry
	if len(nearDuplicateCandidates) > 0 {
		existingEvent, fetchErr := s.repo.GetByULID(ctx, nearDuplicateCandidates[0].ULID)
		if fetchErr == nil {
			existingID := existingEvent.ID
			nearDuplicateOfID = &existingID
		}
	}

	// ── 14. Create review queue entry if needed ──────────────────────────────
	if needsReview {
		s.logger.Debug().
			Str("event_ulid", event.ULID).
			Int("warnings_count", len(warnings)).
			Msg("createEventCore: creating review queue entry")

		originalJSON, err := toJSON(input)
		if err != nil {
			return nil, fmt.Errorf("marshal original payload: %w", err)
		}
		normalizedJSON, err := toJSON(validated)
		if err != nil {
			return nil, fmt.Errorf("marshal normalized payload: %w", err)
		}
		warningsJSON, err := toJSON(warnings)
		if err != nil {
			return nil, fmt.Errorf("marshal warnings: %w", err)
		}

		var externalID *string
		if validated.Source != nil && validated.Source.EventID != "" {
			externalID = &validated.Source.EventID
		}
		var dedupHashPtr *string
		if dedupHash != "" {
			dedupHashPtr = &dedupHash
		}
		var sourceIDPtr *string
		if sourceID != "" {
			sourceIDPtr = &sourceID
		}

		snapshot := reviewSnapshotSchedule(validated)
		startTime, endTime, err := s.parseEventTimes(ctx, dbRepo, snapshot)
		if err != nil {
			return nil, fmt.Errorf("review queue dates: %w", err)
		}
		reviewEntry, err := dbRepo.UpsertReviewRow(ctx, ReviewQueueUpsertParams{
			EventULID:          event.ULID,
			OriginalPayload:    originalJSON,
			NormalizedPayload:  normalizedJSON,
			Warnings:           warningsJSON,
			SourceID:           sourceIDPtr,
			SourceExternalID:   externalID,
			DedupHash:          dedupHashPtr,
			EventStartTime:     startTime,
			EventEndTime:       endTime,
			EventAllDay:        snapshot.AllDay,
			DuplicateOfEventID: nearDuplicateOfID,
			WarningMode:        ReviewWarningReplace,
			Promotion:          ReviewPromotionNone,
		})
		if err != nil {
			return nil, fmt.Errorf("create review queue entry: %w", err)
		}

		s.logger.Debug().
			Str("event_ulid", event.ULID).
			Int("review_entry_id", reviewEntry.Entry.ID).
			Msg("createEventCore: created review queue entry")
	}

	// ── 15. Update idempotency key (inside own transaction, if provided) ───────
	if ownTx && strings.TrimSpace(opts.IdempotencyKey) != "" {
		if err := dbRepo.UpdateIdempotencyKeyEvent(ctx, opts.IdempotencyKey, event.ID, event.ULID); err != nil {
			return nil, err
		}
	}

	// ── 16. Commit own transaction (if we opened one) ─────────────────────────
	if ownTx {
		if err := tx.Commit(ctx); err != nil {
			return nil, fmt.Errorf("commit transaction: %w", err)
		}
		committed = true

		// Post-commit near-dup cross-linking (only when we own the transaction)
		s.crossLinkNearDuplicates(ctx, event, validated, dedupZone, nearDuplicateCandidates)

		// Post-commit series companion cross-linking: flag the companion (Week 1)
		// when the new event (Week 2) is ingested so both sides show the badge.
		s.crossLinkSeriesCompanions(ctx, event, dedupStartTime, seriesCompanion)

		// Clear candidates — we already handled them
		nearDuplicateCandidates = nil
	}

	// Audit trace: suppression is otherwise invisible once the event is
	// published. Log only when a listed code was actually present and ignored.
	if ignored := ignoredReviewWarningCodes(warnings, suppressedWarnings); len(ignored) > 0 {
		s.logger.Info().
			Str("event_name", event.Name).
			Str("event_ulid", event.ULID).
			Strs("suppressed_warning_codes", ignored).
			Msg("review warnings ignored for gating by source suppression policy")
	}

	return &CreateEventCoreResult{
		IngestResult: &IngestResult{
			Event:         event,
			IsDuplicate:   isDuplicate,
			NeedsReview:   needsReview,
			Warnings:      warnings,
			PlaceULID:     placeULID,
			OrganizerULID: orgULID,
		},
		NearDuplicateCandidates: nearDuplicateCandidates,
		DedupHash:               dedupHash,
	}, nil
}

// runDedupWarningChecks runs all dedup-related warning checks and returns
// the accumulated warnings plus near-duplicate candidates. It is called by
// both createEventCore (new event) and the promote path of Consolidate
// (existing canonical event).
//
// Parameters:
//   - ctx, txRepo: repo for DB queries (may be the caller's transaction)
//   - name: the normalized event name
//   - venueID: resolved primary venue ID (empty means no venue)
//   - startTime: first occurrence start time in its occurrence timezone
//   - ulid: this event's ULID (excluded from candidates)
//   - excludeULIDs: additional ULIDs to exclude (e.g., retired events in consolidation)
//   - nearDupThreshold: similarity threshold for near-duplicate detection
//
// Returns warnings (may be empty) and near-duplicate candidates (for cross-linking).
func (s *IngestService) runDedupWarningChecks(
	ctx context.Context,
	txRepo Repository,
	name string,
	venueID string,
	startTime time.Time,
	ulid string,
	excludeULIDs []string,
	nearDupThreshold float64,
	synthetic bool,
	deferSeriesCompanion bool,
) (warnings []ValidationWarning, candidates []NearDuplicateCandidate, seriesCompanion *CrossWeekCompanion, err error) {
	if venueID == "" || nearDupThreshold <= 0 {
		return nil, nil, nil, nil
	}

	excludeSet := make(map[string]struct{}, len(excludeULIDs)+1)
	excludeSet[ulid] = struct{}{}
	for _, u := range excludeULIDs {
		excludeSet[u] = struct{}{}
	}

	candidates, err = txRepo.FindNearDuplicates(ctx, venueID, startTime, name, nearDupThreshold, synthetic)
	if err != nil {
		s.logger.Warn().Err(err).
			Str("event_name", name).
			Msg("Near-duplicate check failed, continuing")
		return nil, nil, nil, nil
	}

	filtered := make([]NearDuplicateCandidate, 0, len(candidates))
	for _, c := range candidates {
		if _, excl := excludeSet[c.ULID]; excl {
			continue
		}
		notDup, err := txRepo.IsNotDuplicate(ctx, ulid, c.ULID)
		if err != nil {
			s.logger.Warn().Err(err).
				Str("event_ulid", ulid).
				Str("candidate_ulid", c.ULID).
				Msg("Not-duplicate check failed, keeping candidate")
			filtered = append(filtered, c)
		} else if !notDup {
			filtered = append(filtered, c)
		}
	}
	candidates = filtered

	if len(candidates) > 0 {
		matches := make([]map[string]any, 0, len(candidates))
		for _, c := range candidates {
			match := map[string]any{
				"ulid":       c.ULID,
				"name":       c.Name,
				"similarity": c.Similarity,
			}
			if c.StartDate != "" {
				match["startDate"] = c.StartDate
			}
			if c.EndDate != "" {
				match["endDate"] = c.EndDate
			}
			if c.VenueName != "" {
				match["location"] = map[string]any{"name": c.VenueName}
			}
			matches = append(matches, match)
		}
		warnings = append(warnings, ValidationWarning{
			Field:   "name",
			Message: fmt.Sprintf("Potential duplicate: found %d similar event(s) at the same venue on the same date", len(candidates)),
			Code:    "potential_duplicate",
			Details: map[string]any{"matches": matches},
		})
	}

	if deferSeriesCompanion {
		return warnings, candidates, nil, nil
	}
	companion, err := txRepo.FindSeriesCompanion(ctx, SeriesCompanionQuery{
		Synthetic:      synthetic,
		NormalizedName: name,
		VenueID:        venueID,
		StartTime:      startTime,
		ExcludeULID:    ulid,
	})
	if err != nil {
		s.logger.Warn().Err(err).
			Str("event_name", name).
			Msg("Cross-week series check failed, continuing")
		return warnings, candidates, nil, nil
	}
	if companion != nil {
		if _, retired := excludeSet[companion.ULID]; !retired {
			warnings = append(warnings, crossWeekSeriesWarningForCompanion(companion))
		} else {
			// Companion was excluded (e.g. being consolidated) — don't return it
			companion = nil
		}
	}

	return warnings, candidates, companion, nil
}

// upsertReviewRowWithRetry runs the best-effort cross-link write in a short
// transaction and retries a transient contention failure a couple of times.
// The upsert is idempotent (same event, same warning), so a retry cannot
// duplicate a row or a warning; it just keeps the flag from being dropped on a
// routine lock wait.
func (s *IngestService) upsertReviewRowWithRetry(ctx context.Context, params ReviewQueueUpsertParams) error {
	return s.withReviewWriteRetry(ctx, func(repo Repository) error {
		_, err := repo.UpsertReviewRow(ctx, params)
		return err
	})
}

func (s *IngestService) withReviewWriteRetry(ctx context.Context, write func(Repository) error) error {
	const attempts = 3

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * 25 * time.Millisecond):
			}
		}

		txRepo, tx, err := s.repo.BeginTx(ctx)
		if err != nil {
			lastErr = err
			if errors.Is(err, ErrRetryable) {
				continue
			}
			return err
		}
		if err := write(txRepo); err != nil {
			_ = tx.Rollback(ctx)
			lastErr = err
			if errors.Is(err, ErrRetryable) {
				continue
			}
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			lastErr = err
			if errors.Is(err, ErrRetryable) {
				continue
			}
			return err
		}
		return nil
	}
	return lastErr
}

// crossLinkSeriesCompanions adds a cross_week_series_companion warning to the
// companion event's review queue entry when the new event (Week 2) is ingested.
// The companion (Week 1) was already identified by FindSeriesCompanion during
// the ingest transaction — we reuse that result rather than issuing another query.
//
// This is non-critical: errors are logged and skipped.
func (s *IngestService) crossLinkSeriesCompanions(
	ctx context.Context,
	newEvent *Event,
	startTime time.Time,
	companion *CrossWeekCompanion,
) {
	if companion == nil || startTime.IsZero() {
		return
	}

	companionWarning := crossWeekSeriesWarningForQueryEvent(newEvent, companion, startTime)
	companionWarningJSON, err := toJSON([]ValidationWarning{companionWarning})
	if err != nil {
		s.logger.Warn().Err(err).Str("companion_ulid", companion.ULID).
			Msg("Series companion cross-link: failed to marshal warning, skipping")
		return
	}

	companionEvent, fetchErr := s.repo.GetByULID(ctx, companion.ULID)
	if fetchErr != nil {
		s.logger.Warn().Err(fetchErr).Str("companion_ulid", companion.ULID).
			Msg("Series companion cross-link: failed to fetch companion event, skipping")
		return
	}

	companionStart, companionEnd := parseEventTimesFromEvent(companionEvent)
	reconstructedPayload, payloadErr := reconstructPayloadFromEvent(companionEvent)
	if payloadErr != nil {
		s.logger.Warn().Err(payloadErr).Str("companion_ulid", companion.ULID).
			Msg("Series companion cross-link: failed to reconstruct payload, using empty")
		reconstructedPayload = []byte("{}")
	}

	// The companion may already have a review row (pending or decided). The
	// atomic upsert merges the cross-week warning into it without touching its
	// status or the companion's lifecycle; when no row exists it inserts one.
	// The events row lock inside UpsertReviewRow is the serialisation point, so
	// a concurrent writer cannot make this fail with 23505 after a flip.
	if upsertErr := s.upsertReviewRowWithRetry(ctx, ReviewQueueUpsertParams{
		EventULID:         companion.ULID,
		OriginalPayload:   reconstructedPayload,
		NormalizedPayload: reconstructedPayload,
		EventStartTime:    companionStart,
		EventEndTime:      companionEnd,
		EventAllDay:       eventAllDayFromEvent(companionEvent),
		Warnings:          companionWarningJSON,
		WarningMode:       ReviewWarningMerge,
		Promotion:         ReviewPromotionNone,
	}); upsertErr != nil {
		s.logger.Warn().Err(upsertErr).Str("companion_ulid", companion.ULID).
			Msg("Series companion cross-link: failed to upsert review queue entry, skipping")
	}
}

// crossLinkNearDuplicates flags existing near-duplicate events for review after
// the new event has been committed.  This must happen post-commit because the
// review queue entry for existing events cross-references the new event's UUID
// via duplicate_of_event_id (FK constraint).
// Non-critical: errors are logged and skipped.
func (s *IngestService) crossLinkNearDuplicates(
	ctx context.Context,
	newEvent *Event,
	validated EventInput,
	zone *time.Location,
	candidates []NearDuplicateCandidate,
) {
	if len(candidates) == 0 {
		return
	}
	for _, c := range candidates {
		existingEvent, fetchErr := s.repo.GetByULID(ctx, c.ULID)
		if fetchErr != nil {
			s.logger.Warn().Err(fetchErr).
				Str("candidate_ulid", c.ULID).
				Msg("Near-duplicate: failed to fetch existing event for review flagging, skipping")
			continue
		}

		existingStart, existingEnd := parseEventTimesFromEvent(existingEvent)
		newEventID := newEvent.ID

		reconstructedPayload, payloadErr := reconstructPayloadFromEvent(existingEvent)
		if payloadErr != nil {
			s.logger.Warn().Err(payloadErr).
				Str("candidate_ulid", c.ULID).
				Msg("Near-duplicate: failed to reconstruct payload for existing event, using empty")
			reconstructedPayload = []byte("{}")
		}
		existingWarnings, warnErr := nearDuplicateWarnings(existingEvent, newEvent.ULID, nearDupNewEventData{
			Name:      validated.Name,
			StartDate: localNearDuplicateDate(validated.StartDate, zone, validated.AllDay),
			EndDate:   localNearDuplicateDate(validated.EndDate, zone, validated.AllDay),
			VenueName: func() string {
				if validated.Location != nil {
					return validated.Location.Name
				}
				return ""
			}(),
		})
		if warnErr != nil {
			s.logger.Warn().Err(warnErr).
				Str("candidate_ulid", c.ULID).
				Msg("Near-duplicate: failed to generate warnings for existing event, using empty")
			existingWarnings = []byte("[]")
		}

		// One short transaction per candidate: the atomic create-or-merge locks
		// the candidate's events row (the serialisation point), merges the warning
		// into any existing row without touching its status, and only flips a
		// published candidate to pending_review when it actually inserts a new
		// row. No pre-check, so a concurrent writer cannot turn this into a
		// 23505 after the lifecycle flip. The helper retries transient
		// contention so the warning is not silently dropped.
		if upsertErr := s.upsertReviewRowWithRetry(ctx, ReviewQueueUpsertParams{
			EventULID:          c.ULID,
			OriginalPayload:    reconstructedPayload,
			NormalizedPayload:  reconstructedPayload,
			EventStartTime:     existingStart,
			EventEndTime:       existingEnd,
			EventAllDay:        eventAllDayFromEvent(existingEvent),
			Warnings:           existingWarnings,
			DuplicateOfEventID: &newEventID,
			WarningMode:        ReviewWarningMerge,
			Promotion:          ReviewPromotionInserted,
		}); upsertErr != nil {
			s.logger.Warn().Err(upsertErr).
				Str("candidate_ulid", c.ULID).
				Msg("Near-duplicate: failed to upsert review queue entry for existing event, skipping")
		}
	}
}

// localNearDuplicateDate preserves optional evidence and renders the input in
// the occurrence timezone. Date-only input carries its own civil date.
func localNearDuplicateDate(raw string, zone *time.Location, allDay bool) string {
	if raw == "" {
		return ""
	}
	if allDay {
		civil, err := parseAllDayCivilDate(raw)
		if err == nil {
			year, month, day := civil.Date()
			return time.Date(year, month, day, 0, 0, 0, 0, zone).Format(time.RFC3339)
		}
	}
	if parsed, err := parseEventStartDate(raw, zone); err == nil {
		return parsed.In(zone).Format(time.RFC3339)
	}
	return raw
}
