package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/api/pagination"
	"github.com/Togather-Foundation/server/internal/config"
	"github.com/Togather-Foundation/server/internal/domain/events"
	"github.com/Togather-Foundation/server/internal/domain/ids"
	identityrank "github.com/Togather-Foundation/server/internal/identity/rank"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
)

var _ events.Repository = (*EventRepository)(nil)

type EventRepository struct {
	pool                *pgxpool.Pool
	tx                  pgx.Tx
	logger              zerolog.Logger
	searchTimeoutMillis int
	// reviewRowLockTimeout bounds UpsertReviewRow's wait for the events row
	// lock. Empty means the package default (3s); tests set it shorter.
	reviewRowLockTimeout string
}

func NewEventRepository(pool *pgxpool.Pool, logger zerolog.Logger) *EventRepository {
	return &EventRepository{pool: pool, logger: logger}
}

type eventRow struct {
	ID                         string
	ULID                       string
	Name                       string
	Description                *string
	LicenseURL                 *string
	LicenseStatus              *string
	Attributions               []events.LicenseAttribution
	DedupHash                  *string
	LifecycleState             string
	EventStatus                *string
	AttendanceMode             *string
	PublicLocality             *events.PublicLocality
	VirtualLocationDisclosure  string
	EventDomain                string
	OrganizerID                *string
	PrimaryVenueID             *string
	PrimaryVenueULID           *string
	VirtualURL                 *string
	ImageURL                   *string
	PublicURL                  *string
	Synthetic                  bool
	Confidence                 *float64
	QualityScore               *int32
	Keywords                   []string
	InLanguage                 []string
	IsAccessibleForFree        *bool
	CreatedAt                  pgtype.Timestamptz
	UpdatedAt                  pgtype.Timestamptz
	PublishedAt                pgtype.Timestamptz
	StartTime                  pgtype.Timestamptz
	EndTime                    pgtype.Timestamptz
	Timezone                   *string
	IsAllDay                   bool
	OccVenueID                 *string
	OccVenueULID               *string
	OccVirtualURL              *string
	OccVenueWithheld           bool
	OccVirtualLocationWithheld bool
	OccTicketURL               *string
	SeriesID                   *string
	SeriesRRule                *string
	SeriesTZID                 *string
	SeriesExDates              []pgtype.Timestamptz
	SeriesRDates               []pgtype.Timestamptz
	SeriesStartDate            pgtype.Date
	SeriesEndDate              pgtype.Date
}

func (r *EventRepository) List(ctx context.Context, filters events.Filters, paginationArgs events.Pagination) (events.ListResult, error) {
	queryer := r.queryer()
	if paginationArgs.IncludeTotal && r.tx == nil {
		tx, err := beginCollectionSnapshot(ctx, r.pool)
		if err != nil {
			return events.ListResult{}, fmt.Errorf("begin event collection snapshot: %w", err)
		}
		defer closeCollectionSnapshot(ctx, tx)
		queryer = tx
	}
	var total *int64

	var cursorTimestamp *time.Time
	var cursorULID *string
	if strings.TrimSpace(paginationArgs.After) != "" {
		cursor, err := pagination.DecodeEventCursor(paginationArgs.After)
		if err != nil {
			return events.ListResult{}, err
		}
		value := cursor.Timestamp.UTC()
		cursorTimestamp = &value
		ulid := strings.ToUpper(cursor.ULID)
		cursorULID = &ulid
	}

	limit := paginationArgs.Limit
	if limit <= 0 {
		limit = events.DefaultListLimit
	}
	limitPlusOne := limit + 1

	var keywordArray any
	if len(filters.Keywords) > 0 {
		keywordArray = filters.Keywords
	}

	// Public visibility allowlist. nil (admin list) disables the filter.
	var publicStates []string
	if filters.PublicOnly {
		publicStates = events.PublicStates[:]
	}

	args := []any{
		filters.StartDate,
		filters.EndDate,
		filters.VenueULID,
		filters.OrganizerULID,
		filters.LifecycleState,
		filters.Domain,
		keywordArray,
		publicStates,
	}
	venueJoin := `LEFT JOIN places p ON p.id = COALESCE(o.venue_id, e.primary_venue_id)`
	venuePredicate := `AND ($3 = '' OR (NOT o.venue_withheld AND p.ulid = $3))`
	if filters.Latitude != nil && filters.Longitude != nil && filters.RadiusKm != nil {
		venueJoin = ""
		// IS TRUE keeps the uncorrelated IN from being pulled up into a join.
		// PostgreSQL can hash nearby IDs once instead of rescanning matching
		// events and occurrences for every venue in a dense radius.
		venuePredicate = `AND NOT o.venue_withheld AND (COALESCE(o.venue_id, e.primary_venue_id) IN (
        SELECT p.id FROM places p
        WHERE ($3 = '' OR p.ulid = $3)
          AND ST_DWithin(p.geo_point::geography,
              ST_SetSRID(ST_MakePoint($9::float8, $10::float8), 4326)::geography,
              $11::float8)
    )) IS TRUE`
		args = append(args, *filters.Longitude, *filters.Latitude, *filters.RadiusKm*1000)
	}

	textQuery := strings.TrimSpace(filters.Query)
	textPredicate := ""
	if textQuery != "" {
		args = append(args, textQuery)
		// Match the expression in idx_events_search_vector so selective searches can use GIN.
		textPredicate = fmt.Sprintf(`AND to_tsvector('english', COALESCE(e.name, '') || ' ' || COALESCE(e.description, ''))
			@@ plainto_tsquery('english', $%d::text)`, len(args))

		timeoutMillis := (config.EventSearchConfig{TimeoutMillis: r.searchTimeoutMillis}).WithDefaults().TimeoutMillis
		tx, err := queryer.Begin(ctx)
		if err != nil {
			return events.ListResult{}, fmt.Errorf("begin event search: %w", err)
		}
		// Roll back the read-only work (or savepoint) to restore the timeout even
		// if the statement was canceled and the request context has expired.
		defer func() {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(timeoutMillis)*time.Millisecond)
			defer cancel()
			_ = tx.Rollback(cleanupCtx)
		}()
		_, err = tx.Exec(ctx, `SELECT set_config('statement_timeout',
			LEAST($1::int, COALESCE(NULLIF(setting::int, 0), $1::int))::text, true)
			FROM pg_settings WHERE name = 'statement_timeout'`, timeoutMillis)
		if err != nil {
			return events.ListResult{}, fmt.Errorf("set event search timeout: %w", err)
		}
		queryer = tx
	}

	// The page and total apply identical membership predicates. The total skips
	// display joins, occurrence ordering and cursor bounds.
	eventFrom := `
	  FROM events e
	  JOIN event_occurrences o ON o.event_id = e.id
	  ` + venueJoin + `
	  LEFT JOIN organizations org ON org.id = e.organizer_id
	`
	eventWhere := `
  WHERE e.deleted_at IS NULL
    AND ($1::timestamptz IS NULL OR o.start_time >= $1::timestamptz)
    AND ($2::timestamptz IS NULL OR o.start_time < $2::timestamptz)
    ` + venuePredicate + `
    AND ($4 = '' OR org.ulid = $4)
    AND ($5 = '' OR e.lifecycle_state = $5)
    AND ($6 = '' OR e.event_domain = $6)
    ` + textPredicate + `
    AND (coalesce(cardinality($7::text[]), 0) = 0 OR e.keywords && $7::text[])
    AND ($8::text[] IS NULL OR e.lifecycle_state = ANY($8::text[]))
	`
	if paginationArgs.IncludeTotal {
		var count int64
		if err := queryer.QueryRow(ctx, "SELECT count(DISTINCT e.id)"+eventFrom+eventWhere, args...).Scan(&count); err != nil {
			return events.ListResult{}, eventListQueryError(fmt.Errorf("count matching events: %w", err), textQuery != "")
		}
		total = &count
	}

	cursorTimeArg, cursorULIDArg, limitArg := len(args)+1, len(args)+2, len(args)+3
	args = append(args, cursorTimestamp, cursorULID, limitPlusOne)

	rows, err := queryer.Query(ctx, fmt.Sprintf(`
SELECT id, ulid, name, description, license_url, license_status, license_attributions, dedup_hash,
	   lifecycle_state, event_status, attendance_mode, event_domain,
	   organizer_id, primary_venue_id, primary_venue_ulid,
	   virtual_url, image_url, public_url, synthetic, confidence, quality_score,
	   keywords, in_language, is_accessible_for_free,
	   created_at, updated_at, published_at,
	   start_time, end_time, timezone, is_all_day, occ_venue_id, occ_venue_ulid, occ_virtual_url,
	   public_locality, venue_withheld, ticket_url, virtual_location_disclosure, virtual_location_withheld,
	   series_id, series_rrule, series_tzid, series_exdates, series_rdates,
	   series_start_date, series_end_date
  FROM (
    SELECT e.id, e.ulid, e.name, e.description, e.license_url, e.license_status, e.license_attributions, e.dedup_hash,
	       e.lifecycle_state, e.event_status, e.attendance_mode, e.event_domain,
	       e.organizer_id, e.primary_venue_id,
	       pv.ulid AS primary_venue_ulid,
	       e.virtual_url, e.image_url, e.public_url, e.synthetic, e.confidence, e.quality_score,
	       e.keywords, e.in_language, e.is_accessible_for_free,
	       e.created_at, e.updated_at, e.published_at,
	       o.start_time, o.end_time, o.timezone, o.is_all_day,
	       o.venue_id AS occ_venue_id, ov.ulid AS occ_venue_ulid, o.virtual_url AS occ_virtual_url,
	       e.public_locality, o.venue_withheld, o.ticket_url, e.virtual_location_disclosure, o.virtual_location_withheld,
	       e.series_id::text AS series_id,
	       es.rrule AS series_rrule, es.schedule_timezone AS series_tzid,
	       es.exdates AS series_exdates, es.rdates AS series_rdates,
	       es.series_start_date, es.series_end_date,
	       row_number() OVER (PARTITION BY e.id ORDER BY o.start_time ASC, e.ulid ASC) AS row_num
  `+eventFrom+`
  LEFT JOIN places pv ON pv.id = e.primary_venue_id
  LEFT JOIN places ov ON ov.id = o.venue_id
  LEFT JOIN event_series es ON es.id = e.series_id
  `+eventWhere+`
  ) filtered
 WHERE row_num = 1
   AND (
     $%[1]d::timestamptz IS NULL OR
     start_time > $%[1]d::timestamptz OR
     (start_time = $%[1]d::timestamptz AND ulid > $%[2]d)
   )
 ORDER BY start_time ASC, ulid ASC
 LIMIT $%[3]d
 `, cursorTimeArg, cursorULIDArg, limitArg), args...)
	if err != nil {
		return events.ListResult{}, eventListQueryError(err, textQuery != "")
	}
	defer rows.Close()

	items := make([]events.Event, 0, limitPlusOne)
	for rows.Next() {
		var row eventRow
		if err := rows.Scan(
			&row.ID,
			&row.ULID,
			&row.Name,
			&row.Description,
			&row.LicenseURL,
			&row.LicenseStatus,
			&row.Attributions,
			&row.DedupHash,
			&row.LifecycleState,
			&row.EventStatus,
			&row.AttendanceMode,
			&row.EventDomain,
			&row.OrganizerID,
			&row.PrimaryVenueID,
			&row.PrimaryVenueULID,
			&row.VirtualURL,
			&row.ImageURL,
			&row.PublicURL,
			&row.Synthetic,
			&row.Confidence,
			&row.QualityScore,
			&row.Keywords,
			&row.InLanguage,
			&row.IsAccessibleForFree,
			&row.CreatedAt,
			&row.UpdatedAt,
			&row.PublishedAt,
			&row.StartTime,
			&row.EndTime,
			&row.Timezone,
			&row.IsAllDay,
			&row.OccVenueID,
			&row.OccVenueULID,
			&row.OccVirtualURL,
			&row.PublicLocality,
			&row.OccVenueWithheld,
			&row.OccTicketURL,
			&row.VirtualLocationDisclosure,
			&row.OccVirtualLocationWithheld,
			&row.SeriesID,
			&row.SeriesRRule,
			&row.SeriesTZID,
			&row.SeriesExDates,
			&row.SeriesRDates,
			&row.SeriesStartDate,
			&row.SeriesEndDate,
		); err != nil {
			return events.ListResult{}, fmt.Errorf("scan events: %w", err)
		}
		event := events.Event{
			ID:                        row.ID,
			ULID:                      row.ULID,
			Name:                      row.Name,
			Description:               derefString(row.Description),
			LicenseURL:                derefString(row.LicenseURL),
			LicenseStatus:             derefString(row.LicenseStatus),
			Attributions:              row.Attributions,
			DedupHash:                 derefString(row.DedupHash),
			LifecycleState:            row.LifecycleState,
			EventStatus:               derefString(row.EventStatus),
			AttendanceMode:            derefString(row.AttendanceMode),
			VirtualLocationDisclosure: row.VirtualLocationDisclosure,
			EventDomain:               row.EventDomain,
			OrganizerID:               row.OrganizerID,
			PrimaryVenueID:            row.PrimaryVenueID,
			PrimaryVenueULID:          row.PrimaryVenueULID,
			VirtualURL:                derefString(row.VirtualURL),
			ImageURL:                  derefString(row.ImageURL),
			PublicURL:                 derefString(row.PublicURL),
			Synthetic:                 row.Synthetic,
			Confidence:                row.Confidence,
			QualityScore:              intPtr(row.QualityScore),
			Keywords:                  row.Keywords,
			InLanguage:                row.InLanguage,
			IsAccessibleForFree:       row.IsAccessibleForFree,
			CreatedAt:                 time.Time{},
			UpdatedAt:                 time.Time{},
		}
		if row.CreatedAt.Valid {
			event.CreatedAt = row.CreatedAt.Time
		}
		if row.UpdatedAt.Valid {
			event.UpdatedAt = row.UpdatedAt.Time
		}
		if row.PublishedAt.Valid {
			value := row.PublishedAt.Time
			event.PublishedAt = &value
		}
		if row.StartTime.Valid {
			occ := events.Occurrence{
				StartTime:               row.StartTime.Time,
				Timezone:                derefString(row.Timezone),
				IsAllDay:                row.IsAllDay,
				VenueID:                 row.OccVenueID,
				VenueULID:               row.OccVenueULID,
				VirtualURL:              row.OccVirtualURL,
				VenueWithheld:           row.OccVenueWithheld,
				VirtualLocationWithheld: row.OccVirtualLocationWithheld,
				TicketURL:               derefString(row.OccTicketURL),
			}
			if row.EndTime.Valid {
				value := row.EndTime.Time
				occ.EndTime = &value
			}
			event.Occurrences = []events.Occurrence{occ}
			if occ.VenueWithheld {
				event.VenueDisclosure = events.VenueDisclosureRegistrationRequired
				event.PublicLocality = row.PublicLocality
			}
		}
		if row.SeriesID != nil && row.SeriesRRule != nil {
			rr := &events.RecurrenceRule{
				RRule: *row.SeriesRRule,
				TZID:  derefString(row.SeriesTZID),
			}
			for _, ts := range row.SeriesExDates {
				if ts.Valid {
					rr.ExDates = append(rr.ExDates, ts.Time)
				}
			}
			for _, ts := range row.SeriesRDates {
				if ts.Valid {
					rr.RDates = append(rr.RDates, ts.Time)
				}
			}
			if row.SeriesStartDate.Valid {
				t := row.SeriesStartDate.Time
				rr.SeriesStart = &t
			}
			if row.SeriesEndDate.Valid {
				t := row.SeriesEndDate.Time
				rr.SeriesEnd = &t
			}
			event.Recurrence = rr
		}
		items = append(items, event)
	}
	if err := rows.Err(); err != nil {
		return events.ListResult{}, eventListQueryError(err, textQuery != "")
	}

	result := events.ListResult{Total: total}
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		if len(last.Occurrences) > 0 {
			result.NextCursor = pagination.EncodeEventCursor(last.Occurrences[0].StartTime, last.ULID)
		}
	}
	result.Events = items
	return result, nil
}

func eventListQueryError(err error, textSearch bool) error {
	var pgErr *pgconn.PgError
	if textSearch && errors.As(err, &pgErr) && pgErr.Code == "57014" {
		return fmt.Errorf("%w: %w", events.ErrSearchTimeout, err)
	}
	return fmt.Errorf("list events: %w", err)
}

func (r *EventRepository) GetByULID(ctx context.Context, ulid string) (*events.Event, error) {
	return r.getByULID(ctx, ulid, nil)
}

// GetPublicByULID returns the event only when it is publicly visible.
// The allowlist is returned as-is; a deleted event is returned only when
// events.first_published_at is set (it was public at some point), which is what
// makes the 410 tombstone safe to serve. Deleted events that never left
// draft/pending_review return ErrNotFound so their existence is not leaked.
func (r *EventRepository) GetPublicByULID(ctx context.Context, ulid string) (*events.Event, error) {
	return r.getByULID(ctx, ulid, events.PublicStates[:])
}

func (r *EventRepository) getByULID(ctx context.Context, ulid string, publicStates []string) (*events.Event, error) {
	queryer := r.queryer()

	rows, err := queryer.Query(ctx, `
SELECT e.id, e.ulid, e.name, e.description, e.license_url, e.license_status, e.license_attributions, e.dedup_hash,
	   e.lifecycle_state, e.event_status, e.attendance_mode, e.event_domain,
	   e.organizer_id, e.primary_venue_id, pv.ulid AS primary_venue_ulid, pv.name AS primary_venue_name,
	   e.virtual_url, e.image_url, e.public_url, e.synthetic, e.confidence, e.quality_score,
	   e.keywords, e.in_language, e.is_accessible_for_free,
	   e.federation_uri, e.created_at, e.updated_at, e.published_at,
	   o.id, o.start_time, o.end_time, o.timezone, o.is_all_day, o.local_date,
	   (o.end_time AT TIME ZONE o.timezone)::date AS local_end_date,
	   o.door_time, o.venue_id, ov.ulid AS occ_venue_ulid, o.virtual_url,
	   o.ticket_url, o.price_min, o.price_max, o.price_currency, o.availability,
	   e.public_locality, COALESCE(o.venue_withheld, false),
	   e.virtual_location_disclosure, COALESCE(o.virtual_location_withheld, false),
	   org.ulid AS organizer_ulid,
	   e.series_id::text AS series_id,
	   es.rrule, es.exdates, es.rdates, es.schedule_timezone,
	   es.series_start_date, es.series_end_date
	  FROM events e
	  LEFT JOIN event_occurrences o ON o.event_id = e.id
	  LEFT JOIN places pv ON pv.id = e.primary_venue_id
	  LEFT JOIN places ov ON ov.id = o.venue_id
	  LEFT JOIN organizations org ON org.id = e.organizer_id
	  LEFT JOIN event_series es ON es.id = e.series_id
	 WHERE e.ulid = $1
	   AND (
	     $2::text[] IS NULL
	     OR e.lifecycle_state = ANY($2::text[])
	     OR (
	       e.lifecycle_state = 'deleted'
	       AND e.first_published_at IS NOT NULL
	     )
	   )
   ORDER BY o.start_time ASC
`, ulid, publicStates)
	if err != nil {
		return nil, fmt.Errorf("get event: %w", err)
	}
	defer rows.Close()

	var event *events.Event
	for rows.Next() {
		var (
			eventID                   string
			eventULID                 string
			name                      string
			description               *string
			licenseURL                *string
			licenseStatus             *string
			attributions              []events.LicenseAttribution
			dedupHash                 *string
			lifecycleState            string
			eventStatus               *string
			attendanceMode            *string
			eventDomain               string
			organizerID               *string
			primaryVenueID            *string
			primaryVenueULID          *string
			primaryVenueName          *string
			virtualURL                *string
			imageURL                  *string
			publicURL                 *string
			synthetic                 bool
			confidence                *float64
			qualityScore              *int32
			keywords                  []string
			inLanguage                []string
			isAccessibleForFree       *bool
			federationURI             *string
			createdAt                 pgtype.Timestamptz
			updatedAt                 pgtype.Timestamptz
			publishedAt               pgtype.Timestamptz
			occurrenceID              *string
			startTime                 pgtype.Timestamptz
			endTime                   pgtype.Timestamptz
			timezone                  *string
			isAllDay                  pgtype.Bool
			localDate                 pgtype.Date
			localEndDate              pgtype.Date
			doorTime                  pgtype.Timestamptz
			venueID                   *string
			venueULID                 *string
			occurrenceURL             *string
			ticketURL                 *string
			priceMin                  *float64
			priceMax                  *float64
			priceCurrency             *string
			availability              *string
			publicLocality            *events.PublicLocality
			venueWithheld             bool
			virtualLocationDisclosure string
			virtualLocationWithheld   bool
			organizerULID             *string
			seriesID                  *string
			seriesRRule               *string
			seriesExDates             []pgtype.Timestamptz
			seriesRDates              []pgtype.Timestamptz
			seriesTZID                *string
			seriesStartDate           pgtype.Date
			seriesEndDate             pgtype.Date
		)
		if err := rows.Scan(
			&eventID,
			&eventULID,
			&name,
			&description,
			&licenseURL,
			&licenseStatus,
			&attributions,
			&dedupHash,
			&lifecycleState,
			&eventStatus,
			&attendanceMode,
			&eventDomain,
			&organizerID,
			&primaryVenueID,
			&primaryVenueULID,
			&primaryVenueName,
			&virtualURL,
			&imageURL,
			&publicURL,
			&synthetic,
			&confidence,
			&qualityScore,
			&keywords,
			&inLanguage,
			&isAccessibleForFree,
			&federationURI,
			&createdAt,
			&updatedAt,
			&publishedAt,
			&occurrenceID,
			&startTime,
			&endTime,
			&timezone,
			&isAllDay,
			&localDate,
			&localEndDate,
			&doorTime,
			&venueID,
			&venueULID,
			&occurrenceURL,
			&ticketURL,
			&priceMin,
			&priceMax,
			&priceCurrency,
			&availability,
			&publicLocality,
			&venueWithheld,
			&virtualLocationDisclosure,
			&virtualLocationWithheld,
			&organizerULID,
			&seriesID,
			&seriesRRule,
			&seriesExDates,
			&seriesRDates,
			&seriesTZID,
			&seriesStartDate,
			&seriesEndDate,
		); err != nil {
			return nil, fmt.Errorf("scan event: %w", err)
		}

		if event == nil {
			event = &events.Event{
				ID:                        eventID,
				ULID:                      eventULID,
				Name:                      name,
				Description:               derefString(description),
				LicenseURL:                derefString(licenseURL),
				LicenseStatus:             derefString(licenseStatus),
				Attributions:              attributions,
				DedupHash:                 derefString(dedupHash),
				LifecycleState:            lifecycleState,
				EventStatus:               derefString(eventStatus),
				AttendanceMode:            derefString(attendanceMode),
				VirtualLocationDisclosure: virtualLocationDisclosure,
				PublicLocality:            publicLocality,
				EventDomain:               eventDomain,
				OrganizerID:               organizerID,
				OrganizerULID:             organizerULID,
				PrimaryVenueID:            primaryVenueID,
				PrimaryVenueULID:          primaryVenueULID,
				PrimaryVenueName:          primaryVenueName,
				VirtualURL:                derefString(virtualURL),
				ImageURL:                  derefString(imageURL),
				PublicURL:                 derefString(publicURL),
				Synthetic:                 synthetic,
				Confidence:                confidence,
				QualityScore:              intPtr(qualityScore),
				Keywords:                  keywords,
				InLanguage:                inLanguage,
				IsAccessibleForFree:       isAccessibleForFree,
				FederationURI:             federationURI,
				SeriesID:                  seriesID,
				CreatedAt:                 time.Time{},
				UpdatedAt:                 time.Time{},
			}
			if createdAt.Valid {
				event.CreatedAt = createdAt.Time
			}
			if updatedAt.Valid {
				event.UpdatedAt = updatedAt.Time
			}
			if publishedAt.Valid {
				value := publishedAt.Time
				event.PublishedAt = &value
			}
			// Populate Recurrence only when the event belongs to a series with a canonical RRULE.
			if seriesID != nil && seriesRRule != nil {
				tzid := derefString(seriesTZID)
				rr := &events.RecurrenceRule{
					RRule: *seriesRRule,
					TZID:  tzid,
				}
				for _, ts := range seriesExDates {
					if ts.Valid {
						rr.ExDates = append(rr.ExDates, ts.Time)
					}
				}
				for _, ts := range seriesRDates {
					if ts.Valid {
						rr.RDates = append(rr.RDates, ts.Time)
					}
				}
				if seriesStartDate.Valid {
					t := seriesStartDate.Time
					rr.SeriesStart = &t
				}
				if seriesEndDate.Valid {
					t := seriesEndDate.Time
					rr.SeriesEnd = &t
				}
				event.Recurrence = rr
			}
		}

		if occurrenceID != nil {
			occ := events.Occurrence{
				ID:                      *occurrenceID,
				Timezone:                derefString(timezone),
				IsAllDay:                isAllDay.Bool,
				VenueID:                 venueID,
				VenueULID:               venueULID,
				VenueWithheld:           venueWithheld,
				VirtualLocationWithheld: virtualLocationWithheld,
				VirtualURL:              occurrenceURL,
				TicketURL:               derefString(ticketURL),
				PriceMin:                priceMin,
				PriceMax:                priceMax,
				PriceCurrency:           derefString(priceCurrency),
				Availability:            derefString(availability),
			}
			if startTime.Valid {
				occ.StartTime = startTime.Time
			}
			if endTime.Valid {
				value := endTime.Time
				occ.EndTime = &value
			}
			if localDate.Valid {
				occ.LocalDate = localDate.Time
			}
			if localEndDate.Valid {
				value := localEndDate.Time
				occ.LocalEndDate = &value
			}
			if doorTime.Valid {
				value := doorTime.Time
				occ.DoorTime = &value
			}
			event.Occurrences = append(event.Occurrences, occ)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate event: %w", err)
	}
	if event == nil {
		return nil, events.ErrNotFound
	}
	if event.PublicLocality != nil && (len(event.Occurrences) == 0 || event.Occurrences[0].VenueWithheld) {
		event.VenueDisclosure = events.VenueDisclosureRegistrationRequired
	}
	return event, nil
}

func (r *EventRepository) Create(ctx context.Context, params events.EventCreateParams) (*events.Event, error) {
	queryer := r.queryer()

	row := queryer.QueryRow(ctx, `
INSERT INTO events (
	ulid,
	name,
	description,
	lifecycle_state,
	event_domain,
	organizer_id,
	primary_venue_id,
	virtual_url,
	image_url,
	public_url,
	keywords,
	in_language,
	is_accessible_for_free,
	license_url,
	license_status,
	confidence,
	quality_score,
	dedup_hash,
	series_id,
	synthetic,
	license_attributions,
	attendance_mode,
	public_locality,
	virtual_location_disclosure
) VALUES (
	$1,
	$2,
	NULLIF($3, ''),
	$4,
	$5,
	$6,
	$7,
	NULLIF($8, ''),
	NULLIF($9, ''),
	NULLIF($10, ''),
	$11,
	$12,
	$13,
	$14,
	$15,
	$16,
	$17,
	NULLIF($18, ''),
	$19,
	$20,
	COALESCE($21::jsonb, '[]'::jsonb),
	COALESCE(NULLIF($22, ''), 'https://schema.org/OfflineEventAttendanceMode'),
	$23::jsonb,
	$24
)
RETURNING id, ulid, name, description, license_url, license_status, license_attributions, dedup_hash,
	  lifecycle_state, event_status, attendance_mode, event_domain,
	  organizer_id, primary_venue_id,
	  virtual_url, image_url, public_url, synthetic, confidence, quality_score,
	  keywords, in_language, is_accessible_for_free,
	  created_at, updated_at, public_locality, virtual_location_disclosure
`,
		params.ULID,
		params.Name,
		params.Description,
		params.LifecycleState,
		params.EventDomain,
		params.OrganizerID,
		params.PrimaryVenueID,
		params.VirtualURL,
		params.ImageURL,
		params.PublicURL,
		params.Keywords,
		params.InLanguage,
		params.IsAccessibleForFree,
		params.LicenseURL,
		params.LicenseStatus,
		params.Confidence,
		params.QualityScore,
		params.DedupHash,
		params.SeriesID,
		params.Synthetic,
		params.Attributions,
		params.AttendanceMode,
		params.PublicLocality,
		params.VirtualLocationDisclosure,
	)

	var data eventRow
	if err := row.Scan(
		&data.ID,
		&data.ULID,
		&data.Name,
		&data.Description,
		&data.LicenseURL,
		&data.LicenseStatus,
		&data.Attributions,
		&data.DedupHash,
		&data.LifecycleState,
		&data.EventStatus,
		&data.AttendanceMode,
		&data.EventDomain,
		&data.OrganizerID,
		&data.PrimaryVenueID,
		&data.VirtualURL,
		&data.ImageURL,
		&data.PublicURL,
		&data.Synthetic,
		&data.Confidence,
		&data.QualityScore,
		&data.Keywords,
		&data.InLanguage,
		&data.IsAccessibleForFree,
		&data.CreatedAt,
		&data.UpdatedAt,
		&data.PublicLocality,
		&data.VirtualLocationDisclosure,
	); err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("create event: %w", err)
	}

	event := &events.Event{
		ID:                        data.ID,
		ULID:                      data.ULID,
		Name:                      data.Name,
		Description:               derefString(data.Description),
		LicenseURL:                derefString(data.LicenseURL),
		LicenseStatus:             derefString(data.LicenseStatus),
		Attributions:              data.Attributions,
		DedupHash:                 derefString(data.DedupHash),
		LifecycleState:            data.LifecycleState,
		EventStatus:               derefString(data.EventStatus),
		AttendanceMode:            derefString(data.AttendanceMode),
		PublicLocality:            data.PublicLocality,
		VirtualLocationDisclosure: data.VirtualLocationDisclosure,
		EventDomain:               data.EventDomain,
		OrganizerID:               data.OrganizerID,
		PrimaryVenueID:            data.PrimaryVenueID,
		VirtualURL:                derefString(data.VirtualURL),
		ImageURL:                  derefString(data.ImageURL),
		PublicURL:                 derefString(data.PublicURL),
		Synthetic:                 data.Synthetic,
		Confidence:                data.Confidence,
		QualityScore:              intPtr(data.QualityScore),
		Keywords:                  data.Keywords,
		InLanguage:                data.InLanguage,
		IsAccessibleForFree:       data.IsAccessibleForFree,
	}
	if event.PublicLocality != nil {
		event.VenueDisclosure = events.VenueDisclosureRegistrationRequired
	}
	if data.CreatedAt.Valid {
		event.CreatedAt = data.CreatedAt.Time
	}
	if data.UpdatedAt.Valid {
		event.UpdatedAt = data.UpdatedAt.Time
	}
	return event, nil
}

