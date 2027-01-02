package store

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// A whole backup is what Save backup, an update and the first open of a Workspace by this
// Rolecall (ADR-0025) save. It holds the Workspace folder as it was found: Rolecall's files and the Owner's own, right
// or wrong. What it cannot hold it names, in backupListName, with the reason.

// wholeSeal is backupSeal's text in a whole backup that a release from before the list would
// not restore in full, so that such a release refuses it. One that such a release does
// restore in full has the seal that it checks.
const wholeSeal = `Rolecall backup v2
This backup holds more than Rolecall 0.11 and earlier can restore. Restore it with Rolecall 1.0
or later. To use it without that: copy this folder, delete this file from the copy, and open
the copy.
`

// copyTries is how often a whole backup starts again because files changed meanwhile. A file
// that never stops changing is then kept as it was last read, and named.
const copyTries = 3

const (
	keptChanging = "it kept changing, so the backup holds one reading of it"
	appearedLate = "it appeared while the backup was being saved"
	movedAway    = "it was moved or removed while the backup was being saved"
	changedKind  = "it changed between a file, a folder and a link while the backup was being saved"
	noFile       = "it is not a file, folder or link"
	notRolecalls = "it is not one of Rolecall's files"
)

// stagedPrefix starts the name of a file that replace.go writes and then renames.
const stagedPrefix = ".meta-"

// workspacePart reports a path in one of the parts Rolecall reads or writes. Every other
// file is the Owner's own.
func workspacePart(rel string) bool {
	part, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	return slices.Contains(workspaceNames(), part) || part != archivedJournalName && slices.Contains(sealedNames, part)
}

// managed reports a path that may be Rolecall's, and so has to be in the first backup in full:
// one in a part of the Workspace, or whose name is like one Rolecall gives. Case is ignored,
// as some disks do.
func managed(rel string) bool {
	part, _, _ := strings.Cut(strings.ToLower(filepath.ToSlash(rel)), "/")
	return workspacePart(part) || slices.ContainsFunc([]string{"rolecall", ".rolecall", previousDir, stagedPrefix},
		func(start string) bool { return strings.HasPrefix(part, start) })
}

// knownWorkspace reports a folder that holds a Profile or an Application as Rolecall
// writes them.
func knownWorkspace(root string) bool {
	if info, err := os.Lstat(filepath.Join(root, profileDir, masterProfileName)); err == nil && info.Mode().IsRegular() {
		return true
	}
	found, err := filepath.Glob(filepath.Join(globLiteral(root), jobsSegment, "*", "*", metaFile))
	return err == nil && len(found) > 0
}

func globLiteral(path string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(path)
}

// unreadable is a failure to read what is being copied, as opposed to writing the copy.
type unreadable struct{ err error }

func (u unreadable) Error() string { return u.err.Error() }
func (u unreadable) Unwrap() error { return u.err }

// unwritable is a failure to write the copy.
type unwritable struct{ err error }

func (u unwritable) Error() string { return u.err.Error() }
func (u unwritable) Unwrap() error { return u.err }

// Why the disk that a backup is on cannot store something, whatever is tried.
const (
	noSuchName = "the disk the backup is on cannot store its name"
	sameName   = "the disk the backup is on cannot tell its name from another there, such as one that differs only in capitals"
	tooLarge   = "it is larger than the disk the backup is on can store"
	noFolder   = "the disk the backup is on cannot store the folder it is in"
)

const (
	opOpen  = "open"
	opMkdir = "mkdir"
)

// cannotStore is which of these err, from storing target in stage, says, or "".
func cannotStore(stage, target string, err error) string {
	at, ok := errors.AsType[*os.PathError](err)
	switch {
	case !ok:
	case at.Op == opWrite && errors.Is(err, syscall.EFBIG):
		return tooLarge
	case at.Op != opOpen && at.Op != opMkdir:
	case errors.Is(err, os.ErrExist):
		return sameName // the backup's folder was empty
	case errors.Is(err, syscall.ENAMETOOLONG):
		// The name, and not the path.
		if _, err := os.Lstat(filepath.Join(stage, filepath.Base(target))); errors.Is(err, syscall.ENAMETOOLONG) {
			return noSuchName
		}
	case badName(err):
		return noSuchName
	}
	return ""
}

// badName reports that a disk said err of a name that it cannot store.
func badName(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.EILSEQ) || errors.Is(err, syscall.ENAMETOOLONG) ||
		runtime.GOOS == windowsOS && errors.Is(err, errInvalidName)
}

// errInvalidName is what Windows says of a name that a disk cannot store.
const errInvalidName = syscall.Errno(123)

// storing, when a test sets it, is what the disk of a copy says of each file and folder about to be
// made there.
var storing func(op, target string) error

func atStoring(op, target string) error {
	if storing != nil {
		return storing(op, target)
	}
	return nil
}

func makeCopyFolder(target string) error {
	err := atStoring(opMkdir, target)
	if err == nil {
		err = os.Mkdir(target, privateDirMode)
	}
	if err != nil {
		return unwritable{err}
	}
	return nil
}

type sourceReader struct{ io.Reader }

func (r sourceReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		err = unreadable{err}
	}
	return n, err
}

// reason is err without the path, which the caller names.
func reason(err error) string {
	var at *os.PathError
	if errors.As(err, &at) {
		err = at.Err
	}
	return "it could not be read: " + err.Error()
}

