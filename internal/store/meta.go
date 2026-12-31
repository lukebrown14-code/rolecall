package store

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var keyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)
var entryPattern = regexp.MustCompile(`^  - \{status: ([A-Za-z]+), at: ([^,}]+)(, approx: (true|false))?\}([ \t]+#.*)?$`)

// The meta.yml keys a Sweep writes about where a Lead came from and which Search rule,
// if any, dismissed it.
const (
	keyPosted          = "posted"
	keyPostedLabel     = "posted_label"
	keyApplicants      = "applicants"
	keySource          = "source"
	keyFilterReason    = "filter_reason"
	keyFilterNote      = "filter_note"
	keyFilterOverruled = "filter_overruled"
)

// The Search rules a filter_reason can name.
const (
	FilterExpired        = "expired"
	FilterBlocker        = "blocker"
	FilterApplicantCap   = "applicant_cap"
	FilterLocation       = "location"
	FilterContractLength = "contract_length"
	FilterClosed         = "closed"
	FilterPulled         = "pulled"
	FilterDuplicate      = "duplicate"
)

// FilterReasons are the valid filter_reason values.
var FilterReasons = []string{FilterExpired, FilterBlocker, FilterApplicantCap, FilterLocation, FilterContractLength,
	FilterClosed, FilterPulled, FilterDuplicate}

// The reasons a record is refused that the text reader and the SQLite row mapping share.
var (
	errUnknownStatus   = errors.New("unknown Status")
	errStatusTimestamp = errors.New("invalid status timestamp")
	errNextStepAt      = errors.New("invalid next_step at (YYYY-MM-DD or YYYY-MM-DDTHH:MM)")
	errEmptyContact    = errors.New("empty contacts entry")
)

func validStatus(s string) bool { return slices.Contains(Statuses, s) }

// blank is SCHEMA's blank line or value: empty or only spaces and tabs. strings.TrimSpace
// would also take a vertical tab or form feed for one.
func blank(s string) bool { return strings.Trim(s, " \t") == "" }

// wholeNumber reads SCHEMA's whole number (schema, applicants, term_months): ASCII digits
// only, no sign, within a signed 64-bit integer. strconv.Atoi alone accepts "+5".
func wholeNumber(v string) (int, bool) {
	if !wholePattern.MatchString(v) {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return int(n), err == nil
}

// validTimestamp is a status_log at: RFC 3339 with an offset of at most 23:59, or a date.
// time.Parse alone takes a +24:00 or +23:60 offset.
func validTimestamp(s string) bool {
	if _, err := time.Parse(time.RFC3339, s); err != nil {
		_, err = time.Parse(time.DateOnly, s)
		return err == nil
	}
	if strings.HasSuffix(s, "Z") {
		return true
	}
	offset := s[len(s)-len("00:00"):]
	return offset[:2] <= "23" && offset[3:] <= "59"
}

// ParseError is a record the store cannot read: the meta.yml and the first line it failed
// on, or for a SQLite record its Application folder and no line, and why. Its text is
// "path:line: reason", or "path: reason" without a line.
type ParseError struct {
	Path   string
	Line   int
	Reason error
}

func (e *ParseError) Error() string {
	if e.Line == 0 {
		return DisplayText(fmt.Sprintf("%s: %v", e.Path, e.Reason))
	}
	return DisplayText(fmt.Sprintf("%s:%d: %v", e.Path, e.Line, e.Reason))
}

func (e *ParseError) Unwrap() error { return e.Reason }

// readApplication reads meta.yml text b of the folder dir. A record it cannot read comes
// back with Malformed set, naming the first line at fault.
func readApplication(dir string, b []byte) Application {
	r := metaReader{a: Application{Folder: dir, Schema: 1, Status: StatusLead}, seen: map[string]bool{}}
	fail := func(n int, err error) Application {
		r.a.Malformed = &ParseError{Path: filepath.Join(dir, metaFile), Line: n, Reason: err}
		return r.a
	}
	if !utf8.Valid(b) || strings.Contains(string(b), "\r") || !strings.HasSuffix(string(b), "\n") {
		return fail(1, fmt.Errorf("expected UTF-8, LF and trailing newline"))
	}
	for n, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if err := r.line(line); err != nil {
			return fail(n+1, err)
		}
	}
	if err := r.finish(); err != nil {
		return fail(1, err)
	}
	return r.a
}

