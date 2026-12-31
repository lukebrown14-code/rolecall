package store

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// CreateFields contains the fields supplied by the Add form. Location and WorkArrangement
// are optional and written only when set.
type CreateFields struct{ Title, Company, Track, URL, Closes, Fit, Location, WorkArrangement, CoverLetterRequirement string }

// Create creates a Lead using the supplied clock value and returns its folder.
func (s *Store) Create(fields CreateFields, now time.Time) (folder string, err error) {
	return s.create(map[string]string{
		keyTitle: fields.Title, keyCompany: fields.Company, keyTrack: fields.Track,
		keyURL: fields.URL, keyCloses: fields.Closes, keyFit: fields.Fit,
		keyLocation: fields.Location, keyWorkArrangement: fields.WorkArrangement,
		KeyCoverLetterRequirement: fields.CoverLetterRequirement,
		// The Desktop app's Add is the Owner's own: the Sweep and the agent write their own added_by.
		keyAddedBy: AddedByOwner,
	}, nil, now, nil, "")
}

// captureKeys are the keys a new Application can start with, in file order, then
// filter_overruled, which only an override of capture_lead sets (SCHEMA.md).
var captureKeys = []string{keyTitle, keyCompany, keyTrack, keyURL, keyAggregatorURL, keyCloses, keyFit,
	keyPosted, keyPostedLabel, keyApplicants, keySource,
	keyLocation, keyWorkArrangement, keyRecruiter, keyEmploymentType, keyTermMonths, keyExtension, keySponsorship, keyPayMin, keyPayMax, keyPayUnit,
	KeyCoverLetterRequirement, keyCurrency, keyClosesUnclear, keyJDCompleteness, keyAddedBy, keySearchQuery, keyFilterOverruled}

// Capture creates a Lead as a Harness finds one: keys are meta.yml keys and their values
// (captureKeys; any other is refused), and jd is the ad, saved as jd.md. The folder appears
// with both files or not at all. The caller has looked for a likely duplicate and run
// CheckCapture, inside the one Exclusively that calls this, or the same ad saved at once by
// another program is missed.
func (s *Store) Capture(keys map[string]string, jd string, now time.Time) (folder string, err error) {
	return s.create(keys, jdBytes(jd), now, nil, "")
}

// newMeta is a new Application with keys and one Lead entry, and what it reads as. Keys a
// new one cannot start with, and values no reader takes, are refused.
func newMeta(keys map[string]string, now time.Time) (*applicationColumnsRow, Application, error) {
	return newRecord(keys, []StatusEntry{{Status: StatusLead, At: now.UTC().Format(time.RFC3339)}})
}

// newRecord is newMeta with the Status history given.
func newRecord(keys map[string]string, history []StatusEntry) (*applicationColumnsRow, Application, error) {
	refuse := func(err error) (*applicationColumnsRow, Application, error) { return nil, Application{}, err }
	if strings.TrimSpace(keys[keyTitle]) == "" || strings.TrimSpace(keys[keyCompany]) == "" {
		return refuse(fmt.Errorf("Title and Company are required"))
	}
	if err := usableTrackName(keys[keyTrack]); err != nil {
		return refuse(err)
	}
	for k := range keys {
		if !slices.Contains(captureKeys, k) {
			return refuse(fmt.Errorf("a new Application cannot start with the key %q", k))
		}
	}
	row := &applicationColumnsRow{values: make([]any, len(applicationColumns)), history: history}
	for _, k := range captureKeys {
		if v := keys[k]; v != "" {
			if err := row.set(k, v); err != nil {
				return refuse(&ParseError{Path: metaFile, Reason: err})
			}
		}
	}
	a, err := row.written("")
	if err != nil {
		var parse *ParseError
		if errors.As(err, &parse) {
			parse.Path = metaFile
		}
		return refuse(err)
	}
	return row, a, nil
}

// create writes a new Application folder: its record with keys and one Lead entry, and jd.md.
func (s *Store) create(keys map[string]string, jd []byte, now time.Time, assessment *RoleAssessment, skippedKey string) (string, error) {
	record, _, err := newMeta(keys, now)
	if err != nil {
		return "", err
	}
	if skippedKey == "" {
		skippedKey = skipKey(keys[keyURL], keys[keyCompany], keys[keyTitle], string(jd))
	}
	slug := folderSlug(keys[keyCompany], keys[keyTitle], now)
	return writing(s, func(s *Store) (string, error) {
		return s.makeFolder(keys[keyTrack], slug, record, jd, "", assessment, skippedKey)
	})
}

