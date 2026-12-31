package store

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The files the Owner attaches: attached/<document>/<file> in an Application folder and
// cv/attached/<file> for the general CV (SCHEMA.md). Each such folder is a Slot and holds
// at most one file. What is in a file is never looked at, judged or put in an error.

// attachedDir is the folder attached files are kept in.
const attachedDir = "attached"

// The Documents a file can be attached as, by the name of their folder in attached/.
const (
	AttachedResume      = "resume"
	AttachedCoverLetter = "cover-letter"
)

// attachedDocuments are the folders attached/ has, in the order sent/ freezes them.
var attachedDocuments = []string{AttachedResume, AttachedCoverLetter}

// MaxAttachedSize is the largest file that can be attached, in bytes: 20 MB.
const MaxAttachedSize = 20 << 20

// AttachedTypes are the file name endings that can be attached, in any case.
var AttachedTypes = []string{pdfExt, ".doc", docxExt, ".odt", ".rtf", textExt, ".md", ".markdown"}

// Why a file was not attached or removed. Nothing was changed.
var (
	// ErrAttachedName reports a file name the Workspace does not keep; the error wrapping
	// it says why. No name is changed to make it fit.
	ErrAttachedName = errors.New("the file cannot be attached under its name")
	// ErrAttachedType reports a file that is none of AttachedTypes.
	ErrAttachedType = errors.New("only PDF, Word, OpenDocument, RTF, text and Markdown files can be attached")
	// ErrAttachedEmpty reports a file with nothing in it.
	ErrAttachedEmpty = errors.New("the file is empty")
	// ErrAttachedTooLarge reports a file over MaxAttachedSize.
	ErrAttachedTooLarge = errors.New("the file is larger than 20 MB")
	// ErrAttachedChanged reports a Slot that no longer holds what the caller read there.
	ErrAttachedChanged = errors.New("the attached file changed since it was read")
	// ErrNoSlot reports a Document that takes no file.
	ErrNoSlot = errors.New("not a Document a file can be attached to")
	// errLinkedFolder reports a link, or a file, where a folder of the Workspace belongs.
	errLinkedFolder = errors.New("is not a folder, or is a link to one")
)

// UnfinishedError reports a change that was made, all of it or a part, while a step failed: the
// file replaced could not be cleared, or put back when the disk did not confirm the new one, or the
// disk did not confirm that a file was deleted. An Undo is such a change too. It is the one way the
// store says "done, but": Made tells whether the change is to be made again.
type UnfinishedError struct {
	InUse string // the name of the file in use, or "" when that cannot be read
	// Kept is where a copy of the file replaced or deleted is, or "" when there was none.
	Kept string
	// Other is where the file is that another program saved at the same moment, from the Workspace,
	// or "" when there was none.
	Other string
	// Both is true when the file replaced may still be there under its own name.
	Both bool
	// Deleted is the file that was deleted without the disk confirming it, or "".
	Deleted string
	// Detail, when set, says what happened in place of the rest.
	Detail string
	// step is the step after the save that failed, as a sentence, or "". laterSave is true when another
	// program had changed the file again before the disk refused to confirm it, so that it stayed.
	step      string
	laterSave bool
	// Next is what is left to do, as a sentence, or "" when all of the change was made.
	Next string
	// Saved is true when the file was put in place, though Next says that more is to be done.
	Saved bool
	Cause error // not unwrapped: its kind would say that nothing was changed
}

// Made reports that err is from a change that was made all the same, so it is not to be made
// again. The text of err is then a warning.
func Made(err error) bool {
	left, ok := errors.AsType[*UnfinishedError](err)
	return ok && left.Next == ""
}

// Saved reports that a change with the outcome err put its file in place, whatever is left to do.
func Saved(err error) bool {
	left, ok := errors.AsType[*UnfinishedError](err)
	return err == nil || ok && (left.Next == "" || left.Saved)
}

func (e *UnfinishedError) Error() string {
	if e.Next != "" {
		return "not finished: " + e.what() + ". " + e.Next
	}
	if keptBoth(e) {
		return e.what()
	}
	return "done, but not finished: " + e.what()
}

