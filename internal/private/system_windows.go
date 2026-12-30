package private

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

func system() Keeper { return accessLists{} }

// accessLists is the Keeper that reads and writes Windows access lists.
type accessLists struct{}

const (
	systemSID   = "S-1-5-18"
	everyoneSID = "S-1-1-0"
	// builtinSIDs start the groups every Windows has, such as Administrators and Users.
	builtinSIDs = "S-1-5-32-"
	// accountSIDs start the accounts and groups of one computer or domain, and cloudSIDs those of
	// a Microsoft work or school account.
	accountSIDs = "S-1-5-21-"
	cloudSIDs   = "S-1-12-1-"
)

const opLimit = "make private"

// place is what a list is for.
type place int

const (
	folder place = iota // a private folder
	inside              // something in one
	alone               // a file by itself
)

func (accessLists) Folder(path string, made bool) (closed []string, err error) {
	return limit(path, folder, made)
}

func (accessLists) Inside(path string) error {
	_, err := limit(path, inside, false)
	return err
}

func (accessLists) File(path string) error {
	_, err := limit(path, alone, false)
	return err
}

func (accessLists) Loose(path string) (bool, error) {
	me, err := currentAccount()
	if err != nil {
		return false, err
	}
	h, err := open(path, windows.READ_CONTROL, true)
	if err != nil {
		return false, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := onDisk(h, path); err != nil {
		return false, err
	}
	now, err := readList(h, path)
	return err == nil && !now.private(me), err
}

func limit(path string, at place, made bool) (closed []string, err error) {
	me, err := currentAccount()
	if err != nil {
		return nil, err
	}
	// A link in a private folder is itself looked at. What it leads to is somewhere else.
	follow := at != inside
	h, err := open(path, windows.READ_CONTROL, follow)
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if at != inside { // what is inside is on the folder's disk, and is its owner's
		if err := onDisk(h, path); err != nil {
			return nil, err
		}
	}
	now, err := readList(h, path)
	if err != nil {
		return nil, err
	}
	if now.private(me) && (at != folder || now.protected) {
		return nil, nil
	}
	if at != inside && now.anothers(me, made) {
		return nil, ErrOtherAccount
	}
	if err := replaceList(path, at, me, follow); err != nil {
		return nil, err
	}
	return now.shared(me), nil
}

// replaceList gives the file or folder at path its private list. The handle keeps the right to put
// the old list back whatever the new one says.
func replaceList(path string, at place, me string, follow bool) error {
	h, err := open(path, windows.READ_CONTROL|windows.WRITE_DAC, follow)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(h) }()
	was, err := readList(h, path)
	if err != nil {
		return err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return &os.PathError{Op: "stat", Path: path, Err: err}
	}
	next, err := windows.SecurityDescriptorFromString(was.privateText(me, at, info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0))
	if err != nil {
		return &os.PathError{Op: opLimit, Path: path, Err: err}
	}
	uses := []uint32{windows.GENERIC_READ, windows.GENERIC_READ | windows.GENERIC_WRITE}
	var could []uint32
	for _, use := range uses {
		if !refusedNow(path, use, follow) {
			could = append(could, use)
		}
	}
	// This call changes the one file or folder. SetSecurityInfo would also change what is in it,
	// the Owner's own files included.
	if err := windows.SetKernelObjectSecurity(h, listOf(at != inside), next); err != nil {
		return &os.PathError{Op: opLimit, Path: path, Err: err}
	}
	for _, use := range could {
		if refusedNow(path, use, follow) {
			err := errors.New("Windows then refused to open it, so Rolecall put its permissions back")
			if back := windows.SetKernelObjectSecurity(h, listOf(was.protected), was.sd); back != nil {
				err = fmt.Errorf("Windows then refused to open it, and its permissions could not be put back: %w", back)
			}
			return &os.PathError{Op: opLimit, Path: path, Err: err}
		}
	}
	return nil
}

