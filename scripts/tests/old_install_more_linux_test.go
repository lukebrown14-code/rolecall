package scripts_test

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// archCases are the cases that TestOldInstallArch runs again on a computer that installs the
// Arch package, whose program is in /usr/lib/rolecall and which pacman installs.
var archCases = map[string]func(*testing.T){
	"IsReplaced":                                  TestOldInstallIsReplaced,
	"NothingToReplaceSaysNothing":                 TestOldInstallNothingToReplaceSaysNothing,
	"NoguiV1StaysInTheHomeFolder":                 TestOldInstallNoguiV1StaysInTheHomeFolder,
	"NoguiKeepsTheOwnersFiles":                    TestOldInstallNoguiKeepsTheOwnersFiles,
	"NoguiUpgradesFromOneV1ToTheNext":             TestOldInstallNoguiUpgradesFromOneV1ToTheNext,
	"InACustomPrefix":                             TestOldInstallInACustomPrefix,
	"HomeOnAnotherDisk":                           TestOldInstallHomeOnAnotherDisk,
	"LeftoversOfAStoppedInstall":                  TestOldInstallLeftoversOfAStoppedInstall,
	"StaysUntilV1Works":                           TestOldInstallStaysUntilV1Works,
	"KeepsTheOwnersFilesInTheProgramFolder":       TestOldInstallKeepsTheOwnersFilesInTheProgramFolder,
	"StaysWithoutARecognisedProgram":              TestOldInstallStaysWithoutARecognisedProgram,
	"StopsForAWorkspaceInTheProgramFolder":        TestOldInstallStopsForAWorkspaceInTheProgramFolder,
	"StaysWhenTheOwnersDataOrSettingsUseIt":       TestOldInstallStaysWhenTheOwnersDataOrSettingsUseIt,
	"KeepsAPluginInUse":                           TestOldInstallKeepsAPluginInUse,
	"SaysWhenAKeptPluginCanBeDeleted":             TestOldInstallSaysWhenAKeptPluginCanBeDeleted,
	"StaysBehindALinkedFolder":                    TestOldInstallStaysBehindALinkedFolder,
	"DoesNotFollowLinksInTheProgramFolder":        TestOldInstallDoesNotFollowLinksInTheProgramFolder,
	"StaysWhenTheOwnerChangedHowItStarts":         TestOldInstallStaysWhenTheOwnerChangedHowItStarts,
	"NeverRemovesTheSystemPackage":                TestOldInstallNeverRemovesTheSystemPackage,
	"StaysWhenItCannotBeReadOrChanged":            TestOldInstallStaysWhenItCannotBeReadOrChanged,
	"StoppedPartwayStillWorks":                    TestOldInstallStoppedPartwayStillWorks,
	"KeepsWhatChangesWhileItRuns":                 TestOldInstallKeepsWhatChangesWhileItRuns,
	"StaysWhenTheScriptDoesNotRunAsTheOwner":      TestOldInstallStaysWhenTheScriptDoesNotRunAsTheOwner,
	"StaysWithoutAFullPath":                       TestOldInstallStaysWithoutAFullPath,
	"StaysWhileItRuns":                            TestOldInstallStaysWhileItRuns,
	"EveryDeletionIsAStep":                        TestOldInstallEveryDeletionIsAStep,
	"WithTheRealProgram":                          TestOldInstallWithTheRealProgram,
	"SaysWhenTheRemovalCannotRun":                 TestOldInstallSaysWhenTheRemovalCannotRun,
	"ReadsSettingsWithCare":                       TestOldInstallReadsSettingsWithCare,
	"KeepsAWorkspaceSavedWhileThePackageInstalls": TestOldInstallKeepsAWorkspaceSavedWhileThePackageInstalls,
	"StaysWithAPartlyDamagedList":                 TestOldInstallStaysWithAPartlyDamagedList,
	"StopsWhenTheProgramChanges":                  TestOldInstallStopsWhenTheProgramChanges,
	"NoguiDistrustsAStaleNote":                    TestOldInstallNoguiDistrustsAStaleNote,
	"NoguiKeepsAFileSavedDuringTheSwap":           TestOldInstallNoguiKeepsAFileSavedDuringTheSwap,
	"NoguiRefusesAPrefixReadTwoWays":              TestOldInstallNoguiRefusesAPrefixReadTwoWays,
	"NoguiNeedsTheListOfAV1Release":               TestOldInstallNoguiNeedsTheListOfAV1Release,
	"KeepsWhatNoReleaseHolds":                     TestOldInstallKeepsWhatNoReleaseHolds,
	"StaysWhenSomethingIsMountedThere":            TestOldInstallStaysWhenSomethingIsMountedThere,
	"NoguiAsRoot":                                 TestOldInstallNoguiAsRoot,
	"NoguiInstallsWhereThePrefixClearlyLeads":     TestOldInstallNoguiInstallsWhereThePrefixClearlyLeads,
	"NoguiWorksThroughALinkedBinAndShare":         TestOldInstallNoguiWorksThroughALinkedBinAndShare,
	"NoguiKeepsALauncherBehindALink":              TestOldInstallNoguiKeepsALauncherBehindALink,
	"NoguiStopsForALinkAtTheProgramFolder":        TestOldInstallNoguiStopsForALinkAtTheProgramFolder,
	"NoguiRefusesAFolderItCannotName":             TestOldInstallNoguiRefusesAFolderItCannotName,
	"SaysAPythonCacheCanBeDeleted":                TestOldInstallSaysAPythonCacheCanBeDeleted,
	"StaysForALinkOrLauncherThatNoScriptWrites":   TestOldInstallStaysForALinkOrLauncherThatNoScriptWrites,
	"StaysWhenRunFromACopyOfThePackage":           TestOldInstallStaysWhenRunFromACopyOfThePackage,
	"StaysWhenThePersonCannotStartTheWindow":      TestOldInstallStaysWhenThePersonCannotStartTheWindow,
	"GoesWhenThePackageIsAlreadyInstalled":        TestOldInstallGoesWhenThePackageIsAlreadyInstalled,
	"KeepsAPluginThatMayBeUsed":                   TestOldInstallKeepsAPluginThatMayBeUsed,
	"NoguiReplacesTheFolderForA0xReleaseOnly":     TestOldInstallNoguiReplacesTheFolderForA0xReleaseOnly,
	"StaysForAMountWithAnOddName":                 TestOldInstallStaysForAMountWithAnOddName,
	"StaysWhenTheMountTableIsNotAsExpected":       TestOldInstallStaysWhenTheMountTableIsNotAsExpected,
	"StopsForAMountMadeWhileItRuns":               TestOldInstallStopsForAMountMadeWhileItRuns,
	"NoguiKeepsAFileSavedWhereItStages":           TestOldInstallNoguiKeepsAFileSavedWhereItStages,
	"NoguiKeepsTheOwnersFolderOfThatName":         TestOldInstallNoguiKeepsTheOwnersFolderOfThatName,
	"NoguiLeavesNothingWhenTheDiskFills":          TestOldInstallNoguiLeavesNothingWhenTheDiskFills,
	"NoguiFolderIsNotClosedToOthers":              TestOldInstallNoguiFolderIsNotClosedToOthers,
	"NoguiKeepsACommandSavedDuringTheSwap":        TestOldInstallNoguiKeepsACommandSavedDuringTheSwap,
	"Nogui0xKeepsTheOwnersCommand":                TestOldInstallNogui0xKeepsTheOwnersCommand,
	"NoguiFinishesAStopped0xUpdate":               TestOldInstallNoguiFinishesAStopped0xUpdate,
	"NoguiNamesAFolderThatAKilledUpdateLeft":      TestOldInstallNoguiNamesAFolderThatAKilledUpdateLeft,
	"KeepsAPluginThatALinkedSkillUses":            TestOldInstallKeepsAPluginThatALinkedSkillUses,
	"TellsClientsOfBothPaths":                     TestOldInstallTellsClientsOfBothPaths,
	"AFailedInstallDoesNotContradictItself":       TestOldInstallAFailedInstallDoesNotContradictItself,
	"NoguiRefusesOneFolderForBinAndShare":         TestOldInstallNoguiRefusesOneFolderForBinAndShare,
	"0xKeepsALauncherTheOwnerChanged":             TestOldInstall0xKeepsALauncherTheOwnerChanged,
	"NoguiReplacesAnOldKindOfCommandLink":         TestOldInstallNoguiReplacesAnOldKindOfCommandLink,
	"StaysWhileAHardLinkRuns":                     TestOldInstallStaysWhileAHardLinkRuns,
	"NoguiStoppedBySignalPutsTheOldOneBack":       TestOldInstallNoguiStoppedBySignalPutsTheOldOneBack,
	"Nogui0xKeepsThePreviousOneWhenTheLinkFails":  TestOldInstallNogui0xKeepsThePreviousOneWhenTheLinkFails,
	"NoguiPutsTheOldOneBackFirst":                 TestOldInstallNoguiPutsTheOldOneBackFirst,
	"NoguiKeepsAFolderThatAppearsDuringTheSwap":   TestOldInstallNoguiKeepsAFolderThatAppearsDuringTheSwap,
	"NoguiStopsWhenItCannotListItsFiles":          TestOldInstallNoguiStopsWhenItCannotListItsFiles,
	"Nogui0xReplacesTheScriptsOwnCommand":         TestOldInstallNogui0xReplacesTheScriptsOwnCommand,
	"NoguiKeepsANoteThatSomebodyWroteIn":          TestOldInstallNoguiKeepsANoteThatSomebodyWroteIn,
	"NoguiKeepsAFileSavedAsItStages":              TestOldInstallNoguiKeepsAFileSavedAsItStages,
	"NoguiStaysWhenRunFromACopy":                  TestOldInstallNoguiStaysWhenRunFromACopy,
	"NoguiStoppedPartwayFinishesNextTime":         TestOldInstallNoguiStoppedPartwayFinishesNextTime,
	"NoguiKeepsAFileSavedInALeftover":             TestOldInstallNoguiKeepsAFileSavedInALeftover,
	"NoguiKeepsAFileChangedAsItDeletes":           TestOldInstallNoguiKeepsAFileChangedAsItDeletes,
}

