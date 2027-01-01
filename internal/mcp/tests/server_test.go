package mcp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMain(m *testing.M) { testenv.Main(m) }

// secret stands for anything read from a file: no error message may repeat it.
const secret = "ZEBRA-FILE-CONTENT"

const fixtures = "../../../fixtures/workspace"

// connect serves tools to a client over an in-memory transport.
func connect(t *testing.T, tools []mcp.Tool) *sdk.ClientSession {
	t.Helper()
	clientSide, serverSide := sdk.NewInMemoryTransports()
	server, err := mcp.NewServer("1.2.3", tools).Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// defaultDays is follow_up_days as config.toml leaves it when it says nothing.
func defaultDays() int { return 14 }

func workspaceTools(t *testing.T) []mcp.Tool {
	t.Helper()
	s, err := store.Open(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return mcp.Tools(s, defaultDays)
}

type echoInput struct {
	Word string `json:"word" jsonschema:"the word to echo"`
}

type echoOutput struct {
	Word string `json:"word"`
}

// echoTool is a test-only row that succeeds, or returns fail.
func echoTool(name string, effect mcp.Effect, fail error) mcp.Tool {
	return mcp.NewTool(name, "test only", effect, func(_ context.Context, in echoInput) (echoOutput, error) {
		return echoOutput(in), fail
	})
}

func TestInitializeNamesTheServerAndOffersOnlyTools(t *testing.T) {
	init := connect(t, workspaceTools(t)).InitializeResult()
	if init.ServerInfo.Name != "rolecall" || init.ServerInfo.Version != "1.2.3" {
		t.Errorf("serverInfo = %+v", init.ServerInfo)
	}
	capabilities, err := json.Marshal(init.Capabilities)
	if err != nil {
		t.Fatal(err)
	}
	if string(capabilities) != `{"tools":{}}` {
		t.Errorf("capabilities = %s, want tools only", capabilities)
	}
}

func TestToolsListHoldsTheTableWithItsAnnotations(t *testing.T) {
	table := workspaceTools(t)
	shipped, err := connect(t, table).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(shipped.Tools) != len(table) {
		t.Fatalf("tools/list = %d tools, table has %d", len(shipped.Tools), len(table))
	}

	effects := map[string]mcp.Effect{"read": mcp.ReadOnly, "add": mcp.Additive, "set": mcp.Idempotent, "dismiss": mcp.Destructive}
	for name, effect := range effects {
		table = append(table, echoTool(name, effect, nil))
	}
	listed, err := connect(t, table).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, tool := range listed.Tools {
		if _, mine := effects[tool.Name]; !mine {
			continue
		}
		a := tool.Annotations
		destructive := "unset"
		if a.DestructiveHint != nil {
			destructive = fmt.Sprint(*a.DestructiveHint)
		}
		got[tool.Name] = fmt.Sprintf("readOnly=%v idempotent=%v destructive=%s", a.ReadOnlyHint, a.IdempotentHint, destructive)
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(schema), "the word to echo") {
			t.Errorf("%s input schema = %s, want the field's description", tool.Name, schema)
		}
	}
	for name, want := range map[string]string{
		"read":    "readOnly=true idempotent=false destructive=unset",
		"add":     "readOnly=false idempotent=false destructive=false",
		"set":     "readOnly=false idempotent=true destructive=false",
		"dismiss": "readOnly=false idempotent=false destructive=true",
	} {
		if got[name] != want {
			t.Errorf("%s: %s, want %s", name, got[name], want)
		}
	}
}

func TestAnUnknownEffectIsRefusedWhenTheTableIsBuilt(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("NewTool accepted the zero Effect")
		}
	}()
	echoTool("unset", 0, nil)
}

