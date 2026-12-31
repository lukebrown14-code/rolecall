package store

import (
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// What a client removes, or replaces where no version history holds it, is first kept in
// deleted_items, so that RestoreDeleted can put it back (ADR-0022). Rows are never removed.
//
// A Track, role family or Source is database rows, so its copy and its removal share one
// transaction. A CV and the general CV's attached file are files, which cannot share one.
// There the copy is committed first and the files are removed after, so a failure or a
// crash in between leaves the file, the copy or both, and never neither.
const deletedItemsSchema = `
CREATE TABLE IF NOT EXISTS deleted_items (
 id INTEGER PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind<>''),
 name TEXT NOT NULL,
 snapshot BLOB NOT NULL,
 actor TEXT NOT NULL,
 deleted_at TEXT NOT NULL
) STRICT;`

// createDeletedItems is the 2 → 3 step. It only adds a table: nothing already there changes.
func (s *Store) createDeletedItems(tx *sql.Tx) error {
	_, err := tx.Exec(deletedItemsSchema)
	return err
}

// The kinds of DeletedItem.
const (
	DeletedTrack  = "track"
	DeletedRole   = "role_family"
	DeletedCV     = "cv"
	DeletedCVFile = "cv_file"
	DeletedSource = "source"
)

// DeletedItem is one thing kept for RestoreDeleted. Name is the Track's name, the role
// family's ID, the CV's name, the attached file's name or the Source's name.
type DeletedItem struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Actor     string `json:"actor"`
	DeletedAt string `json:"deleted_at"`
}

var (
	// ErrItemChanged refuses a delete or restore when what is there is not what the caller read.
	ErrItemChanged = errors.New("changed since it was read")
	// ErrNoDeletedItem reports an ID that keeps nothing.
	ErrNoDeletedItem = errors.New("no deleted item has this ID")
	// ErrRestoreBlocked reports a restore that would overwrite something; the error wrapping
	// it says what.
	ErrRestoreBlocked = errors.New("cannot be restored")
)

// TrackInUseError refuses to delete a Track that Applications are on.
type TrackInUseError struct{ Applications int }

func (e *TrackInUseError) Error() string {
	return fmt.Sprintf("the Track is used by %d Applications", e.Applications)
}

// RevisionOf is the revision DeleteCV and RestoreDeleted expect for a file holding b.
func RevisionOf(b []byte) Revision { return revisionOf(b) }

// DeletedItems lists what RestoreDeleted can put back, newest first.
func (s *Store) DeletedItems() ([]DeletedItem, error) {
	if !s.Imported() {
		return nil, ErrNotImported
	}
	rows, err := s.db.Query("SELECT id,kind,name,actor,deleted_at FROM deleted_items ORDER BY id DESC")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []DeletedItem{}
	for rows.Next() {
		var i DeletedItem
		if err := rows.Scan(&i.ID, &i.Kind, &i.Name, &i.Actor, &i.DeletedAt); err != nil {
			return nil, err
		}
		items = append(items, i)
	}
	return items, rows.Err()
}

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

// keepDeleted saves snapshot for RestoreDeleted and returns its ID.
func (s *Store) keepDeleted(db execer, kind, name string, snapshot any) (int64, error) {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return 0, err
	}
	res, err := db.Exec("INSERT INTO deleted_items(kind,name,snapshot,actor,deleted_at) VALUES(?,?,?,?,?)",
		kind, name, data, s.versionActor(), time.Now().UTC().Format(time.RFC3339))
	if err != nil {
		return 0, fmt.Errorf("keep a copy before removing: %w", err)
	}
	return res.LastInsertId()
}

// RestoreDeleted puts back one DeletedItem. A Track or role family is refused while its
// name or ID is taken, as is a Source. For a CV or attached file, was is what is there now (RevisionOf the
// CV's text, or the attached file's Version), "" when nothing is; anything there is kept
// as a new DeletedItem first.
func (s *Store) RestoreDeleted(id int64, was string) (DeletedItem, error) {
	return writing(s, func(s *Store) (DeletedItem, error) { return s.restoreDeleted(id, was) })
}

