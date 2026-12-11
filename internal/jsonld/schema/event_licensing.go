package schema

import (
	"net/url"
	"strings"

	"github.com/Togather-Foundation/server/internal/domain/events"
)

// EventLicensingFromEvent projects an event's licence and contribution notices.
func EventLicensingFromEvent(event *events.Event) EventLicensing {
	licensing := EventLicensing{LicenseStatus: event.LicenseStatus}
	terms, supported := events.ResolveLicense(event.LicenseURL)
	switch event.LicenseStatus {
	case "cc0":
		if supported && terms.License == events.LicenseCC0 {
			licensing.License = terms.LicenseURL
		} else {
			licensing.LicenseStatus = "unknown"
		}
	case "cc-by":
		if supported && terms.License == events.LicenseCCBY {
			licensing.License = terms.LicenseURL
		}
	case "attribution_required":
		if supported && (terms.License == events.LicenseCCBY || terms.License == events.LicenseToronto) {
			licensing.License = terms.LicenseURL
		}
	}
	for _, entry := range event.Attributions {
		terms, supported := events.ResolveLicense(entry.LicenseURL)
		licenceID := "unknown"
		licenceURL := ""
		if entry.LicenseURL != "" && supported && terms.License == entry.License {
			licenceID = terms.License
			licenceURL = terms.LicenseURL
		}
		if licensing.License != "" && licensing.License != licenceURL {
			licensing.License = ""
			if licensing.LicenseStatus == "cc0" {
				licensing.LicenseStatus = "unknown"
			}
		}
		licensing.Attributions = append(licensing.Attributions, EventAttribution{
			LicenseID:       licenceID,
			LicenseURL:      licenceURL,
			AttributionText: entry.AttributionText,
			AttributionURL:  SafeEventAttributionURL(entry.AttributionURL),
			SourceURL:       SafeEventAttributionURL(entry.SourceURL),
		})
	}
	return licensing
}

// SafeEventAttributionURL checks whether a stored URL can be publicly shared.
func SafeEventAttributionURL(raw string) string {
	raw = strings.TrimSpace(raw)
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" || parsed.User != nil {
		return ""
	}
	return raw
}
