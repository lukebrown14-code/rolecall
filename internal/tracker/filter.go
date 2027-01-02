package tracker

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// NoTrack is how the Track filter names Applications with no Track.
const NoTrack = "No track"

// TrackFilter narrows a list to one Track. The zero value is All; OnTrack("") is the
// Applications with no Track.
type TrackFilter struct {
	name string
	on   bool
}

// OnTrack filters to one Track.
func OnTrack(name string) TrackFilter { return TrackFilter{name: name, on: true} }

// TrackLabel is a Track as the filter shows it: an empty one is "No track".
func TrackLabel(track string) string {
	if track == "" {
		return NoTrack
	}
	return track
}

// Tracks is the Track filter's options after All: the listed (workspace.json) Tracks in
// their order, then every other Track an Application is on (a legacy "Unknown", or one
// renamed or removed from workspace.json) in name order, so the options add up to All.
func Tracks(apps []store.Application, listed []string) []string {
	seen := make(map[string]bool, len(listed))
	for _, t := range listed {
		seen[t] = true
	}
	var other []string
	for _, a := range apps {
		if !seen[a.Track] {
			seen[a.Track] = true
			other = append(other, a.Track)
		}
	}
	slices.Sort(other)
	return append(slices.Clone(listed), other...)
}

// SearchText is what the text filter matches an Application against: Title and Company,
// or for a malformed one only its folder ("SWE/malformed"), whose parsed fields are
// partial and would match queries the Owner never meant for it. root is the Workspace.
func SearchText(root string, a store.Application) string {
	if a.Malformed != nil {
		rel := strings.ReplaceAll(a.Folder, root+string(filepath.Separator), "")
		return strings.TrimPrefix(filepath.ToSlash(rel), "jobs/")
	}
	return a.Title + " " + a.CompanyLabel()
}

// Matches reports whether a passes the Track and text filters.
func (q Query) Matches(a store.Application) bool {
	if q.Track.on && a.Track != q.Track.name {
		return false
	}
	needle := strings.ToLower(q.Search)
	return needle == "" || strings.Contains(strings.ToLower(SearchText(q.Env.Root, a)), needle) ||
		(q.People && peopleMatch(a, needle))
}

// peopleMatch reports that a contact's name or email holds needle, which is lower-case. A
// malformed Application is found by its folder only, as SearchText has it.
func peopleMatch(a store.Application, needle string) bool {
	return a.Malformed == nil && slices.ContainsFunc(a.Contacts, func(c store.Contact) bool {
		return strings.Contains(strings.ToLower(c.Name), needle) || strings.Contains(strings.ToLower(c.Email), needle)
	})
}

// matcher is Matches as a test of the i-th Application, with the needle lower-cased once
// and each Application's search text lower-cased once per Index.
func (x *Index) matcher(q Query) func(i int) bool {
	needle := strings.ToLower(q.Search)
	if needle != "" && (x.lower == nil || x.lowerRoot != q.Env.Root) {
		x.lower, x.lowerRoot = make([]string, len(x.apps)), q.Env.Root
		for i, a := range x.apps {
			x.lower[i] = strings.ToLower(SearchText(q.Env.Root, a))
		}
	}
	return func(i int) bool {
		if q.Track.on && x.apps[i].Track != q.Track.name {
			return false
		}
		return needle == "" || strings.Contains(x.lower[i], needle) || (q.People && peopleMatch(x.apps[i], needle))
	}
}
