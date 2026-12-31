package store

// What the Sweep reads from a Workspace and the one report it writes. The Sweep itself is
// internal/sweep; reading workspace.json and jobs/, and writing under them, stays here.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// sweepReportFile is the Sweep's report, under jobs/ (SCHEMA.md).
const sweepReportFile = "sweep-candidates.md"

// opWrite is the operation an os.PathError from a refused write names.
const opWrite = "write"

// SweepSettings is what workspace.json tells the Sweep.
type SweepSettings struct {
	// Path is workspace.json, for an error about something in it.
	Path   string
	Tracks []string
	// Places and Remote are the Search area as written; no Places means no filter.
	Places []string
	Remote string
	// PreferredPlace is the one of Places whose roles are listed first, or "".
	PreferredPlace string
	Rules          SearchRules
	// Blockers matches the Workspace's blockers against an ad's text.
	Blockers BlockerMatcher
	// SourcesSet reports a `sources` key, which wholly replaces the default source plan.
	// Sources are its entries, the older object form read as one api Source a platform.
	SourcesSet bool
	Sources    []RegistrySource
	// Warnings are what the Sweep ignored and the Owner should hear of.
	Warnings []string
}

// RegistrySource is one entry of the Source registry with the keys only the Sweep reads.
type RegistrySource struct {
	Source
	// SearchURL is a search page template holding {location}.
	SearchURL string
	// LastSwept is the date (YYYY-MM-DD) of the Owner's baseline manual search.
	LastSwept string
}

// SweepSettings reads workspace.json as the Sweep does, refusing what it cannot use: a
// *ParseError for a file that is not JSON, a *RulesError for a value of the wrong shape.
// A missing file or key is the default.
func (s *Store) SweepSettings(compile BlockerCompiler) (SweepSettings, error) {
	var out SweepSettings
	w, err := s.readWorkspace()
	if err != nil {
		return out, err
	}
	rules, blockers, err := w.checkSettings(compile)
	if err != nil {
		return out, err
	}
	tracks, err := w.tracks()
	var badNames *TrackListError
	if errors.As(err, &badNames) {
		return out, err
	}
	if err != nil {
		return out, &RulesError{Path: w.Path, Reason: "tracks is not a list of names"}
	}
	out = SweepSettings{Path: w.Path, Tracks: tracks, Rules: rules, Blockers: blockers}
	var area struct {
		Places    []any `json:"places"`
		Remote    any   `json:"remote"`
		Preferred any   `json:"preferred_place"`
	}
	// A search_area of the wrong shape names no Place, so it filters nothing.
	_ = json.Unmarshal(w.Values[settingSearchArea], &area)
	for _, p := range area.Places {
		if text, ok := p.(string); ok && strings.TrimSpace(text) != "" {
			out.Places = append(out.Places, text)
		}
	}
	out.Remote, _ = area.Remote.(string)
	preferred, _ := area.Preferred.(string)
	out.PreferredPlace = placeAmong(preferred, out.Places)
	raw := w.Values[settingSources]
	if !set(raw) {
		return out, nil
	}
	out.SourcesSet = true
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		out.Sources, out.Warnings, err = readRegistry(list)
	} else {
		out.Sources, err = readPlatformTargets(raw)
	}
	if err != nil {
		return SweepSettings{}, &RulesError{Path: w.Path, Reason: err.Error()}
	}
	return out, nil
}

// registryFields is every field SCHEMA.md gives a registry entry.
var registryFields = []string{
	keySourceName, keySourceType, keySourceKind, keySourcePlatform, keySourceTargets, keySourceURL, keySourceAccess, "enabled", "age_format",
	"applicants_format", "notes", "search_url", "last_swept", "rules", "role_ids",
}

// namedSources is the most Source names a warning spells out for one field.
const namedSources = 3

// readRegistry checks the list form of `sources`. Its errors name
// an entry by its place, never by what it holds.
func readRegistry(list []json.RawMessage) ([]RegistrySource, []string, error) {
	out := make([]RegistrySource, 0, len(list))
	names := map[string]bool{}
	var unknown []string
	holders := map[string][]string{}
	for i, item := range list {
		where := fmt.Sprintf("sources[%d]", i)
		keys, values, err := orderedObject(item)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: each Source wants a name", where)
		}
		name, _ := jsonText(values["name"])
		if strings.TrimSpace(name) == "" {
			return nil, nil, fmt.Errorf("%s: each Source wants a name", where)
		}
		for _, key := range keys {
			if !slices.Contains(registryFields, key) {
				if holders[key] == nil {
					unknown = append(unknown, key)
				}
				holders[key] = append(holders[key], name)
			}
		}
		entry, err := registryEntry(where, strings.TrimSpace(name), values)
		if err != nil {
			return nil, nil, err
		}
		if names[strings.ToLower(entry.Name)] {
			return nil, nil, fmt.Errorf("%s: listed twice", where)
		}
		names[strings.ToLower(entry.Name)] = true
		out = append(out, entry)
	}
	return out, unknownWarning(unknown, holders), nil
}