func listOf(protected bool) windows.SECURITY_INFORMATION {
	if protected {
		return windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	return windows.DACL_SECURITY_INFORMATION | windows.UNPROTECTED_DACL_SECURITY_INFORMATION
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

// refusedNow is refused, unless a test needs an account that is locked out.
var refusedNow = refused

// refused reports that Windows denies this account that access. Any other failure, such as another
// program having the file open, says nothing of the permissions.
func refused(path string, access uint32, follow bool) bool {
	h, err := open(path, access, follow)
	if err == nil {
		_ = windows.CloseHandle(h)
	}
	return errors.Is(err, windows.ERROR_ACCESS_DENIED)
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
	if !strings.HasPrefix(sid, accountSIDs) && !strings.HasPrefix(sid, cloudSIDs) {
		return "", ErrOtherAccount
	}
	return sid, nil
})

// grant is one entry of an access list.
type grant struct {
	sid             string // "" for a kind of entry Rolecall does not read
	deny, inherited bool
	flags           uint8
	mask            windows.ACCESS_MASK
}

// accessList is who may do what with a file or folder.
type accessList struct {
	sd        *windows.SECURITY_DESCRIPTOR
	owner     string
	protected bool // takes nothing from the folder it is in
	grants    []grant
}

func readList(h windows.Handle, path string) (accessList, error) {
	fail := func(err error) (accessList, error) {
		return accessList{}, &os.PathError{Op: "read the permissions of", Path: path, Err: err}
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fail(err)
	}
	l := accessList{sd: sd}
	if owner, _, err := sd.Owner(); err != nil {
		return fail(err)
	} else if owner != nil {
		l.owner = owner.String()
	}
	control, _, err := sd.Control()
	if err != nil {
		return fail(err)
	}
	l.protected = control&windows.SE_DACL_PROTECTED != 0
	list, _, err := sd.DACL()
	if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
		return fail(err)
	}
	if list == nil {
		// No list at all lets everyone do everything.
		l.grants = []grant{{sid: everyoneSID, inherited: true}}
		return l, nil
	}
	for i := range uint32(list.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, i, &ace); err != nil {
			return fail(err)
		}
		g := grant{flags: ace.Header.AceFlags, inherited: ace.Header.AceFlags&windows.INHERITED_ACE != 0}
		if kind := ace.Header.AceType; kind == windows.ACCESS_ALLOWED_ACE_TYPE || kind == windows.ACCESS_DENIED_ACE_TYPE {
			g.sid = (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
			g.deny, g.mask = kind == windows.ACCESS_DENIED_ACE_TYPE, ace.Mask
		}
		l.grants = append(l.grants, g)
	}
	return l, nil
}

func (l accessList) names(sid string) bool {
	return slices.ContainsFunc(l.grants, func(g grant) bool { return !g.deny && g.sid == sid })
}

// private reports a list that lets in the account me, and otherwise only the system and accounts
// of another computer.
func (l accessList) private(me string) bool {
	return l.names(me) && !slices.ContainsFunc(l.grants, func(g grant) bool {
		return !g.deny && g.sid != me && g.sid != systemSID && !elsewhere(g.sid, me)
	})
}

// anothers reports a file or folder that is someone else's: another account owns it, or its owner
// is a group such as Administrators and its list names another person and not me. The owner of
// what Rolecall has just made is whoever runs it, so there only the list says whose it is.
func (l accessList) anothers(me string, made bool) bool {
	if !made {
		if l.owner == me {
			return false
		}
		owner := lookUp(l.owner)
		personal := strings.HasPrefix(l.owner, accountSIDs) || strings.HasPrefix(l.owner, cloudSIDs)
		if owner.kind == windows.SidTypeUser || !owner.known && personal && !elsewhere(l.owner, me) {
			return true
		}
	}
	return !l.names(me) && slices.ContainsFunc(l.grants, func(g grant) bool {
		return !g.deny && lookUp(g.sid).kind == windows.SidTypeUser
	})
}

