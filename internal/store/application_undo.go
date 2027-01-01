package store

import (
	"bytes"
	"cmp"
	"os"
	"path/filepath"
	"strings"
)

// The Undo of a desktop Edit. An Edit writes meta.yml and, when the Owner changed the ad,
// jd.md; its Undo puts back every byte of them as they were, and only while they hold what
// the Edit left. Nothing else of the Application is read or written: not sent/, not out/,
// and not .previous/, whose one kept copy stays the one an MCP client made.

// FileBytes is one file exactly as it was read, or no file.
type FileBytes struct {
	data []byte
	has  bool
}

func (f FileBytes) same(g FileBytes) bool { return f.has == g.has && bytes.Equal(f.data, g.data) }

// EditFiles is what an Edit can change: meta.yml, and jd.md when HasJD.
type EditFiles struct {
	Meta  FileBytes
	JD    FileBytes
	HasJD bool
}

// Size is how many bytes the files hold.
func (e EditFiles) Size() int { return len(e.Meta.data) + len(e.JD.data) }

// Same reports that e and f hold the same files, byte for byte.
func (e EditFiles) Same(f EditFiles) bool {
	return e.HasJD == f.HasJD && e.Meta.same(f.Meta) && (!e.HasJD || e.JD.same(f.JD))
}

// WithJD is e as an Edit left it that wrote data to jd.md.
func (e EditFiles) WithJD(data []byte) EditFiles {
	e.JD, e.HasJD = FileBytes{data: data, has: true}, true
	return e
}

// WithoutJD is e for an Edit that did not write jd.md.
func (e EditFiles) WithoutJD() EditFiles { return EditFiles{Meta: e.Meta} }

// EditChangedError refuses the Undo of an Edit because File holds something other than what
// the Edit left. Nothing was written.
type EditChangedError struct{ File string }

func (e *EditChangedError) Error() string {
	return e.File + " changed since the edit, so it was left as it is"
}

// ReadEditFiles reads meta.yml of the Application in folder and, when jd, its jd.md, byte
// for byte and never through a link. A missing jd.md is no file. Read with the Workspace
// lock held, they are what a write is about to change or has just left.
func (s *Store) ReadEditFiles(folder string, jd bool) (EditFiles, error) {
	if err := s.application(folder); err != nil {
		return EditFiles{}, err
	}
	meta, err := s.editMetadata(folder)
	if err != nil {
		return EditFiles{}, err
	}
	out := EditFiles{Meta: FileBytes{data: meta, has: true}, HasJD: jd}
	if !jd {
		return out, nil
	}
	ad, err := readIfPresent(filepath.Join(folder, jdFile))
	if err != nil {
		return EditFiles{}, err
	}
	out.JD = FileBytes{data: ad, has: ad != nil}
	return out, nil
}

// PutEditBack undoes an Edit of the Application in folder: meta.yml, and jd.md when the
// Edit wrote it, go back to before, byte for byte, while they still hold after. A file that
// holds anything else is an *EditChangedError and nothing is written. It writes no other file.
//
// jd.md and the jd_completeness that describes it cannot be written as one, so meta.yml
// first says nothing of the ad while jd.md goes back. An undo stopped part way is finished by
// the next call, which knows each step it left.
func (s *Store) PutEditBack(folder string, before, after EditFiles) error {
	return s.exclusively(func(s *Store) error {
		if err := s.application(folder); err != nil {
			return err
		}
		now, err := s.ReadEditFiles(folder, after.HasJD)
		if err != nil {
			return err
		}
		if !after.HasJD {
			if now.Meta.same(before.Meta) {
				return nil // already undone
			}
			if !now.Meta.same(after.Meta) {
				return &EditChangedError{File: metaFile}
			}
			return s.putBack(folder, metaFile, before.Meta, after.Meta)
		}
		blank := FileBytes{data: withoutKey(after.Meta.data, keyJDCompleteness), has: true}
		jdBack := now.JD.same(before.JD)
		var left error // of jd.md: once it is back the record follows, whether that is confirmed or not
		if path := filepath.Join(folder, jdFile); jdBack && before.JD.has {
			// An earlier try may have left it unconfirmed.
			left = s.alreadySaved(path, keptInHistory)
		} else if jdBack && after.JD.has {
			left = s.confirmDeleted(path, keptInHistory)
		}
		switch {
		case jdBack && now.Meta.same(before.Meta):
			return left // already undone
		case !now.Meta.same(after.Meta) && !now.Meta.same(blank):
			return &EditChangedError{File: metaFile}
		case !jdBack && !now.JD.same(after.JD):
			return &EditChangedError{File: jdFile}
		}
		if !jdBack {
			if err := s.putBack(folder, metaFile, blank, now.Meta); err != nil {
				return err
			}
			left = s.putBack(folder, jdFile, before.JD, after.JD)
			if left != nil && !Made(left) {
				return left
			}
			now.Meta = blank
		}
		err = s.putBack(folder, metaFile, before.Meta, now.Meta)
		if err != nil && keptBoth(left) {
			return withOther(&UnfinishedError{InUse: jdFile, Saved: true, Cause: err, Next: "The other fields are not back yet. Undo again"}, left)
		}
		return cmp.Or(err, left)
	})
}

// putBack replaces name in folder with to, or removes it when to is no file, while it holds
// was. A writer that takes no lock, such as an Editor, is looked for again just before.
func (s *Store) putBack(folder, name string, to, was FileBytes) error {
	if to.same(was) {
		return nil
	}
	if name == metaFile {
		if s.ArchivedApplication(folder) {
			return os.ErrPermission
		}
		_, err := s.editRecord(folder, "", func(r *applicationColumnsRow, _ Application) error {
			if strings.Join(r.lines(), "\n")+"\n" != string(was.data) {
				return &EditChangedError{File: name}
			}
			next, _, err := rowFromText(folder, to.data)
			if err != nil {
				return err
			}
			return r.replaceWith(next)
		})
		return err
	}
	d, err := s.document(folder, name)
	if err != nil {
		return err
	}
	if !(FileBytes{data: d.before, has: d.before != nil}).same(was) {
		return &EditChangedError{File: name}
	}
	if err := d.confirmKept(d.before); err != nil {
		return err
	}
	path := d.file
	unchanged := func(string) error {
		data, err := readIfPresent(path)
		if err != nil {
			return err
		}
		if !(FileBytes{data: data, has: data != nil}).same(was) {
			return &EditChangedError{File: name}
		}
		return nil
	}
	if !to.has {
		if err := unchanged(""); err != nil {
			return err
		}
		if err := s.takeAway(path, keptInHistory, holding(was.data), func() error { return unchanged("") }); err != nil {
			return err
		}
		return s.confirmDeleted(path, keptInHistory)
	}
	old, err := readEarlier(path)
	if err != nil {
		return err
	}
	mode := privateFileMode
	if old != nil {
		mode = old.mode
	}
	return s.exchange(path, to.data, mode, old, keptInHistory, unchanged)
}

// withoutKey is meta.yml without the top-level scalar key; every other byte stays.
func withoutKey(meta []byte, key string) []byte {
	lines := strings.SplitAfter(string(meta), "\n")
	var b strings.Builder
	for _, l := range lines {
		if !strings.HasPrefix(l, key+":") {
			b.WriteString(l)
		}
	}
	return []byte(b.String())
}

func (s *Store) editMetadata(folder string) ([]byte, error) {
	if !s.Imported() {
		return readRegular(filepath.Join(folder, metaFile))
	}
	r, err := s.applicationRow(folder)
	if err != nil {
		return nil, err
	}
	return r.metadata(), nil
}