// TestOldInstallArch runs each case for the Arch package. See newOldMachine.
func TestOldInstallArch(t *testing.T) {
	t.Parallel()
	for name, test := range archCases {
		t.Run(name, test)
	}
}

// A case that is written for the .deb and left out of archCases would not be tried on Arch.
func TestOldInstallArchRunsEveryCase(t *testing.T) {
	t.Parallel()
	// These need no old install, or look at a package or at the harness itself.
	other := []string{
		"Arch", "ArchRunsEveryCase", "PackageHoldsTheReleasedList", "ArchPackageHoldsTheReleasedList",
		"NoguiArchiveHoldsTheReleasedList", "PackageCanBeInspected", "ScriptMayNotLeaveTheTemporaryFolder",
		"PluginSettingsAreValid", "LauncherIsReadWithoutAShell", "FixtureMatchesTheReleases",
		"ReleasedListIsComplete", "TestsRefuseARealHomeFolder",
	}
	files, err := filepath.Glob("old_install_*_test.go")
	must(t, err)
	found := 0
	for _, file := range files {
		source, err := os.ReadFile(file)
		must(t, err)
		for _, part := range regexp.MustCompile(`(?m)^func TestOldInstall(\w+)\(`).FindAllStringSubmatch(string(source), -1) {
			found++
			if archCases[part[1]] == nil && !slices.Contains(other, part[1]) {
				t.Errorf("TestOldInstall%s is not in archCases", part[1])
			}
		}
	}
	if found < len(archCases) {
		t.Errorf("found %d tests and %d cases", found, len(archCases))
	}
}