func (r *EventRepository) CreateOccurrence(ctx context.Context, params events.OccurrenceCreateParams) error {
	queryer := r.queryer()

	_, err := queryer.Exec(ctx, `
INSERT INTO event_occurrences (
	event_id,
	start_time,
	end_time,
	timezone,
	is_all_day,
	door_time,
	venue_id,
	virtual_url,
	ticket_url,
	price_min,
	price_max,
	price_currency,
	availability,
	venue_withheld,
	virtual_location_withheld
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NULLIF($12, ''), NULLIF($13, ''), $14, $15)
`,
		params.EventID,
		params.StartTime,
		params.EndTime,
		params.Timezone,
		params.IsAllDay,
		params.DoorTime,
		params.VenueID,
		params.VirtualURL,
		params.TicketURL,
		params.PriceMin,
		params.PriceMax,
		params.PriceCurrency,
		params.Availability,
		params.VenueWithheld,
		params.VirtualLocationWithheld,
	)
	if err != nil {
		return mapDBContention(fmt.Errorf("create occurrence: %w", err))
	}
	return nil
}

// AnchorAllDayOccurrence returns the instants PostgreSQL computes for the civil
// dates carried by start/end in timezone. This is the single all-day anchoring
// authority: the generated local_date/local_start_time columns apply exactly
// this conversion, so they can never disagree with the stored instant even when
// the host Go binary and the database image ship different tzdata.
func (r *EventRepository) AnchorAllDayOccurrence(ctx context.Context, start time.Time, end *time.Time, timezone string) (time.Time, *time.Time, error) {
	timezone = strings.TrimSpace(timezone)
	if timezone == "" {
		timezone = "UTC"
	}

	startDate := pgtype.Date{Time: anchorDateUTC(start), Valid: true}
	var endDate pgtype.Date
	if end != nil {
		endDate = pgtype.Date{Time: anchorDateUTC(*end), Valid: true}
	}

	var startOut, endOut pgtype.Timestamptz
	err := r.queryer().QueryRow(ctx, `
SELECT ($1::date::timestamp AT TIME ZONE $2)::timestamptz,
       CASE WHEN $3::date IS NULL THEN NULL
            ELSE ($3::date::timestamp AT TIME ZONE $2)::timestamptz END
`, startDate, timezone, endDate).Scan(&startOut, &endOut)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("anchor all-day occurrence in %q: %w", timezone, err)
	}
	if !startOut.Valid {
		return time.Time{}, nil, fmt.Errorf("anchor all-day occurrence in %q: database returned no start", timezone)
	}

	var endPtr *time.Time
	if endOut.Valid {
		t := endOut.Time
		endPtr = &t
	}
	return startOut.Time, endPtr, nil
}

// anchorDateUTC keeps only the civil date of t, at midnight UTC, so it can be
// sent to PostgreSQL as a date without any timezone conversion.
func anchorDateUTC(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// CheckOccurrenceOverlap returns true if [startTime, endTime) overlaps any existing
// occurrence on the given event. When endTime is nil the new occurrence is treated as
// a point-in-time event; overlap is detected if that instant falls inside any
// existing occurrence whose end_time is non-null, or equals the start_time of any
// occurrence without an end_time.
func (r *EventRepository) CheckOccurrenceOverlap(ctx context.Context, eventID string, startTime time.Time, endTime *time.Time) (bool, error) {
	queryer := r.queryer()

	var overlaps bool
	var err error
	if endTime == nil {
		err = queryer.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1
    FROM event_occurrences
    WHERE event_id = $1
      AND (
          -- point-in-time: startTime falls within [occ.start, occ.end)
          (end_time IS NOT NULL AND $2 >= start_time AND $2 < end_time)
          -- or exactly matches the start of a point-in-time occurrence
       OR (end_time IS NULL AND start_time = $2)
      )
)`, eventID, startTime).Scan(&overlaps)
	} else {
		err = queryer.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1
    FROM event_occurrences
    WHERE event_id = $1
      AND (
          -- new [s,e) overlaps existing [occ.start, occ.end)
          (end_time IS NOT NULL AND $2 < end_time AND $3 > start_time)
          -- new range contains a point-in-time occurrence
       OR (end_time IS NULL AND start_time >= $2 AND start_time < $3)
      )
)`, eventID, startTime, *endTime).Scan(&overlaps)
	}
	if err != nil {
		return false, fmt.Errorf("check occurrence overlap: %w", err)
	}
	return overlaps, nil
}

// LockEventForUpdate acquires a row-level FOR NO KEY UPDATE lock on the given event
// (identified by UUID). Must be called inside a transaction. This serialises
// concurrent add-occurrence requests for the same target event so that the
// overlap check and occurrence insert are atomic from the database's perspective.
// The lock is compatible with foreign-key checks on a referenced event.
func (r *EventRepository) LockEventForUpdate(ctx context.Context, eventID string) error {
	queryer := r.queryer()
	var dummy string
	err := queryer.QueryRow(ctx, `SELECT id FROM events WHERE id = $1 FOR NO KEY UPDATE`, eventID).Scan(&dummy)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("lock event %s: %w", eventID, events.ErrNotFound)
		}
		return mapDBContention(fmt.Errorf("lock event %s for update: %w", eventID, err))
	}
	return nil
}

func (r *EventRepository) CreateSource(ctx context.Context, params events.EventSourceCreateParams) error {
	queryer := r.queryer()

	// event_sources is append-like provenance: every re-scrape of the same event
	// from the same feed hits UNIQUE (event_id, source_id, source_url). Do not
	// drop those re-runs: refresh retrieval metadata in place so re-scrapes stay
	// idempotent and provenance timestamps stay current. source_event_id and
	// confidence are deliberately left untouched.
	_, err := queryer.Exec(ctx, `
INSERT INTO event_sources (
	event_id,
	source_id,
	source_url,
	source_event_id,
	payload,
	payload_hash,
	confidence
) VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6, $7)
ON CONFLICT (event_id, source_id, source_url) DO UPDATE
SET retrieved_at = now(),
    payload = EXCLUDED.payload,
    payload_hash = EXCLUDED.payload_hash
`,
		params.EventID,
		params.SourceID,
		params.SourceURL,
		params.SourceEventID,
		params.Payload,
		params.PayloadHash,
		params.Confidence,
	)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return fmt.Errorf("%w: %w", events.ErrDuplicateSourceAttribution, err)
		}
		return fmt.Errorf("create event source: %w", err)
	}
	return nil
}

// FindByFeedEventID returns the event previously ingested from the feed at
// feedURL carrying the source's own id sourceEventID.
//
// Identity is scoped to the feed URL — stored per attribution in
// event_sources.source_url — rather than to a `sources` row. One feed can be
// resolved into more than one source row (the sources upsert key is the
// host-only base_url plus the config name), so row-scoped identity split a
// single feed event into two events whenever a feed was ingested under two
// names.
//
// URLs are compared in their normalised form — validation strips the query and
// fragment from source.url before it is stored — except that trailing slashes
// are ignored on both sides. Event sources are append-like provenance: the
// stored URL is written once and never rewritten, and thousands of rows written
// before this rule carry a trailing slash. Comparing with rtrim on both sides
// matches them (and the currently-configured feed URLs) without a backfill. The
// normalised form also means two configs that differ only by query resolve to
// the same feed; see feed_identity.go.
//
// When several events match (historical duplicate pairs), prefer a live twin
// over a soft-deleted one and a published event over any other lifecycle state,
// then the oldest row (id breaks ties deterministically). Note that this only
// helps when both rows match: MergeEvents soft-deletes the duplicate without
// moving its event_sources rows, so after a consolidation the tombstone can be
// the only match. Tombstone resolution (merged_into_id) is the open gap tracked
// by specs/006-curator-protection/plan.md; filtering deleted events here is not
// the fix — it would re-create occurrences that were deliberately retired.
func (r *EventRepository) FindByFeedEventID(ctx context.Context, feedURL string, sourceEventID string, synthetic bool) (*events.Event, error) {
	if strings.TrimSpace(feedURL) == "" || strings.TrimSpace(sourceEventID) == "" {
		return nil, events.ErrNotFound
	}
	queryer := r.queryer()
	row := queryer.QueryRow(ctx, `
SELECT e.id, e.ulid, e.name, e.description, e.license_url, e.license_status, e.license_attributions, e.dedup_hash,
	   e.lifecycle_state, e.event_domain, e.organizer_id, e.primary_venue_id,
	   e.virtual_url, e.image_url, e.public_url, e.synthetic, e.keywords, e.created_at, e.updated_at,
	   e.public_locality, e.virtual_location_disclosure
  FROM events e
  JOIN event_sources es ON es.event_id = e.id
 WHERE rtrim(es.source_url, '/') = rtrim($1, '/') AND es.source_event_id = $2 AND e.synthetic = $3
 ORDER BY (e.deleted_at IS NULL) DESC,
          (e.lifecycle_state = 'published') DESC,
          e.created_at ASC,
          e.id ASC
 LIMIT 1
`, feedURL, sourceEventID, synthetic)

	var data eventRow
	if err := row.Scan(
		&data.ID,
		&data.ULID,
		&data.Name,
		&data.Description,
		&data.LicenseURL,
		&data.LicenseStatus,
		&data.Attributions,
		&data.DedupHash,
		&data.LifecycleState,
		&data.EventDomain,
		&data.OrganizerID,
		&data.PrimaryVenueID,
		&data.VirtualURL,
		&data.ImageURL,
		&data.PublicURL,
		&data.Synthetic,
		&data.Keywords,
		&data.CreatedAt,
		&data.UpdatedAt,
		&data.PublicLocality,
		&data.VirtualLocationDisclosure,
	); err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("find event by feed event id: %w", err)
	}

	event := &events.Event{
		ID:                        data.ID,
		ULID:                      data.ULID,
		Name:                      data.Name,
		Description:               derefString(data.Description),
		LicenseURL:                derefString(data.LicenseURL),
		LicenseStatus:             derefString(data.LicenseStatus),
		Attributions:              data.Attributions,
		DedupHash:                 derefString(data.DedupHash),
		LifecycleState:            data.LifecycleState,
		EventDomain:               data.EventDomain,
		OrganizerID:               data.OrganizerID,
		PrimaryVenueID:            data.PrimaryVenueID,
		PublicLocality:            data.PublicLocality,
		VirtualLocationDisclosure: data.VirtualLocationDisclosure,
		VirtualURL:                derefString(data.VirtualURL),
		ImageURL:                  derefString(data.ImageURL),
		PublicURL:                 derefString(data.PublicURL),
		Synthetic:                 data.Synthetic,
		Keywords:                  data.Keywords,
	}
	if data.CreatedAt.Valid {
		event.CreatedAt = data.CreatedAt.Time
	}
	if data.UpdatedAt.Valid {
		event.UpdatedAt = data.UpdatedAt.Time
	}
	return event, nil
}

func (r *EventRepository) FindByDedupHash(ctx context.Context, dedupHash string, synthetic bool) (*events.Event, error) {
	if strings.TrimSpace(dedupHash) == "" {
		return nil, events.ErrNotFound
	}
	queries := Queries{db: r.queryer()}
	row, err := queries.FindEventByDedupHash(ctx, FindEventByDedupHashParams{
		DedupHash: pgtype.Text{String: dedupHash, Valid: true},
		Synthetic: synthetic,
	})
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("find event by dedup hash: %w", err)
	}

	event := &events.Event{
		ID:                        row.ID.String(),
		ULID:                      row.Ulid,
		Name:                      row.Name,
		Description:               row.Description.String,
		LicenseURL:                row.LicenseUrl,
		LicenseStatus:             row.LicenseStatus,
		DedupHash:                 row.DedupHash.String,
		LifecycleState:            row.LifecycleState,
		EventDomain:               row.EventDomain.String,
		VirtualURL:                row.VirtualUrl.String,
		VirtualLocationDisclosure: row.VirtualLocationDisclosure,
		ImageURL:                  row.ImageUrl.String,
		PublicURL:                 row.PublicUrl.String,
		Synthetic:                 row.Synthetic,
		Keywords:                  row.Keywords,
		CreatedAt:                 row.CreatedAt.Time,
		UpdatedAt:                 row.UpdatedAt.Time,
	}
	if err := json.Unmarshal(row.LicenseAttributions, &event.Attributions); err != nil {
		return nil, fmt.Errorf("decode event licence attributions: %w", err)
	}
	if row.OrganizerID.Valid {
		organizerID := row.OrganizerID.String()
		event.OrganizerID = &organizerID
	}
	if row.PrimaryVenueID.Valid {
		venueID := row.PrimaryVenueID.String()
		event.PrimaryVenueID = &venueID
	}
	return event, nil
}

// GetOrCreateSource resolves solely by the normalized feed URL. Ingest initializes
// new labels; existing labels change only with explicit AllowNameUpdate authority.
// Policy metadata on existing rows is preserved. Legacy host catch-alls are
// left to explicit reconciliation: adopting a row shared by several feeds would
// copy the wrong policy and perpetuate attribution fragmentation.
func (r *EventRepository) GetOrCreateSource(ctx context.Context, params events.SourceLookupParams) (string, error) {
	feed := events.NormalizeFeedURL(params.FeedURL)
	if feed == "" {
		feed = events.NormalizeFeedURL(params.BaseURL)
	}
	params.Name = strings.TrimSpace(params.Name)
	if params.Name == "" {
		params.Name = "unknown"
	}
	if feed == "" {
		id, err := (&Queries{db: r.queryer()}).UpsertSourceWithoutURL(ctx, UpsertSourceWithoutURLParams{
			Name: params.Name, SourceType: params.SourceType, LicenseUrl: params.LicenseURL,
			LicenseType: params.LicenseType, TrustLevel: int32(params.TrustLevel),
		})
		if err != nil {
			return "", fmt.Errorf("resolve source without URL: %w", err)
		}
		return id, nil
	}
	if r.tx != nil {
		return resolveFeedSource(ctx, &Queries{db: r.tx}, feed, params)
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("begin source resolution: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	id, err := resolveFeedSource(ctx, &Queries{db: tx}, feed, params)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("commit source resolution: %w", err)
	}
	return id, nil
}

func resolveFeedSource(ctx context.Context, q *Queries, feed string, params events.SourceLookupParams) (string, error) {
	// Reconciliation takes the exclusive registry lock before its table locks.
	// Always acquire this shared lock first to keep the order consistent.
	if err := q.LockSourceRegistry(ctx); err != nil {
		return "", fmt.Errorf("lock source registry: %w", err)
	}
	// The advisory lock serializes legacy adoption as well as insertions, including
	// differently named first observations. The unique index is the final guard.
	if err := q.LockSourceFeed(ctx, feed); err != nil {
		return "", fmt.Errorf("lock source feed: %w", err)
	}
	policy, err := q.GetCanonicalSourcePolicy(ctx, feed)
	if err == nil {
		if params.RequirePolicyMatch && !sourcePolicyMatches(policy.TrustLevel, policy.LicenseUrl, policy.LicenseType, params) {
			return "", fmt.Errorf("source policy conflict for feed %q: canonical trust/license differs from config; reconcile policy explicitly before syncing", feed)
		}
		if params.AllowNameUpdate {
			if err := q.RelabelCanonicalSource(ctx, RelabelCanonicalSourceParams{Name: params.Name, FeedUrl: feed}); err != nil {
				return "", sourceIdentityError(feed, err)
			}
		}
		return policy.ID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("get canonical source: %w", err)
	}
	candidate, err := selectLegacyFeedSource(ctx, q, feed, params)
	if err != nil {
		return "", err
	}
	var id string
	if candidate != nil {
		if params.RequirePolicyMatch && !sourcePolicyMatches(candidate.TrustLevel, candidate.LicenseUrl, candidate.LicenseType, params) {
			return "", fmt.Errorf("source policy conflict for feed %q: legacy trust/license differs from config; reconcile policy explicitly before syncing", feed)
		}
		var legacyID pgtype.UUID
		if err := legacyID.Scan(candidate.SID); err != nil {
			return "", fmt.Errorf("parse legacy source id: %w", err)
		}
		id, err = q.AdoptLegacyFeedSource(ctx, AdoptLegacyFeedSourceParams{FeedUrl: feed, ID: legacyID})
	} else {
		id, err = q.InsertCanonicalSource(ctx, InsertCanonicalSourceParams{
			Name: params.Name, SourceType: params.SourceType, FeedUrl: feed,
			LicenseUrl: params.LicenseURL, LicenseType: params.LicenseType, TrustLevel: int32(params.TrustLevel),
		})
	}
	if err != nil {
		return "", sourceIdentityError(feed, err)
	}
	if params.AllowNameUpdate {
		if err := q.RelabelCanonicalSource(ctx, RelabelCanonicalSourceParams{Name: params.Name, FeedUrl: feed}); err != nil {
			return "", sourceIdentityError(feed, err)
		}
	}
	return id, nil
}

func (r *EventRepository) GetIdempotencyKey(ctx context.Context, key string) (*events.IdempotencyKey, error) {
	queryer := r.queryer()
	row := queryer.QueryRow(ctx, `
SELECT key, request_hash, event_id, event_ulid
  FROM idempotency_keys
 WHERE key = $1
`, strings.TrimSpace(key))

	var (
		id     *string
		ulid   *string
		result events.IdempotencyKey
	)
	if err := row.Scan(&result.Key, &result.RequestHash, &id, &ulid); err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("get idempotency key: %w", err)
	}
	result.EventID = id
	result.EventULID = ulid
	return &result, nil
}

