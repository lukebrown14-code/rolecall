package store

import (
	"strings"
	"testing"
)

func TestWindowsPathLeadsIntoWSL(t *testing.T) {
	t.Parallel()
	// What a computer with WSL might say: links, drives and the system's own names.
	links := map[string]string{
		`C:\Users\sam\link`:     `\\wsl.localhost\Ubuntu\home\sam`,
		`C:\Users\sam\junction`: `\??\UNC\wsl$\Ubuntu\home\sam`,
		`C:\Users\sam\first`:    `second`,
		`C:\Users\sam\second`:   `..\sam\link`,
		`C:\Users\sam\round`:    `C:\Users\sam\round`,
		`C:\Users\sam\local`:    `D:\rolecall`,
		`C:\rooted`:             `\Users\sam\link`,
		`\\server\share\link`:   `\\wsl$\Ubuntu\home`,
	}
	drives := map[string]string{
		"C:": `\Device\HarddiskVolume3`,
		"P:": `\Device\LanmanRedirector\;P:000000000001e8a1\server\share\p9rdr`,
		"Q:": `\Device\Mup\;LanmanRedirector\;Q:000000000001e8a1\server\share\;p9rdr`,
		"R:": `\Device\P9Rdr\;R:000000000001e8a1\server\share`,
		"D:": `\Device\HarddiskVolume4`,
		"S:": `\??\C:\Users\sam\link`,
		"T:": `\??\C:\Users\sam`,
		"W:": `\Device\LanmanRedirector\;W:000000000001e8a1\wsl$\Ubuntu`,
		"X:": `\Device\Mup\;P9Rdr\;X:000000000001e8a1\wsl.localhost\Ubuntu`,
		"Y:": `\Device\Mup\;LanmanRedirector\;Y:000000000001e8a1\server\wsl`,
		"Z:": `\Device\Mup\;Z:000000000001e8a1\WSL.LOCALHOST\Ubuntu`,
	}
	finals := map[string]string{
		`C:\Users\sam\other`: `\\?\UNC\wsl.localhost\Ubuntu\home`,
		`C:\Users\sam`:       `\\?\C:\Users\sam`,
		`N:\`:                `\Device\Mup\wsl$\Ubuntu`,
		`N:`:                 `\Device\Mup\wsl$\Ubuntu`,
	}
	system := windowsPaths{
		link:  func(path string) string { return links[path] },
		drive: func(drive string) string { return drives[drive] },
		final: func(path string) string { return finals[path] },
	}
	for path, want := range map[string]bool{
		`\\wsl$\Ubuntu\home\sam\rolecall`:       true,
		`\\WSL$\Ubuntu`:                         true,
		`//wsl.localhost/Ubuntu/home`:           true,
		`\/Wsl.LocalHost\Ubuntu`:                true,
		`\\wsl.localhost.\Ubuntu`:               true,
		`\\?\UNC\wsl$\Ubuntu\home`:              true,
		`//?/unc/wsl.localhost/Ubuntu`:          true,
		`\\wsl$`:                                true,
		`C:\Users\sam\link\rolecall`:            true,
		`C:\Users\sam\junction`:                 true,
		`C:\Users\sam\first\rolecall`:           true,
		`C:\rooted`:                             true,
		`\\server\share\link\rolecall`:          true,
		`S:\rolecall`:                           true,
		`T:\link`:                               true,
		`W:\home\sam`:                           true,
		`X:\`:                                   true,
		`Z:\home`:                               true,
		`N:\home\sam`:                           true,
		`C:\Users\sam\other\not-made-yet`:       true,
		`C:\Users\sam\rolecall`:                 false,
		`C:\Users\sam\wsl`:                      false,
		`C:\wsl$\rolecall`:                      false,
		`C:\Users\sam\wsl.localhost\Ubuntu`:     false,
		`C:\Users\sam\local`:                    false,
		`C:\Users\sam\round`:                    false,
		`D:\rolecall`:                           false,
		`T:\rolecall`:                           false,
		`Y:\home`:                               false,
		`\\server\share\rolecall`:               false,
		`\\server\wsl$\rolecall`:                false,
		`\\wsl\share`:                           false,
		`\\wsl.example.com\share`:               false,
		`\\?\C:\Users\sam`:                      false,
		`\\?\Volume{00000000-0000}\wsl$\Ubuntu`: false,
		`\\?\UNC\server\share\wsl.localhost`:    false,
	} {
		if got := windowsPathLeadsIntoWSL(path, system); got != want {
			t.Errorf("%s: inside WSL = %v, want %v", path, got, want)
		}
	}
}

func TestRefuseWSLSaysHowToMove(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	t.Cleanup(SimulateInsideWSL(dir))
	err := RefuseWSL(dir + "/ws")
	if err == nil {
		t.Fatal("not refused")
	}
	for _, step := range []string{"inside WSL", "Nothing was changed", "Save backup", "Copy that backup folder to Windows", "Restore a copy", "only one of the two"} {
		if !strings.Contains(err.Error(), step) {
			t.Errorf("%q does not say %q", err, step)
		}
	}
}
