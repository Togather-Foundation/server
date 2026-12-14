package scraper

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Togather-Foundation/server/internal/domain/events"
)

func TestCivicTechTorontoJoinsUpcomingMeetupsByGuildURL(t *testing.T) {
	const feed = "https://civictech.ca/events/"
	const publicRecord = "https://guild.host/events/public-record"
	const gatedRecord = "https://guild.host/events/gated-record"
	const unknownRecord = "https://guild.host/events/unknown-venue"
	const otherRecord = "https://guild.host/events/different-slug"
	const privateStream = "https://link.civictech.ca/zoom"

	fixtures := map[string]string{
		feed: `<h2>Upcoming Meetups</h2><div id="meetupsGrid">
		<article><a href="/events/573/">Public record</a><a href="/events/573/">Duplicate link</a></article>
		<article><a href="/events/574/">Gated record</a></article>
		<article><a href="/events/575/">Unknown venue</a></article>
		<article><a href="/events/576/">Missing Guild match</a></article>
		</div><h2>Past Meetups</h2><div id="pastMeetupsList"><a href="/events/572/">Past record</a></div>`,
		civicTorontoArchive + "/_meetups/573.md": civicArchiveFixture(573, "Public record", publicRecord, "[[University Centre]]"),
		civicTorontoArchive + "/_meetups/574.md": civicArchiveFixture(574, "Gated record", gatedRecord, ""),
		civicTorontoArchive + "/_meetups/575.md": civicArchiveFixture(575, "Unknown venue", unknownRecord, ""),
		civicTorontoArchive + "/_meetups/576.md": civicArchiveFixture(576, "Missing Guild match", otherRecord, "[[University Centre]]"),
		civicTorontoArchive + "/_venues/University%20Centre.md": `---
title: University Centre
address: 55 St George St, Toronto, ON M5S 0C9
---
`,
		civicTorontoGuildCalendar: "BEGIN:VCALENDAR\r\nVERSION:2.0\r\n" +
			civicCalendarFixture("Same title as the other feeds", publicRecord, "20270113T000000Z") +
			civicCalendarFixture("Same title as the other feeds", gatedRecord, "20270113T010000Z") +
			civicCalendarFixture("Same title as the other feeds", unknownRecord, "20270113T020000Z") +
			civicCalendarFixture("Civic Meetup #576: Missing Guild match", "https://guild.host/events/some-other-event", "20270113T030000Z") +
			"END:VCALENDAR\r\n",
		publicRecord:  civicGuildFixture(publicRecord, privateStream, true, true),
		gatedRecord:   civicGuildFixture(gatedRecord, privateStream, true, true),
		unknownRecord: civicGuildFixture(unknownRecord, "", false, false),
	}
	client := &http.Client{Transport: icsTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/robots.txt" {
			return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
		}
		body, ok := fixtures[req.URL.String()]
		require.True(t, ok, "unexpected GET %s", req.URL)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(body)),
			Header:     make(http.Header),
		}, nil
	})}

	got, warnings, err := extractCivicTechToronto(context.Background(), client, SourceConfig{
		Name: "civic-tech-toronto", URL: feed, Domain: "community", Timezone: "America/Toronto",
	}, time.Date(2027, 1, 11, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Len(t, got, 2)

	physical := got[0]
	assert.Equal(t, "Public record", physical.Name)
	assert.Equal(t, "2027-01-12T19:00:00-05:00", physical.StartDate)
	assert.Equal(t, "2027-01-12T21:00:00-05:00", physical.EndDate)
	assert.Equal(t, feed+"573/", physical.URL)
	assert.Equal(t, "573", physical.Source.EventID)
	assert.Equal(t, feed, physical.Source.URL)
	assert.Equal(t, publicRecord, physical.Offers.URL)
	assert.Equal(t, events.AttendanceModeMixed, physical.AttendanceMode)
	assert.Nil(t, physical.VirtualLocation)
	assert.Empty(t, physical.VenueDisclosure)
	assert.Equal(t, &events.PlaceInput{
		Name: "University Centre", StreetAddress: "55 St George St", AddressLocality: "Toronto",
		AddressRegion: "ON", PostalCode: "M5S 0C9", AddressCountry: "CA",
	}, physical.Location)

	gated := got[1]
	assert.Equal(t, "2027-01-12T20:00:00-05:00", gated.StartDate)
	assert.Equal(t, gatedRecord, gated.Offers.URL)
	assert.Equal(t, events.VenueDisclosureRegistrationRequired, gated.VenueDisclosure)
	assert.Equal(t, &events.PublicLocality{AddressLocality: "Toronto", AddressRegion: "ON", AddressCountry: "CA"}, gated.PublicLocality)
	assert.Nil(t, gated.Location)
	assert.Nil(t, gated.VirtualLocation)
	assert.Contains(t, strings.Join(warnings, "\n"), "575")
	assert.Contains(t, strings.Join(warnings, "\n"), "576")
	for _, event := range got {
		_, err := events.ValidateEventInput(event, "toronto.togather.foundation")
		require.NoError(t, err)
	}
}

func TestCivicTechTorontoEmptyIndex(t *testing.T) {
	indexURL, err := url.Parse(civicTorontoIndex)
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		html string
		fail bool
	}{
		{name: "no upcoming cards", html: `<h2>Upcoming Meetups</h2><a href="https://guild.host/civic-tech-toronto/events">Events Registration Page</a>`},
		{name: "missing section", html: `<h2>Past Meetups</h2>`, fail: true},
		{name: "missing grid and Guild link", html: `<h2>Upcoming Meetups</h2>`, fail: true},
		{name: "grid missing meetup links", html: `<h2>Upcoming Meetups</h2><div id="meetupsGrid"><article>Event</article></div>`, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := goquery.NewDocumentFromReader(strings.NewReader(tc.html))
			require.NoError(t, err)
			ids, err := civicTorontoUpcomingIDs(doc, indexURL)
			if tc.fail {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Empty(t, ids)
		})
	}
}