func (r *EventRepository) InsertIdempotencyKey(ctx context.Context, params events.IdempotencyKeyCreateParams) (*events.IdempotencyKey, error) {
	queryer := r.queryer()
	row := queryer.QueryRow(ctx, `
INSERT INTO idempotency_keys (key, request_hash, event_id, event_ulid)
VALUES ($1, $2, NULLIF($3, '')::uuid, NULLIF($4, ''))
RETURNING key, request_hash, event_id, event_ulid
`,
		params.Key,
		params.RequestHash,
		params.EventID,
		params.EventULID,
	)
	var (
		id     *string
		ulid   *string
		result events.IdempotencyKey
	)
	if err := row.Scan(&result.Key, &result.RequestHash, &id, &ulid); err != nil {
		return nil, fmt.Errorf("insert idempotency key: %w", err)
	}
	result.EventID = id
	result.EventULID = ulid
	return &result, nil
}

func (r *EventRepository) UpdateIdempotencyKeyEvent(ctx context.Context, key string, eventID string, eventULID string) error {
	queryer := r.queryer()
	command, err := queryer.Exec(ctx, `
UPDATE idempotency_keys
   SET event_id = $2, event_ulid = $3
 WHERE key = $1
`, strings.TrimSpace(key), eventID, eventULID)
	if err != nil {
		return fmt.Errorf("update idempotency key: %w", err)
	}
	if command.RowsAffected() == 0 {
		return events.ErrNotFound
	}
	return nil
}

func (r *EventRepository) UpsertPlace(ctx context.Context, params events.PlaceCreateParams) (*events.PlaceRecord, error) {
	queryer := r.queryer()

	// Step 1: Check if an entity already exists by normalized name + location
	// This enables reconciliation across different name variants (e.g., "DROM Taberna" vs "Drom Taberna", "Studio & Gallery" vs "Studio and Gallery")
	// Uses normalize_name() function which handles: & <-> and, punctuation, whitespace, case
	existingRecord, err := r.FindPlaceByNameAndLocality(ctx, params.Name, params.AddressLocality, params.AddressRegion)
	if err == nil {
		return existingRecord, nil
	}
	if !errors.Is(err, events.ErrNotFound) {
		return nil, err
	}

	// Step 2: No existing entity found - proceed with upsert by federation_uri or ulid
	var row pgx.Row
	if params.FederationURI != nil && *params.FederationURI != "" {
		row = queryer.QueryRow(ctx, `
INSERT INTO places (ulid, name, street_address, postal_code, address_locality, address_region, address_country, latitude, longitude, federation_uri)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (federation_uri) WHERE federation_uri IS NOT NULL
  DO UPDATE SET 
    name = EXCLUDED.name,
    street_address = EXCLUDED.street_address,
    postal_code = EXCLUDED.postal_code,
    address_locality = EXCLUDED.address_locality,
    address_region = EXCLUDED.address_region,
    address_country = EXCLUDED.address_country,
    latitude = EXCLUDED.latitude,
    longitude = EXCLUDED.longitude
RETURNING id, ulid, name, COALESCE(address_locality, ''), COALESCE(address_region, '')
`,
			params.ULID,
			params.Name,
			nilIfEmpty(params.StreetAddress),
			nilIfEmpty(params.PostalCode),
			params.AddressLocality,
			params.AddressRegion,
			params.AddressCountry,
			params.Latitude,
			params.Longitude,
			params.FederationURI,
		)
	} else {
		row = queryer.QueryRow(ctx, `
INSERT INTO places (ulid, name, street_address, postal_code, address_locality, address_region, address_country, latitude, longitude, federation_uri)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (ulid)
  DO UPDATE SET 
    name = EXCLUDED.name,
    street_address = EXCLUDED.street_address,
    postal_code = EXCLUDED.postal_code,
    address_locality = EXCLUDED.address_locality,
    address_region = EXCLUDED.address_region,
    address_country = EXCLUDED.address_country,
    latitude = EXCLUDED.latitude,
    longitude = EXCLUDED.longitude
RETURNING id, ulid, name, COALESCE(address_locality, ''), COALESCE(address_region, '')
`,
			params.ULID,
			params.Name,
			nilIfEmpty(params.StreetAddress),
			nilIfEmpty(params.PostalCode),
			params.AddressLocality,
			params.AddressRegion,
			params.AddressCountry,
			params.Latitude,
			params.Longitude,
			params.FederationURI,
		)
	}

	var record events.PlaceRecord
	if err := row.Scan(&record.ID, &record.ULID, &record.Name, &record.AddressLocality, &record.AddressRegion); err != nil {
		return nil, fmt.Errorf("upsert place: %w", err)
	}
	return &record, nil
}

// GetPlaceByULID looks up a live place by its ULID, including its boundary fields.
// Name is returned so the caller can detect @id+name mismatches at ingest time.
// Returns events.ErrNotFound when no matching row exists.
func (r *EventRepository) GetPlaceByULID(ctx context.Context, ulid string) (*events.PlaceRecord, error) {
	queryer := r.queryer()
	var record events.PlaceRecord
	err := queryer.QueryRow(ctx, `
SELECT id::text, ulid, name, COALESCE(address_locality, ''), COALESCE(address_region, '') FROM places WHERE ulid = $1 AND deleted_at IS NULL
`, ulid).Scan(&record.ID, &record.ULID, &record.Name, &record.AddressLocality, &record.AddressRegion)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("get place by ulid %q: %w", ulid, err)
	}
	return &record, nil
}

// GetPlaceByID resolves a place by its internal UUID, including its boundary fields.
// The merge path also uses it to build tombstones from UUID-keyed merge parameters.
// Returns events.ErrNotFound when no matching row exists.
func (r *EventRepository) GetPlaceByID(ctx context.Context, id string) (*events.PlaceRecord, error) {
	queryer := r.queryer()
	var record events.PlaceRecord
	err := queryer.QueryRow(ctx, `
SELECT id::text, ulid, name, COALESCE(address_locality, ''), COALESCE(address_region, '') FROM places WHERE id = $1
`, id).Scan(&record.ID, &record.ULID, &record.Name, &record.AddressLocality, &record.AddressRegion)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("get place by id %q: %w", id, err)
	}
	return &record, nil
}

// GetOrganizationByID resolves an organization by its internal UUID, returning the
// (UUID, ULID, Name) triple. Used by the merge path to build tombstones.
// Returns events.ErrNotFound when no matching row exists.
func (r *EventRepository) GetOrganizationByID(ctx context.Context, id string) (*events.OrganizationRecord, error) {
	queryer := r.queryer()
	var record events.OrganizationRecord
	err := queryer.QueryRow(ctx, `
SELECT id::text, ulid, name FROM organizations WHERE id = $1
`, id).Scan(&record.ID, &record.ULID, &record.Name)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("get organization by id %q: %w", id, err)
	}
	return &record, nil
}

func (r *EventRepository) UpsertOrganization(ctx context.Context, params events.OrganizationCreateParams) (*events.OrganizationRecord, error) {
	queryer := r.queryer()

	// Step 1: Check if an entity already exists by normalized name + location
	// This enables reconciliation across different name variants (e.g., "City of Toronto" variants, "Studio & Co" vs "Studio and Co")
	// Uses normalize_name() function which handles: & <-> and, punctuation, whitespace, case
	lookupRow := queryer.QueryRow(ctx, `
SELECT id, ulid FROM organizations 
WHERE normalized_name = normalize_name($1)
  AND COALESCE(address_locality, '') = COALESCE($2, '')
  AND COALESCE(address_region, '') = COALESCE($3, '')
LIMIT 1
`,
		params.Name,
		params.AddressLocality,
		params.AddressRegion,
	)

	var existingRecord events.OrganizationRecord
	err := lookupRow.Scan(&existingRecord.ID, &existingRecord.ULID)
	if err == nil {
		// Found existing entity with same normalized name in same location - reuse it
		return &existingRecord, nil
	}
	// If error is not "no rows", something went wrong
	if err != pgx.ErrNoRows {
		return nil, fmt.Errorf("lookup organization by normalized name: %w", err)
	}

	// Step 2: No existing entity found - proceed with upsert by federation_uri or ulid
	var row pgx.Row
	if params.FederationURI != nil && *params.FederationURI != "" {
		row = queryer.QueryRow(ctx, `
INSERT INTO organizations (ulid, name, address_locality, address_region, address_country, federation_uri, email, telephone, url)
VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), NULLIF($8, ''), NULLIF($9, ''))
ON CONFLICT (federation_uri) WHERE federation_uri IS NOT NULL
  DO UPDATE SET 
    name = EXCLUDED.name,
    address_locality = EXCLUDED.address_locality,
    address_region = EXCLUDED.address_region,
    address_country = EXCLUDED.address_country,
    email = COALESCE(NULLIF(EXCLUDED.email, ''), organizations.email),
    telephone = COALESCE(NULLIF(EXCLUDED.telephone, ''), organizations.telephone),
    url = COALESCE(NULLIF(EXCLUDED.url, ''), organizations.url)
RETURNING id, ulid
`,
			params.ULID,
			params.Name,
			params.AddressLocality,
			params.AddressRegion,
			params.AddressCountry,
			params.FederationURI,
			params.Email,
			params.Telephone,
			params.URL,
		)
	} else {
		row = queryer.QueryRow(ctx, `
INSERT INTO organizations (ulid, name, address_locality, address_region, address_country, federation_uri, email, telephone, url)
VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''), NULLIF($8, ''), NULLIF($9, ''))
ON CONFLICT (ulid)
  DO UPDATE SET 
    name = EXCLUDED.name,
    address_locality = EXCLUDED.address_locality,
    address_region = EXCLUDED.address_region,
    address_country = EXCLUDED.address_country,
    email = COALESCE(NULLIF(EXCLUDED.email, ''), organizations.email),
    telephone = COALESCE(NULLIF(EXCLUDED.telephone, ''), organizations.telephone),
    url = COALESCE(NULLIF(EXCLUDED.url, ''), organizations.url)
RETURNING id, ulid
`,
			params.ULID,
			params.Name,
			params.AddressLocality,
			params.AddressRegion,
			params.AddressCountry,
			params.FederationURI,
			params.Email,
			params.Telephone,
			params.URL,
		)
	}

	var record events.OrganizationRecord
	if err := row.Scan(&record.ID, &record.ULID); err != nil {
		return nil, fmt.Errorf("upsert organization: %w", err)
	}
	return &record, nil
}

func (r *EventRepository) UpsertEventSeries(ctx context.Context, params events.UpsertEventSeriesParams) (*events.UpsertEventSeriesResult, error) {
	queryer := r.queryer()

	seriesStartDate := pgtype.Date{
		Time:  params.SeriesStart,
		Valid: true,
	}
	var seriesEndDate pgtype.Date
	if params.SeriesEnd != nil {
		seriesEndDate = pgtype.Date{
			Time:  *params.SeriesEnd,
			Valid: true,
		}
	}

	tzid := params.TZID
	if tzid == "" {
		tzid = "UTC"
	}

	var exdates []pgtype.Timestamptz
	for _, t := range params.ExDates {
		exdates = append(exdates, pgtype.Timestamptz{Time: t.UTC(), Valid: true})
	}
	if exdates == nil {
		exdates = []pgtype.Timestamptz{}
	}

	var rdates []pgtype.Timestamptz
	for _, t := range params.RDates {
		rdates = append(rdates, pgtype.Timestamptz{Time: t.UTC(), Valid: true})
	}
	if rdates == nil {
		rdates = []pgtype.Timestamptz{}
	}

	// Keep both upsert targets independent while legacy binaries still use external_key.
	keyColumn := "external_key"
	if params.Synthetic {
		keyColumn = "synthetic_external_key"
	}
	row := queryer.QueryRow(ctx, `
INSERT INTO event_series (`+keyColumn+`, name, series_start_date, series_end_date, rrule, exdates, rdates, schedule_timezone)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (`+keyColumn+`)
  DO UPDATE SET
    name = EXCLUDED.name,
    series_start_date = EXCLUDED.series_start_date,
    series_end_date = EXCLUDED.series_end_date,
    rrule = EXCLUDED.rrule,
    exdates = EXCLUDED.exdates,
    rdates = EXCLUDED.rdates,
    schedule_timezone = EXCLUDED.schedule_timezone,
    updated_at = now()
RETURNING id::text
`,
		params.ExternalKey,
		params.Name,
		seriesStartDate,
		seriesEndDate,
		nilIfEmpty(params.RRule),
		exdates,
		rdates,
		tzid,
	)

	var seriesID string
	if err := row.Scan(&seriesID); err != nil {
		return nil, fmt.Errorf("upsert event series: %w", err)
	}
	return &events.UpsertEventSeriesResult{SeriesID: seriesID}, nil
}

type queryer interface {
	Begin(context.Context) (pgx.Tx, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func (r *EventRepository) queryer() queryer {
	if r.tx != nil {
		return r.tx
	}
	return r.pool
}

// BeginTx starts a new transaction and returns a transaction-scoped repository
func (r *EventRepository) BeginTx(ctx context.Context) (events.Repository, events.TxCommitter, error) {
	if r.tx != nil {
		return nil, nil, fmt.Errorf("repository already in transaction")
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("begin transaction: %w", err)
	}

	txRepo := *r
	txRepo.tx = tx

	return &txRepo, &txCommitter{tx: tx}, nil
}

// txCommitter implements events.TxCommitter
type txCommitter struct {
	tx pgx.Tx
}

func (tc *txCommitter) Rollback(ctx context.Context) error {
	return tc.tx.Rollback(ctx)
}

func (r *EventRepository) Rollback(ctx context.Context) error {
	if r.tx == nil {
		return nil
	}
	return r.tx.Rollback(ctx)
}

func (tc *txCommitter) Commit(ctx context.Context) error {
	return tc.tx.Commit(ctx)
}

func intPtr(value *int32) *int {
	if value == nil {
		return nil
	}
	converted := int(*value)
	return &converted
}

// nilIfEmpty returns nil for empty strings, or a pointer to the string otherwise.
// Used to map empty Go strings to SQL NULL for optional text columns.
func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// GetSourceTrustLevel returns the highest trust level among sources linked to an event.
// Trust levels are 1-10 where higher values mean more trusted (10 = most trusted).
// Returns the default trust level of 5 if no sources are linked.
func (r *EventRepository) GetSourceTrustLevel(ctx context.Context, eventID string) (int, error) {
	var eventUUID pgtype.UUID
	if err := eventUUID.Scan(eventID); err != nil {
		return 0, fmt.Errorf("invalid event ID: %w", err)
	}

	queryer := r.queryer()
	var trustLevel int
	err := queryer.QueryRow(ctx, `
SELECT COALESCE(MAX(s.trust_level), 5)
  FROM sources s
  JOIN event_sources es ON es.source_id = s.id
 WHERE es.event_id = $1
`, eventUUID).Scan(&trustLevel)
	if err != nil {
		return 0, fmt.Errorf("get source trust level: %w", err)
	}
	return trustLevel, nil
}

// GetSourceTrustLevelBySourceID returns the trust level for a specific source.
func (r *EventRepository) GetSourceTrustLevelBySourceID(ctx context.Context, sourceID string) (int, error) {
	queryer := r.queryer()
	var trustLevel int
	err := queryer.QueryRow(ctx, `
SELECT trust_level FROM sources WHERE id = $1
`, sourceID).Scan(&trustLevel)
	if err != nil {
		if err == pgx.ErrNoRows {
			return 5, nil // default trust level if source not found
		}
		return 0, fmt.Errorf("get source trust level by ID: %w", err)
	}
	return trustLevel, nil
}

// localLookupZone prefers the named occurrence zone so PostgreSQL uses the same
// timezone data as the generated local columns. A caller carrying a fixed
// offset (including an unnamed RFC3339 zone) uses its offset instead.
func localLookupZone(start time.Time) (string, int) {
	zone := start.Location().String()
	if zone != "Local" && zone != "" {
		if _, err := time.LoadLocation(zone); err == nil {
			return zone, 0
		}
	}
	_, offset := start.Zone()
	return "", offset
}

// FindNearDuplicates finds events at the same venue on the same local date with similar names.
// startTime must be in the incoming occurrence timezone.
// Uses pg_trgm similarity() for fuzzy name matching. Returns candidates above the threshold.
func (r *EventRepository) FindNearDuplicates(ctx context.Context, venueID string, startTime time.Time, eventName string, threshold float64, synthetic bool) ([]events.NearDuplicateCandidate, error) {
	queryer := r.queryer()
	zone, offset := localLookupZone(startTime)

	// Match events at the same venue on the same calendar date with similar names.
	// Uses pg_trgm similarity() which returns a float between 0 and 1.
	rows, err := queryer.Query(ctx, `
WITH input AS (
  SELECT CASE WHEN $6::text = ''
         THEN $2::timestamptz AT TIME ZONE make_interval(secs => $7::integer)
         ELSE $2::timestamptz AT TIME ZONE $6::text END AS local_start
)
SELECT * FROM (
  -- DISTINCT ON (e.id): an event may have multiple occurrences on the same date;
  -- deduplicate to one row per event, keeping the occurrence with highest name similarity.
  SELECT DISTINCT ON (e.id) e.ulid, e.name, similarity(e.name, $3) AS sim,
         o.start_time, o.end_time,
         EXTRACT(EPOCH FROM ((o.start_time AT TIME ZONE o.timezone) - (o.start_time AT TIME ZONE 'UTC')))::integer AS start_offset,
         EXTRACT(EPOCH FROM ((o.end_time AT TIME ZONE o.timezone) - (o.end_time AT TIME ZONE 'UTC')))::integer AS end_offset,
         COALESCE(p.name, '') AS venue_name
    FROM events e
    JOIN event_occurrences o ON o.event_id = e.id
    LEFT JOIN places p ON p.id = e.primary_venue_id
    CROSS JOIN input
   WHERE e.deleted_at IS NULL
     AND e.primary_venue_id = $1
     AND o.local_date = input.local_start::date
     AND similarity(e.name, $3) >= $4 AND e.synthetic = $5
   ORDER BY e.id, sim DESC
) sub
ORDER BY sim DESC
LIMIT 5
`, venueID, startTime, eventName, threshold, synthetic, zone, offset)
	if err != nil {
		return nil, fmt.Errorf("find near duplicates: %w", err)
	}
	defer rows.Close()

	var candidates []events.NearDuplicateCandidate
	for rows.Next() {
		var c events.NearDuplicateCandidate
		// start_time is NOT NULL in event_occurrences schema; scanning into time.Time (not *time.Time) is safe.
		var startT time.Time
		var endT *time.Time
		var startOffset int
		var endOffset *int
		if err := rows.Scan(&c.ULID, &c.Name, &c.Similarity, &startT, &endT, &startOffset, &endOffset, &c.VenueName); err != nil {
			return nil, fmt.Errorf("scan near duplicate: %w", err)
		}
		// Use PostgreSQL's zone offsets so evidence agrees with the generated
		// local date even for database-supported legacy timezone names.
		c.StartDate = startT.In(time.FixedZone("", startOffset)).Format(time.RFC3339)
		if endT != nil && endOffset != nil {
			c.EndDate = endT.In(time.FixedZone("", *endOffset)).Format(time.RFC3339)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate near duplicates: %w", err)
	}

	return candidates, nil
}

func (r *EventRepository) FindSeriesCompanion(ctx context.Context, params events.SeriesCompanionQuery) (*events.CrossWeekCompanion, error) {
	queryer := r.queryer()

	excluded := append([]string{params.ExcludeULID}, params.ExcludeULIDs...)
	zone, offset := localLookupZone(params.StartTime)

	var companionULID string
	var companionName, companionVenueName string
	var companionStartDate, companionLocalTime string
	var queryStartDate, queryStartTime string

	err := queryer.QueryRow(ctx, `
	WITH input AS (
	  SELECT CASE WHEN $6::text = ''
	         THEN $3::timestamptz AT TIME ZONE make_interval(secs => $7::integer)
	         ELSE $3::timestamptz AT TIME ZONE $6::text END AS local_start
	)
	SELECT e.ulid,
	       e.name,
	       to_char(o.local_date, 'YYYY-MM-DD'),
	       to_char(o.local_start_time, 'HH24:MI:SS'),
	       to_char(input.local_start, 'YYYY-MM-DD'),
	       to_char(input.local_start, 'HH24:MI:SS'),
	       COALESCE(p.name, '') AS venue_name
	  FROM events e
	  JOIN event_occurrences o ON o.event_id = e.id
	  LEFT JOIN places p ON p.id = e.primary_venue_id
	 CROSS JOIN input
	 WHERE e.deleted_at IS NULL
	   AND e.lifecycle_state IN ('published', 'pending_review')
	   AND e.primary_venue_id = $1
	   AND e.synthetic = $4
	   AND e.ulid <> ALL($5::text[])
	   AND normalize_name(e.name) % normalize_name($2)
	   AND similarity(normalize_name(e.name), normalize_name($2)) >= 0.8
	   AND (
	       (o.local_date BETWEEN input.local_start::date - 21 AND input.local_start::date - 7)
	       OR
	       (o.local_date BETWEEN input.local_start::date + 7 AND input.local_start::date + 21)
	   )
	   AND ABS(EXTRACT(EPOCH FROM (o.local_start_time - input.local_start::time))) < 1800
	 ORDER BY e.id, o.start_time
	 LIMIT 1
	`, params.VenueID, params.NormalizedName, params.StartTime, params.Synthetic, excluded, zone, offset).Scan(
		&companionULID, &companionName, &companionStartDate, &companionLocalTime, &queryStartDate, &queryStartTime, &companionVenueName,
	)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		// Do NOT rollback here: the caller may own the transaction.
		// Return the error so the caller can decide how to handle it.
		return nil, fmt.Errorf("find series companion: %w", err)
	}

	return &events.CrossWeekCompanion{
		ULID:           companionULID,
		Name:           companionName,
		StartDate:      companionStartDate,
		StartTime:      companionLocalTime,
		VenueName:      companionVenueName,
		QueryStartDate: queryStartDate,
		QueryStartTime: queryStartTime,
	}, nil
}

// ListSeriesCandidatePairs returns conservative weekly and opt-in seasonal-gap edges between events that
// look like the same weekly programme scraped as separate events. The query is
// read-only and bounded by the supplied local-date window. Connected components
// are built in the domain layer with union-find.
//
// Window boundary is approximate by design: WindowStart/WindowEnd are UTC dates
// while occurrence local_date is venue-local, so the SQL widens each side by one
// day. The domain layer still applies MinEvents/Limit to the resulting pairs.
func (r *EventRepository) ListSeriesCandidatePairs(ctx context.Context, params events.SeriesCandidatesQuery) ([]events.SeriesCandidatePair, error) {
	queryer := r.queryer()

	// Carry the venue and synthetic flag into occ so the weekly join can
	// partition by both before testing individual occurrence pairs.
	// Notes on the edge predicate:
	//   - b.local_day_of_week = a.local_day_of_week is implied by the weekly-step
	//     date rule, but kept explicit so an index-only change cannot silently
	//     relax the weekday contract.
	//   - TIME subtraction does not wrap across midnight: 23:50 and 00:10 are
	//     22h40m apart, so they will not match. This matches FindSeriesCompanion.
	gapDays := (events.SeriesCandidatesParams{GapDays: params.GapDays}).WithDefaults().GapDays
	var sourceUUID pgtype.UUID
	if params.SourceID != "" {
		parsed, err := uuid.Parse(params.SourceID)
		if err != nil {
			return nil, fmt.Errorf("parse series-candidate source id %q: %w", params.SourceID, err)
		}
		sourceUUID = pgtype.UUID{Bytes: parsed, Valid: true}
	}

	rows, err := queryer.Query(ctx, `
WITH occ AS (
    SELECT DISTINCT o.event_id,
           o.local_date,
           o.local_start_time,
           o.local_day_of_week,
           o.start_time,
           e.primary_venue_id,
           e.synthetic
      FROM event_occurrences o
      JOIN events e ON e.id = o.event_id
     WHERE e.deleted_at IS NULL
       AND e.lifecycle_state = 'published'
       AND e.primary_venue_id IS NOT NULL
       -- Approximate boundary: UTC request dates vs venue-local occurrence dates.
       AND o.local_date BETWEEN $1::date - 1 AND $2::date + 1
       AND (o.status_override IS NULL OR o.status_override <> 'cancelled')
       AND (o.venue_id IS NULL OR o.venue_id = e.primary_venue_id)
       AND ($4::text = '' OR e.primary_venue_id = (SELECT id FROM places WHERE ulid = $4))
       -- Source scoping is strict: only events explicitly attributed to the
       -- requested provenance source can form clusters. Events with no
       -- event_sources row are excluded while this filter is set.
       AND ($5::uuid IS NULL OR EXISTS (
           SELECT 1
             FROM event_sources es
            WHERE es.event_id = e.id
              AND es.source_id = $5::uuid
       ))
),
agg AS (
    SELECT event_id,
           min(local_date) AS first_date,
           max(local_date) AS last_date,
           count(*)         AS occurrence_count,
           to_char((array_agg(local_start_time ORDER BY local_date, local_start_time))[1], 'HH24:MI') AS first_local_start_time,
           (array_agg(local_day_of_week ORDER BY local_date, local_start_time))[1] AS first_day_of_week,
           min(local_date) FILTER (WHERE start_time >= $3::timestamptz) AS next_date
      FROM occ
     GROUP BY event_id
),
paired AS (
    SELECT DISTINCT a.event_id AS a_event_id, b.event_id AS b_event_id,
           false AS gap_bridged
      FROM occ a
      JOIN occ b
        ON b.primary_venue_id = a.primary_venue_id
       AND b.synthetic = a.synthetic
       AND a.event_id <> b.event_id
       AND b.local_date = a.local_date + 7
       AND b.local_day_of_week = a.local_day_of_week
       AND abs(extract(epoch FROM (a.local_start_time - b.local_start_time))) <= 1800
    UNION ALL
    SELECT DISTINCT a.event_id AS a_event_id, b.event_id AS b_event_id,
           true AS gap_bridged
      FROM occ a
      CROSS JOIN generate_series(14, $6::int, 7) AS gap(days)
      JOIN occ b
        ON b.primary_venue_id = a.primary_venue_id
       AND b.synthetic = a.synthetic
       AND a.event_id <> b.event_id
       AND b.local_date = a.local_date + gap.days
       AND b.local_day_of_week = a.local_day_of_week
       AND abs(extract(epoch FROM (a.local_start_time - b.local_start_time))) <= 1800
      JOIN agg aa ON aa.event_id = a.event_id
      JOIN agg ab ON ab.event_id = b.event_id
     WHERE $6::int >= 14
       -- A longer edge must bridge the facing boundaries of separate
       -- event blocks, without skipping another occurrence at that slot.
       AND a.local_date = aa.last_date
       AND b.local_date = ab.first_date
       AND NOT EXISTS (
           SELECT 1 FROM occ intervening
            WHERE intervening.primary_venue_id = a.primary_venue_id
              AND intervening.synthetic = a.synthetic
              AND intervening.local_day_of_week = a.local_day_of_week
              AND intervening.local_date > a.local_date
              AND intervening.local_date < b.local_date
              AND (
                  abs(extract(epoch FROM (a.local_start_time - intervening.local_start_time))) <= 1800
                  OR abs(extract(epoch FROM (b.local_start_time - intervening.local_start_time))) <= 1800
              )
       )
)
SELECT DISTINCT
       ea.ulid,
       ea.name,
       ea.lifecycle_state,
       pa.ulid AS venue_ulid,
       pa.name AS venue_name,
       to_char(aa.first_date, 'YYYY-MM-DD') AS a_first_date,
       to_char(aa.last_date, 'YYYY-MM-DD')  AS a_last_date,
       aa.occurrence_count                   AS a_occurrence_count,
       aa.first_local_start_time             AS a_first_local_start_time,
       aa.first_day_of_week                  AS a_first_day_of_week,
       to_char(aa.next_date, 'YYYY-MM-DD')   AS a_next_date,
       -- Fingerprint for dedupe/count plus capped preview text for admin
       -- display evidence. btrim with an explicit character set strips spaces,
       -- tabs, CR, and LF; the one-argument form strips spaces only, which
       -- would fingerprint a tab/newline-only description as a real value.
       -- Empty/whitespace-only descriptions fingerprint as '' so they count as
       -- "no description".
       CASE WHEN btrim(COALESCE(ea.description, ''), E' \t\r\n') = '' THEN ''
            ELSE md5(btrim(ea.description, E' \t\r\n'))
       END AS a_description_fingerprint,
       -- Capped display evidence. Postgres left()/length() are character-based,
       -- so the cap is rune-equivalent (600 characters, not bytes).
       left(btrim(COALESCE(ea.description, ''), E' \t\r\n'), 600) AS a_description_preview,
       COALESCE(length(btrim(ea.description, E' \t\r\n')) > 600, false) AS a_description_truncated,
       eb.ulid,
       eb.name,
       eb.lifecycle_state,
       pb.ulid AS b_venue_ulid,
       pb.name AS b_venue_name,
       to_char(ab.first_date, 'YYYY-MM-DD') AS b_first_date,
       to_char(ab.last_date, 'YYYY-MM-DD')  AS b_last_date,
       ab.occurrence_count                   AS b_occurrence_count,
       ab.first_local_start_time             AS b_first_local_start_time,
       ab.first_day_of_week                  AS b_first_day_of_week,
       to_char(ab.next_date, 'YYYY-MM-DD')   AS b_next_date,
       CASE WHEN btrim(COALESCE(eb.description, ''), E' \t\r\n') = '' THEN ''
            ELSE md5(btrim(eb.description, E' \t\r\n'))
       END AS b_description_fingerprint,
       left(btrim(COALESCE(eb.description, ''), E' \t\r\n'), 600) AS b_description_preview,
       COALESCE(length(btrim(eb.description, E' \t\r\n')) > 600, false) AS b_description_truncated,
       p.gap_bridged
  FROM paired p
  JOIN events ea ON ea.id = p.a_event_id
  JOIN places pa ON pa.id = ea.primary_venue_id
  JOIN events eb ON eb.id = p.b_event_id
  JOIN places pb ON pb.id = eb.primary_venue_id
  JOIN agg aa ON aa.event_id = p.a_event_id
  JOIN agg ab ON ab.event_id = p.b_event_id
 WHERE similarity(normalize_name(ea.name), normalize_name(eb.name)) >= 0.80
   -- Longer gaps need matching full description content to avoid linking
   -- different programmes that reuse a similar title and time slot.
   AND (NOT p.gap_bridged OR
        btrim(COALESCE(ea.description, ''), E' \t\r\n') =
        btrim(COALESCE(eb.description, ''), E' \t\r\n'))
`, params.WindowStart.Format("2006-01-02"), params.WindowEnd.Format("2006-01-02"), params.Now, params.VenueULID, sourceUUID, gapDays)
	if err != nil {
		return nil, fmt.Errorf("list series candidate pairs: %w", err)
	}
	defer rows.Close()

	var pairs []events.SeriesCandidatePair
	for rows.Next() {
		var a, b events.SeriesCandidateMember
		var aNextDate, bNextDate *string
		var gapBridged bool
		if err := rows.Scan(
			&a.ULID, &a.Name, &a.LifecycleState, &a.VenueULID, &a.VenueName,
			&a.StartDate, &a.LastDate, &a.OccurrenceCount, &a.FirstLocalStartTime, &a.FirstDayOfWeek, &aNextDate,
			&a.DescriptionFingerprint,
			&a.Description, &a.DescriptionTruncated,
			&b.ULID, &b.Name, &b.LifecycleState, &b.VenueULID, &b.VenueName,
			&b.StartDate, &b.LastDate, &b.OccurrenceCount, &b.FirstLocalStartTime, &b.FirstDayOfWeek, &bNextDate,
			&b.DescriptionFingerprint,
			&b.Description, &b.DescriptionTruncated,
			&gapBridged,
		); err != nil {
			return nil, fmt.Errorf("scan series candidate pair: %w", err)
		}
		a.NextOccurrenceDate = aNextDate
		b.NextOccurrenceDate = bNextDate
		pairs = append(pairs, events.SeriesCandidatePair{A: a, B: b, GapBridged: gapBridged})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate series candidate pairs: %w", err)
	}

	return pairs, nil
}

// ResolveSourceIdentifier resolves an admin-supplied provenance source
// identifier to its sources.id. Accepted forms are an exact source name or a
// UUID (the actual sources.id). sources.id is gen_random_uuid(), and sources has
// no ulid column. An existing UUID takes precedence over a UUID-shaped name.
// ULID-shaped input with no matching name is reported as not found.
//
// Source names are only unique per base_url (non-NULL) or globally when
// base_url is NULL, so a name can match more than one row. That is reported as
// events.ErrSourceAmbiguous rather than silently picking one.
func (r *EventRepository) ResolveSourceIdentifier(ctx context.Context, identifier string) (string, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return "", fmt.Errorf("%w: empty identifier; expected a source name or UUID", events.ErrSourceNotFound)
	}

	var uuidValue pgtype.UUID
	uuidParsed := false
	if parsed, err := uuid.Parse(identifier); err == nil {
		uuidValue = pgtype.UUID{Bytes: parsed, Valid: true}
		uuidParsed = true
	}

	rows, err := r.queryer().Query(ctx, `
SELECT id::text
  FROM sources
 WHERE id = $2::uuid
    OR (name = $1 AND NOT EXISTS (SELECT 1 FROM sources WHERE id = $2::uuid))
 ORDER BY id
`, identifier, uuidValue)
	if err != nil {
		return "", fmt.Errorf("resolve source identifier %q: %w", identifier, err)
	}
	defer rows.Close()

	var matches []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", fmt.Errorf("scan source identifier match: %w", err)
		}
		matches = append(matches, id)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("iterate source identifier matches: %w", err)
	}

	switch len(matches) {
	case 0:
		if !uuidParsed && ids.IsULID(identifier) {
			return "", fmt.Errorf("%w: %q looks like a ULID; expected a source name or UUID", events.ErrSourceNotFound, identifier)
		}
		return "", fmt.Errorf("%w: %q; expected a source name or UUID", events.ErrSourceNotFound, identifier)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("%w: %q matches %d sources; use the sources UUID", events.ErrSourceAmbiguous, identifier, len(matches))
	}
}

