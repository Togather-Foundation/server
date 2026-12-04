package events

const DefaultReviewSourceLimit = 50

// ReviewSource identifies a provenance source and summarizes its published
// events in the requested occurrence window.
type ReviewSource struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	FeedURL             string `json:"feed_url"`
	PublishedEventCount int64  `json:"published_event_count"`
	LatestEventDate     string `json:"latest_event_date"`
}