func (s *Store) restoreDeleted(id int64, was string) (DeletedItem, error) {
	item := DeletedItem{ID: id}
	var data []byte
	err := s.db.QueryRow("SELECT kind,name,actor,deleted_at,snapshot FROM deleted_items WHERE id=?", id).
		Scan(&item.Kind, &item.Name, &item.Actor, &item.DeletedAt, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return item, ErrNoDeletedItem
	}
	if err != nil {
		return item, err
	}
	switch item.Kind {
	case DeletedTrack:
		return item, restoreRows(s, data, restoreTrack)
	case DeletedRole:
		return item, restoreRows(s, data, restoreRole)
	case DeletedCV:
		var kept cvSnapshot
		if err := json.Unmarshal(data, &kept); err != nil {
			return item, err
		}
		return item, s.restoreCV(id, item.Name, kept, Revision(was))
	case DeletedCVFile:
		var kept keptFile
		if err := json.Unmarshal(data, &kept); err != nil {
			return item, err
		}
		return item, s.restoreCVFile(kept, was)
	case DeletedSource:
		var kept keptSource
		if err := json.Unmarshal(data, &kept); err != nil {
			return item, err
		}
		return item, s.restoreSource(item.Name, kept)
	}
	return item, fmt.Errorf("%w: unknown kind %q", ErrRestoreBlocked, item.Kind)
}

// restoreRows runs restore with the snapshot data decoded, in one transaction.
func restoreRows[T any](s *Store, data []byte, restore func(*sql.Tx, T) error) error {
	var snapshot T
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := restore(tx, snapshot); err != nil {
		return err
	}
	return tx.Commit()
}

// trackSnapshot is every row that goes when a Track does. A new table that refers to
// tracks must be added here (TestEveryTableOfATrackIsKept).
type trackSnapshot struct {
	Name        string            `json:"name"`
	Position    int               `json:"position"`
	Revision    int64             `json:"revision"`
	Paused      bool              `json:"paused"`
	Positioning *TrackPositioning `json:"positioning,omitempty"`
	Preferences []keptPreference  `json:"preferences,omitempty"`
	Thresholds  *keptThresholds   `json:"thresholds,omitempty"`
	Skips       []SkippedAd       `json:"skips,omitempty"`
	Roles       []keptRole        `json:"roles,omitempty"`
}

type keptPreference struct {
	Category string  `json:"category"`
	Value    *string `json:"value"`
	Revision int64   `json:"revision"`
}

type keptThresholds struct {
	MinimumFit      *string `json:"minimum_fit"`
	MinimumInterest string  `json:"minimum_interest"`
	Revision        int64   `json:"revision"`
}

type keptRole struct {
	Track      string   `json:"track"`
	Position   int      `json:"position"`
	Attributes string   `json:"attributes"`
	Titles     []string `json:"titles"`
	// Catalogue is the role catalogue's own fields, which go with its last role.
	Catalogue string `json:"catalogue"`
}

