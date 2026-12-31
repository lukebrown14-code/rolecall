package store

// When each Source was last read, and which ones the Owner has confirmed (SCHEMA.md →
// Source trust). Both are preferences, so backups carry them, but neither is a setting:
// sqliteWorkspace leaves them out, so no settings read, revision, history, write or restore
// sees them.

import (
	"cmp"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	// sourceConfirmationsKey holds the Owner's confirmations by Source name. It is the
	// Owner's alone, as trustedLinksKey is: no MCP tool writes it.
	sourceConfirmationsKey = "source_confirmations"
	// sourceReadsKey holds how each board of an api Source was last read, which only a
	// Sweep writes.
	sourceReadsKey = "source_reads"
)

// ErrConfirmNotOwner refuses a change to a Source's confirmation from anyone but the Owner.
var ErrConfirmNotOwner = errors.New("only the Owner can confirm a job board, in Rolecall")

// ErrNotConfirmable refuses to confirm a Source that Rolecall reads itself, or one that has
// changed since the search that was compared.
var ErrNotConfirmable = errors.New("this job board has changed since that search, so it cannot be confirmed from it")

// SourceConfirmation is the Owner saying that a hand search of a Source matched the site.
type SourceConfirmation struct {
	// On is the local day they confirmed it, YYYY-MM-DD.
	On string `json:"on"`
	// Address is the AddressKey the Source had.
	Address string `json:"address"`
	// SettingsVersion is the newest settings version there was, so later ones can be searched
	// for a change of address.
	SettingsVersion int64 `json:"settings_version"`
	// Changed reports that the Source has had another address since, even if it is back.
	Changed bool `json:"-"`
	// ChangedAt is when it took the address it has now, to the second; zero when unchanged.
	ChangedAt time.Time `json:"-"`
}

// AddressKey stands for where and how a Source is searched: its type, address and search
// link. A confirmation holds only while it stays the same.
func (src RegistrySource) AddressKey() string { return addressKey(src.Type, src.URL, src.SearchURL) }

func addressKey(kind, url, searchURL string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + url + "\x00" + searchURL))
	return hex.EncodeToString(sum[:8])
}

func (e sourceEntry) addressKey() string {
	kind, _ := jsonText(e.fields[keySourceType])
	url, _ := jsonText(e.fields[keySourceURL])
	searchURL, _ := jsonText(e.fields["search_url"])
	return addressKey(kind, url, searchURL)
}

// SourceNameKey is a Source name as two are compared.
func SourceNameKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// SourceConfirmations are the Owner's confirmations by SourceNameKey. A stored value that
// cannot be read confirms nothing.
func (s *Store) SourceConfirmations() (map[string]SourceConfirmation, error) {
	out := map[string]SourceConfirmation{}
	if !s.Imported() {
		return out, nil
	}
	err := s.inTx(func(s *Store) error {
		if err := readHidden(s.tx, sourceConfirmationsKey, &out); err != nil || len(out) == 0 {
			return err
		}
		history, err := settingHistory(s.tx)
		if err != nil {
			return err
		}
		now := map[string]string{} // the address each had at the version reached
		for _, v := range history {
			if v.Key != settingSources {
				continue
			}
			for _, entry := range sourceEntries(v.Value) {
				key := SourceNameKey(entry.name)
				c, ok := out[key]
				address := entry.addressKey()
				if !ok || v.Version <= c.SettingsVersion || address == cmp.Or(now[key], c.Address) {
					continue
				}
				now[key], c.Changed = address, true
				c.ChangedAt, _ = time.Parse(time.RFC3339, v.At)
				out[key] = c
			}
		}
		return nil
	})
	return out, err
}