// The list has only 0.x releases, so a V1 build without a window has to know its own files by
// what the script noted when it installed them.
func TestOldInstallNoguiUpgradesFromOneV1ToTheNext(t *testing.T) {
	t.Parallel()
	upgrade := func(m *oldMachine, version string) (string, error) {
		t.Helper()
		files := m.noguiFiles(version)
		files[releasedList] = oldReleaseList(m.t)
		m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(m.t, files))
		return m.installV1("ROLECALL_VARIANT=nogui", "ROLECALL_VERSION="+version)
	}
	for name, before := range map[string]func(*oldMachine){
		"first installed as V1": func(*oldMachine) {},
		"once a 0.x install":    func(m *oldMachine) { m.installOld("v0.11.2", smallRelease...) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			before(m)
			for _, version := range []string{"v1.0.0", "v1.0.1", "v1.1.0"} {
				out, err := upgrade(m, version)
				if err != nil {
					t.Fatalf("install %s: %v\n%s", version, err, out)
				}
				if got, err := m.byName(); err != nil || got != "rolecall "+version {
					t.Fatalf("rolecall by name gives %q, %v after %s\n%s", got, err, version, out)
				}
			}
			// A file the Owner changes, or adds, since that install still stops the next one.
			for _, path := range []string{"plugin/templates/brand.typ", "plugin/mine.typ"} {
				kept, err := os.ReadFile(m.program(path))
				write(t, m.program(path), "mine", 0o644)
				state := m.snapshot()
				out, installErr := upgrade(m, "v1.2.0")
				if installErr == nil {
					t.Errorf("want the update to stop for %s\n%s", path, out)
				}
				m.assertSame(state, out)
				m.assertNamed(m.program(path), out)
				if err == nil {
					write(t, m.program(path), string(kept), 0o644)
				} else {
					must(t, os.Remove(m.program(path)))
				}
			}
		})
	}
	t.Run("a note of another program is not one", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		if out, err := upgrade(m, "v1.0.0"); err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		write(t, m.program("rolecall"), "#!/bin/sh\necho rolecall vdev\n", 0o755)
		state := m.snapshot()
		out, err := upgrade(m, "v1.0.1")
		if err == nil {
			t.Errorf("want the update to stop\n%s", out)
		}
		m.assertSame(state, out)
		m.assertNamed(m.program("rolecall"), out)
	})
}

