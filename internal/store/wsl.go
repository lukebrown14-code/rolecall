package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// The Windows app never opens a Workspace inside WSL: the two systems may not respect each
// other's lock (ADR-0025). The Owner moves it with a backup and restore.

type insideWSL struct{}

func (insideWSL) Error() string {
	return "This folder is inside WSL, which Rolecall for Windows cannot use as a Workspace. Nothing was changed."
}

// ErrInsideWSL reports a folder that leads inside WSL.
var ErrInsideWSL error = insideWSL{}

// howToLeaveWSL follows ErrInsideWSL when the folder holds, or would hold, the Workspace in use.
const howToLeaveWSL = "To move to Windows: open Rolecall in WSL, go to More › Settings › Backup and export, and use Save backup. " +
	"Copy that backup folder to Windows. In Rolecall for Windows, go to the same page and use Restore a copy, " +
	"then open the restored folder with Folders and editor › Switch Workspace…. " +
	"If Rolecall for Windows shows no Settings, use Create new Workspace first. " +
	"The copy in WSL stays as it is, so keep working in only one of the two."

// pretendWSL holds the folders that SimulateInsideWSL named.
var pretendWSL sync.Map

// SimulateInsideWSL is for tests of what the Owner is told: until undo is called, every folder
// in or below dir is refused as one inside WSL. It only ever refuses.
func SimulateInsideWSL(dir string) (undo func()) {
	dir = filepath.Clean(dir)
	pretendWSL.Store(dir, true)
	return func() { pretendWSL.Delete(dir) }
}

// RefuseWSL returns ErrInsideWSL, with how to move, when path leads inside WSL. path need not
// exist. It only looks: nothing is made or changed.
func RefuseWSL(path string) error {
	if !leadsInsideWSL(path) {
		return nil
	}
	return fmt.Errorf("%w %s", ErrInsideWSL, howToLeaveWSL)
}

func leadsInsideWSL(path string) bool {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	found := false
	pretendWSL.Range(func(dir, _ any) bool {
		rel, err := filepath.Rel(dir.(string), path)
		found = err == nil && filepath.IsLocal(rel)
		return !found
	})
	return found || systemLeadsInsideWSL(path)
}

// windowsPaths is what Windows says about where a path leads. Each answers "" when it has
// nothing to say.
type windowsPaths struct {
	// link is where the symlink or junction at path leads.
	link func(path string) string
	// drive is what a drive such as "Z:" stands for.
	drive func(drive string) string
	// final is the system's own name for path, with every link followed.
	final func(path string) string
}

// driveLen is the length of a drive such as "C:".
const driveLen = 2

// mostWindowsLinks bounds a chain of links, which may go round in a circle.
const mostWindowsLinks = 40

// wslRoot stands for a drive that is mapped to WSL.
const wslRoot = `\\wsl$`

// windowsPathLeadsIntoWSL reports whether the full Windows path leads inside WSL: by its
// name, through a mapped or substituted drive, or through a link. It is apart from the
// Windows calls so that every system's tests run it.
func windowsPathLeadsIntoWSL(path string, w windowsPaths) bool {
	at := windowsName(path)
	for range mostWindowsLinks {
		if wslName(at) {
			return true
		}
		next := followWindows(at, w)
		if next == "" {
			break
		}
		at = next
	}
	// The system's name for the deepest part of the path that there is.
	for at = windowsName(path); at != ""; at = windowsParent(at) {
		if real := w.final(at); real != "" {
			return wslName(windowsName(real)) || wslDevice(real)
		}
	}
	return false
}

// windowsName is path with backslashes, and without the prefixes that only say how to read it.
func windowsName(path string) string {
	path = strings.ReplaceAll(path, "/", `\`)
	for _, prefix := range []string{`\\?\`, `\\.\`, `\??\`} {
		rest, ok := strings.CutPrefix(path, prefix)
		if !ok {
			continue
		}
		if len(rest) >= 4 && strings.EqualFold(rest[:4], `UNC\`) {
			return `\\` + rest[4:]
		}
		if len(rest) >= 2 && rest[1] == ':' {
			return rest
		}
	}
	return path
}

// wslName reports a UNC path on one of WSL's two server names.
func wslName(path string) bool {
	rest, ok := strings.CutPrefix(path, `\\`)
	server, _, _ := strings.Cut(rest, `\`)
	server = strings.TrimRight(server, ".")
	return ok && (strings.EqualFold(server, "wsl$") || strings.EqualFold(server, "wsl.localhost"))
}

// wslDevice reports an NT device path that is WSL's: its file system, or a network one with a
// WSL server name, as for a mapped drive. Such a path is \Device\, a file system, then for
// some the provider and the drive, each starting with ";", and then the server.
func wslDevice(target string) bool {
	rest, ok := strings.CutPrefix(strings.ToLower(target), `\device\`)
	if !ok {
		return false
	}
	parts := strings.Split(rest, `\`)
	if parts[0] == p9 {
		return true
	}
	network := parts[0] == "mup" || parts[0] == "lanmanredirector"
	for _, part := range parts[1:] {
		if !strings.HasPrefix(part, ";") {
			return network && wslName(`\\`+part)
		}
		if part == ";"+p9 {
			return true
		}
		network = network || strings.Contains(part, ":")
	}
	return false
}

// p9 is the provider of WSL's file system.
const p9 = "p9rdr"

// followWindows is where path leads through its drive or its first link, or "" for neither.
func followWindows(path string, w windowsPaths) string {
	root := windowsVolume(path)
	if len(root) == driveLen {
		switch target := w.drive(root); {
		case wslDevice(target):
			return wslRoot
		case target == "" || strings.HasPrefix(strings.ToLower(target), `\device\`):
		default: // a substituted drive: another path
			return windowsClean(strings.TrimRight(windowsName(target), `\`) + path[len(root):])
		}
	}
	if root == "" {
		return ""
	}
	parts := strings.Split(strings.Trim(path[len(root):], `\`), `\`)
	at := root
	for i, part := range parts {
		if part == "" {
			continue
		}
		parent := at
		at += `\` + part
		target := w.link(at)
		if target == "" {
			continue
		}
		target = windowsName(target)
		switch {
		case windowsVolume(target) != "":
		case strings.HasPrefix(target, `\`):
			target = root + target
		default:
			target = parent + `\` + target
		}
		return windowsClean(strings.TrimRight(target, `\`) + `\` + strings.Join(parts[i+1:], `\`))
	}
	return ""
}

// windowsVolume is the drive or the share that path starts with, or "".
func windowsVolume(path string) string {
	if len(path) >= 2 && path[1] == ':' {
		return path[:2]
	}
	rest, ok := strings.CutPrefix(path, `\\`)
	if !ok {
		return ""
	}
	server, rest, _ := strings.Cut(rest, `\`)
	share, _, _ := strings.Cut(rest, `\`)
	if share == "" {
		return `\\` + server
	}
	return `\\` + server + `\` + share
}

// windowsClean takes "." and ".." out of a path.
func windowsClean(path string) string {
	root := windowsVolume(path)
	var parts []string
	for _, part := range strings.Split(path[len(root):], `\`) {
		switch part {
		case "", ".":
		case "..":
			if len(parts) > 0 {
				parts = parts[:len(parts)-1]
			}
		default:
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return root
	}
	return root + `\` + strings.Join(parts, `\`)
}

func windowsParent(path string) string {
	i := strings.LastIndex(path, `\`)
	if i < len(windowsVolume(path)) {
		return ""
	}
	return path[:i]
}
