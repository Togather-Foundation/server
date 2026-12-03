package scraper

import (
	"html"
	"regexp"
	"strings"
)

var eventEntityPattern = regexp.MustCompile(`&(?:[A-Za-z][A-Za-z0-9]*|#[0-9]+|#[xX][0-9A-Fa-f]+);`)

// decodeEventText decodes complete HTML references once. HTML selectors
// already get plain text from the DOM and do not need this step.
func decodeEventText(text string) string {
	return eventEntityPattern.ReplaceAllStringFunc(text, decodeEventEntity)
}

func decodeEventEntity(entity string) string {
	decoded := html.UnescapeString(entity)
	if hasPartialEntityDecode(entity, decoded) {
		return entity
	}
	return decoded
}

// protectUnknownEntities keeps a permissive HTML parser from decoding a
// known prefix when the complete reference is unknown.
func protectUnknownEntities(text string) string {
	return eventEntityPattern.ReplaceAllStringFunc(text, func(entity string) string {
		if hasPartialEntityDecode(entity, html.UnescapeString(entity)) {
			return "&amp;" + entity[1:]
		}
		return entity
	})
}

// UnescapeString can decode just the prefix of an unknown name, such as
// &notreal;. The leftover name ends in a semicolon. A semicolon entity
// itself decodes to exactly ";".
func hasPartialEntityDecode(entity, decoded string) bool {
	return decoded != entity && decoded != ";" && strings.HasSuffix(decoded, ";")
}

// escapeLiteralEntitiesForIngest preserves entity-shaped text in the batch
// API payload. The ingest normalizer unescapes before stripping HTML, then
// parses HTML text before returning plain strings. Shield literal ampersands
// from both steps while letting the normalizer continue to strip markup.
func escapeLiteralEntitiesForIngest(text string) string {
	if html.UnescapeString(text) == text {
		return text
	}
	return strings.ReplaceAll(text, "&", "&amp;amp;")
}
