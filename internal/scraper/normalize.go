package scraper

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Togather-Foundation/server/internal/domain/events"
)

// rawEvent is an intermediate struct that can unmarshal all the variant
// JSON-LD shapes emitted by schema.org structured data.
type rawEvent struct {
	AtType              json.RawMessage `json:"@type"`
	AtID                string          `json:"@id"`
	Name                json.RawMessage `json:"name"`        // may be string or {"@value":"..."}
	Description         json.RawMessage `json:"description"` // may be string or {"@value":"..."}
	StartDate           json.RawMessage `json:"startDate"`   // may be string or {"@type":"Date","@value":"..."}
	EndDate             json.RawMessage `json:"endDate"`     // same
	DoorTime            json.RawMessage `json:"doorTime"`    // same
	AttendanceMode      json.RawMessage `json:"eventAttendanceMode"`
	Location            json.RawMessage `json:"location"`            // may be string or Place object
	Organizer           json.RawMessage `json:"organizer"`           // may be object or array
	Image               json.RawMessage `json:"image"`               // may be string or ImageObject
	URL                 json.RawMessage `json:"url"`                 // may be string
	Offers              json.RawMessage `json:"offers"`              // may be object or array
	Keywords            json.RawMessage `json:"keywords"`            // may be string or []string
	InLanguage          json.RawMessage `json:"inLanguage"`          // may be string or []string
	IsAccessibleForFree json.RawMessage `json:"isAccessibleForFree"` // may be bool or "True"/"False"
	SameAs              json.RawMessage `json:"sameAs"`              // may be string or []string
	Identifier          json.RawMessage `json:"identifier"`          // may be string or {"@value":"..."}
	SubEvent            json.RawMessage `json:"subEvent"`            // may be object or array of Event objects
}

// NormalizeJSONLDEvent converts a raw JSON-LD Event object (schema.org) to an
// EventInput suitable for submission to the SEL ingest API.
func NormalizeJSONLDEvent(raw json.RawMessage, source SourceConfig) (events.EventInput, error) {
	var re rawEvent
	if err := json.Unmarshal(raw, &re); err != nil {
		return events.EventInput{}, fmt.Errorf("unmarshal raw event: %w", err)
	}

	name := decodeEventText(extractStringValue(re.Name))
	if name == "" {
		return events.EventInput{}, fmt.Errorf("event has no name")
	}

	startDate := parseDate(re.StartDate)
	if startDate == "" {
		return events.EventInput{}, fmt.Errorf("event has no startDate")
	}

	endDate := parseDate(re.EndDate)

	// Detect year-inferred dates: if the raw date string lacks an explicit
	// 4-digit year, the downstream date normalizer will use inferYear.
	yearWasInferred := !yearPattern.MatchString(startDate)
	if endDate != "" && !yearPattern.MatchString(endDate) {
		yearWasInferred = true
	}

	urlStr := extractStringValue(re.URL)

	types, err := jsonLDTypes(re.AtType)
	if err != nil {
		return events.EventInput{}, fmt.Errorf("unmarshal raw event @type: %w", err)
	}
	eventType := schemaEventType(types)
	if eventType == "" {
		eventType = "Event"
		if len(types) > 0 && types[0] != "" {
			eventType = types[0]
		}
	}

	multiSessionThreshold, err := parseMultiSessionThreshold(source.MultiSessionDurationThreshold)
	if err != nil {
		return events.EventInput{}, err
	}

	loc := parseLocation(re.Location)
	offers := parseOffer(re.Offers)
	var attendanceMode string
	var virtualLocation *events.VirtualLocationInput
	if cfg := source.Selectors.JSONLDDetails; cfg != nil && cfg.OnlineOnly != nil {
		attendanceMode = jsonLDAttendanceMode(re.AttendanceMode)
		loc = jsonLDPhysicalLocation(re.Location, cfg.OnlineLocationPlaceholder)
		if pageURL, err := url.Parse(urlStr); err == nil {
			registration := ""
			if offers != nil {
				registration = offers.URL
			}
			virtualLocation = enrichPublicVirtualLocation(re.Location, pageURL, nil, registration)
		}
	}
	if loc == nil && attendanceMode != events.AttendanceModeOnline {
		loc = source.DefaultLocation.ToPlaceInput()
	}

	evt := events.EventInput{
		Type:                          eventType,
		Name:                          name,
		Description:                   decodeEventText(extractStringValue(re.Description)),
		StartDate:                     startDate,
		EndDate:                       endDate,
		DoorTime:                      parseDate(re.DoorTime),
		Location:                      loc,
		AttendanceMode:                attendanceMode,
		VirtualLocation:               virtualLocation,
		Organizer:                     parseOrganizer(re.Organizer),
		Image:                         parseImage(re.Image),
		URL:                           urlStr,
		Offers:                        offers,
		Keywords:                      parseStringOrArray(re.Keywords),
		InLanguage:                    parseStringOrArray(re.InLanguage),
		IsAccessibleForFree:           parseBool(re.IsAccessibleForFree),
		SameAs:                        parseStringOrArray(re.SameAs),
		License:                       source.License,
		AttributionText:               source.AttributionText,
		AttributionURL:                source.AttributionURL,
		SkipMultiSessionCheck:         source.SkipMultiSessionCheck,
		MultiSessionDurationThreshold: multiSessionThreshold,
		SuppressReviewWarnings:        source.SuppressReviewWarnings,
		Source: &events.SourceInput{
			URL:             source.URL,
			EventID:         eventIDForJSONLD(raw, urlStr, source.URL),
			Name:            source.Name,
			License:         source.License,
			AttributionText: source.AttributionText,
			AttributionURL:  source.AttributionURL,
		},
		YearWasInferred: yearWasInferred,
	}

	// Unfold subEvent objects into Occurrences.
	if subs := parseSubEvents(re.SubEvent); len(subs) > 0 {
		if occs := occurrencesFromRawMessages(subs); len(occs) > 0 {
			evt.Occurrences = occs
		}
	}

	// Apply per-source default event_domain if none was set from JSON-LD @type.
	if evt.EventDomain == "" && source.Domain != "" {
		evt.EventDomain = source.Domain
	}

	return evt, nil
}

