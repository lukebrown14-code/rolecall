package store

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// This is what keeps a Workspace private on Windows (#533). Elsewhere tightenModes does.

// thisWorkspace starts a note about the Workspace folder.
const thisWorkspace = "This Workspace"

// privacySeenFile holds what the Owner has dismissed, as a seenPrivacy. It is a file and not a
// setting, so that it stays with the folder. No backup or copy takes it along, so a restored
// Workspace says it all again.
const privacySeenFile = ".rolecall-privacy-seen.json"

// seenVersion is the format of seenPrivacy. A file of any other says nothing was dismissed.
const seenVersion = 1

type seenPrivacy struct {
	Version int `json:"version"`
	// Notes are the texts of dismissed notes about a disk.
	Notes []string `json:"notes,omitempty"`
	// Leftovers are the leftoverKey of each dismissed leftover.
	Leftovers []string `json:"leftovers,omitempty"`
}

// privacyNote is something the Owner must know about who can read what Rolecall keeps.
type privacyNote struct {
	text string
	// once is true for a note about the disk, which the Owner may know and accept. Any other
	// comes back at the next start for as long as it is true.
	once      bool
	dismissed bool
	// still, when it is not nil, reports that the note is still true. One that is not is not shown.
	still func() bool
	// left has a leftoverKey for each leftover that the note about them names, and full is that
	// note with all their names. Only that note has either.
	left []string
	full string
}

// hidden reports a note about leftovers that the app no longer shows. The saved choice has the
// last word, so one that can no longer be read hides nothing. A leftover without a key is never
// saved: its note stays away only until this program ends.
func (n privacyNote) hidden(seen seenPrivacy, readable bool) bool {
	return readable && !slices.ContainsFunc(n.left, func(key string) bool {
		if key == "" {
			return !n.dismissed
		}
		return !slices.Contains(seen.Leftovers, key)
	})
}

// privacyNotes are shared by every Store handed out for one Workspace.
type privacyNotes struct {
	mu    sync.Mutex
	notes []privacyNote
}

// NotePrivacy adds a note for the Owner, unless it is "" or there already.
func (s *Store) NotePrivacy(text string, once bool) {
	if text != "" {
		s.note(privacyNote{text: text, once: once})
	}
}

// note adds n, unless there is one with its text.
func (s *Store) note(n privacyNote) {
	s.privacy.mu.Lock()
	defer s.privacy.mu.Unlock()
	if slices.ContainsFunc(s.privacy.notes, func(was privacyNote) bool { return was.text == n.text }) {
		return
	}
	n.dismissed = n.once && s.seenBefore(n.text)
	s.privacy.notes = append(s.privacy.notes, n)
}

// NoteSettingsPrivacy notes for the Owner why others may read Rolecall's settings, unless err is nil.
func (s *Store) NoteSettingsPrivacy(err error) {
	s.NotePrivacy(private.Note("Rolecall's settings folder", err), private.CannotLimit(err))
}

// noteLeftovers notes what may be left of temporary copies. names are theirs, and keys has a
// leftoverKey for each.
func (s *Store) noteLeftovers(names, keys []string) {
	if len(names) == 0 {
		return
	}
	const start = "In this Workspace or beside it is what looks like a temporary copy from an earlier Rolecall. Rolecall did not change who can read it, so other Windows accounts on this computer may be able to: "
	const end = ". Move or delete it if you do not need it."
	all := make([]string, len(names))
	for i, name := range names {
		all[i] = DisplayText(name)
	}
	n := privacyNote{text: start + noteNames(names) + end, full: start + strings.Join(all, ", ") + end, left: keys}
	if len(names) > noticeNames {
		n.text += " Settings, under Backup and export, lists them all."
	}
	s.privacy.mu.Lock()
	defer s.privacy.mu.Unlock()
	// A second look at the folder takes the place of the first.
	s.privacy.notes = append(slices.DeleteFunc(s.privacy.notes, func(was privacyNote) bool { return was.left != nil }), n)
}