// queried calls each for every row of query.
func queried(tx *sql.Tx, each func(*sql.Rows) error, query string, args ...any) error {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := each(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// readRoles reads the role families that where picks, in catalogue order.
func readRoles(tx *sql.Tx, where string, arg any) ([]keptRole, error) {
	var roles []keptRole
	err := queried(tx, func(rows *sql.Rows) error {
		var r keptRole
		var titles string
		if err := rows.Scan(&r.Track, &r.Position, &r.Attributes, &titles, &r.Catalogue); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(titles), &r.Titles); err != nil {
			return err
		}
		roles = append(roles, r)
		return nil
	}, `SELECT t.name, r.position, r.attributes,
 (SELECT json_group_array(title ORDER BY position) FROM role_aliases WHERE role_id=r.id),
 coalesce((SELECT metadata FROM role_catalogue),'{"version":1}')
 FROM target_roles r JOIN tracks t ON t.id=r.track_id WHERE `+where+` ORDER BY r.position`, arg)
	return roles, err
}

func readTrack(tx *sql.Tx, name string) (id int64, t trackSnapshot, err error) {
	t.Name = name
	if err = tx.QueryRow(`SELECT id, position, revision,
 EXISTS(SELECT 1 FROM paused_tracks WHERE track_id=tracks.id) FROM tracks WHERE name=?`, name).
		Scan(&id, &t.Position, &t.Revision, &t.Paused); err != nil {
		return id, t, err
	}
	var p TrackPositioning
	err = tx.QueryRow("SELECT emphasis,tone,restrictions,revision FROM track_positioning WHERE track_id=?", id).
		Scan(&p.Emphasis, &p.Tone, &p.Restrictions, &p.Revision)
	switch {
	case err == nil:
		t.Positioning = &p
	case !errors.Is(err, sql.ErrNoRows):
		return id, t, err
	}
	var th keptThresholds
	err = tx.QueryRow("SELECT minimum_fit,minimum_interest,revision FROM discovery_thresholds WHERE track_id=?", id).
		Scan(&th.MinimumFit, &th.MinimumInterest, &th.Revision)
	switch {
	case err == nil:
		t.Thresholds = &th
	case !errors.Is(err, sql.ErrNoRows):
		return id, t, err
	}
	if err = queried(tx, func(rows *sql.Rows) error {
		var v keptPreference
		if err := rows.Scan(&v.Category, &v.Value, &v.Revision); err != nil {
			return err
		}
		t.Preferences = append(t.Preferences, v)
		return nil
	}, "SELECT category,value,revision FROM search_preferences WHERE track_id=? ORDER BY category", id); err != nil {
		return id, t, err
	}
	if err = queried(tx, func(rows *sql.Rows) error {
		var v SkippedAd
		if err := v.scan(rows); err != nil {
			return err
		}
		t.Skips = append(t.Skips, v)
		return nil
	}, "SELECT "+skipColumns+" FROM skipped_ads WHERE track_id=? ORDER BY ad_key", id); err != nil {
		return id, t, err
	}
	t.Roles, err = readRoles(tx, "r.track_id=?", id)
	return id, t, err
}

func (t trackSnapshot) revision() (Revision, error) {
	data, err := json.Marshal(t)
	return revisionOf(data), err
}

// TrackRevision names all that DeleteTrack would remove, for it to check. A Track that is
// not there is sql.ErrNoRows.
func (s *Store) TrackRevision(name string) (Revision, error) {
	if !s.Imported() {
		return "", ErrNotImported
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	_, t, err := readTrack(tx, name)
	if err != nil {
		return "", err
	}
	return t.revision()
}

// DeleteTrack removes a Track with its role families, positioning, pause state, search
// preferences and remembered skips, keeping all of it. A Track that any Application is on
// is refused.
func (s *Store) DeleteTrack(name string, was Revision) (int64, error) {
	return writing(s, func(s *Store) (int64, error) {
		tx, err := s.db.Begin()
		if err != nil {
			return 0, err
		}
		defer func() { _ = tx.Rollback() }()
		id, t, err := readTrack(tx, name)
		if err != nil {
			return 0, err
		}
		var used int
		if err := tx.QueryRow("SELECT count(*) FROM applications WHERE track_id=?", id).Scan(&used); err != nil {
			return 0, err
		}
		if used > 0 {
			return 0, &TrackInUseError{Applications: used}
		}
		if now, err := t.revision(); err != nil || now != was {
			return 0, errors.Join(err, ErrItemChanged)
		}
		item, err := s.keepDeleted(tx, DeletedTrack, name, t)
		if err != nil {
			return 0, err
		}
		if len(t.Roles) > 0 {
			if err := removeRoles(tx, "track_id=?", id); err != nil {
				return 0, err
			}
		}
		// The rest of the Track's rows go with it (ON DELETE CASCADE).
		if _, err := tx.Exec("DELETE FROM tracks WHERE id=?", id); err != nil {
			return 0, err
		}
		if err := movePositions(tx, "tracks", t.Position+1, -1); err != nil {
			return 0, err
		}
		return item, tx.Commit()
	})
}

// movePositions adds by to every position of table at or past from. It goes by way of
// positions far past any in use, as two rows may never share one.
func movePositions(tx *sql.Tx, table string, from, by int) error {
	const far = 1 << 30
	if _, err := tx.Exec("UPDATE "+table+" SET position=position+? WHERE position>=?", far, from); err != nil {
		return err
	}
	_, err := tx.Exec("UPDATE "+table+" SET position=position+? WHERE position>=?", by-far, far)
	return err
}

// removeRoles deletes the role families that where picks, and the catalogue with its last
// role, as an empty catalogue stops a Sweep.
func removeRoles(tx *sql.Tx, where string, arg any) error {
	if _, err := tx.Exec("DELETE FROM role_aliases WHERE role_id IN (SELECT id FROM target_roles WHERE "+where+")", arg); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM target_roles WHERE "+where, arg); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM role_catalogue WHERE NOT EXISTS(SELECT 1 FROM target_roles)")
	return err
}

func restoreTrack(tx *sql.Tx, t trackSnapshot) error {
	names, err := settingsTracks(tx)
	if err != nil {
		return err
	}
	if err := ValidTrackName(t.Name, names); err != nil {
		return fmt.Errorf("%w: %s", ErrRestoreBlocked, err)
	}
	position := min(t.Position, len(names))
	if err := movePositions(tx, "tracks", position, 1); err != nil {
		return err
	}
	var id int64
	if err := tx.QueryRow("INSERT INTO tracks(id,name,position,revision) VALUES("+newTrackID+",?,?,?) RETURNING id",
		t.Name, position, t.Revision+1).Scan(&id); err != nil {
		return err
	}
	// The settings list Tracks only while they hold a tracks preference.
	if _, err := tx.Exec("INSERT INTO preferences VALUES('tracks','[]') ON CONFLICT DO NOTHING"); err != nil {
		return err
	}
	if t.Paused {
		if _, err := tx.Exec("INSERT INTO paused_tracks(track_id) VALUES(?)", id); err != nil {
			return err
		}
	}
	if p := t.Positioning; p != nil {
		if _, err := tx.Exec("INSERT INTO track_positioning VALUES(?,?,?,?,?)", id, p.Emphasis, p.Tone, p.Restrictions, p.Revision); err != nil {
			return err
		}
	}
	if th := t.Thresholds; th != nil {
		if _, err := tx.Exec("INSERT INTO discovery_thresholds(track_id,minimum_fit,minimum_interest,revision) VALUES(?,?,?,?)",
			id, th.MinimumFit, th.MinimumInterest, th.Revision); err != nil {
			return err
		}
	}
	for _, v := range t.Preferences {
		if _, err := tx.Exec("INSERT INTO search_preferences(track_id,category,value,revision) VALUES(?,?,?,?)", id, v.Category, v.Value, v.Revision); err != nil {
			return err
		}
	}
	if err := restoreSkips(tx, id, t.Skips); err != nil {
		return err
	}
	for _, r := range t.Roles {
		if err := restoreRole(tx, r); err != nil {
			return err
		}
	}
	return nil
}

// Both Undo and Restore can bring back a Track after another Track saved
// one of its ads. Compare posting keys, falling back to company and title
// only when neither side has a posting URL. Skips retain no ad text.
func restoreSkips(tx *sql.Tx, id int64, skips []SkippedAd) error {
	if len(skips) == 0 {
		return nil
	}
	saved := map[string]bool{}
	err := queried(tx, func(rows *sql.Rows) error {
		var address, company, title string
		if err := rows.Scan(&address, &company, &title); err != nil {
			return err
		}
		saved[skipKey(address, company, title, "")] = true
		return nil
	}, "SELECT coalesce(url,''),company,title FROM applications")
	if err != nil {
		return err
	}
	for _, v := range skips {
		if saved[v.AdKey] || (v.Title != "" && saved[skipKey(v.URL, v.Company, v.Title, "")]) {
			continue
		}
		if _, err := tx.Exec("INSERT INTO skipped_ads(track_id,"+skipColumns+") VALUES(?,?,?,?,?,?,?,?)", id, v.AdKey, v.Reason, v.Title, v.Company, v.URL, v.Date, v.PreferencesRevision); err != nil {
			return err
		}
	}
	return nil
}

// DeleteTargetRole removes the role family with this ID, keeping it. was is its Revision.
func (s *Store) DeleteTargetRole(roleID string, was Revision) (int64, error) {
	return writing(s, func(s *Store) (int64, error) {
		tx, err := s.db.Begin()
		if err != nil {
			return 0, err
		}
		defer func() { _ = tx.Rollback() }()
		var current []byte
		err = tx.QueryRow(`SELECT `+storedRoleJSON+` FROM target_roles r
 JOIN tracks t ON t.id=r.track_id WHERE r.legacy_id=?`, roleID).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrRoleNotFound
		}
		if err != nil {
			return 0, err
		}
		if revisionOf(current) != was {
			return 0, ErrRoleChanged
		}
		roles, err := readRoles(tx, "r.legacy_id=?", roleID)
		if err != nil {
			return 0, err
		}
		item, err := s.keepDeleted(tx, DeletedRole, roleID, roles[0])
		if err != nil {
			return 0, err
		}
		if err := removeRoles(tx, "legacy_id=?", roleID); err != nil {
			return 0, err
		}
		return item, tx.Commit()
	})
}

