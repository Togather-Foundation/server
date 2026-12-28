package events

import "fmt"

const VirtualLocationDisclosureRegistrationRequired = "registration_required"

func validateVirtualLocationDisclosure(input EventInput, allowTestDomains bool) error {
	switch input.VirtualLocationDisclosure {
	case "":
		return nil
	case VirtualLocationDisclosureRegistrationRequired:
	default:
		return ValidationError{Field: "virtualLocationDisclosure", Message: "invalid virtual location disclosure state"}
	}
	if input.AttendanceMode != AttendanceModeOnline || input.VenueDisclosure != "" {
		return ValidationError{Field: "eventAttendanceMode", Message: "withheld online access requires online-only attendance"}
	}
	if input.Location != nil {
		return ValidationError{Field: "location", Message: "must be omitted for online-only attendance"}
	}
	if input.VirtualLocation != nil {
		return ValidationError{Field: "virtualLocation", Message: "must be omitted when online access requires registration"}
	}
	registration := ""
	if input.Offers != nil {
		registration = input.Offers.URL
	}
	if err := validateRegistrationURL("offers.url", registration, allowTestDomains); err != nil {
		return err
	}
	for i, occ := range input.Occurrences {
		if occ.VenueID != "" {
			return ValidationError{Field: fmt.Sprintf("occurrences[%d].venueId", i), Message: "must be omitted for online-only attendance"}
		}
		if occ.VirtualURL != "" {
			return ValidationError{Field: fmt.Sprintf("occurrences[%d].virtualUrl", i), Message: "must be omitted when online access requires registration"}
		}
	}
	return nil
}

func validateWithheldVirtualOccurrence(venueID, virtualURL *string, registration string, allowTestDomains bool) error {
	if venueID != nil {
		return ValidationError{Field: "venue_ulid", Message: "must be omitted for online-only attendance"}
	}
	if virtualURL != nil {
		return ValidationError{Field: "virtual_url", Message: "must be omitted when online access requires registration"}
	}
	return validateRegistrationURL("ticket_url", registration, allowTestDomains)
}
