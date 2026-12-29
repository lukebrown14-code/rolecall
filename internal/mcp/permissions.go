package mcp

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// What an MCP client may write: SCHEMA.md → "Who may change what", the MCP server and
// Agent rows. The client can be misled by a hostile job ad, so everything here is a list
// of what is allowed. A key, Document or path that is not on it is refused, so one added
// to SCHEMA.md or the store later is refused until someone adds it here on purpose.

// keyRule is what a meta.yml key takes from a client.
type keyRule struct {
	// want says what the value has to be, for the refusal of any other.
	want string
	// required marks a key that cannot be cleared; null or "" clears any other.
	required bool
	// read is the value as meta.yml holds it. ok is false when v is not what want says.
	read func(v any) (value string, ok bool)
	// limit is the most characters the value takes; 0 is sweep.MaxField.
	limit int
}

// textLimits tells a client the limits of keyRule.
var textLimits = fmt.Sprintf("Text takes at most %d characters, and url, aggregator_url and search_query %d.", sweep.MaxField, sweep.MaxURL)

// The meta.yml keys named more than once here and in the tools.
const (
	keyTitle   = "title"
	keyCompany = "company"
	keyTrack   = "track"
	keyURL     = "url"
	keyFit     = "fit"
	keyAddedBy = "added_by"
	// keyFilterOverruled is never a client's to set: capture_lead writes it after an override.
	keyFilterOverruled = "filter_overruled"
	// keyAggregatorURL is the listing an ad was found on, when url is the employer's own posting.
	keyAggregatorURL = "aggregator_url"
	// keyJDCompleteness is what jd.md holds.
	keyJDCompleteness = "jd_completeness"
)

// updateRules are the keys update_application may patch: the Agent row's, apart from fit,
// which only set_fit writes because it checks that there is an ad to judge, and
// jd_completeness, which only update_jd writes because it describes the text beside it.
var updateRules = map[string]keyRule{
	store.KeyCoverLetterRequirement: choiceRule(store.CoverLetterRequirements),
	keyTitle:                        {want: wantText, required: true, read: readText},
	keyCompany:                      {want: wantText, required: true, read: readText},
	keyTrack:                        {want: "a Track", required: true, read: readText},
	keyURL:                          {want: wantAddress, read: readAddress, limit: sweep.MaxURL},
	keyAggregatorURL:                {want: wantAddress, read: readAddress, limit: sweep.MaxURL},
	"closes":                        {want: wantDate, read: readDate},
	"resume_only":                   {want: wantFlag, required: true, read: readFlag},
	"posted":                        {want: wantDate, read: readDate},
	"posted_label":                  {want: wantText, read: readText},
	"applicants":                    {want: "a whole number", read: readWhole(0)},
	"source":                        {want: wantText, read: readText},
	"salary_expected":               {want: wantAmount, read: readAmount},
	"salary_basis":                  choiceRule(store.SalaryBases),
	"salary_stated_as":              {want: wantText, read: readText},
}

// captureRules are the keys capture_lead may start a Lead with: the Agent row's, apart
// from the Owner's own (resume_only, salary_*) and fit, plus what the ad itself says,
// which only a new folder takes.
var captureRules = func() map[string]keyRule {
	rules := map[string]keyRule{
		store.KeyCoverLetterRequirement: updateRules[store.KeyCoverLetterRequirement],
		"location":                      {want: wantText, read: readText},
		"work_arrangement":              choiceRule(store.WorkArrangements),
		"recruiter":                     {want: wantText, read: readText},
		"employment_type":               choiceRule(store.EmploymentTypes),
		"term_months":                   {want: "a whole number of 1 or more", read: readWhole(1)},
		"extension":                     choiceRule(store.ExtensionValues),
		"sponsorship":                   choiceRule(store.SponsorshipValues),
		"pay_min":                       {want: wantAmount, read: readAmount},
		"pay_max":                       {want: wantAmount, read: readAmount},
		"pay_unit":                      choiceRule(store.PayUnits),
		"currency":                      {want: "a three-letter code such as AUD", read: readCurrency},
		"closes_unclear":                {want: wantFlag, required: true, read: readFlag},
		keyJDCompleteness:               choiceRule(store.JDCompleteness),
		"search_query":                  {want: wantText, read: readText, limit: sweep.MaxURL},
	}
	for _, key := range []string{keyTitle, keyCompany, keyTrack, keyURL, keyAggregatorURL, "closes", "posted", "posted_label", "applicants", "source"} {
		rules[key] = updateRules[key]
	}
	return rules
}()

// refusedKeyHints say where to go instead, for the keys a client is likeliest to try.
var refusedKeyHints = map[string]string{
	keyFit:            "use set_fit, which needs the ad and saves the reasoning with it",
	keyJDCompleteness: "use update_jd, which replaces the ad's text with it",
	"status":          "use move_application",
	"status_log":      "use move_application",
}