func restoreRole(tx *sql.Tx, r keptRole) error {
	var trackID int64
	err := tx.QueryRow("SELECT id FROM tracks WHERE name=?", r.Track).Scan(&trackID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: its Track %s is not there; restore or create the Track first", ErrRestoreBlocked, r.Track)
	}
	if err != nil {
		return err
	}
	var taken bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM target_roles WHERE legacy_id=json_extract(?,'$.id'))", r.Attributes).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("%w: a role family with its ID is already there", ErrRestoreBlocked)
	}
	// A catalogue made anew since the last role went holds only its version.
	if _, err := tx.Exec(`INSERT INTO role_catalogue VALUES(1,?) ON CONFLICT(id) DO UPDATE SET metadata=excluded.metadata
 WHERE metadata='{"version":1}'`, r.Catalogue); err != nil {
		return err
	}
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM target_roles WHERE position=?)", r.Position).Scan(&taken); err != nil {
		return err
	}
	if taken {
		if err := movePositions(tx, "target_roles", r.Position, 1); err != nil {
			return err
		}
	}
	var id int64
	if err := tx.QueryRow("INSERT INTO target_roles(track_id,position,attributes) VALUES(?,?,?) RETURNING id",
		trackID, r.Position, r.Attributes).Scan(&id); err != nil {
		return err
	}
	for i, title := range r.Titles {
		if _, err := tx.Exec("INSERT INTO role_aliases VALUES(?,?,?)", id, i, title); err != nil {
			return err
		}
	}
	return nil
}

