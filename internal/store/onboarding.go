package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

const resumeSourcesDir = "resume-sources"

const onboardingSchema = `
CREATE TABLE resume_sources (
 id INTEGER PRIMARY KEY, name TEXT NOT NULL, path TEXT NOT NULL UNIQUE
) STRICT;
CREATE TABLE onboarding (
 id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL CHECK(revision>=0),
 pending INTEGER REFERENCES resume_sources(id), draft TEXT NOT NULL
) STRICT;
INSERT INTO onboarding VALUES(1,0,NULL,'');
CREATE TABLE interview_answers (topic TEXT PRIMARY KEY) STRICT;
`

// createOnboarding adds the onboarding tables when the database has none.
func createOnboarding(tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='onboarding')").Scan(&exists); err != nil || exists {
		return err
	}
	_, err := tx.Exec(onboardingSchema)
	return err
}

var interviewQuestions = []struct{ topic, question string }{
	{"role", "What were your title and employer, and when did you start and finish? Give months and years if you know them. Years alone are fine. Say if you still work there or worked part-time."},
	{"responsibilities", "What responsibilities did you personally handle in that role?"},
	{"outcome", "What outcome did you achieve, and how was it measured?"},
	{"skills", "Which skills did you use, and on what project?"},
	{"education", "What education or qualifications should we include?"},
}

type Onboarding struct {
	// HasProfile reports a Profile to review or update instead of interviewing (readHasProfile).
	HasProfile bool `json:"has_profile"`

	Step     int    `json:"step"`
	Question string `json:"question,omitempty"`

	Revision int64          `json:"revision"`
	Name     string         `json:"name,omitempty"`
	Draft    string         `json:"draft,omitempty"`
	Sources  []ResumeSource `json:"sources,omitempty"`
}

type ResumeSource struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func (s *Store) Onboarding() (Onboarding, error) {
	var state Onboarding
	if !s.Imported() {
		return state, errInvalidFact
	}
	err := s.db.QueryRow(`SELECT revision,coalesce(name,''),draft FROM onboarding o LEFT JOIN resume_sources r ON r.id=o.pending`).Scan(&state.Revision, &state.Name, &state.Draft)
	if err != nil {
		return state, err
	}
	if state.HasProfile, err = s.readHasProfile(); err != nil {
		return state, err
	}
	if state.Name == "" {
		for _, prompt := range interviewQuestions {
			var answered bool
			if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM interview_answers WHERE topic=?)", prompt.topic).Scan(&answered); err != nil {
				return state, err
			}
			if !answered {
				state.Question = prompt.question
				break
			}
			state.Step++
		}
	}
	rows, err := s.db.Query("SELECT id,name FROM resume_sources ORDER BY id DESC")
	if err != nil {
		return state, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var source ResumeSource
		if err := rows.Scan(&source.ID, &source.Name); err != nil {
			return state, err
		}
		state.Sources = append(state.Sources, source)
	}
	return state, rows.Err()
}

// readHasProfile reports whether a section of master-profile.md other than Contact holds text
// outside HTML comments. The file alone proves nothing: a new Workspace starts with a template.
func (s *Store) readHasProfile() (bool, error) {
	doc, err := s.ReadMasterProfile()
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(ProfileSectionsOf(string(doc.Bytes())), func(section ProfileSection) bool {
		return section.Heading != "Contact" && section.Body != ""
	}), nil
}

// ProfileBegun reports that master-profile.md has text (readHasProfile) or that a
// professional fact was ever recorded, one since retired included.
func (s *Store) ProfileBegun() (bool, error) {
	if !s.Imported() {
		return false, errInvalidFact
	}
	var recorded bool
	if err := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM profile_records WHERE kind=?)", evidenceKind).Scan(&recorded); err != nil || recorded {
		return recorded, err
	}
	return s.readHasProfile()
}

func (s *Store) ResumeSource(id int64) (string, []byte, error) {
	var name, path string
	if !s.Imported() {
		return "", nil, errInvalidFact
	}
	if err := s.db.QueryRow("SELECT name,path FROM resume_sources WHERE id=?", id).Scan(&name, &path); err != nil {
		return "", nil, err
	}
	root, err := os.OpenRoot(filepath.Join(s.root, resumeSourcesDir))
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(path)
	return name, data, err
}

type OnboardingChange struct {
	Revision           int64
	Action, Text, Name string
	Original           []byte
}

func (s *Store) UpdateOnboarding(c OnboardingChange, actor string) error {
	return s.exclusively(func(locked *Store) error {
		state, err := locked.Onboarding()
		if err != nil {
			return err
		}
		if state.Revision != c.Revision {
			return ErrProfileChanged
		}
		tx, err := locked.db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		var pending sql.NullInt64
		var draft string
		switch c.Action {
		case "import":
			if state.Name != "" {
				return ErrProfileChanged
			}
			pending.Int64, draft, err = locked.stageResume(tx, c)
			pending.Valid = err == nil
		case "discard":
			if state.Name == "" {
				return ErrProfileChanged
			}
		case "skip":
			if state.Question == "" {
				return ErrProfileChanged
			}
			err = markAnswered(tx, interviewQuestions[state.Step].topic)
		case "answer", "confirm":
			err = locked.recordOnboardingFacts(tx, state, c, actor)
		default:
			return errInvalidFact
		}
		if err != nil {
			return err
		}
		result, err := tx.Exec("UPDATE onboarding SET revision=revision+1,pending=?,draft=? WHERE revision=?", pending, draft, c.Revision)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return ErrProfileChanged
		}
		return tx.Commit()
	})
}

