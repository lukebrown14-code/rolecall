package store

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Keep the original .pdf key for compatibility. Each version records its actual filename.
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
	if !strings.EqualFold(filepath.Ext(d.attachmentName), pdfExt) {
		d.source = nil
		return nil
	}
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
		if a == nil {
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

// stageAttachment makes a confirmed copy of every file held in the Slot, before next replaces them
// or, when it is nil, they are removed. An Application's go to its history. The general CV has
// none, so its go to .previous/, unless they are copied already; where says which it was. Pending
// uploads use the same interrupted-publication recovery as drafts and builds.
func (s *Store) stageAttachment(slot Slot, dir string, held []*Attached, before, next *Upload, copied []*Attached) (_ *managedDocument, version int64, where string, err error) {
	if slot == CVSlot() {
		if copied != nil {
			for _, a := range held {
				i := slices.IndexFunc(copied, func(c *Attached) bool { return c.Version() == a.Version() })
				if i < 0 || a.sum != nil && !bytes.Equal(a.sum, copied[i].sum) {
					return nil, 0, "", ErrAttachedChanged
				}
				a.sum = copied[i].sum
			}
			return nil, 0, keptDeleted, nil
		}
		for _, a := range held {
			u, err := readBack(dir, a)
			if err != nil {
				return nil, 0, "", err
			}
			if err := s.keepBeside(&earlierFile{path: filepath.Join(dir, a.Name), data: u.data, at: a.At}); err != nil {
				return nil, 0, "", err
			}
		}
		return nil, 0, keptBeside, nil
	}
	d, err := s.document(slot.folder, attachmentHistoryName(slot.document))
	if err != nil {
		return nil, 0, "", err
	}
	if before != nil {
		before.restoredFrom = d.latest
		if err = s.db.QueryRow("SELECT source FROM document_versions WHERE id=?", d.latest).Scan(&before.source); err != nil {
			return nil, 0, "", err
		}
	}
	// More than one is what a crash or another program left. Only the newest was recorded.
	for _, a := range held[min(1, len(held)):] {
		u, err := readBack(dir, a)
		if err != nil {
			return nil, 0, "", err
		}
		older := *d
		older.attachmentName = a.Name
		if err = older.setAttachmentSource(slot.folder, slot.document, a.At); err != nil {
			return nil, 0, "", err
		}
		if err = older.keep(u.data, "Older attached file"); err != nil {
			return nil, 0, "", err
		}
	}
	if next == nil {
		return nil, 0, keptInHistory, d.confirmKept(d.before)
	}
	d.attachmentName = next.name
	reason := "Attached"
	if next.restoredFrom != 0 {
		reason = fmt.Sprintf("Restored version %d", next.restoredFrom)
		d.source = next.source
	} else if err = d.setAttachmentSource(slot.folder, slot.document, time.Time{}); err != nil {
		return nil, 0, "", err
	}
	if version, err = d.record(s.db, next.data, s.versionActor(), reason, true); err != nil {
		return nil, 0, "", err
	}
	return d, version, keptInHistory, d.confirmKept(d.before)
}

// An attachment can be the only source. A nil source records an absent draft.
func (s *Store) checkAttachments(a *Application, sources documentSources, digests map[string][]byte) error {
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
		stale, err := s.staleSource(sources, a.Folder, attachmentHistoryName(slot.doc), slot.doc+".md", digests)
		if err != nil {
			return err
		}
		*slot.stale = *slot.stale || stale
	}
	return nil
}
