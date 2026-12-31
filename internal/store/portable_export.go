package store

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const exportReadme = `# Rolecall portable export

Extract this ZIP with any ZIP reader. Open applications.json in a text editor,
skipped-ads.json for Skipped ads, applications.csv in a spreadsheet, and profile/ in a Markdown editor.
The documents/ directory contains byte-for-byte copies under their Workspace paths.

Handle this archive as private. It can contain contact details, career evidence
and its sources, application history, event revisions, the answers entered in
employers' forms, notes, reusable answers and original Documents.
CSV values beginning with a formula character are prefixed with an apostrophe for
spreadsheet safety. The JSON preserves the original values.

Use a full Workspace backup for recovery. This export excludes the live database,
machine settings, private conversation context and document version history.
`

type portableApplication struct {
	Application
	// Suppress the embedded absolute "Folder" key. JSON keys are case-sensitive.
	AbsoluteFolder         string `json:"Folder,omitempty"`
	Folder                 string `json:"folder"`
	Archived               bool   `json:"archived"`
	Assessment             RoleAssessment
	OwnerInterest          Rating
	AggregatorURL          string
	CoverLetterRequirement string
	Events                 []ApplicationEvent `json:"events,omitempty"`
	Form                   *FormRecord        `json:"form,omitempty"`
	// OldDetails are the lines of meta.yml that Rolecall does not use.
	OldDetails []string `json:"old_details,omitempty"`
}

// WritePortableExport writes a ZIP of readable Workspace data to a staging writer.
// Discard the staged output on error. Only Rolecall writers take the Workspace lock.
func (s *Store) WritePortableExport(ctx context.Context, out io.Writer) error {
	return s.Exclusively(ctx, func(held *Store) error {
		root, err := os.OpenRoot(held.root)
		if err != nil {
			return err
		}
		defer func() { _ = root.Close() }()
		z := zip.NewWriter(out)
		if err := held.writePortableExport(ctx, z, root); err != nil {
			return err
		}
		return z.Close()
	})
}