// metaReader reads meta.yml one line at a time into a.
type metaReader struct {
	a    Application
	seen map[string]bool
	// inLog and inContacts say which list the indented lines that follow belong to.
	inLog, inContacts bool
	// unused says those lines are the value of a key Rolecall does not use, so any may follow,
	// and near is the key it reads that one is a typing mistake from, or "".
	unused bool
	near   string
	// legacy is the dashboard era's single contact, if the text has one.
	legacy string
}

// line reads one line: a comment or blank, an entry of the open list, or a key.
func (r *metaReader) line(line string) error {
	switch {
	case blank(line) || strings.HasPrefix(line, "#"):
		return nil
	case strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t"):
		if r.unused {
			// Most likely a list Rolecall reads: without it the record would lose it.
			if r.near != "" {
				return fmt.Errorf("lines under a key that is one typing mistake from %s", r.near)
			}
			return nil
		}
		return r.entry(line)
	default:
		return r.key(line)
	}
}

// entry reads an indented line: a Contact under contacts or a status_log change.
func (r *metaReader) entry(line string) error {
	if r.inContacts {
		c, err := readContactEntry(line)
		if err != nil {
			return err
		}
		r.a.Contacts = append(r.a.Contacts, c)
		return nil
	}
	m := entryPattern.FindStringSubmatch(line)
	if !r.inLog || m == nil {
		return fmt.Errorf("invalid status_log entry or unexpected nesting")
	}
	if !validStatus(m[1]) {
		return errUnknownStatus
	}
	if !validTimestamp(m[2]) {
		return errStatusTimestamp
	}
	r.a.appendHistory(StatusEntry{Status: m[1], At: m[2], Approx: m[4] == "true"})
	return nil
}

// key reads a top-level `key: value` line, opening a list when the key starts one.
func (r *metaReader) key(line string) error {
	k, raw, ok := strings.Cut(line, ":")
	if !ok || !keyPattern.MatchString(k) || r.seen[k] {
		return fmt.Errorf("invalid or duplicate key")
	}
	r.seen[k] = true
	r.inLog, r.inContacts = k == keyStatusLog, k == keyContacts
	r.unused = false
	if !usedKey(k) {
		// Kept in the file as it is: see OldDetails.
		block, err := unusedValue(raw)
		r.unused, r.near = block, ""
		if block {
			r.near = nearUsedKey(k)
		}
		return err
	}
	switch k {
	case keyContacts:
		if !emptyList(raw) {
			return fmt.Errorf("invalid contacts")
		}
		r.inContacts = blank(raw)
		return nil
	case keyNextStep:
		ns, err := readNextStep(raw)
		if err != nil {
			return err
		}
		r.a.NextStep = ns
		return nil
	case keyStatusLog:
		if !emptyList(raw) {
			return fmt.Errorf("invalid status_log")
		}
		r.inLog = strings.Trim(raw, " \t") != "[]"
		return nil
	}
	v, err := scalar(raw)
	if err != nil {
		return err
	}
	if k == keyLegacyContact {
		r.legacy = v
		return nil
	}
	return r.a.readField(k, v)
}

// emptyList reports whether raw, the text after a list's key, is nothing or `[]`.
func emptyList(raw string) bool {
	t := strings.Trim(raw, " \t")
	return t == "" || t == "[]"
}

// finish applies what only the whole record settles: the required keys, resume_only from
// the Cover letter requirement, and the legacy contact.
func (r *metaReader) finish() error {
	if r.seen[KeyCoverLetterRequirement] {
		r.a.ResumeOnly = r.a.CoverLetterRequirement == LetterOmitted
	}
	for _, k := range []string{keyTitle, keyCompany, keyTrack} {
		if !r.seen[k] {
			return fmt.Errorf("missing %s", k)
		}
	}
	// The dashboard era's single `contact` still reads, as the one Contact, until the
	// Owner saves a contacts list.
	if c, ok := legacyContact(r.legacy); ok && !r.seen[keyContacts] {
		r.a.Contacts = []Contact{c}
	}
	return nil
}