// DismissPendingReviewsByEventULIDs batch-dismisses all pending review queue entries
// for the given event ULIDs, setting their status to 'dismissed' and reviewer to reviewedBy.
// Returns the IDs of dismissed entries (may be empty if none were pending).
func (r *EventRepository) DismissPendingReviewsByEventULIDs(ctx context.Context, eventULIDs []string, reviewedBy string) ([]int, error) {
	queryer := r.queryer()

	rows, err := queryer.Query(ctx, `
UPDATE event_review_queue q
   SET status      = 'dismissed',
       reviewed_by = $2,
       reviewed_at = NOW()
  FROM events e
 WHERE e.id = q.event_id
   AND e.ulid = ANY($1)
   AND q.status = 'pending'
RETURNING q.id
`, eventULIDs, reviewedBy)
	if err != nil {
		return nil, fmt.Errorf("dismiss pending reviews by event ULIDs: %w", err)
	}
	defer rows.Close()

	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan dismissed review ID: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate dismissed review IDs: %w", err)
	}

	return ids, nil
}

// FindSimilarPlaces returns places with similar normalized names in the same locality/region.
// Uses pg_trgm similarity() against the normalized_name column, which has a GIN trgm index.
// Excludes places that have already been merged into another place.
func (r *EventRepository) FindSimilarPlaces(ctx context.Context, name string, locality string, region string, threshold float64) ([]events.SimilarPlaceCandidate, error) {
	queryer := r.queryer()

	rows, err := queryer.Query(ctx, `
SELECT id, ulid, name, similarity(normalized_name, normalize_name($1)) AS sim,
       street_address, address_locality, address_region, postal_code, url, telephone, email
  FROM places
 WHERE deleted_at IS NULL
   AND merged_into_id IS NULL
   AND COALESCE(address_locality, '') = COALESCE($2, '')
   AND COALESCE(address_region, '') = COALESCE($3, '')
   AND similarity(normalized_name, normalize_name($1)) >= $4
 ORDER BY sim DESC
 LIMIT 5
`, name, locality, region, threshold)
	if err != nil {
		return nil, fmt.Errorf("find similar places: %w", err)
	}
	defer rows.Close()

	var candidates []events.SimilarPlaceCandidate
	for rows.Next() {
		var c events.SimilarPlaceCandidate
		var street, loc, reg, postal, url, telephone, email pgtype.Text
		if err := rows.Scan(&c.ID, &c.ULID, &c.Name, &c.Similarity,
			&street, &loc, &reg, &postal, &url, &telephone, &email); err != nil {
			return nil, fmt.Errorf("scan similar place: %w", err)
		}
		if street.Valid {
			c.AddressStreet = &street.String
		}
		if loc.Valid {
			c.AddressLocality = &loc.String
		}
		if reg.Valid {
			c.AddressRegion = &reg.String
		}
		if postal.Valid {
			c.PostalCode = &postal.String
		}
		if url.Valid {
			c.URL = &url.String
		}
		if telephone.Valid {
			c.Telephone = &telephone.String
		}
		if email.Valid {
			c.Email = &email.String
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate similar places: %w", err)
	}

	return candidates, nil
}

// FindSimilarOrganizations returns organizations with similar normalized names in the same locality/region.
// Uses pg_trgm similarity() against the normalized_name column, which has a GIN trgm index.
// Excludes organizations that have already been merged into another organization.
func (r *EventRepository) FindSimilarOrganizations(ctx context.Context, name string, locality string, region string, threshold float64) ([]events.SimilarOrgCandidate, error) {
	queryer := r.queryer()

	rows, err := queryer.Query(ctx, `
SELECT id, ulid, name, similarity(normalized_name, normalize_name($1)) AS sim,
       address_locality, address_region, url, telephone, email
  FROM organizations
 WHERE deleted_at IS NULL
   AND merged_into_id IS NULL
   AND COALESCE(address_locality, '') = COALESCE($2, '')
   AND COALESCE(address_region, '') = COALESCE($3, '')
   AND similarity(normalized_name, normalize_name($1)) >= $4
 ORDER BY sim DESC
 LIMIT 5
`, name, locality, region, threshold)
	if err != nil {
		return nil, fmt.Errorf("find similar organizations: %w", err)
	}
	defer rows.Close()

	var candidates []events.SimilarOrgCandidate
	for rows.Next() {
		var c events.SimilarOrgCandidate
		var loc, reg, url, telephone, email pgtype.Text
		if err := rows.Scan(&c.ID, &c.ULID, &c.Name, &c.Similarity,
			&loc, &reg, &url, &telephone, &email); err != nil {
			return nil, fmt.Errorf("scan similar organization: %w", err)
		}
		if loc.Valid {
			c.AddressLocality = &loc.String
		}
		if reg.Valid {
			c.AddressRegion = &reg.String
		}
		if url.Valid {
			c.URL = &url.String
		}
		if telephone.Valid {
			c.Telephone = &telephone.String
		}
		if email.Valid {
			c.Email = &email.String
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate similar organizations: %w", err)
	}

	return candidates, nil
}

// MergePlaces merges a duplicate place into a primary place.
// Sets merged_into_id on the duplicate, reassigns all events pointing to the duplicate,
// fills empty fields on the primary from the duplicate, and soft-deletes the duplicate.
//
// Handles concurrent merge races gracefully:
//   - If the duplicate was already merged by another goroutine, follows the merge chain
//     and returns the canonical place ID (AlreadyMerged=true).
//   - If the primary was itself merged, follows that chain to find the real canonical.
//   - Uses FOR UPDATE SKIP LOCKED to prevent two goroutines from merging the same
//     duplicate simultaneously.
func (r *EventRepository) MergePlaces(ctx context.Context, duplicateID string, primaryID string) (*events.MergeResult, error) {
	if r.tx != nil {
		return r.mergePlacesTx(ctx, duplicateID, primaryID)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	txRepo := &EventRepository{pool: r.pool, tx: tx, logger: r.logger}

	result, err := txRepo.mergePlacesTx(ctx, duplicateID, primaryID)
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}
	return result, nil
}

// mergePlacesTx performs the place merge on the repository's current connection
// (pool or transaction). Identifier reassignment, deduplication, and re-election
// happen on the same connection so a failure rolls back the whole merge.
func (r *EventRepository) mergePlacesTx(ctx context.Context, duplicateID string, primaryID string) (*events.MergeResult, error) {
	queryer := r.queryer()

	// Step 1: Lock the duplicate row and check its current state.
	// FOR UPDATE SKIP LOCKED means if another tx already locked this row,
	// we skip it (get no rows) rather than blocking — we'll treat that as
	// "already being merged by someone else".
	var dupMergedInto *string
	var dupDeletedAt *string
	err := queryer.QueryRow(ctx, `
SELECT merged_into_id::text, deleted_at::text
  FROM places
 WHERE id = $1
   FOR UPDATE SKIP LOCKED
`, duplicateID).Scan(&dupMergedInto, &dupDeletedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			// Row is locked by another tx or doesn't exist.
			// Follow the merge chain to find where it ended up.
			canonicalID, resolveErr := r.resolveCanonicalPlace(ctx, duplicateID)
			if resolveErr != nil {
				return nil, fmt.Errorf("resolve place after skip lock: %w", resolveErr)
			}
			return &events.MergeResult{CanonicalID: canonicalID, AlreadyMerged: true}, nil
		}
		return nil, fmt.Errorf("lock duplicate place: %w", err)
	}

	// Step 2: If the duplicate is already merged, follow the chain.
	if dupMergedInto != nil {
		canonicalID, resolveErr := r.resolveCanonicalPlace(ctx, duplicateID)
		if resolveErr != nil {
			return nil, fmt.Errorf("resolve already-merged place: %w", resolveErr)
		}
		return &events.MergeResult{CanonicalID: canonicalID, AlreadyMerged: true}, nil
	}

	// Step 3: Check if the primary itself has been merged (follow chain).
	resolvedPrimaryID, err := r.resolveCanonicalPlace(ctx, primaryID)
	if err != nil {
		return nil, fmt.Errorf("resolve primary place: %w", err)
	}
	primaryID = resolvedPrimaryID

	// Step 4: Don't merge into self.
	if duplicateID == primaryID {
		return &events.MergeResult{CanonicalID: primaryID, AlreadyMerged: true}, nil
	}

	// Step 5: Proceed with the actual merge.
	// Fill gaps on the primary from the duplicate: only overwrite NULL/empty fields.
	// full_address and geo_point are generated columns and must not be set directly.
	_, err = queryer.Exec(ctx, `
UPDATE places p
   SET description              = COALESCE(NULLIF(p.description, ''),              d.description),
       street_address           = COALESCE(NULLIF(p.street_address, ''),           d.street_address),
       address_locality         = COALESCE(NULLIF(p.address_locality, ''),         d.address_locality),
       address_region           = COALESCE(NULLIF(p.address_region, ''),           d.address_region),
       postal_code              = COALESCE(NULLIF(p.postal_code, ''),              d.postal_code),
       address_country          = COALESCE(NULLIF(p.address_country, ''),          d.address_country),
       latitude                 = COALESCE(p.latitude,                             d.latitude),
       longitude                = COALESCE(p.longitude,                            d.longitude),
       telephone                = COALESCE(NULLIF(p.telephone, ''),                d.telephone),
       email                    = COALESCE(NULLIF(p.email, ''),                    d.email),
       url                      = COALESCE(NULLIF(p.url, ''),                      d.url),
       maximum_attendee_capacity = COALESCE(p.maximum_attendee_capacity,           d.maximum_attendee_capacity),
       venue_type               = COALESCE(NULLIF(p.venue_type, ''),               d.venue_type),
       accessibility_features   = CASE WHEN p.accessibility_features IS NULL OR array_length(p.accessibility_features, 1) IS NULL
                                       THEN d.accessibility_features
                                       ELSE p.accessibility_features END,
       updated_at               = NOW()
  FROM places d
 WHERE p.id = $2 AND d.id = $1
`, duplicateID, primaryID)
	if err != nil {
		return nil, fmt.Errorf("fill place gaps from duplicate: %w", err)
	}

	// Reassign all events from duplicate place to primary place
	_, err = queryer.Exec(ctx, `
UPDATE events SET primary_venue_id = $2
 WHERE primary_venue_id = $1
`, duplicateID, primaryID)
	if err != nil {
		return nil, fmt.Errorf("reassign events from duplicate place: %w", err)
	}

	// Reassign all occurrences from duplicate place to primary place
	_, err = queryer.Exec(ctx, `
UPDATE event_occurrences SET venue_id = $2
 WHERE venue_id = $1
`, duplicateID, primaryID)
	if err != nil {
		return nil, fmt.Errorf("reassign occurrences from duplicate place: %w", err)
	}

	// Mark the duplicate as merged and soft-delete it
	cmd, err := queryer.Exec(ctx, `
UPDATE places SET merged_into_id = $2, deleted_at = NOW(), deletion_reason = 'merged'
 WHERE id = $1 AND merged_into_id IS NULL
`, duplicateID, primaryID)
	if err != nil {
		return nil, fmt.Errorf("merge place: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		// Another goroutine merged it between our check and this UPDATE.
		// Follow the chain to find the canonical place.
		canonicalID, resolveErr := r.resolveCanonicalPlace(ctx, duplicateID)
		if resolveErr != nil {
			return nil, fmt.Errorf("resolve place after concurrent merge: %w", resolveErr)
		}
		return &events.MergeResult{CanonicalID: canonicalID, AlreadyMerged: true}, nil
	}

	// Reassign the duplicate's entity identifiers onto the survivor, dedupe
	// collisions, and re-elect exactly one primary per (survivor, authority).
	if err := r.mergePlaceIdentifiers(ctx, duplicateID, primaryID); err != nil {
		return nil, err
	}

	return &events.MergeResult{CanonicalID: primaryID, AlreadyMerged: false}, nil
}

// MergeOrganizations merges a duplicate organization into a primary organization.
// Sets merged_into_id on the duplicate, reassigns all events pointing to the duplicate,
// fills empty fields on the primary from the duplicate, and soft-deletes the duplicate.
//
// Handles concurrent merge races gracefully (same pattern as MergePlaces).
func (r *EventRepository) MergeOrganizations(ctx context.Context, duplicateID string, primaryID string) (*events.MergeResult, error) {
	if r.tx != nil {
		return r.mergeOrganizationsTx(ctx, duplicateID, primaryID)
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	txRepo := &EventRepository{pool: r.pool, tx: tx, logger: r.logger}

	result, err := txRepo.mergeOrganizationsTx(ctx, duplicateID, primaryID)
	if err != nil {
		_ = tx.Rollback(ctx)
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}
	return result, nil
}

// mergeOrganizationsTx performs the organization merge on the repository's current
// connection (pool or transaction). Identifier reassignment, deduplication, and
// re-election happen on the same connection so a failure rolls back the whole merge.
func (r *EventRepository) mergeOrganizationsTx(ctx context.Context, duplicateID string, primaryID string) (*events.MergeResult, error) {
	queryer := r.queryer()

	// Step 1: Lock the duplicate row and check its current state.
	var dupMergedInto *string
	var dupDeletedAt *string
	err := queryer.QueryRow(ctx, `
SELECT merged_into_id::text, deleted_at::text
  FROM organizations
 WHERE id = $1
   FOR UPDATE SKIP LOCKED
`, duplicateID).Scan(&dupMergedInto, &dupDeletedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			canonicalID, resolveErr := r.resolveCanonicalOrg(ctx, duplicateID)
			if resolveErr != nil {
				return nil, fmt.Errorf("resolve org after skip lock: %w", resolveErr)
			}
			return &events.MergeResult{CanonicalID: canonicalID, AlreadyMerged: true}, nil
		}
		return nil, fmt.Errorf("lock duplicate organization: %w", err)
	}

	// Step 2: If the duplicate is already merged, follow the chain.
	if dupMergedInto != nil {
		canonicalID, resolveErr := r.resolveCanonicalOrg(ctx, duplicateID)
		if resolveErr != nil {
			return nil, fmt.Errorf("resolve already-merged org: %w", resolveErr)
		}
		return &events.MergeResult{CanonicalID: canonicalID, AlreadyMerged: true}, nil
	}

	// Step 3: Check if the primary itself has been merged (follow chain).
	resolvedPrimaryID, err := r.resolveCanonicalOrg(ctx, primaryID)
	if err != nil {
		return nil, fmt.Errorf("resolve primary org: %w", err)
	}
	primaryID = resolvedPrimaryID

	// Step 4: Don't merge into self.
	if duplicateID == primaryID {
		return &events.MergeResult{CanonicalID: primaryID, AlreadyMerged: true}, nil
	}

	// Step 5: Proceed with the actual merge.
	// Fill gaps on the primary from the duplicate: only overwrite NULL/empty fields.
	_, err = queryer.Exec(ctx, `
UPDATE organizations p
   SET legal_name         = COALESCE(NULLIF(p.legal_name, ''),         d.legal_name),
       alternate_name     = COALESCE(NULLIF(p.alternate_name, ''),     d.alternate_name),
       description        = COALESCE(NULLIF(p.description, ''),        d.description),
       email              = COALESCE(NULLIF(p.email, ''),              d.email),
       telephone          = COALESCE(NULLIF(p.telephone, ''),          d.telephone),
       url                = COALESCE(NULLIF(p.url, ''),                d.url),
       street_address     = COALESCE(NULLIF(p.street_address, ''),     d.street_address),
       address_locality   = COALESCE(NULLIF(p.address_locality, ''),   d.address_locality),
       address_region     = COALESCE(NULLIF(p.address_region, ''),     d.address_region),
       postal_code        = COALESCE(NULLIF(p.postal_code, ''),        d.postal_code),
       address_country    = COALESCE(NULLIF(p.address_country, ''),    d.address_country),
       organization_type  = COALESCE(NULLIF(p.organization_type, ''),  d.organization_type),
       founding_date      = COALESCE(p.founding_date,                  d.founding_date),
       updated_at         = NOW()
  FROM organizations d
 WHERE p.id = $2 AND d.id = $1
`, duplicateID, primaryID)
	if err != nil {
		return nil, fmt.Errorf("fill organization gaps from duplicate: %w", err)
	}

	// Reassign all events from duplicate org to primary org
	_, err = queryer.Exec(ctx, `
UPDATE events SET organizer_id = $2
 WHERE organizer_id = $1
`, duplicateID, primaryID)
	if err != nil {
		return nil, fmt.Errorf("reassign events from duplicate organization: %w", err)
	}

	// Mark the duplicate as merged and soft-delete it
	cmd, err := queryer.Exec(ctx, `
UPDATE organizations SET merged_into_id = $2, deleted_at = NOW(), deletion_reason = 'merged'
 WHERE id = $1 AND merged_into_id IS NULL
`, duplicateID, primaryID)
	if err != nil {
		return nil, fmt.Errorf("merge organization: %w", err)
	}
	if cmd.RowsAffected() == 0 {
		canonicalID, resolveErr := r.resolveCanonicalOrg(ctx, duplicateID)
		if resolveErr != nil {
			return nil, fmt.Errorf("resolve org after concurrent merge: %w", resolveErr)
		}
		return &events.MergeResult{CanonicalID: canonicalID, AlreadyMerged: true}, nil
	}

	// Reassign the duplicate's entity identifiers onto the survivor, dedupe
	// collisions, and re-elect exactly one primary per (survivor, authority).
	if err := r.mergeOrganizationIdentifiers(ctx, duplicateID, primaryID); err != nil {
		return nil, err
	}

	return &events.MergeResult{CanonicalID: primaryID, AlreadyMerged: false}, nil
}

// resolveCanonicalPlace follows the merged_into_id chain to find the ultimate
// canonical place. Limits to 10 hops to prevent infinite loops from corrupt data.
func (r *EventRepository) resolveCanonicalPlace(ctx context.Context, placeID string) (string, error) {
	queryer := r.queryer()
	currentID := placeID
	const maxHops = 10

	for i := 0; i < maxHops; i++ {
		var mergedInto *string
		err := queryer.QueryRow(ctx, `
SELECT merged_into_id::text FROM places WHERE id = $1
`, currentID).Scan(&mergedInto)
		if err != nil {
			if err == pgx.ErrNoRows {
				return currentID, nil // place doesn't exist, return last known ID
			}
			return "", fmt.Errorf("resolve canonical place at hop %d: %w", i, err)
		}
		if mergedInto == nil {
			return currentID, nil // found the canonical (not merged)
		}
		currentID = *mergedInto
	}

	return currentID, nil // max hops reached, return best guess
}

// resolveCanonicalOrg follows the merged_into_id chain to find the ultimate
// canonical organization. Limits to 10 hops to prevent infinite loops.
func (r *EventRepository) resolveCanonicalOrg(ctx context.Context, orgID string) (string, error) {
	queryer := r.queryer()
	currentID := orgID
	const maxHops = 10

	for i := 0; i < maxHops; i++ {
		var mergedInto *string
		err := queryer.QueryRow(ctx, `
SELECT merged_into_id::text FROM organizations WHERE id = $1
`, currentID).Scan(&mergedInto)
		if err != nil {
			if err == pgx.ErrNoRows {
				return currentID, nil
			}
			return "", fmt.Errorf("resolve canonical org at hop %d: %w", i, err)
		}
		if mergedInto == nil {
			return currentID, nil
		}
		currentID = *mergedInto
	}

	return currentID, nil
}

// mergePlaceIdentifiers reassigns the duplicate place's entity identifiers onto the
// survivor and re-elects a primary, resolving the internal UUIDs to ULIDs first.
func (r *EventRepository) mergePlaceIdentifiers(ctx context.Context, duplicateID, primaryID string) error {
	queryer := r.queryer()

	var dupULID string
	err := queryer.QueryRow(ctx, `SELECT ulid FROM places WHERE id = $1`, duplicateID).Scan(&dupULID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil // duplicate no longer exists; nothing to reassign
		}
		return fmt.Errorf("resolve duplicate place ULID: %w", err)
	}
	var primaryULID string
	err = queryer.QueryRow(ctx, `SELECT ulid FROM places WHERE id = $1`, primaryID).Scan(&primaryULID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil
		}
		return fmt.Errorf("resolve primary place ULID: %w", err)
	}

	return r.mergeEntityIdentifiers(ctx, "place", dupULID, primaryULID)
}

