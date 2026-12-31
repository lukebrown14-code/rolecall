package store

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// countingKeeper counts how often each path is looked at.
type countingKeeper struct {
	private.Keeper
	looks map[string]int
}

func (k countingKeeper) Folder(path string) ([]string, error) {
	k.looks[path]++
	return k.Keeper.Folder(path)
}

func (k countingKeeper) Inside(path string) ([]string, error) {
	k.looks[path]++
	return k.Keeper.Inside(path)
}

// changedAt is when anything about the file or folder at path last changed, its access list included.
func changedAt(t *testing.T, path string) int64 {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var info struct { // Windows's FILE_BASIC_INFO
		created, accessed, written, changed int64
		attributes                          uint32
	}
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		t.Fatal(err)
	}
	return info.changed
}

// Each open looks at every file that Rolecall keeps, so it looks once, and rewrites no list that is
// right already.
//
// It does not run in parallel: private.Windows is a value every test reads.
func TestWindowsOpeningLooksAtEachFileOnceAndRewritesNothing(t *testing.T) {
	const applications = 100
	s, err := openFolder(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range applications {
		dir := filepath.Join(s.root, jobsSegment, "SWE", fmt.Sprintf("role-%d", i))
		if err := os.MkdirAll(dir, privateDirMode); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{jdFile, resumeFile, coverLetterFile} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("fictional"), privateFileMode); err != nil {
				t.Fatal(err)
			}
		}
	}
	root, err := resolve(s.root)
	if err != nil {
		t.Fatal(err)
	}
	// Open to everyone at first, so that the first look has something to write.
	everyone, err := windows.SecurityDescriptorFromString("D:(A;OICI;FR;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	list, _, err := everyone.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(root, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, list, nil); err != nil {
		t.Fatal(err)
	}
	open := changedAt(t, root)
	s.keepPrivate()
	if changedAt(t, root) == open {
		t.Fatal("the test needs a change of a list to show")
	}

	changed := map[string]int64{}
	err = filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		changed[path] = changedAt(t, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	k := countingKeeper{private.Windows, map[string]int{}}
	defer func(was private.Keeper) { private.Windows = was }(private.Windows)
	private.Windows = k
	start := time.Now()
	s.keepPrivate()
	took := time.Since(start)
	for path, was := range changed {
		if k.looks[path] != 1 {
			t.Errorf("%s was looked at %d times", path, k.looks[path])
		}
		if changedAt(t, path) != was {
			t.Errorf("%s was changed again", path)
		}
	}
	t.Logf("%d files and folders took %v (%v each)", len(changed), took, took/time.Duration(len(changed)))
}
