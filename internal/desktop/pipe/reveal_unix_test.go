//go:build !windows

package pipe

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRevealUsesTheNativeFileManagerThroughThePipe(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux file manager contract")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "gdbus.log")
	program := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$ROLECALL_TEST_REVEAL_LOG\"\n"
	if err := os.WriteFile(filepath.Join(bin, "gdbus"), []byte(program), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("ROLECALL_TEST_REVEAL_LOG", log)
	file := filepath.Join(dir, "space , quote ' 中文.pdf")
	if err := os.WriteFile(file, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (&Pipe{}).Reveal(file); err != nil {
		t.Fatalf("Reveal: %v", err)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "FileManager1.ShowItems") || !strings.Contains(string(b), "%E4%B8%AD%E6%96%87") {
		t.Fatalf("native file manager arguments = %q", b)
	}
}