// mergeOrganizationIdentifiers reassigns the duplicate organization's entity identifiers
// onto the survivor and re-elects a primary, resolving the internal UUIDs to ULIDs first.
func (r *EventRepository) mergeOrganizationIdentifiers(ctx context.Context, duplicateID, primaryID string) error {
	queryer := r.queryer()

	var dupULID string
	err := queryer.QueryRow(ctx, `SELECT ulid FROM organizations WHERE id = $1`, duplicateID).Scan(&dupULID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil
		}
		return fmt.Errorf("resolve duplicate organization ULID: %w", err)
	}
	var primaryULID string
	err = queryer.QueryRow(ctx, `SELECT ulid FROM organizations WHERE id = $1`, primaryID).Scan(&primaryULID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil
		}
		return fmt.Errorf("resolve primary organization ULID: %w", err)
	}

	return r.mergeEntityIdentifiers(ctx, "organization", dupULID, primaryULID)
}

// mergeEntityIdentifiers moves all of the duplicate's entity identifiers onto the
// survivor, dedupes collisions, and re-elects exactly one primary per
// (survivor, authority). Must run inside the merge transaction.
//
// Collision handling: two rows that share (entity_type, authority_code, identifier_uri)
// after the move are folded into a single survivor row — the better-ranked attributes
// win and metadata is merged non-destructively — and the duplicate's redundant row is
// deleted. Re-election reuses the canonical rank (identityrank.ElectPrimary) and the
// same DemotePrimaryAndSupersede/SetPrimary primitives as RecordObservation, so
// supersession provenance on the survivor is preserved rather than wiped.
func (r *EventRepository) mergeEntityIdentifiers(ctx context.Context, entityType, duplicateULID, survivorULID string) error {
	queryer := r.queryer()
	q := &Queries{db: queryer}

	dupRows, err := q.ListEntityIdentifiersForUpdate(ctx, ListEntityIdentifiersForUpdateParams{
		EntityType: entityType,
		EntityID:   duplicateULID,
	})
	if err != nil {
		return fmt.Errorf("load duplicate identifiers: %w", err)
	}
	// If the duplicate has no identifiers there is nothing to move, dedupe, or
	// re-elect — leave the survivor's primaries and supersession provenance untouched.
	if len(dupRows) == 0 {
		return nil
	}

	survRows, err := q.ListEntityIdentifiersForUpdate(ctx, ListEntityIdentifiersForUpdateParams{
		EntityType: entityType,
		EntityID:   survivorULID,
	})
	if err != nil {
		return fmt.Errorf("load survivor identifiers: %w", err)
	}

	survByKey := make(map[string]ListEntityIdentifiersForUpdateRow, len(survRows))
	for _, row := range survRows {
		survByKey[row.AuthorityCode+"\x00"+row.IdentifierUri] = row
	}

	// Fold colliding rows into the survivor (and delete the duplicate's row), or
	// reassign non-colliding rows onto the survivor (demoting them so the reassignment
	// cannot momentarily create two primaries for one authority).
	for _, d := range dupRows {
		key := d.AuthorityCode + "\x00" + d.IdentifierUri
		if s, ok := survByKey[key]; ok {
			if err := r.foldCollidingIdentifier(ctx, queryer, s, d); err != nil {
				return err
			}
		} else if err := r.reassignIdentifier(ctx, queryer, survivorULID, d); err != nil {
			return err
		}
	}

	return r.reelectEntityIdentifiers(ctx, q, entityType, survivorULID)
}

// foldCollidingIdentifier folds the duplicate's rank attributes into the survivor row
// when the duplicate outranks it, merges metadata non-destructively, and deletes the
// duplicate's row (clearing any superseded_by_id references into it first).
func (r *EventRepository) foldCollidingIdentifier(ctx context.Context, queryer queryer, s, d ListEntityIdentifiersForUpdateRow) error {
	dOutranks := identityrank.Outranks(identifierRowToObservation(d), identifierRowToObservation(s))

	_, err := queryer.Exec(ctx, `
UPDATE entity_identifiers s
   SET reconciliation_method = CASE WHEN $3 THEN d.reconciliation_method ELSE s.reconciliation_method END,
       source               = CASE WHEN $3 THEN d.source ELSE s.source END,
       observed_at          = CASE WHEN $3 THEN d.observed_at ELSE s.observed_at END,
       confidence           = CASE WHEN $3 THEN d.confidence ELSE s.confidence END,
       metadata             = COALESCE(s.metadata, '{}'::jsonb) || COALESCE(d.metadata, '{}'::jsonb),
       updated_at           = now()
  FROM entity_identifiers d
 WHERE s.id = $1 AND d.id = $2
`, s.ID, d.ID, dOutranks)
	if err != nil {
		return fmt.Errorf("fold colliding identifier: %w", err)
	}

	if _, err := queryer.Exec(ctx, `
UPDATE entity_identifiers SET superseded_by_id = NULL, updated_at = now()
 WHERE superseded_by_id = $1
`, d.ID); err != nil {
		return fmt.Errorf("clear superseded references before dedupe: %w", err)
	}

	if _, err := queryer.Exec(ctx, `DELETE FROM entity_identifiers WHERE id = $1`, d.ID); err != nil {
		return fmt.Errorf("delete colliding identifier: %w", err)
	}
	return nil
}

// reassignIdentifier moves a non-colliding duplicate identifier onto the survivor,
// demoting it so the reassignment cannot create two primaries for one authority.
func (r *EventRepository) reassignIdentifier(ctx context.Context, queryer queryer, survivorULID string, d ListEntityIdentifiersForUpdateRow) error {
	_, err := queryer.Exec(ctx, `
UPDATE entity_identifiers
   SET entity_id = $1, is_primary = false, superseded_by_id = NULL, updated_at = now()
 WHERE id = $2
`, survivorULID, d.ID)
	if err != nil {
		return fmt.Errorf("reassign identifier %d: %w", d.ID, err)
	}
	return nil
}

// reelectEntityIdentifiers re-elects exactly one primary per (survivor, authority)
// using the canonical rank. It mirrors RecordObservation's DemotePrimaryAndSupersede
// then SetPrimary sequence so demoted rows record their superseding winner.
func (r *EventRepository) reelectEntityIdentifiers(ctx context.Context, q *Queries, entityType, survivorULID string) error {
	rows, err := q.ListEntityIdentifiersForUpdate(ctx, ListEntityIdentifiersForUpdateParams{
		EntityType: entityType,
		EntityID:   survivorULID,
	})
	if err != nil {
		return fmt.Errorf("load survivor identifiers for re-election: %w", err)
	}

	byAuthority := make(map[string][]identityrank.IdentifierObservation)
	for _, row := range rows {
		obs := identifierRowToObservation(row)
		byAuthority[row.AuthorityCode] = append(byAuthority[row.AuthorityCode], obs)
	}

	for authority, group := range byAuthority {
		winner, ok := identityrank.ElectPrimary(group)
		if !ok {
			continue
		}
		if err := q.DemotePrimaryAndSupersede(ctx, DemotePrimaryAndSupersedeParams{
			WinnerID:      pgtype.Int4{Int32: winner.ID, Valid: true},
			EntityType:    entityType,
			EntityID:      survivorULID,
			AuthorityCode: authority,
		}); err != nil {
			return fmt.Errorf("demote primary for authority %s: %w", authority, err)
		}
		if err := q.SetPrimary(ctx, winner.ID); err != nil {
			return fmt.Errorf("set primary for authority %s: %w", authority, err)
		}
	}
	return nil
}

// identifierRowToObservation converts a ListEntityIdentifiersForUpdateRow into a
// rank.IdentifierObservation for the shared election logic.
func identifierRowToObservation(row ListEntityIdentifiersForUpdateRow) identityrank.IdentifierObservation {
	return identityrank.IdentifierObservation{
		ID:         row.ID,
		Authority:  row.AuthorityCode,
		URI:        row.IdentifierUri,
		Method:     row.ReconciliationMethod,
		Confidence: observationConfidence(row.Confidence),
		ObservedAt: row.ObservedAt.Time,
		TrustLevel: row.TrustLevel,
		Priority:   row.PriorityOrder,
		IsPrimary:  row.IsPrimary,
		Source:     row.Source.String,
	}
}

// observationConfidence converts a pgtype.Numeric confidence to float64 (0 when invalid/NULL).
func observationConfidence(n pgtype.Numeric) float64 {
	f, err := n.Float64Value()
	if err != nil || !f.Valid {
		return 0
	}
	return f.Float64
}

// CreatePlaceTombstone writes a place_tombstones row for a soft-deleted place.
func (r *EventRepository) CreatePlaceTombstone(ctx context.Context, params events.PlaceTombstoneCreateParams) error {
	queries := Queries{db: r.queryer()}

	var placeIDUUID pgtype.UUID
	if err := placeIDUUID.Scan(params.PlaceID); err != nil {
		return fmt.Errorf("invalid place ID: %w", err)
	}

	var supersededBy pgtype.Text
	if params.SupersededBy != nil {
		supersededBy = pgtype.Text{String: *params.SupersededBy, Valid: true}
	}

	err := queries.CreatePlaceTombstone(ctx, CreatePlaceTombstoneParams{
		PlaceID:         placeIDUUID,
		PlaceUri:        params.PlaceURI,
		DeletedAt:       pgtype.Timestamptz{Time: params.DeletedAt, Valid: true},
		DeletionReason:  pgtype.Text{String: params.Reason, Valid: params.Reason != ""},
		SupersededByUri: supersededBy,
		Payload:         params.Payload,
	})
	if err != nil {
		return fmt.Errorf("create place tombstone: %w", err)
	}

	return nil
}

// CreateOrganizationTombstone writes an organization_tombstones row for a soft-deleted org.
func (r *EventRepository) CreateOrganizationTombstone(ctx context.Context, params events.OrganizationTombstoneCreateParams) error {
	queries := Queries{db: r.queryer()}

	var orgIDUUID pgtype.UUID
	if err := orgIDUUID.Scan(params.OrgID); err != nil {
		return fmt.Errorf("invalid organization ID: %w", err)
	}

	var supersededBy pgtype.Text
	if params.SupersededBy != nil {
		supersededBy = pgtype.Text{String: *params.SupersededBy, Valid: true}
	}

	err := queries.CreateOrganizationTombstone(ctx, CreateOrganizationTombstoneParams{
		OrganizationID:  orgIDUUID,
		OrganizationUri: params.OrgURI,
		DeletedAt:       pgtype.Timestamptz{Time: params.DeletedAt, Valid: true},
		DeletionReason:  pgtype.Text{String: params.Reason, Valid: params.Reason != ""},
		SupersededByUri: supersededBy,
		Payload:         params.Payload,
	})
	if err != nil {
		return fmt.Errorf("create organization tombstone: %w", err)
	}

	return nil
}

// InsertNotDuplicate records that two events are confirmed as NOT duplicates.
// The pair is stored with canonical ordering (LEAST/GREATEST) so that (A,B) and (B,A) are equivalent.
func (r *EventRepository) InsertNotDuplicate(ctx context.Context, eventIDa string, eventIDb string, createdBy string) error {
	queries := Queries{db: r.queryer()}
	return queries.InsertNotDuplicate(ctx, InsertNotDuplicateParams{
		EventIDA:  eventIDa,
		EventIDB:  eventIDb,
		CreatedBy: pgtype.Text{String: createdBy, Valid: createdBy != ""},
	})
}

// IsNotDuplicate checks if a pair of events has been marked as not-duplicates.
func (r *EventRepository) IsNotDuplicate(ctx context.Context, eventIDa string, eventIDb string) (bool, error) {
	queries := Queries{db: r.queryer()}
	return queries.IsNotDuplicate(ctx, IsNotDuplicateParams{
		EventIDA: eventIDa,
		EventIDB: eventIDb,
	})
}

// UpdateOccurrenceDates updates the start_time, end_time, and is_all_day of all
// occurrences for an event. Used by the FixReview workflow to correct occurrence
// dates during admin review.
//
// Whole-event by design: a single (start, end, is_all_day) triple is only
// meaningful for an event that has exactly one occurrence (where the event's own
// dates ARE that row's dates). Callers MUST enforce that restriction; use
// UpdateOccurrenceDatesByOccurrenceID for anything else.
func (r *EventRepository) UpdateOccurrenceDates(ctx context.Context, eventULID string, startTime time.Time, endTime *time.Time, isAllDay bool) error {
	queries := Queries{db: r.queryer()}

	params := UpdateOccurrenceDatesByEventULIDParams{
		EventUlid: eventULID,
		StartTime: pgtype.Timestamptz{Time: startTime, Valid: true},
		IsAllDay:  isAllDay,
	}
	if endTime != nil {
		params.EndTime = pgtype.Timestamptz{Time: *endTime, Valid: true}
	}

	err := queries.UpdateOccurrenceDatesByEventULID(ctx, params)
	if err != nil {
		return fmt.Errorf("update occurrence dates: %w", err)
	}
	return nil
}

// UpdateOccurrenceDatesByOccurrenceID updates the start_time, end_time and
// is_all_day of a single occurrence row (identified by its UUID) on the event
// identified by ULID.
//
// Per-row variant of UpdateOccurrenceDates: the review fix/approve path corrects
// the event's own dates, which mirror occurrences[0], and must leave every
// sibling series row untouched.
func (r *EventRepository) UpdateOccurrenceDatesByOccurrenceID(ctx context.Context, eventULID string, occurrenceID string, startTime time.Time, endTime *time.Time, isAllDay bool) error {
	queries := Queries{db: r.queryer()}

	var params UpdateOccurrenceDatesByOccurrenceIDParams
	if err := params.OccurrenceID.Scan(occurrenceID); err != nil {
		return fmt.Errorf("invalid occurrence ID: %w", err)
	}
	params.EventUlid = eventULID
	params.StartTime = pgtype.Timestamptz{Time: startTime, Valid: true}
	params.IsAllDay = isAllDay
	if endTime != nil {
		params.EndTime = pgtype.Timestamptz{Time: *endTime, Valid: true}
	}

	if err := queries.UpdateOccurrenceDatesByOccurrenceID(ctx, params); err != nil {
		return fmt.Errorf("update occurrence dates: %w", err)
	}
	return nil
}

// DeleteOccurrencesByEventULID removes all occurrence rows for an event identified by ULID.
// Used after absorbing an occurrence into a target series to clean up orphaned rows
// on the soft-deleted source event (soft-delete does not trigger ON DELETE CASCADE).
func (r *EventRepository) DeleteOccurrencesByEventULID(ctx context.Context, eventULID string) error {
	queries := Queries{db: r.queryer()}
	err := queries.DeleteOccurrencesByEventULID(ctx, eventULID)
	if err != nil {
		return fmt.Errorf("delete occurrences by event ULID: %w", err)
	}
	return nil
}

// UpdateEvent updates an event by ULID with the provided parameters
func (r *EventRepository) UpdateEvent(ctx context.Context, ulid string, params events.UpdateEventParams) (*events.Event, error) {
	if params.DedupHash != nil && r.tx == nil {
		txRepo, tx, err := r.BeginTx(ctx)
		if err != nil {
			return nil, mapDBContention(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		event, err := txRepo.UpdateEvent(ctx, ulid, params)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, mapDBContention(fmt.Errorf("commit event hash rewrite: %w", err))
		}
		return event, nil
	}

	queries := Queries{db: r.queryer()}

	// Build update parameters for SQLc
	updateParams := UpdateEventParams{
		Ulid: ulid,
	}

	if params.Name != nil {
		updateParams.Name = pgtype.Text{String: *params.Name, Valid: true}
	}
	if params.Description != nil {
		updateParams.Description = pgtype.Text{String: *params.Description, Valid: true}
	}
	if params.LifecycleState != nil {
		updateParams.LifecycleState = pgtype.Text{String: *params.LifecycleState, Valid: true}
	}
	if params.ImageURL != nil {
		updateParams.ImageUrl = pgtype.Text{String: *params.ImageURL, Valid: true}
	}
	if params.PublicURL != nil {
		updateParams.PublicUrl = pgtype.Text{String: *params.PublicURL, Valid: true}
	}
	if params.EventDomain != nil {
		updateParams.EventDomain = pgtype.Text{String: *params.EventDomain, Valid: true}
	}
	if len(params.Keywords) > 0 {
		updateParams.Keywords = params.Keywords
	}
	if params.DedupHash != nil {
		updateParams.DedupHash = pgtype.Text{String: *params.DedupHash, Valid: true}
	}

	if params.PublishedVenueID != nil {
		if err := updateParams.PublishedVenueID.Scan(*params.PublishedVenueID); err != nil {
			return nil, fmt.Errorf("invalid public venue ID: %w", err)
		}
	}

	if len(params.Attributions) > 0 {
		attributions, err := json.Marshal(params.Attributions)
		if err != nil {
			return nil, fmt.Errorf("encode event licence attributions: %w", err)
		}
		updateParams.Attributions = attributions
	}

	row, err := queries.UpdateEvent(ctx, updateParams)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, mapDBContention(fmt.Errorf("update event: %w", err))
	}
	if params.DedupHash != nil {
		err := queries.RefreshPendingReviewDedupHash(ctx, RefreshPendingReviewDedupHashParams{
			EventID:   row.ID,
			DedupHash: row.DedupHash,
		})
		if err != nil {
			return nil, mapDBContention(fmt.Errorf("refresh pending review dedup hash: %w", err))
		}
	}

	// Map back to domain Event (convert pgtype values to native Go types)
	var eventID string
	_ = row.ID.Scan(&eventID)

	event := &events.Event{
		ID:             eventID,
		ULID:           row.Ulid,
		Name:           row.Name,
		Description:    row.Description.String,
		LifecycleState: row.LifecycleState,
		EventDomain:    row.EventDomain.String,
		ImageURL:       row.ImageUrl.String,
		PublicURL:      row.PublicUrl.String,
		Synthetic:      row.Synthetic,
		Keywords:       row.Keywords,
		DedupHash:      row.DedupHash.String,
		CreatedAt:      row.CreatedAt.Time,
		UpdatedAt:      row.UpdatedAt.Time,
		LicenseURL:     row.LicenseUrl,
		LicenseStatus:  row.LicenseStatus,
	}
	if err := json.Unmarshal(row.LicenseAttributions, &event.Attributions); err != nil {
		return nil, fmt.Errorf("decode event licence attributions: %w", err)
	}

	return event, nil
}