// parseSubEvents splits a JSON-LD subEvent field into individual raw JSON
// objects suitable for date extraction. It does NOT validate @type — the
// caller is responsible for unmarshalling each returned message.
//
// Input shapes handled:
//   - Single JSON object → returned as a one-element slice
//   - JSON array of objects → each non-string element returned
//   - Single string / array of strings (URL references) → skipped (nil)
//   - nil, empty, or "null" → nil
//
// Returns nil (not an empty slice) when no usable objects are found.
func parseSubEvents(raw json.RawMessage) []json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}

	// Try as array first.
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		var arr []json.RawMessage
		if err := json.Unmarshal(raw, &arr); err != nil {
			return nil
		}
		var result []json.RawMessage
		for _, item := range arr {
			// Skip string-only items (URL references).
			var s string
			if json.Unmarshal(item, &s) == nil {
				continue
			}
			result = append(result, item)
		}
		if len(result) == 0 {
			return nil
		}
		return result
	}

	// Try as single object (not a string).
	var s string
	if json.Unmarshal(raw, &s) == nil {
		// It's a plain string URL reference — skip.
		return nil
	}

	// Single object.
	return []json.RawMessage{raw}
}

// occurrencesFromRawMessages extracts OccurrenceInput values from a slice of
// raw JSON-LD event messages. Each message is partially unmarshalled to read
// startDate, endDate, and doorTime. Messages without a startDate are skipped.
//
// This helper is shared by NormalizeJSONLDEvent (for subEvent unfolding) and
// groupJSONLDEvents (for URL+Name multi-occurrence consolidation).
func occurrencesFromRawMessages(raws []json.RawMessage) []events.OccurrenceInput {
	var occs []events.OccurrenceInput
	for _, raw := range raws {
		var re struct {
			StartDate json.RawMessage `json:"startDate"`
			EndDate   json.RawMessage `json:"endDate"`
			DoorTime  json.RawMessage `json:"doorTime"`
		}
		if err := json.Unmarshal(raw, &re); err != nil {
			continue
		}
		sd := parseDate(re.StartDate)
		if sd == "" {
			continue
		}
		ed := parseDate(re.EndDate)

		yearWasInferred := !yearPattern.MatchString(sd)
		if ed != "" && !yearPattern.MatchString(ed) {
			yearWasInferred = true
		}

		occs = append(occs, events.OccurrenceInput{
			StartDate:       sd,
			EndDate:         ed,
			DoorTime:        parseDate(re.DoorTime),
			YearWasInferred: yearWasInferred,
		})
	}
	return occs
}

