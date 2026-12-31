package upgrade

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// metaSuffixes are the facts a meta.yml text gives an Application: its scalar keys, next_step,
// and the contacts and statuses lists.
var metaSuffixes = append(slices.DeleteFunc(strings.Fields(metaKeys), func(key string) bool {
	return key == "schema" || key == "resume_only" || key == "contact"
}), "cover_letter_requirement", "next_step", "contacts", "statuses")

// metadataDifferences compares the meta.yml text that ReadBuildFile and ReadEditFiles rebuild
// for each Application with what original held. Both rebuild it from the database rows, so a
// value the rebuild leaves out is one an Owner's Build and Edit then lose. The text is read by
// the same reader as a Workspace from before the database, so the comparison is of what a
// meta.yml says and not of the code's arrangement.
func metadataDifferences(original Original, root string) []string {
	s, err := store.Open(root)
	if err != nil {
		return []string{"metadata: V1 cannot open the Workspace: " + err.Error()}
	}
	defer func() { _ = s.Close() }()
	apps, err := s.Scan()
	if err != nil {
		return []string{"metadata: " + err.Error()}
	}
	var found []string
	for _, a := range apps {
		rel, err := filepathRel(s.Root(), a.Folder)
		if err != nil {
			return append(found, "metadata: "+err.Error())
		}
		built, err := s.ReadBuildFile(filepath.Join(a.Folder, "meta.yml"))
		if err != nil {
			found = append(found, fmt.Sprintf("metadata: %s/meta.yml: ReadBuildFile: %v", rel, err))
			continue
		}
		edit, err := s.ReadEditFiles(a.Folder, false)
		if err != nil {
			found = append(found, fmt.Sprintf("metadata: %s/meta.yml: ReadEditFiles: %v", rel, err))
			continue
		}
		// ReadEditFiles holds its bytes privately, so its length is compared, and its bytes
		// are compared by the undo round trip.
		if edit.Size() != len(built) {
			found = append(found, fmt.Sprintf("metadata: %s/meta.yml: ReadEditFiles gives %d bytes, ReadBuildFile %d", rel, edit.Size(), len(built)))
		}
		r := &reader{root: root, facts: facts{}, written: map[string][]string{}, draftNewer: map[string]bool{}}
		if err := r.meta(rel, built); err != nil {
			found = append(found, fmt.Sprintf("metadata: %s/meta.yml does not read back: %v", rel, err))
			continue
		}
		found = append(found, metaFactDifferences(original.facts, r.facts, rel)...)
	}
	return found
}

// metaFactDifferences compares the facts a rebuilt meta.yml gives with those of original for
// the Application at rel.
func metaFactDifferences(was, got facts, rel string) []string {
	var found []string
	prefix := "application/" + rel + "/"
	names := map[string]bool{}
	for name := range was {
		names[name] = true
	}
	for name := range got {
		names[name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if !strings.HasPrefix(name, prefix) || !slices.Contains(metaSuffixes, strings.TrimPrefix(name, prefix)) {
			continue
		}
		if a, b := was[name], got[name]; a != b {
			found = append(found, fmt.Sprintf("metadata: %s/meta.yml gives %s as %s, was %s",
				rel, strings.TrimPrefix(name, prefix), shortened(b, a), shortened(a, b)))
		}
	}
	return found
}