// SoftDeleteEvent marks an event as deleted
func (r *EventRepository) SoftDeleteEvent(ctx context.Context, ulid string, reason string) error {
	queries := Queries{db: r.queryer()}

	err := queries.SoftDeleteEvent(ctx, SoftDeleteEventParams{
		Ulid:           ulid,
		DeletionReason: pgtype.Text{String: reason, Valid: reason != ""},
	})
	if err != nil {
		if err == pgx.ErrNoRows {
			return events.ErrNotFound
		}
		return mapDBContention(fmt.Errorf("soft delete event: %w", err))
	}

	return nil
}

// MergeEvents merges a duplicate event into a primary event.
// Implements transitive chain resolution: if the primary event has itself been
// merged into another event, follows the chain to find the final canonical event
// and merges into that instead. Also flattens any existing chains pointing to
// intermediate targets. This prevents stale merged_into_id references.
func (r *EventRepository) MergeEvents(ctx context.Context, duplicateULID string, primaryULID string) error {
	queryer := r.queryer()
	queries := Queries{db: queryer}

	// Resolve the primary ULID to the final canonical event in case the
	// primary itself was previously merged (transitive chain resolution).
	canonicalULID, err := queries.ResolveCanonicalEventULID(ctx, primaryULID)
	if err != nil {
		return fmt.Errorf("resolve canonical event for %s: %w", primaryULID, err)
	}

	// Log if we followed a chain (the target was already merged)
	if canonicalULID != primaryULID {
		r.logger.Warn().
			Str("original_target", primaryULID).
			Str("canonical_target", canonicalULID).
			Str("duplicate", duplicateULID).
			Msg("merge target was itself merged; resolved transitive chain")
	}

	// Verify the canonical event exists and is not deleted
	var exists bool
	err = queryer.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM events WHERE ulid = $1 AND deleted_at IS NULL)`,
		canonicalULID,
	).Scan(&exists)
	if err != nil {
		return fmt.Errorf("verify canonical event: %w", err)
	}
	if !exists {
		return fmt.Errorf("canonical event %s not found or deleted: %w", canonicalULID, events.ErrNotFound)
	}

	// Flatten existing chains: re-point any events whose merged_into_id
	// points to the original primary (now an intermediate) to the canonical target.
	if canonicalULID != primaryULID {
		err = queries.UpdateMergedIntoChain(ctx, UpdateMergedIntoChainParams{
			Ulid:   primaryULID,
			Ulid_2: canonicalULID,
		})
		if err != nil {
			return fmt.Errorf("flatten merge chain from %s to %s: %w", primaryULID, canonicalULID, err)
		}
	}

	// Merge duplicate into the canonical primary
	err = queries.MergeEventIntoDuplicate(ctx, MergeEventIntoDuplicateParams{
		Ulid:   duplicateULID,
		Ulid_2: canonicalULID,
	})
	if err != nil {
		if err == pgx.ErrNoRows {
			return events.ErrNotFound
		}
		return fmt.Errorf("merge events: %w", err)
	}

	// Flatten chains from the duplicate: re-point any events whose merged_into_id
	// pointed to the duplicate (e.g., A→B when B is being merged into C) to the
	// canonical target (A→C). This prevents stale transitive chains.
	err = queries.UpdateMergedIntoChain(ctx, UpdateMergedIntoChainParams{
		Ulid:   duplicateULID,
		Ulid_2: canonicalULID,
	})
	if err != nil {
		return fmt.Errorf("flatten duplicate merge chain from %s to %s: %w", duplicateULID, canonicalULID, err)
	}

	return nil
}

// CreateTombstone creates a tombstone record for a deleted event
func (r *EventRepository) CreateTombstone(ctx context.Context, params events.TombstoneCreateParams) error {
	queries := Queries{db: r.queryer()}

	var eventIDUUID pgtype.UUID
	if err := eventIDUUID.Scan(params.EventID); err != nil {
		return fmt.Errorf("invalid event ID: %w", err)
	}

	var supersededBy pgtype.Text
	if params.SupersededBy != nil {
		supersededBy = pgtype.Text{String: *params.SupersededBy, Valid: true}
	}

	err := queries.CreateEventTombstone(ctx, CreateEventTombstoneParams{
		EventID:         eventIDUUID,
		EventUri:        params.EventURI,
		DeletedAt:       pgtype.Timestamptz{Time: params.DeletedAt, Valid: true},
		DeletionReason:  pgtype.Text{String: params.Reason, Valid: params.Reason != ""},
		SupersededByUri: supersededBy,
		Payload:         params.Payload,
	})
	if err != nil {
		return fmt.Errorf("create tombstone: %w", err)
	}

	return nil
}

// GetTombstoneByEventID retrieves the tombstone for a deleted event by UUID
func (r *EventRepository) GetTombstoneByEventID(ctx context.Context, eventID string) (*events.Tombstone, error) {
	queries := Queries{db: r.queryer()}

	var eventIDUUID pgtype.UUID
	if err := eventIDUUID.Scan(eventID); err != nil {
		return nil, fmt.Errorf("invalid event ID: %w", err)
	}

	row, err := queries.GetEventTombstoneByEventID(ctx, eventIDUUID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("get tombstone: %w", err)
	}

	var supersededBy *string
	if row.SupersededByUri.Valid {
		supersededBy = &row.SupersededByUri.String
	}

	tombstone := &events.Tombstone{
		ID:           row.ID.String(),
		EventID:      eventID,
		EventURI:     row.EventUri,
		DeletedAt:    row.DeletedAt.Time,
		Reason:       row.DeletionReason.String,
		SupersededBy: supersededBy,
		Payload:      row.Payload,
	}

	return tombstone, nil
}

// GetTombstoneByEventULID retrieves the tombstone for a deleted event by ULID
func (r *EventRepository) GetTombstoneByEventULID(ctx context.Context, eventULID string) (*events.Tombstone, error) {
	queries := Queries{db: r.queryer()}

	row, err := queries.GetEventTombstoneByEventULID(ctx, eventULID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("get tombstone by ulid: %w", err)
	}

	return tombstoneFromRow(row), nil
}

// GetPublicTombstoneByEventULID retrieves the tombstone for a deleted event by
// ULID only when events.first_published_at shows the event was public at some
// point before deletion. Never-public events return ErrNotFound, so anonymous
// surfaces cannot use a 410 response to confirm their existence.
func (r *EventRepository) GetPublicTombstoneByEventULID(ctx context.Context, eventULID string) (*events.Tombstone, error) {
	queries := Queries{db: r.queryer()}

	row, err := queries.GetPublicEventTombstoneByEventULID(ctx, eventULID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("get public tombstone by ulid: %w", err)
	}

	return tombstoneFromRow(row), nil
}

// tombstoneFromRow maps a generated event_tombstones row to the domain type.
func tombstoneFromRow(row EventTombstone) *events.Tombstone {
	var supersededBy *string
	if row.SupersededByUri.Valid {
		supersededBy = &row.SupersededByUri.String
	}

	return &events.Tombstone{
		ID:           row.ID.String(),
		EventID:      row.EventID.String(),
		EventURI:     row.EventUri,
		DeletedAt:    row.DeletedAt.Time,
		Reason:       row.DeletionReason.String,
		SupersededBy: supersededBy,
		Payload:      row.Payload,
	}
}

// FindReviewByDedup finds an existing review by deduplication keys
func (r *EventRepository) FindReviewByDedup(ctx context.Context, sourceID *string, externalID *string, dedupHash *string, synthetic bool) (*events.ReviewQueueEntry, error) {
	queries := Queries{db: r.queryer()}

	params := FindReviewByDedupParams{Synthetic: synthetic}
	if sourceID != nil {
		params.SourceID = pgtype.Text{String: *sourceID, Valid: true}
	}
	if externalID != nil {
		params.SourceExternalID = pgtype.Text{String: *externalID, Valid: true}
	}
	if dedupHash != nil {
		params.DedupHash = pgtype.Text{String: *dedupHash, Valid: true}
	}

	row, err := queries.FindReviewByDedup(ctx, params)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("find review by dedup: %w", err)
	}

	return convertFindReviewByDedupRow(row), nil
}

// reviewQueueRowFields defines the common interface for review queue row types.
// All SQLc-generated row types (FindReviewByDedupRow, ListReviewQueueRow, GetReviewQueueEntryRow)
// share this structure, allowing DRY conversion logic.
type reviewQueueRowFields interface {
	GetID() int32
	GetEventID() pgtype.UUID
	GetEventUlid() string
	GetOriginalPayload() []byte
	GetNormalizedPayload() []byte
	GetWarnings() []byte
	GetSourceID() pgtype.Text
	GetSourceExternalID() pgtype.Text
	GetDedupHash() pgtype.Text
	GetEventStartTime() pgtype.Timestamptz
	GetEventEndTime() pgtype.Timestamptz
	GetEventAllDay() bool
	GetStatus() string
	GetReviewedBy() pgtype.Text
	GetReviewedAt() pgtype.Timestamptz
	GetReviewNotes() pgtype.Text
	GetRejectionReason() pgtype.Text
	GetCreatedAt() pgtype.Timestamptz
	GetUpdatedAt() pgtype.Timestamptz
	GetDuplicateOfEventID() pgtype.UUID
	GetDuplicateOfEventUlid() pgtype.Text
}

// Implement reviewQueueRowFields for FindReviewByDedupRow
func (r FindReviewByDedupRow) GetID() int32                          { return r.ID }
func (r FindReviewByDedupRow) GetEventID() pgtype.UUID               { return r.EventID }
func (r FindReviewByDedupRow) GetEventUlid() string                  { return r.EventUlid }
func (r FindReviewByDedupRow) GetOriginalPayload() []byte            { return r.OriginalPayload }
func (r FindReviewByDedupRow) GetNormalizedPayload() []byte          { return r.NormalizedPayload }
func (r FindReviewByDedupRow) GetWarnings() []byte                   { return r.Warnings }
func (r FindReviewByDedupRow) GetSourceID() pgtype.Text              { return r.SourceID }
func (r FindReviewByDedupRow) GetSourceExternalID() pgtype.Text      { return r.SourceExternalID }
func (r FindReviewByDedupRow) GetDedupHash() pgtype.Text             { return r.DedupHash }
func (r FindReviewByDedupRow) GetEventStartTime() pgtype.Timestamptz { return r.EventStartTime }
func (r FindReviewByDedupRow) GetEventEndTime() pgtype.Timestamptz   { return r.EventEndTime }
func (r FindReviewByDedupRow) GetEventAllDay() bool                  { return r.EventAllDay }
func (r FindReviewByDedupRow) GetStatus() string                     { return r.Status }
func (r FindReviewByDedupRow) GetReviewedBy() pgtype.Text            { return r.ReviewedBy }
func (r FindReviewByDedupRow) GetReviewedAt() pgtype.Timestamptz     { return r.ReviewedAt }
func (r FindReviewByDedupRow) GetReviewNotes() pgtype.Text           { return r.ReviewNotes }
func (r FindReviewByDedupRow) GetRejectionReason() pgtype.Text       { return r.RejectionReason }
func (r FindReviewByDedupRow) GetCreatedAt() pgtype.Timestamptz      { return r.CreatedAt }
func (r FindReviewByDedupRow) GetUpdatedAt() pgtype.Timestamptz      { return r.UpdatedAt }
func (r FindReviewByDedupRow) GetDuplicateOfEventID() pgtype.UUID    { return r.DuplicateOfEventID }
func (r FindReviewByDedupRow) GetDuplicateOfEventUlid() pgtype.Text  { return r.DuplicateOfEventUlid }

// Implement reviewQueueRowFields for ListReviewQueueRow
func (r ListReviewQueueRow) GetID() int32                 { return r.ID }
func (r ListReviewQueueRow) GetEventID() pgtype.UUID      { return r.EventID }
func (r ListReviewQueueRow) GetEventUlid() string         { return r.EventUlid }
func (r ListReviewQueueRow) GetOriginalPayload() []byte   { return r.OriginalPayload }
func (r ListReviewQueueRow) GetNormalizedPayload() []byte { return r.NormalizedPayload }
func (r ListReviewQueueRow) GetWarnings() []byte          { return r.Warnings }
func (r ListReviewQueueRow) GetSourceID() pgtype.Text {
	return pgtype.Text{String: r.SourceID, Valid: r.SourceID != ""}
}
func (r ListReviewQueueRow) GetSourceExternalID() pgtype.Text      { return r.SourceExternalID }
func (r ListReviewQueueRow) GetDedupHash() pgtype.Text             { return r.DedupHash }
func (r ListReviewQueueRow) GetEventStartTime() pgtype.Timestamptz { return r.EventStartTime }
func (r ListReviewQueueRow) GetEventEndTime() pgtype.Timestamptz   { return r.EventEndTime }
func (r ListReviewQueueRow) GetEventAllDay() bool                  { return r.EventAllDay }
func (r ListReviewQueueRow) GetStatus() string                     { return r.Status }
func (r ListReviewQueueRow) GetReviewedBy() pgtype.Text            { return r.ReviewedBy }
func (r ListReviewQueueRow) GetReviewedAt() pgtype.Timestamptz     { return r.ReviewedAt }
func (r ListReviewQueueRow) GetReviewNotes() pgtype.Text           { return r.ReviewNotes }
func (r ListReviewQueueRow) GetRejectionReason() pgtype.Text       { return r.RejectionReason }
func (r ListReviewQueueRow) GetCreatedAt() pgtype.Timestamptz      { return r.CreatedAt }
func (r ListReviewQueueRow) GetUpdatedAt() pgtype.Timestamptz      { return r.UpdatedAt }
func (r ListReviewQueueRow) GetDuplicateOfEventID() pgtype.UUID    { return r.DuplicateOfEventID }
func (r ListReviewQueueRow) GetDuplicateOfEventUlid() pgtype.Text  { return r.DuplicateOfEventUlid }

// Implement reviewQueueRowFields for GetReviewQueueEntryRow
func (r GetReviewQueueEntryRow) GetID() int32                 { return r.ID }
func (r GetReviewQueueEntryRow) GetEventID() pgtype.UUID      { return r.EventID }
func (r GetReviewQueueEntryRow) GetEventUlid() string         { return r.EventUlid }
func (r GetReviewQueueEntryRow) GetOriginalPayload() []byte   { return r.OriginalPayload }
func (r GetReviewQueueEntryRow) GetNormalizedPayload() []byte { return r.NormalizedPayload }
func (r GetReviewQueueEntryRow) GetWarnings() []byte          { return r.Warnings }
func (r GetReviewQueueEntryRow) GetSourceID() pgtype.Text {
	return pgtype.Text{String: r.SourceID, Valid: r.SourceID != ""}
}
func (r GetReviewQueueEntryRow) GetSourceExternalID() pgtype.Text      { return r.SourceExternalID }
func (r GetReviewQueueEntryRow) GetDedupHash() pgtype.Text             { return r.DedupHash }
func (r GetReviewQueueEntryRow) GetEventStartTime() pgtype.Timestamptz { return r.EventStartTime }
func (r GetReviewQueueEntryRow) GetEventEndTime() pgtype.Timestamptz   { return r.EventEndTime }
func (r GetReviewQueueEntryRow) GetEventAllDay() bool                  { return r.EventAllDay }
func (r GetReviewQueueEntryRow) GetStatus() string                     { return r.Status }
func (r GetReviewQueueEntryRow) GetReviewedBy() pgtype.Text            { return r.ReviewedBy }
func (r GetReviewQueueEntryRow) GetReviewedAt() pgtype.Timestamptz     { return r.ReviewedAt }
func (r GetReviewQueueEntryRow) GetReviewNotes() pgtype.Text           { return r.ReviewNotes }
func (r GetReviewQueueEntryRow) GetRejectionReason() pgtype.Text       { return r.RejectionReason }
func (r GetReviewQueueEntryRow) GetCreatedAt() pgtype.Timestamptz      { return r.CreatedAt }
func (r GetReviewQueueEntryRow) GetUpdatedAt() pgtype.Timestamptz      { return r.UpdatedAt }
func (r GetReviewQueueEntryRow) GetDuplicateOfEventID() pgtype.UUID    { return r.DuplicateOfEventID }
func (r GetReviewQueueEntryRow) GetDuplicateOfEventUlid() pgtype.Text  { return r.DuplicateOfEventUlid }

// Implement reviewQueueRowFields for EventReviewQueue (standard row type without JOIN)
func (r EventReviewQueue) GetID() int32                          { return r.ID }
func (r EventReviewQueue) GetEventID() pgtype.UUID               { return r.EventID }
func (r EventReviewQueue) GetEventUlid() string                  { return "" } // Not available without JOIN
func (r EventReviewQueue) GetOriginalPayload() []byte            { return r.OriginalPayload }
func (r EventReviewQueue) GetNormalizedPayload() []byte          { return r.NormalizedPayload }
func (r EventReviewQueue) GetWarnings() []byte                   { return r.Warnings }
func (r EventReviewQueue) GetSourceID() pgtype.Text              { return r.SourceID }
func (r EventReviewQueue) GetSourceExternalID() pgtype.Text      { return r.SourceExternalID }
func (r EventReviewQueue) GetDedupHash() pgtype.Text             { return r.DedupHash }
func (r EventReviewQueue) GetEventStartTime() pgtype.Timestamptz { return r.EventStartTime }
func (r EventReviewQueue) GetEventEndTime() pgtype.Timestamptz   { return r.EventEndTime }
func (r EventReviewQueue) GetEventAllDay() bool                  { return r.EventAllDay }
func (r EventReviewQueue) GetStatus() string                     { return r.Status }
func (r EventReviewQueue) GetReviewedBy() pgtype.Text            { return r.ReviewedBy }
func (r EventReviewQueue) GetReviewedAt() pgtype.Timestamptz     { return r.ReviewedAt }
func (r EventReviewQueue) GetReviewNotes() pgtype.Text           { return r.ReviewNotes }
func (r EventReviewQueue) GetRejectionReason() pgtype.Text       { return r.RejectionReason }
func (r EventReviewQueue) GetCreatedAt() pgtype.Timestamptz      { return r.CreatedAt }
func (r EventReviewQueue) GetUpdatedAt() pgtype.Timestamptz      { return r.UpdatedAt }
func (r EventReviewQueue) GetDuplicateOfEventID() pgtype.UUID    { return r.DuplicateOfEventID }
func (r EventReviewQueue) GetDuplicateOfEventUlid() pgtype.Text  { return pgtype.Text{} } // Not available without JOIN

// Implement reviewQueueRowFields for GetPendingReviewByEventUlidRow
func (r GetPendingReviewByEventUlidRow) GetID() int32                     { return r.ID }
func (r GetPendingReviewByEventUlidRow) GetEventID() pgtype.UUID          { return r.EventID }
func (r GetPendingReviewByEventUlidRow) GetEventUlid() string             { return r.EventUlid }
func (r GetPendingReviewByEventUlidRow) GetOriginalPayload() []byte       { return r.OriginalPayload }
func (r GetPendingReviewByEventUlidRow) GetNormalizedPayload() []byte     { return r.NormalizedPayload }
func (r GetPendingReviewByEventUlidRow) GetWarnings() []byte              { return r.Warnings }
func (r GetPendingReviewByEventUlidRow) GetSourceID() pgtype.Text         { return r.SourceID }
func (r GetPendingReviewByEventUlidRow) GetSourceExternalID() pgtype.Text { return r.SourceExternalID }
func (r GetPendingReviewByEventUlidRow) GetDedupHash() pgtype.Text        { return r.DedupHash }
func (r GetPendingReviewByEventUlidRow) GetEventStartTime() pgtype.Timestamptz {
	return r.EventStartTime
}
func (r GetPendingReviewByEventUlidRow) GetEventEndTime() pgtype.Timestamptz { return r.EventEndTime }
func (r GetPendingReviewByEventUlidRow) GetEventAllDay() bool                { return r.EventAllDay }
func (r GetPendingReviewByEventUlidRow) GetStatus() string                   { return r.Status }
func (r GetPendingReviewByEventUlidRow) GetReviewedBy() pgtype.Text          { return r.ReviewedBy }
func (r GetPendingReviewByEventUlidRow) GetReviewedAt() pgtype.Timestamptz   { return r.ReviewedAt }
func (r GetPendingReviewByEventUlidRow) GetReviewNotes() pgtype.Text         { return r.ReviewNotes }
func (r GetPendingReviewByEventUlidRow) GetRejectionReason() pgtype.Text     { return r.RejectionReason }
func (r GetPendingReviewByEventUlidRow) GetCreatedAt() pgtype.Timestamptz    { return r.CreatedAt }
func (r GetPendingReviewByEventUlidRow) GetUpdatedAt() pgtype.Timestamptz    { return r.UpdatedAt }
func (r GetPendingReviewByEventUlidRow) GetDuplicateOfEventID() pgtype.UUID {
	return r.DuplicateOfEventID
}
func (r GetPendingReviewByEventUlidRow) GetDuplicateOfEventUlid() pgtype.Text {
	return r.DuplicateOfEventUlid
}

// Implement reviewQueueRowFields for GetReviewByEventUlidRow
func (r GetReviewByEventUlidRow) GetID() int32                     { return r.ID }
func (r GetReviewByEventUlidRow) GetEventID() pgtype.UUID          { return r.EventID }
func (r GetReviewByEventUlidRow) GetEventUlid() string             { return r.EventUlid }
func (r GetReviewByEventUlidRow) GetOriginalPayload() []byte       { return r.OriginalPayload }
func (r GetReviewByEventUlidRow) GetNormalizedPayload() []byte     { return r.NormalizedPayload }
func (r GetReviewByEventUlidRow) GetWarnings() []byte              { return r.Warnings }
func (r GetReviewByEventUlidRow) GetSourceID() pgtype.Text         { return r.SourceID }
func (r GetReviewByEventUlidRow) GetSourceExternalID() pgtype.Text { return r.SourceExternalID }
func (r GetReviewByEventUlidRow) GetDedupHash() pgtype.Text        { return r.DedupHash }
func (r GetReviewByEventUlidRow) GetEventStartTime() pgtype.Timestamptz {
	return r.EventStartTime
}
func (r GetReviewByEventUlidRow) GetEventEndTime() pgtype.Timestamptz { return r.EventEndTime }
func (r GetReviewByEventUlidRow) GetEventAllDay() bool                { return r.EventAllDay }
func (r GetReviewByEventUlidRow) GetStatus() string                   { return r.Status }
func (r GetReviewByEventUlidRow) GetReviewedBy() pgtype.Text          { return r.ReviewedBy }
func (r GetReviewByEventUlidRow) GetReviewedAt() pgtype.Timestamptz   { return r.ReviewedAt }
func (r GetReviewByEventUlidRow) GetReviewNotes() pgtype.Text         { return r.ReviewNotes }
func (r GetReviewByEventUlidRow) GetRejectionReason() pgtype.Text     { return r.RejectionReason }
func (r GetReviewByEventUlidRow) GetCreatedAt() pgtype.Timestamptz    { return r.CreatedAt }
func (r GetReviewByEventUlidRow) GetUpdatedAt() pgtype.Timestamptz    { return r.UpdatedAt }
func (r GetReviewByEventUlidRow) GetDuplicateOfEventID() pgtype.UUID {
	return r.DuplicateOfEventID
}
func (r GetReviewByEventUlidRow) GetDuplicateOfEventUlid() pgtype.Text {
	return r.DuplicateOfEventUlid
}

// Implement reviewQueueRowFields for GetPendingReviewByEventUlidAndDuplicateUlidRow
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetID() int32            { return r.ID }
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetEventID() pgtype.UUID { return r.EventID }
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetEventUlid() string    { return r.EventUlid }
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetOriginalPayload() []byte {
	return r.OriginalPayload
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetNormalizedPayload() []byte {
	return r.NormalizedPayload
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetWarnings() []byte      { return r.Warnings }
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetSourceID() pgtype.Text { return r.SourceID }
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetSourceExternalID() pgtype.Text {
	return r.SourceExternalID
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetDedupHash() pgtype.Text {
	return r.DedupHash
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetEventStartTime() pgtype.Timestamptz {
	return r.EventStartTime
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetEventEndTime() pgtype.Timestamptz {
	return r.EventEndTime
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetEventAllDay() bool { return r.EventAllDay }
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetStatus() string    { return r.Status }
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetReviewedBy() pgtype.Text {
	return r.ReviewedBy
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetReviewedAt() pgtype.Timestamptz {
	return r.ReviewedAt
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetReviewNotes() pgtype.Text {
	return r.ReviewNotes
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetRejectionReason() pgtype.Text {
	return r.RejectionReason
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetCreatedAt() pgtype.Timestamptz {
	return r.CreatedAt
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetUpdatedAt() pgtype.Timestamptz {
	return r.UpdatedAt
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetDuplicateOfEventID() pgtype.UUID {
	return r.DuplicateOfEventID
}
func (r GetPendingReviewByEventUlidAndDuplicateUlidRow) GetDuplicateOfEventUlid() pgtype.Text {
	return r.DuplicateOfEventUlid
}

// Note: ApproveReviewRow, RejectReviewRow, CreateReviewQueueEntryRow, and
// UpdateReviewQueueEntryRow no longer exist as separate types — these queries
// now use RETURNING * and return EventReviewQueue directly (which already
// implements reviewQueueRowFields above).

// convertReviewQueueRowGeneric converts any SQLc review queue row type to domain ReviewQueueEntry.
// This generic converter eliminates ~120 lines of duplicated conversion logic across four
// nearly-identical converter functions.
func convertReviewQueueRowGeneric(row reviewQueueRowFields) *events.ReviewQueueEntry {
	entry := &events.ReviewQueueEntry{
		ID:                int(row.GetID()),
		EventID:           row.GetEventID().String(),
		EventULID:         row.GetEventUlid(),
		OriginalPayload:   row.GetOriginalPayload(),
		NormalizedPayload: row.GetNormalizedPayload(),
		Warnings:          row.GetWarnings(),
		EventStartTime:    row.GetEventStartTime().Time,
		Status:            row.GetStatus(),
		CreatedAt:         row.GetCreatedAt().Time,
		UpdatedAt:         row.GetUpdatedAt().Time,
	}

	if sourceID := row.GetSourceID(); sourceID.Valid {
		entry.SourceID = &sourceID.String
	}
	if sourceExternalID := row.GetSourceExternalID(); sourceExternalID.Valid {
		entry.SourceExternalID = &sourceExternalID.String
	}
	if dedupHash := row.GetDedupHash(); dedupHash.Valid {
		entry.DedupHash = &dedupHash.String
	}
	if eventEndTime := row.GetEventEndTime(); eventEndTime.Valid {
		entry.EventEndTime = &eventEndTime.Time
	}
	entry.EventAllDay = row.GetEventAllDay()
	if reviewedBy := row.GetReviewedBy(); reviewedBy.Valid {
		entry.ReviewedBy = &reviewedBy.String
	}
	if reviewedAt := row.GetReviewedAt(); reviewedAt.Valid {
		entry.ReviewedAt = &reviewedAt.Time
	}
	if reviewNotes := row.GetReviewNotes(); reviewNotes.Valid {
		entry.ReviewNotes = &reviewNotes.String
	}
	if rejectionReason := row.GetRejectionReason(); rejectionReason.Valid {
		entry.RejectionReason = &rejectionReason.String
	}
	if duplicateOf := row.GetDuplicateOfEventID(); duplicateOf.Valid {
		s := duplicateOf.String()
		entry.DuplicateOfEventID = &s
	}
	if duplicateOfULID := row.GetDuplicateOfEventUlid(); duplicateOfULID.Valid {
		entry.DuplicateOfEventULID = &duplicateOfULID.String
	}

	return entry
}

// convertFindReviewByDedupRow converts SQLc-generated FindReviewByDedupRow to domain ReviewQueueEntry
func convertFindReviewByDedupRow(row FindReviewByDedupRow) *events.ReviewQueueEntry {
	return convertReviewQueueRowGeneric(row)
}

// CreateReviewQueueEntry creates a new review queue entry.
//
// Deprecated for production callers: use UpsertReviewRow, which serialises on
// the events row and merges into an existing UNIQUE row instead of returning
// 23505. Kept as the low-level insert primitive for repository tests.
func (r *EventRepository) CreateReviewQueueEntry(ctx context.Context, params events.ReviewQueueCreateParams) (*events.ReviewQueueEntry, error) {
	queries := Queries{db: r.queryer()}

	var eventIDUUID pgtype.UUID
	if err := eventIDUUID.Scan(params.EventID); err != nil {
		return nil, fmt.Errorf("invalid event ID: %w", err)
	}

	createParams := CreateReviewQueueEntryParams{
		EventID:           eventIDUUID,
		OriginalPayload:   params.OriginalPayload,
		NormalizedPayload: params.NormalizedPayload,
		Warnings:          params.Warnings,
		EventStartTime:    pgtype.Timestamptz{Time: params.EventStartTime, Valid: true},
		EventAllDay:       params.EventAllDay,
	}

	if params.SourceID != nil {
		createParams.SourceID = pgtype.Text{String: *params.SourceID, Valid: true}
	}
	if params.SourceExternalID != nil {
		createParams.SourceExternalID = pgtype.Text{String: *params.SourceExternalID, Valid: true}
	}
	if params.DedupHash != nil {
		createParams.DedupHash = pgtype.Text{String: *params.DedupHash, Valid: true}
	}
	if params.EventEndTime != nil {
		createParams.EventEndTime = pgtype.Timestamptz{Time: *params.EventEndTime, Valid: true}
	}
	if params.DuplicateOfEventID != nil {
		var dupUUID pgtype.UUID
		if err := dupUUID.Scan(*params.DuplicateOfEventID); err != nil {
			return nil, fmt.Errorf("invalid duplicate_of_event_id: %w", err)
		}
		createParams.DuplicateOfEventID = dupUUID
	}

	row, err := queries.CreateReviewQueueEntry(ctx, createParams)
	if err != nil {
		return nil, fmt.Errorf("create review queue entry: %w", err)
	}

	return convertReviewQueueRowGeneric(row), nil
}

// UpdateReviewQueueEntry updates an existing review queue entry
func (r *EventRepository) UpdateReviewQueueEntry(ctx context.Context, id int, params events.ReviewQueueUpdateParams) (*events.ReviewQueueEntry, error) {
	queries := Queries{db: r.queryer()}

	updateParams := UpdateReviewQueueEntryParams{
		ID: int32(id),
	}

	if params.OriginalPayload != nil {
		updateParams.OriginalPayload = *params.OriginalPayload
	}
	if params.NormalizedPayload != nil {
		updateParams.NormalizedPayload = *params.NormalizedPayload
	}
	if params.Warnings != nil {
		updateParams.Warnings = *params.Warnings
	}
	if params.EventAllDay != nil {
		updateParams.EventAllDay = pgtype.Bool{Bool: *params.EventAllDay, Valid: true}
	}
	if params.ClearDuplicateOf {
		updateParams.ClearDuplicateOf = pgtype.Bool{Bool: true, Valid: true}
	} else if params.DuplicateOfEventID != nil {
		var dupUUID pgtype.UUID
		if err := dupUUID.Scan(*params.DuplicateOfEventID); err != nil {
			return nil, fmt.Errorf("update review queue entry: invalid duplicate_of_event_id: %w", err)
		}
		updateParams.DuplicateOfEventID = dupUUID
	}

	row, err := queries.UpdateReviewQueueEntry(ctx, updateParams)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("update review queue entry: %w", err)
	}

	return convertReviewQueueRowGeneric(row), nil
}

// reviewRowLockTimeout is the default bound on UpsertReviewRow's wait for the
// events row lock. A contended writer fails retryable instead of hanging the
// ingest batch or a consolidation.
const reviewRowLockTimeout = "3s"

// UpsertReviewRow atomically creates or merges the event's review row and
// applies the promotion policy.
//
// Lock order (must be called inside a transaction):
//  1. events row, SELECT ... FOR NO KEY UPDATE by ULID — the serialisation point for
//     every UpsertReviewRow caller for that event. Targeted warning/payload
//     updates on an existing row use the review-row lock instead.
//  2. event_review_queue row, acquired by the ON CONFLICT upsert on the UNIQUE
//     event_id.
//
// The op never holds more than one events lock, so two callers for the same
// event can only wait on each other's event lock, and two callers for different
// events never touch the same review row. It must not be called from a path
// that already holds a review-row lock and then waits for an events lock:
// admin review actions use review-row-first ordering, so PostgreSQL may detect
// that cross-order cycle; 40P01/55P03/40001 are mapped to ErrRetryable and the
// caller's transaction rolls back whole.
func (r *EventRepository) UpsertReviewRow(ctx context.Context, params events.ReviewQueueUpsertParams) (*events.ReviewQueueUpsertResult, error) {
	if r.tx == nil {
		return nil, fmt.Errorf("upsert review row: requires an active transaction")
	}
	if params.EventULID == "" {
		return nil, fmt.Errorf("upsert review row: event ULID is required")
	}

	warningsMode := params.WarningMode
	switch warningsMode {
	case "", events.ReviewWarningMerge:
		warningsMode = events.ReviewWarningMerge
	case events.ReviewWarningReplace, events.ReviewWarningReplaceCode:
	default:
		return nil, fmt.Errorf("upsert review row: unknown warning mode %q", params.WarningMode)
	}

	promotion := params.Promotion
	switch promotion {
	case "", events.ReviewPromotionNone:
		promotion = events.ReviewPromotionNone
	case events.ReviewPromotionInserted, events.ReviewPromotionPending:
	default:
		return nil, fmt.Errorf("upsert review row: unknown promotion %q", params.Promotion)
	}

	queryer := r.queryer()

	// Preserve the caller's lock_timeout for the remainder of its transaction:
	// SET LOCAL lives until COMMIT/ROLLBACK, and consolidation keeps working
	// after this call.
	var previousLockTimeout string
	if err := queryer.QueryRow(ctx, `SHOW lock_timeout`).Scan(&previousLockTimeout); err != nil {
		return nil, fmt.Errorf("upsert review row: read lock_timeout: %w", err)
	}
	if _, err := queryer.Exec(ctx, `SELECT set_config('lock_timeout', $1, true)`, r.effectiveReviewRowLockTimeout()); err != nil {
		return nil, fmt.Errorf("upsert review row: set lock_timeout: %w", err)
	}
	// Restore the caller's lock_timeout on every return path. If an earlier
	// error already aborted the transaction the restore fails with 25P02 and is
	// harmlessly ignored; the whole transaction is rolling back anyway.
	defer func() {
		_, _ = queryer.Exec(ctx, `SELECT set_config('lock_timeout', $1, true)`, previousLockTimeout)
	}()

	var eventID pgtype.UUID
	var lifecycleState string
	err := queryer.QueryRow(ctx,
		`SELECT id, lifecycle_state FROM events WHERE ulid = $1 FOR NO KEY UPDATE`,
		params.EventULID,
	).Scan(&eventID, &lifecycleState)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("upsert review row: lock event %s: %w", params.EventULID, events.ErrNotFound)
		}
		return nil, mapDBContention(fmt.Errorf("upsert review row: lock event %s: %w", params.EventULID, err))
	}

	originalPayload := params.OriginalPayload
	if len(originalPayload) == 0 {
		originalPayload = []byte("{}")
	}
	normalizedPayload := params.NormalizedPayload
	if len(normalizedPayload) == 0 {
		normalizedPayload = []byte("{}")
	}
	warningsJSON := params.Warnings
	if len(warningsJSON) == 0 {
		warningsJSON = []byte("[]")
	}

	upsertParams := UpsertReviewQueueEntryParams{
		EventID:           eventID,
		OriginalPayload:   originalPayload,
		NormalizedPayload: normalizedPayload,
		Warnings:          warningsJSON,
		EventStartTime:    pgtype.Timestamptz{Time: params.EventStartTime, Valid: true},
		EventAllDay:       params.EventAllDay,
		RefreshPayload:    params.RefreshPayload,
		ReopenDecided:     params.ReopenDecided,
		WarningsMode:      string(warningsMode),
	}
	if params.EventEndTime != nil {
		upsertParams.EventEndTime = pgtype.Timestamptz{Time: *params.EventEndTime, Valid: true}
	}
	if params.SourceID != nil {
		upsertParams.SourceID = pgtype.Text{String: *params.SourceID, Valid: true}
	}
	if params.SourceExternalID != nil {
		upsertParams.SourceExternalID = pgtype.Text{String: *params.SourceExternalID, Valid: true}
	}
	if params.DedupHash != nil {
		upsertParams.DedupHash = pgtype.Text{String: *params.DedupHash, Valid: true}
	}
	if params.DuplicateOfEventID != nil {
		var duplicateUUID pgtype.UUID
		if err := duplicateUUID.Scan(*params.DuplicateOfEventID); err != nil {
			return nil, fmt.Errorf("upsert review row: invalid duplicate_of_event_id: %w", err)
		}
		upsertParams.DuplicateOfEventID = duplicateUUID
	}

	queries := Queries{db: queryer}
	row, err := queries.UpsertReviewQueueEntry(ctx, upsertParams)
	if err != nil {
		return nil, mapDBContention(fmt.Errorf("upsert review row for event %s: %w", params.EventULID, err))
	}

	entryRow, err := queries.GetReviewQueueEntry(ctx, row.ID)
	if err != nil {
		return nil, fmt.Errorf("upsert review row: re-read review row %d: %w", row.ID, err)
	}
	entry := convertGetReviewQueueEntryRow(entryRow)

	promoted := false
	if row.Status == "pending" {
		switch promotion {
		case events.ReviewPromotionInserted:
			if row.Inserted && lifecycleState == "published" {
				result, err := queryer.Exec(ctx, `