// RawEvent holds extracted fields, including plain text from HTML selectors.
type RawEvent struct {
	SourceEventID   string
	RegistrationURL string
	Place           *events.PlaceInput
	VirtualLocation *events.VirtualLocationInput
	AttendanceMode  string
	VenueDisclosure string
	PublicLocality  *events.PublicLocality
	OccurrenceID    string
	ExplicitDate    *ExplicitDateValues
	Name            string
	StartDate       string
	EndDate         string
	Location        string
	Description     string
	URL             string
	Image           string
	// DateParts holds text extracted from date_selectors (one entry per
	// selector). When populated, the smart date assembler combines these
	// into RFC 3339 start/end dates, replacing StartDate/EndDate.
	DateParts []string
	// YearWasInferred is set by the date normalizer when the source date
	// lacks an explicit year and inferYear() was used.
	YearWasInferred bool
	// originalName preserves grouping and fallback source identity for
	// names decoded from a headless JSON response.
	originalName string
	enrichment   enrichTiming
}

func (raw RawEvent) sourceIdentityName() string {
	if raw.originalName != "" {
		return raw.originalName
	}
	return raw.Name
}

// NormalizeRawEvent converts a CSS-extracted RawEvent to EventInput.
// More lenient than JSON-LD normalization since Tier 1 data is unstructured.
//
// Date handling: when DateParts is populated (from date_selectors config),
// the smart date assembler combines the parts into RFC 3339. Otherwise,
// StartDate/EndDate are normalized from human-readable text to RFC 3339 as
// a fallback. If the date is already RFC 3339, it passes through unchanged.
func NormalizeRawEvent(raw RawEvent, source SourceConfig, now time.Time) (events.EventInput, error) {
	if source.Selectors.OccurrenceID != "" && raw.OccurrenceID == "" {
		return events.EventInput{}, fmt.Errorf("raw event has no configured occurrence ID")
	}
	if raw.Name == "" {
		return events.EventInput{}, fmt.Errorf("raw event has no name")
	}

	// Normalize dates: DateParts → assemble, or StartDate/EndDate → fuzzy parse.
	startDate, endDate, yearWasInferred := normalizeStartDate(raw, source.GetTimezone(), now)

	if startDate == "" {
		return events.EventInput{}, fmt.Errorf("raw event has no startDate: %q", raw.StartDate)
	}
	if source.Selectors.OccurrenceIDFromStart {
		id, err := occurrenceIDFromStart(raw, startDate, yearWasInferred)
		if err != nil {
			return events.EventInput{}, err
		}
		raw.OccurrenceID = id
	}

	multiSessionThreshold, err := parseMultiSessionThreshold(source.MultiSessionDurationThreshold)
	if err != nil {
		return events.EventInput{}, err
	}

	return events.EventInput{
		Type:                          "Event",
		Name:                          raw.Name,
		StartDate:                     startDate,
		EndDate:                       endDate,
		DoorTime:                      explicitDoorTime(raw, source.GetTimezone(), now),
		AllDay:                        rawEventIsAllDay(raw),
		Description:                   raw.Description,
		URL:                           raw.URL,
		Image:                         raw.Image,
		Location:                      rawPlace(raw, source),
		VirtualLocation:               raw.VirtualLocation,
		AttendanceMode:                raw.AttendanceMode,
		VenueDisclosure:               raw.VenueDisclosure,
		PublicLocality:                raw.PublicLocality,
		Offers:                        rawRegistrationOffer(raw),
		Organizer:                     rawOrganizer(source),
		License:                       source.License,
		AttributionText:               source.AttributionText,
		AttributionURL:                source.AttributionURL,
		SkipMultiSessionCheck:         source.SkipMultiSessionCheck,
		MultiSessionDurationThreshold: multiSessionThreshold,
		SuppressReviewWarnings:        source.SuppressReviewWarnings,
		Source: &events.SourceInput{
			URL:             source.URL,
			EventID:         eventIDFromRaw(raw, source),
			Name:            source.Name,
			License:         source.License,
			AttributionText: source.AttributionText,
			AttributionURL:  source.AttributionURL,
		},
		EventDomain:     source.Domain,
		YearWasInferred: yearWasInferred,
	}, nil
}

