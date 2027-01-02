// Package oldinstall deals with the program that the 0.x install script put in a Linux home
// folder, once V1 is installed (ADR-0025). It deletes files from people's home folders, so the
// rule everywhere is: when in doubt, delete nothing and say so.
//
// One file is deleted only if it is byte for byte what a Rolecall release had at that path, in a
// folder whose program is that same release. scripts/install.sh runs it, as the Owner and never
// through sudo, and only after the new package answers with its version:
//
//	rolecall old-install remove   take away the old program beside a system package
//	rolecall old-install check    refuse an update without a window that would delete a file
//
// The tests are in scripts/tests/old_install_linux_test.go. They run the script and this code
// against temporary home folders.
package oldinstall
