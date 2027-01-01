package store

import (
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// sentManifest is the record, written inside sent/, of what the copy holds.
const sentManifest = "manifest.yml"

const (
	keyApplicationID = "application_id"
	keyAttempt       = "attempt"
)

// sentCopy is one file frozen into sent/, by its path there.
type sentCopy struct {
	path  string
	bytes int
}

// writeManifest writes dir's manifest.yml: when the Application was sent and where, the
// employer's reference when known, the salary the Owner gave (SCHEMA.md) and the files
// copied with their sizes. A value that is not known has no line.
func (s *Store) writeManifest(folder, dir string, at time.Time, applicationID string, copies []sentCopy) error {
	text, err := s.manifestText(folder, at, applicationID, "", copies)
	if err != nil {
		return err
	}
	return s.writePreservingMode(filepath.Join(dir, sentManifest), text, privateFileMode)
}

// manifestText is what writeManifest writes. attempt is the browser submission the Owner
// finished themselves, or "".
func (s *Store) manifestText(folder string, at time.Time, applicationID, attempt string, copies []sentCopy) ([]byte, error) {
	a, err := s.readApplicationFile(folder)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	line := func(key, value string) {
		if value != "" {
			b.WriteString(key + ": " + value + "\n")
		}
	}
	text := func(key, value string) {
		if value != "" {
			line(key, quoteScalar(value))
		}
	}
	line("schema", "1")
	line("at", at.UTC().Format(time.RFC3339))
	text("url", a.URL)
	text(keySource, a.Source)
	text(keyApplicationID, applicationID)
	text(keyAttempt, attempt)
	if a.SalaryExpected != nil {
		line(keySalaryExpected, strconv.FormatFloat(*a.SalaryExpected, 'f', -1, 64))
	}
	line(keySalaryBasis, a.SalaryBasis)
	text(keySalaryStatedAs, a.SalaryStatedAs)
	if len(copies) == 0 {
		line("files", "[]")
	} else {
		b.WriteString("files:\n")
		for _, c := range copies {
			b.WriteString("  - {path: " + quoteScalar(filepath.ToSlash(c.path)) + ", bytes: " + strconv.Itoa(c.bytes) + "}\n")
		}
	}
	return []byte(b.String()), nil
}