// rawEventIsAllDay reports whether a raw source event should be marked all-day:
// either its DateParts or its StartDate carry no time component.
func rawEventIsAllDay(raw RawEvent) bool {
	if raw.enrichment.startDate != "" {
		return sourceValueIsAllDay(raw.enrichment.startDate)
	}
	if raw.ExplicitDate != nil {
		return raw.ExplicitDate.StartTime == "" && (!raw.ExplicitDate.UseDoorsAsStart || raw.ExplicitDate.DoorsTime == "")
	}
	if len(raw.DateParts) > 0 {
		return datePartsAreAllDay(raw.DateParts)
	}
	return sourceValueIsAllDay(raw.StartDate)
}

// consolidateOccurrences takes a set of RawEvents that were extracted from the same
// event_list container (and thus share Name, Location, Description, URL, and Image),
// and consolidates them into a single EventInput with multiple occurrences.
//
// This handles the multi-row date table case where a show detail page lists
// multiple performance dates (e.g., Luminato Festival with 3 performances per show).
//
// Returns the consolidated EventInput if there are multiple rows, or the original
// single event if there's only one.
func consolidateOccurrences(raws []RawEvent, source SourceConfig, now time.Time) (events.EventInput, error) {
	if len(raws) == 0 {
		return events.EventInput{}, fmt.Errorf("consolidateOccurrences: empty input")
	}

	// Normalize each raw event to get dates and build occurrence list.
	var occurrences []events.OccurrenceInput
	tz := source.GetTimezone()

	var anyYearInferred bool
	for _, raw := range raws {
		// Normalize the date parts for this row.
		startDate, endDate, yearInferred := normalizeStartDate(raw, tz, now)
		if startDate == "" {
			// Skip rows that don't have a valid start date.
			continue
		}
		if yearInferred {
			anyYearInferred = true
		}

		occ := events.OccurrenceInput{
			StartDate:       startDate,
			EndDate:         endDate,
			DoorTime:        explicitDoorTime(raw, tz, now),
			AllDay:          rawEventIsAllDay(raw),
			YearWasInferred: yearInferred,
		}
		occurrences = append(occurrences, occ)
	}

	if len(occurrences) == 0 && len(raws) > 0 {
		// All rows have non-parseable dates (e.g., "Every Day •Hours Vary").
		// This is a recurring/ongoing event — create a placeholder occurrence
		// at midnight today so it's clear this is a placeholder (not a specific time).
		// Span the whole day so the past-event guard does not drop an ongoing
		// event just because the scrape runs after midnight.
		loc := loadTimezone(tz)
		localNow := now.In(loc)
		midnight := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		occurrences = append(occurrences, events.OccurrenceInput{
			StartDate: midnight.Format(time.RFC3339),
			EndDate:   endOfDay(midnight, loc).Format(time.RFC3339),
		})
	}

	if len(occurrences) == 0 {
		return events.EventInput{}, fmt.Errorf("consolidateOccurrences: no valid dates found in any row")
	}

	// Use the first raw event's fields for the consolidated event.
	first := raws[0]
	multiSessionThreshold, err := parseMultiSessionThreshold(source.MultiSessionDurationThreshold)
	if err != nil {
		return events.EventInput{}, err
	}

	// Use the first occurrence's start date as the event's primary StartDate.
	// This is a convention for backward compatibility.
	startDate := ""
	if len(occurrences) > 0 {
		startDate = occurrences[0].StartDate
	}

	// Event-level all-day marker: set when every consolidated occurrence is
	// all-day, so a single-date table of date-only rows round-trips as all-day.
	allDay := len(occurrences) > 0
	for _, occ := range occurrences {
		if !occ.AllDay {
			allDay = false
			break
		}
	}

	input := events.EventInput{
		Type:                          "Event",
		Name:                          first.Name,
		StartDate:                     startDate,
		AllDay:                        allDay,
		Description:                   first.Description,
		URL:                           first.URL,
		Image:                         first.Image,
		Location:                      rawPlace(first, source),
		VirtualLocation:               first.VirtualLocation,
		AttendanceMode:                first.AttendanceMode,
		VenueDisclosure:               first.VenueDisclosure,
		PublicLocality:                first.PublicLocality,
		Offers:                        rawRegistrationOffer(first),
		Organizer:                     rawOrganizer(source),
		Occurrences:                   occurrences,
		License:                       source.License,
		AttributionText:               source.AttributionText,
		AttributionURL:                source.AttributionURL,
		SkipMultiSessionCheck:         source.SkipMultiSessionCheck,
		MultiSessionDurationThreshold: multiSessionThreshold,
		SuppressReviewWarnings:        source.SuppressReviewWarnings,
		Source: &events.SourceInput{
			URL:             source.URL,
			EventID:         eventIDFromRaw(first, source),
			Name:            source.Name,
			License:         source.License,
			AttributionText: source.AttributionText,
			AttributionURL:  source.AttributionURL,
		},
		EventDomain:     source.Domain,
		YearWasInferred: anyYearInferred,
	}

	return input, nil
}

