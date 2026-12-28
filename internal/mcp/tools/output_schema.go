package tools

import (
	"encoding/json"

	"github.com/Togather-Foundation/server/internal/domain/events"
)

// Public tool output schemas describe the objects emitted by the existing
// response builders. Use raw schemas because the SDK's ToolOutputSchema can't
// express top-level unions.
type outputSchema map[string]any

func (s outputSchema) json() json.RawMessage {
	data, err := json.Marshal(s)
	if err != nil {
		panic("encode static MCP output schema: " + err.Error())
	}
	return data
}

func objectSchema(properties map[string]outputSchema, required ...string) outputSchema {
	schema := outputSchema{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func objectVariants(variants ...outputSchema) outputSchema {
	return outputSchema{"type": "object", "oneOf": variants}
}

func arraySchema(item outputSchema) outputSchema {
	return outputSchema{"type": "array", "items": item}
}

func stringValue(value string) outputSchema {
	return outputSchema{"type": "string", "const": value}
}

var (
	textValue    = outputSchema{"type": "string"}
	numberValue  = outputSchema{"type": "number"}
	boolValue    = outputSchema{"type": "boolean"}
	contextValue = outputSchema{
		"type":        []string{"object", "string"},
		"description": "SEL JSON-LD context, embedded or given by URI.",
	}
	totalValue = outputSchema{
		"type": "integer", "minimum": 0,
		"description": "Exact number of matching items before pagination, present when include_total is true.",
	}
	cursorValue = outputSchema{
		"type":        "string",
		"description": "Pass this cursor to fetch the next page. An empty string marks the last page.",
	}
	postalAddress = objectSchema(map[string]outputSchema{
		"@type":         stringValue("PostalAddress"),
		"streetAddress": textValue, "addressLocality": textValue, "addressRegion": textValue,
		"postalCode": textValue, "addressCountry": textValue,
	}, "@type")
	geoCoordinates = objectSchema(map[string]outputSchema{
		"@type":    stringValue("GeoCoordinates"),
		"latitude": numberValue, "longitude": numberValue,
	}, "@type", "latitude", "longitude")
	virtualLocation = objectSchema(map[string]outputSchema{
		"@type": stringValue("VirtualLocation"),
		"url":   textValue,
	}, "@type", "url")
	embeddedOrganization = objectSchema(map[string]outputSchema{
		"@type": stringValue("Organization"),
		"@id":   textValue, "name": textValue, "url": textValue, "address": postalAddress,
	}, "@type", "name")
)

func eventFields() map[string]outputSchema {
	attribution := objectSchema(map[string]outputSchema{
		"sel:licenseId": textValue, "license": textValue,
		"sel:attributionText": textValue, "sel:attributionURL": textValue, "sel:sourceUrl": textValue,
	}, "sel:licenseId")
	publicLocality := objectSchema(map[string]outputSchema{
		"@type": stringValue("PostalAddress"), "addressLocality": textValue,
		"addressRegion": textValue, "addressCountry": textValue,
	}, "@type", "addressLocality")
	offer := objectSchema(map[string]outputSchema{
		"@type": stringValue("Offer"), "url": textValue,
		"price": numberValue, "priceCurrency": textValue, "availability": textValue,
	}, "@type")
	return map[string]outputSchema{
		"@type": stringValue("Event"),
		"@id":   textValue, "name": textValue, "url": textValue,
		"startDate": textValue, "endDate": textValue, "allDay": boolValue,
		"sel:synthetic": boolValue,
		"license":       textValue, "sel:licenseStatus": textValue,
		"sel:attributions":              arraySchema(attribution),
		"sel:venueDisclosure":           stringValue(events.VenueDisclosureRegistrationRequired),
		"sel:virtualLocationDisclosure": stringValue(events.VirtualLocationDisclosureRegistrationRequired),
		"sel:publicLocality":            publicLocality,
		"offers":                        arraySchema(offer),
		"eventAttendanceMode":           textValue,
		"location":                      {"oneOf": []outputSchema{textValue, objectSchema(placeFields(), "@type", "name"), virtualLocation}},
		"organizer":                     {"oneOf": []outputSchema{textValue, embeddedOrganization}},
	}
}

func placeFields() map[string]outputSchema {
	return map[string]outputSchema{
		"@type": stringValue("Place"),
		"@id":   textValue, "name": textValue, "address": postalAddress, "geo": geoCoordinates,
	}
}

func organizationFields() map[string]outputSchema {
	return map[string]outputSchema{
		"@type": stringValue("Organization"),
		"@id":   textValue, "name": textValue, "legalName": textValue,
	}
}

func tombstoneSchema(kind string) outputSchema {
	// Stored payloads are forwarded to clients, including extra JSON-LD
	// statements written by older producers. A legacy empty payload is
	// returned as an empty object by decodeTombstonePayload.
	properties := map[string]outputSchema{
		"@type":    stringValue(kind),
		"@context": contextValue, "@id": textValue, "name": textValue,
		"sel:tombstone":      {"type": "boolean", "const": true},
		"sel:deletedAt":      {"type": "string", "format": "date-time"},
		"sel:deletionReason": textValue,
		"sel:supersededBy":   textValue,
	}
	if kind == "Event" {
		properties["eventStatus"] = textValue
	}
	tombstone := objectSchema(properties, "@type", "@context", "sel:tombstone", "sel:deletedAt")
	tombstone["additionalProperties"] = true
	return objectVariants(tombstone, outputSchema{
		"type": "object", "maxProperties": 0, "description": "Legacy tombstone without a stored payload.",
	})
}

func eventsOutput() outputSchema {
	detail := eventFields()
	detail["@context"] = contextValue
	detail["timeZone"] = textValue
	detail["description"] = textValue
	detail["image"] = textValue
	detail["sameAs"] = textValue

	item := eventFields()
	item["@context"] = contextValue
	itemMode := objectSchema(map[string]outputSchema{
		"items":       arraySchema(objectSchema(item, "@type", "name", "@context")),
		"next_cursor": cursorValue,
		"total":       totalValue,
		"timeZone":    textValue,
	}, "items", "next_cursor")
	documentMode := objectSchema(map[string]outputSchema{
		"items":       arraySchema(objectSchema(eventFields(), "@type", "name")),
		"next_cursor": cursorValue,
		"total":       totalValue,
		"timeZone":    textValue,
		"@context":    contextValue,
	}, "items", "next_cursor", "@context")

	return objectVariants(
		objectSchema(detail, "@type", "@context", "@id", "name"),
		itemMode, documentMode, tombstoneSchema("Event"),
	)
}

func placesOutput() outputSchema {
	detail := placeFields()
	detail["@context"] = contextValue

	item := placeFields()
	item["@context"] = contextValue
	item["sel:distanceKm"] = numberValue
	list := objectSchema(map[string]outputSchema{
		"items":       arraySchema(objectSchema(item, "@type", "@context", "name")),
		"next_cursor": cursorValue,
		"total":       totalValue,
	}, "items", "next_cursor")

	return objectVariants(objectSchema(detail, "@type", "@context", "name"), list, tombstoneSchema("Place"))
}

func organizationsOutput() outputSchema {
	detail := organizationFields()
	detail["@context"] = contextValue
	detail["description"] = textValue
	detail["url"] = textValue

	item := organizationFields()
	item["@context"] = contextValue
	list := objectSchema(map[string]outputSchema{
		"items":       arraySchema(objectSchema(item, "@type", "@context", "name")),
		"next_cursor": cursorValue,
		"total":       totalValue,
	}, "items", "next_cursor")

	return objectVariants(objectSchema(detail, "@type", "@context", "name"), list, tombstoneSchema("Organization"))
}

func searchOutput() outputSchema {
	event, place, org := eventFields(), placeFields(), organizationFields()
	event["@context"], event["type"] = contextValue, stringValue("event")
	place["@context"], place["type"] = contextValue, stringValue("place")
	org["@context"], org["type"] = contextValue, stringValue("organization")
	items := objectVariants(
		objectSchema(event, "type", "@type", "@context", "name"),
		objectSchema(place, "type", "@type", "@context", "name"),
		objectSchema(org, "type", "@type", "@context", "name"),
	)
	return objectSchema(map[string]outputSchema{
		"items":    arraySchema(items),
		"count":    {"type": "integer", "minimum": 0},
		"timeZone": textValue,
	}, "items", "count")
}

func geocodeOutput() outputSchema {
	return objectSchema(map[string]outputSchema{
		"latitude": numberValue, "longitude": numberValue, "display_name": textValue,
		"source": {"type": "string", "enum": []string{"cache", "nominatim"}},
		"cached": boolValue,
	}, "latitude", "longitude", "display_name", "source", "cached")
}

func reverseGeocodeOutput() outputSchema {
	return objectSchema(map[string]outputSchema{
		"latitude": numberValue, "longitude": numberValue, "display_name": textValue,
		"address": objectSchema(map[string]outputSchema{
			"road": textValue, "suburb": textValue, "city": textValue,
			"county": textValue, "state": textValue, "postcode": textValue,
			"country": textValue, "country_code": textValue,
		}),
	}, "latitude", "longitude", "display_name", "address")
}
