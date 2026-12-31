package store

import (
	"bytes"
	"os"
)

// DeleteDocument removes one Markdown file or built PDF of an Application. Its Document
// history keeps it, so RestoreDocument(folder, name, version, 0) brings it back. version is
// the current one DocumentHistory listed; any other is ErrReplacedChanged. It is refused
// when that version cannot be read back. A missing file satisfies os.ErrNotExist. An
// attached file is removed with RemoveAttached.
func (s *Store) DeleteDocument(folder, name string, version int64) error {
	if attachmentDocument(name) != "" {
		return ErrNoSlot
	}
	return s.exclusively(func(s *Store) error {
		if err := s.applicationRecord(folder); err != nil {
			return err
		}
		d, err := s.document(folder, name)
		if err != nil {
			return err
		}
		if d.before == nil {
			return &os.PathError{Op: opRead, Path: d.file, Err: os.ErrNotExist}
		}
		if d.latest != version {
			return ErrReplacedChanged
		}
		if _, err := d.read(version); err != nil {
			return err
		}
		if err := d.confirmKept(d.before); err != nil {
			return err
		}
		// An Editor takes no lock, so look again just before the file goes.
		now, err := readIfPresent(d.file)
		if err != nil {
			return err
		}
		if !bytes.Equal(now, d.before) {
			return ErrReplacedChanged
		}
		if err := s.fs().Remove(d.file); err != nil {
			return err
		}
		// Best effort: the file is gone; this only makes that durable.
		_ = s.confirm(d.file)
		return nil
	})
}

// AttachmentHistoryName is the name DocumentHistory, ReadDocumentVersion and
// RestoreDocument take for the file attached to a Document, AttachedResume or
// AttachedCoverLetter.
func AttachmentHistoryName(document string) string { return attachmentHistoryName(document) }