// ImportApplication creates an Application from the Owner's historical export.
// Imported Status entries describe past activity and do not freeze a sent packet.
func (s *Store) ImportApplication(fields CreateFields, status string, applied time.Time, notes string, now time.Time) (string, error) {
	if !validStatus(status) {
		return "", fmt.Errorf("invalid imported Status")
	}
	keys := map[string]string{keyTitle: fields.Title, keyCompany: fields.Company, keyTrack: fields.Track,
		keyURL: fields.URL, keyAddedBy: "agent"}
	day := Today(now).Format(time.DateOnly)
	var history []StatusEntry
	if !applied.IsZero() && slices.Contains([]string{"Applied", "Interviewing", "Offer", "Accepted", "Rejected", "Withdrawn"}, status) {
		day = applied.Format(time.DateOnly)
		if status != "Applied" {
			history = append(history, StatusEntry{Status: StatusApplied, At: day, Approx: true})
		}
	}
	history = append(history, StatusEntry{Status: status, At: day, Approx: true})
	record, _, err := newRecord(keys, history)
	if err != nil {
		return "", err
	}
	slug := folderSlug(fields.Company, fields.Title, now)
	return writing(s, func(s *Store) (string, error) {
		return s.makeFolder(fields.Track, slug, record, nil, notes, nil, "")
	})
}

// makeFolder makes the first free folder named slug, or slug-2 and so on, on track, with
// record and jd in it. A failure takes away what this made, and the folder unless another program
// has put a file there.
func (s *Store) makeFolder(track, slug string, record *applicationColumnsRow, jd []byte, notes string, assessment *RoleAssessment, skippedKey string) (folder string, err error) {
	parent := filepath.Join(s.root, "jobs", TrackFolder(track))
	if err = s.fs().MkdirAll(parent, privateDirMode); err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		name := slug
		if n > 1 {
			name += fmt.Sprintf("-%d", n)
		}
		folder = filepath.Join(parent, name)
		err = s.fs().Mkdir(folder, privateDirMode)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		break
	}
	created, made := folder, map[string][]byte{}
	defer func() {
		if err != nil {
			err = s.unmakeFolder(created, made, err)
		}
	}()
	files := map[string][]byte{jdFile: jd}
	if notes != "" {
		files[notesFile] = []byte(notes)
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		path := filepath.Join(folder, name)
		if err = s.writeNewFile(path, files[name]); err != nil {
			return "", err
		}
		made[path] = files[name]
	}
	if err = s.createApplication(folder, record, assessment, skippedKey); err != nil {
		return "", err
	}
	return folder, nil
}

// writeNewFile writes a file of a new Application. One that another program has just made there stays,
// and is fs.ErrExist.
func (s *Store) writeNewFile(path string, data []byte) error {
	staged, err := stageFile(s.files, path, data, privateFileMode)
	if err != nil {
		return err
	}
	defer staged.drop()
	if err := s.fs().RenameNew(staged.temp, path); errors.Is(err, fs.ErrExist) {
		return &os.PathError{Op: opWrite, Path: path, Err: fs.ErrExist}
	} else if err != nil {
		return err
	}
	_, _ = confirmFolders(s.files, filepath.Dir(path)) // best effort, as nothing was replaced
	return nil
}

// unmakeFolder takes away the files of made that still hold what was written, and the folder when
// nothing else is in it. It returns why, with where the folder is if it stays.
func (s *Store) unmakeFolder(folder string, made map[string][]byte, why error) error {
	for path, data := range made {
		_ = s.takeAway(path, "", holding(data), nil)
	}
	_ = s.fs().Remove(folder)
	if there, err := lexists(folder); err == nil && !there {
		return why
	}
	return fmt.Errorf("the Application was not saved: %w. Its folder %s is not empty, so it was left", why, s.shownPath(folder))
}

var slugSeparators = regexp.MustCompile("[^a-z0-9]+")

// maxSlugWords is the most of company-title a folder name keeps, so a pasted headline
// never runs past the file system's name limit.
const maxSlugWords = 60

// slugFallback names a folder whose company and title have no [a-z0-9] at all (a CJK or
// symbol-only name), so the name never starts with "-".
const slugFallback = "application"

// folderSlug is SCHEMA's folder name before any -N suffix: company-title cut to
// maxSlugWords at a "-" boundary, then the date.
func folderSlug(company, title string, now time.Time) string {
	words := strings.Trim(slugSeparators.ReplaceAllString(strings.ToLower(company+"-"+title), "-"), "-")
	if len(words) > maxSlugWords {
		cut := words[:maxSlugWords+1]
		if i := strings.LastIndexByte(cut, '-'); i > 0 {
			words = cut[:i]
		} else {
			words = words[:maxSlugWords]
		}
	}
	if words == "" {
		words = slugFallback
	}
	return words + "-" + now.Format("2006-01-02")
}

// CaptureAssessed saves a qualified Lead and its evidence in the same transaction.
// Like Capture, the caller holds the Workspace lock through the duplicate check.
func (s *Store) CaptureAssessed(keys map[string]string, jd string, now time.Time, a RoleAssessment) (string, error) {
	if a.Fit == "" || !a.valid() || strings.TrimSpace(jd) == "" {
		return "", ErrInvalidAssessment
	}
	return s.create(keys, jdBytes(jd), now, &a, "")
}
