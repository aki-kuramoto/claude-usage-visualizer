package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aki-kuramoto/claude-usage-visualizer/internal/app"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/days"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/pace"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/paths"
	"github.com/aki-kuramoto/claude-usage-visualizer/internal/settings"
)

// mcpInstructions are given to the agent that connects.
const mcpInstructions = `Reports how much of the Claude Code plan limits (the five-hour limit and the weekly limits) has been used, as read by claude-usage-visualizer, and how that compares with the time left until each limit resets.

Call get_usage before deciding to hold back work because of usage. A high percentage close to a reset is not a reason to hold back by itself: what matters is whether what is left lasts until the reset at the expected rate (budget_pct_per_hour against the recent rate, projected_at_reset_pct and runs_out_before_reset).`

// getUsageDescription describes the get_usage tool and how to read it.
const getUsageDescription = `Returns the latest plan usage read by claude-usage-visualizer, with figures for deciding how much work the limits allow.

For each limit (kind says which it is: "session" is the five-hour limit, "weekly_all" the weekly limit for all models, "weekly_scoped" a weekly limit for one model; label is its name as Claude Code prints it, such as "Current session" or "Current week (<model>)"):
- used_pct, remaining_pct; resets_at and hours_left (absent while a five-hour period has not begun; it begins with the next use). reset_text instead: the reset time as printed, when it could not be read.
- elapsed_pct: the share of the period passed by the clock. elapsed_by_usage_days_pct and elapsed_by_days_ahead_pct: the same weighted by the days the user works with Claude (days.setay), counting the days so far, or judged by the days still ahead.
- pace: used compared with each elapsed measure, as a ratio (used / elapsed; above 1 means ahead of an even pace) and a difference in points (used - elapsed).
- budget_pct_per_hour: the rate that uses up exactly what is left by the reset. budget_pct_per_heaviest_day_hour: the same over the weighted hours ahead, i.e. what an hour of the busiest kind of day may use.
- recent_pct_per_hour_1h / _3h: the actual rate of use over the last hour / three hours.
- projected_at_reset_pct, runs_out_before_reset, runs_out_at: where the limit ends up by the reset at the rate named by projection_basis. note says why there is no projection (as right after a limit was reset by hand, before an hour of readings).

Also: status ("ok", "failed": the latest reading failed and these are the last values read, "partial": the values are current but some could not be read, see last_error, "no_data"), read_at and age_seconds, may_be_old with old_because, tightest (the limit projected to end up highest), and summary (the same in plain sentences).

How to read it: compare the recent rate with budget_pct_per_hour, or look at projected_at_reset_pct. A limit at 90% that resets in two hours, used at one point an hour, has room to spare; one at 40% with three days left, used at three points an hour, does not. The tightest limit is the one that matters.`

// runMCP serves the usage as an MCP server over standard input and output,
// for agents: "claude-usage-visualizer mcp". It only reads what the running
// application records, so it works whether or not the window is open, and
// says how old the values are.
func runMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	base := fs.String("base", "", "directory for settings and records (default <home>/.app-data/claude-usage-visualizer)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	p, err := paths.Default()
	if *base != "" {
		p, err = paths.Paths{Base: *base}, nil
	}
	if err != nil {
		return err
	}

	server := mcp.NewServer(&mcp.Implementation{Name: "claude-usage-visualizer", Version: app.Version},
		&mcp.ServerOptions{Instructions: mcpInstructions})
	mcp.AddTool(server, &mcp.Tool{
		Name:        "get_usage",
		Description: getUsageDescription,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, Title: "Claude Code plan usage"},
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, pace.Report, error) {
		rep, err := usageReport(p, time.Now())
		return nil, rep, err
	})
	return server.Run(context.Background(), &mcp.StdioTransport{})
}

// usageReport builds the report from the records under p at now.
func usageReport(p paths.Paths, now time.Time) (pace.Report, error) {
	records, err := pace.LoadRecords(p.Logs(), now)
	if err != nil {
		return pace.Report{}, fmt.Errorf("reading the usage records: %w", err)
	}
	s, err := settings.Load(p.Settings())
	if err != nil {
		s = settings.Default()
	}
	var cal *days.Calendar
	if data, err := os.ReadFile(p.Days()); err == nil {
		cal, _ = days.Parse(data) // a broken file just leaves out the days measures
	}
	return pace.Build(records, pace.Options{
		Now:      now,
		Loc:      time.Local,
		Calendar: cal,
		Interval: s.Interval(),
		SourceOf: func(id string) string { return usageSource(p.Logs(), id) },
	}), nil
}

// usageSource finds where claude's answer for the reading id came from, in
// the operation log of the reading's UTC date (see claude.Source), or "".
func usageSource(logs, id string) string {
	// The id is a UUID v7, whose first 48 bits are the time in milliseconds.
	ms, ok := uuidMillis(id)
	if !ok {
		return ""
	}
	day := time.UnixMilli(ms).UTC()
	f, err := os.Open(filepath.Join(logs, "ops-"+day.Format("2006-01-02")+".jsonl"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	needle := `"id":"` + id + `"`
	for sc.Scan() {
		line := sc.Text()
		if !strings.Contains(line, needle) || !strings.Contains(line, `"kind":"fetch_end"`) {
			continue
		}
		var e struct {
			Data struct {
				UsageSource string `json:"usage_source"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(line), &e) == nil {
			return e.Data.UsageSource
		}
	}
	return ""
}

// uuidMillis reads the time of a UUID v7.
func uuidMillis(id string) (int64, bool) {
	hex := strings.ReplaceAll(id, "-", "")
	if len(hex) != 32 {
		return 0, false
	}
	var ms int64
	if _, err := fmt.Sscanf(hex[:12], "%x", &ms); err != nil {
		return 0, false
	}
	return ms, true
}