// registryEntry is one checked entry. A null is an unset field.
func registryEntry(where, name string, values map[string]json.RawMessage) (RegistrySource, error) {
	var out RegistrySource
	out.Name = name
	refuse := func(reason string) (RegistrySource, error) {
		return RegistrySource{}, fmt.Errorf("%s: %s", where, reason)
	}
	out.Type, _ = jsonText(values["type"])
	if !slices.Contains(SourceTypes, out.Type) {
		return refuse("type must be one of " + strings.Join(SourceTypes, ", "))
	}
	out.Access = AccessUnknown
	if set(values["access"]) {
		if out.Access, _ = jsonText(values["access"]); !slices.Contains(SourceAccess, out.Access) {
			return refuse("access must be one of " + strings.Join(SourceAccess, ", "))
		}
	}
	enabled := true
	if set(values["enabled"]) && json.Unmarshal(values["enabled"], &enabled) != nil {
		return refuse("enabled must be true or false")
	}
	out.Enabled = &enabled
	if set(values["last_swept"]) {
		value, ok := jsonText(values["last_swept"])
		if _, err := time.Parse(time.DateOnly, value); !ok || err != nil {
			return refuse("last_swept must be a YYYY-MM-DD date")
		}
		out.LastSwept = value
	}
	if set(values["search_url"]) {
		value, ok := jsonText(values["search_url"])
		if !ok || !validSearchTemplate(value) {
			return refuse("search_url must be an HTTP(S) URL with {location} in its path or query")
		}
		out.SearchURL = value
	}
	out.Kind, _ = jsonText(values[keySourceKind])
	out.URL, _ = jsonText(values[keySourceURL])
	out.AgeFormat, _ = jsonText(values["age_format"])
	out.ApplicantsFormat, _ = jsonText(values["applicants_format"])
	out.Notes, _ = jsonText(values["notes"])
	if out.Type != SourceAPI {
		return out, nil
	}
	out.Platform, _ = jsonText(values["platform"])
	if !slices.Contains(SourcePlatforms, out.Platform) {
		return refuse("api Sources need a platform: " + strings.Join(SourcePlatforms, ", "))
	}
	var ok bool
	if out.Targets, ok = targetList(values["targets"]); !ok {
		return refuse("wants a list of targets")
	}
	return out, nil
}

// readPlatformTargets reads the older object form of `sources`, platform to targets, as
// one enabled api Source a platform, in the file's order.
func readPlatformTargets(raw json.RawMessage) ([]RegistrySource, error) {
	keys, values, err := orderedObject(raw)
	if err != nil {
		return nil, errors.New("sources: want a list of Sources, or an object mapping a platform to its targets")
	}
	out := make([]RegistrySource, 0, len(keys))
	for _, platform := range keys {
		if !slices.Contains(SourcePlatforms, platform) {
			return nil, errors.New("sources: unknown platform; registered: " + strings.Join(SourcePlatforms, ", "))
		}
		targets, ok := targetList(values[platform])
		if !ok {
			return nil, fmt.Errorf("sources: %s wants a list of targets", platform)
		}
		out = append(out, RegistrySource{Source: Source{
			Name: platform, Type: SourceAPI, Platform: platform, Targets: targets, Access: AccessUnknown,
		}})
	}
	return out, nil
}

// targetList is a list of non-blank texts.
func targetList(raw json.RawMessage) ([]string, bool) {
	var out []string
	if !set(raw) || json.Unmarshal(raw, &out) != nil {
		return nil, false
	}
	return out, !slices.ContainsFunc(out, func(t string) bool { return strings.TrimSpace(t) == "" })
}

// jsonText is a JSON value that is a string.
func jsonText(raw json.RawMessage) (string, bool) {
	var out string
	if !set(raw) || json.Unmarshal(raw, &out) != nil {
		return "", false
	}
	return out, true
}

// validSearchTemplate is an HTTP(S) URL with {location} in its path or query, and nothing
// else left to fill in.
func validSearchTemplate(template string) bool {
	const placeholder = "{location}"
	expanded := strings.ReplaceAll(template, placeholder, "location")
	if !strings.Contains(template, placeholder) ||
		strings.ContainsFunc(expanded, func(r rune) bool { return unicode.IsSpace(r) || r == '{' || r == '}' }) {
		return false
	}
	u, err := url.Parse(template)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false
	}
	return strings.Contains(u.Path, placeholder) || strings.Contains(u.RawQuery, placeholder)
}

// unknownWarning names every field nothing reads (a typo, usually) and who holds it.
func unknownWarning(keys []string, holders map[string][]string) []string {
	if len(keys) == 0 {
		return nil
	}
	found := make([]string, len(keys))
	for i, key := range keys {
		names, more := holders[key], ""
		if len(names) > namedSources {
			names, more = names[:namedSources], fmt.Sprintf(" and %d more", len(names)-namedSources)
		}
		found[i] = fmt.Sprintf("%s (%s%s)", key, strings.Join(names, ", "), more)
	}
	return []string{fmt.Sprintf("workspace.json sources: unknown field(s) ignored: %s; known: %s",
		strings.Join(found, "; "), strings.Join(registryFields, ", "))}
}

