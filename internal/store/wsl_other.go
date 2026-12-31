//go:build !windows

package store

// Only the Windows app refuses WSL: Rolecall running inside WSL opens its own folders.
func systemLeadsInsideWSL(string) bool { return false }
