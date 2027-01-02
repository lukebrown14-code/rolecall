//go:build windows

package reveal

import (
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/lukebrown14-code/rolecall/internal/process"

	"golang.org/x/sys/windows"
)

var (
	shell32              = windows.NewLazySystemDLL("shell32.dll")
	procParseDisplayName = shell32.NewProc("SHParseDisplayName")
	procSelectItems      = shell32.NewProc("SHOpenFolderAndSelectItems")
	procFindChild        = shell32.NewProc("ILFindChild")
)

// RevealPaths selects every file in Explorer. Files in different folders are opened
// in separate Explorer windows. The COM apartment and every PIDL stay on one OS thread.
func RevealPaths(paths ...string) error {
	if len(paths) == 0 {
		return ErrNoPaths
	}
	// Explorer opens the window for us, so no start in internal/process is made.
	return process.UnlessHeld(func() error {
		return withExplorerApartment(func() error {
			return revealGroups(paths)
		})
	})
}

func withExplorerApartment(action func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE (1) is success when COM is already initialized on this thread.
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && err != syscall.Errno(1) {
		return err
	}
	defer windows.CoUninitialize()
	return action()
}

func revealGroups(paths []string) error {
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
		if err := selectGroup(folder, groups[folder], selectExplorerItems); err != nil {
			if openErr := process.OpenWindowsTarget(folder); openErr != nil {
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
	hr, _, _ := procParseDisplayName.Call(uintptr(unsafe.Pointer(w)), 0, uintptr(unsafe.Pointer(&pidl)), 0, 0)
	if int32(hr) < 0 {
		return nil, syscall.Errno(uint32(hr))
	}
	return pidl, nil
}

func selectGroup(folder string, paths []string, selectItems func(unsafe.Pointer, []uintptr) error) error {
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
	return selectItems(folderID, children)
}

func selectExplorerItems(folderID unsafe.Pointer, children []uintptr) error {
	hr, _, _ := procSelectItems.Call(uintptr(folderID), uintptr(len(children)), uintptr(unsafe.Pointer(&children[0])), 0)
	if int32(hr) < 0 {
		return syscall.Errno(uint32(hr))
	}
	return nil
}
