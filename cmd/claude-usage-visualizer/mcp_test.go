package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/usage"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/uuidv7"
)

// The report reads the records and finds, in the operation log, that the
// latest answer was a remembered one.
func TestUsageReport(t *testing.T) {
	p := paths.Paths{Base: t.TempDir()}
	os.MkdirAll(p.Logs(), 0o755)
	now := time.Now()
	at := now.Add(-30 * time.Second)
	id := uuidv7.NewAt(at)
	reset := now.Add(3 * time.Hour).UTC().Format(time.RFC3339)
	rec := usage.Record{V: 1, ID: id, M: usage.MethodStreamJSONResident, At: usage.FormatAt(at), OK: true,
		Norm: &usage.Norm{Limits: []usage.NormLimit{{Label: "Current session", UsedPct: 40, ResetsAt: &reset}}}}
	line, _ := json.Marshal(rec)
	day := at.UTC().Format("2006-01-02")
	os.WriteFile(filepath.Join(p.Logs(), "usage-"+day+".jsonl"), append(line, '\n'), 0o644)
	ops := `{"at":"x","kind":"fetch_start","id":"` + id + `","data":{}}` + "\n" +
		`{"at":"x","kind":"fetch_end","id":"` + id + `","data":{"ok":true,"usage_source":"replayed"}}` + "\n"
	os.WriteFile(filepath.Join(p.Logs(), "ops-"+day+".jsonl"), []byte(ops), 0o644)

	rep, err := usageReport(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != "ok" || len(rep.Limits) != 1 || rep.Limits[0].UsedPct != 40 || rep.Limits[0].HoursLeft == nil {
		t.Fatalf("%+v", rep)
	}
	if !rep.MayBeOld || rep.OldBecause == "" {
		t.Errorf("a remembered answer not reported: %+v", rep)
	}
	if got := usageSource(p.Logs(), "not-a-uuid"); got != "" {
		t.Errorf("source of a bad id: %q", got)
	}
}
