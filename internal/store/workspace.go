package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// ErrWorkspaceChanged reports that workspace.json changed after it was read, so the write
// was refused rather than overwriting the other writer's change. It is the workspace.json
// twin of ErrConflict, which guards a meta.yml write.
var ErrWorkspaceChanged = errors.New("workspace.json changed since it was read")

// Revision identifies the exact workspace.json bytes a reader saw: the hex SHA-256 of the
// file, or "" when the file was absent. It is small enough to carry in a form, and a write
// given a Revision is refused when the file no longer holds it.
type Revision string

func revisionOf(b []byte) Revision {
	if b == nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return Revision(hex.EncodeToString(sum[:]))
}

// Expect returns a Store that refuses a workspace.json write when the file has changed
// since rev was read (ErrWorkspaceChanged). Everything else is shared with s, so a caller
// writes through the same Set* methods it always uses: every writer of workspace.json gets
// the check by asking for a Store this way.
func (s *Store) Expect(rev Revision) *Store {
	c := *s
	c.expect = &rev
	return &c
}

// WorkspaceRevision reads workspace.json's current revision, for a write made later that
// must not overwrite a change in between.
func (s *Store) WorkspaceRevision() (Revision, error) {
	w, err := readWorkspace(s.root)
	if err != nil {
		return "", err
	}
	return revisionOf(w.Raw), nil
}

// workspaceChanged reports whether the workspace a write read still holds the revision the
// caller expected. A Store with no Expect accepts any workspace.
func (s *Store) workspaceChanged(w workspace) bool {
	return s.expect != nil && revisionOf(w.Raw) != *s.expect
}
