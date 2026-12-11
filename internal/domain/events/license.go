package events

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

const (
	LicenseCC0         = "CC0-1.0"
	LicenseCCBY        = "CC-BY-4.0"
	LicenseToronto     = "OGL-Toronto"
	torontoAttribution = "Contains information licensed under the Open Government Licence – Toronto."
)

// LicenseAttribution records the terms and credit for a contribution to an event.
type LicenseAttribution struct {
	License         string `json:"license"`
	LicenseURL      string `json:"licenseURL"`
	AttributionText string `json:"attributionText,omitempty"`
	AttributionURL  string `json:"attributionURL,omitempty"`
	SourceURL       string `json:"sourceURL,omitempty"`
}

// ResolveLicense resolves supported identifiers and their canonical licence URLs.
// Empty input means CC0. An unsupported explicit value never resolves to CC0.
func ResolveLicense(value string) (LicenseAttribution, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		value = "cc0"
	}
	switch strings.TrimRight(value, "/") {
	case "cc0", "cc0-1.0", "http://creativecommons.org/publicdomain/zero/1.0", "https://creativecommons.org/publicdomain/zero/1.0":
		return LicenseAttribution{License: LicenseCC0, LicenseURL: "https://creativecommons.org/publicdomain/zero/1.0/"}, true
	case "cc-by-4.0", "http://creativecommons.org/licenses/by/4.0", "https://creativecommons.org/licenses/by/4.0":
		return LicenseAttribution{License: LicenseCCBY, LicenseURL: "https://creativecommons.org/licenses/by/4.0/"}, true
	case "ogl-toronto", "https://open.toronto.ca/open-data-licence":
		return LicenseAttribution{License: LicenseToronto, LicenseURL: "https://open.toronto.ca/open-data-licence/"}, true
	default:
		return LicenseAttribution{}, false
	}
}

// ValidateLicenseAttribution validates terms and attribution for a contribution.
func ValidateLicenseAttribution(value, credit, link string) error {
	license, ok := ResolveLicense(value)
	if !ok {
		return fmt.Errorf("unsupported licence %q", value)
	}
	if license.License == LicenseCCBY && strings.TrimSpace(credit) == "" {
		return fmt.Errorf("CC-BY-4.0 requires attribution text")
	}
	if link = strings.TrimSpace(link); link != "" {
		parsed, err := url.Parse(link)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil {
			return fmt.Errorf("attributionURL must be an absolute HTTP or HTTPS URL without credentials")
		}
	}
	return nil
}

func contribution(value, text, link, source string) LicenseAttribution {
	entry, _ := ResolveLicense(value)
	entry.AttributionText = strings.TrimSpace(text)
	entry.AttributionURL = strings.TrimSpace(link)
	entry.SourceURL = source
	if entry.License == LicenseToronto && entry.AttributionText == "" {
		entry.AttributionText = torontoAttribution
	}
	return entry
}

func eventLicenseAttributions(input EventInput) []LicenseAttribution {
	var entries []LicenseAttribution
	if input.Source == nil || input.License != "" || input.AttributionText != "" || input.AttributionURL != "" {
		entries = append(entries, contribution(input.License, input.AttributionText, input.AttributionURL, ""))
	}
	if src := input.Source; src != nil {
		value, text, link := sourceContribution(input, src)
		entry := contribution(value, text, link, src.URL)
		if len(entries) == 1 && entries[0].License == entry.License && entries[0].AttributionText == entry.AttributionText && entries[0].AttributionURL == entry.AttributionURL {
			entries[0] = entry
		} else {
			entries = append(entries, entry)
		}
	}
	return entries
}

