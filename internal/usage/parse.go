package usage

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	// The reset times name an IANA zone such as Asia/Tokyo. Windows has no
	// zone database of its own, so embed one.
	_ "time/tzdata"
)

// analysisHeading starts the analysis that follows the limits ("What's
// contributing to your limits usage?", and since Claude Code 2.1.358 "What's
// contributing to your usage?"). Nothing after it is a limit line.
const analysisHeading = "What's contributing"

// sourcePrefix starts the first line when the usage is paid by a plan.
const sourcePrefix = "You are currently using "

// limitLine matches the start of a limit line: the label and the usage of
// "Current session: 35% used · resets Oct 15 at 2:20pm (Asia/Tokyo)". What
// follows is cut at " · " into parts; see parseText.
var limitLine = regexp.MustCompile(`^(\S.*?): (\d+(?:\.\d+)?% used)(.*)$`)

// limitLike matches a line that has the looks of a limit ("<label>: ... 12%")
// without being one this application can read.
var limitLike = regexp.MustCompile(`^\S[^:]*: .*\d%`)

const resetsPrefix = "resets "

// Parse cuts the /usage text into its pieces without changing them. It fails
// when the text has no limit.
func Parse(text string) (*Raw, *Error) {
	raw := parseText(text)
	switch {
	case len(raw.Limits) > 0:
		return raw, nil
	case len(raw.Unread) > 0:
		return raw, unreadError(raw)
	}
	return nil, &Error{Stage: StageParse, Reason: ReasonNoLimits,
		Detail: "no line of the form \"<label>: <n>% used\""}
}

// unreadError is the error for lines that look like limits but could not be
// read.
func unreadError(raw *Raw) *Error {
	return &Error{Stage: StageParse, Reason: ReasonUnexpectedFormat,
		Detail: fmt.Sprintf("a line that looks like a limit could not be read: %q", raw.Unread[0])}
}

// parseText cuts the /usage text into its pieces.
//
// A limit line is "<label>: <n>% used", followed by any number of parts set
// apart by " · ". The part that starts with "resets" is the reset time; the
// others (such as "51m of 5h", which Claude Code 2.1.358 added) are kept as
// they are, so that a part added later does not hide the limit. A line that
// looks like a limit but is not of this form is kept too, as unread.
func parseText(text string) *Raw {
	raw := &Raw{Limits: []RawLimit{}}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, analysisHeading) {
			break
		}
		if i == 0 && strings.HasPrefix(line, sourcePrefix) {
			s := line
			raw.Source = &s
			continue
		}
		m := limitLine.FindStringSubmatch(line)
		if m == nil {
			if limitLike.MatchString(line) {
				raw.Unread = append(raw.Unread, line)
			}
			continue
		}
		limit := RawLimit{Label: m[1], Usage: m[2]}
		for _, part := range strings.Split(m[3], " · ") {
			part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "·"))
			switch {
			case part == "":
			case limit.ResetsAt == nil && strings.HasPrefix(part, resetsPrefix):
				r := strings.TrimPrefix(part, resetsPrefix)
				limit.ResetsAt = &r
			default:
				limit.Extra = append(limit.Extra, part)
			}
		}
		raw.Limits = append(raw.Limits, limit)
	}
	return raw
}

// resetTime matches "Oct 15 at 2:20pm (Asia/Tokyo)" and "7am (Asia/Tokyo)",
// and "Nov 8, 11:30am (Asia/Tokyo)", the form Claude Code 2.1.319 (checked
// on 2026-11-08) prints instead of the first. A reset in another year than the
// current one has the year too: "Jan 4, 2027, 5pm (Asia/Tokyo)" (2026-12-28).
var resetTime = regexp.MustCompile(`^(?:([A-Z][a-z]{2}) (\d{1,2})(?:, (\d{4}))?(?: at|,) )?(\d{1,2})(?::(\d{2}))?(am|pm)(?: \(([^)]+)\))?$`)

// Normalize converts the pieces into fixed forms. at is when the text was
// read; most reset times carry no year, and some carry no date, so these are
// taken from the reading time.
//
// What cannot be converted does not take the rest with it: the result has
// everything else, and the error is about the first such piece. The result is
// nil only when no limit is left.
func Normalize(raw *Raw, at time.Time) (*Norm, *Error) {
	norm, limitErr, sourceErr := normalizeText(raw, at)
	if limitErr == nil {
		limitErr = sourceErr
	}
	if len(norm.Limits) == 0 {
		return nil, limitErr
	}
	return norm, limitErr
}

