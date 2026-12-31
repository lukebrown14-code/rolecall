package private

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func system() Keeper { return accessLists{} }

// accessLists is the Keeper that reads and writes Windows access lists.
type accessLists struct{}

const (
	systemSID         = "S-1-5-18"
	everyoneSID       = "S-1-1-0"
	administratorsSID = "S-1-5-32-544"
	// ownerSIDs stand for whoever owns or makes a file, and are nobody by themselves.
	ownerSIDs = "S-1-3-"
	// accountSIDs start the accounts and groups of one computer or domain, and cloudSIDs those of
	// a Microsoft work or school account.
	accountSIDs = "S-1-5-21-"
	cloudSIDs   = "S-1-12-1-"

	fullControl windows.ACCESS_MASK = 0x1f01ff // FA in Windows's notation
)

const opLimit = "make private"

// passedOnText marks an entry, in SDDL, that a folder passes on to the files and folders made in it.
const passedOnText = "OICI"

// place is what a list is for.
type place int

const (
	folder place = iota // a private folder
	inside              // something in one
	alone               // a file by itself
)

func (accessLists) Folder(path string) (closed []string, err error) { return limit(path, folder) }

func (accessLists) Inside(path string) (closed []string, err error) { return limit(path, inside) }

func (accessLists) File(path string) error {
	_, err := limit(path, alone)
	return err
}

func (accessLists) NewFile(path string) (f *os.File, exposed, err error) {
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	// Without the second, Windows makes a file where a link at path leads, if none is there.
	const how = windows.FILE_ATTRIBUTE_NORMAL | windows.FILE_FLAG_OPEN_REPARSE_POINT
	exposed, err = makeNew("open", path, "", func(name *uint16, list *windows.SecurityAttributes) error {
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, share, list, windows.CREATE_NEW, how, 0)
		if err == nil {
			f = os.NewFile(uintptr(h), path)
		}
		return err
	})
	return f, exposed, err
}

func (accessLists) NewFolder(path string) (exposed, err error) {
	// CreateDirectory takes no such flag, so a link that is there is looked for first.
	if _, err := os.Lstat(path); err == nil {
		return nil, &os.PathError{Op: "mkdir", Path: path, Err: os.ErrExist}
	}
	return makeNew("mkdir", path, passedOnText, windows.CreateDirectory)
}

// makeNew has create make something at path with a private list. If that list cannot be had there,
// or Windows does not take it, create makes it without one, and exposed says why.
func makeNew(op, path, reach string, create func(*uint16, *windows.SecurityAttributes) error) (exposed, err error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: op, Path: path, Err: err}
	}
	list, exposed := newList(filepath.Dir(path), reach)
	err = create(name, list)
	if err != nil && list != nil && !errors.Is(err, os.ErrExist) && !errors.Is(err, os.ErrNotExist) {
		exposed = &os.PathError{Op: opLimit, Path: path, Err: err}
		err = create(name, nil)
	}
	if err != nil {
		return nil, &os.PathError{Op: op, Path: path, Err: err}
	}
	return exposed, nil
}

// newList is the list for something new in the folder dir: the Owner, the system and the
// administrators. The Owner owns it, also when Rolecall runs as an administrator.
func newList(dir, reach string) (*windows.SecurityAttributes, error) {
	me, err := currentAccount()
	if err != nil {
		return nil, err
	}
	h, err := open(dir, windows.READ_CONTROL, true)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := onDisk(h, dir); err != nil {
		return nil, err
	}
	list := "D:P"
	for _, sid := range []string{me, systemSID, administratorsSID} {
		list += fmt.Sprintf("(A;%s;FA;;;%s)", reach, sid)
	}
	sd, err := windows.SecurityDescriptorFromString("O:" + me + "G:" + me + list)
	if err != nil {
		return nil, err
	}
	if err := givesFullControl(sd); err != nil {
		return nil, err
	}
	return &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}, nil
}