UPDATE events
   SET lifecycle_state = 'pending_review',
       updated_at = NOW()
 WHERE id = $1
   AND lifecycle_state = 'published'`, eventID)
				if err != nil {
					return nil, mapDBContention(fmt.Errorf("upsert review row: promote event %s: %w", params.EventULID, err))
				}
				promoted = result.RowsAffected() > 0
			}
		case events.ReviewPromotionPending:
			result, err := queryer.Exec(ctx, `
UPDATE events
   SET lifecycle_state = 'pending_review',
       updated_at = NOW()
 WHERE id = $1
   AND lifecycle_state <> 'deleted'`, eventID)
			if err != nil {
				return nil, mapDBContention(fmt.Errorf("upsert review row: promote event %s: %w", params.EventULID, err))
			}
			promoted = result.RowsAffected() > 0
		}
	}

	return &events.ReviewQueueUpsertResult{
		Entry:    entry,
		Inserted: row.Inserted,
		Promoted: promoted,
	}, nil
}

func (r *EventRepository) effectiveReviewRowLockTimeout() string {
	if r.reviewRowLockTimeout != "" {
		return r.reviewRowLockTimeout
	}
	return reviewRowLockTimeout
}

// mapDBContention translates transient lock contention (lock timeout,
// deadlock detection, serialisation failure) into events.ErrRetryable and a
// unique violation into events.ErrConflict, so callers can retry or surface a
// 409/503 instead of a 500.
func mapDBContention(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case "55P03", "40P01", "40001": // lock_not_available, deadlock_detected, serialization_failure
		return fmt.Errorf("%w: %w", events.ErrRetryable, err)
	case "23505": // unique_violation on another event_review_queue index
		return fmt.Errorf("%w: %w", events.ErrConflict, err)
	}
	return err
}

// GetReviewQueueEntry retrieves a single review queue entry by ID
func (r *EventRepository) GetReviewQueueEntry(ctx context.Context, id int) (*events.ReviewQueueEntry, error) {
	queries := Queries{db: r.queryer()}

	row, err := queries.GetReviewQueueEntry(ctx, int32(id))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("get review queue entry: %w", err)
	}

	return convertGetReviewQueueEntryRow(row), nil
}

// LockReviewQueueEntryForUpdate acquires a row-level FOR UPDATE lock on the
// review queue row identified by id and returns the current row state.  Must
// be called inside a transaction.  This serialises concurrent admin actions
// (approve, reject, merge, add-occurrence) on the same review entry so that
// only the first request observes status="pending" and the second sees the
// already-updated status and returns ErrConflict.
func (r *EventRepository) LockReviewQueueEntryForUpdate(ctx context.Context, id int) (*events.ReviewQueueEntry, error) {
	queryer := r.queryer()
	var dummy int32
	err := queryer.QueryRow(ctx, `SELECT id FROM event_review_queue WHERE id = $1 FOR UPDATE`, int32(id)).Scan(&dummy)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("lock review queue entry %d: %w", id, events.ErrNotFound)
		}
		return nil, mapDBContention(fmt.Errorf("lock review queue entry %d for update: %w", id, err))
	}
	// Re-read the full row now that we hold the lock.
	queries := Queries{db: queryer}
	row, err := queries.GetReviewQueueEntry(ctx, int32(id))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, fmt.Errorf("re-read review queue entry %d after lock: %w", id, events.ErrNotFound)
		}
		return nil, fmt.Errorf("re-read review queue entry %d after lock: %w", id, err)
	}
	return convertGetReviewQueueEntryRow(row), nil
}

// GetPendingReviewByEventUlid returns the pending review queue entry for the given event ULID,
// or (nil, nil) if no pending review exists.
func (r *EventRepository) GetPendingReviewByEventUlid(ctx context.Context, eventULID string) (*events.ReviewQueueEntry, error) {
	queries := Queries{db: r.queryer()}

	row, err := queries.GetPendingReviewByEventUlid(ctx, eventULID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("get pending review by event ulid %s: %w", eventULID, err)
	}

	return convertReviewQueueRowGeneric(row), nil
}

// GetReviewByEventUlid returns the review queue entry for the given event ULID
// regardless of status, or (nil, nil) if no review exists. Because
// event_review_queue.event_id is UNIQUE at most one row can match. Callers use
// this to avoid inserting a second row (23505 on
// event_review_queue_event_id_key) for an already-reviewed event.
func (r *EventRepository) GetReviewByEventUlid(ctx context.Context, eventULID string) (*events.ReviewQueueEntry, error) {
	queries := Queries{db: r.queryer()}

	row, err := queries.GetReviewByEventUlid(ctx, eventULID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("get review by event ulid %s: %w", eventULID, err)
	}

	return convertReviewQueueRowGeneric(row), nil
}

// GetPendingReviewByEventUlidAndDuplicateUlid returns the pending review queue entry
// for the given event ULID that is specifically linked to duplicateULID via
// duplicate_of_event_id.  Returns (nil, nil) if no matching pending review exists.
// This narrows companion-review selection to the exact counterpart in a consolidation
// pair, preventing the wrong unrelated pending review from being dismissed when an
// event has multiple pending review rows.
func (r *EventRepository) GetPendingReviewByEventUlidAndDuplicateUlid(ctx context.Context, eventULID string, duplicateULID string) (*events.ReviewQueueEntry, error) {
	queries := Queries{db: r.queryer()}

	row, err := queries.GetPendingReviewByEventUlidAndDuplicateUlid(ctx, GetPendingReviewByEventUlidAndDuplicateUlidParams{
		EventUlid:     eventULID,
		DuplicateUlid: duplicateULID,
	})
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("get pending review by event ulid %s and duplicate ulid %s: %w", eventULID, duplicateULID, err)
	}

	return convertReviewQueueRowGeneric(row), nil
}

// Used for best-effort companion warning dismissal after a not-duplicate decision.
func (r *EventRepository) UpdateReviewWarnings(ctx context.Context, id int, warnings []byte) error {
	queries := Queries{db: r.queryer()}
	err := queries.UpdateReviewWarnings(ctx, UpdateReviewWarningsParams{
		ID:       int32(id),
		Warnings: warnings,
	})
	if err != nil {
		return fmt.Errorf("update review warnings id=%d: %w", id, err)
	}
	return nil
}

// DismissCompanionWarningMatch atomically removes any potential_duplicate match
// whose ulid equals eventULID from the companion review's warnings JSONB.
// This is a single-statement UPDATE with no read-modify-write race.
// NOTE: This targets any pending row for the companion event; prefer
// DismissWarningMatchByReviewID when the exact review row ID is known.
func (r *EventRepository) DismissCompanionWarningMatch(ctx context.Context, companionULID string, eventULID string) error {
	queries := Queries{db: r.queryer()}
	err := queries.DismissCompanionWarningMatch(ctx, DismissCompanionWarningMatchParams{
		CompanionUlid: companionULID,
		EventUlid:     eventULID,
	})
	if err != nil {
		return fmt.Errorf("dismiss companion warning match companion=%s event=%s: %w", companionULID, eventULID, err)
	}
	return nil
}

// DismissWarningMatchByReviewID atomically removes any potential_duplicate match
// whose ulid equals eventULID from the specific review row identified by id.
// This is strictly narrower than DismissCompanionWarningMatch and should be used
// whenever the exact companion review row is already known.
func (r *EventRepository) DismissWarningMatchByReviewID(ctx context.Context, id int, eventULID string) error {
	queries := Queries{db: r.queryer()}
	err := queries.DismissWarningMatchByReviewID(ctx, DismissWarningMatchByReviewIDParams{
		ReviewID:  int32(id),
		EventUlid: eventULID,
	})
	if err != nil {
		return fmt.Errorf("dismiss warning match review_id=%d event=%s: %w", id, eventULID, err)
	}
	return nil
}

// DismissAllCompanionWarnings atomically strips all companion warning entries
// (near_duplicate_of_new_event, potential_duplicate, cross_week_series_companion)
// referencing the given eventULID from a specific review row. Also clears
// duplicate_of_event_id if it points to the given event. Returns true when the
// resulting warnings array is empty (all warnings stripped).
func (r *EventRepository) DismissAllCompanionWarnings(ctx context.Context, reviewID int, eventULID string) (bool, error) {
	queries := Queries{db: r.queryer()}
	warningsEmpty, err := queries.DismissAllCompanionWarnings(ctx, DismissAllCompanionWarningsParams{
		ReviewID:  int32(reviewID),
		EventUlid: eventULID,
	})
	if err != nil {
		return false, fmt.Errorf("dismiss all companion warnings review_id=%d event=%s: %w", reviewID, eventULID, err)
	}
	return warningsEmpty, nil
}

// StripRetiredDupWarnings atomically strips all duplicate warning entries
// referencing any of the given retireULIDs from a specific review row. Handles
// three warning types (near_duplicate_of_new_event, potential_duplicate,
// cross_week_series_companion). Also clears duplicate_of_event_id if it points
// to a retired event. Companion replacement is handled in Go after this returns.
func (r *EventRepository) StripRetiredDupWarnings(ctx context.Context, reviewID int, retireULIDs []string) (bool, error) {
	if len(retireULIDs) == 0 {
		return false, nil
	}
	queries := Queries{db: r.queryer()}
	warningsEmpty, err := queries.StripRetiredDupWarnings(ctx, StripRetiredDupWarningsParams{
		ReviewID:    int32(reviewID),
		RetireUlids: retireULIDs,
	})
	if err != nil {
		return false, fmt.Errorf("strip retired dup warnings review_id=%d: %w", reviewID, err)
	}
	return warningsEmpty, nil
}

// FindCrossWeekCompanionTargets finds all pending review entries whose
// cross_week_series_companion warnings reference any of the given retire ULIDs.
func (r *EventRepository) FindCrossWeekCompanionTargets(ctx context.Context, retireULIDs []string) ([]events.CrossWeekCompanionTarget, error) {
	queries := Queries{db: r.queryer()}
	rows, err := queries.FindCrossWeekCompanionTargets(ctx, retireULIDs)
	if err != nil {
		return nil, fmt.Errorf("find cross-week companion targets: %w", err)
	}
	result := make([]events.CrossWeekCompanionTarget, len(rows))
	for i, row := range rows {
		result[i] = events.CrossWeekCompanionTarget{
			ReviewID:  int(row.ReviewID),
			EventULID: row.EventUlid,
		}
	}
	return result, nil
}

// ListReviewQueue lists review queue entries with filters and pagination
func (r *EventRepository) ListReviewQueue(ctx context.Context, filters events.ReviewQueueFilters) (*events.ReviewQueueListResult, error) {
	queries := Queries{db: r.queryer()}

	// Request LIMIT + 1 to detect if there are more pages
	params := ListReviewQueueParams{
		Limit: int32(filters.Limit + 1),
	}

	// Build count param with same status filter
	var countStatus pgtype.Text
	if filters.Status != nil {
		params.Status = pgtype.Text{String: *filters.Status, Valid: true}
		countStatus = pgtype.Text{String: *filters.Status, Valid: true}
	}
	if filters.NextCursor != nil {
		params.AfterID = pgtype.Int4{Int32: int32(*filters.NextCursor), Valid: true}
	}

	// Get total count for this filter (for badge display)
	totalCount, err := queries.CountReviewQueueByStatus(ctx, countStatus)
	if err != nil {
		return nil, fmt.Errorf("count review queue: %w", err)
	}

	rows, err := queries.ListReviewQueue(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list review queue: %w", err)
	}

	// Check if there are more pages (we got LIMIT + 1 items)
	hasMore := len(rows) > filters.Limit

	// Trim to requested limit if we got more
	if hasMore {
		rows = rows[:filters.Limit]
	}

	entries := make([]events.ReviewQueueEntry, 0, len(rows))
	var nextCursor *int
	for i, row := range rows {
		entries = append(entries, *convertListReviewQueueRow(row))
		// Set next cursor to the ID of the last item ONLY if there are more pages
		if i == len(rows)-1 && hasMore {
			cursor := int(row.ID)
			nextCursor = &cursor
		}
	}

	return &events.ReviewQueueListResult{
		Entries:    entries,
		NextCursor: nextCursor,
		TotalCount: totalCount,
	}, nil
}

// ApproveReview marks a review as approved
func (r *EventRepository) ApproveReview(ctx context.Context, id int, reviewedBy string, notes *string) (*events.ReviewQueueEntry, error) {
	queries := Queries{db: r.queryer()}

	params := ApproveReviewParams{
		ID:         int32(id),
		ReviewedBy: pgtype.Text{String: reviewedBy, Valid: true},
	}

	if notes != nil {
		params.Notes = pgtype.Text{String: *notes, Valid: true}
	}

	row, err := queries.ApproveReview(ctx, params)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("approve review: %w", err)
	}

	return convertReviewQueueRowGeneric(row), nil
}

// RejectReview marks a review as rejected
func (r *EventRepository) RejectReview(ctx context.Context, id int, reviewedBy string, reason string) (*events.ReviewQueueEntry, error) {
	queries := Queries{db: r.queryer()}

	params := RejectReviewParams{
		ID:         int32(id),
		ReviewedBy: pgtype.Text{String: reviewedBy, Valid: true},
		Reason:     pgtype.Text{String: reason, Valid: true},
	}

	row, err := queries.RejectReview(ctx, params)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("reject review: %w", err)
	}

	return convertReviewQueueRowGeneric(row), nil
}

// MergeReview marks a review as merged, linking it to the primary event it was merged into.
// The duplicate event (from the review entry) is merged into primaryEventULID via AdminService.MergeEvents.
// This method only updates the review queue status — the caller is responsible for the actual event merge.
func (r *EventRepository) MergeReview(ctx context.Context, id int, reviewedBy string, primaryEventULID string) (*events.ReviewQueueEntry, error) {
	queryer := r.queryer()

	// Look up the primary event's UUID from its ULID
	var primaryEventID pgtype.UUID
	err := queryer.QueryRow(ctx, `SELECT id FROM events WHERE ulid = $1 AND deleted_at IS NULL`, primaryEventULID).Scan(&primaryEventID)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, fmt.Errorf("primary event not found: %s", primaryEventULID)
		}
		return nil, fmt.Errorf("lookup primary event: %w", err)
	}

	row := queryer.QueryRow(ctx, `
