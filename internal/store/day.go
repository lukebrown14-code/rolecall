package store

import (
	"strings"
	"time"
)

// Date string lengths for LocalDay's fast path.
const (
	dateOnlyLen  = len(time.DateOnly)
	rfc3339MinLn = len("2006-01-02T15:04:05Z")
)

// LocalDay is the day a date in a meta.yml counts on, as SCHEMA reads it: an RFC 3339
// timestamp (a status_log at) counts on its date in loc, the Owner's time zone; a
// YYYY-MM-DD value, or a zoneless YYYY-MM-DDTHH:MM (a next_step at), keeps the day
// written. The day is midnight UTC of that date, so whole-day differences never meet a
// daylight-saving hour. ok is false when the value holds no date. It is the one place a
// file's date is turned into a day; Today is the clock's side of the same comparison.
func LocalDay(at string, loc *time.Location) (time.Time, bool) {
	if len(at) < dateOnlyLen {
		return time.Time{}, false
	}
	if len(at) >= rfc3339MinLn {
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			y, m, d := t.In(loc).Date()
			return time.Date(y, m, d, 0, 0, 0, 0, time.UTC), true
		}
	}
	date, _, _ := strings.Cut(at, "T")
	return parseDateOnly(date)
}

// parseDateOnly parses YYYY-MM-DD as midnight UTC without allocating a parse error on failure.
func parseDateOnly(s string) (time.Time, bool) {
	if len(s) != dateOnlyLen || s[4] != '-' || s[7] != '-' {
		return time.Time{}, false
	}
	y, ok1 := parseDigits(s[0:4])
	m, ok2 := parseDigits(s[5:7])
	d, ok3 := parseDigits(s[8:10])
	if !ok1 || !ok2 || !ok3 || m < 1 || m > 12 || d < 1 || d > 31 {
		return time.Time{}, false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Year() != y || int(t.Month()) != m || t.Day() != d {
		return time.Time{}, false
	}
	return t, true
}

func parseDigits(s string) (int, bool) {
	const decimalBase = 10
	n := 0
	for i := range len(s) {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*decimalBase + int(c-'0')
	}
	return n, true
}

// Today is now's date in now's own zone, as a day LocalDay can be compared with.
func Today(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