// PrivacyNotes are what an AI client is told on asking: every note, dismissed or not, but for the
// one about leftovers, which follows the Owner's choice. They name no
// file of the Owner's, only the folder of a sent copy to look at.
func (s *Store) PrivacyNotes() []string {
	return s.privacyTexts(func(n privacyNote, seen seenPrivacy, readable bool) (string, bool) {
		return n.text, n.left == nil || !n.hidden(seen, readable)
	})
}

// NewPrivacyNotes are the notes the Owner has not dismissed.
func (s *Store) NewPrivacyNotes() []string {
	return s.privacyTexts(func(n privacyNote, seen seenPrivacy, readable bool) (string, bool) {
		if n.left != nil {
			return n.text, !n.hidden(seen, readable)
		}
		return n.text, !n.dismissed
	})
}

// AllPrivacyNotes are every note, with every leftover named.
func (s *Store) AllPrivacyNotes() []string {
	return s.privacyTexts(func(n privacyNote, _ seenPrivacy, _ bool) (string, bool) { return cmp.Or(n.full, n.text), true })
}

func (s *Store) privacyTexts(say func(n privacyNote, seen seenPrivacy, readable bool) (string, bool)) []string {
	if s.privacy == nil {
		return nil // a Store that opened no folder
	}
	s.privacy.mu.Lock()
	defer s.privacy.mu.Unlock()
	// Read each time, as the app may have saved a choice since this program started.
	seen, readable := s.privacySeen()
	var texts []string
	for _, n := range s.privacy.notes {
		if text, ok := say(n, seen, readable); ok && (n.still == nil || n.still()) {
			texts = append(texts, text)
		}
	}
	return texts
}

// DismissPrivacyNotes records that the Owner has read the notes.
func (s *Store) DismissPrivacyNotes() error {
	return s.exclusively(func(s *Store) error {
		s.privacy.mu.Lock()
		defer s.privacy.mu.Unlock()
		was, readable := s.privacySeen()
		next := seenPrivacy{Version: seenVersion, Notes: slices.Clone(was.Notes), Leftovers: was.Leftovers}
		changed := false
		for _, n := range s.privacy.notes {
			if n.left != nil {
				// Only what is there now is remembered.
				next.Leftovers = slices.DeleteFunc(slices.Clone(n.left), func(key string) bool { return key == "" })
				changed = changed || !readable || !slices.Equal(next.Leftovers, was.Leftovers)
			} else if n.once && !slices.Contains(next.Notes, n.text) {
				next.Notes = append(next.Notes, n.text)
				changed = true
			}
		}
		if changed {
			data, err := json.Marshal(next)
			if err != nil {
				return err
			}
			if err := s.atomicWrite(filepath.Join(s.root, privacySeenFile), data, privateFileMode); err != nil {
				return err
			}
		}
		for i := range s.privacy.notes {
			s.privacy.notes[i].dismissed = true
		}
		return nil
	})
}

// privacySeen reads privacySeenFile. readable is false for one that is missing, damaged or of
// another format, and then seen is empty: that only means a note is shown again.
func (s *Store) privacySeen() (seen seenPrivacy, readable bool) {
	data, err := readRegular(filepath.Join(s.root, privacySeenFile))
	if err != nil || json.Unmarshal(data, &seen) != nil || seen.Version != seenVersion {
		return seenPrivacy{}, false
	}
	return seen, true
}

func (s *Store) seenBefore(note string) bool {
	seen, _ := s.privacySeen()
	return slices.Contains(seen.Notes, note)
}

