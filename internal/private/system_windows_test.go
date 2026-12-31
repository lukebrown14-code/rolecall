package private

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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

// takesNothing reports a list that takes nothing from the folder it is in.
func takesNothing(l accessList) bool {
	control, _, err := l.sd.Control()
	return err == nil && control&windows.SE_DACL_PROTECTED != 0
}

// requireOnly fails unless exactly these accounts, each with full control, are let in at path.
func requireOnly(t *testing.T, path string, want ...string) {
	t.Helper()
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
	closed, err := Windows.Folder(dir)
	if err != nil || len(closed) != 1 {
		t.Fatalf("closed %q, %v; want Everyone", closed, err)
	}
	if !takesNothing(listAt(t, dir)) {
		t.Error("the folder still takes entries from the one it is in")
	}
	if !listAt(t, owners).letsIn(everyoneSID) {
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
	if closed, err := Windows.Folder(dir); err != nil || len(closed) != 0 {
		t.Errorf("a second time: %q, %v", closed, err)
	}
}

func TestWindowsFileMovedInIsMadePrivate(t *testing.T) {
	me, from, dir := myself(t), openFolder(t), t.TempDir()
	if _, err := Windows.Folder(dir); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(dir, "resume.pdf")
	if err := os.Rename(makeFile(t, filepath.Join(from, "resume.pdf")), moved); err != nil {
		t.Fatal(err)
	}
	if loose, err := Windows.Loose(moved); err != nil || !loose {
		t.Fatalf("loose %v, %v: the test needs a file that kept its old list", loose, err)
	}
	if closed, err := Windows.Inside(moved); err != nil || len(closed) != 1 {
		t.Fatalf("closed %q, %v; want Everyone", closed, err)
	}
	requireOnly(t, moved, me, systemSID)
	for _, g := range listAt(t, moved).grants {
		if g.flags&windows.INHERITED_ACE == 0 {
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
	if !listAt(t, dir).letsIn(everyoneSID) {
		t.Error("the folder was changed")
	}
}

// An account of another computer keeps what it had, and the Owner is told that it is there.
func TestWindowsKeepsAnAccountItCannotLookUp(t *testing.T) {
	me, dir := myself(t), t.TempDir()
	// An administrator's files are their group's, which would leave whose this is in doubt.
	if err := setOwner(dir, me); err != nil {
		t.Fatal(err)
	}
	setAccess(t, dir, "D:P(A;OICI;FA;;;"+me+")(A;OICI;FR;;;"+anotherPC+")(A;OICI;FR;;;WD)")
	for range 2 { // said each time, as it stays true
		if _, err := Windows.Folder(dir); !errors.Is(err, ErrUnknownAccount) {
			t.Errorf("err = %v", err)
		}
	}
	l := listAt(t, dir)
	if l.letsIn(everyoneSID) || !l.letsIn(anotherPC) || !l.letsIn(me) {
		t.Errorf("list = %s", l.sd)
	}
	for _, g := range l.grants {
		if g.sid == anotherPC && (g.mask == fullControl || g.flags != windows.OBJECT_INHERIT_ACE|windows.CONTAINER_INHERIT_ACE) {
			t.Errorf("its entry changed: %+v", g)
		}
	}
	if loose, err := Windows.Loose(dir); err != nil || !loose {
		t.Errorf("loose %v, %v: doctor has to list it", loose, err)
	}
	accounts.Store(anotherPC, account{at: time.Now().Add(-time.Hour), name: "old"})
	if lookUp(anotherPC).name == "old" {
		t.Error("an old failure to look it up was not tried again")
	}
}

// userFolder is the list that Windows gives the folders in a user's own.
func userFolder(me string) string {
	return "D:AI(A;OICIID;FA;;;SY)(A;OICIID;FA;;;BA)(A;OICIID;FA;;;" + me + ")"
}

func TestWindowsLeavesAnOrdinaryUserFolderAsItIs(t *testing.T) {
	me, dir := myself(t), t.TempDir()
	path := makeFile(t, filepath.Join(dir, "resume.md"))
	for _, administrators := range []bool{true, false} { // with them or without, nothing goes back and forth
		list := userFolder(me)
		if !administrators {
			list = strings.Replace(list, "(A;OICIID;FA;;;BA)", "", 1)
		}
		setAccess(t, dir, list)
		setAccess(t, path, strings.ReplaceAll(list, "OICI", ""))
		unchanged(t, path, nil, insideErr(path))
		unchanged(t, dir, nil, func() error {
			closed, err := Windows.Folder(dir)
			if len(closed) != 0 {
				t.Errorf("shut out %q", closed)
			}
			return err
		})
		if loose, err := Windows.Loose(dir); err != nil || loose {
			t.Errorf("loose %v, %v", loose, err)
		}
	}
}

func TestWindowsShutsOutOthersBesideAdministrators(t *testing.T) {
	const users, readOnly = "S-1-5-32-545", 0x120089
	me := myself(t)
	for _, other := range []string{users, everyoneSID} {
		dir := t.TempDir()
		path := makeFile(t, filepath.Join(dir, "resume.md"))
		setAccess(t, dir, userFolder(me)+"(A;OICIID;FR;;;"+other+")")
		setAccess(t, path, "D:AI(A;ID;FA;;;SY)(A;ID;FR;;;BA)(A;ID;FA;;;"+me+")(A;ID;FR;;;"+other+")")
		want := []string{lookUp(other).name}
		if closed, err := Windows.Folder(dir); err != nil || !slices.Equal(closed, want) {
			t.Errorf("folder: shut out %q, %v; want %q", closed, err, want)
		}
		if closed, err := Windows.Inside(path); err != nil || !slices.Equal(closed, want) {
			t.Errorf("file: shut out %q, %v; want %q", closed, err, want)
		}
		requireOnly(t, dir, me, systemSID, administratorsSID)
		for _, g := range listAt(t, path).grants {
			if g.sid == other || g.sid == administratorsSID && g.mask != readOnly {
				t.Errorf("the file has %+v; the administrators keep what they had, and no one else does", g)
			}
		}
		unchanged(t, path, nil, insideErr(path))
	}
}

// What Rolecall makes in a folder open to others is private when it is there to be opened, so no
// handle that another account opened early is left with access.
func TestWindowsNewIsPrivateFromTheStart(t *testing.T) {
	me, open := myself(t), openFolder(t)
	f, exposed, err := CreateTemp(open, ".config-*")
	if err != nil || exposed != nil {
		t.Fatal(exposed, err)
	}
	t.Cleanup(func() { _ = f.Close() })
	requireOnly(t, f.Name(), me, systemSID, administratorsSID) // while it is still empty and open
	if _, err := f.WriteString("fictional"); err != nil {
		t.Error(err)
	}
	dir, exposed, err := MkdirTemp(open, ".rolecall-copy-")
	if err != nil || exposed != nil {
		t.Fatal(exposed, err)
	}
	sub := filepath.Join(dir, "jobs")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, sub, makeFile(t, filepath.Join(sub, "resume.md"))} {
		requireOnly(t, path, me, systemSID, administratorsSID)
	}
	for _, path := range []string{f.Name(), dir} {
		if l := listAt(t, path); !takesNothing(l) || l.owner != me {
			t.Errorf("%s: takes nothing from its folder: %v, owner %s", path, takesNothing(l), l.owner)
		}
	}
	if _, _, err := CreateFile(f.Name()); !errors.Is(err, os.ErrExist) {
		t.Errorf("a file that is there: %v", err)
	}
	if _, err := Mkdir(dir); !errors.Is(err, os.ErrExist) {
		t.Errorf("a folder that is there: %v", err)
	}
	if _, _, err := CreateFile(filepath.Join(open, "gone", "x")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("in a folder that is not there: %v", err)
	}
	shared, exposed, err := CreateTemp(shareOf(t, open), "x")
	if err != nil || !errors.Is(exposed, ErrNetwork) {
		t.Fatalf("on a network drive: %v, %v", exposed, err)
	}
	_ = shared.Close()
}

// A link that leads to nothing counts as something that is there. Nothing is made where it leads.
func TestWindowsNothingNewIsMadeThroughALink(t *testing.T) {
	dir, outside := openFolder(t), t.TempDir()
	for name, create := range map[string]func(string) error{
		"file":   func(path string) error { _, _, err := CreateFile(path); return err },
		"folder": func(path string) error { _, err := Mkdir(path); return err },
	} {
		path, target := filepath.Join(dir, name), filepath.Join(outside, name)
		if err := os.Symlink(target, path); err != nil {
			t.Skip("this account may make no symbolic links:", err)
		}
		if err := create(path); !errors.Is(err, os.ErrExist) {
			t.Errorf("%s: err = %v, want that it exists", name, err)
		}
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("a %s was made through the link: %v", name, err)
		}
	}
}

// A denial can be only for what is made in the folder, which itself stays usable.
func TestWindowsAFolderThatDeniesWhatIsMadeInItIsNotRight(t *testing.T) {
	me, dir := myself(t), t.TempDir()
	setAccess(t, dir, "D:P(D;OIIO;FR;;;"+me+")(A;OICI;FA;;;"+me+")(A;OICI;FA;;;SY)")
	if _, err := os.ReadDir(dir); err != nil {
		t.Fatalf("the test needs a folder the Owner can use: %v", err)
	}
	child := makeFile(t, filepath.Join(dir, "rolecall.sqlite-journal"))
	if err := use(child); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("the test needs a denial that a new file gets: %v; its list is %s, and the folder's %s",
			err, listAt(t, child).sd.String(), listAt(t, dir).sd.String())
	}
	unchanged(t, dir, ErrRules, func() error { _, err := Windows.Folder(dir); return err })
	unchanged(t, dir, ErrRules, insideErr(dir))
}

