package sweep

// The role catalogue (jobs/roles.json) and how a title matches a Track: a port of
// plugin/scripts/rolecatalogue.py.

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// trackKeywords are the title phrases per Track, used only when the Workspace has no
// catalogue, in the order the Tracks are listed when workspace.json names none.
var trackKeywords = []struct {
	track string
	terms []string
}{
	{"SWE", []string{
		"software engineer", "software developer", "full stack", "fullstack",
		"backend", "back end", "front end", "frontend", "developer",
		"platform engineer", "integration engineer",
	}},
	{"Platform", []string{
		"platform engineer", "platform developer", "infrastructure engineer",
		"devops", "site reliability", "sre",
	}},
	{"Analyst", []string{
		"business analyst", "systems analyst", "technical analyst",
		"solutions analyst", "digital analyst",
	}},
	{"SA", []string{"solution architect", "solutions architect", "technical architect"}},
	{"AI", []string{
		"applied ai", "ai engineer", "machine learning", "ml engineer",
		"gen ai", "genai", "ai developer",
	}},
}

// builtInTracks are the Tracks a Workspace that names none is swept for.
func builtInTracks() []string {
	out := make([]string, len(trackKeywords))
	for i, k := range trackKeywords {
		out[i] = k.track
	}
	return out
}

// catalogue is jobs/roles.json as the Sweep reads it.
type catalogue struct {
	roles []role
	// additional are the targets the catalogue adds to the default source plan.
	additional map[string][]string
	// manual are the Sources it lists, in the older free-text form, for hand search.
	manual []string
}

// role is one role family.
type role struct {
	id, title, track, priority string
	terms                      []string
}

var rolePriorities = []string{"primary", "secondary", "stretch"}

// parseCatalogue checks and reads jobs/roles.json. tracks are the Workspace's. An error
// names the role by its place, never by what it holds.
func parseCatalogue(data []byte, tracks []string) (*catalogue, error) {
	var top map[string]json.RawMessage
	if json.Unmarshal(data, &top) != nil {
		return nil, errors.New("expected an object with version 1")
	}
	var version float64
	if json.Unmarshal(top["version"], &version) != nil || version != 1 {
		return nil, errors.New("expected an object with version 1")
	}
	var roles []map[string]any
	if json.Unmarshal(top["roles"], &roles) != nil || len(roles) == 0 {
		return nil, errors.New("roles must be a non-empty list of objects")
	}
	out := &catalogue{additional: map[string][]string{}}
	ids := map[string]bool{}
	for i, raw := range roles {
		r, err := parseRole(raw, tracks)
		if err == nil && ids[r.id] {
			err = errors.New("duplicate role id")
		}
		if err != nil {
			return nil, fmt.Errorf("roles[%d]: %w", i, err)
		}
		ids[r.id] = true
		out.roles = append(out.roles, r)
	}
	if extra, ok := top["additional_sources"]; ok {
		var targets map[string][]string
		if json.Unmarshal(extra, &targets) != nil || targets == nil {
			return nil, errors.New("additional_sources: want an object mapping platform name to a target list")
		}
		for platform, list := range targets {
			if !isPlatform(platform) {
				return nil, errors.New("additional_sources: unknown platform; registered: " + strings.Join(PlatformNames(), ", "))
			}
			if list == nil || slices.ContainsFunc(list, blank) {
				return nil, fmt.Errorf("additional_sources: %s wants a list of targets", platform)
			}
		}
		out.additional = targets
	}
	var manual []any
	_ = json.Unmarshal(top["manual_search_sources"], &manual)
	for _, item := range manual {
		if text, ok := item.(string); ok && !blank(text) {
			out.manual = append(out.manual, strings.TrimSpace(text))
		}
	}
	return out, nil
}

func parseRole(raw map[string]any, tracks []string) (role, error) {
	texts := map[string]string{}
	for _, field := range []string{"id", "category", "track", "evidence", "gaps"} {
		value, _ := raw[field].(string)
		if blank(value) {
			return role{}, fmt.Errorf("needs a non-empty %s", field)
		}
		texts[field] = value
	}
	if !slices.Contains(tracks, texts["track"]) {
		return role{}, errors.New("track is not one of the Workspace's tracks")
	}
	priority, _ := raw["priority"].(string)
	if !slices.Contains(rolePriorities, priority) {
		return role{}, errors.New("priority must be primary, secondary or stretch")
	}
	lists := map[string][]string{}
	for _, field := range []string{"titles", "search_terms"} {
		items, _ := raw[field].([]any)
		for _, item := range items {
			text, _ := item.(string)
			if blank(text) {
				items = nil
				break
			}
			lists[field] = append(lists[field], text)
		}
		if len(items) == 0 {
			return role{}, fmt.Errorf("%s must be a non-empty list of strings", field)
		}
	}
	return role{id: texts["id"], title: lists["titles"][0], track: texts["track"],
		priority: priority, terms: lists["search_terms"]}, nil
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }

var titlePunctuation = regexp.MustCompile(`[^a-z0-9]+`)

func normaliseTitle(title string) string {
	return strings.TrimSpace(titlePunctuation.ReplaceAllString(strings.ToLower(title), " "))
}

// hasPhrase reports phrase as whole words of the padded title.
func hasPhrase(padded, phrase string) bool {
	return strings.Contains(padded, " "+normaliseTitle(phrase)+" ")
}

// Match is one catalogue role family a title matches, with its most specific phrase.
type Match struct {
	ID, Title, Track, Priority, Term string
}

// roleMatches are the families among tracks that title matches; c may be nil.
func (c *catalogue) roleMatches(title string, tracks []string) []Match {
	if c == nil {
		return nil
	}
	padded := " " + normaliseTitle(title) + " "
	var out []Match
	for _, r := range c.roles {
		if !slices.Contains(tracks, r.track) {
			continue
		}
		best := ""
		found := false
		for _, term := range r.terms {
			if hasPhrase(padded, term) && (!found || len(normaliseTitle(term)) > len(normaliseTitle(best))) {
				best, found = term, true
			}
		}
		if found {
			out = append(out, Match{ID: r.id, Title: r.title, Track: r.track, Priority: r.priority, Term: best})
		}
	}
	return out
}

// matchesTrack are the Tracks a title belongs to, in tracks' order: by the catalogue, or
// else by the built-in keywords.
func (c *catalogue) matchesTrack(title string, tracks []string) []string {
	var out []string
	if c != nil {
		matches := c.roleMatches(title, tracks)
		for _, track := range tracks {
			if slices.ContainsFunc(matches, func(m Match) bool { return m.Track == track }) {
				out = append(out, track)
			}
		}
		return out
	}
	padded := " " + normaliseTitle(title) + " "
	for _, track := range tracks {
		for _, k := range trackKeywords {
			if k.track == track && slices.ContainsFunc(k.terms, func(t string) bool { return hasPhrase(padded, t) }) {
				out = append(out, track)
			}
		}
	}
	return out
}
