package scraper

import (
	"testing"
	"time"
)

func TestRivoliDateProbe(t *testing.T) {
	s, e, _ := assembleDateTimeParts([]string{"Apr 10, 2027, 11:00 PM – Apr 11, 2027, 2:30 AM"}, "America/Toronto", time.Now())
	t.Log(s, e)
	if s != "2027-04-10T23:00:00-04:00" || e != "2027-04-11T02:30:00-04:00" {
		t.Fail()
	}
}
