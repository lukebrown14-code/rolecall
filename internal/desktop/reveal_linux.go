//go:build linux

package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

const (
	// revealDBusTimeout bounds the D-Bus ShowItems call before falling back to opening
	// the containing folder.
	revealDBusTimeout = 5 * time.Second

	fileManagerBusName    = "org.freedesktop.FileManager1"
	fileManagerObjectPath = "/org/freedesktop/FileManager1"
	fileManagerShowItems  = "org.freedesktop.FileManager1.ShowItems"
	gdbusProgram          = "gdbus"
	xdgOpenProgram        = "xdg-open"
	wslViewProgram        = "wslview"
)

// ErrNoRevealPaths reports that RevealPaths was called with no file paths.
var ErrNoRevealPaths = errors.New("desktop: no paths to reveal")

// FileURI converts a local filesystem path into a file:// URI suitable for
// org.freedesktop.FileManager1.ShowItems. Relative paths are resolved against the
// current working directory.
func FileURI(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", ErrNoRevealPaths
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve reveal path: %w", err)
	}
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return "file://" + (&url.URL{Path: slash}).EscapedPath(), nil
}

// RevealFolder returns the containing folder to open when D-Bus ShowItems is unavailable.
// If p already names an existing directory, p itself is returned; otherwise filepath.Dir(p).
func RevealFolder(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", ErrNoRevealPaths
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve reveal folder: %w", err)
	}
	if info, statErr := os.Stat(abs); statErr == nil && info.IsDir() {
		return abs, nil
	}
	return filepath.Dir(abs), nil
}

// ShowItemsArgs formats the gdbus argument vector for org.freedesktop.FileManager1.ShowItems.
func ShowItemsArgs(uris []string) []string {
	return []string{
		"call", "--session",
		"--dest", fileManagerBusName,
		"--object-path", fileManagerObjectPath,
		"--method", fileManagerShowItems,
		formatGVariantStringArray(uris),
		"",
	}
}

func formatGVariantStringArray(items []string) string {
	var b strings.Builder
	b.WriteByte('[')
	esc := strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	for i, item := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteByte('\'')
		b.WriteString(esc.Replace(item))
		b.WriteByte('\'')
	}
	b.WriteByte(']')
	return b.String()
}

// RevealPaths highlights one or more local files in the system file manager on Linux.
// It first attempts the freedesktop D-Bus org.freedesktop.FileManager1.ShowItems call
// via gdbus (launched through internal/process) and falls back to opening the containing
// folder with xdg-open (or wslview on WSL) when D-Bus or gdbus is unavailable.
func RevealPaths(paths ...string) error {
	var uris []string
	var first string
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		uri, err := FileURI(p)
		if err != nil {
			return err
		}
		if first == "" {
			first = p
		}
		uris = append(uris, uri)
	}
	if len(uris) == 0 {
		return ErrNoRevealPaths
	}

	if process.OnPath(gdbusProgram) {
		res := process.Capture(context.Background(), revealDBusTimeout, process.Job{
			Name: gdbusProgram,
			Args: ShowItemsArgs(uris),
		})
		if res.Err == nil {
			return nil
		}
	}

	folder, err := RevealFolder(first)
	if err != nil {
		return err
	}
	return openFolderLinux(folder)
}

func openFolderLinux(folder string) error {
	opener := xdgOpenProgram
	if process.IsWSL() && process.OnPath(wslViewProgram) {
		opener = wslViewProgram
	}
	if !process.OnPath(opener) {
		return fmt.Errorf("cannot reveal %s: %s is not installed", folder, opener)
	}
	return process.Start(process.Command(opener, folder))
}
