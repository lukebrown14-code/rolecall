package testenv

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// BuildTools are stand-ins for the programs a Build runs, so a test needs none of them
// installed. FakeBuildTools makes them the only programs on PATH.
//
// pandoc prints its input back. typst writes the Typst source it was given into the
// PDF, so a test can read what would have been compiled. pdftotext and pdffonts are
// absent, as on a machine without poppler, until PDFText adds pdftotext.
type BuildTools struct {
	t   testing.TB
	dir string
}

// The stubs name their own programs by path: PATH holds only the stubs.
var buildStubs = map[string]string{
	"pandoc": failStub("pandoc") + `exec /bin/cat`,
	"typst": failStub("typst") + `src= out=
for arg; do src=$out; out=$arg; done
{ echo '%PDF-1.4'; /bin/cat "$src"; } > "$out"`,
}

// failStub makes a stub fail once Fail or FailOn has said so.
func failStub(name string) string {
	return `if [ -f "$dir/` + name + `.fail" ]; then
  case "$*" in *"$(/bin/cat "$dir/` + name + `.on")"*) /bin/cat "$dir/` + name + `.fail" >&2; exit 1;; esac
fi
`
}

const pdftotextStub = `exec /bin/cat "$dir/pdf.txt"`

// The stubs are programs, and private like every file a test makes.
const (
	stubMode os.FileMode = 0o700
	dataMode os.FileMode = 0o600
)

// FakeBuildTools installs the stand-ins for the length of the test.
func FakeBuildTools(t testing.TB) *BuildTools {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the pandoc, typst and pdftotext stand-ins are shell scripts; PDFs on Windows are #534")
	}
	tools := &BuildTools{t: t, dir: t.TempDir()}
	for name, body := range buildStubs {
		tools.stub(name, body)
	}
	t.Setenv("PATH", tools.dir)
	return tools
}

// stub writes one program: it logs its arguments, then runs body with $dir set.
func (b *BuildTools) stub(name, body string) {
	b.t.Helper()
	script := "#!/bin/sh\ndir='" + b.dir + "'\n" + `printf '%s\n' "$@" >> "$dir/` + name + `.args"` + "\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(b.dir, name), []byte(script), stubMode); err != nil {
		b.t.Fatal(err)
	}
}

func (b *BuildTools) write(name, text string) {
	b.t.Helper()
	if err := os.WriteFile(filepath.Join(b.dir, name), []byte(text), dataMode); err != nil {
		b.t.Fatal(err)
	}
}

// PDFText adds pdftotext, which reads text back from every PDF.
func (b *BuildTools) PDFText(text string) {
	b.t.Helper()
	b.write("pdf.txt", text)
	b.stub("pdftotext", pdftotextStub)
}

// Fail makes pandoc or typst exit 1, printing message on stderr.
func (b *BuildTools) Fail(tool, message string) {
	b.t.Helper()
	b.FailOn(tool, "", message)
}

// FailOn is Fail for only the runs whose arguments hold arg.
func (b *BuildTools) FailOn(tool, arg, message string) {
	b.t.Helper()
	b.write(tool+".on", arg)
	b.write(tool+".fail", message)
}

// Args are every argument a program was run with, over all its runs; none means it
// never ran.
func (b *BuildTools) Args(tool string) []string {
	b.t.Helper()
	data, err := os.ReadFile(filepath.Join(b.dir, tool+".args"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		b.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}
