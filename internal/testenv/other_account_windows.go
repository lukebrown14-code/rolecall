package testenv

import (
	"crypto/rand"
	"errors"
	"os"
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	netapi32    = windows.NewLazySystemDLL("netapi32.dll")
	advapi32    = windows.NewLazySystemDLL("advapi32.dll")
	netUserAdd  = netapi32.NewProc("NetUserAdd")
	netUserDel  = netapi32.NewProc("NetUserDel")
	logonUser   = advapi32.NewProc("LogonUserW")
	impersonate = advapi32.NewProc("ImpersonateLoggedOnUser")
)

// userInfo1 is Windows's USER_INFO_1.
type userInfo1 struct {
	name, password   *uint16
	passwordAge      uint32
	privilege        uint32
	homeDir, comment *uint16
	flags            uint32
	scriptPath       *uint16
}

// AnotherAccount makes a second Windows account for the length of the test, and returns what
// happens when that account opens a file or folder to read it. Only an administrator can make one,
// so elsewhere than in CI the test may skip.
func AnotherAccount(t *testing.T) func(path string) error {
	t.Helper()
	utf16 := func(s string) *uint16 {
		p, err := windows.UTF16PtrFromString(s)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	name, password := utf16("rolecall-"+rand.Text()[:8]), utf16("aA1!"+rand.Text())
	const ordinaryUser, scriptAndNoExpiry = 1, 0x10001
	info := userInfo1{name: name, password: password, privilege: ordinaryUser, flags: scriptAndNoExpiry}
	var at uint32
	status, _, _ := netUserAdd.Call(0, 1, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&at)))
	if syscall.Errno(status) == windows.ERROR_ACCESS_DENIED && os.Getenv("CI") == "" {
		t.Skip("only an administrator can make a second account")
	}
	if status != 0 {
		t.Fatalf("make a second account: %v", syscall.Errno(status))
	}
	t.Cleanup(func() {
		if status, _, _ := netUserDel.Call(0, uintptr(unsafe.Pointer(name))); status != 0 {
			t.Errorf("remove the second account: %v", syscall.Errno(status))
		}
	})
	const logonNetwork, defaultProvider = 3, 0
	var token windows.Token
	if ok, _, err := logonUser.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(utf16("."))), uintptr(unsafe.Pointer(password)),
		logonNetwork, defaultProvider, uintptr(unsafe.Pointer(&token))); ok == 0 {
		t.Fatalf("sign in with the second account: %v", err)
	}
	t.Cleanup(func() { _ = token.Close() })
	return func(path string) error {
		// One thread takes the account on. It ends with the goroutine unless it is itself again.
		result := make(chan error)
		go func() {
			runtime.LockOSThread()
			if ok, _, err := impersonate.Call(uintptr(token)); ok == 0 {
				result <- errors.Join(errors.New("could not take on the second account"), err)
				return
			}
			f, err := os.Open(path)
			if err == nil {
				err = f.Close()
			}
			if windows.RevertToSelf() == nil {
				runtime.UnlockOSThread()
			}
			result <- err
		}()
		return <-result
	}
}

// SetAccess gives the file or folder at path the access list in sddl, Windows's notation, and
// changes nothing in it.
func SetAccess(t testing.TB, path, sddl string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.READ_CONTROL|windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.SetKernelObjectSecurity(h, windows.DACL_SECURITY_INFORMATION, sd); err != nil {
		t.Fatal(err)
	}
}

// Access is the access list of the file or folder at path, in Windows's notation.
func Access(t testing.TB, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

// Me is the SID of the account that runs the test.
func Me(t testing.TB) string {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	return user.User.Sid.String()
}
