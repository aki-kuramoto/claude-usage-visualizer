package expiry

import (
	"encoding/json"
	"testing"
	"time"
)

func TestFromDate(t *testing.T) {
	const date = `"2027-01-04T02:43:11.334Z"`
	tests := []struct {
		name   string
		raw    string
		now    string
		status Status
		days   int
	}{
		{"long before", date, "2026-12-01T00:00:00Z", StatusNone, 0},
		{"just before the notice", date, "2026-12-25T02:43:11Z", StatusNone, 0},
		{"the notice starts", date, "2026-12-25T02:43:12Z", StatusDays, 7},
		{"some days left", date, "2026-12-28T08:28:44Z", StatusDays, 4},
		{"the last day", date, "2026-12-31T12:00:00Z", StatusDays, 1},
		{"may end at any time", date, "2027-01-02T00:00:00Z", StatusDays, 0},
		{"past the date", date, "2027-01-10T00:00:00Z", StatusDays, 0},
		{"no date known", `null`, "2026-12-28T00:00:00Z", StatusNoDate, 0},
		{"not a time", `"soon"`, "2026-12-28T00:00:00Z", StatusUnknown, 0},
		{"another type", `12`, "2026-12-28T00:00:00Z", StatusUnknown, 0},
	}
	for _, tt := range tests {
		now, err := time.Parse(time.RFC3339, tt.now)
		if err != nil {
			t.Fatal(err)
		}
		r := FromDate(json.RawMessage(tt.raw), now)
		if r.Status != tt.status || r.DaysLeft != tt.days || r.Source != SourceAuthStatus {
			t.Errorf("%s: got %+v, want %s, %d days", tt.name, r, tt.status, tt.days)
		}
		// Why it is unknown has to be in the log.
		if (r.Status == StatusUnknown || r.Status == StatusNoDate) != (r.Excerpt != "") {
			t.Errorf("%s: excerpt %q", tt.name, r.Excerpt)
		}
	}
}