func (e *UnfinishedError) what() string {
	inUse := "Rolecall cannot read which one is in use"
	if e.InUse != "" {
		inUse = "In use now: " + e.InUse
	}
	copied := ""
	if e.Kept != "" {
		copied = ". A copy of the older one is in " + e.Kept
	}
	name, other, also := cmp.Or(e.InUse, "the file"), "", ""
	if e.Other != "" {
		where := " at the same moment, and that version is in " + e.Other
		other, also = "another program had saved "+name+where, ". Another program had saved it"+where
	}
	switch {
	case e.Detail != "":
		return e.Detail + also
	case other != "" && e.Next != "":
		return other
	case other != "":
		return "Rolecall saved " + name + also + e.failed(copied)
	case e.Deleted != "":
		text := "the disk did not confirm the deletion of " + e.Deleted + ", so a power cut may undo it"
		if e.InUse != "" {
			text += ". " + inUse
		}
		if e.Kept != "" {
			text += ". A copy of " + e.Deleted + " is in " + e.Kept
		}
		return text
	case e.Both:
		return "the file was saved, but the one it replaces could not be checked or removed, so both may be there. " + inUse + copied
	case e.Kept != "":
		return "the new file is in place, but a later step failed. " + inUse + ". The one it replaces is in " + e.Kept
	}
	return "the file was saved, but a later step failed. " + inUse
}

// failed says which step failed after a save that another program's was in conflict with, if any did.
func (e *UnfinishedError) failed(copied string) string {
	switch {
	case e.Cause == ErrReplacedChanged:
		return ""
	case errors.Is(e.Cause, ErrNotDurable):
		return ". The disk did not confirm the save" + copied
	case e.Both:
		return ". The one it replaces could not be checked or removed, so both may be there" + copied
	}
	return ". " + cmp.Or(e.step, "A later step failed") + copied
}

// partlyDeleted is a deletion that stopped at the file left, with those of gone deleted.
func partlyDeleted(gone []string, left, kept, next string, cause error) error {
	names := strings.Join(gone, " and ")
	if moved, ok := errors.AsType[*UnfinishedError](cause); ok {
		moved.Detail, moved.Kept = fmt.Sprintf("%s. Deleted already: %s. A copy is in %s", moved.what(), names, kept), kept
		return moved
	}
	return &UnfinishedError{InUse: left, Deleted: names, Kept: kept, Next: next, Cause: cause, Detail: fmt.Sprintf(
		"%s could not be deleted, so it is still there. Deleted already: %s. A copy is in %s", left, names, kept)}
}

// Slot is one place that holds an attached file: a Document of an Application, or the
// general CV. The zero Slot is none of them.
type Slot struct{ folder, document string }

// ApplicationSlot is the Slot of a Document, AttachedResume or AttachedCoverLetter, of the
// Application in folder. Any other Document is ErrNoSlot.
func ApplicationSlot(folder, document string) (Slot, error) {
	if folder == "" || !slices.Contains(attachedDocuments, document) {
		return Slot{}, ErrNoSlot
	}
	return Slot{folder, document}, nil
}

// CVSlot is the Slot of the Owner's general CV.
func CVSlot() Slot { return Slot{document: cvDir} }

// Folder is the Application's folder, or "" for the general CV.
func (s Slot) Folder() string { return s.folder }

// Document is AttachedResume or AttachedCoverLetter, or "" for the general CV.
func (s Slot) Document() string {
	if s.folder == "" {
		return ""
	}
	return s.document
}

// Attached is the file a Slot holds. A nil *Attached is an empty Slot.
type Attached struct {
	Name string // as the Owner named it
	Size int64
	At   time.Time // when it was attached
	info os.FileInfo
	// sum is the digest of what was read back, and so copied, before a change. nil when it was not.
	sum []byte
}

// Version says which file this is, for a later Attach or RemoveAttached to check that the
// Slot still holds it. It is "" for an empty Slot.
func (a *Attached) Version() string {
	if a == nil {
		return ""
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d", a.Name, a.Size, a.At.UnixNano()))
	return hex.EncodeToString(sum[:])
}

// Upload is a file that can be attached: one under a name the Workspace keeps, of a type
// in AttachedTypes, neither empty nor too large. ReadUpload makes one.
type Upload struct {
	restoredFrom int64
	source       []byte
	name         string
	data         []byte
	at           time.Time // when it was attached before, or zero for a new one
}

// Size is how many bytes the file has.
func (u Upload) Size() int { return len(u.data) }

// ReadUpload reads a file to attach. It writes nothing, so an upload that breaks off, or is
// refused, leaves no trace. It reads no more than MaxAttachedSize and one byte, whatever
// length the sender stated. The name is kept exactly as given or refused.
func ReadUpload(name string, r io.Reader) (Upload, error) {
	if err := checkAttachedName(name); err != nil {
		return Upload{}, err
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxAttachedSize+1))
	if err != nil {
		return Upload{}, err
	}
	if err := checkAttachedSize(int64(len(data))); err != nil {
		return Upload{}, err
	}
	return Upload{name: name, data: data}, nil
}

