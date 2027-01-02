// Package oldinstall deals with the program that the 0.x install script put in a Linux home
// folder, once V1 is installed (ADR-0025). It deletes files from people's home folders, so the
// rule everywhere is: when in doubt, delete nothing and say so.
//
// One file is deleted only if it is byte for byte what a Rolecall release had at that path, in a
// folder whose program is that same release, and only if its path is one a release can hold
// (eligible). Nothing is deleted where something is mounted, through a link in the program folder,
// or from an install of another user (guard.go). Beside a system package, nothing is deleted as
// root or through any link. Nothing is deleted as a whole: removeIf takes one file, link or empty
// folder, and looks at it again just before. scripts/install.sh runs it:
//
//	rolecall old-install remove             take away the old program beside a system package
//	rolecall old-install check SHARE BIN    refuse an update without a window that would replace a file
//	rolecall old-install link SHARE BIN     point the command at the new program of that update
//	rolecall old-install tidy SHARE BIN     after that update, delete the previous install file by file
//
// The tests are in scripts/tests/old_install*_linux_test.go. They run the script and this code
// against temporary home folders.
package oldinstall
