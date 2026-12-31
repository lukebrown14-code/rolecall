//go:build windows

package store

import (
	"errors"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CI has no WSL, so only the lowest system calls are replaced: everything above them is real.
func TestEveryEntryPointAsksWindowsWhereAFolderLeads(t *testing.T) {
	const wsl = `\Device\Mup\;P9Rdr\;Z:000000000001e8a1\wsl.localhost\Ubuntu`
	backup := filepath.Join(t.TempDir(), "backup")
	{
		root := filepath.Join(t.TempDir(), "ws")
		if err := InitializeStarterWorkspace(root); err != nil {
			t.Fatal(err)
		}
		s, err := OpenWorkspace(root)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(s.Backup(backup), s.Close()); err != nil {
			t.Fatal(err)
		}
	}
	for name, replace := range map[string]func(t *testing.T){
		"a mapped drive": func(t *testing.T) {
			was := queryDosDevice
			t.Cleanup(func() { queryDosDevice = was })
			queryDosDevice = func(_ *uint16, target *uint16, size uint32) (uint32, error) {
				return put(target, size, wsl), nil
			}
		},
		"the system's own name": func(t *testing.T) {
			was := finalPathName
			t.Cleanup(func() { finalPathName = was })
			finalPathName = func(_ windows.Handle, target *uint16, size, _ uint32) (uint32, error) {
				return put(target, size, `\\?\UNC\wsl.localhost\Ubuntu\home`), nil
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			root := filepath.Join(folder, "ws")
			if err := InitializeStarterWorkspace(root); err != nil {
				t.Fatal(err)
			}
			replace(t)
			for way, run := range map[string]func() error{
				"OpenWorkspace": func() error { _, err := OpenWorkspace(root); return err },
				"Open":          func() error { _, err := Open(root); return err },
				"a new Workspace": func() error {
					return InitializeStarterWorkspace(filepath.Join(folder, "new"))
				},
				"restore into it": func() error {
					return RestoreBackup(backup, filepath.Join(folder, "copy"))
				},
			} {
				if err := run(); !errors.Is(err, ErrInsideWSL) {
					t.Errorf("%s: %v", way, err)
				}
			}
		})
	}
}

func put(target *uint16, size uint32, text string) uint32 {
	encoded, _ := windows.UTF16FromString(text)
	copy(unsafe.Slice(target, size), encoded)
	return uint32(len(encoded) - 1)
}
