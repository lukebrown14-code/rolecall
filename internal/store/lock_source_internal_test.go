package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// unlocked are the exported functions that write without the Workspace lock, each with a
// reason. Nothing else may.
var unlocked = map[string]bool{
	// Takes its database snapshot under the lock, then copies to a new folder outside the
	// Workspace without it.
	"Backup": true, "BackupReport": true,
	"RestoreBackup": true, "RestoreBackupReport": true, // publish a new folder, never write to a live Workspace
	// These make a Workspace in an empty folder, so no one else has it open yet.
	"InitializeWorkspace": true, "InitializeStarterWorkspace": true,
	// Appends to the activity log, which has a lock of its own so a record never waits for
	// a write (ADR-0019). A call to it is not a write of the Workspace's records either.
	"RecordActivity": true,
	// Writes nothing: it opens a kept ad read-only, with OpenFile so a link is not followed.
	"FetchedAd": true,
}

// ownLock are the functions in unlocked a locked or unlocked caller may call freely: they
// take a lock of their own.
var ownLock = map[string]bool{"RecordActivity": true}

// A write that skips the lock can lose another program's, and no test of that write alone
// would show it. So this follows the calls in this package's source from each exported
// function, and fails when one reaches the disk with none of the functions that
// take the lock (lock.go) on the way.
func TestNoWriteSkipsTheWorkspaceLock(t *testing.T) {
	t.Parallel()
	p := parseStore(t)
	for _, name := range slices.Sorted(maps.Keys(p.funcs)) {
		if !ast.IsExported(name) || unlocked[name] {
			continue
		}
		if way := p.writes(name, true, nil); way != "" {
			t.Errorf("%s writes without the Workspace lock (%s): do the change inside s.exclusively or writing (lock.go)", name, way)
		}
	}
	for name := range unlocked {
		if p.writes(name, true, nil) == "" {
			t.Errorf("%s no longer writes without the lock: take it out of unlocked", name)
		}
	}
}

// The check above is only worth having while it can fail.
func TestTheSourceCheckSeesAWriteWithoutTheLock(t *testing.T) {
	t.Parallel()
	p := storeSource{funcs: map[string]storeFunc{}}
	file, err := parser.ParseFile(token.NewFileSet(), "new.go", `package store
func (s *Store) Forgot() error { return s.deep() }
func (s *Store) deep() error { return atomicWrite(s.files, "", nil, 0) }
func (s *Store) Direct() error { return os.WriteFile("", nil, 0) }
func (s *Store) Half() error { _ = s.exclusively(func(s *Store) error { return s.deep() }); return s.deep() }
func (s *Store) Locked() error { return s.exclusively(func(s *Store) error { return s.deep() }) }
func (s *Store) Reads() error { return look(nil) }
func look(files FileSystem) error { return files.Mkdir("", 0) }
func (s *Store) Disk() error { return made(nil) }
func made(files FileSystem) error { return fsOrOS(files).Mkdir("", 0) }
func atomicWrite(files FileSystem, path string, data []byte, mode int) error { return files.Rename("", "") }
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	p.add(file)
	for name, want := range map[string]bool{"Forgot": true, "Direct": true, "Half": true, "Locked": false, "Reads": false, "Disk": true} {
		if got := p.writes(name, true, nil) != ""; got != want {
			t.Errorf("%s: writes without the lock = %v, want %v", name, got, want)
		}
	}
}

// storeFunc is one function or method of this package. files is the place of its FileSystem
// parameter, given a plain nil at which it only looks; or -1.
type storeFunc struct {
	body   *ast.BlockStmt
	method bool // of Store
	files  int
}

type storeSource struct{ funcs map[string]storeFunc }

// parseStore reads this package's source, but not its tests or the lock itself.
func parseStore(t *testing.T) storeSource {
	t.Helper()
	p := storeSource{funcs: map[string]storeFunc{}}
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source: %v", err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "lock") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		p.add(file)
	}
	return p
}

func (p storeSource) add(file *ast.File) {
	for _, decl := range file.Decls {
		f, ok := decl.(*ast.FuncDecl)
		if !ok || f.Body == nil {
			continue
		}
		found := storeFunc{body: f.Body, files: -1}
		if f.Recv != nil {
			switch recv := receiver(f); recv {
			case "osFiles", "deferredFiles":
				continue // the disk itself: diskCalls names these
			default:
				found.method = recv == "Store"
			}
		}
		at := 0
		for _, param := range f.Type.Params.List {
			if typ, ok := param.Type.(*ast.Ident); ok && typ.Name == "FileSystem" {
				found.files = at
			}
			at += max(1, len(param.Names))
		}
		if usesOS(f.Body) {
			found.files = -1 // nil there means the disk itself
		}
		p.funcs[f.Name.Name] = found
	}
}

// usesOS says whether body turns a nil FileSystem into the disk.
func usesOS(body *ast.BlockStmt) (found bool) {
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if name, _ := calledName(call.Fun); name == "fsOrOS" {
				found = true
			}
		}
		return !found
	})
	return found
}

func receiver(f *ast.FuncDecl) string {
	typ := f.Recv.List[0].Type
	if star, ok := typ.(*ast.StarExpr); ok {
		typ = star.X
	}
	if name, ok := typ.(*ast.Ident); ok {
		return name.Name
	}
	return ""
}

// diskCalls change the disk: through a FileSystem, or the os package.
var diskCalls = []string{"CreateTemp", "Rename", "Remove", "RemoveAll", "Mkdir", "MkdirAll"}

var osCalls = append([]string{"WriteFile", "Create", "OpenFile", "Chmod", "Chtimes", "Link", "Symlink", "Truncate"}, diskCalls...)

// writes is the calls by which name reaches a write to the disk, or "" when it reaches none.
// With outside, what is called under the lock does not count.
func (p storeSource) writes(name string, outside bool, seen map[string]bool) (way string) {
	if seen == nil {
		seen = map[string]bool{}
	}
	if seen[name] {
		return ""
	}
	seen[name] = true
	ast.Inspect(p.funcs[name].body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || way != "" {
			return way == ""
		}
		called, pkg := calledName(call.Fun)
		switch {
		case outside && slices.Contains([]string{"exclusively", "Exclusively", "writing", "holdingLock"}, called):
			return false
		case pkg == "os" && slices.Contains(osCalls, called), pkg != "os" && slices.Contains(diskCalls, called):
			way = name + " → " + called
		case pkg == "os":
		default:
			f, ours := p.funcs[called]
			if !ours || ownLock[called] || f.files >= 0 && f.files < len(call.Args) && isNil(call.Args[f.files]) {
				return true
			}
			if next := p.writes(called, outside, seen); next != "" {
				way = name + " → " + next
			}
		}
		return way == ""
	})
	return way
}

// calledName is the last part of what is called, and the plain name before its dot, if any.
func calledName(fun ast.Expr) (name, before string) {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name, ""
	case *ast.SelectorExpr:
		if x, ok := f.X.(*ast.Ident); ok {
			before = x.Name
		}
		return f.Sel.Name, before
	case *ast.IndexExpr: // a generic function with its type given
		return calledName(f.X)
	}
	return "", ""
}

func isNil(e ast.Expr) bool {
	name, ok := e.(*ast.Ident)
	return ok && name.Name == "nil"
}