// keptFile is one file as it was: its name, its time in Unix nanoseconds and its bytes.
type keptFile struct {
	Name string `json:"name"`
	At   int64  `json:"at"`
	Data []byte `json:"data"`
}

func (f keptFile) same(g keptFile) bool {
	return f.Name == g.Name && f.At == g.At && bytes.Equal(f.Data, g.Data)
}

// cvSnapshot is a CV's text and what was built from it in cv/out/<name>/.
type cvSnapshot struct {
	Text  keptFile   `json:"text"`
	Built []keptFile `json:"built,omitempty"`
}

func readKept(path string) (keptFile, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return keptFile{}, err
	}
	data, err := readRegular(path)
	return keptFile{Name: filepath.Base(path), At: info.ModTime().UnixNano(), Data: data}, err
}

// builtName reports a file build_cv leaves in cv/out/<name>/.
func builtName(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return name == filepath.Base(name) && !strings.HasPrefix(name, ".") && (ext == pdfExt || ext == docxExt)
}

// cvPath is where cv/<name>.md is, refusing a name that is no CV's or that the disk
// spells otherwise. With files nil a missing cv/ satisfies os.IsNotExist.
func (s *Store) cvPath(name string, files FileSystem) (string, error) {
	if !cvName.MatchString(name) {
		return "", fmt.Errorf("invalid CV name %q", name)
	}
	dir, err := realDir(s.root, files, cvDir)
	if err != nil {
		return "", err
	}
	if err := s.CheckCVSpelling(name); err != nil {
		return "", err
	}
	return filepath.Join(dir, name+documentExt), nil
}

// keepReplacedCV keeps cv/<name>.md before data replaces it, and returns what it kept, or
// nil when there is nothing to keep.
func (s *Store) keepReplacedCV(name, path string, data []byte) ([]byte, error) {
	text, err := readKept(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if bytes.Equal(text.Data, data) {
		return nil, nil
	}
	if s.keepsPrevious {
		if err := s.keepOlderCV(name, path); err != nil {
			return nil, err
		}
	}
	if _, err = s.keepDeleted(s.db, DeletedCV, name, cvSnapshot{Text: text}); err != nil {
		return nil, err
	}
	return text.Data, s.confirmRecords()
}

// keepOlderCV keeps the copy of a CV in .previous/, which this change will replace, unless it is
// kept already: a release from before deleted_items made that copy only.
func (s *Store) keepOlderCV(name, path string) error {
	older := filepath.Join(filepath.Dir(path), previousDir, filepath.Base(path))
	if err := s.unlinked(older); err != nil {
		return err
	}
	text, err := readKept(older)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || len(text.Data) == 0 {
		return err
	}
	var known bool
	// A []byte is base64 in the snapshot's JSON.
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM deleted_items WHERE kind=? AND name=? AND json_extract(CAST(snapshot AS TEXT),'$.text.data')=?)",
		DeletedCV, name, base64.StdEncoding.EncodeToString(text.Data)).Scan(&known)
	if err != nil || known {
		return err
	}
	_, err = s.keepDeleted(s.db, DeletedCV, name, cvSnapshot{Text: text})
	return err
}