// copyHashed is the SHA-256 of the file at path, copied to target unless that is "". The copy
// is private, and keeps the modification time and whether the Owner can run it. An error is
// unreadable or unwritable.
func copyHashed(path, target string, batch *durableBatch) (string, error) {
	in, err := os.OpenFile(path, os.O_RDONLY|openOwn, 0)
	if err != nil {
		return "", unreadable{err}
	}
	defer func() { _ = in.Close() }()
	info, err := in.Stat()
	if err != nil {
		return "", unreadable{err}
	}
	if !info.Mode().IsRegular() {
		return "", unreadable{errors.New("not a regular file")}
	}
	h := sha256.New()
	if target == "" {
		_, err = io.Copy(h, sourceReader{in})
		return hex.EncodeToString(h.Sum(nil)), err
	}
	if err := atStoring(opOpen, target); err != nil {
		return "", unwritable{err}
	}
	const ownerRuns = 0o100
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode|info.Mode()&ownerRuns)
	if err != nil {
		return "", unwritable{err}
	}
	if err = atStoring(opWrite, target); err == nil {
		_, err = io.Copy(io.MultiWriter(out, h), sourceReader{in})
	}
	if unread := (unreadable{}); errors.As(err, &unread) {
		_, _ = out.Close(), os.Remove(target)
		return "", err
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return "", unwritable{errors.Join(err, os.Remove(target))}
	}
	batch.file(target)
	batch.dir(filepath.Dir(target))
	if err := os.Chtimes(target, info.ModTime(), info.ModTime()); err != nil {
		return "", unwritable{err}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// wholeCopy copies one Workspace folder to one stage.
type wholeCopy struct {
	root string
	// skips reports a file at the folder's root that is copied another way or holds nothing.
	skips func(name string, entry fs.DirEntry) bool
	// partsOnly leaves out all but the Workspace's parts.
	partsOnly bool
	// only, unless nil, reports an entry of the folder's root to list. No other is.
	only func(name string) bool
	// aliases are names in the backup for what at the folder's root has the name of a file
	// of the backup's own.
	aliases map[string]string
	// seen is every name and kind that a look at the folder had.
	seen map[seenEntry]bool
}

// seenEntry is a name, with slashes, and what was there: heldFile, heldFolder, heldLink, or
// notHeld for anything else. written is set for a lock file with something in it.
type seenEntry struct {
	name, kind string
	written    bool
}

func kindOf(mode fs.FileMode) string {
	switch {
	case mode.IsDir():
		return heldFolder
	case mode.IsRegular():
		return heldFile
	case mode&fs.ModeSymlink != 0:
		return heldLink
	}
	return notHeld
}

func (w *wholeCopy) note(name string, entry fs.DirEntry) {
	if w.seen == nil {
		w.seen = map[seenEntry]bool{}
	}
	s := seenEntry{name: name, kind: kindOf(entry.Type())}
	if name == lockFile || name == updateUseFile {
		info, err := entry.Info()
		s.written = err != nil || info.Size() > 0
	}
	w.seen[s] = true
}

// look notes what is in the folder without reading a file. A backup takes it before anything is
// copied, so that account can name what is gone by the time it is.
func (w *wholeCopy) look() error {
	return filepath.WalkDir(w.root, func(path string, entry fs.DirEntry, walkErr error) error {
		rel, err := filepath.Rel(w.root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return walkErr
		}
		if walkErr != nil {
			return nil // a folder that cannot be read, noted already
		}
		name := filepath.ToSlash(rel)
		w.note(name, entry)
		if w.partsOnly && entry.IsDir() && !workspacePart(name) {
			return fs.SkipDir
		}
		return nil
	})
}

// account makes held, what a backup holds, name everything that a look had and it does not hold
// as that kind of thing.
func (w *wholeCopy) account(held map[string]backupEntry) {
	for _, s := range slices.SortedFunc(maps.Keys(w.seen), func(a, b seenEntry) int {
		return cmp.Or(strings.Compare(a.name, b.name), strings.Compare(a.kind, b.kind))
	}) {
		e, ok := held[s.name]
		switch {
		case !ok && !leftover(s):
			held[s.name] = backupEntry{kind: notHeld, stored: w.stored(filepath.FromSlash(s.name)), why: movedAway}
		case ok && e.why == "" && e.kind != s.kind:
			e.why = changedKind
			held[s.name] = e
		}
	}
}

// stagingName is what mkdirStaging calls the folder that sent/ is built in.
var stagingName = regexp.MustCompile("^" + regexp.QuoteMeta(sentStagingPrefix) + "[0-9a-f]{8}$")

// leftover reports what Rolecall makes only to rename or remove, or leaves out on purpose: by the
// exact name it gives it, in a place where it makes it.
func leftover(s seenEntry) bool {
	parts := strings.Split(s.name, "/")
	top, base, last := parts[0], parts[len(parts)-1], len(parts)-1
	file, folder := s.kind == heldFile, s.kind == heldFolder
	// A temporary folder of an import, and what is in it.
	if stageNames.MatchString(top) && (folder || last > 0) {
		return true
	}
	// sent/ while it is built directly in an Application folder, jobs/<Track>/<name>, and what
	// is in it.
	const inApplication = 3
	if top == jobsSegment && last >= inApplication && stagingName.MatchString(parts[inApplication]) &&
		(folder || last > inApplication) {
		return true
	}
	switch {
	case !file:
		return false
	case tempNames.MatchString(base):
		return last == 0 || rolecallKeeps(top)
	case slices.Contains(databaseFiles[1:], base):
		return last == 0 || last == 1 && top == originalDir
	}
	// Rolecall writes nothing in a lock file, so one with text in it is not left out as its own.
	return last == 0 && !s.written && slices.Contains([]string{lockFile, updateUseFile, updateWorkspaceID, privacySeenFile}, base)
}

func newWholeCopy(root string, extraReserved ...string) (*wholeCopy, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	w := &wholeCopy{root: root, aliases: map[string]string{}}
	taken := map[string]bool{}
	for _, entry := range entries {
		taken[strings.ToLower(entry.Name())] = true
	}
	reserved := append([]string{backupListName, backupSeal}, extraReserved...)
	for _, entry := range entries {
		name := entry.Name()
		// Compared ignoring case, as some disks do.
		if !slices.ContainsFunc(reserved, func(r string) bool { return strings.EqualFold(name, r) }) {
			continue
		}
		alias := name + ".yours"
		for taken[strings.ToLower(alias)] {
			alias += "-2"
		}
		taken[strings.ToLower(alias)] = true
		w.aliases[name] = alias
	}
	return w, nil
}

// freeName is name, or the first like it that nothing in the Workspace folder has. Case is
// ignored, as some disks do.
func (w *wholeCopy) freeName(name string) (string, error) {
	entries, err := os.ReadDir(w.root)
	if err != nil {
		return "", err
	}
	ext := filepath.Ext(name)
	free := name
	for n := 2; slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return strings.EqualFold(e.Name(), free) }); n++ {
		free = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, ext), n, ext)
	}
	return free, nil
}

