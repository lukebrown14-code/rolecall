package sweep

// The Search area filter: whether a role's location is inside the Owner's Places. A port of
// plugin/scripts/searcharea.py over the same plugin/gazetteer.json.

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// gazetteerFile is the Plugin's map of countries to their states and cities.
const gazetteerFile = "gazetteer.json"

// area is an active Search area; a nil one keeps every role.
type area struct {
	places []*regexp.Regexp
	named  map[string]bool
	remote string
	rows   []gazetteerRow
	// codes are the Place names covering each ISO country code, for "San Jose, CR".
	codes map[string][]string
}

// gazetteerRow is one place name the gazetteer knows. names are the lower-case Places that
// cover a mention of it; a country or group outranks a state or city.
type gazetteerRow struct {
	term    *regexp.Regexp
	country bool
	names   []string
}

// newArea is the Search area of the Places and Remote rule, reading the gazetteer from the
// Plugin's folder. No Places is no filter, and needs no gazetteer.
func newArea(places []string, remote, plugin string) (*area, error) {
	if len(places) == 0 {
		return nil, nil
	}
	if plugin == "" {
		// The Plugin is not installed, so there is no gazetteer to apply the area with.
		return nil, &fs.PathError{Op: "open", Path: "plugin/" + gazetteerFile, Err: fs.ErrNotExist}
	}
	path := filepath.Join(plugin, gazetteerFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var gazetteer struct {
		Countries map[string]struct {
			Code    string   `json:"code"`
			Aliases []string `json:"aliases"`
			Places  []string `json:"places"`
		} `json:"countries"`
		Groups map[string][]string `json:"groups"`
	}
	if err := json.Unmarshal(data, &gazetteer); err != nil {
		return nil, &store.RulesError{Path: path, Reason: "is not a gazetteer"}
	}
	a := &area{named: map[string]bool{}, remote: remote, codes: map[string][]string{}}
	for _, p := range places {
		if name := strings.ToLower(strings.TrimSpace(p)); name != "" {
			a.places = append(a.places, wholeWord(name))
			a.named[name] = true
		}
	}
	groups := map[string][]string{}
	for group, members := range gazetteer.Groups {
		covers := []string{strings.ToLower(group)}
		for _, m := range members {
			groups[m] = append(groups[m], strings.ToLower(group))
			covers = append(covers, strings.ToLower(m))
		}
		a.rows = append(a.rows, gazetteerRow{wholeWord(group), true, covers})
	}
	for country, entry := range gazetteer.Countries {
		names := append([]string{strings.ToLower(country)}, groups[country]...)
		for _, term := range append([]string{country}, entry.Aliases...) {
			a.rows = append(a.rows, gazetteerRow{wholeWord(term), true, names})
		}
		for _, term := range entry.Places {
			a.rows = append(a.rows, gazetteerRow{wholeWord(term), false, append([]string{strings.ToLower(term)}, names...)})
		}
		if entry.Code != "" {
			a.codes[entry.Code] = names
		}
	}
	return a, nil
}

// wholeWord finds term, in lower case, with no letter or digit on either side.
func wholeWord(term string) *regexp.Regexp {
	return regexp.MustCompile(`(?:^|[^a-z0-9])` + regexp.QuoteMeta(strings.ToLower(term)) + `(?:[^a-z0-9]|$)`)
}

var (
	remoteWord = regexp.MustCompile(`(?:^|[^a-z])(?:remote|anywhere)(?:[^a-z]|$)`)
	letterRun  = regexp.MustCompile(`[a-z]+`)
	// trailingCode is the code in "City, CR", as written: lower case would match words.
	trailingCode = regexp.MustCompile(`,[\s\p{Z}]*([A-Z]{2})[\s\p{Z}]*(?:\)[\s\p{Z}]*)?$`)
)

// workWords say how a role is worked, not where.
var workWords = []string{"remote", "anywhere", "hybrid", "onsite"}

// judge keeps a role unless it names a known place outside the Search area. recognised is
// false when the role is kept only because nothing in its location is a known place.
func (a *area) judge(location string) (keep, recognised bool) {
	if a == nil {
		return true, true
	}
	place := strings.TrimSpace(strings.ToLower(location))
	if place == "" {
		return true, false
	}
	if remoteWord.MatchString(place) {
		switch a.remote {
		case store.RemoteAnywhere:
			return true, true
		case store.RemoteNo:
			return false, true
		}
	}
	for _, p := range a.places {
		if p.MatchString(place) {
			return true, true
		}
	}
	var mentions []gazetteerRow
	country := false
	for _, row := range a.rows {
		if row.term.MatchString(place) {
			mentions = append(mentions, row)
			country = country || row.country
		}
	}
	if code := trailingCode.FindStringSubmatch(strings.TrimSpace(location)); code != nil {
		if names, ok := a.codes[code[1]]; ok {
			mentions = append(mentions, gazetteerRow{country: true, names: names})
			country = true
		}
	}
	if country {
		// An explicit country decides.
		mentions = slices.DeleteFunc(mentions, func(r gazetteerRow) bool { return !r.country })
	}
	if len(mentions) == 0 {
		// "Remote" alone names no place to recognise.
		words := letterRun.FindAllString(strings.ReplaceAll(place, "on-site", "onsite"), -1)
		return true, !slices.ContainsFunc(words, func(w string) bool { return !slices.Contains(workWords, w) })
	}
	return slices.ContainsFunc(mentions, func(r gazetteerRow) bool {
		return slices.ContainsFunc(r.names, func(n string) bool { return a.named[n] })
	}), true
}