// shared names whom someone has given access to this file or folder itself, as opposed to one that
// it is in.
func (l accessList) shared(me string) []string {
	var names []string
	for _, g := range l.grants {
		if g.deny || g.inherited || g.sid == me || strings.HasPrefix(g.sid, builtinSIDs) {
			continue
		}
		switch who := lookUp(g.sid); {
		case g.sid == everyoneSID, who.kind == windows.SidTypeUser, who.kind == windows.SidTypeGroup, who.kind == windows.SidTypeAlias:
			names = append(names, who.name)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// privateText is the private list in Windows's own notation (SDDL). It keeps what denies access,
// and the entries of accounts elsewhere: a disk that goes back to the computer it came from has to
// open there.
func (l accessList) privateText(me string, at place, isFolder bool) string {
	reach := ""
	if isFolder {
		reach = "OICI" // for the files and the folders made in it
	}
	head := "D:P"
	if at == inside {
		// Marked as inherited, so that a later change to the folder's list, such as an
		// administrator's repair, reaches it as well.
		head, reach = "D:ARAI", reach+"ID"
	}
	type entry struct {
		order int
		text  string
	}
	full := func(sid string) entry {
		order := 1
		if at == inside {
			order = 3
		}
		return entry{order, fmt.Sprintf("(A;%s;FA;;;%s)", reach, sid)}
	}
	entries := []entry{full(systemSID), full(me)}
	if elsewhere(l.owner, me) && !l.names(l.owner) {
		entries = append(entries, full(l.owner))
	}
	for _, g := range l.grants {
		if g.sid == "" || !g.deny && !elsewhere(g.sid, me) {
			continue
		}
		// Windows reads a list in this order: its own entries first, and in each part what denies.
		kind, order, flags := "A", 1, g.flags
		if g.deny {
			kind, order = "D", 0
		}
		if at != inside {
			flags &^= windows.INHERITED_ACE
		} else if g.inherited {
			order += 2
		}
		entries = append(entries, entry{order, fmt.Sprintf("(%s;%s;0x%x;;;%s)", kind, flagText(flags), uint32(g.mask), g.sid)})
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return a.order - b.order })
	var text strings.Builder
	text.WriteString(head)
	for _, e := range entries {
		text.WriteString(e.text)
	}
	return text.String()
}

func flagText(flags uint8) string {
	var text strings.Builder
	for _, f := range []struct {
		bit  uint8
		text string
	}{
		{windows.OBJECT_INHERIT_ACE, "OI"},
		{windows.CONTAINER_INHERIT_ACE, "CI"},
		{windows.NO_PROPAGATE_INHERIT_ACE, "NP"},
		{windows.INHERIT_ONLY_ACE, "IO"},
		{windows.INHERITED_ACE, "ID"},
	} {
		if flags&f.bit != 0 {
			text.WriteString(f.text)
		}
	}
	return text.String()
}

// elsewhere reports an account of another computer or domain that this one does not know. Nobody
// can sign in here with it. One of my own domain that cannot be found is not among them.
func elsewhere(sid, me string) bool {
	if !strings.HasPrefix(sid, accountSIDs) || domain(sid) == domain(me) {
		return false
	}
	return lookUp(sid).unmapped
}

func domain(sid string) string { return sid[:strings.LastIndex(sid, "-")] }

// account is what Windows says of a SID.
type account struct {
	name            string
	kind            uint32
	known, unmapped bool
}

// accounts keeps each answer, as Windows may ask a server for one.
var accounts sync.Map

func lookUp(sid string) account {
	if a, ok := accounts.Load(sid); ok {
		return a.(account)
	}
	var a account
	if id, err := windows.StringToSid(sid); err == nil {
		name, from, kind, err := id.LookupAccount("")
		switch {
		case err == nil:
			if from != "" {
				name = from + `\` + name
			}
			a = account{name: name, kind: kind, known: true}
		case errors.Is(err, windows.ERROR_NONE_MAPPED):
			a.unmapped = true
		}
	}
	accounts.Store(sid, a)
	return a
}
