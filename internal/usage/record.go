// Package usage turns what Claude Code's /usage command answers into the
// records this application keeps.
//
// A record holds the answer as it came ("raw") and the same values in a
// form that leaves nothing to interpretation ("norm"). Keeping both means a
// mistake in the conversion can be corrected later from the raw answer. The
// format is described in README.md.
package usage

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// FormatVersion is the "v" field of every record.
const FormatVersion = 1

// Record is one line of the usage record.
//
// Raw, Norm and Error are each nil when there is nothing to put in them: a
// reading that failed before any text arrived has only Error. One whose text
// could be cut up but only partly converted has all three: Norm then holds
// what could be converted, and OK is false.
//
// Warning is about something that could not be read but cost no value,
// because the other way of reading (see Read) had it: OK stays true.
type Record struct {
	V     int    `json:"v"`
	ID    string `json:"id"`
	M     Method `json:"m"`
	At    string `json:"at"`
	OK    bool   `json:"ok"`
	Raw   *Raw   `json:"raw"`
	Norm  *Norm  `json:"norm"`
	Error *Error `json:"error"`
	// Warning is left out when there is none.
	Warning *Error `json:"warning,omitempty"`
}

// Raw holds pieces of the /usage answer, unchanged.
type Raw struct {
	// Source is the first line, which says what is paying for the usage. It
	// is nil when the text has no such line.
	Source *string    `json:"source"`
	Limits []RawLimit `json:"limits"`
	// Unread are lines of the text that look like limits but could not be
	// read.
	Unread []string `json:"unread,omitempty"`
	// Report is the list of limits claude attached as data, as it came, when
	// it attached one.
	Report json.RawMessage `json:"report,omitempty"`
}

// RawLimit is one limit line such as
// "Current session: 35% used · resets Oct 15 at 2:20pm (Asia/Tokyo)".
type RawLimit struct {
	Label string `json:"label"`
	// Usage is the "35% used" part.
	Usage string `json:"usage"`
	// ResetsAt is what follows "resets", including the time zone in
	// brackets. It is nil when the line gives no reset time.
	ResetsAt *string `json:"resets_at"`
	// Extra are the other parts of the line, set apart by " · ", such as
	// "51m of 5h".
	Extra []string `json:"extra,omitempty"`
}

// Norm holds the values of Raw converted into fixed forms.
type Norm struct {
	// Source is one of the Source constants, or nil when Raw.Source is nil.
	Source *Source     `json:"source"`
	Limits []NormLimit `json:"limits"`
	// From is where the limits' values were taken from: ValuesFromReport
	// or ValuesFromText. Records from before this was kept have none; theirs are from
	// the text.
	From string `json:"from,omitempty"`
}

// Where the values of a reading were taken from.
const (
	ValuesFromReport = "report" // the limits claude attached as data
	ValuesFromText   = "text"   // the text /usage prints
)

// NormLimit is one limit, converted.
type NormLimit struct {
	// Label is the limit's name as /usage prints it.
	Label string `json:"label"`
	// Kind and Group are what the limit is, as claude's report names them
	// (see the Kind and Group constants), or as told from the label when the
	// values are from the text. They are empty when not known, and in
	// records from before they were kept.
	Kind    string `json:"kind,omitempty"`
	Group   string `json:"group,omitempty"`
	UsedPct int    `json:"used_pct"`
	// ResetsAt is RFC 3339 in UTC, or nil when the raw line had no reset
	// time, or one that could not be converted.
	ResetsAt *string `json:"resets_at"`
	// ResetText is the reset time as printed when it could not be converted.
	ResetText string `json:"reset_text,omitempty"`
}

// Source says what is paying for the usage.
type Source string

const (
	SourceSubscription Source = "subscription"
	SourceOverage      Source = "overage"
)

// Error describes why a reading did not produce a complete record. The full
// details (standard error, the whole output) belong in the operation log;
// Detail is a short explanation for a person.
type Error struct {
	Stage  Stage  `json:"stage"`
	Reason Reason `json:"reason"`
	Detail string `json:"detail"`
}

// Stage is where a reading failed.
type Stage string

const (
	StageSpawn     Stage = "spawn"     // starting claude
	StageSend      Stage = "send"      // writing the /usage request
	StageWait      Stage = "wait"      // waiting for the result
	StageParse     Stage = "parse"     // cutting the text into Raw
	StageNormalize Stage = "normalize" // converting Raw into Norm
	StageReport    Stage = "report"    // reading the limits claude attached as data
	StageCompare   Stage = "compare"   // comparing what was read with the other way of reading, or with the reading before
	StageAuth      Stage = "auth"      // claude's login, checked when /usage has no limits
)

// Reason is a short fixed token for what went wrong, for counting failures.
type Reason string

const (
	ReasonTimeout          Reason = "timeout"
	ReasonExited           Reason = "exited"
	ReasonUnexpectedFormat Reason = "unexpected_format"
	ReasonNoLimits         Reason = "no_limits"
	ReasonNoTimeZone       Reason = "no_time_zone"
	ReasonUnknownTimeZone  Reason = "unknown_time_zone"
	ReasonNotFound         Reason = "claude_not_found" // claude could not be found
	ReasonStartFailed      Reason = "start_failed"     // claude could not be started
	ReasonResultError      Reason = "result_error"     // claude answered with an error
	ReasonNotLoggedIn      Reason = "not_logged_in"    // claude is not logged in, so /usage has no plan usage
	ReasonReadersDisagree  Reason = "readers_disagree" // the text and the limits attached as data say different things
	ReasonLimitMissing     Reason = "limit_missing"    // a limit that was there before is not in the text
)