// shareOf is dir on this PC as its own server: a network drive to Windows, and one CI has.
func shareOf(t *testing.T, dir string) string {
	t.Helper()
	share := `\\localhost\` + strings.Replace(dir, ":", "$", 1)
	if _, err := os.Stat(share); err != nil {
		t.Skip("no share of this disk:", err)
	}
	return share
}

// unchanged fails unless do leaves the list at path as it is and answers want.
func unchanged(t *testing.T, path string, want error, do func() error) {
	t.Helper()
	before := listAt(t, path).sd.String()
	if err := do(); !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
	if after := listAt(t, path).sd.String(); after != before {
		t.Errorf("list = %s, want %s", after, before)
	}
}

func insideErr(path string) func() error {
	return func() error { _, err := Windows.Inside(path); return err }
}

// A denial inherited from the folder comes after the Owner's own grant, which wins. A new list that
// put it first would lock the Owner out.
func TestWindowsLeavesAListWithADenial(t *testing.T) {
	me, dir := myself(t), t.TempDir()
	path := makeFile(t, filepath.Join(dir, "resume.md"))
	setAccess(t, path, "D:AI(A;;FA;;;"+me+")(D;ID;FA;;;"+me+")(A;ID;FR;;;WD)")
	unchanged(t, path, ErrRules, insideErr(path))
	requireUsable(t, path)
	setAccess(t, dir, "D:P(D;OICI;SD;;;BG)(A;OICI;FA;;;"+me+")(A;OICI;FR;;;WD)")
	unchanged(t, dir, ErrRules, func() error { _, err := Windows.Folder(dir); return err })
}

func TestWindowsWorksOutTheAccessBeforeItWrites(t *testing.T) {
	me := myself(t)
	for list, works := range map[string]bool{
		"(A;;FA;;;" + me + ")":                     true,
		"(A;;FA;;;" + me + ")(D;;FA;;;" + me + ")": true,
		"(D;;FR;;;" + me + ")(A;;FA;;;" + me + ")": false,
		"(D;;SD;;;WD)(A;;FA;;;" + me + ")":         false,
		"(A;;FR;;;" + me + ")":                     false,
		"(A;OICIIO;FA;;;" + me + ")":               false,
	} {
		sd, err := windows.SecurityDescriptorFromString("O:" + me + "G:" + me + "D:P" + list)
		if err != nil {
			t.Fatal(err)
		}
		if err := givesFullControl(sd); (err == nil) != works {
			t.Errorf("%s: %v, want it to work: %v", list, err, works)
		}
	}
}

func TestWindowsLeavesAFileWithTwoNames(t *testing.T) {
	outside, dir := openFolder(t), t.TempDir()
	theirs := makeFile(t, filepath.Join(outside, "shared.pdf"))
	path := filepath.Join(dir, "shared.pdf")
	if err := os.Link(theirs, path); err != nil {
		t.Fatal(err)
	}
	unchanged(t, theirs, ErrLinked, insideErr(path))
}

// A folder that is private now may still hand on nothing that the Owner can use.
func TestWindowsWhatIsMadeLaterIsTheOwnersToUse(t *testing.T) {
	me := myself(t)
	for name, list := range map[string]string{
		"handed on to nothing":   "(A;;FA;;;" + me + ")",
		"handed on to one level": "(A;OICINP;FA;;;" + me + ")",
		"only to read":           "(A;;FA;;;" + me + ")(A;OICIIO;FR;;;" + me + ")",
	} {
		dir := t.TempDir()
		setAccess(t, dir, "D:P"+list+"(A;OICI;FA;;;SY)")
		if _, err := Windows.Folder(dir); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		sub := filepath.Join(dir, "jobs")
		if err := os.Mkdir(sub, 0o700); err != nil {
			t.Fatal(err)
		}
		requireOnly(t, makeFile(t, filepath.Join(dir, "rolecall.sqlite-wal")), me, systemSID)
		requireOnly(t, makeFile(t, filepath.Join(sub, "resume.md")), me, systemSID)
	}
}

// Another program can hold a file so that nothing else may open it. That says nothing of who has
// access, and does not stop the change.
func TestWindowsFileThatIsOpenIsMadePrivate(t *testing.T) {
	path := makeFile(t, filepath.Join(openFolder(t), "rolecall.sqlite"))
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	held, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Windows.Inside(path)
	if err := errors.Join(err, windows.CloseHandle(held)); err != nil {
		t.Fatal(err)
	}
	requireOnly(t, path, myself(t), systemSID)
	requireUsable(t, path)
}

// use opens the file at path as SQLite would. To open it only to read proves nothing: Go then asks as a
// backup program does, and Windows lets one past every access list if it has the backup privilege. An
// administrator's program that Git Bash started has it, as the tests on CI are.
func use(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

func requireUsable(t *testing.T, path string) {
	t.Helper()
	if err := use(path); err != nil {
		t.Errorf("the Owner is locked out: %v", err)
	}
}

// Each change is one call to Windows, so what is on disk when Rolecall stops there is what a kill
// leaves. The Owner can use everything, and the next open finishes.
func TestWindowsStoppingAtAnyStepLeavesTheOwnerIn(t *testing.T) {
	t.Cleanup(func() { changing = func() {} })
	const files, steps = 2, 6 // before and after each change, of the folder and the files
	for stop := range steps {
		dir := openFolder(t)
		var paths []string
		for i := range files {
			paths = append(paths, makeFile(t, filepath.Join(dir, "resume"+strconv.Itoa(i))))
		}
		all := func() (err error) {
			_, err = Windows.Folder(dir)
			for _, path := range paths {
				err = errors.Join(err, insideErr(path)())
			}
			return err
		}
		at := 0
		changing = func() {
			if at++; at > stop {
				panic("stopped")
			}
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("step %d was never reached", stop)
				}
			}()
			_ = all()
		}()
		for _, path := range paths {
			requireUsable(t, path)
		}
		requireUsable(t, makeFile(t, filepath.Join(dir, "made after")))
		changing = func() {}
		if err := all(); err != nil {
			t.Error(err)
		}
		for _, path := range append(paths, dir) {
			requireOnly(t, path, myself(t), systemSID)
		}
	}
}

func TestWindowsFileWithNoListIsMadePrivate(t *testing.T) {
	dir := t.TempDir()
	if err := setOwner(dir, myself(t)); err != nil { // no list says whose an administrator's folder is
		t.Fatal(err)
	}
	setAccess(t, dir, "D:NO_ACCESS_CONTROL")
	if loose, err := Windows.Loose(dir); err != nil || !loose {
		t.Fatalf("loose %v, %v", loose, err)
	}
	if _, err := Windows.Folder(dir); err != nil {
		t.Fatal(err)
	}
	requireOnly(t, dir, myself(t), systemSID)
}

// A program run as an administrator must not lock out the account whose file it is given.
func TestWindowsLeavesWhatMayBeAnotherAccounts(t *testing.T) {
	me := myself(t)
	list := func(sids ...string) (grants []grant) {
		for _, sid := range sids {
			grants = append(grants, grant{sid: sid})
		}
		return grants
	}
	for name, c := range map[string]struct {
		accessList
		mine bool
	}{
		"mine":                       {accessList{owner: me, grants: list(anotherPC)}, true},
		"another's":                  {accessList{owner: anotherPC, grants: list(me)}, false},
		"the system's":               {accessList{owner: systemSID, grants: list(me)}, false},
		"an administrator's, for me": {accessList{owner: administratorsSID, grants: list(me, everyoneSID)}, true},
		"for another":                {accessList{owner: administratorsSID, grants: list(anotherPC, administratorsSID)}, false},
		"for both":                   {accessList{owner: administratorsSID, grants: list(me, anotherPC)}, false},
		"for nobody in particular":   {accessList{owner: administratorsSID, grants: list(everyoneSID)}, false},
	} {
		if got := c.accessList.mine(me); got != c.mine {
			t.Errorf("%s: mine = %v", name, got)
		}
	}
	// Given to the system, which only an administrator can do.
	path := makeFile(t, filepath.Join(openFolder(t), "theirs.md"))
	if err := giveToSystem(path); err != nil {
		if os.Getenv("CI") == "" {
			t.Skip("only an administrator can give a file away:", err)
		}
		t.Fatal(err)
	}
	unchanged(t, path, ErrOtherAccount, insideErr(path))
}

func setOwner(path, sid string) error {
	owner, err := windows.StringToSid(sid)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, owner, nil, nil, nil)
}

// giveToSystem makes the system the owner of path, which takes a privilege.
func giveToSystem(path string) error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer func() { _ = token.Close() }()
	name, err := windows.UTF16PtrFromString("SeRestorePrivilege")
	if err != nil {
		return err
	}
	on := windows.Tokenprivileges{PrivilegeCount: 1}
	on.Privileges[0].Attributes = windows.SE_PRIVILEGE_ENABLED
	if err := windows.LookupPrivilegeValue(nil, name, &on.Privileges[0].Luid); err != nil {
		return err
	}
	if err := windows.AdjustTokenPrivileges(token, false, &on, 0, nil, nil); err != nil {
		return err
	}
	defer func() {
		on.Privileges[0].Attributes = 0
		_ = windows.AdjustTokenPrivileges(token, false, &on, 0, nil, nil)
	}()
	return setOwner(path, systemSID)
}

func TestWindowsReportsWhatItCannotChange(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	if _, err := Windows.Folder(gone); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v", err)
	}
	if _, err := Windows.Folder(shareOf(t, t.TempDir())); !errors.Is(err, ErrNetwork) {
		t.Errorf("err = %v, want a network drive", err)
	}
}