func (s *Store) writePortableExport(ctx context.Context, z *zip.Writer, root *os.Root) error {
	apps, err := s.portableApplications()
	if err != nil {
		return err
	}
	if err := exportEntry(z, "README.md", exportReadme); err != nil {
		return err
	}
	if err := writePortableApplications(z, apps); err != nil {
		return err
	}
	if s.Imported() {
		tracks, err := s.Tracks()
		if err != nil {
			return err
		}
		ads := []SkippedAd{}
		for _, track := range tracks {
			records, err := s.SkippedAds(track)
			if err != nil {
				return err
			}
			ads = append(ads, records...)
		}
		out, err := z.Create("skipped-ads.json")
		if err != nil {
			return err
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		if err = enc.Encode(ads); err != nil {
			return err
		}
	}
	if err := s.writePortableProfile(z); err != nil {
		return err
	}
	if err := exportFiles(ctx, z, root, resumeSourcesDir, "resume-*"); err != nil {
		return err
	}
	for _, a := range apps {
		for _, pattern := range []string{"*.md", "out/*.pdf", "out/*.docx", "attached/*/*",
			"sent/*.md", "sent/manifest.yml", "sent/out/*", "sent/attached/*/*"} {
			if err := exportFiles(ctx, z, root, a.Folder, pattern); err != nil {
				return err
			}
		}
	}
	if s.Imported() {
		if err := s.exportWithoutRecord(ctx, z, root); err != nil {
			return err
		}
	}
	for _, pattern := range []string{"*.md", "attached/*", "out/*/*.pdf", "out/*/*.docx"} {
		if err := exportFiles(ctx, z, root, cvDir, pattern); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *Store) portableApplications() ([]portableApplication, error) {
	apps, err := s.Scan()
	if err != nil {
		return nil, err
	}
	if s.Imported() {
		folders, err := s.applicationFolders()
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			if s.ArchivedApplication(folder) {
				app, err := s.readApplicationFile(folder)
				if err != nil {
					return nil, err
				}
				apps = append(apps, app)
			}
		}
	}
	rows := make([]portableApplication, 0, len(apps))
	for _, app := range apps {
		if app.Malformed != nil {
			return nil, fmt.Errorf("cannot export malformed Application %s: %w", s.relativePath(app.Folder), app.Malformed)
		}
		row := portableApplication{
			Application: app, Folder: s.relativePath(app.Folder), Archived: s.ArchivedApplication(app.Folder),
			Assessment: app.Assessment, OwnerInterest: app.OwnerInterest, AggregatorURL: app.AggregatorURL,
			CoverLetterRequirement: app.CoverLetterRequirement,
		}
		// A meta.yml that is no ordinary file has no lines to give, as a link has no file.
		if info, err := os.Lstat(filepath.Join(app.Folder, metaFile)); err == nil && info.Mode().IsRegular() {
			if row.OldDetails, err = s.OldDetails(app.Folder); err != nil {
				return nil, err
			}
		}
		if s.Imported() {
			row.Events, err = s.ApplicationEvents(strings.TrimPrefix(row.Folder, "jobs/"))
			if err != nil {
				return nil, err
			}
			form, err := s.FormRecord(app.Folder)
			if err != nil && !errors.Is(err, ErrNoFormRecord) {
				return nil, err
			}
			if err == nil {
				row.Form = &form
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func writePortableApplications(z *zip.Writer, apps []portableApplication) error {
	out, err := z.Create("applications.json")
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	if err := enc.Encode(apps); err != nil {
		return err
	}
	out, err = z.Create("applications.csv")
	if err != nil {
		return err
	}
	w := csv.NewWriter(out)
	if err := w.Write([]string{"folder", "title", "company", "track", "status", "fit", "interest", "url", "closes", "posted", "source"}); err != nil {
		return err
	}
	for _, a := range apps {
		row := []string{a.Folder, a.Title, a.Company, a.Track, a.Status, string(a.Assessment.Fit),
			string(a.EffectiveInterest()), a.URL, a.Closes, a.Posted, a.Source}
		for i, value := range row {
			row[i] = spreadsheetText(value)
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}

func spreadsheetText(value string) string {
	start := strings.TrimLeft(value, " \uFEFF")
	first, _ := utf8.DecodeRuneInString(start)
	if strings.ContainsRune("=+-@\t\r\n＝＋－＠", first) {
		return "'" + value
	}
	return value
}

func (s *Store) writePortableProfile(z *zip.Writer) error {
	for _, name := range append(EditableProfileFiles(), masterProfileName, formAnswersFile) {
		doc, err := s.readProfileDoc(name)
		if err != nil {
			return err
		}
		if doc.Exists() {
			if err := exportEntry(z, "profile/"+name, string(doc.Bytes())); err != nil {
				return err
			}
		}
	}
	if !s.Imported() {
		return nil
	}
	facts, err := s.CurrentEvidence()
	if err != nil {
		return err
	}
	var md strings.Builder
	md.WriteString("# Current evidence\n")
	for _, fact := range facts {
		fmt.Fprintf(&md, "\n## Evidence %d\n\n%s\n\nSource: %s\n\nRecorded by %s on %s\n",
			fact.Record, fact.Text, fact.Source, fact.Actor, fact.Created)
		if fact.Application != "" {
			fmt.Fprintf(&md, "\nApplication: %s\n", fact.Application)
		}
	}
	return exportEntry(z, "profile/evidence.md", md.String())
}

func exportEntry(z *zip.Writer, name, content string) error {
	w, err := z.Create(name)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, content)
	return err
}

// exportWithoutRecord writes every file of the folders under jobs/ that are no Application,
// which no other part of the export holds. Hidden files and links are left out, as elsewhere.
func (s *Store) exportWithoutRecord(ctx context.Context, z *zip.Writer, root *os.Root) error {
	folders, err := s.foldersWithoutRecord()
	if err != nil {
		return err
	}
	for _, folder := range folders {
		err := fs.WalkDir(root.FS(), folder, func(name string, entry fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case name != folder && (strings.HasPrefix(entry.Name(), ".") || strings.Contains(entry.Name(), "\\")):
				if entry.IsDir() {
					return fs.SkipDir
				}
			case entry.Type().IsRegular():
				return exportOriginal(ctx, z, root, name, entry)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Match only Rolecall file layouts. Never descend through symlinks and never
// pass a platform-specific separator through as part of a ZIP entry name.
func exportFiles(ctx context.Context, z *zip.Writer, root *os.Root, dir, pattern string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !fs.ValidPath(dir) || strings.Contains(dir, "\\") {
		return fmt.Errorf("cannot export folder %q", dir)
	}
	for i := range dir {
		if dir[i] != '/' {
			continue
		}
		if err := exportDirectory(root, dir[:i]); err != nil {
			return err
		}
	}
	if err := exportDirectory(root, dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	f, err := root.Open(dir)
	if err != nil {
		return err
	}
	entries, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		return err
	}
	part, remaining, _ := strings.Cut(pattern, "/")
	for _, entry := range entries {
		match, err := path.Match(part, strings.ToLower(entry.Name()))
		if err != nil {
			return err
		}
		if !match || strings.HasPrefix(entry.Name(), ".") || strings.Contains(entry.Name(), "\\") {
			continue
		}
		name := dir + "/" + entry.Name()
		switch {
		case entry.IsDir() && remaining != "":
			err = exportFiles(ctx, z, root, name, remaining)
		case entry.Type().IsRegular() && remaining == "":
			err = exportOriginal(ctx, z, root, name, entry)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func exportDirectory(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("cannot export linked or non-directory path %q", name)
	}
	return nil
}

func exportOriginal(ctx context.Context, z *zip.Writer, root *os.Root, name string, entry fs.DirEntry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	seen, err := entry.Info()
	if err != nil {
		return err
	}
	pinned(seen)
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(seen, info) {
		return fmt.Errorf("%s changed during export", name)
	}
	out, err := z.Create("documents/" + name)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, exportReader{ctx, f})
	return err
}

type exportReader struct {
	ctx context.Context
	io.Reader
}

func (r exportReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}