// Judge is the Search rules a posting not yet saved breaks today: its Source, the day it
// was posted and its title. A title an exclude_titles pattern rules out is refused, as a
// posting at or past its age limit is.
func (r SearchRules) Judge(source, posted, title string, now time.Time) RuleVerdict {
	return RuleVerdict{Findings: r.findings(Application{Source: source, Posted: posted, Title: title}, "", nil, Today(now))}
}

// ApplicantCap is the max_applicants of the Source source names, matched ignoring case.
func (r SearchRules) ApplicantCap(source string) (int, bool) {
	limit, ok := r.MaxApplicants[sourceKey(source)]
	return limit, ok
}

// RoleCatalogue reads jobs/roles.json without following Workspace links.
func (s *Store) RoleCatalogue() (data []byte, path string, err error) {
	return s.roleCatalogue(false)
}

// ActiveRoleCatalogue returns the roles available for discovery.
func (s *Store) ActiveRoleCatalogue() ([]byte, string, error) {
	return s.roleCatalogue(true)
}

func (s *Store) roleCatalogue(activeOnly bool) (data []byte, path string, err error) {
	path = filepath.Join(s.root, "jobs", rolesFile)
	if s.Imported() {
		tx, e := s.db.Begin()
		if e != nil {
			return nil, path, e
		}
		defer func() { _ = tx.Rollback() }()
		data, err = readStoredCatalogue(tx, activeOnly)
		return data, path, err
	}
	if err := s.unlinked(path); err != nil {
		return nil, path, err
	}
	data, err = readRegular(path)
	return data, path, err
}

// ManualSweeps is each recorded manual-search run under jobs/manual-sweeps/. One that
// cannot be read is left out, so a damaged log never stops a Sweep.
func (s *Store) ManualSweeps() [][]byte {
	dir := filepath.Join(s.root, "jobs", ManualSweepsDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out [][]byte
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		if data, err := readRegular(filepath.Join(dir, name)); err == nil {
			out = append(out, data)
		}
	}
	return out
}

// ErrLinked marks a path that is a symlink where only the Workspace's own file or folder
// is written, wherever the link leads.
var ErrLinked = errors.New("is a symlink, and Rolecall writes only to the Workspace's own files")

// CheckSweepReport refuses a report that has nowhere of its own to go: jobs/ or
// jobs/sweep-candidates.md is a symlink (ErrLinked) or not a folder and a file. A Sweep
// asks before it fetches anything; WriteSweepReport looks again.
func (s *Store) CheckSweepReport() error {
	dir := filepath.Join(s.root, "jobs")
	for _, own := range []struct {
		path string
		kind fs.FileMode
	}{{dir, fs.ModeDir}, {filepath.Join(dir, sweepReportFile), 0}} {
		info, err := os.Lstat(own.path)
		switch {
		case errors.Is(err, fs.ErrNotExist): // the write makes it
		case err != nil:
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			return &os.PathError{Op: opWrite, Path: own.path, Err: ErrLinked}
		case info.Mode().Type() != own.kind:
			return &os.PathError{Op: opWrite, Path: own.path, Err: errors.New("is not the kind of file a Sweep writes")}
		}
	}
	return nil
}

// ReadSweepReport reads up to limit bytes from the latest report without following
// Workspace links. next is a byte offset for the next chunk, or zero at end of file.
func (s *Store) ReadSweepReport(offset int64, limit int) ([]byte, int64, error) {
	if err := s.CheckSweepReport(); err != nil {
		return nil, 0, err
	}
	file, err := os.Open(filepath.Join(s.root, "jobs", sweepReportFile))
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = file.Close() }()
	buf := make([]byte, limit+1)
	n, err := file.ReadAt(buf, offset)
	if errors.Is(err, io.EOF) {
		return buf[:n], 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	// Reserve the last byte for lookahead and keep any split UTF-8 rune together.
	end := limit
	for end > limit-utf8.UTFMax+1 && end > 0 && !utf8.RuneStart(buf[end]) {
		end--
	}
	return buf[:end], offset + int64(end), nil
}

// WriteSweepReport replaces jobs/sweep-candidates.md, private to the Owner, and returns its
// path. It refuses what CheckSweepReport does, so nothing is written through a link.
func (s *Store) WriteSweepReport(report []byte) (string, error) {
	return writing(s, func(s *Store) (string, error) {
		if err := s.CheckSweepReport(); err != nil {
			return "", err
		}
		dir := filepath.Join(s.root, "jobs")
		if err := s.fs().MkdirAll(dir, privateDirMode); err != nil {
			return "", err
		}
		path := filepath.Join(dir, sweepReportFile)
		// Looked at again just before the rename, as the file took time to write.
		err := atomicWriteIf(s.files, path, report, privateFileMode, func(string) error { return s.CheckSweepReport() })
		if err != nil {
			return "", err
		}
		return path, nil
	})
}