// agentDocuments are the kinds write_document takes (docs/reference/mcp.md), by the names of
// applicationFiles. The others there are the ad, the Owner's notes and set_fit's fit.md.
var agentDocuments = []string{"resume", "cover-letter", "gaps", "follow-up", "prep", "answers"}

const (
	wantText    = "text"
	wantAddress = "a full http:// or https:// address"
	wantDate    = "a date like 2026-01-31"
	wantFlag    = "true or false"
	wantAmount  = "a number of 0 or more"
)

// allowedKeys checks every field against rules and returns the meta.yml values to write.
// One bad field refuses them all, so nothing is half written: first any key not in rules,
// then any value its key does not take. A Track's is also for allowedTrack to check.
func allowedKeys(rules map[string]keyRule, fields map[string]any) (map[string]string, error) {
	keys := slices.Sorted(maps.Keys(fields))
	for _, key := range keys {
		if _, ok := rules[key]; !ok {
			reason := fmt.Sprintf("the key %q is not one this tool may write", key)
			if hint := refusedKeyHints[key]; hint != "" {
				reason += "; " + hint
			}
			return nil, &Error{Code: Refused, Reason: reason}
		}
	}
	out := make(map[string]string, len(fields))
	for _, key := range keys {
		rule := rules[key]
		if v := fields[key]; (v == nil || v == "") && !rule.required {
			out[key] = ""
			continue
		}
		value, ok := rule.read(fields[key])
		if !ok || value == "" && rule.required {
			return nil, &Error{Code: Invalid, Reason: key + " must be " + rule.want}
		}
		if e := allowedLength(key, value, cmp.Or(rule.limit, sweep.MaxField)); e != nil {
			return nil, e
		}
		out[key] = value
	}
	return out, nil
}

// allowedLength refuses a value too long for name, rather than cut it: every list and read
// returns these, so one huge value would fill a client's context each time.
func allowedLength(name, value string, limit int) *Error {
	if utf8.RuneCountInString(value) > limit {
		return &Error{Code: Invalid, Reason: fmt.Sprintf("%s must be at most %d characters", name, limit)}
	}
	return nil
}

// allowedTrack refuses a Track that is not one of tracks, the Workspace's. A Workspace with
// none yet takes any valid name that is not a folder jobs/ uses for something else.
func allowedTrack(track string, tracks []string) error {
	if len(tracks) > 0 {
		if !slices.Contains(tracks, track) {
			return &Error{Code: Invalid, Reason: fmt.Sprintf("track %q is not one of the Workspace's: %s", track, strings.Join(tracks, ", "))}
		}
		return nil
	}
	if store.ValidTrackList([]string{track}) != nil || strings.HasPrefix(track, ".") || strings.EqualFold(track, archiveTrack) || strings.EqualFold(track, "manual-sweeps") {
		return &Error{Code: Invalid, Reason: fmt.Sprintf("track %q is not a valid Track name", track)}
	}
	return nil
}

// argumentJD is the argument that holds an ad's text.
const argumentJD = "jd_markdown"

// maxMarkdown is the most text one file takes, in bytes: far past any ad or Resume, and
// short of what would slow the front ends that read it.
const maxMarkdown = 1 << 20

// markdownLimit is maxMarkdown as a client is told it.
const markdownLimit = "1 MiB"

// allowedMarkdown refuses text that would wipe a file, or fill the disk. argument is the
// client's name for it.
func allowedMarkdown(argument, text string) *Error {
	switch {
	case strings.TrimSpace(text) == "":
		return &Error{Code: Invalid, Reason: argument + " must not be empty"}
	case len(text) > maxMarkdown:
		return &Error{Code: Invalid, Reason: argument + " must be at most " + markdownLimit}
	}
	return nil
}

// allowedCompleteness refuses a jd_completeness that does not say what the ad's text is.
func allowedCompleteness(value string) *Error {
	rule := captureRules[keyJDCompleteness]
	if _, ok := rule.read(value); !ok {
		return &Error{Code: Invalid, Reason: keyJDCompleteness + " must be " + rule.want}
	}
	return nil
}

func choiceRule(values []string) keyRule {
	return keyRule{want: "one of " + strings.Join(values, ", "), read: func(v any) (string, bool) {
		s, ok := v.(string)
		return s, ok && slices.Contains(values, s)
	}}
}

// readText is one line of text, without the control and hidden characters the front ends
// drop too (store.DisplayText): it often comes from a scraped ad.
func readText(v any) (string, bool) {
	s, ok := v.(string)
	return strings.TrimSpace(store.DisplayText(s)), ok
}

// readAddress is a web address. The front ends open it, so no other scheme is taken.
func readAddress(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok && s == strings.TrimSpace(store.DisplayText(s)) && store.URLKey(s) != ""
}

func readDate(v any) (string, bool) {
	s, ok := v.(string)
	_, err := time.Parse(time.DateOnly, s)
	return s, ok && err == nil
}