func TestASuccessfulCallReturnsItsOutput(t *testing.T) {
	t.Parallel()
	client := connect(t, []mcp.Tool{echoTool("echo", mcp.ReadOnly, nil)})
	result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: "echo", Arguments: echoInput{Word: "hello"}})
	if err != nil || result.IsError {
		t.Fatalf("result = %+v, err = %v", result, err)
	}
	if got := fmt.Sprint(result.StructuredContent); got != "map[word:hello]" {
		t.Errorf("structuredContent = %s", got)
	}
}

type failure struct {
	Code    mcp.Code `json:"code"`
	Message string   `json:"message"`
}

// callFailing calls a tool that must fail and returns the error body the client sees.
func callFailing(t *testing.T, tool mcp.Tool, name string, arguments any) failure {
	t.Helper()
	result, err := connect(t, []mcp.Tool{tool}).CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("want a tool result, got a protocol error: %v", err)
	}
	if !result.IsError || len(result.Content) != 1 || result.StructuredContent != nil {
		t.Fatalf("result = %+v, want one isError content block", result)
	}
	var body failure
	text, ok := result.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content = %T", result.Content[0])
	}
	if err := json.Unmarshal([]byte(text.Text), &body); err != nil {
		t.Fatalf("content %q: %v", text.Text, err)
	}
	return body
}