func (accessLists) Loose(path string) (bool, error) {
	me, err := currentAccount()
	if err != nil {
		return false, err
	}
	h, now, err := look(path, windows.READ_CONTROL, true)
	if err != nil {
		return false, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := onDisk(h, path); err != nil {
		return false, err
	}
	return now.loose(me) || now.unsure(), nil
}

// Fingerprint tells the file or folder at path from any other that has had its name, and changes
// with its owner or access list. A link or junction at path is not followed.
func Fingerprint(path string) (string, error) {
	h, err := open(path, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, false)
	if err != nil {
		return "", err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	fail := func(err error) (string, error) {
		return "", &os.PathError{Op: "identify", Path: path, Err: err}
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return fail(err)
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fail(err)
	}
	access := sd.String()
	if access == "" {
		return fail(errors.New("the access list cannot be read"))
	}
	return fmt.Sprintf("%d:%d:%d:%d:%s", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow, info.CreationTime.Nanoseconds(), access), nil
}

// OpenFolder opens the folder at path to list it. A link or junction at path is not followed: it is
// an error.
func OpenFolder(path string) (*os.File, error) {
	h, err := open(path, windows.FILE_LIST_DIRECTORY|windows.FILE_READ_ATTRIBUTES, false)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &info)
	if err == nil && info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != windows.FILE_ATTRIBUTE_DIRECTORY {
		err = errors.New("not a folder")
	}
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// changing is called before and after each change. A test stops Rolecall there.
var changing = func() {}

func limit(path string, at place) (closed []string, err error) {
	me, err := currentAccount()
	if err != nil {
		return nil, err
	}
	// A link in a private folder is itself looked at. What it leads to is somewhere else.
	follow := at != inside
	read, now, err := look(path, windows.READ_CONTROL, follow)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(read) }()
	if at != inside { // what is inside is on the folder's disk
		if err := onDisk(read, path); err != nil {
			return nil, err
		}
	}
	if now.right(me) {
		return nil, now.doubt(path)
	}
	if err := now.leave(path, me); err != nil {
		return nil, err
	}
	h, now, err := look(path, windows.READ_CONTROL|windows.WRITE_DAC, follow)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	// Again, as this handle is the one to change and may be of another file by now.
	if err := now.leave(path, me); err != nil {
		return nil, err
	}
	next, err := windows.SecurityDescriptorFromString(now.privateText(me, at))
	if err != nil {
		return nil, &os.PathError{Op: opLimit, Path: path, Err: err}
	}
	if err := givesFullControl(next); err != nil {
		return nil, &os.PathError{Op: opLimit, Path: path, Err: err}
	}
	protection := windows.SECURITY_INFORMATION(windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if at != inside {
		protection = windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	changing()
	// This call changes the one file or folder, in one step. SetSecurityInfo would also change what
	// is in it, the Owner's own files included.
	if err := windows.SetKernelObjectSecurity(h, windows.DACL_SECURITY_INFORMATION|protection, next); err != nil {
		return nil, &os.PathError{Op: opLimit, Path: path, Err: err}
	}
	changing()
	return now.shared(me), now.doubt(path)
}

var accessCheck = windows.NewLazySystemDLL("advapi32.dll").NewProc("AccessCheck")

// givesFullControl is nil if Windows works out that a file with the list in sd lets this process do
// everything with it. It asks before any file has that list.
func givesFullControl(sd *windows.SECURITY_DESCRIPTOR) error {
	token, err := askingToken()
	if err != nil {
		return fmt.Errorf("check the new permissions: %w", err)
	}
	mapping := [4]uint32{windows.FILE_GENERIC_READ, windows.FILE_GENERIC_WRITE, windows.FILE_GENERIC_EXECUTE, uint32(fullControl)}
	var privileges [16]uint32
	size := uint32(unsafe.Sizeof(privileges))
	var granted, allowed uint32
	ok, _, err := accessCheck.Call(uintptr(unsafe.Pointer(sd)), uintptr(token), uintptr(fullControl), uintptr(unsafe.Pointer(&mapping)),
		uintptr(unsafe.Pointer(&privileges)), uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&granted)), uintptr(unsafe.Pointer(&allowed)))
	if ok == 0 {
		return fmt.Errorf("check the new permissions: %w", err)
	}
	if allowed == 0 {
		return errors.New("the new permissions would not let you use it")
	}
	return nil
}

// askingToken is this process's own token, of the kind that AccessCheck takes.
var askingToken = sync.OnceValues(func() (windows.Token, error) {
	var own, asking windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &own); err != nil {
		return 0, err
	}
	defer func() { _ = own.Close() }()
	err := windows.DuplicateTokenEx(own, windows.TOKEN_QUERY, nil, windows.SecurityIdentification, windows.TokenImpersonation, &asking)
	return asking, err
})

// look opens path, and reads its list from the handle that it returns.
func look(path string, access uint32, follow bool) (windows.Handle, accessList, error) {
	h, err := open(path, access, follow)
	if err != nil {
		return 0, accessList{}, err
	}
	l, err := readList(h, path)
	if err != nil {
		_ = windows.CloseHandle(h)
		return 0, accessList{}, err
	}
	return h, l, nil
}