// FormatAt formats the time of a reading for the "at" field: RFC 3339 with
// the local offset.
func FormatAt(t time.Time) string {
	return t.Local().Format(time.RFC3339)
}

// Failed makes the record for a reading that produced no text at all.
func Failed(id string, m Method, at time.Time, e Error) Record {
	return Record{V: FormatVersion, ID: id, M: m, At: FormatAt(at), Error: &e}
}

// FromText makes the record for a reading that produced only the /usage text.
func FromText(id string, m Method, at time.Time, text string) Record {
	return Read(id, m, at, text, nil)
}

// Read makes the record for a reading that produced an answer: the /usage
// text and, when claude attached one, its usage report (see report.go).
//
// The values are taken from the report when it has the limits, else from the
// text. When both have them they are compared:
//
//   - They agree: nothing more is said.
//   - The text could not be read, in whole or in part: the values of the
//     report are complete, so the record is OK, with a Warning.
//   - Both were read and say different things: there is no telling which is
//     right. The record has the report's values, and those limits that only
//     the text has, and is not OK.
//
// Without the report's limits the text has to do: a line of it that looks
// like a limit but could not be read makes the record not OK, so that a
// change in the text does not pass for a limit that is gone.
func Read(id string, m Method, at time.Time, text string, report json.RawMessage) Record {
	rec := Record{V: FormatVersion, ID: id, M: m, At: FormatAt(at)}
	raw := parseText(text)
	fromReport, rawReport, reportErr := parseReport(report)
	raw.Report = rawReport
	textNorm, limitErr, sourceErr := normalizeText(raw, at)
	if limitErr == nil && len(raw.Unread) > 0 {
		limitErr = unreadError(raw)
	}

	if len(fromReport) == 0 {
		// The text alone.
		rec.Warning = reportErr
		if len(raw.Limits) == 0 && len(raw.Unread) == 0 {
			rec.Error = &Error{Stage: StageParse, Reason: ReasonNoLimits,
				Detail: "no line of the form \"<label>: <n>% used\""}
			return rec
		}
		rec.Raw = raw
		if len(textNorm.Limits) > 0 {
			rec.Norm = textNorm
		}
		if limitErr == nil {
			limitErr = sourceErr
		}
		rec.Error = limitErr
		rec.OK = rec.Error == nil
		return rec
	}

	rec.Raw = raw
	norm := &Norm{Source: textNorm.Source, Limits: fromReport, From: ValuesFromReport}
	rec.Norm = norm
	// A kind this application does not know has no label of its own: it
	// takes the text's, when the text has as many limits, or else its kind.
	for i := range norm.Limits {
		l := &norm.Limits[i]
		if l.Label == "" && len(textNorm.Limits) == len(norm.Limits) {
			l.Label = textNorm.Limits[i].Label
		}
		if l.Label == "" {
			l.Label = l.Kind
		}
		if l.Label == "" {
			l.Label = fmt.Sprintf("limit %d", i+1)
		}
	}
	// The text was read in whole when every line that looks like a limit
	// gave one.
	textWhole := len(raw.Limits) > 0 && len(raw.Unread) == 0 && len(textNorm.Limits) == len(raw.Limits)
	diff := compare(norm.Limits, textNorm.Limits)
	switch {
	case diff == "" && limitErr == nil:
		// They agree.
	case diff == "" || !textWhole:
		// The text could not be read, in whole or in part (when they agree:
		// a reset time in a form that cannot be converted). That it differs
		// from the report then says nothing about the report.
		if limitErr == nil {
			limitErr = &Error{Stage: StageParse, Reason: ReasonUnexpectedFormat, Detail: diff}
		}
		rec.Warning = textWarning(limitErr)
	default:
		rec.Error = &Error{Stage: StageCompare, Reason: ReasonReadersDisagree, Detail: diff}
		norm.Limits = append(norm.Limits, onlyInText(norm.Limits, textNorm.Limits)...)
	}
	if rec.Error == nil {
		rec.Error = sourceErr
	}
	rec.OK = rec.Error == nil
	return rec
}

// textWarning says that the text could not be read while the report could.
func textWarning(err *Error) *Error {
	w := *err
	w.Detail = "the values are from the usage report; in the text: " + w.Detail
	return &w
}

// onlyInText gives the limits the text has under labels the report does not
// have. When the two share no label at all, the text's labels may simply have
// changed, and none is given.
func onlyInText(report, text []NormLimit) []NormLimit {
	have := map[string]bool{}
	for _, l := range report {
		have[strings.ToLower(l.Label)] = true
	}
	var only []NormLimit
	for _, l := range text {
		if !have[strings.ToLower(l.Label)] {
			only = append(only, l)
		}
	}
	if len(only) == len(text) {
		return nil
	}
	return only
}
