package scraper

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"
)

// occurrenceIDFromStart is intentionally strict: inferred years and all-day
// dates cannot safely distinguish occurrences sharing a recycled event page.
func occurrenceIDFromStart(raw RawEvent, start string, yearInferred bool) (string, error) {
	if strings.TrimSpace(raw.URL) == "" || start == "" || yearInferred || rawEventIsAllDay(raw) {
		return "", fmt.Errorf("occurrence identity requires a URL and published date and time with an explicit year")
	}
	t, err := time.Parse(time.RFC3339, start)
	if err != nil {
		return "", fmt.Errorf("occurrence identity: invalid published start: %w", err)
	}
	sum := sha256.Sum256([]byte(raw.URL + "\x00" + t.UTC().Format(time.RFC3339Nano)))
	return fmt.Sprintf("start:%x", sum), nil
}