// removeKept removes the file at path only while it still holds what was kept, and where says that
// it is.
func (s *Store) removeKept(path string, kept []byte, where string) error {
	now, err := readRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !bytes.Equal(now, kept) {
		return &os.PathError{Op: opWrite, Path: path, Err: ErrReplacedChanged}
	}
	if err := s.takeAway(path, where, holding(kept), nil); err != nil {
		return err
	}
	return s.confirmDeleted(path, where)
}

// DeleteCV removes cv/<name>.md and what was built from it, keeping all of it. was is the
// RevisionOf the CV's file.
func (s *Store) DeleteCV(name string, was Revision) (int64, error) {
	return writing(s, func(s *Store) (int64, error) {
		path, err := s.cvPath(name, nil)
		if err != nil {
			return 0, err
		}
		var kept cvSnapshot
		if kept.Text, err = readKept(path); err != nil {
			return 0, err
		}
		if revisionOf(kept.Text.Data) != was {
			return 0, ErrItemChanged
		}
		out, err := realDir(s.root, nil, cvDir, outDir, name)
		var entries []os.DirEntry
		if err == nil {
			entries, err = os.ReadDir(out)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return 0, err
		}
		for _, entry := range entries {
			if entry.Type().IsRegular() && builtName(entry.Name()) {
				built, err := readKept(filepath.Join(out, entry.Name()))
				if err != nil {
					return 0, err
				}
				kept.Built = append(kept.Built, built)
			}
		}
		item, err := s.keepCV(name, kept)
		if err != nil {
			return 0, err
		}
		if err := s.confirmRecords(); err != nil {
			return 0, err
		}
		where := fmt.Sprintf("deleted item %d, which an AI client can restore", item)
		var gone, unconfirmed []string
		var cause error
		// The CV goes last, so it stays listed, and can be deleted again, if a removal fails.
		remove := func(path string, data []byte) error {
			err := s.removeKept(path, data, where)
			if err != nil && !Made(err) {
				if len(gone) > 0 {
					err = partlyDeleted(gone, filepath.Base(path), where, "Read the CV again, then delete it again", err)
				}
				return err
			}
			gone = append(gone, filepath.Base(path))
			if err != nil {
				unconfirmed, cause = append(unconfirmed, filepath.Base(path)), err
			}
			return nil
		}
		for _, built := range kept.Built {
			if err := remove(filepath.Join(out, built.Name), built.Data); err != nil {
				return item, err
			}
		}
		if err := remove(path, kept.Text.Data); err != nil {
			return item, err
		}
		if cause != nil {
			return item, &UnfinishedError{Deleted: strings.Join(unconfirmed, " and "), Kept: where, Cause: cause}
		}
		return item, nil
	})
}

// keepCV keeps a CV that is about to be deleted and returns its item. A deletion that stopped part
// way has kept all of it already: that item is used again, as a new one would lack what has gone.
func (s *Store) keepCV(name string, now cvSnapshot) (int64, error) {
	var id int64
	var data []byte
	err := s.db.QueryRow("SELECT id,snapshot FROM deleted_items WHERE kind=? AND name=? ORDER BY id DESC LIMIT 1", DeletedCV, name).Scan(&id, &data)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if err == nil {
		var last cvSnapshot
		if err := json.Unmarshal(data, &last); err != nil {
			return 0, err
		}
		has := func(b keptFile) bool { return slices.ContainsFunc(last.Built, b.same) }
		if last.Text.same(now.Text) && !slices.ContainsFunc(now.Built, func(b keptFile) bool { return !has(b) }) {
			return id, nil
		}
	}
	return s.keepDeleted(s.db, DeletedCV, name, now)
}

