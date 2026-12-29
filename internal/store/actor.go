package store

import "cmp"

// Who a Profile or Document version names as its author (profile_versions.actor). The Desktop app
// writes as the Owner; an AI client's writes name the Harness, so the Owner can tell the
// two apart in the Profile's history.
const (
	actorOwner   = "Owner"
	actorHarness = "Harness"
	// actorImport is the text a file held when the Workspace was imported: the Owner's.
	actorImport = "Import"
)

// AsHarness is s for an AI client's writes: every Profile version written through it names
// the Harness, not the Owner. It shares s's database, lock and activity log, as
// KeepingPrevious's copy does.
func (s *Store) AsHarness() *Store {
	c := *s
	c.actor = actorHarness
	return &c
}

// versionActor is who a version written through s names: the Harness for AsHarness, and
// for KeepingPrevious, which only the MCP server's writes use; otherwise the Owner.
func (s *Store) versionActor() string {
	if s.keepsPrevious {
		return actorHarness
	}
	return cmp.Or(s.actor, actorOwner)
}

// The reasons of the Profile versions that bring back earlier text: an undo, and a restore
// of a chosen version ("Restored version 12"). Neither trusts a link it brings back.
const (
	reasonUndo     = "Undo"
	reasonRestored = "Restored version "
)