// recordOnboardingFacts records an interview answer, or the facts confirmed from a Resume. It
// marks every topic the text covers ("Topic: value" lines) so the interview skips it.
func (s *Store) recordOnboardingFacts(tx *sql.Tx, state Onboarding, c OnboardingChange, actor string) error {
	v := ProfileVersion{Kind: "evidence", Actor: actor, Text: strings.TrimSpace(c.Text)}
	if c.Action == "answer" {
		if state.Question == "" {
			return ErrProfileChanged
		}
		v.Source, v.Reason = "Profile interview", state.Question
		if err := markAnswered(tx, interviewQuestions[state.Step].topic); err != nil {
			return err
		}
	} else {
		if state.Name == "" {
			return ErrProfileChanged
		}
		v.Source, v.Reason = state.Name, "Reviewed Resume"
	}
	for line := range strings.SplitSeq(v.Text, "\n") {
		label, value, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(value) == "" {
			continue
		}
		for _, prompt := range interviewQuestions {
			if strings.EqualFold(strings.TrimSpace(label), prompt.topic) {
				if err := markAnswered(tx, prompt.topic); err != nil {
					return err
				}
			}
		}
	}
	if err := s.validateFact(v); err != nil {
		return err
	}
	_, err := insertProfileRecord(tx, v)
	return err
}

// Publish the reference only after the original is complete. A failed commit
// can leave an unreferenced file, never a partial source or a replaced CV.
func (s *Store) stageResume(tx *sql.Tx, c OnboardingChange) (int64, string, error) {
	if checkAttachedName(c.Name) != nil || len(c.Original) == 0 || len(c.Original) > MaxAttachedSize {
		return 0, "", errInvalidFact
	}
	draft := c.Text
	ext := strings.ToLower(filepath.Ext(c.Name))
	switch ext {
	case pdfExt, docxExt, ".odt", ".rtf":
		if draft == "" {
			var err error
			if draft, err = s.extractResume(ext, c.Original); err != nil {
				return 0, "", err
			}
		}
	case textExt, ".md", ".markdown":
		if !utf8.Valid(c.Original) || strings.ContainsRune(string(c.Original), 0) {
			return 0, "", errInvalidFact
		}
		if draft == "" {
			var lines []string
			for line := range strings.SplitSeq(string(c.Original), "\n") {
				if fact := strings.TrimSpace(strings.TrimLeft(line, " \t-*•#")); fact != "" {
					lines = append(lines, fact)
				}
			}
			draft = strings.Join(lines, "\n")
		}
	}
	if len(draft) > 1<<17 || strings.ContainsRune(draft, 0) {
		return 0, "", errInvalidFact
	}
	dir := filepath.Join(s.root, resumeSourcesDir)
	if err := s.fs().Mkdir(dir, privateDirMode); err != nil && !errors.Is(err, os.ErrExist) {
		return 0, "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return 0, "", errInvalidFact
	}
	f, err := s.fs().CreateTemp(dir, "resume-*"+filepath.Ext(c.Name))
	if err != nil {
		return 0, "", err
	}
	_, err = f.Write(c.Original)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return 0, "", errors.Join(err, closeErr)
	}
	res, err := tx.Exec("INSERT INTO resume_sources(name,path) VALUES(?,?)", c.Name, filepath.Base(f.Name()))
	if err != nil {
		return 0, "", err
	}
	id, err := res.LastInsertId()
	return id, draft, err
}

func markAnswered(tx *sql.Tx, topic string) error {
	_, err := tx.Exec("INSERT OR IGNORE INTO interview_answers VALUES(?)", topic)
	return err
}

// Use the same optional tools as Document builds. Unreadable sources remain
// available for manual transcription without accepting partial converter output, so the
// only errors are that a rehearsal starts no program, and that none may start yet.
func (s *Store) extractResume(ext string, original []byte) (string, error) {
	const extractionTimeout = 5 * time.Second
	job := process.Job{Name: "pandoc", Args: []string{"--sandbox", "-f", ext[1:], "-t", "plain", "--wrap=none"}, Stdin: string(original)}
	if ext == pdfExt {
		job.Name = "pdftotext"
		job.Args = []string{"-", "-"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), extractionTimeout)
	defer cancel()
	var out resumeOutput
	switch err := s.runProgram(ctx, job, &out); {
	case WouldWrite(err), errors.Is(err, process.ErrHeld):
		return "", err
	case err != nil:
		return "", nil
	}
	return strings.TrimSpace(out.String()), nil
}

type resumeOutput struct{ strings.Builder }

func (o *resumeOutput) Write(p []byte) (int, error) {
	if o.Len()+len(p) > 1<<17 {
		return 0, errInvalidFact
	}
	return o.Builder.Write(p)
}