// malformedMeta is the error the store really gives for a record it cannot parse, and the
// path it names: the Application's folder, as a record has no line.
func malformedMeta(t *testing.T) (meta string, parse error) {
	t.Helper()
	root := t.TempDir()
	folder := filepath.Join(root, "jobs", "swe", "acme-engineer")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	meta = folder
	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["swe"]}`)
	write(t, filepath.Join(folder, "meta.yml"), "title: Engineer\ncompany: Acme\ntrack: swe\nstatus_log:\n  - {status: Lead, at: 2026-11-01}\n")
	breakRecord(t, root, "swe/acme-engineer")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	apps, err := s.Scan()
	if err != nil || len(apps) != 1 || apps[0].Malformed == nil {
		t.Fatalf("Scan = %+v, %v; want a malformed Application", apps, err)
	}
	return meta, apps[0].Malformed
}

func TestToolErrorsBecomeCodesWithPathOnlyMessages(t *testing.T) {
	// The paths here are outside any Workspace and $HOME, so they are shown as they are.
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	t.Setenv("USERPROFILE", filepath.Join(t.TempDir(), "home"))
	missing := filepath.Join(t.TempDir(), "jd.md")
	_, notExist := os.ReadFile(missing)
	meta, parse := malformedMeta(t)
	for _, tc := range []struct {
		name    string
		err     error
		code    mcp.Code
		message string
	}{
		{"missing file", notExist, mcp.NotFound, missing + ": does not exist"},
		{"wrapped missing file", fmt.Errorf("%s: %w", secret, notExist), mcp.NotFound, missing + ": does not exist"},
		{"unreadable file", &fs.PathError{Op: "open", Path: missing, Err: fs.ErrPermission}, mcp.ExternalFailed, missing + ": cannot be accessed"},
		{"a rename that failed", &os.LinkError{Op: "rename", Old: secret, New: missing, Err: fs.ErrPermission}, mcp.ExternalFailed, missing + ": cannot be written"},
		{"a Workspace in use", &os.PathError{Op: "lock", Path: "/ws/.rolecall-lock", Err: store.ErrLocked}, mcp.Refused, "/ws/.rolecall-lock: another program is still writing to the Workspace, so the change was not made. Wait a moment and retry"},
		{"a database replaced meanwhile", fmt.Errorf("%s: %w", secret, store.ErrDatabaseReplaced), mcp.Refused, store.ErrDatabaseReplaced.Error()},
		{"a database replaced during the save", fmt.Errorf("%s: %w", secret, store.ErrReplacedMeanwhile), mcp.ExternalFailed, store.ErrReplacedMeanwhile.Error()},
		{"a Workspace upgraded meanwhile", fmt.Errorf("%s: %w", secret, store.ErrUpgradedWhileOpen), mcp.Refused, "Rolecall was updated while this session was open, so nothing was changed. Ask the Owner to reconnect the Rolecall MCP server or restart the AI client, then retry"},
		{"a linked lock", &os.PathError{Op: "lock", Path: "/ws/.rolecall-lock", Err: store.ErrLinked}, mcp.Refused, "/ws/.rolecall-lock: is a symlink, and Rolecall writes only to the Workspace's own files"},
		{"a file edited meanwhile", &os.PathError{Op: "write", Path: missing, Err: store.ErrReplacedChanged}, mcp.Refused, missing + ": changed while it was being replaced, so it was left as it is; read it again"},
		{"malformed record", parse, mcp.Malformed, meta + ": cannot be read"},
		{"parse error quoting the file", &store.ParseError{Path: meta, Reason: errors.New(secret)}, mcp.Malformed, meta + ": cannot be read"},
		{"tracks list", &store.TrackListError{Path: "workspace.json", Err: errors.New(secret)}, mcp.Malformed, "workspace.json: the tracks list is not valid"},
		{"the tool's own code", fmt.Errorf("%s: %w", secret, &mcp.Error{Code: mcp.Refused, Path: "swe/acme-engineer", Reason: "a likely duplicate"}), mcp.Refused, "swe/acme-engineer: a likely duplicate"},
		{"the tool's own words alone", &mcp.Error{Code: mcp.GateFailed, Reason: "the Resume is too long"}, mcp.GateFailed, "the Resume is too long"},
		{"an error of no known kind", errors.New(secret), mcp.ExternalFailed, "the tool failed; the detail is withheld because it may quote a file. Run `rolecall doctor` to check the Workspace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := callFailing(t, echoTool("fail", mcp.ReadOnly, tc.err), "fail", echoInput{})
			if got.Code != tc.code || got.Message != tc.message {
				t.Errorf("got %s %q, want %s %q", got.Code, got.Message, tc.code, tc.message)
			}
		})
	}
}

func TestArgumentsThatDoNotFitAreInvalid(t *testing.T) {
	t.Parallel()
	ran := false
	tool := mcp.NewTool("echo", "test only", mcp.ReadOnly, func(_ context.Context, in echoInput) (echoOutput, error) {
		ran = true
		return echoOutput(in), nil
	})
	got := callFailing(t, tool, "echo", map[string]any{"word": 7})
	if got.Code != mcp.Invalid || !strings.Contains(got.Message, "word") {
		t.Errorf("got %s %q, want invalid naming the field", got.Code, got.Message)
	}
	if ran {
		t.Error("the tool ran on arguments that do not fit")
	}
}

func TestAnUnknownToolIsAProtocolError(t *testing.T) {
	t.Parallel()
	_, err := connect(t, nil).CallTool(t.Context(), &sdk.CallToolParams{Name: "nothing"})
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("err = %v", err)
	}
}

var cachedBinary = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "rolecall-mcp-testbin-*")
	if err != nil {
		return "", err
	}
	testenv.RegisterCleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, testenv.Exe("rolecall"))
	args := append(append([]string{"build"}, testenv.BuildTagArgs()...), "-o", path, "../../../cmd/rolecall")
	if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("build: %w\n%s", err, out)
	}
	return path, nil
})

// binary builds rolecall once per test binary for the tests that ask.
func binary(t *testing.T) string {
	t.Helper()
	path, err := cachedBinary()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// command is `rolecall mcp args...` under a fresh HOME holding config, if any.
func command(ctx context.Context, t *testing.T, bin, config string, args ...string) *exec.Cmd {
	t.Helper()
	home := t.TempDir()
	if config != "" {
		path := filepath.Join(home, ".config", "rolecall", "config.toml")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(ctx, bin, append([]string{"mcp"}, args...)...)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	return cmd
}

// handshake runs cmd over real stdio: initialize, tools/list, then stdin closed. Every
// stdout line must be a protocol message.
func handshake(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(stdout)
	// The combined tools/list schema exceeds the default 64 KiB line limit.
	lines.Buffer(nil, 1<<20)
	send := func(message string) {
		if _, err := io.WriteString(stdin, message+"\n"); err != nil {
			t.Fatalf("write: %v; stderr: %s", err, stderr.String())
		}
	}
	receive := func(id int) map[string]any {
		if !lines.Scan() {
			t.Fatalf("no answer to request %d: %v; stderr: %s", id, lines.Err(), stderr.String())
		}
		var message struct {
			Version string         `json:"jsonrpc"`
			ID      int            `json:"id"`
			Result  map[string]any `json:"result"`
		}
		if err := json.Unmarshal(lines.Bytes(), &message); err != nil || message.Version != "2.0" || message.ID != id || message.Result == nil {
			t.Fatalf("stdout line %q is not the result of request %d (%v)", lines.Text(), id, err)
		}
		return message.Result
	}

	send(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}`)
	if info := fmt.Sprint(receive(1)["serverInfo"]); !strings.Contains(info, "name:rolecall") {
		t.Errorf("serverInfo = %s", info)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if result := receive(2); result["tools"] == nil {
		t.Errorf("tools/list result = %v", result)
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if lines.Scan() {
		t.Errorf("unexpected output %q", lines.Text())
	}
	if err := cmd.Wait(); err != nil {
		t.Errorf("exit: %v; stderr: %s", err, stderr.String())
	}
}

func TestMCPCommandOverStdio(t *testing.T) {
	t.Parallel()
	bin := binary(t)
	workspace := commandWorkspace(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	t.Run("--dir", func(t *testing.T) {
		handshake(t, command(ctx, t, bin, "", "--dir", workspace))
	})
	t.Run("config.toml, with a value it warns about", func(t *testing.T) {
		handshake(t, command(ctx, t, bin, fmt.Sprintf("workspace = %q\nfollow_up_days = 999\n", workspace)))
	})

	gone := filepath.Join(t.TempDir(), "gone")
	for _, tc := range []struct {
		name, config, want string
		args               []string
	}{
		{name: "no Workspace", want: "No Workspace yet"},
		{name: "a --dir that is not there", args: []string{"--dir", gone}, want: gone},
		{name: "a config.toml that does not parse", config: "workspace = \n", want: "has an error"},
		{name: "an argument", args: []string{workspace}, want: "mcp takes no arguments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := command(ctx, t, bin, tc.config, tc.args...)
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			if err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("err = %v, stdout = %q, stderr = %q; want a failure saying %q on stderr only", err, stdout.String(), stderr.String(), tc.want)
			}
		})
	}
}

// A tool's openWorldHint is true only where it makes a network request. MCP reads an absent
// hint as true, so every other tool has to send false.
func TestOpenWorldHintIsTrueOnlyWhereARequestIsMade(t *testing.T) {
	s, err := store.Open(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	tools := append(mcp.Tools(s, defaultDays), mcp.BuildTools(s, "")...)
	tools = append(tools, mcp.SweepTools(s, "")...)
	listed, err := connect(t, tools).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	requests := map[string]bool{"fetch_ad": true, "run_sweep": true, "check_listings": true, "build_documents": true, "build_cv": true}
	for _, tool := range listed.Tools {
		a := tool.Annotations
		if a == nil || a.OpenWorldHint == nil {
			t.Errorf("%s sends no openWorldHint, which a client reads as true", tool.Name)
			continue
		}
		if *a.OpenWorldHint != requests[tool.Name] {
			t.Errorf("%s: openWorldHint = %v, want %v", tool.Name, *a.OpenWorldHint, requests[tool.Name])
		}
		delete(requests, tool.Name)
	}
	for name := range requests {
		t.Errorf("%s is not served", name)
	}
	if len(listed.Tools) < 20 {
		t.Errorf("only %d tools listed", len(listed.Tools))
	}
}