func (s *Store) restoreCV(id int64, name string, kept cvSnapshot, was Revision) error {
	path, err := s.cvPath(name, s.fs())
	if err != nil {
		return err
	}
	current, err := readIfPresent(path)
	if err != nil {
		return err
	}
	if revisionOf(current) != was {
		return ErrItemChanged
	}
	unchanged := current == nil || bytes.Equal(current, kept.Text.Data)
	var before *earlierFile
	if !unchanged {
		if _, err := s.keepReplacedCV(name, path, kept.Text.Data); err != nil {
			return err
		}
		if before, err = readEarlier(path); err != nil {
			return err
		}
	}
	restoresBuilt := unchanged && len(kept.Built) > 0
	var out string
	if slices.ContainsFunc(kept.Built, func(b keptFile) bool { return !builtName(b.Name) }) {
		return fmt.Errorf("%w: unexpected built file name", ErrRestoreBlocked)
	}
	if restoresBuilt {
		// Checked before the text is written, so that a refused folder restores nothing.
		if out, err = realDir(s.root, s.fs(), cvDir, outDir, name); err != nil {
			return err
		}
	}
	if current == nil || !unchanged {
		// Over other text the file gets the time now, so that what was built from that
		// text shows as stale.
		err = s.exchange(path, kept.Text.Data, privateFileMode, before, keptDeleted, func(temp string) error {
			now, err := readIfPresent(path)
			if err == nil && revisionOf(now) != was {
				err = ErrItemChanged
			}
			if err == nil && current == nil {
				err = dateFile(temp, time.Unix(0, kept.Text.At))
			}
			return err
		})
	} else {
		err = s.alreadySaved(path, keptDeleted)
	}
	if err != nil && !Made(err) {
		return err
	}
	var r cvRestore
	r.placed(filepath.Base(path), err)
	if restoresBuilt {
		s.restoreBuilt(out, kept.Built, &r)
	}
	return r.result(filepath.Base(path), id, !unchanged)
}

// cvRestore is what became of each file of a deleted CV that was to be put back.
type cvRestore struct {
	back        []string
	unconfirmed []string // back, but the disk did not confirm it
	other       []string // left alone, as a file with something else has its name
	blocked     []string // a link or a folder has its name
	missing     []string // the disk did not save it
	unread      []string // a file has its name, but cannot be read and so compared
	changed     []string // another program changed it again before the disk refused to confirm it
	saved       string   // where the text is that another program saved at the same moment
	cause       error
}

// placed notes a file that is in its place, with the UnfinishedError it gave, if any.
func (r *cvRestore) placed(name string, err error) {
	if left, ok := errors.AsType[*UnfinishedError](err); ok && left.Other != "" {
		r.saved, r.cause = left.Other, err
	}
	if err == nil || keptBoth(err) {
		r.back = append(r.back, name)
		return
	}
	if left, ok := errors.AsType[*UnfinishedError](err); ok && left.laterSave {
		r.changed, r.cause = append(r.changed, name), err
		return
	}
	r.unconfirmed, r.cause = append(r.unconfirmed, name), err
}

// result is nil when every file is back and confirmed. text is the CV's own file, back from the
// item id, over other text when replaced is set.
func (r *cvRestore) result(text string, id int64, replaced bool) error {
	if len(r.unconfirmed)+len(r.changed)+len(r.other)+len(r.blocked)+len(r.missing)+len(r.unread) == 0 && r.saved == "" {
		return nil
	}
	var say []string
	for _, part := range []struct {
		what  string
		names []string
	}{
		{"Back: ", r.back},
		{"Back, but the disk did not confirm it, so a power cut may undo it: ", r.unconfirmed},
		{"Not back, because another program changed or deleted it just after Rolecall saved it: ", r.changed},
		{"Not put back, because another file is there, such as a newer build: ", r.other},
		{"Not put back, because a link or a folder has its place: ", r.blocked},
		{"Not back, because the disk did not save it: ", r.missing},
		{"There, but it could not be read: ", r.unread},
	} {
		if len(part.names) > 0 {
			say = append(say, part.what+strings.Join(part.names, ", "))
		}
	}
	say = append(say, fmt.Sprintf("Deleted item %d still has all of it", id))
	if r.saved != "" {
		say = append(say, "Another program had saved "+text+" at the same moment, and that version is in "+r.saved)
	}
	if replaced {
		say = append(say, "The text that was there is in "+keptDeleted)
	}
	next := ""
	if len(r.missing) > 0 {
		next = "Check the disk. "
	}
	if len(r.blocked) > 0 {
		next += "Move away what has the place of " + strings.Join(r.blocked, ", ") + ". "
	}
	if len(r.unread) > 0 {
		next += "Make " + strings.Join(r.unread, ", ") + " readable. "
	}
	if len(r.changed) > 0 {
		next += "Look at " + strings.Join(r.changed, ", ") + " first. "
	}
	if next != "" {
		next += fmt.Sprintf("Then read the CV again and restore item %d once more, with the revision the CV has now", id)
	}
	return &UnfinishedError{InUse: text, Kept: keptDeleted, Detail: strings.Join(say, ". "), Next: next, Cause: r.cause}
}