// normalizeText is Normalize with the first error about a limit and the one
// about the first line apart. The result is never nil.
func normalizeText(raw *Raw, at time.Time) (norm *Norm, limitErr, sourceErr *Error) {
	failed := func(err *Error) {
		if limitErr == nil {
			limitErr = err
		}
	}
	norm = &Norm{Limits: make([]NormLimit, 0, len(raw.Limits)), From: ValuesFromText}
	if raw.Source != nil {
		src, err := normalizeSource(*raw.Source)
		if err != nil {
			sourceErr = err
		} else {
			norm.Source = &src
		}
	}
	for _, l := range raw.Limits {
		pct, convErr := strconv.ParseFloat(strings.TrimSuffix(l.Usage, "% used"), 64)
		if convErr != nil {
			failed(&Error{Stage: StageNormalize, Reason: ReasonUnexpectedFormat,
				Detail: fmt.Sprintf("usage of %q: %q", l.Label, l.Usage)})
			continue
		}
		n := NormLimit{Label: l.Label, UsedPct: int(math.Round(pct))}
		n.Kind, n.Group = kindOfLabel(l.Label)
		if l.ResetsAt != nil {
			t, err := normalizeReset(*l.ResetsAt, at)
			if err != nil {
				err.Detail = fmt.Sprintf("reset of %q: %s", l.Label, err.Detail)
				failed(err)
				n.ResetText = *l.ResetsAt
			} else {
				s := t.UTC().Format(time.RFC3339)
				n.ResetsAt = &s
			}
		}
		norm.Limits = append(norm.Limits, n)
	}
	return norm, limitErr, sourceErr
}

func normalizeSource(line string) (Source, *Error) {
	switch {
	case strings.HasPrefix(line, sourcePrefix+"your subscription "):
		return SourceSubscription, nil
	case strings.HasPrefix(line, sourcePrefix+"your overages "):
		return SourceOverage, nil
	}
	return "", &Error{Stage: StageNormalize, Reason: ReasonUnexpectedFormat,
		Detail: fmt.Sprintf("source: %q", line)}
}

// normalizeReset turns a reset time as printed into an absolute time.
//
// A printed year is taken as it is. Mostly there is none, and when the reset is
// today there may be no date either. Of the candidates around the reading time (the previous,
// same and next year, or day), the one closest to the reading time is taken:
// a reset is never more than about a week away, so the others are months or
// a day off.
func normalizeReset(s string, at time.Time) (time.Time, *Error) {
	m := resetTime.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, &Error{Stage: StageNormalize, Reason: ReasonUnexpectedFormat,
			Detail: fmt.Sprintf("%q", s)}
	}
	monthText, dayText, yearText, hourText, minuteText, ampm, zone := m[1], m[2], m[3], m[4], m[5], m[6], m[7]
	if zone == "" {
		return time.Time{}, &Error{Stage: StageNormalize, Reason: ReasonNoTimeZone,
			Detail: fmt.Sprintf("%q", s)}
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return time.Time{}, &Error{Stage: StageNormalize, Reason: ReasonUnknownTimeZone,
			Detail: fmt.Sprintf("%q: %v", s, err)}
	}

	hour, _ := strconv.Atoi(hourText)
	minute := 0
	if minuteText != "" {
		minute, _ = strconv.Atoi(minuteText)
	}
	if hour < 1 || hour > 12 || minute > 59 {
		return time.Time{}, &Error{Stage: StageNormalize, Reason: ReasonUnexpectedFormat,
			Detail: fmt.Sprintf("%q: no such time", s)}
	}
	hour %= 12
	if ampm == "pm" {
		hour += 12
	}

	local := at.In(loc)
	var candidates []time.Time
	if monthText == "" {
		for _, d := range []int{-1, 0, 1} {
			candidates = append(candidates,
				time.Date(local.Year(), local.Month(), local.Day()+d, hour, minute, 0, 0, loc))
		}
	} else {
		month, err := time.Parse("Jan", monthText)
		if err != nil {
			return time.Time{}, &Error{Stage: StageNormalize, Reason: ReasonUnexpectedFormat,
				Detail: fmt.Sprintf("%q: month", s)}
		}
		day, _ := strconv.Atoi(dayText)
		years := []int{local.Year() - 1, local.Year(), local.Year() + 1}
		if yearText != "" {
			y, _ := strconv.Atoi(yearText)
			years = []int{y}
		}
		for _, y := range years {
			c := time.Date(y, month.Month(), day, hour, minute, 0, 0, loc)
			// time.Date rolls Feb 30 over into March; such a date is not
			// one that was printed.
			if c.Month() == month.Month() && c.Day() == day {
				candidates = append(candidates, c)
			}
		}
		if len(candidates) == 0 {
			return time.Time{}, &Error{Stage: StageNormalize, Reason: ReasonUnexpectedFormat,
				Detail: fmt.Sprintf("%q: no such date", s)}
		}
	}

	best := candidates[0]
	for _, c := range candidates[1:] {
		if absDuration(c.Sub(at)) < absDuration(best.Sub(at)) {
			best = c
		}
	}
	return best, nil
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}
