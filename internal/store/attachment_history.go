package store

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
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

func (d *managedDocument) setAttachmentSource(folder, doc string, existingAt time.Time) error {
	data, err := readIfPresent(filepath.Join(folder, doc+".md"))
	if err == nil && len(bytes.TrimSpace(data)) != 0 && !existingAt.IsZero() {
		info, err := os.Lstat(filepath.Join(folder, doc+".md"))
		if err != nil {
			return err
		}
		if info.ModTime().After(existingAt) {
			// The original draft is unknown. An empty blob cannot match a draft
			// digest or the NULL used for a PDF attached without a draft.
			d.source = []byte{}
			return nil
		}
	}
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
		if err = d.setAttachmentSource(folder, doc, a.At); err != nil {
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
	if err != nil {
		return nil, 0, err
	}
	if pdf(before) {
		before.restoredFrom = d.latest
		if err = s.applications.QueryRow("SELECT source FROM document_versions WHERE id=?", d.latest).Scan(&before.source); err != nil {
			return nil, 0, err
		}
	}
	if !pdf(next) {
		return nil, 0, nil
	}
	d.attachmentName = next.name
	reason := "Attached PDF"
	if next.restoredFrom != 0 {
		reason = fmt.Sprintf("Restored version %d", next.restoredFrom)
		d.source = next.source
	} else if err = d.setAttachmentSource(slot.folder, slot.document, time.Time{}); err != nil {
		return nil, 0, err
	}
	version, err := d.record(s.applications, next.data, "Owner", reason, true)
	return d, version, err
}

// An attachment can be the only source. A nil source records an absent draft.
func (s *Store) checkAttachments(a *Application) error {
	for _, slot := range []struct {
		doc   string
		valid bool
		stale *bool
	}{
		{AttachedResume, a.ResumeAttachedPDF, &a.ResumeAttachmentOutOfDate},
		{AttachedCoverLetter, a.CoverLetterAttachedPDF, &a.CoverLetterAttachmentOutOfDate},
	} {
		if !slot.valid {
			continue
		}
		stale, err := s.staleSource(a.Folder, attachmentHistoryName(slot.doc), slot.doc+".md")
		if err != nil {
			return err
		}
		*slot.stale = *slot.stale || stale
	}
	return nil
}
