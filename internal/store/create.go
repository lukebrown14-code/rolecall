package store

import (
	"errors"
	"fmt"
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
	}, nil, now, nil)
}

// captureKeys are the keys a new Application can start with, in file order, as
// metawrite.py's CREATE_KEYS has them, then filter_overruled, which only an override of
// capture_lead sets (SCHEMA.md).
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
	return s.create(keys, jdBytes(jd), now, nil)
}

// newApplication is a new Application's record: the SQLite row, and the meta.yml text a
// legacy folder holds.
type newApplication struct {
	row  *applicationColumnsRow
	text string
}

// newMeta is a new Application with keys and one Lead entry, and what it reads as. Keys a
// new one cannot start with, and values no reader takes, are refused.
func newMeta(keys map[string]string, now time.Time) (newApplication, Application, error) {
	return newRecord(keys, []StatusEntry{{Status: StatusLead, At: now.UTC().Format(time.RFC3339)}})
}

// newRecord is newMeta with the Status history given.
func newRecord(keys map[string]string, history []StatusEntry) (newApplication, Application, error) {
	refuse := func(err error) (newApplication, Application, error) { return newApplication{}, Application{}, err }
	if strings.TrimSpace(keys[keyTitle]) == "" || strings.TrimSpace(keys[keyCompany]) == "" {
		return refuse(fmt.Errorf("Title and Company are required"))
	}
	if err := ValidTrackName(keys[keyTrack], nil); err != nil {
		return refuse(err)
	}
	for k := range keys {
		if !slices.Contains(captureKeys, k) {
			return refuse(fmt.Errorf("a new Application cannot start with the key %q", k))
		}
	}
	row := &applicationColumnsRow{values: make([]any, len(applicationColumns)), history: history}
	text := "schema: 1\n"
	for _, k := range captureKeys {
		if v := keys[k]; v != "" {
			if err := row.set(k, v); err != nil {
				return refuse(&ParseError{Path: metaFile, Reason: err})
			}
			text += k + ": " + quoteScalar(v) + "\n"
		}
	}
	text += "status_log:\n"
	for _, e := range history {
		approx := ""
		if e.Approx {
			approx = ", approx: true"
		}
		text += "  - {status: " + e.Status + ", at: " + e.At + approx + "}\n"
	}
	a, err := row.written("")
	if err != nil {
		var parse *ParseError
		if errors.As(err, &parse) {
			parse.Path = metaFile
		}
		return refuse(err)
	}
	return newApplication{row: row, text: text}, a, nil
}

// create writes a new Application folder: its record with keys and one Lead entry, and jd.md.
func (s *Store) create(keys map[string]string, jd []byte, now time.Time, assessment *RoleAssessment) (string, error) {
	record, _, err := newMeta(keys, now)
	if err != nil {
		return "", err
	}
	slug := folderSlug(keys[keyCompany], keys[keyTitle], now)
	return writing(s, func(s *Store) (string, error) { return s.makeFolder(keys[keyTrack], slug, record, jd, "", assessment) })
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
		return s.makeFolder(fields.Track, slug, record, nil, notes, nil)
	})
}

// makeFolder makes the first free folder named slug, or slug-2 and so on, on track, with
// record and jd in it. A failure leaves no folder.
func (s *Store) makeFolder(track, slug string, record newApplication, jd []byte, notes string, assessment *RoleAssessment) (folder string, err error) {
	parent := filepath.Join(s.root, "jobs", track)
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
	created := folder
	defer func() {
		if err != nil {
			_ = s.fs().RemoveAll(created)
		}
	}()
	if err = s.atomicWrite(filepath.Join(folder, jdFile), jd, privateFileMode); err != nil {
		return "", err
	}
	if notes != "" {
		if err = s.atomicWrite(filepath.Join(folder, "notes.md"), []byte(notes), privateFileMode); err != nil {
			return "", err
		}
	}
	if s.applications != nil {
		if err = s.createApplication(folder, record.row, assessment); err != nil {
			return "", err
		}
		return folder, nil
	}
	if err = s.atomicWrite(filepath.Join(folder, "meta.yml"), []byte(record.text), privateFileMode); err != nil {
		return "", err
	}
	return folder, nil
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
	if !s.SupportsAssessments() || a.Fit == "" || !a.valid() || strings.TrimSpace(jd) == "" {
		return "", ErrInvalidAssessment
	}
	return s.create(keys, jdBytes(jd), now, &a)
}