func TestCivicTechTorontoRegistrationNeverBecomesVirtualLocation(t *testing.T) {
	registrationURL := "https://guild.host/events/meetup"
	streamURL := "https://link.civictech.ca/zoom"
	assert.Nil(t, virtualLocationFromGuild([]byte(`{"@type":"VirtualLocation","url":"https://guild.host/events/meetup?source=calendar"}`), registrationURL))
	assert.Equal(t, &events.VirtualLocationInput{Type: "VirtualLocation", URL: streamURL}, virtualLocationFromGuild([]byte(`{"@type":"VirtualLocation","url":"`+streamURL+`"}`), registrationURL))
}

func civicArchiveFixture(number int, topic, guildURL, venue string) string {
	return fmt.Sprintf("---\nnumber: %d\ndate: 2027-01-12\ntopic: %q\neventUrl: %s\nvenue: %q\n---\n", number, topic, guildURL, venue)
}

func civicCalendarFixture(summary, guildURL, start string) string {
	return fmt.Sprintf("BEGIN:VEVENT\r\nUID:%s\r\nSUMMARY:%s\r\nDTSTART:%s\r\nDURATION:PT2H\r\nURL:%s\r\nEND:VEVENT\r\n", guildURL, summary, start, guildURL)
}

func civicGuildFixture(eventURL, streamURL string, gateVenue, gateStream bool) string {
	var gateText string
	if gateVenue {
		gateText += "<p>Address available to attendees</p>"
	}
	if gateStream {
		gateText += "<p>Link available to attendees</p>"
	}
	return fmt.Sprintf(`<script type="application/ld+json">{"@type":"Event","url":%q,"eventAttendanceMode":"https://schema.org/MixedEventAttendanceMode","location":[{"@type":"VirtualLocation","url":%q}]}</script>%s`, eventURL, streamURL, gateText)
}
