package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
	root, err := resolve(s.root)
	if err != nil {
		s.NotePrivacy(private.Note(thisWorkspace, err), false)
		return
	}
	closed, rootErr := private.Windows.Folder(root, false)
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
	for _, entry := range entries {
		if !rolecallKeeps(entry.Name()) {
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
	if missed > 0 {
		s.NotePrivacy(fmt.Sprintf("Rolecall could not make everything in this Workspace private, so other Windows accounts on this computer may be able to read some of it. Files and folders affected: %d. The first reason: %s. Run rolecall doctor to see which.", missed, private.Reason(first)), false)
	}
}

// rolecallKeeps reports a file or folder at the Workspace's root that is Rolecall's, by its exact
// name. A temporary one that a crash left is not among them: it was made in a private folder.
func rolecallKeeps(name string) bool {
	name = strings.ToLower(name)
	return workspacePart(name) || slices.Contains(databaseFiles, name) ||
		slices.Contains([]string{previousDir, lockFile, lastClientFile, privacySeenFile}, name)
}

// keepNewPrivate makes the empty folder that Rolecall has just made at path private, so that what
// is written in it is private from the start. The error is for the Owner to know of: the folder is
// used all the same, as a backup others can read is better than none.
func keepNewPrivate(path string) error {
	if private.Windows == nil {
		return nil
	}
	_, err := private.Windows.Folder(path, true)
	return err
}

// keepStagePrivate is keepNewPrivate for a temporary folder in the Workspace. Of a disk that cannot
// limit who reads it, keepPrivate tells the Owner.
func (s *Store) keepStagePrivate(stage string) {
	if err := keepNewPrivate(stage); !private.CannotLimit(err) {
		s.NotePrivacy(private.Note("A temporary copy that Rolecall made in this Workspace", err), false)
	}
}