func readFlag(v any) (string, bool) {
	b, ok := v.(bool)
	return strconv.FormatBool(b), ok
}

// maxWhole is the largest whole number a JSON number holds exactly.
const maxWhole = 1 << 53

func readWhole(least float64) func(any) (string, bool) {
	return func(v any) (string, bool) {
		n, ok := v.(float64)
		return strconv.FormatFloat(n, 'f', -1, 64), ok && n >= least && n <= maxWhole && n == math.Trunc(n)
	}
}

func readAmount(v any) (string, bool) {
	n, ok := v.(float64)
	return strconv.FormatFloat(n, 'f', -1, 64), ok && n >= 0 && n <= maxWhole
}

func readCurrency(v any) (string, bool) {
	s, ok := v.(string)
	const codeLength = 3
	return s, ok && len(s) == codeLength && !strings.ContainsFunc(s, func(r rune) bool { return r < 'A' || r > 'Z' })
}

// archiveTrack is the folder under jobs/ that is a read-only archive (SCHEMA.md).
const archiveTrack = "_archive"

// inArchive reports that folder, with its links followed, is in the archive. They are
// compared as files, so a case-insensitive disk cannot reach it as _Archive.
func inArchive(root, folder string) bool {
	archive, err := os.Stat(filepath.Join(root, "jobs", archiveTrack))
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist) // one that cannot be told apart is not served
	}
	for {
		if info, err := os.Stat(folder); err == nil && os.SameFile(info, archive) {
			return true
		}
		parent := filepath.Dir(folder)
		if parent == folder {
			return false
		}
		folder = parent
	}
}

// writableApplication is resolveApplicationID for a tool that writes: the folder must also
// be one a Scan lists, so not reached through a symlink, and its meta.yml a real file.
func writableApplication(s *store.Store, id string) (string, *Error) {
	root := s.Root()
	folder, e := resolveApplicationID(s, id)
	if e != nil {
		return "", e
	}
	for _, dir := range []string{filepath.Dir(folder), folder} {
		if e := ownPath(root, dir, fs.ModeDir); e != nil {
			return "", e
		}
	}
	if e := ownPath(root, filepath.Join(folder, "meta.yml"), 0); e != nil {
		return "", e
	}
	return folder, nil
}

// ownPath refuses to write to or through a path that exists and is not kind: a regular
// file (0) or a folder (fs.ModeDir). A symlink is neither, wherever it leads. A path that
// does not exist is fine: the write makes it.
func ownPath(root, path string, kind fs.FileMode) *Error {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return &Error{Code: ExternalFailed, Path: path, Reason: reasonUnreadable}
	case info.Mode().Type() == kind:
		return nil
	case info.Mode()&fs.ModeSymlink != 0:
		if _, e := resolveWithin(root, path); e != nil && e.Code == Invalid {
			return e
		}
		return &Error{Code: Refused, Path: path, Reason: "is a symlink, and Rolecall writes only to the Workspace's own files"}
	}
	return &Error{Code: Refused, Path: path, Reason: "is not the kind of file this tool writes"}
}

// agentProfileFiles are the Profile files the Profile tools read and write, by these names
// only: whole with replace_profile_file, one `##` section with replace_profile_section, or
// back to an earlier version with restore_profile_version. form-answers.yml has its own tools.
var agentProfileFiles = []string{"master-profile.md", "projects.md", "writing-preferences.md", "phrasing-bank.md"}

// profileFileList is agentProfileFiles as a client is told them.
var profileFileList = strings.Join(agentProfileFiles, ", ")

// allowedProfileFile refuses a name that is not one of agentProfileFiles: never a path.
func allowedProfileFile(name string) *Error {
	if !slices.Contains(agentProfileFiles, name) {
		return &Error{Code: Invalid, Reason: "file must be one of " + profileFileList}
	}
	return nil
}

// formAnswersName is form-answers.yml as profile_history and restore_profile_version take
// it. Its answers are written one at a time with set_form_answer and remove_form_answer.
const formAnswersName = "form-answers.yml"

// sensitiveFormSections hold the answers only the Owner's explicit instruction for that
// value may change. A call says it has one with confirmed, which the server cannot check.
var sensitiveFormSections = []string{"consents", "declarations", "diversity"}

// needsInstruction reports that key is an answer of sensitiveFormSections.
func needsInstruction(key string) bool {
	section, _, nested := strings.Cut(key, ".")
	return nested && slices.Contains(sensitiveFormSections, section)
}

// deletableDocuments are the Markdown files delete_document takes, by the names of
// applicationFiles. It also takes a built PDF, as out/<name>.
var deletableDocuments = agentDocuments

// attachableDocuments are the Documents attach_file and remove_attached_file take.
var attachableDocuments = []string{store.AttachedResume, store.AttachedCoverLetter}

// maxAttachedByClient is the largest file a client attaches: base64 of a larger one nears
// the 16 MiB a message may be.
const maxAttachedByClient = 10 << 20
