package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
)

// One history per slot, even if each upload has a different filename.
func attachmentHistoryName(doc string) string { return attachedDir + "/" + doc + pdfExt }

func attachmentDocument(name string) string {
	for _, doc := range attachedDocuments {
		if name == attachmentHistoryName(doc) {
			return doc
		}
	}
	return ""
}

func (d *managedDocument) setAttachmentSource(folder, doc string) error {
	data, err := readIfPresent(filepath.Join(folder, doc+".md"))
	d.source = sumDocument(data)
	return err
}

func (s *Store) importAttachments(tx *sql.Tx, folder string, id int64) error {
	if err := s.unlinked(folder); err != nil {
		return err
	}
	for _, doc := range attachedDocuments {
		a, dir, err := attachedTo(folder, doc)
		if err != nil {
			return err
		}
		if a == nil || !strings.EqualFold(filepath.Ext(a.Name), pdfExt) {
			continue
		}
		u, err := readBack(dir, a)
		if err != nil {
			return err
		}
		d := managedDocument{s: s, appID: id, name: attachmentHistoryName(doc), attachmentName: a.Name}
		if err = d.setAttachmentSource(folder, doc); err != nil {
			return err
		}
		if _, err = d.record(tx, u.data, "Unknown", "Imported", false); err != nil {
			return err
		}
	}
	return nil
}

// Save any previously unseen file before replacement. Pending uploads use
// the same interrupted-publication recovery as drafts and builds.
func (s *Store) stageAttachment(slot Slot, before, next *Upload) (*managedDocument, int64, error) {
	if !s.HasDocumentHistory() || slot == CVSlot() {
		return nil, 0, nil
	}
	pdf := func(u *Upload) bool { return u != nil && strings.EqualFold(filepath.Ext(u.name), pdfExt) }
	if !pdf(before) && !pdf(next) {
		return nil, 0, nil
	}
	d, err := s.document(slot.folder, attachmentHistoryName(slot.document))
	if err != nil || !pdf(next) {
		return nil, 0, err
	}
	d.attachmentName = next.name
	reason := "Attached PDF"
	if next.restoredFrom != 0 {
		reason = fmt.Sprintf("Restored version %d", next.restoredFrom)
		d.source = next.source
	} else if err = d.setAttachmentSource(slot.folder, slot.document); err != nil {
		return nil, 0, err
	}
	version, err := d.record(s.applications, next.data, "Owner", reason, true)
	return d, version, err
}
