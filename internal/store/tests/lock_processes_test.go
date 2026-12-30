package store_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The Workspace lock as other programs meet it. Each program here is a process of its own,
// which runs this test binary as lockProgram. Every promise holds on each system Rolecall
// supports, so nothing here asks how the lock is made.

const (
	// lockProgramEnv is the Workspace that a run of this test binary is to open as lockProgram.
	lockProgramEnv = "ROLECALL_TEST_LOCK_PROGRAM"
	lockName       = ".rolecall-lock"
	// busyWait is how long the Owner is told that a write waits for another program.
	busyWait = 10 * time.Second
	// promptly bounds what must not wait for the lock. It is far under busyWait, and long
	// enough for a slow runner.
	promptly = 5 * time.Second
	// stillWaiting is how long a write is watched to see that it waits.
	stillWaiting = 300 * time.Millisecond
	countRounds  = 40
)

func needsWorkspaceLock(t *testing.T) {
	t.Helper()
	testenv.SkipOnWindows(t, "Windows has no Workspace lock yet (#503)")
}

// lockProgram opens the Workspace at root and does what each line of its input says,
// answering each with one line. It ends with its input, so it never outlives the test.
func lockProgram(root string) (exitCode int) {
	s, err := store.OpenWorkspace(root)
	if err != nil {
		fmt.Println("error", err)
		return 1
	}
	defer s.Close()
	fmt.Println("open")
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		command, arg, _ := strings.Cut(in.Text(), " ")
		switch command {
		case "hold": // until the next line
			err = s.Exclusively(context.Background(), func(*store.Store) error {
				fmt.Println("held")
				if in.Scan(); in.Text() == "crash" {
					os.Exit(3) // no deferred call runs
				}
				return nil
			})
		case "add": // a Track, as every other write does: with the full wait for the lock
			err = s.AddTrack(arg)
		case "read":
			err = readWorkspace(s, root)
		case "count":
			err = count(s, arg)
		default:
			err = errors.New("unknown command " + command)
		}
		switch {
		case err == nil:
			fmt.Println("ok")
		case errors.Is(err, store.ErrLocked):
			fmt.Println("busy", err)
		default:
			fmt.Println("error", err)
		}
	}
	return 0
}

// readWorkspace reads with a Store that is open, and with one opened to read, as doctor does.
func readWorkspace(open *store.Store, root string) error {
	fresh, err := store.Open(root)
	if err != nil {
		return err
	}
	defer fresh.Close()
	for _, s := range []*store.Store{open, fresh} {
		apps, err := s.Scan()
		if err != nil {
			return err
		}
		if len(apps) != 1 {
			return fmt.Errorf("found %d Applications, want 1", len(apps))
		}
		if _, err := s.ReadDocument(apps[0].Folder, "jd.md"); err != nil {
			return err
		}
	}
	return nil
}