// A Plugin that stayed for a setting or a link is not recognised again, so the Owner is told, once,
// that deleting it is theirs to do.
func TestOldInstallSaysWhenAKeptPluginCanBeDeleted(t *testing.T) {
	t.Parallel()
	m := newSmallOldInstallInUse(t)
	out, err := m.installV1()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	for _, want := range []string{
		"Once nothing uses " + m.program("plugin") + ", you can delete it yourself.",
		"Running this again will not remove it.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q\n%s", want, out)
		}
	}
}

// The steps are only a fair way to stop the removal if nothing is deleted without one.
func TestOldInstallEveryDeletionIsAStep(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*testing.T) *oldMachine{
		"small": newSmallOldInstall, "Plugin in use": newSmallOldInstallInUse,
		"whole": func(t *testing.T) *oldMachine {
			m := newOldMachine(t)
			m.installOld("v0.11.2")
			return m
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := prepare(t)
			before := m.snapshot()
			m.stopAt(0, "")
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			steps := m.stepsTaken()
			after := m.snapshot()
			gone := 0
			for key := range before {
				if _, left := after[key]; left {
					continue
				}
				gone++
				path := filepath.Join(m.dir, key)
				if !slices.ContainsFunc(steps, func(step []string) bool { return slices.Contains(step, path) }) {
					t.Errorf("%s was deleted without a step\n%s", path, out)
				}
			}
			if gone == 0 {
				t.Fatalf("nothing was removed\n%s", out)
			}
		})
	}
}

// If the installed program cannot do the removal, nothing goes and the Owner is told.
func TestOldInstallSaysWhenTheRemovalCannotRun(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	write(t, m.packaged("opt/rolecall/rolecall"), "#!/bin/sh\n[ \"$1\" = --version ] || exit 2\necho rolecall "+newVersion+"\n", 0o755)
	before := m.snapshot()
	out, err := m.installV1()
	if err != nil {
		t.Fatalf("the package is installed, so the install succeeds: %v\n%s", err, out)
	}
	m.assertSame(before, out)
	if !strings.Contains(out, "could not be dealt with") {
		t.Errorf("want the Owner told\n%s", out)
	}
}

// builtRolecall is the real program of this checkout, built as a release builds it.
var builtRolecall = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "rolecall-built")
	if err != nil {
		return nil, err
	}
	testenv.RegisterCleanup(func() { _ = os.RemoveAll(dir) })
	binary := filepath.Join(dir, "rolecall")
	cmd := exec.Command("go", "build", "-tags", "nogui", "-ldflags", "-X main.version="+newVersion, "-o", binary, "../../cmd/rolecall")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, &os.PathError{Op: "go build: " + string(out), Path: binary, Err: err}
	}
	return os.ReadFile(binary)
})

