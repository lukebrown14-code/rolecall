package tracker

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// NoTrack is how the Track filter names Applications with no Track.
const NoTrack = "No track"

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

// Matches reports that an Application's company or title holds the search, in any case. One that
// cannot be read is matched by its folder only ("SWE/malformed"): its parsed fields are partial and
// would match searches never meant for it. root is the Workspace.
func Matches(root, search string, a store.Application) bool {
	text := a.Title + " " + a.CompanyLabel()
	if a.Malformed != nil {
		text = FolderLabel(root, a)
	}
	return strings.Contains(strings.ToLower(text), strings.ToLower(search))
}

// FolderLabel is an Application's folder as the Owner knows it, below jobs/.
func FolderLabel(root string, a store.Application) string {
	rel := strings.ReplaceAll(a.Folder, root+string(filepath.Separator), "")
	return strings.TrimPrefix(filepath.ToSlash(rel), "jobs/")
}