// count adds one to the number in the file at path, countRounds times. Only the Workspace
// lock guards the file: two writers at once would read the same number, and lose one.
func count(s *store.Store, path string) error {
	for range countRounds {
		err := s.Exclusively(context.Background(), func(*store.Store) error {
			text, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			n, err := strconv.Atoi(string(text))
			if err != nil {
				return err
			}
			time.Sleep(time.Millisecond) // room for a writer that should have been kept out
			return os.WriteFile(path, []byte(strconv.Itoa(n+1)), 0o600)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// program is a running lockProgram.
type program struct {
	t     *testing.T
	cmd   *exec.Cmd
	stdin io.WriteCloser
	lines chan string
}

func startUnopened(t *testing.T, root string) *program {
	t.Helper()
	p := &program{t: t, cmd: exec.Command(os.Args[0]), lines: make(chan string, 8)}
	p.cmd.Env = append(os.Environ(), lockProgramEnv+"="+root)
	p.cmd.Stderr = os.Stderr
	var err error
	if p.stdin, err = p.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	stdout, err := p.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	read := make(chan struct{})
	go func() {
		defer close(read)
		defer close(p.lines)
		for lines := bufio.NewScanner(stdout); lines.Scan(); {
			p.lines <- lines.Text()
		}
	}()
	// Killed and waited for before the Workspace is removed: Windows removes no open file.
	t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-read
		_ = p.cmd.Wait()
	})
	return p
}

// startProgram returns once the program has the Workspace open.
func startProgram(t *testing.T, root string) *program {
	t.Helper()
	p := startUnopened(t, root)
	p.says("open", busyWait)
	return p
}

func (p *program) send(line string) {
	p.t.Helper()
	if _, err := io.WriteString(p.stdin, line+"\n"); err != nil {
		p.t.Fatal(err)
	}
}

// answer is the program's next line.
func (p *program) answer(within time.Duration) string {
	p.t.Helper()
	select {
	case line, ok := <-p.lines:
		if !ok {
			p.t.Fatal("the other program ended")
		}
		return line
	case <-time.After(within):
		p.t.Fatalf("the other program said nothing for %v", within)
	}
	return ""
}

func (p *program) says(want string, within time.Duration) {
	p.t.Helper()
	if got := p.answer(within); got != want {
		p.t.Fatalf("the other program said %q, want %q", got, want)
	}
}

// waits checks that the program is still waiting for the lock.
func (p *program) waits() {
	p.t.Helper()
	select {
	case line := <-p.lines:
		p.t.Fatalf("the other program did not wait for the lock: it said %q", line)
	case <-time.After(stillWaiting):
	}
}

func (p *program) hold() {
	p.t.Helper()
	p.send("hold")
	p.says("held", promptly)
}

func (p *program) release() {
	p.t.Helper()
	p.send("release")
	p.says("ok", promptly)
}

// isKeptOut checks that s cannot write now, without a wait of busyWait.
func isKeptOut(t *testing.T, s *store.Store) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), stillWaiting)
	defer cancel()
	asked := make(chan error, 1)
	go func() { asked <- s.Exclusively(ctx, func(*store.Store) error { return nil }) }()
	select {
	case err := <-asked:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("a write while another program has the lock = %v, want it to wait", err)
		}
	case <-time.After(promptly):
		t.Fatalf("a write that may wait %v for the lock still waits after %v", stillWaiting, promptly)
	}
}

// lockedWorkspace is an imported Workspace of one Application, on which nobody has the lock.
func lockedWorkspace(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	fillWorkspace(t, root)
	importWorkspace(t, root)
	return root
}

func fillWorkspace(t *testing.T, root string) {
	t.Helper()
	folder := filepath.Join(root, "jobs", "SWE", "acme")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		filepath.Join(root, "workspace.json"): `{"tracks":["SWE"]}`,
		filepath.Join(folder, "meta.yml"):     "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\n" + leadLog,
		filepath.Join(folder, "jd.md"):        "# Engineer\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func hasTracks(t *testing.T, s *store.Store, want ...string) {
	t.Helper()
	got, err := s.Tracks()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want = append(want, "SWE"); !slices.Equal(got, slices.Sorted(slices.Values(want))) {
		t.Errorf("Tracks = %v, want %v", got, want)
	}
}

// The one test that waits the whole 10 seconds. A second program waits that long, says why it
// gave up, and changes nothing. Meanwhile a third reads as if nobody were writing.
func TestASecondProgramWaitsTenSecondsThenSaysTheWorkspaceIsBusy(t *testing.T) {
	needsWorkspaceLock(t)
	t.Parallel()
	root := lockedWorkspace(t)
	holder, writer, reader := startProgram(t, root), startProgram(t, root), startProgram(t, root)
	holder.hold()
	asked := time.Now()
	writer.send("add Late")

	for range 3 {
		reader.send("read")
		reader.says("ok", promptly)
	}
	if took := time.Since(asked); took > promptly {
		t.Errorf("three reads took %v while another program had the lock", took)
	}

	answer := writer.answer(2 * busyWait)
	if waited := time.Since(asked); waited < busyWait || waited > busyWait+promptly {
		t.Errorf("the second program answered after %v, want about %v", waited, busyWait)
	}
	for _, want := range []string{"busy ", lockName, "another program is still writing to this Workspace after 10 seconds", "this change was not made"} {
		if !strings.Contains(answer, want) {
			t.Errorf("the second program said %q, want %q in it", answer, want)
		}
	}
	s := openToRead(t, root)
	hasTracks(t, s)

	holder.release()
	writer.send("add Late")
	writer.says("ok", promptly)
	hasTracks(t, s, "Late")
}

