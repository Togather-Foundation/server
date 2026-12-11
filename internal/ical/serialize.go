// Package ical provides ICS (iCalendar) serialization for Togather events.
//
// Serialization is built on top of github.com/arran4/golang-ical and produces
// standards-compliant .ics files. All datetime values are output in UTC.
package ical

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
	ics "github.com/arran4/golang-ical"
)

const (
	prodID       = "-//Togather//Togather Events//EN"
	version      = "2.0"
	calscale     = "GREGORIAN"
	methodKey    = "PUBLISH"
	domainSuffix = "togather.foundation"
)

// ErrUnavailableLicense indicates that the export cannot preserve the event terms.
var ErrUnavailableLicense = errors.New("event license cannot be represented in iCalendar")

// SerializeOptions holds optional settings for ICS serialization.
type SerializeOptions struct {
	// CalendarName is the X-WR-CALNAME property, shown by calendar clients.
	CalendarName string
	// CalendarDescription is the X-WR-CALDESC property, shown by calendar clients.
	CalendarDescription string
	// IncludeRRule controls RRULE emission for recurring events.
	// When true and an event has Recurrence != nil, a single VEVENT is emitted
	// with RRULE/EXDATE/RDATE properties instead of one VEVENT per occurrence.
	// Default false preserves Phase 2 wire compatibility.
	IncludeRRule bool
}

// SerializeResult contains the serialized ICS calendar and any warnings encountered.
type SerializeResult struct {
	// Data is the serialized ICS calendar in UTF-8.
	Data []byte
	// Warnings contains non-fatal issues encountered during serialization.
	// For example, when an occurrence's timezone cannot be loaded.
	Warnings []string
}

// SerializeEvents converts a slice of events into an ICS calendar.
//
// Each event must have at least one occurrence in Event.Occurrences.
// Events with empty occurrences or unavailable license terms are skipped.
//
// All datetime values in the output are in UTC, regardless of the
// occurrence's original timezone. If a timezone cannot be loaded,
// a warning is added to SerializeResult.Warnings.
//
// Built on top of github.com/arran4/golang-ical.
func SerializeEvents(evts []events.Event, opts SerializeOptions) (SerializeResult, error) {
	return serializeEventsCore(evts, opts)
}

// SerializeSingleEvent converts a single event into an ICS calendar.
//
// The event must have at least one occurrence in Event.Occurrences.
// It returns an error if the event has no occurrences.
//
// All datetime values in the output are in UTC, regardless of the
// occurrence's original timezone. If a timezone cannot be loaded,
// a warning is added to SerializeResult.Warnings.
//
// Built on top of github.com/arran4/golang-ical.
func SerializeSingleEvent(evt events.Event, opts SerializeOptions) (SerializeResult, error) {
	if !canExportEvent(evt) {
		return SerializeResult{}, ErrUnavailableLicense
	}
	return serializeEventsCore([]events.Event{evt}, opts)
}

func serializeEventsCore(evts []events.Event, opts SerializeOptions) (SerializeResult, error) {
	cal := ics.NewCalendar()
	cal.SetProductId(prodID)
	cal.SetVersion(version)
	cal.SetCalscale(calscale)
	cal.SetMethod(ics.Method(methodKey))

	if opts.CalendarName != "" {
		cal.SetXWRCalName(opts.CalendarName)
	}
	if opts.CalendarDescription != "" {
		cal.SetXWRCalDesc(opts.CalendarDescription)
	}

	var warnings []string

	for _, evt := range evts {
		occurrences := evt.Occurrences
		if len(occurrences) == 0 || !canExportEvent(evt) {
			continue
		}

		description := buildEventDescription(evt)
		if opts.IncludeRRule && evt.Recurrence != nil {
			ve := cal.AddEvent(fmt.Sprintf("%s@%s", evt.ULID, domainSuffix))

			firstOcc := occurrences[0]
			dtStart, warn := toUTCTime(firstOcc.StartTime, firstOcc.Timezone)
			if warn != "" {
				warnings = append(warnings, warn)
			}
			ve.SetStartAt(dtStart)

			if firstOcc.EndTime != nil {
				dtEnd, warn := toUTCTime(*firstOcc.EndTime, firstOcc.Timezone)
				if warn != "" {
					warnings = append(warnings, warn)
				}
				ve.SetEndAt(dtEnd)
			}

			ve.SetDtStampTime(time.Now().UTC())
			ve.SetSummary(evt.Name)

			if description != "" {
				ve.SetDescription(description)
			}

			location := buildEventLocation(evt, firstOcc)
			if location != "" {
				ve.SetLocation(location)
			}

			if firstOcc.TicketURL != "" {
				ve.SetURL(firstOcc.TicketURL)
			}

			ve.AddRrule(evt.Recurrence.RRule)

			for _, exDate := range evt.Recurrence.ExDates {
				if evt.Recurrence.TZID != "" {
					// RFC 5545 §3.3.5: TZID= and trailing Z are mutually exclusive.
					// When TZID is present, format as local time (no Z suffix).
					loc, err := time.LoadLocation(evt.Recurrence.TZID)
					if err != nil {
						loc = time.UTC
					}
					ve.AddExdate(exDate.In(loc).Format("20060102T150405"), ics.WithTZID(evt.Recurrence.TZID))
				} else {
					ve.AddExdate(exDate.UTC().Format("20060102T150405Z"))
				}
			}

			for _, rDate := range evt.Recurrence.RDates {
				if evt.Recurrence.TZID != "" {
					// RFC 5545 §3.3.5: TZID= and trailing Z are mutually exclusive.
					// When TZID is present, format as local time (no Z suffix).
					loc, err := time.LoadLocation(evt.Recurrence.TZID)
					if err != nil {
						loc = time.UTC
					}
					ve.AddRdate(rDate.In(loc).Format("20060102T150405"), ics.WithTZID(evt.Recurrence.TZID))
				} else {
					ve.AddRdate(rDate.UTC().Format("20060102T150405Z"))
				}
			}
		} else {
			for _, occ := range occurrences {
				uid := buildUID(evt.ULID, occ)
				ve := cal.AddEvent(uid)

				dtStart, warn := toUTCTime(occ.StartTime, occ.Timezone)
				if warn != "" {
					warnings = append(warnings, warn)
				}
				ve.SetStartAt(dtStart)

				if occ.EndTime != nil {
					dtEnd, warn := toUTCTime(*occ.EndTime, occ.Timezone)
					if warn != "" {
						warnings = append(warnings, warn)
					}
					ve.SetEndAt(dtEnd)
				}

				ve.SetDtStampTime(time.Now().UTC())

				ve.SetSummary(evt.Name)

				if description != "" {
					ve.SetDescription(description)
				}

				location := buildEventLocation(evt, occ)
				if location != "" {
					ve.SetLocation(location)
				}

				if occ.TicketURL != "" {
					ve.SetURL(occ.TicketURL)
				}
			}
		}
	}

	data := cal.Serialize()
	if data == "" {
		return SerializeResult{}, fmt.Errorf("serialize: empty result")
	}

	return SerializeResult{
		Data:     []byte(data),
		Warnings: warnings,
	}, nil
}

