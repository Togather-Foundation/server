package jsonld

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// SerializeToTurtle converts JSON-LD data to Turtle (text/turtle) format.
// It handles common Schema.org types (Event, Place, Organization) and
// provides a simplified RDF serialization suitable for content negotiation.
func SerializeToTurtle(jsonldData map[string]any) (string, error) {
	if jsonldData == nil {
		return "", fmt.Errorf("jsonldData cannot be nil")
	}

	var builder strings.Builder

	// Write common prefixes
	builder.WriteString("@prefix schema: <https://schema.org/> .\n")
	builder.WriteString("@prefix sel: <https://schema.togather.foundation/ns#> .\n")
	builder.WriteString("@prefix xsd: <http://www.w3.org/2001/XMLSchema#> .\n")
	builder.WriteString("\n")

	// Extract subject URI (from @id or id)
	subjectURI, ok := jsonldData["@id"].(string)
	if !ok {
		if idVal, exists := jsonldData["id"].(string); exists {
			subjectURI = idVal
		} else {
			return "", fmt.Errorf("missing @id or id field")
		}
	}

	// Write subject with angle brackets
	fmt.Fprintf(&builder, "<%s>\n", subjectURI)

	// Extract @type
	typeVal := extractType(jsonldData)
	if typeVal != "" {
		fmt.Fprintf(&builder, "    a schema:%s ;\n", typeVal)
	}

	// Process properties in sorted order for consistent output
	properties := make([]string, 0, len(jsonldData))
	for key := range jsonldData {
		if key != "@context" && key != "@id" && key != "id" && key != "@type" && key != "type" {
			properties = append(properties, key)
		}
	}
	sort.Strings(properties)

	// Write each property as a triple
	for i, prop := range properties {
		value := jsonldData[prop]
		turtle := serializeProperty(prop, value)
		if turtle != "" {
			if i == len(properties)-1 {
				fmt.Fprintf(&builder, "    %s .\n", turtle)
			} else {
				fmt.Fprintf(&builder, "    %s ;\n", turtle)
			}
		}
	}

	return builder.String(), nil
}

// extractType extracts the @type or type field from JSON-LD
func extractType(data map[string]any) string {
	if typeVal, ok := data["@type"].(string); ok {
		return typeVal
	}
	if typeVal, ok := data["type"].(string); ok {
		return typeVal
	}
	// Handle array types (take first)
	if typeArr, ok := data["@type"].([]interface{}); ok && len(typeArr) > 0 {
		if typeStr, ok := typeArr[0].(string); ok {
			return typeStr
		}
	}
	if typeArr, ok := data["type"].([]interface{}); ok && len(typeArr) > 0 {
		if typeStr, ok := typeArr[0].(string); ok {
			return typeStr
		}
	}
	return ""
}

// selTerms are JSON-LD keys that the SEL context maps into the SEL namespace
// (https://schema.togather.foundation/ns#). They must be emitted with the sel:
// prefix in Turtle so the predicate agrees with the JSON-LD term definition —
// otherwise e.g. allDay would serialize as schema:allDay, which is not a
// schema.org term and would not match the SEL SHACL shapes.
var selTerms = map[string]struct{}{
	"allDay": {}, "timeZone": {}, "originNode": {}, "sourceUrl": {},
	"ingestedAt": {}, "confidence": {}, "tombstone": {}, "licenseStatus": {},
	"takedownRequested": {}, "takedownRequestedAt": {}, "scraperSource": {},
	"tier": {}, "distanceKm": {},
}

// predicateFor returns the Turtle predicate (prefix + name) for a JSON-LD key.
// SEL terms (see selTerms) and keys already written with a literal "sel:" prefix
// map to the sel: namespace; everything else maps to schema:.
func predicateFor(prop string) string {
	if strings.HasPrefix(prop, "sel:") {
		return "sel:" + strings.TrimPrefix(prop, "sel:")
	}
	if _, ok := selTerms[prop]; ok {
		return "sel:" + prop
	}
	return "schema:" + prop
}

