package store

import (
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

// privacySeenFile is a JSON list of the notes about a disk that the Owner has dismissed. It is a
// file and not a setting, so that it stays with the folder: a copy on another such disk says it again.
const privacySeenFile = ".rolecall-privacy-seen.json"

// privacyNote is something the Owner must know about who can read what Rolecall keeps.
type privacyNote struct {
	text string
	// once is true for a note about the disk, which the Owner may know and accept. Any other
	// comes back at the next start for as long as it is true.
	once      bool
	dismissed bool
}

// privacyNotes are shared by every Store handed out for one Workspace.
type privacyNotes struct {
	mu    sync.Mutex
	notes []privacyNote
}

// NotePrivacy adds a note for the Owner, unless it is "" or there already.
func (s *Store) NotePrivacy(text string, once bool) {
	if text == "" {
		return
	}
	s.privacy.mu.Lock()
	defer s.privacy.mu.Unlock()
	if slices.ContainsFunc(s.privacy.notes, func(n privacyNote) bool { return n.text == text }) {
		return
	}
	s.privacy.notes = append(s.privacy.notes, privacyNote{text: text, once: once, dismissed: once && slices.Contains(s.privacySeen(), text)})
}

// NoteSettingsPrivacy notes for the Owner why others may read Rolecall's settings, unless err is nil.
func (s *Store) NoteSettingsPrivacy(err error) {
	s.NotePrivacy(private.Note("Rolecall's settings folder", err), private.CannotLimit(err))
}

// PrivacyNotes are the notes, dismissed or not. They name no file, so an AI client may read them.
func (s *Store) PrivacyNotes() []string { return s.privacyTexts(true) }

// NewPrivacyNotes are the notes the Owner has not dismissed.
func (s *Store) NewPrivacyNotes() []string { return s.privacyTexts(false) }

func (s *Store) privacyTexts(dismissed bool) []string {
	if s.privacy == nil {
		return nil // a Store that opened no folder
	}
	s.privacy.mu.Lock()
	defer s.privacy.mu.Unlock()
	var texts []string
	for _, n := range s.privacy.notes {
		if dismissed || !n.dismissed {
			texts = append(texts, n.text)
		}
	}
	return texts
}

// DismissPrivacyNotes records that the Owner has read the notes.
func (s *Store) DismissPrivacyNotes() error {
	return s.exclusively(func(s *Store) error {
		s.privacy.mu.Lock()
		defer s.privacy.mu.Unlock()
		seen := s.privacySeen()
		before := len(seen)
		for _, n := range s.privacy.notes {
			if n.once && !slices.Contains(seen, n.text) {
				seen = append(seen, n.text)
			}
		}
		if len(seen) > before {
			data, err := json.Marshal(seen)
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

// privacySeen reads privacySeenFile. One that cannot be read only means a note is shown again.
func (s *Store) privacySeen() []string {
	data, err := readRegular(filepath.Join(s.root, privacySeenFile))
	if err != nil {
		return nil
	}
	var seen []string
	if json.Unmarshal(data, &seen) != nil {
		return nil
	}
	return seen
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
	entries, err := os.ReadDir(root)
	miss(err)
	var unsure []string
	for _, entry := range entries {
		ours, maybe := leftBehind(root, entry)
		if maybe {
			if loose, err := private.Windows.Loose(filepath.Join(root, entry.Name())); loose || err != nil {
				unsure = append(unsure, entry.Name())
			}
		}
		if !ours && !rolecallKeeps(entry.Name()) {
			continue
		}
		// A folder comes before what is in it.
		_ = filepath.WalkDir(filepath.Join(root, entry.Name()), func(path string, entry fs.DirEntry, err error) error {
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
	if len(closed) > 0 {
		slices.Sort(closed)
		s.NotePrivacy("Rolecall made this Workspace private to your Windows account. These other accounts and groups could use some or all of it before, and no longer can: "+noteNames(slices.Compact(closed))+
			". Sharing the folder again will not last, as Rolecall ends it each time it opens the Workspace. To share your Applications, give people an exported copy.", false)
	}
	if len(unsure) > 0 {
		s.NotePrivacy("This Workspace holds something named like a temporary copy from an earlier Rolecall, but with other things in it, so Rolecall did not change who can read it. Other Windows accounts on this computer may be able to: "+noteNames(unsure)+". Move or delete it if you do not need it.", false)
	}
	if missed > 0 {
		s.NotePrivacy(fmt.Sprintf("Rolecall could not make everything in this Workspace private, so other Windows accounts on this computer may be able to read some of it. Files and folders affected: %d. The first reason: %s. Run rolecall doctor to see which.", missed, private.Reason(first)), false)
	}
}

// stageNames and tempNames are what Rolecall calls its temporary folders and files. A crash of an
// earlier release may have left one as open as the folder it is in.
var (
	stageNames = regexp.MustCompile(`^\.rolecall-(import|versions|db)-[0-9]+$`)
	tempNames  = regexp.MustCompile(`^\.meta-[0-9]+$`)
)

// leftBehind reports what a crash left at the Workspace's root. unsure is for a folder with the name
// of a temporary one that holds what Rolecall puts in none.
func leftBehind(root string, entry fs.DirEntry) (ours, unsure bool) {
	if tempNames.MatchString(entry.Name()) {
		return entry.Type().IsRegular(), false
	}
	if !stageNames.MatchString(entry.Name()) {
		return false, false
	}
	held, err := os.ReadDir(filepath.Join(root, entry.Name())) // which also fails for a file
	if err != nil || !entry.IsDir() {
		return false, true
	}
	for _, e := range held {
		if name := e.Name(); !workspacePart(name) && !slices.Contains(databaseFiles, name) && name != lockFile && !tempNames.MatchString(name) {
			return false, true
		}
	}
	return true, false
}

// rolecallKeeps reports a file or folder at the Workspace's root that is Rolecall's, by its exact
// name.
func rolecallKeeps(name string) bool {
	name = strings.ToLower(name)
	return workspacePart(name) || slices.Contains(databaseFiles, name) ||
		slices.Contains([]string{previousDir, lockFile, lastClientFile, privacySeenFile}, name)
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