// The other cases run the removal code from a copy of this test. These run cmd/rolecall itself.
func TestOldInstallWithTheRealProgram(t *testing.T) {
	t.Parallel()
	real := func(t *testing.T) string {
		t.Helper()
		binary, err := builtRolecall()
		must(t, err)
		return string(binary)
	}
	t.Run("package", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		write(t, m.packaged("opt/rolecall/rolecall"), real(t), 0o755)
		m.installOld("v0.11.2")
		write(t, m.program("notes.md"), "mine", 0o644)
		before := m.snapshot()
		out, err := m.installV1()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		// This copy is in a temporary folder, so it is not the installed package and removes
		// nothing. Only a real system install can remove, which the Docker trial covers.
		m.assertNothingGoes(before, out, `(?i)not the installed`)
	})
	t.Run("without a window", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		files := m.noguiFiles(newVersion)
		files["rolecall"], files[releasedList] = real(t), oldReleaseList(t)
		m.publish("rolecall_nogui_linux_amd64.tar.gz", archive(t, files))
		m.installOld("v0.11.2", smallRelease...)
		for _, run := range []string{"from 0.x", "from V1"} {
			out, err := m.installV1("ROLECALL_VARIANT=nogui")
			if err != nil {
				t.Fatalf("install %s: %v\n%s", run, err, out)
			}
		}
		write(t, m.program("notes.md"), "mine", 0o644)
		before := m.snapshot()
		out, err := m.installV1("ROLECALL_VARIANT=nogui")
		if err == nil {
			t.Errorf("want the update to stop\n%s", out)
		}
		m.assertSame(before, out)
		m.assertNamed(m.program("notes.md"), out)
	})
}

// The build without a window carries the list too, so that an update can tell a changed file.
func TestOldInstallNoguiArchiveHoldsTheReleasedList(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.stub("go", `while [ "$1" != -o ]; do shift; done
echo fictional > "$2"`)
	for _, tool := range []string{"gzip", "install"} {
		if !exists(filepath.Join(m.tools, tool)) {
			link(t, realTool(t, tool), filepath.Join(m.tools, tool))
		}
	}
	out, err := m.runScript("../package-linux.sh", []string{"--version", "1.0.0", "--arch", "amd64", "--variant", "nogui", "--out", filepath.Join(m.dir, "dist")})
	if err != nil {
		t.Fatalf("package-linux.sh: %v\n%s", err, out)
	}
	assertReleasedList(t, unpacked(t, filepath.Join(m.dir, "dist", "rolecall_nogui_linux_amd64.tar.gz"), releasedList))
}

// The Arch package carries the list beside its program. This runs package() of the PKGBUILD with
// the real install, ln and sed, on folders of its own.
func TestOldInstallArchPackageHoldsTheReleasedList(t *testing.T) {
	t.Parallel()
	bash := realTool(t, "bash")
	source, err := filepath.Abs("../..")
	must(t, err)
	src, pkg := t.TempDir(), t.TempDir()
	write(t, filepath.Join(src, "rolecall-install", "LICENSES.chromium.html"), "fictional", 0o644)
	cmd := exec.Command(bash, "-euc", `. "$1/packaging/arch/PKGBUILD"; package`, "bash", source)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "ROLECALL_SOURCE_DIR=" + source, "srcdir=" + src, "pkgdir=" + pkg}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("package(): %v\n%s", err, out)
	}
	list, err := os.ReadFile(filepath.Join(pkg, "usr/lib/rolecall", releasedList))
	must(t, err)
	assertReleasedList(t, list)
}

// unpacked is the file name in a .tar.gz.
func unpacked(t *testing.T, path, name string) []byte {
	t.Helper()
	file, err := os.Open(path)
	must(t, err)
	defer func() { _ = file.Close() }()
	zip, err := gzip.NewReader(file)
	must(t, err)
	tape := tar.NewReader(zip)
	for {
		header, err := tape.Next()
		if err != nil {
			t.Fatalf("no %s in %s: %v", name, path, err)
		}
		if header.Name == name {
			content, err := io.ReadAll(tape)
			must(t, err)
			return content
		}
	}
}

func assertReleasedList(t *testing.T, got []byte) {
	t.Helper()
	want, err := os.ReadFile(filepath.Join(oldTestdata, "released-files.txt"))
	must(t, err)
	if string(got) != string(want) {
		t.Errorf("the packed list is not the one in testdata (%d bytes, want %d)", len(got), len(want))
	}
}