// restoreBuilt puts back what had been built from a CV in the folder out, and notes in r what
// became of each file.
func (s *Store) restoreBuilt(out string, files []keptFile, r *cvRestore) {
	for _, built := range files {
		target := filepath.Join(out, built.Name)
		info, err := os.Lstat(target)
		if errors.Is(err, os.ErrNotExist) {
			err = s.exchange(target, built.Data, privateFileMode, nil, keptDeleted, func(temp string) error {
				return dateFile(temp, time.Unix(0, built.At))
			})
			if err == nil || Made(err) {
				r.placed(built.Name, err)
				continue
			}
			if errors.Is(err, ErrReplacedChanged) {
				info, err = os.Lstat(target) // another program has just made it
			}
		}
		if err != nil {
			r.missing, r.cause = append(r.missing, built.Name), err
			continue
		}
		if !info.Mode().IsRegular() {
			r.blocked = append(r.blocked, built.Name)
			continue
		}
		now, err := readRegular(target)
		if err != nil {
			r.unread, r.cause = append(r.unread, built.Name), err
			continue
		}
		if !bytes.Equal(now, built.Data) {
			r.other = append(r.other, built.Name)
			continue
		}
		// An earlier try may have left it, unconfirmed.
		r.placed(built.Name, s.confirm(target))
	}
}

// keepCVFiles keeps every file in the general CV's Slot, confirmed, once it holds what was read
// there, and returns them, newest first, with their folder and the newest's ID.
func (s *Store) keepCVFiles(was string) (held []*Attached, dir string, item int64, err error) {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	held, dir, err = s.settled(CVSlot())
	if err != nil {
		return nil, "", 0, err
	}
	if newest(held).Version() != was {
		return nil, "", 0, ErrAttachedChanged
	}
	// More than one is what a crash left. Each is kept, the one that counts last, so that
	// its ID is the newest.
	for _, a := range slices.Backward(held) {
		u, err := readBack(dir, a)
		if err != nil {
			return nil, "", 0, err
		}
		if item, err = s.keepDeleted(s.db, DeletedCVFile, u.name, keptFile{Name: u.name, At: u.at.UnixNano(), Data: u.data}); err != nil {
			return nil, "", 0, err
		}
	}
	return held, dir, item, s.confirmRecords()
}

// AttachCVFile is Attach for the general CV, keeping the file it replaces as a
// DeletedItem, whose ID it returns, 0 when the Slot was empty.
func (s *Store) AttachCVFile(u Upload, was string) (now *Attached, item int64, err error) {
	err = s.exclusively(func(s *Store) error {
		copied, _, kept, err := s.keepCVFiles(was)
		if err != nil {
			return err
		}
		item = kept
		_, now, err = s.attach(CVSlot(), u, was, copied)
		return err
	})
	return now, item, err
}

// RemoveCVFile is RemoveAttached for the general CV, keeping the file as a DeletedItem.
func (s *Store) RemoveCVFile(was string) (int64, error) {
	return writing(s, func(s *Store) (int64, error) {
		held, dir, item, err := s.keepCVFiles(was)
		if err != nil {
			return 0, err
		}
		if len(held) == 0 {
			return 0, os.ErrNotExist
		}
		s.attachMu.Lock()
		defer s.attachMu.Unlock()
		if gone, err := s.clear(dir, held, nil); err != nil {
			if len(gone) > 0 {
				err = partlyDeleted(gone, held[0].Name, keptDeleted, removeAgain, err)
			}
			return 0, err
		}
		return item, s.confirmDeleted(filepath.Join(dir, held[0].Name), keptDeleted)
	})
}

func (s *Store) restoreCVFile(kept keptFile, was string) error {
	if err := checkAttachedName(kept.Name); err != nil {
		return err
	}
	copied, _, _, err := s.keepCVFiles(was)
	if err != nil {
		return err
	}
	_, _, err = s.attach(CVSlot(), Upload{name: kept.Name, data: kept.Data, at: time.Unix(0, kept.At)}, was, copied)
	return err
}
