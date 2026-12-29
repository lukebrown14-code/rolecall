package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// FeedbackFile is the Workspace's feedback notes (ADR-0020): one Markdown list item each,
// for the Owner to read when planning changes to Rolecall.
const FeedbackFile = ".rolecall-feedback.md"

// FeedbackNoteLimit is the most characters one note takes.
const FeedbackNoteLimit = 1000

// feedbackLimit is how large the file grows before a note is refused, so a misled client
// cannot fill the disk. Notes are never dropped to make room.
const feedbackLimit = 256 << 10

// ErrFeedback is a note RecordFeedback refuses.
var ErrFeedback = errors.New("feedback not recorded")

// RecordFeedback appends note to the feedback file as one line, with the date and the
// app's version, creating the file (private) on the first note. An address is cut to its
// host.
func (s *Store) RecordFeedback(note, version string) error {
	note = strings.Join(strings.Fields(hostOnly(note)), " ")
	if note == "" || utf8.RuneCountInString(note) > FeedbackNoteLimit {
		return fmt.Errorf("%w: a note takes 1 to %d characters", ErrFeedback, FeedbackNoteLimit)
	}
	line := fmt.Sprintf("- %s · %s · %s\n", time.Now().Format(time.DateOnly), version, note)
	return s.exclusively(func(s *Store) error { return s.appendFeedback(line) })
}

func (s *Store) appendFeedback(line string) error {
	path := filepath.Join(s.root, FeedbackFile)
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return fmt.Errorf("%w: %s is not a regular file", ErrFeedback, FeedbackFile)
	case info.Size()+int64(len(line)) > feedbackLimit:
		return fmt.Errorf("%w: %s is full; the Owner can clear it", ErrFeedback, FeedbackFile)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, privateFileMode)
	if err != nil {
		return err
	}
	_, err = file.WriteString(line)
	return errors.Join(err, file.Close())
}