// ConfirmSource records that the Owner compared a search of the hand-search Source src with
// the site, on the day of now, and it matched. src must still be as it was read. Only the
// Owner's Store may call it: a Store from AsHarness or KeepingPrevious, which clients write
// through, is refused.
func (s *Store) ConfirmSource(src RegistrySource, now time.Time) error {
	if src.Type == SourceAPI {
		return ErrNotConfirmable
	}
	return s.changeConfirmations(func(tx *Store, all map[string]SourceConfirmation) error {
		w, err := sqliteWorkspace(tx.tx, tx.root)
		if err != nil {
			return err
		}
		if tx.workspaceChanged(w) {
			return ErrWorkspaceChanged
		}
		key := SourceNameKey(src.Name)
		for _, entry := range sourceEntries(w.Values[settingSources]) {
			if SourceNameKey(entry.name) == key && entry.addressKey() != src.AddressKey() {
				return ErrNotConfirmable
			}
		}
		history, err := settingHistory(tx.tx)
		if err != nil {
			return err
		}
		c := SourceConfirmation{On: now.Format(time.DateOnly), Address: src.AddressKey()}
		if len(history) > 0 {
			c.SettingsVersion = history[len(history)-1].Version
		}
		all[key] = c
		return nil
	})
}

// UnconfirmSource takes back the Owner's confirmation of the Source called name, if it has
// one. Like ConfirmSource it is the Owner's alone.
func (s *Store) UnconfirmSource(name string) error {
	return s.changeConfirmations(func(_ *Store, all map[string]SourceConfirmation) error {
		delete(all, SourceNameKey(name))
		return nil
	})
}

func (s *Store) changeConfirmations(change func(*Store, map[string]SourceConfirmation) error) error {
	if s.versionActor() != actorOwner {
		return ErrConfirmNotOwner
	}
	if !s.Imported() {
		return ErrNotImported
	}
	return s.exclusively(func(s *Store) error {
		return s.inTx(func(s *Store) error {
			all := map[string]SourceConfirmation{}
			if err := readHidden(s.tx, sourceConfirmationsKey, &all); err != nil {
				return err
			}
			if err := change(s, all); err != nil {
				return err
			}
			return writeHidden(s.tx, sourceConfirmationsKey, all)
		})
	})
}

// BoardRead is how a Sweep last read one board of an api Source.
type BoardRead struct {
	// At is when it was last read, whatever came of it.
	At time.Time `json:"at"`
	// Problem says why that read failed or fell short; "" when it did neither.
	Problem string `json:"problem,omitempty"`
	// SucceededAt is when all of it was last read, and Found how many of its roles
	// then passed the Owner's rules. A zero time is never.
	SucceededAt time.Time `json:"succeeded_at,omitzero"`
	Found       int       `json:"found"`
}

// BoardReads are the boards Sweeps have read, by Platform and then target. A stored value
// that cannot be read holds none.
func (s *Store) BoardReads() (map[string]map[string]BoardRead, error) {
	out := map[string]map[string]BoardRead{}
	if !s.Imported() {
		return out, nil
	}
	err := s.inTx(func(s *Store) error { return readHidden(s.tx, sourceReadsKey, &out) })
	return out, err
}

// RecordBoardReads adds what a Sweep read. A failed read, which has no SucceededAt, keeps the
// last successful one's date and count, as does one that left jobs out.
func (s *Store) RecordBoardReads(reads map[string]map[string]BoardRead) error {
	if !s.Imported() {
		return ErrNotImported
	}
	return s.exclusively(func(s *Store) error {
		return s.inTx(func(s *Store) error {
			all := map[string]map[string]BoardRead{}
			if err := readHidden(s.tx, sourceReadsKey, &all); err != nil {
				return err
			}
			for platform, targets := range reads {
				for target, read := range targets {
					if read.SucceededAt.IsZero() {
						was := all[platform][target]
						read.SucceededAt, read.Found = was.SucceededAt, was.Found
					}
					if all[platform] == nil {
						all[platform] = map[string]BoardRead{}
					}
					all[platform][target] = read
				}
			}
			return writeHidden(s.tx, sourceReadsKey, all)
		})
	})
}

// readHidden reads a preference that is not a setting into out, a pointer to a map, which it
// leaves empty when there is none or it cannot be read.
func readHidden[T any](tx *sql.Tx, key string, out *map[string]T) error {
	var raw []byte
	switch err := tx.QueryRow("SELECT value FROM preferences WHERE name=?", key).Scan(&raw); {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	}
	var held map[string]T
	if json.Unmarshal(raw, &held) == nil && held != nil {
		*out = held
	}
	return nil
}

func writeHidden(tx *sql.Tx, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO preferences VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", key, string(raw))
	return err
}