func open(path string, access uint32, follow bool) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, &os.PathError{Op: "open", Path: path, Err: err}
	}
	flags := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS) // which a folder needs
	if !follow {
		flags |= windows.FILE_FLAG_OPEN_REPARSE_POINT
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return 0, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return h, nil
}

// onDisk is ErrNetwork or ErrNoPermissions for a file whose list must not or cannot be changed.
func onDisk(h windows.Handle, path string) error {
	name := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetFinalPathNameByHandle(h, &name[0], uint32(len(name)), 0)
	// The real path sees through links and drive letters. Not every disk driver can give it.
	if err == nil && int(n) < len(name) && strings.HasPrefix(windows.UTF16ToString(name[:n]), `\\?\UNC\`) {
		return ErrNetwork
	}
	if full, err := filepath.Abs(path); err == nil {
		if drive, err := windows.UTF16PtrFromString(filepath.VolumeName(full) + `\`); err == nil && windows.GetDriveType(drive) == windows.DRIVE_REMOTE {
			return ErrNetwork
		}
	}
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		return &os.PathError{Op: "read the disk of", Path: path, Err: err}
	}
	if flags&windows.FILE_PERSISTENT_ACLS == 0 {
		return ErrNoPermissions
	}
	return nil
}

// currentAccount is the SID of the account Rolecall runs as. It is ErrOtherAccount for one of
// Windows's own, such as the system, which is no Owner.
var currentAccount = sync.OnceValues(func() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("find the Windows account: %w", err)
	}
	sid := user.User.Sid.String()
	if !personal(sid) {
		return "", ErrOtherAccount
	}
	return sid, nil
})

// grant is one entry of an access list.
type grant struct {
	sid   string // "" for a kind of entry Rolecall does not read
	deny  bool
	flags uint8
	mask  windows.ACCESS_MASK
}

// accessList is who may do what with a file or folder.
type accessList struct {
	sd       *windows.SECURITY_DESCRIPTOR
	owner    string
	grants   []grant
	isFolder bool
	names    uint32 // how many the file has: more than one with hard links
}

func readList(h windows.Handle, path string) (accessList, error) {
	fail := func(err error) (accessList, error) {
		return accessList{}, &os.PathError{Op: "read the permissions of", Path: path, Err: err}
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fail(err)
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return fail(err)
	}
	l := accessList{sd: sd, isFolder: info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0, names: info.NumberOfLinks}
	if owner, _, err := sd.Owner(); err != nil {
		return fail(err)
	} else if owner != nil {
		l.owner = owner.String()
	}
	list, _, err := sd.DACL()
	if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
		return fail(err)
	}
	if list == nil {
		// No list at all lets everyone do everything.
		l.grants = []grant{{sid: everyoneSID, mask: fullControl}}
		return l, nil
	}
	for i := range uint32(list.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, i, &ace); err != nil {
			return fail(err)
		}
		g := grant{flags: ace.Header.AceFlags}
		if kind := ace.Header.AceType; kind == windows.ACCESS_ALLOWED_ACE_TYPE || kind == windows.ACCESS_DENIED_ACE_TYPE {
			g.sid = (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
			g.deny, g.mask = kind == windows.ACCESS_DENIED_ACE_TYPE, ace.Mask
		}
		l.grants = append(l.grants, g)
	}
	return l, nil
}

func (l accessList) any(is func(grant) bool) bool { return slices.ContainsFunc(l.grants, is) }

func (l accessList) letsIn(sid string) bool {
	return l.any(func(g grant) bool { return !g.deny && g.sid == sid })
}

// trusted reports the system and the administrators, whom Windows lets into every user's folders and
// who can take any file over, as root can elsewhere.
func trusted(sid string) bool { return sid == systemSID || sid == administratorsSID }

// loose reports a list that lets in someone other than the account me and those trusted. An account
// that cannot be looked up is left to unsure.
func (l accessList) loose(me string) bool {
	return l.any(func(g grant) bool { return !g.deny && g.sid != me && !trusted(g.sid) && !unknown(g.sid) })
}

func (l accessList) unsure() bool {
	return l.any(func(g grant) bool { return !g.deny && unknown(g.sid) })
}

func (l accessList) doubt(path string) error {
	if l.unsure() {
		return &os.PathError{Op: opLimit, Path: path, Err: ErrUnknownAccount}
	}
	return nil
}

// right reports a list that needs no change. A folder's also gives the Owner full control of what
// is made in it later, such as SQLite's journal. So it denies nobody anything: a denial that is only
// for what is made in the folder leaves the folder itself usable, and the Owner without the journal.
func (l accessList) right(me string) bool {
	const passedOn, how = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE, windows.NO_PROPAGATE_INHERIT_ACE | windows.INHERIT_ONLY_ACE
	return !l.loose(me) && (!l.isFolder || !l.any(func(g grant) bool { return g.deny }) && l.any(func(g grant) bool {
		return !g.deny && g.sid == me && g.mask&fullControl == fullControl && g.flags&(passedOn|how) == passedOn
	}))
}

// leave is why a file or folder must be left as it is, or nil.
func (l accessList) leave(path, me string) error {
	var why error
	switch {
	case !l.mine(me):
		why = ErrOtherAccount
	case !l.isFolder && l.names > 1:
		why = ErrLinked
	case l.any(func(g grant) bool { return g.deny || g.sid == "" }):
		why = ErrRules
	default:
		return nil
	}
	return &os.PathError{Op: opLimit, Path: path, Err: why}
}

// mine reports a file or folder that is surely the account me's: it owns it. What a program run as
// an administrator makes is owned by their group instead, so then the list has to say whose it is.
func (l accessList) mine(me string) bool {
	if l.owner == me {
		return true
	}
	others := l.any(func(g grant) bool { return !g.deny && g.sid != me && personal(g.sid) })
	return l.owner == administratorsSID && !others && l.letsIn(me)
}

// shared names who could use the file or folder, and no longer can.
func (l accessList) shared(me string) []string {
	var names []string
	for _, g := range l.grants {
		if g.deny || g.sid == me || trusted(g.sid) || strings.HasPrefix(g.sid, ownerSIDs) {
			continue
		}
		if who := lookUp(g.sid); who.known {
			names = append(names, who.name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// allowEntry is an entry that lets someone in, in SDDL, where BA is the administrators.
var allowEntry = regexp.MustCompile(`\(A;([^;]*);([^;]*);;;(S-1-[^)]*|BA)\)`)

// privateText is the private list in Windows's own notation (SDDL). Nothing in it denies access: see
// leave. It keeps the entries of accounts that cannot be looked up, which may be the Owner's on
// another computer, and of the administrators.
func (l accessList) privateText(me string, at place) string {
	reach := ""
	if l.isFolder {
		reach = passedOnText
	}
	head := "D:P"
	if at == inside {
		// Marked as inherited, so that a later change to the folder's list, such as an
		// administrator's repair, reaches it as well.
		head, reach = "D:ARAI", reach+"ID"
	}
	var text strings.Builder
	fmt.Fprintf(&text, "O:%sG:%s%s", me, me, head) // the owner is for givesFullControl, and is not written
	for _, e := range allowEntry.FindAllStringSubmatch(l.sd.String(), -1) {
		if unknown(e[3]) || e[3] == "BA" {
			fmt.Fprintf(&text, "(A;%s;%s;;;%s)", strings.TrimSuffix(e[1], "ID"), e[2], e[3])
		}
	}
	fmt.Fprintf(&text, "(A;%s;FA;;;%s)(A;%s;FA;;;%s)", reach, systemSID, reach, me)
	return text.String()
}

// personal reports an account or group of a computer, a domain or a Microsoft account, as opposed
// to one that every Windows has.
func personal(sid string) bool {
	return strings.HasPrefix(sid, accountSIDs) || strings.HasPrefix(sid, cloudSIDs)
}

// unknown reports an account that Windows cannot look up. It may be gone, or of another computer,
// or its server may only have been slow to answer.
func unknown(sid string) bool { return personal(sid) && !lookUp(sid).known }

// account is what Windows says of a SID.
type account struct {
	name  string
	known bool
	at    time.Time
}

// accounts keeps each answer, as Windows may ask a server for one. That there is none is kept only
// for the length of about one walk.
var accounts sync.Map

func lookUp(sid string) account {
	const retry = time.Minute
	if kept, ok := accounts.Load(sid); ok {
		if a := kept.(account); a.known || time.Since(a.at) < retry {
			return a
		}
	}
	a := account{at: time.Now()}
	if id, err := windows.StringToSid(sid); err == nil {
		if name, from, _, err := id.LookupAccount(""); err == nil {
			if from != "" {
				name = from + `\` + name
			}
			a.name, a.known = name, true
		}
	}
	accounts.Store(sid, a)
	return a
}
