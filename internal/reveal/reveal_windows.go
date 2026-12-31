//go:build windows

package reveal

import (
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32              = windows.NewLazySystemDLL("shell32.dll")
	procParseDisplayName = shell32.NewProc("SHParseDisplayName")
	procSelectItems      = shell32.NewProc("SHOpenFolderAndSelectItems")
	procFindChild        = shell32.NewProc("ILFindChild")
	procExecute          = shell32.NewProc("ShellExecuteW")
)

// RevealPaths selects every file in Explorer. Files in different folders are opened
// in separate Explorer windows. The COM apartment and every PIDL stay on one OS thread.
func RevealPaths(paths ...string) error {
	if len(paths) == 0 {
		return ErrNoPaths
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
		return err
	}
	defer windows.CoUninitialize()
	groups := map[string][]string{}
	var order []string
	for _, p := range paths {
		folder := filepath.Dir(p)
		if _, ok := groups[folder]; !ok {
			order = append(order, folder)
		}
		groups[folder] = append(groups[folder], p)
	}
	for _, folder := range order {
		if err := selectGroup(folder, groups[folder]); err != nil {
			if openErr := openFolder(folder); openErr != nil {
				return fmt.Errorf("select files in Explorer: %v; open folder: %w", err, openErr)
			}
		}
	}
	return nil
}

func parsePIDL(path string) (unsafe.Pointer, error) {
	w, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var pidl unsafe.Pointer
	hr, _, _ := procParseDisplayName.Call(0, 0, uintptr(unsafe.Pointer(w)), 0, uintptr(unsafe.Pointer(&pidl)), 0)
	if int32(hr) < 0 {
		return nil, syscall.Errno(uint32(hr))
	}
	return pidl, nil
}

func selectGroup(folder string, paths []string) error {
	folderID, err := parsePIDL(folder)
	if err != nil {
		return err
	}
	defer windows.CoTaskMemFree(folderID)
	files := make([]unsafe.Pointer, 0, len(paths))
	defer func() {
		for _, id := range files {
			windows.CoTaskMemFree(id)
		}
	}()
	children := make([]uintptr, 0, len(paths))
	for _, path := range paths {
		id, parseErr := parsePIDL(path)
		if parseErr != nil {
			return parseErr
		}
		files = append(files, id)
		child, _, _ := procFindChild.Call(uintptr(folderID), uintptr(id))
		if child == 0 {
			return fmt.Errorf("cannot make folder-relative item for %q", path)
		}
		children = append(children, child)
	}
	var childPtr uintptr
	if len(children) > 0 {
		childPtr = uintptr(unsafe.Pointer(&children[0]))
	}
	hr, _, _ := procSelectItems.Call(uintptr(folderID), uintptr(len(children)), childPtr, 0)
	runtime.KeepAlive(children)
	runtime.KeepAlive(files)
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	return nil
}

func openFolder(folder string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	target, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return err
	}
	ret, _, callErr := procExecute.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, 1)
	if ret <= 32 {
		if callErr != syscall.Errno(0) {
			return callErr
		}
		return fmt.Errorf("ShellExecuteW returned %d", ret)
	}
	return nil
}
