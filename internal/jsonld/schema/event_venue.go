package schema

import "github.com/Togather-Foundation/server/internal/domain/events"

// EventVenueDisclosure describes a public city when a physical venue is gated.
type EventVenueDisclosure struct {
	VenueDisclosure string         `json:"sel:venueDisclosure,omitempty"`
	PublicLocality  *PostalAddress `json:"sel:publicLocality,omitempty"`
}

// EventVenueDisclosureFromEvent projects the venue disclosure of the displayed occurrence.
func EventVenueDisclosureFromEvent(event *events.Event) EventVenueDisclosure {
	return eventVenueDisclosure(event.VenueDisclosure, event.PublicLocality)
}

// EventVenueDisclosureFromOccurrence projects the venue disclosure of one occurrence.
func EventVenueDisclosureFromOccurrence(event *events.Event, occurrence events.Occurrence) EventVenueDisclosure {
	if !occurrence.VenueWithheld {
		return EventVenueDisclosure{}
	}
	return eventVenueDisclosure(events.VenueDisclosureRegistrationRequired, event.PublicLocality)
}

func eventVenueDisclosure(disclosure string, locality *events.PublicLocality) EventVenueDisclosure {
	if disclosure == "" || locality == nil {
		return EventVenueDisclosure{}
	}
	return EventVenueDisclosure{
		VenueDisclosure: disclosure,
		PublicLocality: NewPostalAddress(
			"", locality.AddressLocality, locality.AddressRegion, "", locality.AddressCountry,
		),
	}
}

// OffersFromOccurrence projects the available ticket and price information.
func OffersFromOccurrence(occ events.Occurrence) []Offer {
	if occ.TicketURL == "" && occ.PriceMin == nil {
		return nil
	}
	offer := NewOffer()
	offer.URL = occ.TicketURL
	offer.Price = occ.PriceMin
	offer.PriceCurrency = occ.PriceCurrency
	offer.Availability = occ.Availability
	return []Offer{*offer}
}
