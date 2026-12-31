package store

import "testing"

func TestDatabaseURLNeverNamesADriveAsAServer(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{
		"/home/owner/a b/rolecall.sqlite": "file:///home/owner/a%20b/rolecall.sqlite?mode=rw",
		"C:/Users/owner/rolecall.sqlite":  "file:///C:/Users/owner/rolecall.sqlite?mode=rw",
		"C:/a #1? 100%/rolecall.sqlite":   "file:///C:/a%20%231%3F%20100%25/rolecall.sqlite?mode=rw",
	} {
		if got := DatabaseURL(path, "mode=rw"); got != want {
			t.Errorf("DatabaseURL(%q) = %q, want %q", path, got, want)
		}
	}
}

// A folder that cannot be flushed stops an upgrade, so a plain one must flush.
func TestFlushDirFlushesAFolder(t *testing.T) {
	t.Parallel()
	if err := flushDir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}