// Settings that only contain the program folder, and files that would never answer.
func TestOldInstallReadsSettingsWithCare(t *testing.T) {
	t.Parallel()
	const config = ".config/rolecall/config.toml"
	t.Run("Downloads is the home folder", func(t *testing.T) {
		t.Parallel()
		m := newOldMachine(t)
		m.installOld("v0.11.2", smallRelease...)
		write(t, m.owner(config), "downloads = \"~\"\n", 0o600)
		before := m.snapshot()
		out, err := m.installV1()
		if err != nil {
			t.Fatalf("install: %v\n%s", err, out)
		}
		m.assertRemoved(before, out)
	})
	for name, use := range map[string]func(*oldMachine){
		"Workspace is the home folder": func(m *oldMachine) { write(m.t, m.owner(config), "workspace = \"~\"\n", 0o600) },
		"Downloads is in the program folder": func(m *oldMachine) {
			write(m.t, m.owner(config), "downloads = \"~/.local/share/rolecall/mine\"\n", 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			use(m)
			before := m.snapshot()
			out, _ := m.installV1()
			m.assertNothingGoes(before, out, m.owner(config))
		})
	}
	// A pipe would keep the reader waiting for ever.
	for _, path := range []string{config, ".claude.json"} {
		t.Run("pipe at "+path, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			must(t, os.Remove(m.owner(path)))
			must(t, syscall.Mkfifo(m.owner(path), 0o600))
			before := m.snapshot()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.pluginInUse = true
			m.assertRemoved(before, out, m.program("plugin"))
		})
	}
}

// The check before the package is installed cannot see what is saved while it installs.
func TestOldInstallKeepsAWorkspaceSavedWhileThePackageInstalls(t *testing.T) {
	t.Parallel()
	for _, mark := range []string{"rolecall.sqlite", "workspace.json"} {
		t.Run(mark, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			saved := m.program("jobs/" + mark)
			before := m.snapshot()
			m.meanwhile(`mkdir -p "`+filepath.Dir(saved)+`"; cp "$new" "`+saved+`"`, "fictional records")
			m.duringThePackageInstall()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			maps.Copy(before, m.tree(filepath.Dir(saved), filepath.Dir(saved)))
			m.assertNothingGoes(before, out, filepath.Dir(saved))
		})
	}
}

// One line that is not as it should be, and nothing in the list is trusted.
func TestOldInstallStaysWithAPartlyDamagedList(t *testing.T) {
	t.Parallel()
	for name, line := range map[string]string{
		"not a line":          "404: Not Found",
		"a path that goes up": strings.Repeat("0", 64) + "  v0.11.2/../../Documents/cv.md",
		"a full path":         strings.Repeat("0", 64) + "  v0.11.2//etc/passwd",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newOldMachine(t)
			m.installOld("v0.11.2", smallRelease...)
			write(t, m.packaged("opt/rolecall/"+releasedList), oldReleaseList(t)+line+"\n", 0o644)
			before := m.snapshot()
			out, err := m.installV1()
			if err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			m.assertSame(before, out)
			m.assertToldNothingGoes(out)
		})
	}
}

// A program that changes while the old install is being removed stops the removal, although each
// file left to remove is still a released one.
func TestOldInstallStopsWhenTheProgramChanges(t *testing.T) {
	t.Parallel()
	m := newSmallOldInstall(t)
	path := m.program("rolecall")
	before := m.snapshot()
	m.meanwhile(`rm -f "`+path+`"; cp -p "$new" "`+path+`"`, "#!/bin/sh\necho rolecall vmine\n")
	m.stopAt(1, "after") // the launcher is gone, the icon and the command are not
	out, err := m.installV1()
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if steps := m.stepsTaken(); len(steps) != 1 {
		t.Errorf("%d things were deleted, want only the launcher: %q\n%s", len(steps), steps, out)
	}
	maps.Copy(before, m.tree(path, path))
	delete(before, m.key(m.launcher()))
	m.assertSame(before, out)
	m.assertNamed(path, out)
	m.assertWorkingRolecall(out)
}

// A note left by another install does not make the Owner's files Rolecall's.
func TestOldInstallNoguiDistrustsAStaleNote(t *testing.T) {
	t.Parallel()
	m := newOldMachine(t)
	m.installOld("v0.11.2", smallRelease...)
	write(t, m.program("plugin/templates/mine.typ"), "mine", 0o644)
	write(t, m.program("installed-files.txt"), fmt.Sprintf("%x  plugin/templates/mine.typ\n%x  rolecall\n", sha256.Sum256([]byte("mine")), sha256.Sum256([]byte("another program"))), 0o644)
	m.publishNogui()
	before := m.snapshot()
	out, err := m.installV1("ROLECALL_VARIANT=nogui")
	if err == nil {
		t.Errorf("want the update to stop\n%s", out)
	}
	m.assertSame(before, out)
	m.assertNamed(m.program("plugin/templates/mine.typ"), out)
}
