package mcp_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Without a swap a file has no name for a moment while Rolecall replaces it. A client that reads it then
// is given it, and not told that it is missing.
func TestAReadDuringAReplacementFindsTheFile(t *testing.T) {
	t.Parallel()
	session, s, _ := brokenSession(t)
	folder := filepath.Join(s.Root(), "jobs", "SWE", "fern")
	for _, c := range []struct {
		path, tool string
		args       map[string]any
	}{
		{filepath.Join(folder, "notes.md"), "read_application_file", map[string]any{"id": "SWE/fern", "file": "notes"}},
		{filepath.Join(folder, "resume.md"), "read_application_file", map[string]any{"id": "SWE/fern", "file": "resume"}},
		{filepath.Join(folder, "jd.md"), "get_document_preparation", map[string]any{"id": "SWE/fern"}},
		{filepath.Join(s.Root(), "cv", "general.md"), "read_cv", map[string]any{"name": "general"}},
	} {
		hold := filepath.Join(filepath.Dir(c.path), ".rolecall-saving-7")
		next := filepath.Join(hold, "incoming", filepath.Base(c.path))
		if err := errors.Join(os.MkdirAll(filepath.Dir(next), 0o700), os.WriteFile(next, []byte("new text"), 0o600)); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(c.path); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		done := make(chan error)
		go func() {
			time.Sleep(100 * time.Millisecond)
			err := os.Rename(next, c.path)
			for range 100 { // Windows removes nothing that a reader has open
				if os.RemoveAll(hold) == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			done <- err
		}()
		result := callTool(t, session, c.tool, c.args)
		if result.IsError {
			t.Errorf("%s of %s = %s", c.tool, filepath.Base(c.path), errorText(t, result))
		}
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}
