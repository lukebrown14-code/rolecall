package mcp

import (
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

	"github.com/lukebrown14-code/rolecall/internal/store"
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
}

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
	keyTitle:           {want: wantText, required: true, read: readText},
	keyCompany:         {want: wantText, required: true, read: readText},
	keyTrack:           {want: "a Track", required: true, read: readText},
	keyURL:             {want: wantAddress, read: readAddress},
	keyAggregatorURL:   {want: wantAddress, read: readAddress},
	"closes":           {want: wantDate, read: readDate},
	"resume_only":      {want: wantFlag, required: true, read: readFlag},
	"posted":           {want: wantDate, read: readDate},
	"posted_label":     {want: wantText, read: readText},
	"applicants":       {want: "a whole number", read: readWhole(0)},
	"source":           {want: wantText, read: readText},
	"salary_expected":  {want: wantAmount, read: readAmount},
	"salary_basis":     choiceRule(store.SalaryBases),
	"salary_stated_as": {want: wantText, read: readText},
}

// captureRules are the keys capture_lead may start a Lead with: the Agent row's, apart
// from the Owner's own (resume_only, salary_*) and fit, plus what the ad itself says,
// which only a new folder takes.
var captureRules = func() map[string]keyRule {
	rules := map[string]keyRule{
		"recruiter":       {want: wantText, read: readText},
		"employment_type": choiceRule(store.EmploymentTypes),
		"term_months":     {want: "a whole number of 1 or more", read: readWhole(1)},
		"extension":       choiceRule(store.ExtensionValues),
		"sponsorship":     choiceRule(store.SponsorshipValues),
		"pay_min":         {want: wantAmount, read: readAmount},
		"pay_max":         {want: wantAmount, read: readAmount},
		"pay_unit":        choiceRule(store.PayUnits),
		"currency":        {want: "a three-letter code such as AUD", read: readCurrency},
		"closes_unclear":  {want: wantFlag, required: true, read: readFlag},
		keyJDCompleteness: choiceRule(store.JDCompleteness),
		"search_query":    {want: wantText, read: readText},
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

// agentDocuments are the kinds write_document takes (docs/mcp.md), by the names of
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
		out[key] = value
	}
	return out, nil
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

// allowedMarkdown refuses text that would wipe a file, or fill the disk. argument is the
// client's name for it.
func allowedMarkdown(argument, text string) *Error {
	switch {
	case strings.TrimSpace(text) == "":
		return &Error{Code: Invalid, Reason: argument + " must not be empty"}
	case len(text) > maxMarkdown:
		return &Error{Code: Invalid, Reason: argument + " must be at most 1 MiB"}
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

// writableApplication is resolveApplicationID for a tool that writes: the folder must also
// be one a Scan lists, so not in the archive, nor reached through a symlink, and its
// meta.yml a real file.
func writableApplication(root, id string) (string, *Error) {
	folder, e := resolveApplicationID(root, id)
	if e != nil {
		return "", e
	}
	track := filepath.Dir(folder)
	for _, dir := range []string{track, folder} {
		if e := ownPath(root, dir, fs.ModeDir); e != nil {
			return "", e
		}
	}
	// Compared as files, so a case-insensitive disk cannot reach the archive as _Archive.
	archive, err := os.Stat(filepath.Join(root, "jobs", archiveTrack))
	if err == nil {
		if info, err := os.Stat(track); err != nil || os.SameFile(info, archive) {
			return "", &Error{Code: Refused, Path: folder, Reason: "is in the read-only archive"}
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