func checkAttachedSize(size int64) error {
	switch {
	case size == 0:
		return ErrAttachedEmpty
	case size > MaxAttachedSize:
		return ErrAttachedTooLarge
	}
	return nil
}

// maxNameBytes is the longest file name common file systems take.
const maxNameBytes = 255

// deviceName is a name Windows keeps for a device, whatever follows its first dot.
var deviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³]) *(\.|$)`)

// checkAttachedName is the one rule for a file name, which comes from a browser and so from
// anywhere: it is kept exactly as it is, or refused. Kept is a name of up to 255 bytes that
// every common file system takes and that shows all it holds: letters, digits, marks,
// symbols and spaces of any script.
func checkAttachedName(name string) error {
	refuse := func(why string) error { return fmt.Errorf("%w: %s", ErrAttachedName, why) }
	switch {
	case name == "":
		return refuse("it has none")
	case !utf8.ValidString(name):
		return refuse("it is not readable text")
	case len(name) > maxNameBytes:
		return refuse("it is too long")
	case strings.ContainsAny(name, `/\:*?"<>|`):
		return refuse(`it holds one of / \ : * ? " < > |`)
	case strings.HasPrefix(name, "."):
		return refuse("it starts with a dot")
	case strings.TrimSpace(name) != name:
		return refuse("it starts or ends with a space")
	case strings.ContainsFunc(name, unseenRune):
		return refuse("it holds a character that cannot be seen")
	case deviceName.MatchString(name):
		return refuse("some systems keep that name for a device")
	case !slices.Contains(AttachedTypes, strings.ToLower(filepath.Ext(name))):
		return ErrAttachedType
	}
	return nil
}

// unseenRune is a control or format character, such as one that turns text around to
// disguise an ending. The joiners that shape emoji and some scripts are kept.
func unseenRune(r rune) bool {
	const zeroWidthNonJoiner, zeroWidthJoiner = 0x200c, 0x200d
	return !unicode.IsGraphic(r) && r != zeroWidthNonJoiner && r != zeroWidthJoiner
}

// Attached looks up the file a Slot holds, or nil when it holds none. Only what Attach could
// have put there counts: not a link, a hidden file or one of another type.
func (s *Store) Attached(slot Slot) (*Attached, error) {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	held, _, err := s.held(slot)
	return newest(held), err
}

// OpenAttached opens the file a Slot holds, for reading or download; the caller closes it.
// An empty Slot satisfies os.IsNotExist. What the file holds is the Owner's and unchecked.
func (s *Store) OpenAttached(slot Slot) (io.ReadSeekCloser, *Attached, error) {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	return openNewest(func() ([]*Attached, string, error) { return s.held(slot) })
}

// openNewest opens the file that counts of those look finds. One replaced since it was looked
// up is looked up again, as listAttached does, a bounded number of times.
func openNewest(look func() ([]*Attached, string, error)) (io.ReadSeekCloser, *Attached, error) {
	const attempts = 50
	for range attempts {
		held, dir, err := look()
		if err != nil {
			return nil, nil, err
		}
		a := newest(held)
		if a == nil {
			return nil, nil, os.ErrNotExist
		}
		f, err := openAttached(dir, a)
		if err == nil {
			return f, a, nil
		}
		if !errors.Is(err, ErrAttachedChanged) {
			return nil, nil, err
		}
	}
	return nil, nil, ErrAttachedChanged
}