// keepPrivate makes the Workspace folder and Rolecall's files in it private to the Owner's Windows
// account. It leaves the Owner's own files in the folder as they are. What it could not do, and whom
// it shut out, it notes for the Owner: none of it stops the Workspace from opening.
func (s *Store) keepPrivate() {
	if private.Windows == nil {
		return
	}
	root, err := resolve(s.root)
	if err != nil {
		s.NotePrivacy(private.Note(thisWorkspace, err), false)
		return
	}
	closed, rootErr := private.Windows.Folder(root)
	s.NotePrivacy(private.Note(thisWorkspace, rootErr), private.CannotLimit(rootErr))
	if private.CannotLimit(rootErr) || errors.Is(rootErr, private.ErrOtherAccount) {
		return
	}
	missed, first := 0, error(nil)
	miss := func(err error) {
		if err == nil || errors.Is(err, fs.ErrNotExist) || // gone since, as SQLite's own files go
			errors.Is(err, private.ErrUnknownAccount) && errors.Is(rootErr, private.ErrUnknownAccount) { // said already
			return
		}
		if missed++; first == nil {
			first = err
		}
	}
	keep := func(name string) {
		// A folder comes before what is in it.
		_ = filepath.WalkDir(filepath.Join(root, name), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				miss(err)
				return nil
			}
			if entry.Type()&fs.ModeSymlink == 0 {
				more, err := private.Windows.Inside(path)
				miss(err)
				closed = append(closed, more...)
			}
			return nil
		})
	}
	entries, err := os.ReadDir(root)
	miss(err)
	var left []fs.DirEntry // which comes after what is in use
	for _, entry := range entries {
		if rolecallKeeps(entry.Name()) {
			keep(entry.Name())
		} else if stageNames.MatchString(entry.Name()) || tempNames.MatchString(entry.Name()) {
			left = append(left, entry)
		}
	}
	unsure := leftBeside(filepath.Dir(root))
	var keys []string
	for _, name := range unsure {
		keys = append(keys, leftoverKey(root, filepath.Join(filepath.Dir(root), name)))
	}
	for _, entry := range left {
		if asRolecallMakes(root, entry) {
			keep(entry.Name())
		} else {
			unsure = append(unsure, entry.Name())
			keys = append(keys, leftoverKey(root, filepath.Join(root, entry.Name())))
		}
	}
	if len(closed) > 0 {
		slices.Sort(closed)
		s.NotePrivacy("Rolecall made this Workspace private to your Windows account. These other accounts and groups could use some or all of it before, and no longer can: "+noteNames(slices.Compact(closed))+
			". Sharing the folder again will not last, as Rolecall ends it each time it opens the Workspace. To share your Applications, give people an exported copy.", false)
	}
	s.noteLeftovers(unsure, keys)
	if missed > 0 {
		s.NotePrivacy(fmt.Sprintf("Rolecall could not make everything in this Workspace private, so other Windows accounts on this computer may be able to read some of it. Files and folders affected: %d. The first reason: %s. Run rolecall doctor to see which.", missed, private.Reason(first)), false)
	}
}

// stageNames, tempNames and besideNames are what Rolecall calls its temporary folders and files. A crash
// of an earlier release may have left one as open as the folder it is in.
var (
	stageNames = regexp.MustCompile(`^\.rolecall-(import|versions|db)-[0-9]+$`)
	tempNames  = regexp.MustCompile(`^\.meta-[0-9]+$`)
	// besideNames are of what is beside the Workspace.
	besideNames = regexp.MustCompile(`^\.rolecall-(copy|retiring)-[0-9]+$`)
)

// stageParts are the files and folders that Rolecall puts in each kind of temporary folder.
var stageParts = map[string]struct{ files, folders []string }{
	"import": {
		files:   append([]string{legacyWorkspaceFile, "brand.typ", gitignoreFile}, databaseFiles...),
		folders: []string{profileDir, jobsSegment, cvDir, "templates", versionsDir},
	},
	"versions": {folders: []string{versionsDir}},
	"db":       {files: databaseFiles},
}

// asRolecallMakes reports whether entry, which has a name of stageNames or tempNames, is surely what
// Rolecall made: of the right type, and with nothing in it that Rolecall does not put there. A link of
// any kind is not, and is never followed.
func asRolecallMakes(root string, entry fs.DirEntry) bool {
	kind := stageNames.FindStringSubmatch(entry.Name())
	if kind == nil {
		return entry.Type().IsRegular()
	}
	stage, parts := filepath.Join(root, entry.Name()), stageParts[kind[1]]
	return filepath.WalkDir(stage, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		file, folder := entry.Type().IsRegular(), entry.Type() == fs.ModeDir // a junction is neither
		first, name := filepath.Dir(path) == stage, entry.Name()
		switch {
		case !file && !folder, path == stage && !folder,
			first && folder && !slices.Contains(parts.folders, name),
			first && file && !slices.Contains(parts.files, name) && !tempNames.MatchString(name):
			return fs.ErrInvalid
		}
		return nil
	}) == nil
}