// eventIDForJSONLD returns a stable dedup key for a JSON-LD event.
// Priority: @id (via extractEventID) → json-ld url field → page URL (source.URL fallback).
// The page URL is always set for sitemap sources (clone.URL = pageURL) and
// serves as a valid stable dedup key when no schema.org identifier is present.
func eventIDForJSONLD(raw json.RawMessage, urlStr, pageURL string) string {
	if id := extractEventID(raw); id != "" {
		return id
	}
	if urlStr != "" {
		return urlStr
	}
	return pageURL
}

// eventIDFromRaw returns a stable dedup key for a Tier 1 scraped event.
// Prefers the event URL. Falls back to a hash of name+startDate+sourceName.
func eventIDFromRaw(raw RawEvent, source SourceConfig) string {
	if raw.SourceEventID != "" {
		return raw.SourceEventID
	}
	if source.Selectors.OccurrenceID != "" || source.Selectors.OccurrenceIDFromStart {
		return "occurrence:" + raw.OccurrenceID
	}
	if raw.URL != "" {
		if mapping := source.Selectors.EventIDOrigin; mapping != nil {
			return mapping.sourceEventID(raw.URL)
		}
		return raw.URL
	}
	// Generate deterministic ID from available fields when URL is missing.
	h := fmt.Sprintf("%s|%s|%s", raw.sourceIdentityName(), raw.StartDate, source.Name)
	sum := 0
	for _, c := range h {
		sum = sum*31 + int(c)
	}
	return fmt.Sprintf("scraped:%s:%d", source.Name, sum)
}

func (mapping EventIDOriginConfig) sourceEventID(eventURL string) string {
	from, err := parseEventIDOrigin(mapping.From)
	if err != nil {
		return eventURL
	}
	published, err := url.Parse(eventURL)
	if err != nil || !sameOrigin(from, published) {
		return eventURL
	}
	if _, err := parseEventIDOrigin(mapping.To); err != nil {
		return eventURL
	}
	// Keep the published suffix byte for byte, including escaped path bytes
	// and query order. Those bytes participate in historical identity.
	authority := strings.Index(eventURL, "://") + len("://")
	suffix := strings.IndexAny(eventURL[authority:], "/?#")
	if suffix < 0 {
		return mapping.To
	}
	return mapping.To + eventURL[authority+suffix:]
}

func rawPlace(raw RawEvent, source SourceConfig) *events.PlaceInput {
	if raw.Place != nil {
		return raw.Place
	}
	if raw.Location != "" {
		return &events.PlaceInput{Name: raw.Location}
	}
	return source.DefaultLocation.ToPlaceInput()
}

func rawRegistrationOffer(raw RawEvent) *events.OfferInput {
	if raw.RegistrationURL == "" {
		return nil
	}
	return &events.OfferInput{URL: raw.RegistrationURL}
}

func rawOrganizer(source SourceConfig) *events.OrganizationInput {
	details := source.Selectors.DetailPages
	if details == nil || details.Organizer == nil {
		return nil
	}
	return &events.OrganizationInput{Name: details.Organizer.Name, URL: details.Organizer.URL}
}

