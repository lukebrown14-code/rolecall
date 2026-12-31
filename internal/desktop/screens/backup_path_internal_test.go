package screens

import "testing"

func TestOnlyPickedRestoreSourceMayUseWSL(t *testing.T) {
	for _, path := range []string{`\\wsl$\Ubuntu\backup`, `\\wsl.localhost\Ubuntu\home\backup`, `//WSL.LOCALHOST/Ubuntu/backup`} {
		if !allowedBackupPath(path, true) || allowedBackupPath(path, false) {
			t.Error(path)
		}
	}
	for _, path := range []string{`\\wsl$.example\Ubuntu\backup`, `\\wsl.localhost.example\share`, `\\?\UNC\server\share`, `//./pipe/name`, `\device\Mup\server`} {
		if allowedBackupPath(path, true) {
			t.Error(path)
		}
	}
	for _, path := range []string{`C:\Users\Owner\backup`, `D:/Backups`, `/home/owner/backup`} {
		if !allowedBackupPath(path, false) {
			t.Error(path)
		}
	}
}