// readField reads one scalar meta.yml key: every key but schema's nested lists, next_step
// and the legacy contact. The SQLite store reads its columns through it too, so a row and
// its text projection pass the same checks.
func (a *Application) readField(k, v string) error {
	if handled, err := a.readAdFact(k, v); handled {
		return err
	}
	if handled, err := a.readSalary(k, v); handled {
		return err
	}
	switch k {
	case "schema":
		version, ok := wholeNumber(v)
		if ok && version > 1 {
			return fmt.Errorf("schema %d is newer than this version; upgrade rolecall", version)
		}
		if !ok || version != 1 {
			return fmt.Errorf("unsupported schema")
		}
	// The strings the UI draws are cleaned once here, so no escape a scraped ad
	// carried reaches the terminal (DisplayText).
	case keyTitle:
		a.Title = DisplayText(v)
	case keyCompany:
		a.Company = DisplayText(v)
	case keyTrack:
		// Spaces around a Track are noise from a hand edit: " SWE " is SWE, not a
		// second Track that workspace.json could never list.
		a.Track = strings.TrimSpace(DisplayText(v))
	case keyURL:
		a.URL = DisplayText(v)
	case keyAggregatorURL:
		a.AggregatorURL = DisplayText(v)
	case keyCloses:
		return setDate(&a.Closes, k, v)
	case keyFit:
		if v != "" && !slices.Contains(Fits, v) {
			return fmt.Errorf("invalid Fit")
		}
		a.Fit = v
	case keyPosted:
		return setDate(&a.Posted, k, v)
	case keyPostedLabel:
		a.PostedLabel = DisplayText(v)
	case keyApplicants:
		if v != "" {
			count, ok := wholeNumber(v)
			if !ok {
				return fmt.Errorf("invalid applicants")
			}
			a.Applicants = &count
		}
	case keySource:
		a.Source = strings.TrimSpace(DisplayText(v))
	case keyFilterReason:
		if v != "" && !slices.Contains(FilterReasons, v) {
			return fmt.Errorf("invalid filter_reason")
		}
		a.FilterReason = v
	case keyFilterNote:
		a.FilterNote = DisplayText(v)
	case keyCloseReason:
		a.CloseReason = strings.TrimSpace(DisplayText(v))
	case keyFollowedUp:
		a.FollowedUp = readFollowedUp(v)
	case keyFilterOverruled:
		return setFlag(&a.FilterOverruled, k, v)
	case keyClosesUnclear:
		return setFlag(&a.ClosesUnclear, k, v)
	case "resume_only":
		if err := setFlag(&a.ResumeOnly, k, v); err != nil {
			return err
		}
		if v == "false" && a.CoverLetterRequirement == "" {
			a.CoverLetterRequirement = LetterRequested
		}
	case KeyCoverLetterRequirement:
		if !slices.Contains(CoverLetterRequirements, v) {
			return fmt.Errorf("invalid %s", KeyCoverLetterRequirement)
		}
		a.CoverLetterRequirement = v
	}
	return nil
}

// setDate reads the value of a date key, which may be empty.
func setDate(dst *string, key, v string) error {
	if v != "" {
		if _, err := time.Parse("2006-01-02", v); err != nil {
			return fmt.Errorf("invalid %s date", key)
		}
	}
	*dst = v
	return nil
}

// setFlag reads the value of a true or false key.
func setFlag(dst *bool, key, v string) error {
	if v != "true" && v != "false" {
		return fmt.Errorf("invalid %s", key)
	}
	*dst = v == "true"
	return nil
}

// setNumber reads the value of an amount key; an empty one leaves dst as it is.
func setNumber(dst **float64, key, v string) error {
	if v == "" {
		return nil
	}
	if !numberPattern.MatchString(v) {
		return fmt.Errorf("invalid %s", key)
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return fmt.Errorf("invalid %s", key)
	}
	*dst = &f
	return nil
}