// parseDate attempts to extract a date/datetime string from a json.RawMessage.
// It handles plain strings, {"@value":"..."}, and {"@type":"Date","@value":"..."}.
// It canonicalizes supported explicit offsets and passes other forms through.
func parseDate(raw json.RawMessage) string {
	value := extractStringValue(raw)
	if timestamp := normalizeZonedTimestamp(value); timestamp != "" {
		return timestamp
	}
	return value
}

// parseLocation converts a location JSON-LD value to a PlaceInput.
// Handles plain string names, Place objects with nested PostalAddress, and
// Place objects with flat address fields or geo coordinates.
func parseLocation(raw json.RawMessage) *events.PlaceInput {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}

	// Plain string → name-only place.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s != "" {
			return &events.PlaceInput{Name: s}
		}
		return nil
	}

	// Object — may be a single Place or an array; take the first element.
	raw = firstElement(raw)
	if raw == nil {
		return nil
	}

	var obj struct {
		AtID    string          `json:"@id"`
		Name    json.RawMessage `json:"name"`
		Address json.RawMessage `json:"address"`
		// Flat address fields (sometimes placed at top level).
		StreetAddress   json.RawMessage `json:"streetAddress"`
		AddressLocality json.RawMessage `json:"addressLocality"`
		AddressRegion   json.RawMessage `json:"addressRegion"`
		PostalCode      json.RawMessage `json:"postalCode"`
		AddressCountry  json.RawMessage `json:"addressCountry"`
		Geo             json.RawMessage `json:"geo"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}

	place := &events.PlaceInput{
		ID:   obj.AtID,
		Name: extractStringValue(obj.Name),
	}

	// Nested address object.
	if len(obj.Address) > 0 && string(obj.Address) != "null" {
		var addr struct {
			StreetAddress   json.RawMessage `json:"streetAddress"`
			AddressLocality json.RawMessage `json:"addressLocality"`
			AddressRegion   json.RawMessage `json:"addressRegion"`
			PostalCode      json.RawMessage `json:"postalCode"`
			AddressCountry  json.RawMessage `json:"addressCountry"`
		}
		if err := json.Unmarshal(obj.Address, &addr); err == nil {
			place.StreetAddress = extractStringValue(addr.StreetAddress)
			place.AddressLocality = extractStringValue(addr.AddressLocality)
			place.AddressRegion = extractStringValue(addr.AddressRegion)
			place.PostalCode = extractStringValue(addr.PostalCode)
			place.AddressCountry = extractStringValue(addr.AddressCountry)
		}
	}

	// Flat address fields override nested when nested is empty.
	if place.StreetAddress == "" {
		place.StreetAddress = extractStringValue(obj.StreetAddress)
	}
	if place.AddressLocality == "" {
		place.AddressLocality = extractStringValue(obj.AddressLocality)
	}
	if place.AddressRegion == "" {
		place.AddressRegion = extractStringValue(obj.AddressRegion)
	}
	if place.PostalCode == "" {
		place.PostalCode = extractStringValue(obj.PostalCode)
	}
	if place.AddressCountry == "" {
		place.AddressCountry = extractStringValue(obj.AddressCountry)
	}

	// Geo coordinates.
	if len(obj.Geo) > 0 && string(obj.Geo) != "null" {
		var geo struct {
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		}
		if err := json.Unmarshal(obj.Geo, &geo); err == nil {
			place.Latitude = geo.Latitude
			place.Longitude = geo.Longitude
		}
	}

	// Return nil if nothing useful was extracted.
	if place.Name == "" && place.StreetAddress == "" && place.AddressLocality == "" && place.ID == "" {
		return nil
	}
	return place
}

// parseOrganizer converts an organizer JSON-LD value to an OrganizationInput.
// Handles a single object or an array (uses first element).
func parseOrganizer(raw json.RawMessage) *events.OrganizationInput {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}

	raw = firstElement(raw)
	if raw == nil {
		return nil
	}

	var obj struct {
		AtID      string          `json:"@id"`
		Name      json.RawMessage `json:"name"`
		URL       json.RawMessage `json:"url"`
		Email     json.RawMessage `json:"email"`
		Telephone json.RawMessage `json:"telephone"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}

	org := &events.OrganizationInput{
		ID:        obj.AtID,
		Name:      extractStringValue(obj.Name),
		URL:       extractStringValue(obj.URL),
		Email:     extractStringValue(obj.Email),
		Telephone: extractStringValue(obj.Telephone),
	}

	if org.Name == "" && org.URL == "" && org.ID == "" {
		return nil
	}
	return org
}