func sourceContribution(input EventInput, src *SourceInput) (value, text, link string) {
	value, text, link = strings.TrimSpace(src.License), strings.TrimSpace(src.AttributionText), strings.TrimSpace(src.AttributionURL)
	if value == "" {
		value = input.License
	}
	eventLicense, eventOK := ResolveLicense(input.License)
	sourceLicense, sourceOK := ResolveLicense(value)
	if eventOK && sourceOK && eventLicense.License == sourceLicense.License {
		if text == "" {
			text = input.AttributionText
		}
		if link == "" {
			link = input.AttributionURL
		}
	}
	return value, text, link
}

func validateEventLicenses(input *EventInput) error {
	input.License = strings.TrimSpace(input.License)
	if err := ValidateLicenseAttribution(input.License, input.AttributionText, input.AttributionURL); err != nil {
		return ValidationError{Field: "license", Message: err.Error()}
	}
	if src := input.Source; src != nil {
		value, text, link := sourceContribution(*input, src)
		if err := ValidateLicenseAttribution(value, text, link); err != nil {
			return ValidationError{Field: "source.license", Message: err.Error()}
		}
	}
	return nil
}

// Persist new obligations atomically with any merged fields. Suppress exact
// replay and redundant unattributed CC0 on a row already marked CC0.
func additionalLicenseAttributions(existing *Event, incoming []LicenseAttribution) []LicenseAttribution {
	var additions []LicenseAttribution
	for _, entry := range incoming {
		if entry.License == LicenseCC0 && entry.AttributionText == "" && entry.AttributionURL == "" &&
			entry.SourceURL == "" && existing.LicenseStatus == "cc0" {
			continue
		}
		if !slices.Contains(existing.Attributions, entry) {
			additions = append(additions, entry)
		}
	}
	return additions
}

type sourceLicensePolicyReader interface {
	GetEventSourceLicensePolicy(ctx context.Context, sourceID string) (LicenseAttribution, error)
}

func applySourceLicensePolicy(ctx context.Context, repo Repository, input *EventInput, sourceID string) error {
	reader, ok := repo.(sourceLicensePolicyReader)
	if !ok || sourceID == "" {
		return nil
	}
	policy, err := reader.GetEventSourceLicensePolicy(ctx, sourceID)
	if err != nil {
		return err
	}
	if policy.License == "" || (policy.License == LicenseCC0 && policy.AttributionText == "" && policy.AttributionURL == "") {
		return nil
	}
	var source SourceInput
	if input.Source != nil {
		source = *input.Source
	}
	if source.License != "" {
		declared, ok := ResolveLicense(source.License)
		if !ok || declared.License != policy.License {
			return ValidationError{Field: "source.license", Message: "conflicts with the registered source licence"}
		}
	}
	source.License = policy.License
	if source.URL == "" {
		source.URL = policy.SourceURL
	}
	if registered := strings.TrimSpace(policy.AttributionText); registered != "" {
		if supplied := strings.TrimSpace(source.AttributionText); supplied != "" && supplied != registered {
			return ValidationError{Field: "source.attributionText", Message: "conflicts with the registered source attribution"}
		}
		source.AttributionText = registered
	}
	if registered := strings.TrimSpace(policy.AttributionURL); registered != "" {
		if supplied := strings.TrimSpace(source.AttributionURL); supplied != "" && supplied != registered {
			return ValidationError{Field: "source.attributionURL", Message: "conflicts with the registered source attribution"}
		}
		source.AttributionURL = registered
	}
	input.Source = &source
	return validateEventLicenses(input)
}

func projectLicense(entries []LicenseAttribution) (status, licenseURL string) {
	current := entries[0]
	for _, entry := range entries[1:] {
		if entry.License != current.License {
			return "mixed", ""
		}
	}
	if current.License == LicenseCC0 {
		return "cc0", current.LicenseURL
	}
	return "attribution_required", current.LicenseURL
}

func hasAttributionObligations(entries []LicenseAttribution) bool {
	for _, entry := range entries {
		if entry.License != LicenseCC0 || entry.AttributionText != "" || entry.AttributionURL != "" {
			return true
		}
	}
	return false
}