UPDATE event_review_queue
   SET status = 'merged',
       reviewed_by = $2,
       reviewed_at = NOW(),
       review_notes = 'Merged into event ' || $4,
       duplicate_of_event_id = $3,
       updated_at = NOW()
 WHERE id = $1
   AND status = 'pending'
RETURNING id, event_id, original_payload, normalized_payload, warnings,
          source_id, source_external_id, dedup_hash, event_start_time,
          event_end_time, status, reviewed_by, reviewed_at, review_notes,
          rejection_reason, created_at, updated_at
`, id, reviewedBy, primaryEventID, primaryEventULID)

	var entry events.ReviewQueueEntry
	var eventID pgtype.UUID
	var sourceID, sourceExternalID, dedupHash, rReviewedBy, reviewNotes, rejectionReason pgtype.Text
	var eventStartTime, eventEndTime, reviewedAt, createdAt, updatedAt pgtype.Timestamptz

	err = row.Scan(
		&entry.ID, &eventID, &entry.OriginalPayload, &entry.NormalizedPayload, &entry.Warnings,
		&sourceID, &sourceExternalID, &dedupHash, &eventStartTime,
		&eventEndTime, &entry.Status, &rReviewedBy, &reviewedAt, &reviewNotes,
		&rejectionReason, &createdAt, &updatedAt,
	)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("merge review: %w", err)
	}

	entry.EventID = eventID.String()
	entry.EventStartTime = eventStartTime.Time
	entry.CreatedAt = createdAt.Time
	entry.UpdatedAt = updatedAt.Time
	primaryEventIDStr := primaryEventID.String()
	entry.DuplicateOfEventID = &primaryEventIDStr
	entry.DuplicateOfEventULID = &primaryEventULID

	if sourceID.Valid {
		entry.SourceID = &sourceID.String
	}
	if sourceExternalID.Valid {
		entry.SourceExternalID = &sourceExternalID.String
	}
	if dedupHash.Valid {
		entry.DedupHash = &dedupHash.String
	}
	if eventEndTime.Valid {
		entry.EventEndTime = &eventEndTime.Time
	}
	if rReviewedBy.Valid {
		entry.ReviewedBy = &rReviewedBy.String
	}
	if reviewedAt.Valid {
		entry.ReviewedAt = &reviewedAt.Time
	}
	if reviewNotes.Valid {
		entry.ReviewNotes = &reviewNotes.String
	}
	if rejectionReason.Valid {
		entry.RejectionReason = &rejectionReason.String
	}

	return &entry, nil
}

// CleanupExpiredReviews runs all cleanup operations for the review queue
func (r *EventRepository) CleanupExpiredReviews(ctx context.Context) error {
	queries := Queries{db: r.queryer()}

	// First mark unreviewed events as deleted
	if err := queries.MarkUnreviewedEventsAsDeleted(ctx); err != nil {
		return fmt.Errorf("mark unreviewed events as deleted: %w", err)
	}

	if ctx.Err() != nil {
		return fmt.Errorf("context cancelled: %w", ctx.Err())
	}

	// Delete expired rejections
	if err := queries.CleanupExpiredRejections(ctx); err != nil {
		return fmt.Errorf("cleanup expired rejections: %w", err)
	}

	if ctx.Err() != nil {
		return fmt.Errorf("context cancelled: %w", ctx.Err())
	}

	// Delete unreviewed events
	if err := queries.CleanupUnreviewedEvents(ctx); err != nil {
		return fmt.Errorf("cleanup unreviewed events: %w", err)
	}

	if ctx.Err() != nil {
		return fmt.Errorf("context cancelled: %w", ctx.Err())
	}

	// Archive old approved/superseded reviews
	if err := queries.CleanupArchivedReviews(ctx); err != nil {
		return fmt.Errorf("cleanup archived reviews: %w", err)
	}

	return nil
}

// convertListReviewQueueRow includes the public event and source URLs for the list.
func convertListReviewQueueRow(row ListReviewQueueRow) *events.ReviewQueueEntry {
	entry := convertReviewQueueRowGeneric(row)
	if row.EventUrl.Valid {
		entry.EventURL = row.EventUrl.String
	}
	entry.SourceURL = row.SourceUrl
	return entry
}

// convertGetReviewQueueEntryRow converts SQLc GetReviewQueueEntryRow to events.ReviewQueueEntry
// Used when the query includes a JOIN with events table to get event_ulid
func convertGetReviewQueueEntryRow(row GetReviewQueueEntryRow) *events.ReviewQueueEntry {
	return convertReviewQueueRowGeneric(row)
}

// occurrenceRowToOccurrence maps the common occurrence fields from an occurrence DB row
// (fields shared by InsertOccurrenceRow, UpdateOccurrenceByIDRow, GetOccurrenceByIDRow)
// into the domain Occurrence struct.  The venueULID arg comes from a separate column
// (places.ulid) available in GetOccurrenceByIDRow but not the others — callers pass ""
// when not available.
func occurrenceRowToOccurrence(
	id pgtype.UUID,
	eventID pgtype.UUID,
	startTime pgtype.Timestamptz,
	endTime pgtype.Timestamptz,
	timezone string,
	isAllDay bool,
	venueWithheld bool,
	virtualLocationWithheld bool,
	localDate pgtype.Date,
	localEndDate pgtype.Date,
	doorTime pgtype.Timestamptz,
	venueID pgtype.UUID,
	venueULID pgtype.Text,
	virtualUrl pgtype.Text,
	ticketUrl pgtype.Text,
	priceMin pgtype.Numeric,
	priceMax pgtype.Numeric,
	priceCurrency pgtype.Text,
	availability pgtype.Text,
) *events.Occurrence {
	occ := &events.Occurrence{
		Timezone:                timezone,
		IsAllDay:                isAllDay,
		VenueWithheld:           venueWithheld,
		VirtualLocationWithheld: virtualLocationWithheld,
		PriceCurrency:           pgtextToString(priceCurrency),
		Availability:            pgtextToString(availability),
	}
	// UUID → string
	if id.Valid {
		occ.ID = fmt.Sprintf("%x-%x-%x-%x-%x", id.Bytes[0:4], id.Bytes[4:6], id.Bytes[6:8], id.Bytes[8:10], id.Bytes[10:16])
	}
	// VenueID (UUID)
	if venueID.Valid {
		venueIDStr := fmt.Sprintf("%x-%x-%x-%x-%x", venueID.Bytes[0:4], venueID.Bytes[4:6], venueID.Bytes[6:8], venueID.Bytes[8:10], venueID.Bytes[10:16])
		occ.VenueID = &venueIDStr
	}
	// VenueULID (from JOIN with places)
	if venueULID.Valid && venueULID.String != "" {
		s := venueULID.String
		occ.VenueULID = &s
	}
	// Timestamps
	if startTime.Valid {
		occ.StartTime = startTime.Time
	}
	if endTime.Valid {
		t := endTime.Time
		occ.EndTime = &t
	}
	if localDate.Valid {
		occ.LocalDate = localDate.Time
	}
	if localEndDate.Valid {
		t := localEndDate.Time
		occ.LocalEndDate = &t
	}
	if doorTime.Valid {
		t := doorTime.Time
		occ.DoorTime = &t
	}
	// Optional text fields
	if virtualUrl.Valid {
		s := virtualUrl.String
		occ.VirtualURL = &s
	}
	if ticketUrl.Valid {
		occ.TicketURL = ticketUrl.String
	}
	// Price
	occ.PriceMin = numericToFloat64Ptr(priceMin)
	occ.PriceMax = numericToFloat64Ptr(priceMax)
	_ = eventID // not populated on Occurrence domain struct
	return occ
}

// InsertOccurrence inserts a new occurrence for the given event and returns the created
// domain Occurrence (including the generated UUID).
func (r *EventRepository) InsertOccurrence(ctx context.Context, params events.OccurrenceCreateParams) (*events.Occurrence, error) {
	queries := Queries{db: r.queryer()}

	var p InsertOccurrenceParams

	if err := p.EventID.Scan(params.EventID); err != nil {
		return nil, fmt.Errorf("invalid event ID: %w", err)
	}
	p.StartTime = pgtype.Timestamptz{Time: params.StartTime, Valid: true}
	if params.EndTime != nil {
		p.EndTime = pgtype.Timestamptz{Time: *params.EndTime, Valid: true}
	}
	p.Timezone = params.Timezone
	if params.DoorTime != nil {
		p.DoorTime = pgtype.Timestamptz{Time: *params.DoorTime, Valid: true}
	}
	if params.VenueID != nil {
		if err := p.VenueID.Scan(*params.VenueID); err != nil {
			return nil, fmt.Errorf("invalid venue ID: %w", err)
		}
	}
	if params.VirtualURL != nil {
		p.VirtualUrl = pgtype.Text{String: *params.VirtualURL, Valid: true}
	}
	if params.TicketURL != nil {
		p.TicketUrl = pgtype.Text{String: *params.TicketURL, Valid: true}
	}
	if params.PriceMin != nil {
		if err := p.PriceMin.Scan(*params.PriceMin); err != nil {
			return nil, fmt.Errorf("invalid price_min: %w", err)
		}
	}
	if params.PriceMax != nil {
		if err := p.PriceMax.Scan(*params.PriceMax); err != nil {
			return nil, fmt.Errorf("invalid price_max: %w", err)
		}
	}
	p.PriceCurrency = params.PriceCurrency
	p.Availability = params.Availability
	p.IsAllDay = params.IsAllDay
	p.VirtualLocationWithheld = params.VirtualLocationWithheld

	row, err := queries.InsertOccurrence(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("insert occurrence: %w", err)
	}

	return occurrenceRowToOccurrence(
		row.ID, row.EventID,
		row.StartTime, row.EndTime,
		row.Timezone,
		row.IsAllDay, row.VenueWithheld, row.VirtualLocationWithheld,
		row.LocalDate, row.LocalEndDate,
		row.DoorTime,
		row.VenueID, pgtype.Text{String: row.VenueUlid, Valid: row.VenueUlid != ""},
		row.VirtualUrl, row.TicketUrl,
		row.PriceMin, row.PriceMax, row.PriceCurrency, row.Availability,
	), nil
}

// GetOccurrenceByID fetches a single occurrence by its UUID, scoped to the given event.
// Returns ErrNotFound if the row does not exist or belongs to a different event.
func (r *EventRepository) GetOccurrenceByID(ctx context.Context, eventID string, occurrenceID string) (*events.Occurrence, error) {
	queries := Queries{db: r.queryer()}

	var p GetOccurrenceByIDParams
	if err := p.ID.Scan(occurrenceID); err != nil {
		return nil, fmt.Errorf("invalid occurrence ID: %w", err)
	}
	if err := p.EventID.Scan(eventID); err != nil {
		return nil, fmt.Errorf("invalid event ID: %w", err)
	}

	row, err := queries.GetOccurrenceByID(ctx, p)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("get occurrence by ID: %w", err)
	}

	return occurrenceRowToOccurrence(
		row.ID, row.EventID,
		row.StartTime, row.EndTime,
		row.Timezone,
		row.IsAllDay, row.VenueWithheld, row.VirtualLocationWithheld,
		row.LocalDate, row.LocalEndDate,
		row.DoorTime,
		row.VenueID, row.VenueUlid,
		row.VirtualUrl, row.TicketUrl,
		row.PriceMin, row.PriceMax, row.PriceCurrency, row.Availability,
	), nil
}

// UpdateOccurrence applies a PATCH-semantic partial update to an occurrence, scoped to the given event.
// Returns ErrNotFound if the row does not exist or belongs to a different event.
func (r *EventRepository) UpdateOccurrence(ctx context.Context, eventID string, occurrenceID string, params events.OccurrenceUpdateParams) (*events.Occurrence, error) {
	queries := Queries{db: r.queryer()}

	var p UpdateOccurrenceByIDParams
	if err := p.ID.Scan(occurrenceID); err != nil {
		return nil, fmt.Errorf("invalid occurrence ID: %w", err)
	}
	if err := p.EventID.Scan(eventID); err != nil {
		return nil, fmt.Errorf("invalid event ID: %w", err)
	}

	if params.StartTime != nil {
		p.StartTime = pgtype.Timestamptz{Time: *params.StartTime, Valid: true}
	}
	p.EndTimeSet = pgtype.Bool{Bool: params.EndTimeSet, Valid: params.EndTimeSet}
	if params.EndTimeSet && params.EndTime != nil {
		p.EndTime = pgtype.Timestamptz{Time: *params.EndTime, Valid: true}
	}
	if params.Timezone != nil {
		p.Timezone = pgtype.Text{String: *params.Timezone, Valid: true}
	}
	p.DoorTimeSet = pgtype.Bool{Bool: params.DoorTimeSet, Valid: params.DoorTimeSet}
	if params.DoorTimeSet && params.DoorTime != nil {
		p.DoorTime = pgtype.Timestamptz{Time: *params.DoorTime, Valid: true}
	}
	p.VenueIDSet = pgtype.Bool{Bool: params.VenueIDSet, Valid: params.VenueIDSet}
	if params.VenueIDSet && params.VenueID != nil {
		if err := p.VenueID.Scan(*params.VenueID); err != nil {
			return nil, fmt.Errorf("invalid venue ID: %w", err)
		}
	}
	p.PublishVenue = pgtype.Bool{Bool: params.PublishVenue, Valid: params.PublishVenue}
	p.VirtualUrlSet = pgtype.Bool{Bool: params.VirtualURLSet, Valid: params.VirtualURLSet}
	if params.VirtualURLSet && params.VirtualURL != nil {
		p.VirtualUrl = pgtype.Text{String: *params.VirtualURL, Valid: true}
	}
	p.TicketUrlSet = pgtype.Bool{Bool: params.TicketURLSet, Valid: params.TicketURLSet}
	if params.TicketURLSet && params.TicketURL != nil {
		p.TicketUrl = pgtype.Text{String: *params.TicketURL, Valid: true}
	}
	p.PriceMinSet = pgtype.Bool{Bool: params.PriceMinSet, Valid: params.PriceMinSet}
	if params.PriceMinSet && params.PriceMin != nil {
		if err := p.PriceMin.Scan(*params.PriceMin); err != nil {
			return nil, fmt.Errorf("invalid price_min: %w", err)
		}
	}
	p.PriceMaxSet = pgtype.Bool{Bool: params.PriceMaxSet, Valid: params.PriceMaxSet}
	if params.PriceMaxSet && params.PriceMax != nil {
		if err := p.PriceMax.Scan(*params.PriceMax); err != nil {
			return nil, fmt.Errorf("invalid price_max: %w", err)
		}
	}
	if params.PriceCurrency != nil {
		p.PriceCurrency = pgtype.Text{String: *params.PriceCurrency, Valid: true}
	}
	if params.Availability != nil {
		p.Availability = pgtype.Text{String: *params.Availability, Valid: true}
	}
	if params.IsAllDay != nil {
		p.IsAllDay = pgtype.Bool{Bool: *params.IsAllDay, Valid: true}
	}

	row, err := queries.UpdateOccurrenceByID(ctx, p)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, events.ErrNotFound
		}
		return nil, fmt.Errorf("update occurrence: %w", err)
	}

	return occurrenceRowToOccurrence(
		row.ID, row.EventID,
		row.StartTime, row.EndTime,
		row.Timezone,
		row.IsAllDay, row.VenueWithheld, row.VirtualLocationWithheld,
		row.LocalDate, row.LocalEndDate,
		row.DoorTime,
		row.VenueID, pgtype.Text{String: row.VenueUlid, Valid: row.VenueUlid != ""},
		row.VirtualUrl, row.TicketUrl,
		row.PriceMin, row.PriceMax, row.PriceCurrency, row.Availability,
	), nil
}

// DeleteOccurrenceByID deletes a single occurrence row by its UUID, scoped to the given event.
// Returns ErrNotFound if the row does not exist or belongs to a different event.
func (r *EventRepository) DeleteOccurrenceByID(ctx context.Context, eventID string, occurrenceID string) error {
	queries := Queries{db: r.queryer()}

	var p DeleteOccurrenceByIDParams
	if err := p.ID.Scan(occurrenceID); err != nil {
		return fmt.Errorf("invalid occurrence ID: %w", err)
	}
	if err := p.EventID.Scan(eventID); err != nil {
		return fmt.Errorf("invalid event ID: %w", err)
	}

	_, err := queries.DeleteOccurrenceByID(ctx, p)
	if err != nil {
		if err == pgx.ErrNoRows {
			return events.ErrNotFound
		}
		return fmt.Errorf("delete occurrence: %w", err)
	}
	return nil
}

// CountOccurrences returns the number of occurrences for the event identified by eventID (UUID).
func (r *EventRepository) CountOccurrences(ctx context.Context, eventID string) (int64, error) {
	queries := Queries{db: r.queryer()}

	var id pgtype.UUID
	if err := id.Scan(eventID); err != nil {
		return 0, fmt.Errorf("invalid event ID: %w", err)
	}

	count, err := queries.CountOccurrencesByEventID(ctx, id)
	if err != nil {
		return 0, fmt.Errorf("count occurrences: %w", err)
	}
	return count, nil
}

// CheckOccurrenceOverlapExcluding returns true if [startTime, endTime) overlaps any existing
// occurrence on the given event, excluding the occurrence identified by excludeOccurrenceID.
func (r *EventRepository) CheckOccurrenceOverlapExcluding(ctx context.Context, eventID string, startTime time.Time, endTime *time.Time, excludeOccurrenceID string) (bool, error) {
	queryer := r.queryer()

	var eventUUID pgtype.UUID
	if err := eventUUID.Scan(eventID); err != nil {
		return false, fmt.Errorf("invalid event ID: %w", err)
	}
	var excludeUUID pgtype.UUID
	if err := excludeUUID.Scan(excludeOccurrenceID); err != nil {
		return false, fmt.Errorf("invalid occurrence ID: %w", err)
	}

	var overlaps bool
	var err error
	if endTime == nil {
		err = queryer.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1
    FROM event_occurrences
    WHERE event_id = $1
      AND id != $3
      AND (
          (end_time IS NOT NULL AND $2 >= start_time AND $2 < end_time)
       OR (end_time IS NULL AND start_time = $2)
      )
)`, eventUUID, startTime, excludeUUID).Scan(&overlaps)
	} else {
		err = queryer.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1
    FROM event_occurrences
    WHERE event_id = $1
      AND id != $4
      AND (
          (end_time IS NOT NULL AND $2 < end_time AND $3 > start_time)
       OR (end_time IS NULL AND start_time >= $2 AND start_time < $3)
      )
)`, eventUUID, startTime, *endTime, excludeUUID).Scan(&overlaps)
	}
	if err != nil {
		return false, fmt.Errorf("check occurrence overlap excluding: %w", err)
	}
	return overlaps, nil
}

// GetEventSourceLicensePolicy reads the canonical source registry declaration.
// Legacy rows with no explicit licence retain the ordinary ingest default.
func (r *EventRepository) GetEventSourceLicensePolicy(ctx context.Context, sourceID string) (events.LicenseAttribution, error) {
	var id pgtype.UUID
	if err := id.Scan(sourceID); err != nil {
		return events.LicenseAttribution{}, fmt.Errorf("read source licence policy: %w", err)
	}
	row, err := (&Queries{db: r.queryer()}).GetEventSourceLicensePolicy(ctx, id)
	if err != nil {
		return events.LicenseAttribution{}, fmt.Errorf("read source licence policy: %w", err)
	}
	policy, ok := events.ResolveLicense(row.LicenseUrl)
	if row.LicenseUrl == "" && (row.LicenseType == "CC0" || row.LicenseType == "unknown") {
		return events.LicenseAttribution{}, nil
	}
	expected := map[string]string{
		"CC0": events.LicenseCC0, "CC-BY": events.LicenseCCBY, "OGL-Toronto": events.LicenseToronto,
	}
	if !ok || row.LicenseUrl == "" || (row.LicenseType != "unknown" && expected[row.LicenseType] != policy.License) {
		return events.LicenseAttribution{License: "unknown"}, nil
	}
	policy.SourceURL = row.FeedUrl
	policy.AttributionText = row.AttributionText
	policy.AttributionURL = row.AttributionUrl
	return policy, nil
}

// FindPlaceByNameAndLocality uses the same reconciliation key as UpsertPlace
// and resolves unambiguous merged aliases to their live canonical place.
func (r *EventRepository) FindPlaceByNameAndLocality(ctx context.Context, name, locality, region string) (*events.PlaceRecord, error) {
	row, err := (&Queries{db: r.queryer()}).FindEventPlaceByNameAndLocality(ctx, FindEventPlaceByNameAndLocalityParams{
		Name: name, Locality: pgtype.Text{String: locality, Valid: true}, Region: pgtype.Text{String: region, Valid: true},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, events.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup place by normalized name: %w", err)
	}
	return &events.PlaceRecord{
		ID:              row.ID.String(),
		ULID:            row.Ulid,
		Name:            row.Name,
		AddressLocality: row.AddressLocality.String,
		AddressRegion:   row.AddressRegion.String,
	}, nil
}

func (r *EventRepository) EventSuppressesCrossWeekWarning(ctx context.Context, eventID string) (bool, error) {
	var id pgtype.UUID
	if err := id.Scan(eventID); err != nil {
		return false, fmt.Errorf("parse event ID: %w", err)
	}
	return (&Queries{db: r.queryer()}).EventSuppressesCrossWeekWarning(ctx, id)
}