// openAttached opens the very file a was looked up as, so never through a link put in its
// place since.
func openAttached(dir string, a *Attached) (*os.File, error) {
	var f *os.File
	err := whileInUse(func() (err error) {
		f, err = os.Open(filepath.Join(dir, a.Name))
		return err
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrAttachedChanged
	}
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !os.SameFile(info, a.info) {
		err = ErrAttachedChanged
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// Attach copies u into a Slot, replacing the file there. was is the Version of what the
// caller last read in the Slot, "" for none; a Slot that holds anything else now is
// ErrAttachedChanged and is left alone. before is the file replaced, for Attach to put back
// as it was, or nil.
//
// The file replaced is first copied to the Application's history, or for the general CV to
// .previous/, and the disk has confirmed that copy. The new file then appears whole, and only
// once the disk has confirmed it does the old one go, so the Slot is never empty in between.
// When it does not, the old one is in use again and the error is ErrNotDurable. Two calls at once
// run one after the other. Should two files be left all the same, the newest is the one that
// counts, and the next change to the Slot clears the other.
// The error is then an UnfinishedError, and now is the file that counts, or the new one when
// that cannot be read.
func (s *Store) Attach(slot Slot, u Upload, was string) (before *Upload, now *Attached, err error) {
	err = s.exclusively(func(s *Store) error {
		before, now, err = s.attach(slot, u, was, nil)
		return err
	})
	return before, now, err
}

// attach is Attach. copied are the files of the Slot that the caller has kept as deleted items, or nil
// for attach to make the copies.
func (s *Store) attach(slot Slot, u Upload, was string, copied []*Attached) (before *Upload, now *Attached, err error) {
	if u.name == "" {
		return nil, nil, ErrAttachedEmpty
	}
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	held, _, err := s.settled(slot)
	if err != nil {
		return nil, nil, err
	}
	if newest(held).Version() != was {
		return nil, nil, ErrAttachedChanged
	}
	dir, err := s.slotDir(slot, s.fs())
	if err != nil {
		return nil, nil, err
	}
	if before, err = readBack(dir, newest(held)); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, u.name)
	old, err := displaced(path, held)
	if err != nil {
		return nil, nil, err
	}
	history, version, kept, err := s.stageAttachment(slot, dir, held, before, &u, copied)
	if err != nil {
		return nil, nil, err
	}
	var written os.FileInfo
	err = s.exchange(path, u.data, privateFileMode, old, kept, func(temp string) error {
		// Where the disk has no locks another process may have written meanwhile.
		again, _, err := s.held(slot)
		if err != nil {
			return err
		}
		if newest(again).Version() != was {
			return ErrAttachedChanged
		}
		written, err = stamp(temp, u, newest(held))
		return err
	})
	if left, ok := errors.AsType[*UnfinishedError](err); ok && left.laterSave {
		// What is there is not what was to be attached, so there is nothing to undo.
		left.Next = lookAgain
	}
	if err != nil && !Made(err) {
		return nil, nil, err
	}
	var saved error // of another program's save, which is kept
	if keptBoth(err) {
		saved, err = err, nil
	}
	stopped := err // why the change is not finished
	if len(held) == 0 {
		kept = "" // nothing was replaced
	}
	deleted, both := "", stopped != nil && old == nil && len(held) > 0
	if stopped == nil {
		if gone, err := s.clear(dir, held, written); err != nil {
			there, lookErr := stillThere(dir, held[0])
			there = there || errors.Is(err, ErrAttachedChanged) || unfinished(err) // another program's, just now
			back := error(nil)
			if there {
				back = s.putFileBack(path, u.data, old)
			}
			if there && (back == nil || Made(back)) {
				// The old file will not go, or is another program's now: the new one was taken away
				// again, and what it had replaced is back, rather than keep two.
				if len(gone) > 0 {
					err = partlyDeleted(gone, held[0].Name, kept, "The new file was not attached. Attach it again", err)
				}
				return nil, nil, notMadeAfterAll(err, saved, back)
			}
			// A file that is not identified is left, and so is another one the Slot had.
			for _, a := range held[1:] {
				also, err := stillThere(dir, a)
				there, lookErr = there || also, cmp.Or(lookErr, err)
			}
			if there || lookErr != nil {
				stopped, both = err, true
			}
		} else if len(held) > 0 {
			// Or the old file may be back after a power cut.
			if stopped = s.confirm(path); stopped != nil && old == nil {
				deleted = held[0].Name
			}
		}
	}
	step := ""
	notFinished := func(inUse string, cause error) *UnfinishedError {
		return withOther(&UnfinishedError{InUse: inUse, Kept: kept, Both: both, Deleted: deleted, step: step, Cause: cause}, saved)
	}
	// The folder is listed because the disk may spell the name otherwise: one that ignores
	// case can keep the capitals of the file replaced.
	files, err := attachedFiles(dir)
	if err != nil {
		// The new file is there, but a pending version stays so: the next look at the history
		// settles it by what the Slot then holds.
		info, lookErr := os.Lstat(path)
		if lookErr != nil && !both {
			return nil, nil, notMadeAfterAll(err, saved)
		}
		step = "Its folder could not be read"
		left := notFinished("", errors.Join(stopped, err))
		if both {
			// The older file may still be the one that counts.
			left.Next = "Check that its folder can be read. Make the same change again if the other file is still in use"
		}
		if lookErr != nil {
			return before, nil, left
		}
		return before, &Attached{Name: u.name, Size: info.Size(), At: info.ModTime(), info: info}, left
	}
	i := slices.IndexFunc(files, func(a *Attached) bool { return os.SameFile(a.info, written) })
	if i < 0 {
		return nil, nil, notMadeAfterAll(ErrAttachedChanged, saved) // another process replaced it just now
	}
	if stopped != nil && i > 0 {
		err := notFinished(newest(files).Name, stopped)
		err.Next = "Make the same change again once that file can be removed"
		return before, newest(files), err
	}
	if history != nil {
		// A version left pending is settled by the next look at the history.
		stopped, step = errors.Join(stopped, history.finish(version, true)), historyBehind
	}
	if stopped != nil {
		return before, files[i], notFinished(files[i].Name, stopped)
	}
	return before, files[i], saved
}

// lookAgain is what is left to do when another program's save came in the way of an attachment.
const lookAgain = "The new file was not attached. Look at the attached file, then attach yours again if it is still wanted"

// notMadeAfterAll is why a file is not attached, with what the warnings, which may be nil, say of
// another program's files that were kept on the way.
func notMadeAfterAll(why error, warnings ...error) error {
	left := &UnfinishedError{Cause: why, Next: lookAgain}
	for _, warning := range warnings {
		if was, ok := errors.AsType[*UnfinishedError](warning); ok && was.Other != "" {
			left.InUse, left.Deleted = was.InUse, was.Deleted
			left = withOther(left, warning)
		}
	}
	if left.Other == "" {
		return why
	}
	return withOther(left, why)
}

// displaced is the file of held that a new one at path takes the place of, or nil. Anything else
// there, whatever kind it is, has no copy, so it is not Rolecall's to replace.
func displaced(path string, held []*Attached) (*earlierFile, error) {
	info, err := identify(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	i := sameEntry(path, info, len(held), func(i int) (string, os.FileInfo) { return held[i].Name, held[i].info })
	if i < 0 {
		return nil, takenName(path, info)
	}
	return readEarlier(filepath.Join(filepath.Dir(path), held[i].Name))
}

// takenName refuses the name of path, which the entry info has, and suggests a free one.
func takenName(path string, info os.FileInfo) error {
	kind := "a file"
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		kind = "a link"
	case info.IsDir():
		kind = "a folder"
	}
	ext := filepath.Ext(path)
	free := path
	for n := 2; ; n++ {
		free = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(path, ext), n, ext)
		if there, err := lexists(free); err != nil || !there {
			break
		}
	}
	return fmt.Errorf("%w: %s that Rolecall did not attach is called %s already. Give yours another name, such as %s, or move that one away",
		ErrAttachedName, kind, filepath.Base(path), filepath.Base(free))
}

// RemoveAttached deletes the Workspace's copy of the file a Slot holds; was is as for
// Attach, and an empty Slot satisfies os.IsNotExist. before is the file, for Attach to put back.
func (s *Store) RemoveAttached(slot Slot, was string) (before *Upload, err error) {
	return writing(s, func(s *Store) (*Upload, error) { return s.removeAttached(slot, was) })
}

func (s *Store) removeAttached(slot Slot, was string) (before *Upload, err error) {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	held, dir, err := s.settled(slot)
	switch {
	case err != nil:
		return nil, err
	case newest(held).Version() != was:
		return nil, ErrAttachedChanged
	case len(held) == 0:
		return nil, os.ErrNotExist
	}
	if before, err = readBack(dir, held[0]); err != nil {
		return nil, err
	}
	_, _, where, err := s.stageAttachment(slot, dir, held, before, nil, nil)
	if err != nil {
		return nil, err
	}
	if gone, err := s.clear(dir, held, nil); err != nil {
		if len(gone) > 0 {
			err = partlyDeleted(gone, held[0].Name, where, removeAgain, err)
		}
		return nil, err
	}
	return before, s.confirmDeleted(filepath.Join(dir, held[0].Name), where)
}

// readBack reads an attached file as an Upload that Attach puts back as it was.
func readBack(dir string, a *Attached) (*Upload, error) {
	if a == nil {
		return nil, nil
	}
	f, err := openAttached(dir, a)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	u, err := ReadUpload(a.Name, f)
	if err != nil {
		return nil, err
	}
	u.at = a.At
	a.sum = sumDocument(u.data)
	return &u, nil
}

// stamp gives a file about to be published its time. One put back gets the time it had, and
// so its Version. A new one is always later than the one it replaces, even where the clock
// went back or ticks too slowly to tell them apart.
func stamp(temp string, u Upload, old *Attached) (os.FileInfo, error) {
	info, err := identify(temp) // before the rename takes the temporary name away
	if err != nil {
		return nil, err
	}
	at := u.at
	if at.IsZero() && old != nil && !info.ModTime().After(old.At) {
		at = old.At.Add(time.Millisecond)
	}
	if at.IsZero() {
		return info, nil
	}
	return info, os.Chtimes(temp, at, at)
}

// stillThere reports that dir holds the very file a was looked up as. Another of the same
// name is not it: the one that replaced it, or one another process wrote just now.
func stillThere(dir string, a *Attached) (bool, error) {
	info, err := identify(filepath.Join(dir, a.Name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(info, a.info), nil
}

// removeAgain is what is left to do when only an older file of a Slot was removed.
const removeAgain = "Remove the attached file again"

// clear deletes the files of held that are still there, the one that counts last. written, which may
// be nil, has just taken the name of one. A file that another program has saved since it was copied
// is left, and is ErrAttachedChanged. With an error, gone are those it had deleted.
func (s *Store) clear(dir string, held []*Attached, written os.FileInfo) (gone []string, err error) {
	for _, a := range slices.Backward(held) {
		path := filepath.Join(dir, a.Name)
		now, err := identify(path)
		if errors.Is(err, os.ErrNotExist) || err == nil && written != nil && os.SameFile(now, written) {
			continue
		}
		if err != nil {
			return gone, err
		}
		if !os.SameFile(now, a.info) {
			return gone, ErrAttachedChanged
		}
		copied := func(data []byte) bool { return a.sum != nil && bytes.Equal(sumDocument(data), a.sum) }
		err = s.takeAway(path, "", copied, func() error { return ErrAttachedChanged })
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return gone, err
		}
		gone = append(gone, a.Name)
	}
	return nil, nil
}

// held lists the attached files of a Slot, newest first, and where they are. More than one
// is what a crash left part way through a replacement, or another process where the disk has
// no locks.
func (s *Store) held(slot Slot) ([]*Attached, string, error) {
	dir, err := s.slotDir(slot, nil)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	held, err := attachedFiles(dir)
	return held, dir, err
}

// settled is held for a change to the Slot. Two files there are what a crash left. Where the
// disk has no locks, so that the Workspace lock keeps no other process out, they can also mean
// that one is about to delete the older, so it waits a moment for that. Both
// deleting at once, one could delete what the other has just put under the old name, and the
// other the rest. Changes that each start from one file always leave one.
func (s *Store) settled(slot Slot) (held []*Attached, dir string, err error) {
	const attempts, pause = 40, 5 * time.Millisecond
	for range attempts {
		if held, dir, err = s.held(slot); err != nil || len(held) < 2 {
			break
		}
		time.Sleep(pause)
	}
	return held, dir, err
}

// newest is the file that counts of those held, or nil.
func newest(held []*Attached) *Attached {
	if len(held) == 0 {
		return nil
	}
	return held[0]
}

// slotDir is the folder a Slot's file is in, made through files. Every level below the
// Workspace must be a real folder, so nothing is reached through a link. With nil files a
// missing one satisfies os.IsNotExist, and nothing is written.
func (s *Store) slotDir(slot Slot, files FileSystem) (string, error) {
	if slot == CVSlot() {
		return realDir(s.root, files, cvDir, attachedDir)
	}
	if slot.folder == "" {
		return "", ErrNoSlot
	}
	rel, err := filepath.Rel(s.root, slot.folder)
	if err != nil || !filepath.IsLocal(rel) {
		return "", &os.PathError{Op: opRead, Path: slot.folder, Err: errors.New("is not in the Workspace")}
	}
	if _, err := realDir(s.root, nil, strings.Split(rel, string(filepath.Separator))...); err != nil {
		return "", err
	}
	if err := s.applicationRecord(slot.folder); err != nil {
		return "", err
	}
	return realDir(slot.folder, files, attachedDir, slot.document)
}

// realDir goes down from dir through names, each of which must be a real folder, and
// returns where that ends. A missing one is made through files, or with nil files satisfies
// os.IsNotExist.
func realDir(dir string, files FileSystem, names ...string) (string, error) {
	for _, name := range names {
		dir = filepath.Join(dir, name)
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) && files != nil {
			if err := files.Mkdir(dir, privateDirMode); err != nil && !errors.Is(err, os.ErrExist) {
				return "", err
			}
			info, err = os.Lstat(dir)
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", &os.PathError{Op: opRead, Path: dir, Err: errLinkedFolder}
		}
	}
	return dir, nil
}

// attachedFiles lists the files in dir that Attach could have put there, newest first. One
// still being written has a hidden name, and a link is not a file here.
//
// Every reader of a Slot comes through here, and none takes the Workspace lock, so another
// process can replace a file between its name being listed and its being looked at.
func attachedFiles(dir string) ([]*Attached, error) {
	return listAttached(dir, func(dir string) ([]string, error) {
		return listBetweenTrades(dir, "", fileNames, slices.Clone[[]string])
	})
}

// listAttached is attachedFiles over the names that names lists. One that is gone when it is
// looked at was replaced, so what took its place was not listed: the folder is listed again
// until every name in it is there. A replacement takes a disk far longer than a listing, so
// a few times do, and the pause lets a run of them pass. Only a folder that names a file no one can
// find comes to the end, and that file is left out.
func listAttached(dir string, names func(string) ([]string, error)) ([]*Attached, error) {
	const attempts, atOnce, pause = 50, 5, time.Millisecond
	var held []*Attached
	empty := false
	for attempt := range attempts {
		if attempt >= atOnce {
			time.Sleep(pause)
		}
		listed, err := names(dir)
		if err != nil {
			return nil, err
		}
		held = nil
		whole := true
		for _, name := range listed {
			if checkAttachedName(name) != nil {
				continue
			}
			info, err := identify(filepath.Join(dir, name))
			if errors.Is(err, os.ErrNotExist) {
				whole = false
				continue
			}
			if err != nil {
				return nil, err
			}
			if info.Mode().IsRegular() && checkAttachedSize(info.Size()) == nil {
				held = append(held, &Attached{Name: name, Size: info.Size(), At: info.ModTime(), info: info})
			}
		}
		// A listing spanning a rename can miss both names. Confirm an empty
		// Slot with a fresh directory handle before reporting it to a reader.
		if whole && (len(held) > 0 || empty) {
			break
		}
		empty = whole && len(held) == 0
	}
	slices.SortStableFunc(held, func(a, b *Attached) int { return b.At.Compare(a.At) })
	return held, nil
}

// fileNames lists a folder, sorted. Where the disk does not say what each entry is,
// os.ReadDir looks, and drops without a word one that has just gone.
func fileNames(dir string) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	names, err := f.Readdirnames(-1)
	slices.Sort(names)
	return names, err
}

// attachedTo is the file attached to a Document of the Application in folder, or nil, and
// its folder: for a scan and the freeze. As with a linked resume.md, a link in the way
// counts as no file.
func attachedTo(folder, document string) (*Attached, string, error) {
	dir, err := realDir(folder, nil, attachedDir, document)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errLinkedFolder) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	held, err := attachedFiles(dir)
	return newest(held), dir, err
}

// readAttached fills in what is attached to a scanned Application.
func readAttached(a *Application, changed map[string]time.Time) (err error) {
	var dir string
	if a.AttachedResume, dir, err = attachedTo(a.Folder, AttachedResume); err != nil {
		return err
	}
	a.ResumeAttachedPDF, a.ResumeAttachmentOutOfDate = attachmentPDF(dir, a.AttachedResume, a.ResumeHasText, changed[resumeFile])
	if a.AttachedCoverLetter, dir, err = attachedTo(a.Folder, AttachedCoverLetter); err != nil {
		return err
	}
	a.CoverLetterAttachedPDF, a.CoverLetterAttachmentOutOfDate = attachmentPDF(dir, a.AttachedCoverLetter, a.CoverLetterHasText, changed[coverLetterFile])
	return nil
}