// leftBeside names what a crash left in dir, beside the Workspace, that others may read. Rolecall
// changes none of it, as it may be of another Workspace. An unfinished copy that nobody else can read
// is not named: a backup may be in progress. A retiring folder always is, as it holds a whole backup
// that Rolecall has not looked at.
func leftBeside(dir string) []string {
	entries, _ := os.ReadDir(dir) // which the Owner may not be allowed to list
	var left []string
	for _, entry := range entries {
		kind := besideNames.FindStringSubmatch(entry.Name())
		if kind == nil {
			continue
		}
		if kind[1] == "copy" && entry.Type() == fs.ModeDir { // a link is not followed
			loose, err := private.Windows.Loose(filepath.Join(dir, entry.Name()))
			if !loose && (err == nil || errors.Is(err, fs.ErrNotExist)) {
				continue
			}
		}
		left = append(left, entry.Name())
	}
	return left
}

// rolecallKeeps reports a file or folder at the Workspace's root that is Rolecall's, by its exact
// name.
func rolecallKeeps(name string) bool {
	name = strings.ToLower(name)
	return workspacePart(name) || slices.Contains(databaseFiles, name) ||
		slices.Contains([]string{previousDir, FetchedAdsDir, lockFile, lastClientFile, privacySeenFile, updateUseFile, updateWorkspaceID}, name)
}

// privateStage makes a temporary folder in dir that is private before anything is in it. Of a disk
// that cannot limit who reads it, keepPrivate tells the Owner. The folder is used all the same.
func (s *Store) privateStage(dir, pattern string) (string, error) {
	stage, exposed, err := private.MkdirTemp(dir, pattern)
	if !private.CannotLimit(exposed) {
		s.NotePrivacy(private.Note("A temporary copy that Rolecall made in this Workspace", exposed), false)
	}
	return stage, err
}

// leftoverKey says which leftover is at path, who may use it and what is at its top level, as seen
// from the Workspace at root. It changes when any of these does, or the Workspace is moved. It is ""
// when that cannot be known, and the Owner is then told at each start: for a link or junction, which
// is not followed, and for anything that cannot be read. File contents are not read.
func leftoverKey(root, path string) string {
	sum := sha256.New()
	_, _ = fmt.Fprintf(sum, "%q\n", root)
	add := func(path string) (fs.FileInfo, string, bool) {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, "", false
		}
		is, err := private.Fingerprint(path)
		if err != nil {
			return nil, "", false
		}
		size := info.Size()
		if info.IsDir() {
			size = 0
		}
		_, _ = fmt.Fprintf(sum, "%q %q %v %d %d\n", info.Name(), is, info.Mode(), size, info.ModTime().UnixNano())
		return info, is, true
	}
	info, is, ok := add(path)
	if !ok || !info.IsDir() && !info.Mode().IsRegular() {
		return ""
	}
	if info.IsDir() {
		names, ok := listChecked(path, info)
		if !ok {
			return ""
		}
		for _, name := range names {
			if _, _, ok := add(filepath.Join(path, name)); !ok {
				return ""
			}
		}
		// The entries were read by name, so look that the folder is still the one listed.
		if after, err := private.Fingerprint(path); err != nil || after != is {
			return ""
		}
	}
	return fmt.Sprintf("%s:%x", filepath.Base(path), sum.Sum(nil))
}

// listChecked lists, in order, the folder that checked is of. It lists what it opened, and only if
// that is the same folder. A link put at path since then is not followed.
func listChecked(path string, checked fs.FileInfo) ([]string, bool) {
	folder, err := private.OpenFolder(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = folder.Close() }()
	opened, err := folder.Stat()
	if err != nil || !os.SameFile(checked, opened) {
		return nil, false
	}
	names, err := folder.Readdirnames(-1)
	slices.Sort(names)
	return names, err == nil
}