// serializeProperty serializes a single property to Turtle format
func serializeProperty(prop string, value any) string {
	// Skip null values
	if value == nil {
		return ""
	}

	predicate := predicateFor(prop)

	switch v := value.(type) {
	case string:
		// Check if it's a URI (starts with http:// or https://)
		if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
			return fmt.Sprintf("%s <%s>", predicate, v)
		}
		// Check if it's a date/datetime field (needs xsd:dateTime coercion)
		if isDateTimeProperty(prop, v) {
			escaped := escapeLiteral(v)
			return fmt.Sprintf("%s \"%s\"^^xsd:dateTime", predicate, escaped)
		}
		// Check if it's a date-only field (needs xsd:date coercion)
		if isDateProperty(prop, v) {
			escaped := escapeLiteral(v)
			return fmt.Sprintf("%s \"%s\"^^xsd:date", predicate, escaped)
		}
		// Otherwise it's a literal string
		escaped := escapeLiteral(v)
		return fmt.Sprintf("%s \"%s\"", predicate, escaped)

	case float64, int, int64:
		return fmt.Sprintf("%s %v", predicate, v)

	case bool:
		return fmt.Sprintf("%s %t", predicate, v)

	case map[string]any:
		switch prop {
		case "sel:publicLocality":
			return serializeBlankNode(predicate, v, "addressLocality", "addressRegion", "addressCountry")
		case "offers":
			return serializeBlankNode(predicate, v, "url", "price", "priceCurrency", "availability")
		case "location":
			if extractType(v) == "VirtualLocation" {
				return serializeBlankNode(predicate, v, "name", "url")
			}
		}

		// Handle nested objects (like Place, Organization)
		if nestedID, ok := v["@id"].(string); ok {
			return fmt.Sprintf("%s <%s>", predicate, nestedID)
		}
		if nestedID, ok := v["id"].(string); ok {
			return fmt.Sprintf("%s <%s>", predicate, nestedID)
		}
		// If no ID, serialize as blank node (simplified)
		nestedJSON, _ := json.Marshal(v)
		escaped := escapeLiteral(string(nestedJSON))
		return fmt.Sprintf("%s \"%s\"", predicate, escaped)

	case []interface{}:
		if prop == "sel:attributions" {
			return serializeAttributions(v)
		}
		// Handle arrays - serialize as multiple triples with same predicate
		// For now, just take the first item to keep it simple
		if len(v) > 0 {
			return serializeProperty(prop, v[0])
		}
		return ""

	default:
		// Fallback: serialize as JSON string
		jsonBytes, _ := json.Marshal(v)
		escaped := escapeLiteral(string(jsonBytes))
		return fmt.Sprintf("%s \"%s\"", predicate, escaped)
	}
}

func serializeBlankNode(predicate string, object map[string]any, keys ...string) string {
	var properties []string
	switch typ := extractType(object); typ {
	case "Offer", "PostalAddress", "VirtualLocation":
		properties = append(properties, "a schema:"+typ)
	}
	for _, key := range keys {
		if value, ok := object[key].(string); ok {
			if key == "url" || key == "availability" {
				properties = append(properties, serializeProperty(key, iriEscaper.Replace(value)))
			} else {
				properties = append(properties, fmt.Sprintf(`%s "%s"`, predicateFor(key), escapeLiteral(value)))
			}
		} else if value, ok := object[key].(float64); ok {
			properties = append(properties, serializeProperty(key, value))
		}
	}
	return predicate + " [ " + strings.Join(properties, " ; ") + " ]"
}

// Turtle IRI references cannot contain these characters literally.
var iriEscaper = strings.NewReplacer(
	" ", "%20", "<", "%3C", ">", "%3E", "\"", "%22", "{", "%7B", "}", "%7D",
	"|", "%7C", "^", "%5E", "`", "%60", "\\", "%5C", "\t", "%09", "\n", "%0A", "\r", "%0D",
)

func serializeAttributions(entries []any) string {
	var nodes []string
	for _, entry := range entries {
		object, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		var properties []string
		for _, key := range []string{"license", "sel:attributionText", "sel:attributionURL", "sel:licenseId", "sel:sourceUrl"} {
			value, ok := object[key].(string)
			if !ok || value == "" {
				continue
			}
			predicate := predicateFor(key)
			switch key {
			case "license", "sel:attributionURL", "sel:sourceUrl":
				if strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "http://") {
					properties = append(properties, fmt.Sprintf("%s <%s>", predicate, iriEscaper.Replace(value)))
				}
			default:
				properties = append(properties, fmt.Sprintf("%s \"%s\"", predicate, escapeLiteral(value)))
			}
		}
		if len(properties) > 0 {
			nodes = append(nodes, "[ "+strings.Join(properties, " ; ")+" ]")
		}
	}
	if len(nodes) == 0 {
		return ""
	}
	return "sel:attributions " + strings.Join(nodes, ", ")
}

// escapeLiteral escapes special characters in Turtle string literals
func escapeLiteral(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "\"", "\\\"")
	s = strings.ReplaceAll(s, "\n", "\\n")
	s = strings.ReplaceAll(s, "\r", "\\r")
	s = strings.ReplaceAll(s, "\t", "\\t")
	return s
}

// isDateTimeProperty checks if a property should be serialized with xsd:dateTime
func isDateTimeProperty(prop string, value string) bool {
	// Check property name (common Schema.org date/time properties)
	dateTimeProps := []string{
		"startDate", "endDate", "dateCreated", "dateModified",
		"datePublished", "uploadDate", "datePosted",
	}
	for _, dtProp := range dateTimeProps {
		if prop == dtProp {
			// Verify value looks like ISO8601 datetime (has 'T' separator)
			return strings.Contains(value, "T")
		}
	}
	return false
}

// isDateProperty checks if a property should be serialized with xsd:date
func isDateProperty(prop string, value string) bool {
	// Check property name (common Schema.org date properties)
	dateProps := []string{
		"birthDate", "deathDate", "foundingDate", "dissolutionDate",
	}
	for _, dProp := range dateProps {
		if prop == dProp {
			// Verify value looks like ISO8601 date (YYYY-MM-DD format)
			// Simple heuristic: date-only has no 'T' and matches pattern
			return !strings.Contains(value, "T") && len(value) == 10
		}
	}
	return false
}