func canExportEvent(evt events.Event) bool {
	switch evt.LicenseStatus {
	case "", "cc0":
		license, supported := events.ResolveLicense(evt.LicenseURL)
		if !supported || license.License != events.LicenseCC0 {
			return false
		}
	case "attribution_required", "mixed", "cc-by":
		if len(evt.Attributions) == 0 {
			return false
		}
	default:
		return false
	}
	for _, entry := range evt.Attributions {
		license, supported := events.ResolveLicense(entry.LicenseURL)
		if !supported || license.License != entry.License {
			return false
		}
		switch entry.License {
		case events.LicenseCC0:
		case events.LicenseCCBY, events.LicenseToronto:
			if entry.AttributionText == "" || entry.LicenseURL == "" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func buildEventDescription(evt events.Event) string {
	var credits []string
	for _, credit := range evt.Attributions {
		if credit.AttributionText == "" {
			continue
		}
		lines := []string{credit.AttributionText}
		if validCalendarNoticeLink(credit.AttributionURL) {
			lines = append(lines, credit.AttributionURL)
		}
		if validCalendarNoticeLink(credit.SourceURL) && credit.SourceURL != credit.AttributionURL && credit.SourceURL != credit.LicenseURL {
			lines = append(lines, credit.SourceURL)
		}
		license, _ := events.ResolveLicense(credit.LicenseURL)
		if license.LicenseURL != credit.AttributionURL {
			lines = append(lines, license.LicenseURL)
		}
		credits = append(credits, strings.Join(lines, "\n"))
	}
	if len(credits) == 0 {
		return evt.Description
	}
	credits = append([]string{"Event information may have been adapted and combined from contributing sources."}, credits...)
	if evt.Description != "" {
		credits = append(credits, evt.Description)
	}
	return strings.Join(credits, "\n\n")
}

func validCalendarNoticeLink(raw string) bool {
	link, err := url.Parse(raw)
	return err == nil && (link.Scheme == "https" || link.Scheme == "http") &&
		link.Hostname() != "" && link.User == nil
}

func buildUID(eventULID string, occ events.Occurrence) string {
	if occ.ID != "" {
		return fmt.Sprintf("%s-%s@%s", eventULID, occ.ID, domainSuffix)
	}
	return fmt.Sprintf("%s@%s", eventULID, domainSuffix)
}

func toUTCTime(t time.Time, tz string) (time.Time, string) {
	if tz != "" {
		loc, err := time.LoadLocation(tz)
		if err == nil {
			return t.In(loc), ""
		}
	}
	return t.UTC(), ""
}

func buildEventLocation(evt events.Event, occ events.Occurrence) string {
	if occ.VenueULID != nil && *occ.VenueULID != "" {
		if evt.PrimaryVenueName != nil && *evt.PrimaryVenueName != "" {
			return *evt.PrimaryVenueName
		}
	}
	if occ.VirtualURL != nil && *occ.VirtualURL != "" {
		return *occ.VirtualURL
	}
	return ""
}