func openToRead(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// However the program with the lock ends, the one that waits goes on at once. The file a dead
// program leaves blocks nobody, and is still the lock for those who come after.
func TestAWaitingProgramGoesOnWhenTheLockIsGivenUp(t *testing.T) {
	needsWorkspaceLock(t)
	for name, end := range map[string]func(holder *program){
		"released": func(holder *program) { holder.release() },
		"crashed":  func(holder *program) { holder.send("crash") },
		"killed": func(holder *program) { // TerminateProcess on Windows
			if err := holder.cmd.Process.Kill(); err != nil {
				holder.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := lockedWorkspace(t)
			holder, writer := startProgram(t, root), startProgram(t, root)
			holder.hold()
			writer.send("add Next")
			writer.waits()
			end(holder)
			writer.says("ok", promptly)

			s := openWorkspace(t, root)
			hasTracks(t, s, "Next")
			startProgram(t, root).hold()
			isKeptOut(t, s)
		})
	}
}

// The file itself says nothing: a program that finds one, with whatever an old program wrote
// in it, takes the lock on it. It stays when a write ends, since a program may be waiting on it.
func TestALockFileLeftBehindBlocksNobody(t *testing.T) {
	needsWorkspaceLock(t)
	t.Parallel()
	root := lockedWorkspace(t)
	path := filepath.Join(root, lockName)
	if err := os.WriteFile(path, []byte("held by process 4242\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	left, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.SameFile(left, left) // Windows reads a file's identity at the first comparison
	first, second := startProgram(t, root), startProgram(t, root)
	first.hold()
	second.send("add Next")
	second.waits()
	first.release()
	second.says("ok", promptly)
	if now, err := os.Stat(path); err != nil || !os.SameFile(left, now) {
		t.Errorf("the lock file was removed or replaced: %v", err)
	}
}

// Two Stores in one program keep each other out as two programs do. One that gives up waiting
// leaves the other's lock alone: some systems' locks belong to the whole program, and go when
// any file of that name is closed.
func TestTwoStoresInOneProgramTakeTurns(t *testing.T) {
	needsWorkspaceLock(t)
	t.Parallel()
	root := lockedWorkspace(t)
	first, second := openWorkspace(t, root), openWorkspace(t, root)
	outside := startProgram(t, root)
	err := first.Exclusively(t.Context(), func(*store.Store) error {
		isKeptOut(t, second)
		outside.send("add Next")
		outside.waits()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	outside.says("ok", promptly)
	if err := second.AddTrack("Second"); err != nil {
		t.Error(err)
	}
	hasTracks(t, first, "Next", "Second")
}

// Three programs, and two Stores of this one, write without a break. Every write is carried
// out, and none is written over.
func TestManyShortWritesFromSeveralProgramsLoseNothing(t *testing.T) {
	needsWorkspaceLock(t)
	t.Parallel()
	root := lockedWorkspace(t)
	counter := filepath.Join(t.TempDir(), "counter")
	if err := os.WriteFile(counter, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	const programs, stores, tracks = 3, 2, 4
	var others []*program
	var want []string
	for i := range programs {
		p := startProgram(t, root)
		others = append(others, p)
		for n := range tracks {
			want = append(want, fmt.Sprintf("Track %d %d", i, n))
		}
	}
	var here []*store.Store
	for range stores {
		here = append(here, openWorkspace(t, root))
	}
	for i, p := range others {
		p.send("count " + counter)
		for n := range tracks {
			p.send(fmt.Sprintf("add Track %d %d", i, n))
		}
	}
	var counting sync.WaitGroup
	for _, s := range here {
		counting.Go(func() {
			if err := count(s, counter); err != nil {
				t.Error(err)
			}
		})
	}
	counting.Wait()
	for _, p := range others {
		for range 1 + tracks {
			p.says("ok", 3*busyWait)
		}
	}
	if got := readFile(t, counter); got != strconv.Itoa((programs+stores)*countRounds) {
		t.Errorf("%s writes were kept of %d", got, (programs+stores)*countRounds)
	}
	hasTracks(t, here[0], want...)
}

// What stands in the lock file's place is refused at once, whether a program has the Workspace
// open or is opening it. Nothing is made, changed or locked where a link leads.
func TestALinkOrFolderInPlaceOfTheLockFileIsRefused(t *testing.T) {
	needsWorkspaceLock(t)
	plants := map[string]func(path, outside string) error{
		"a link to nothing": func(path, outside string) error { return os.Symlink(filepath.Join(outside, "missing"), path) },
		"a link to a file":  func(path, outside string) error { return os.Symlink(filepath.Join(outside, "file"), path) },
		"a link to a folder": func(path, outside string) error {
			return os.Symlink(outside, path)
		},
		"a folder": func(path, _ string) error { return os.Mkdir(path, 0o700) },
	}
	if runtime.GOOS == "windows" {
		plants["a junction"] = func(path, outside string) error {
			out, err := exec.Command("cmd", "/c", "mklink", "/J", path, outside).CombinedOutput()
			if err != nil {
				return fmt.Errorf("mklink: %w: %s", err, out)
			}
			return nil
		}
	}
	for name, plant := range plants {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root, outside := lockedWorkspace(t), t.TempDir()
			if err := os.WriteFile(filepath.Join(outside, "file"), []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
			running := startProgram(t, root)
			path := filepath.Join(root, lockName)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := plant(path, outside); err != nil {
				t.Fatal(err)
			}
			running.send("add Late")
			for who, p := range map[string]*program{"an open program": running, "a program that opens it": startUnopened(t, root)} {
				if said := p.answer(promptly); !strings.HasPrefix(said, "error ") || !strings.Contains(said, lockName) {
					t.Errorf("%s said %q, want a refusal that names the lock file", who, said)
				}
			}
			hasTracks(t, openToRead(t, root))
			if got := names(t, outside); !slices.Equal(got, []string{"file"}) || readFile(t, filepath.Join(outside, "file")) != "mine" {
				t.Errorf("the link was followed: outside the Workspace are %v", got)
			}

			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			running.send("add Next")
			running.says("ok", promptly)
		})
	}
}

// A link put there between the look at the path and the open is not followed either, so
// looking first is not enough: the open itself must refuse a link.
func TestALinkThatAppearsWhileTheLockIsOpenedIsNotFollowed(t *testing.T) {
	needsWorkspaceLock(t)
	t.Parallel()
	root := lockedWorkspace(t)
	s := openWorkspace(t, root)
	path, outside := filepath.Join(root, lockName), filepath.Join(t.TempDir(), "outside")
	done := make(chan struct{})
	var swapping sync.WaitGroup
	swapping.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
				// Either may fail while a writer has the file open; the next round tries again.
				_ = os.Remove(path)
				_ = os.Symlink(outside, path)
			}
		}
	})
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		// Refused or carried out, as the link was there or not.
		_ = s.Exclusively(t.Context(), func(*store.Store) error { return nil })
		if _, err := os.Lstat(outside); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the lock was made through the link, outside the Workspace: %v", err)
			break
		}
	}
	close(done)
	swapping.Wait()
}

// Windows once allowed 260 characters in a path, and older calls take only the letters of the
// system's language. A lock that cannot open such a path keeps nobody out, or everybody.
func TestTheLockWorksInAFolderWithALongOrForeignName(t *testing.T) {
	const windowsLimit = 260
	for name, folder := range map[string]string{
		"spaces":              "My job search 2026",
		"non-English letters": "Stellenbörse é 仕事 Работа",
		"over 260 characters": filepath.Join(slices.Repeat([]string{strings.Repeat("deep", 15)}, 5)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), folder)
			fillWorkspace(t, root)
			if length := len(utf16.Encode([]rune(root))); strings.HasPrefix(name, "over") && length <= windowsLimit {
				t.Fatalf("the path has %d characters, want over %d", length, windowsLimit)
			}
			s := openWorkspace(t, root) // Windows can do this much today
			needsWorkspaceLock(t)
			holder := startProgram(t, root)
			holder.hold()
			isKeptOut(t, s)
			holder.release()
			if err := s.AddTrack("Next"); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(root, lockName)); err != nil {
				t.Errorf("the lock is not in the Workspace: %v", err)
			}
		})
	}
}
