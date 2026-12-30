package store

import (
	"os"

	"golang.org/x/sys/windows"
)

func systemLeadsInsideWSL(path string) bool {
	return windowsPathLeadsIntoWSL(path, windowsPaths{link: windowsLink, drive: driveTarget, final: finalPath})
}

func windowsLink(path string) string {
	target, err := os.Readlink(path)
	if err != nil {
		return ""
	}
	return target
}

// The system calls, so that a test can answer for a computer with WSL.
var (
	queryDosDevice = windows.QueryDosDevice
	finalPathName  = windows.GetFinalPathNameByHandle
)

// pathChars holds the longest path Windows gives.
const pathChars = 1 << 15

func driveTarget(drive string) string {
	name, err := windows.UTF16PtrFromString(drive)
	if err != nil {
		return ""
	}
	buf := make([]uint16, pathChars)
	if _, err := queryDosDevice(name, &buf[0], pathChars); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// finalPath asks for no access, so it reads nothing and locks nothing.
func finalPath(path string) string {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return ""
	}
	defer func() { _ = windows.CloseHandle(h) }()
	// The DOS name first, then the NT device name, which a drive without one still has.
	const ntName = 0x2
	buf := make([]uint16, pathChars)
	for _, flags := range []uint32{0, ntName} {
		if n, err := finalPathName(h, &buf[0], pathChars, flags); err == nil && n < pathChars {
			return windows.UTF16ToString(buf[:n])
		}
	}
	return ""
}