func (w *wholeCopy) stored(rel string) string {
	name := filepath.ToSlash(rel)
	first, rest, nested := strings.Cut(name, "/")
	alias, ok := w.aliases[first]
	switch {
	case !ok:
		return name
	case nested:
		return alias + "/" + rest
	}
	return alias
}

// copyListed lists what is in the folder now, and copies it to stage unless that is "". What
// cannot be read, or stored there, is listed with the reason. An error is a failure to write the copy, or to
// read the folder at all.
func (w *wholeCopy) copyListed(stage string) (map[string]backupEntry, error) {
	found := map[string]backupEntry{}
	batch := &durableBatch{}
	err := filepath.WalkDir(w.root, func(path string, entry fs.DirEntry, walkErr error) error {
		rel, err := filepath.Rel(w.root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return walkErr
		}
		name := filepath.ToSlash(rel)
		if walkErr == nil {
			w.note(name, entry)
		}
		if walkErr != nil {
			// A folder, listed and made a moment ago.
			e := found[name]
			if !e.unstorable() {
				e.why = reason(walkErr)
			}
			found[name] = e
			return nil
		}
		if !strings.Contains(name, "/") {
			if w.skips(name, entry) || w.only != nil && !w.only(name) {
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if w.partsOnly && !workspacePart(name) {
				found[name] = backupEntry{kind: notHeld, stored: name, why: notRolecalls}
				if entry.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
		}
		e := backupEntry{kind: notHeld, stored: w.stored(rel)}
		target := ""
		if stage != "" {
			target = filepath.Join(stage, filepath.FromSlash(e.stored))
			if i := strings.LastIndex(name, "/"); i > 0 && found[name[:i]].unstorable() {
				e.why = noFolder // and never in a folder of the same name
				found[name] = e
				return nil
			}
		}
		switch {
		case entry.IsDir():
			e.kind = heldFolder
			if stage != "" {
				if err := makeCopyFolder(target); err != nil {
					if e.why = cannotStore(stage, target, err); e.why == "" {
						return err
					}
					e.kind = notHeld
					break
				}
				batch.dir(filepath.Dir(target))
				batch.dir(target)
			}
		case entry.Type().IsRegular():
			sum, err := copyHashed(path, target, batch)
			switch unread := (unreadable{}); {
			case errors.As(err, &unread):
				e.why = reason(unread.err)
			case err != nil:
				if e.why = cannotStore(stage, target, err); e.why == "" {
					return err
				}
			default:
				e.kind, e.is = heldFile, sum
			}
		case entry.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				e.why = reason(err)
				break
			}
			e.kind, e.is = heldLink, link
			if w.leadsOut(path, link) {
				e.why = "it is a link to " + link + ", and the backup holds the link, not what it leads to"
			}
			// The list holds the link too, so one that cannot be made here is not lost.
			if stage != "" && os.Symlink(link, target) == nil {
				batch.dir(filepath.Dir(target))
			}
		default:
			e.why = noFile
		}
		found[name] = e
		return nil
	})
	if err != nil {
		return nil, err
	}
	return found, batch.sync()
}

// leadsOut reports a link to somewhere that a copy of the folder does not have.
func (w *wholeCopy) leadsOut(path, link string) bool {
	if filepath.IsAbs(link) {
		return true
	}
	lands := filepath.Join(filepath.Dir(path), link)
	if real, err := filepath.EvalSymlinks(lands); err == nil {
		lands = real
	}
	rel, err := filepath.Rel(w.root, lands)
	return err != nil || !filepath.IsLocal(rel)
}

// backupListed, when a test sets it, runs once the folder is copied and before it is listed again.
var backupListed func()

// copyTo copies the folder to stage, and starts again when files change meanwhile: an Editor
// or another program does not take the Workspace lock. keep names what is in stage already.
func (w *wholeCopy) copyTo(stage string, keep []string) (map[string]backupEntry, error) {
	for try := 1; ; try++ {
		held, err := w.copyListed(stage)
		if err != nil {
			return nil, err
		}
		if backupListed != nil {
			backupListed()
		}
		now, err := w.copyListed("")
		keepUnstorable(now, held)
		if err != nil || maps.Equal(held, now) {
			return held, err
		}
		if try == copyTries {
			for name, e := range now {
				was, ok := held[name]
				switch {
				case !ok:
					held[name] = backupEntry{kind: notHeld, stored: e.stored, why: appearedLate}
				case was != e && was.why == "":
					was.why = keptChanging
					held[name] = was
				}
			}
			return held, nil
		}
		if err := emptyBut(stage, keep); err != nil {
			return nil, err
		}
	}
}

// keepUnstorable gives now, a list of what is in the folder, what held says of each entry that the
// backup's disk cannot store.
func keepUnstorable(now, held map[string]backupEntry) {
	for name, e := range held {
		if _, there := now[name]; there && e.unstorable() {
			now[name] = e
		}
	}
}

func emptyBut(dir string, keep []string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !slices.Contains(keep, entry.Name()) {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// gaps is an error that names what is managed and that list does not hold in full, with what
// the Owner can do about each.
func (w *wholeCopy) gaps(list backupList) error {
	var found []string
	passing := true // every gap is from a change that may not come again
	for _, name := range slices.Sorted(maps.Keys(list.entries)) {
		e := list.entries[name]
		if !managed(name) {
			continue
		}
		if e.kind == heldLink && e.why == "" && !w.reaches(list, name) {
			e.why = "it is a link to something the backup does not hold in full"
		}
		if e.why != "" {
			found = append(found, DisplayText(name+": "+e.why+". "+e.fix()))
			passing = passing && e.changing()
		}
	}
	if len(found) == 0 {
		return nil
	}
	if more := len(found) - noticeNames; more > 0 {
		found = append(found[:noticeNames], fmt.Sprintf("There are %d more.", more))
	}
	err := errors.New("the backup must hold every file Rolecall manages in full. " + strings.Join(found, " "))
	if passing {
		return changedMeanwhile{err}
	}
	return err
}

// changedMeanwhile is an error from another program's changes. errors.Is takes it for
// errChanged, so a first open starts again, and its text stays as it is.
type changedMeanwhile struct{ error }

func (changedMeanwhile) Is(target error) bool { return target == errChanged }

// changing reports an entry that is not held because it changed during the backup.
func (e backupEntry) changing() bool {
	return slices.Contains([]string{keptChanging, appearedLate, movedAway, changedKind}, e.why)
}

// unstorable reports an entry that the disk of the backup cannot store.
func (e backupEntry) unstorable() bool {
	return e.kind == notHeld && slices.Contains([]string{noSuchName, sameName, tooLarge, noFolder}, e.why)
}

// fix is what the Owner can do about an entry that is not held in full.
func (e backupEntry) fix() string {
	switch {
	case e.changing():
		return "Close the program that is changing it."
	case e.unstorable():
		return "Save the backup on another disk."
	case e.kind == heldLink:
		return "Put the file or folder it leads to in its place."
	case e.why == noFile:
		return "Move it out of the Workspace folder."
	}
	return "Give your account permission to read it, or move it out of the Workspace folder if it is not needed."
}

// savedBackup is a whole backup that is on disk and checked.
type savedBackup struct {
	path string
	list backupList
	// stamps are what a stat said of the backup's files before they were read and checked.
	stamps map[string]fileStamp
	// changeTimes are those of the backup's files before readAgain read them, or nil when the
	// system does not say.
	changeTimes map[string]int64
	publishedCopy
}

// stillThere is errChanged when the backup is not where it was saved, as it was checked, but for the
// files called but.
func (b *savedBackup) stillThere(but ...string) error {
	now, err := b.list.stamps(b.path)
	for _, name := range but {
		if err == nil {
			now[name] = b.stamps[name]
		}
	}
	if err != nil || !maps.Equal(now, b.stamps) {
		return fmt.Errorf("the backup at %s %w", DisplayText(b.path), errChanged)
	}
	return nil
}

// readAgain is errChanged unless what the backup holds is as it was saved, which the size and
// modification time of a file do not prove. The database in it was opened when it was saved or
// found, and SQLite may not open one with so long a path as the backup's.
func (b *savedBackup) readAgain() error {
	b.changeTimes = b.list.changeTimes(b.path)
	seal, data, err := sealAndList(b.path)
	var list backupList
	if err == nil {
		list, _, err = checkHeld(b.path, "", seal, data, nil)
	}
	if err != nil || !bytes.Equal(list.bytes(), b.list.bytes()) {
		return fmt.Errorf("the backup at %s %w", DisplayText(b.path), errChanged)
	}
	return nil
}

// stillRead is errChanged when the backup is not as readAgain read it. It reads the backup once
// more only when a change time differs or is not known.
func (b *savedBackup) stillRead() error {
	if err := b.stillThere(); err != nil {
		return err
	}
	if b.changeTimes != nil && maps.Equal(b.list.changeTimes(b.path), b.changeTimes) {
		return nil
	}
	return b.readAgain()
}

// errChanged reports that another program changed the Workspace while it was being opened, so
// that the backup no longer holds what is there. Opening starts again.
var errChanged = errors.New("changed while Rolecall was opening the Workspace. Close any program that is changing it, then open the Workspace again")

// errKept stops a backup that an earlier one already is.
var errKept = errors.New("an earlier backup holds the same")

// openingStep, when a test sets it, runs at each step of the first open. at is the Workspace
// folder, or a path beside it. An error from it fails that step.
var openingStep func(at, step string) error

func atStep(at, step string) error {
	if openingStep != nil {
		return openingStep(at, step)
	}
	return nil
}

// The steps of a first open, in order. An import takes the ones up to stepImported, and one
// of the two ways to a backup takes those between stepDatabase and stepSaved.
const (
	stepStart    = "start"
	stepLooked   = "looked for records to import"
	stepDatabase = "database copied"
	stepMatched  = "earlier backup matches"
	stepVerified = "earlier backup verified"
	stepCopied   = "files copied"
	stepListed   = "list and seal written"
	stepReadBack = "backup read back"
	// stepPublishing is just before the backup, or any other copy, gets its name.
	stepPublishing = "backup about to be saved"
	// stepPublished is once it has its name, before the last look at what it was made from.
	stepPublished = "copy named"
	stepSaved     = "backup saved"
	stepTaken     = "files taken for the import"
	stepStaged    = "recovery folder published"
	stepVersions  = "Document versions published"
	// stepAppearing is after the last look for another database, just before the import's
	// gets its name.
	stepAppearing = "database about to be published"
	stepImported  = "database published"
	stepOpened    = "database opened"
	stepRecovery  = "recovery folder made"
	stepUpgraded  = "database upgraded"
	stepSynced    = "folders synced"
	stepReadAgain = "backup checked again"
	// stepCompared is under the database's write lock, just before the mark is committed.
	stepCompared = "compared with the backup"
)

// openingSteps are the steps, in order.
var openingSteps = []string{stepStart, stepLooked, stepDatabase, stepMatched, stepVerified, stepCopied, stepListed, stepReadBack,
	stepPublishing, stepPublished, stepSaved, stepTaken, stepStaged, stepVersions, stepAppearing, stepImported, stepOpened, stepRecovery,
	stepUpgraded, stepSynced, stepReadAgain, stepCompared}

// backupWhole saves a whole backup of the Workspace, at version, beside it, or finds one an
// earlier try saved that holds the same. A Workspace from before the database has version 0,
// and no watch. With upgrading, which is for a step that changes records (additiveVersion), records that disagree with the files stop it, as they stop
// Backup: such an upgrade needs records that check out. On either way, what is managed was in the
// folder as the backup holds it after the backup was on disk and checked.
func (s *Store) backupWhole(version int, upgrading bool, watch *databaseWatch) (*savedBackup, error) {
	dest, err := s.nameBackup(version)
	if err != nil {
		return nil, err
	}
	return s.saveWholeBackup(dest, version, upgrading, true, watch, "")
}

// saveWholeBackup is backupWhole to dest. Only with reuse may it return an earlier backup instead.
func (s *Store) saveWholeBackup(dest string, version int, upgrading, reuse bool, watch *databaseWatch, updateID string) (*savedBackup, error) {
	root, err := resolve(s.root)
	if err != nil {
		return nil, err
	}
	saved := &savedBackup{path: dest}
	forUpdate := updateID != ""
	var reserved []string
	if forUpdate {
		reserved = []string{updateBackupMarker}
	}
	var still func(named bool) error // opening has a watch, and tries again
	if forUpdate {
		still = func(named bool) error {
			if err := s.refuseIfReplaced(); err != nil || !named {
				return err
			}
			// Its seal is not in place yet.
			return errors.Join(saved.stillHolds(root, nil), saved.stillThere(backupSeal), watch.unchanged())
		}
	}
	made, err := publishCopy([]string{root}, dest, func(stage string) error {
		w, err := newWholeCopy(root, reserved...)
		if err != nil {
			return err
		}
		var sqlite, keep []string
		database := map[string]backupEntry{} // rolecall.sqlite, when it is copied apart
		w.partsOnly = s.db == nil && !knownWorkspace(root)
		if err := w.look(); err != nil {
			return err
		}
		if s.db != nil {
			sum, err := copyDatabase(s.db, stage, true)
			if err != nil {
				return err
			}
			if sum == "" {
				if forUpdate {
					return errors.New("the Workspace database could not be copied for the update backup")
				}
				// The files themselves, but for the index SQLite makes again.
				sqlite = []string{databaseName + "-shm"}
			} else {
				sqlite = databaseFiles
				keep = []string{databaseName}
				database[databaseName] = backupEntry{kind: heldFile, is: sum, stored: databaseName}
				// Listed under a name of its own, so a restore checks it and SQLite never applies it.
				name, err := w.freeName(archivedJournalName)
				if err != nil {
					return err
				}
				if sum, err = archiveBackupJournal(root, stage, name); err != nil {
					return err
				}
				if sum != "" {
					keep = append(keep, name)
					database[name] = backupEntry{kind: heldFile, is: sum, stored: name}
				}
			}
		}
		w.skips = skipping(sqlite)
		if backupCopying != nil {
			backupCopying()
		}
		if err := atStep(w.root, stepDatabase); err != nil {
			return err
		}
		if reuse {
			earlier, err := w.earlier(dest, version, database)
			if err != nil {
				return err
			}
			if earlier != nil {
				if upgrading {
					// The try that saved it may not have been upgrading, and so let this through.
					if _, err := disagreements(stage, earlier.list, len(database) > 0, upgrading); err != nil {
						return err
					}
				}
				saved = earlier
				return errKept
			}
		}
		if saved.list.entries, err = w.copyTo(stage, keep); err != nil {
			return err
		}
		maps.Copy(saved.list.entries, database)
		w.account(saved.list.entries)
		if err := errors.Join(w.gaps(saved.list), atStep(w.root, stepCopied)); err != nil {
			return err
		}
		if s.db != nil {
			if saved.list.differs, err = disagreements(stage, saved.list, len(database) > 0, upgrading); err != nil {
				return err
			}
		}
		list, err := writeList(stage, saved.list)
		if err != nil {
			return err
		}
		if forUpdate {
			seal, err := readRegular(filepath.Join(stage, backupSeal))
			if err != nil {
				return err
			}
			if err := writeNew(filepath.Join(stage, updateBackupMarker), updateBackupMark(updateID, dest, list, seal, false)); err != nil {
				return err
			}
		}
		if err := atStep(w.root, stepListed); err != nil {
			return err
		}
		if saved.stamps, err = saved.list.stamps(stage); err != nil {
			return err
		}
		if _, err := readWhole(stage); err != nil {
			return fmt.Errorf("the backup did not read back: %w", err)
		}
		return atStep(w.root, stepReadBack)
	}, still)
	if err != nil && !errors.Is(err, errKept) {
		return nil, appeared(filepath.Base(dest), err)
	}
	if err == nil {
		saved.publishedCopy = made
	}
	if err := atStep(root, stepSaved); err != nil {
		return nil, err
	}
	if forUpdate {
		return saved, nil
	}
	return saved, errors.Join(saved.stillHolds(root, nil), saved.stillThere(), watch.unchanged())
}

// databaseFiles are rolecall.sqlite and the files SQLite keeps beside it.
var databaseFiles = []string{databaseName, databaseName + "-wal", databaseName + "-shm", databaseName + "-journal"}

// skipping leaves out files, and a lock with nothing in it, at the folder's root.
func skipping(files []string) func(string, fs.DirEntry) bool {
	return func(name string, entry fs.DirEntry) bool {
		if name == lockFile || name == updateUseFile || name == databaseName+"-journal" && !slices.Contains(files, name) {
			info, err := entry.Info()
			return err == nil && info.Mode().IsRegular() && info.Size() == 0
		}
		return entry.Type().IsRegular() && (name == updateWorkspaceID || name == privacySeenFile || slices.Contains(files, name))
	}
}

// madeByOpening is what opening itself put in the Workspace, and so the backup does not have.
// Anything else that is new is another program's.
type madeByOpening struct {
	// published is true once an import has moved its database out of the recovery folder.
	published bool
	// original is true when this open made the recovery folder, empty or, with copied, with a
	// copy of what it imported.
	original, copied bool
	// versions are the Document versions that the database records, by path, with their SHA-256.
	versions map[string]string
}

// recordedVersions are the paths and SHA-256 of the Document versions that the database records.
func recordedVersions(db queryRower) (map[string]string, error) {
	var all string
	err := db.QueryRow(`SELECT coalesce(group_concat(application_id || '/' || lower(hex(digest)),' '),'')
 FROM document_versions WHERE digest IS NOT NULL`).Scan(&all)
	versions := map[string]string{}
	for name := range strings.FieldsSeq(all) {
		versions[versionsDir+"/"+name] = path.Base(name)
	}
	return versions, err
}

// made reports an entry that is not in the backup because opening made it.
func (b *savedBackup) made(by *madeByOpening, name string, e backupEntry) bool {
	version := func(name string) bool {
		if e.kind == heldFolder {
			for recorded := range by.versions {
				if strings.HasPrefix(recorded, name+"/") {
					return true
				}
			}
			return false
		}
		// One recorded before, which was missing then, is not what opening made.
		return e.kind == heldFile && e.is != "" && by.versions[name] == e.is && !slices.Contains(b.list.differs, name)
	}
	if by == nil {
		return false
	}
	if name == originalDir {
		return by.original && e.kind == heldFolder
	}
	if rest, ok := strings.CutPrefix(name, originalDir+"/"); ok {
		part, _, _ := strings.Cut(rest, "/")
		if !by.copied {
			return false
		}
		if rest == lockFile {
			empty := sha256.Sum256(nil)
			return e.kind == heldFile && e.is == hex.EncodeToString(empty[:])
		}
		if part == versionsDir {
			return version(rest)
		}
		held := b.list.entries[rest]
		return slices.Contains(workspaceNames(), part) && held.kind == e.kind && held.is == e.is && e.why == ""
	}
	return version(name)
}

// stillHolds is errChanged when something managed under root, or something that a managed link
// leads to, is not as the backup holds it. The database is a databaseWatch's to check. by is
// what opening has made since, or nil.
func (b *savedBackup) stillHolds(root string, by *madeByOpening) error {
	linked := b.list.managedReach()
	w := &wholeCopy{root: root, skips: skipping(databaseFiles), aliases: map[string]string{},
		only: func(name string) bool { return managed(name) || linked.folder(name) }}
	now, err := w.copyListed("")
	if err != nil {
		return err
	}
	compared := func(name string) bool {
		return !slices.Contains(databaseFiles, name) && (managed(name) || linked.has(name))
	}
	changed := func(name string) error { return fmt.Errorf("%s %w", DisplayText(name), errChanged) }
	for _, name := range slices.Sorted(maps.Keys(b.list.entries)) {
		was, is := b.list.entries[name], now[name]
		if by != nil && by.published && name == originalDir+"/"+databaseName {
			was = backupEntry{}
		}
		was.stored, is.stored = "", ""
		if compared(name) && was != is {
			return changed(name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(now)) {
		if _, held := b.list.entries[name]; !held && compared(name) && !b.made(by, name, now[name]) {
			return changed(name)
		}
	}
	return nil
}

// importsSame is errChanged when files, which an import read, are not what the backup holds,
// or when there is no backup: the records then appeared after the look for them.
func (b *savedBackup) importsSame(files map[string][sha256.Size]byte) error {
	if b == nil {
		return fmt.Errorf("a file to import %w", errChanged)
	}
	held := b.list.sums()
	maps.DeleteFunc(held, func(name string, _ [sha256.Size]byte) bool {
		part, _, _ := strings.Cut(filepath.ToSlash(name), "/")
		return !slices.Contains(workspaceNames(), part)
	})
	if !maps.Equal(held, files) {
		return fmt.Errorf("a file to import %w", errChanged)
	}
	return nil
}

// databaseWatch sees whether any other program has changed the database, or put another in its
// place.
type databaseWatch struct {
	conn    *sql.Conn
	path    string
	file    os.FileInfo
	version int64
}

// watchDatabase watches the open database db at path. file is what was at path before db was
// opened.
func watchDatabase(db *sql.DB, path string, file os.FileInfo) (*databaseWatch, error) {
	conn, err := db.Conn(context.Background())
	if err != nil {
		return nil, err
	}
	w := &databaseWatch{conn: conn, path: path, file: file}
	if err = w.restart(); err == nil {
		err = w.unchanged()
	}
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return w, nil
}

// restart takes the database as it is now as the one to compare with.
func (w *databaseWatch) restart() (err error) {
	w.version, err = dataVersion(connRower{w.conn})
	return err
}

// connRower is a connection as a queryRower.
type connRower struct{ *sql.Conn }

func (c connRower) QueryRow(query string, args ...any) *sql.Row {
	return c.QueryRowContext(context.Background(), query, args...)
}

// dataVersion changes when a connection other than the one db is on changes the database.
func dataVersion(db queryRower) (version int64, err error) {
	err = db.QueryRow("PRAGMA data_version").Scan(&version)
	return version, err
}

// unchanged is errChanged when the database is not as it was. A nil watch has none to see.
func (w *databaseWatch) unchanged() error {
	if w == nil {
		return nil
	}
	return w.unchangedIn(connRower{w.conn})
}

// unchangedIn is unchanged as seen from db, which is the watch's connection or a transaction
// on it.
func (w *databaseWatch) unchangedIn(db queryRower) error {
	now, err := dataVersion(db)
	if err != nil {
		return err
	}
	if _, moved, err := lookAt(w.path, w.file); err != nil || now != w.version || moved {
		return fmt.Errorf("%s %w", databaseName, errChanged)
	}
	return nil
}

// databaseDigest is the SHA-256 of a copy of what is in the database, which is the same for the
// same records wherever their file is. The copy is made under dir and removed.
func (s *Store) databaseDigest(db *sql.DB, dir string) (string, error) {
	// Shorter than the name of an import's folder: SQLite opens no path over 512 bytes, and one
	// that let the import make its database must do for this too.
	stage, err := s.privateStage(dir, ".rolecall-db-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	digest, err := copyDatabase(db, stage, false)
	if err == nil && digest == "" {
		err = errors.New("the imported database cannot be read")
	}
	return digest, err
}

// nameBackup names a new backup of a Workspace at version, beside it.
func (s *Store) nameBackup(version int) (string, error) {
	root, err := resolve(s.root)
	if err != nil {
		return "", err
	}
	return backupPrefix(root, version) + time.Now().Format(savedAt), nil
}

// backupPrefix is how the name of each backup of root at version starts. A very long folder
// name is cut, as a name has a limit on its length.
func backupPrefix(root string, version int) string {
	const longest = 200
	parent, name := filepath.Split(root)
	if len(name) > longest {
		name = strings.ToValidUTF8(name[:longest], "")
	}
	return filepath.Join(parent, fmt.Sprintf("%s-backup-v%d-", name, version))
}

// copyDatabase saves the database to stage as one consistent file and returns its SHA-256. It
// returns "" and leaves nothing for one that SQLite cannot copy because it is damaged, which
// may still open: its files are then copied as they are.
func copyDatabase(db *sql.DB, stage string, verify bool) (string, error) {
	path := filepath.Join(stage, databaseName)
	if err := snapshotDatabase(db, path); err != nil {
		if failed := notDamage(err); failed != nil {
			return "", failed
		}
		return "", emptyBut(stage, nil)
	}
	if verify {
		// The online backup copies pages even when their records are corrupt.
		// Keep the original bytes in a whole backup if SQLite cannot verify the copy.
		copyDB, err := openWorkspaceDB(stage, "&immutable=1")
		if err != nil {
			return "", err
		}
		integrity := checkCopiedDatabase(copyDB)
		if err := copyDB.Close(); err != nil {
			return "", err
		}
		if integrity != nil {
			if failed := notDamage(integrity); failed != nil {
				return "", failed
			}
			return "", emptyBut(stage, nil)
		}
	}
	if err := os.Chmod(path, privateFileMode); err != nil {
		return "", err
	}
	// Explicitly sync the snapshot before publishing it.
	if err := syncFile(path); err != nil {
		return "", err
	}
	return copyHashed(path, "", nil)
}

// checkCopiedDatabase is checkIntegrity; a test stands in for one that the computer fails.
var checkCopiedDatabase = checkIntegrity

// notDamage is what to report for err, from copying or checking a database, when it says nothing
// against the database, such as a full disk. It is nil for what a damaged database gives.
func notDamage(err error) error {
	if errors.Is(err, errDiskFull) {
		return err
	}
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		// SQLite's own report that the database did not pass is not an *sqlite.Error.
		if errors.Is(err, errDatabaseCheck) {
			return nil
		}
		return err
	}
	switch sqliteErr.Code() & 0xff {
	case sqlite3.SQLITE_FULL:
		return errDiskFull
	case sqlite3.SQLITE_IOERR, sqlite3.SQLITE_CANTOPEN, sqlite3.SQLITE_NOMEM:
		return err
	}
	return nil
}

// diskFull reports that err is from a disk with no room left, or none left for the Owner.
func diskFull(err error) bool {
	_, kind := sqliteCode(err)
	if kind == sqlite3.SQLITE_FULL || errors.Is(err, errDiskFull) || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return true
	}
	// What Windows says: the disk is full, twice, and the quota is used up.
	at, ok := errors.AsType[syscall.Errno](err)
	return ok && runtime.GOOS == windowsOS && slices.Contains([]syscall.Errno{39, 112, 1295}, at)
}

// earlier is a whole backup at version, saved beside the Workspace before dest, that still
// holds exactly what is in the folder and database, or nil. It passes over one that a restore
// would not accept, or that others can read, and makes sure that all of it is on disk: the try
// that saved it may have stopped before that.
func (w *wholeCopy) earlier(dest string, version int, database map[string]backupEntry) (*savedBackup, error) {
	parent, prefix := filepath.Dir(dest), filepath.Base(backupPrefix(w.root, version))
	siblings, err := os.ReadDir(parent)
	if err != nil {
		return nil, nil // none is known, which costs one more
	}
	same := func(list backupList) (bool, error) {
		now, err := w.copyListed("")
		maps.Copy(now, database)
		keepUnstorable(now, list.entries)
		// Nor may anything have been there since this save started that the backup does not name.
		accounted := maps.Clone(list.entries)
		w.account(accounted)
		return maps.Equal(now, list.entries) && maps.Equal(accounted, list.entries), err
	}
	for _, sibling := range slices.Backward(siblings) {
		if !sibling.IsDir() || !strings.HasPrefix(sibling.Name(), prefix) {
			continue
		}
		path := filepath.Join(parent, sibling.Name())
		data, err := readRegular(filepath.Join(path, backupListName))
		if err != nil {
			continue
		}
		list, err := parseBackupList(data)
		if err != nil || w.gaps(list) != nil {
			continue
		}
		if ok, err := same(list); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		if err := atStep(w.root, stepMatched); err != nil {
			return nil, err
		}
		stamps, err := list.stamps(path)
		if err != nil {
			continue
		}
		if list, err = readWhole(path); err != nil || !list.private(path) {
			continue
		}
		if err := list.sync(path); couldNotOpen(err) {
			continue // such as one the Owner has made read-only
		} else if err != nil {
			return nil, err
		}
		confirmed, err := confirmTree(path)
		if err != nil {
			return nil, err
		}
		named, err := confirmFolders(nil, parent)
		if err != nil {
			return nil, err
		}
		if err := atStep(w.root, stepVerified); err != nil {
			return nil, err
		}
		// The folder may have changed while the backup was read.
		if ok, err := same(list); err != nil {
			return nil, err
		} else if ok {
			return &savedBackup{path: path, list: list, stamps: stamps, publishedCopy: publishedCopy{unconfirmed: !confirmed || !named}}, nil
		}
	}
	return nil, nil
}

// disagreements are the files the list holds under stage that are not as its database records
// them. copied is false for a database that SQLite could not copy. With upgrading, one
// that checkSnapshot does not let through is an error.
func disagreements(stage string, list backupList, copied, upgrading bool) ([]string, error) {
	if !copied {
		if upgrading {
			return nil, errors.New("rolecall.sqlite is damaged, so it cannot be upgraded")
		}
		return []string{databaseName}, nil
	}
	db, err := workspaceDB(stage)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	files := list.sums()
	if upgrading {
		return checkSnapshot(db, files)
	}
	var found []string
	if checkIntegrity(db) != nil {
		found = append(found, databaseName)
	}
	wrong, err := mismatches(db, files)
	if err != nil {
		found = append(found, databaseName)
	}
	for _, m := range wrong {
		found = append(found, filepath.ToSlash(m.path))
	}
	slices.Sort(found)
	return slices.Compact(found), nil
}

// writeList seals the whole backup at stage and writes its list, which it returns.
func writeList(stage string, list backupList) ([]byte, error) {
	if err := sealWhole(stage, list); err != nil {
		return nil, err
	}
	data := list.bytes()
	return data, writeNew(filepath.Join(stage, backupListName), data)
}

// sealWhole writes the seal that a release from before the list checks, when that release
// would restore everything in the list, and otherwise wholeSeal.
func sealWhole(stage string, list backupList) error {
	plain := len(list.differs) == 0 && list.entries[databaseName].kind == heldFile
	for name, e := range list.entries {
		plain = plain && workspacePart(name) && e.why == "" && (e.kind == heldFile || e.kind == heldFolder)
	}
	if plain && verifyCopy(stage, nil) == nil {
		return nil
	}
	return writeNew(filepath.Join(stage, backupSeal), []byte(wholeSeal))
}

// readWhole reads the whole backup at path as a restore does, without restoring it.
func readWhole(path string) (backupList, error) {
	seal, data, err := sealAndList(path)
	if err != nil {
		return backupList{}, err
	}
	list, _, err := checkWhole(path, "", seal, data, nil)
	return list, err
}

func sealAndList(path string) (seal, data []byte, err error) {
	if seal, err = readRegular(filepath.Join(path, backupSeal)); err != nil {
		return nil, nil, err
	}
	data, err = readRegular(filepath.Join(path, backupListName))
	return seal, data, err
}

// checkHeld is checkWhole but for opening the database.
func checkHeld(source, stage string, seal, data []byte, to map[string]string) (list backupList, unmade []NotHeld, err error) {
	if list, err = parseBackupList(data); err != nil {
		return list, nil, err
	}
	if string(seal) != wholeSeal && string(seal) != digestOfNames(list.namedSums()) {
		return list, nil, fmt.Errorf("%s does not match the backup", backupSeal)
	}
	unmade, err = list.checkCopy(source, stage, to)
	return list, unmade, err
}

// checkWhole is everything a restore requires of the whole backup at source, whose seal and
// list are given. It copies the backup to stage unless that is "", and returns the links that
// could not be made there. It writes nothing in source.
func checkWhole(source, stage string, seal, data []byte, to map[string]string) (list backupList, unmade []NotHeld, err error) {
	if list, unmade, err = checkHeld(source, stage, seal, data, to); err != nil {
		return list, nil, err
	}
	if _, ok := list.entries[databaseName]; !ok || slices.Contains(list.differs, databaseName) {
		return list, unmade, nil
	}
	// Unlocked and unchanging, so that SQLite makes no files beside it.
	at, options := source, "&immutable=1"
	if stage != "" {
		at, options = stage, "&_pragma=journal_mode(TRUNCATE)"
	}
	db, err := openWorkspaceDB(at, options)
	if err == nil {
		err = errors.Join(checkDatabase(db, true), db.Close())
	}
	_, kind := sqliteCode(err)
	if stage != "" && !notOurs(err) && slices.Contains([]int{sqlite3.SQLITE_FULL, sqlite3.SQLITE_IOERR, sqlite3.SQLITE_CANTOPEN, sqlite3.SQLITE_NOMEM}, kind) {
		err = unwritable{err}
	}
	return list, unmade, err
}

// lostToWindows is the first entry the backup at source is missing because Windows cannot hold the
// name it is stored under, or "", and the list without such entries. A backup that misses only
// those is whole where it was made.
func (l backupList) lostToWindows(source string) (first string, kept backupList) {
	kept = l
	if !windowsNames {
		return "", kept
	}
	kept.entries = maps.Clone(l.entries)
	for _, name := range slices.Sorted(maps.Keys(l.entries)) {
		stored := l.entries[name].stored
		if stored == "" || !slices.ContainsFunc(strings.Split(stored, "/"), func(part string) bool { return !windowsHolds(part) }) {
			continue
		}
		if _, err := os.Lstat(storedPath(source, stored)); errors.Is(err, os.ErrNotExist) {
			first = cmp.Or(first, name)
			delete(kept.entries, name)
		}
	}
	return first, kept
}

// restoreWhole copies the whole backup at source to stage. It reports what the backup never
// held, and what is in it that the list does not name.
func restoreWhole(source, stage string, seal, data []byte, folds bool, report *RestoreReport) (restorePlan, error) {
	list, err := parseBackupList(data)
	if err != nil {
		return restorePlan{}, fmt.Errorf("backup is damaged or incomplete: %w", err)
	}
	// The planning reads what the list names, so no folder on the way may be a link.
	real := map[string]bool{}
	for _, name := range slices.Sorted(slices.Values(list.restored())) {
		if err := inFolders(source, name, list.entries[name], real); err != nil && !errors.Is(err, os.ErrNotExist) {
			return restorePlan{}, fmt.Errorf("backup is damaged or incomplete: %w", err)
		}
	}
	plan := planRestore(source, list.restored(), folds, func(name string) ([]byte, error) {
		return readStored(storedPath(source, list.entries[name].stored))
	})
	_, unmade, err := checkWhole(source, stage, seal, data, plan.to)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return plan, collided(err, stage, plan.names, func(name string) string { return plan.to[name] })
		}
		if name, kept := list.lostToWindows(source); name != "" && errors.Is(err, os.ErrNotExist) {
			// Only what Windows could not keep is excused, so the rest is checked too.
			if _, err := kept.checkCopy(source, "", nil); err != nil {
				return plan, fmt.Errorf("backup is damaged or incomplete: %w. It is also missing %q, a name Windows cannot store", err, name)
			}
			return plan, fmt.Errorf("Windows cannot store the name %q, so this copy of the backup is missing it. "+
				"Restore the original backup on the computer that made it. Nothing was restored here", name)
		}
		if errors.As(err, new(unwritable)) {
			return plan, fmt.Errorf("the restored Workspace could not be written: %w. The backup is as it was", err)
		}
		return plan, fmt.Errorf("backup is damaged or incomplete: %w", err)
	}
	report.NotHeld = append(list.notHeld(), unmade...)
	for _, name := range list.differs {
		switch {
		case list.lacks(name): // NotHeld says it
		case list.entries[name].kind == heldFile:
			report.Changed = append(report.Changed, name)
		default:
			report.Missing = append(report.Missing, name)
		}
	}
	unlisted, err := list.unlisted(source)
	// The update backup's own mark is no file of the Workspace, and so none that is missed.
	report.Unlisted = slices.DeleteFunc(unlisted, func(name string) bool { return isUpdateMark(source, name) })
	return plan, err
}
