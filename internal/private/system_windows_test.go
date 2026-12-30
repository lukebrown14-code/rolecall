package private

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// anotherPC is an account of a computer that is not this one.
const anotherPC = "S-1-5-21-11-22-33-1001"

func myself(t *testing.T) string {
	t.Helper()
	me, err := currentAccount()
	if err != nil {
		t.Fatal(err)
	}
	return me
}

func setAccess(t *testing.T, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	h, err := open(path, windows.READ_CONTROL|windows.WRITE_DAC, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.SetKernelObjectSecurity(h, windows.DACL_SECURITY_INFORMATION, sd); err != nil {
		t.Fatal(err)
	}
}

func listAt(t *testing.T, path string) accessList {
	t.Helper()
	h, err := open(path, windows.READ_CONTROL, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	l, err := readList(h, path)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// requireOnly fails unless exactly these accounts, each with full control, are let in at path.
func requireOnly(t *testing.T, path string, want ...string) {
	t.Helper()
	const fullControl = 0x1f01ff
	var got []string
	for _, g := range listAt(t, path).grants {
		if g.deny {
			continue
		}
		if got = append(got, g.sid); g.mask != fullControl {
			t.Errorf("%s: %s has only 0x%x", path, g.sid, g.mask)
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s lets in %q, want %q", path, got, want)
	}
}

func makeFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func openFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	setAccess(t, dir, "D:P(A;OICI;FA;;;"+myself(t)+")(A;OICI;FA;;;SY)(A;OICI;FA;;;WD)")
	return dir
}

func TestWindowsFolderIsPrivateAndWhatIsMadeInItToo(t *testing.T) {
	me, dir := myself(t), openFolder(t)
	owners := makeFile(t, filepath.Join(dir, "holiday.jpg"))
	closed, err := Windows.Folder(dir, false)
	if err != nil || len(closed) != 1 {
		t.Fatalf("closed %q, %v; want Everyone", closed, err)
	}
	if !listAt(t, dir).protected {
		t.Error("the folder still takes entries from the one it is in")
	}
	if !listAt(t, owners).names(everyoneSID) {
		t.Error("a file already in the folder was changed")
	}
	sub := filepath.Join(dir, "jobs", "SWE")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, sub, makeFile(t, filepath.Join(sub, "resume.md"))} {
		requireOnly(t, path, me, systemSID)
		if loose, err := Windows.Loose(path); err != nil || loose {
			t.Errorf("%s: loose %v, %v", path, loose, err)
		}
	}
	if closed, err := Windows.Folder(dir, false); err != nil || len(closed) != 0 {
		t.Errorf("a second time: %q, %v", closed, err)
	}
}

func TestWindowsFileMovedInIsMadePrivate(t *testing.T) {
	me, from, dir := myself(t), openFolder(t), t.TempDir()
	if _, err := Windows.Folder(dir, false); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(dir, "resume.pdf")
	if err := os.Rename(makeFile(t, filepath.Join(from, "resume.pdf")), moved); err != nil {
		t.Fatal(err)
	}
	if loose, err := Windows.Loose(moved); err != nil || !loose {
		t.Fatalf("loose %v, %v: the test needs a file that kept its old list", loose, err)
	}
	if err := Windows.Inside(moved); err != nil {
		t.Fatal(err)
	}
	requireOnly(t, moved, me, systemSID)
	for _, g := range listAt(t, moved).grants {
		if !g.inherited {
			t.Error("an entry is not marked as the folder's, so a repair of the folder would not reach it")
		}
	}
	if data, err := os.ReadFile(moved); err != nil || string(data) != "fictional" {
		t.Errorf("reads %q, %v", data, err)
	}
}

func TestWindowsFileAloneIsPrivate(t *testing.T) {
	dir := openFolder(t)
	path := makeFile(t, filepath.Join(dir, "export.csv"))
	if err := Windows.File(path); err != nil {
		t.Fatal(err)
	}
	requireOnly(t, path, myself(t), systemSID)
	if !listAt(t, dir).names(everyoneSID) {
		t.Error("the folder was changed")
	}
}

func TestWindowsKeepsWhatDeniesAndAccountsOfAnotherPC(t *testing.T) {
	me, dir := myself(t), t.TempDir()
	// Deny Guests the right to delete, let in an account from another PC, and Everyone.
	setAccess(t, dir, "D:P(D;OICI;SD;;;BG)(A;OICI;FA;;;"+me+")(A;OICI;FA;;;"+anotherPC+")(A;OICI;FR;;;WD)")
	if _, err := Windows.Folder(dir, false); err != nil {
		t.Fatal(err)
	}
	requireOnly(t, dir, me, systemSID, anotherPC)
	if l := listAt(t, dir); !l.grants[0].deny || l.grants[0].sid != "S-1-5-32-546" {
		t.Errorf("first entry = %+v, want the one that denies", l.grants[0])
	}
}

func TestWindowsFileWithNoListIsMadePrivate(t *testing.T) {
	dir := t.TempDir()
	setAccess(t, dir, "D:NO_ACCESS_CONTROL")
	if loose, err := Windows.Loose(dir); err != nil || !loose {
		t.Fatalf("loose %v, %v", loose, err)
	}
	if _, err := Windows.Folder(dir, false); err != nil {
		t.Fatal(err)
	}
	requireOnly(t, dir, myself(t), systemSID)
}

// A program run as an administrator must not lock out the account whose folder it is given.
func TestWindowsLeavesAnotherAccountsFolder(t *testing.T) {
	guest := guestSID(t)
	for name, l := range map[string]accessList{
		"theirs":                  {owner: guest},
		"an administrator's copy": {owner: "S-1-5-32-544", grants: []grant{{sid: guest}, {sid: "S-1-5-32-544"}}},
	} {
		if !l.anothers(myself(t), false) {
			t.Errorf("%s: taken for mine", name)
		}
	}
	for name, l := range map[string]accessList{
		"mine":                   {owner: myself(t), grants: []grant{{sid: guest}}},
		"from another PC":        {owner: anotherPC, grants: []grant{{sid: everyoneSID}}},
		"made as administrator":  {owner: "S-1-5-32-544", grants: []grant{{sid: myself(t)}, {sid: guest}}},
		"nobody's in particular": {owner: "S-1-5-32-544", grants: []grant{{sid: everyoneSID}}},
	} {
		if l.anothers(myself(t), false) {
			t.Errorf("%s: taken for someone else's", name)
		}
	}
	dir := t.TempDir()
	const list = "D:P(A;OICI;FA;;;BA)(A;OICI;FA;;;WD)"
	setAccess(t, dir, list+"(A;OICI;FA;;;"+guest+")")
	if _, err := Windows.Folder(dir, true); !errors.Is(err, ErrOtherAccount) {
		t.Errorf("err = %v", err)
	}
	if !listAt(t, dir).names(guest) {
		t.Error("the other account was locked out")
	}
}

func guestSID(t *testing.T) string {
	t.Helper()
	me := myself(t)
	const guestNumber = "-501"
	sid := domain(me) + guestNumber
	if lookUp(sid).kind != windows.SidTypeUser {
		t.Skip("this account is not one of the computer's own")
	}
	return sid
}

func TestWindowsPutsTheListBackWhenItLocksTheOwnerOut(t *testing.T) {
	dir := openFolder(t)
	before := listAt(t, dir).sd.String()
	changed := false
	refusedNow = func(path string, _ uint32, _ bool) bool {
		changed = !listAt(t, path).names(everyoneSID)
		return changed
	}
	t.Cleanup(func() { refusedNow = refused })
	if _, err := Windows.Folder(dir, false); err == nil || !strings.Contains(err.Error(), "put its permissions back") {
		t.Errorf("err = %v", err)
	}
	if !changed {
		t.Fatal("the list was never changed")
	}
	if after := listAt(t, dir).sd.String(); after != before {
		t.Errorf("list = %s, want %s", after, before)
	}
}

func TestWindowsReportsWhatItCannotChange(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	if _, err := Windows.Folder(gone, false); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v", err)
	}
	// This PC as its own server: a network drive to Windows, and one CI has.
	dir := t.TempDir()
	share := `\\localhost\` + strings.Replace(dir, ":", "$", 1)
	if _, err := os.Stat(share); err != nil {
		t.Skip("no share of this disk:", err)
	}
	if _, err := Windows.Folder(share, false); !errors.Is(err, ErrNetwork) {
		t.Errorf("err = %v, want a network drive", err)
	}
}