// parseOffer converts an offers JSON-LD value to an OfferInput.
// Handles a single Offer object or an array (uses first element).
func parseOffer(raw json.RawMessage) *events.OfferInput {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}

	raw = firstElement(raw)
	if raw == nil {
		return nil
	}

	var obj struct {
		Price         json.RawMessage `json:"price"`
		PriceCurrency json.RawMessage `json:"priceCurrency"`
		URL           json.RawMessage `json:"url"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil
	}

	offer := &events.OfferInput{
		Price:         extractStringValue(obj.Price),
		PriceCurrency: extractStringValue(obj.PriceCurrency),
		URL:           extractStringValue(obj.URL),
	}

	if offer.Price == "" && offer.PriceCurrency == "" && offer.URL == "" {
		return nil
	}
	return offer
}

// parseImage extracts an image URL from a JSON-LD image value.
// Handles plain string URLs, ImageObject with "url", and ImageObject with "contentUrl".
func parseImage(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}

	// Plain string.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}

	// Array — try first element.
	raw = firstElement(raw)
	if raw == nil {
		return ""
	}

	var obj struct {
		URL        string `json:"url"`
		ContentURL string `json:"contentUrl"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	if obj.URL != "" {
		return obj.URL
	}
	return obj.ContentURL
}

// parseBool extracts a boolean from a JSON-LD value.
// Handles JSON booleans and string representations "True", "true", "False", "false".
func parseBool(raw json.RawMessage) *bool {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}

	// JSON bool.
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		result := b
		return &result
	}

	// String representation.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		switch strings.ToLower(s) {
		case "true":
			t := true
			return &t
		case "false":
			f := false
			return &f
		}
	}

	return nil
}

// parseStringOrArray extracts a []string from a JSON-LD value that may be a
// plain string or an array of strings.
func parseStringOrArray(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}

	// Try plain string.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if s == "" {
			return nil
		}
		return []string{s}
	}

	// Try array.
	var arr []string
	if err := json.Unmarshal(raw, &arr); err == nil {
		if len(arr) == 0 {
			return nil
		}
		return arr
	}

	return nil
}

// extractEventID attempts to find a stable external identifier for the event.
// Priority: @id → identifier → url.
func extractEventID(raw json.RawMessage) string {
	var obj struct {
		AtID       string          `json:"@id"`
		Identifier json.RawMessage `json:"identifier"`
		URL        json.RawMessage `json:"url"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}

	if obj.AtID != "" {
		return obj.AtID
	}

	if id := extractStringValue(obj.Identifier); id != "" {
		return id
	}

	if u := extractStringValue(obj.URL); u != "" {
		return u
	}

	return ""
}

// extractStringValue extracts a plain string from a json.RawMessage that may
// be a JSON string or a {"@value":"..."} object.
func extractStringValue(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}

	// Plain string.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}

	// {"@value":"..."} object.
	var obj struct {
		Value string `json:"@value"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return obj.Value
	}

	return ""
}

// firstElement returns the first element of a JSON array, or the original
// value if it is not an array. Returns nil if the array is empty.
func firstElement(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "[") {
		return raw
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil || len(arr) == 0 {
		return nil
	}
	return arr[0]
}

// HasTruncatedDescription reports whether desc appears to be truncated,
// indicated by ending with an ellipsis character or HTML entity.
func HasTruncatedDescription(desc string) bool {
	desc = strings.TrimSpace(desc)
	return strings.HasSuffix(desc, "…") || // U+2026
		strings.HasSuffix(desc, "...") ||
		strings.HasSuffix(desc, "\u2026")
}

// parseMultiSessionThreshold parses a Go duration string (e.g. "720h") from a
// SourceConfig and returns the duration. Returns 0 and no error when the value
// is empty (caller should use the default). Returns an error for non-empty but
// unparseable values.
func parseMultiSessionThreshold(raw string) (time.Duration, error) {
	if raw == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("parse multi_session_duration_threshold %q: %w", raw, err)
	}
	return d, nil
}
