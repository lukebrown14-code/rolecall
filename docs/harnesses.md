# Connect a Harness

The Harness is your AI client: Claude Code, Codex, Gemini CLI or opencode. It works on your
Workspace through two things Rolecall gives it:

- the **MCP server**, `rolecall mcp`, which the client starts itself. Its tools capture a Lead,
  read your Profile, set a Fit, write and build documents, sweep your Sources and record manual
  searches. They are listed in [docs/mcp.md](mcp.md);
- the **Plugin's skills**, instructions that say when and how to use those tools: `capture-job`,
  `find-jobs`, `assess-fit`, `prepare-documents` and more.

You read and edit the results in the desktop app, `rolecall serve`. The client never opens it,
and the app never starts the client.

**Install a build that has `rolecall mcp`.** The install script and `go install ...@latest` give
v0.7.4, which has no `mcp` or `serve`. [Build from source](../README.md#build-from-source) until a
release includes them.

## Find the Plugin

| Installed with | Plugin folder |
|---|---|
| Build from source | the `plugin` folder of your clone |
| Install script (v0.7.4) | `~/.local/share/rolecall/plugin` (or `$ROLECALL_PREFIX/share/rolecall/plugin`) |
| `go install` (v0.7.4) | the `plugin` folder of a clone of this repository |

`rolecall doctor` prints the path it found on the `Plugin path` line.

## Connect the MCP server

`rolecall mcp` is an MCP server over stdio that your Harness starts itself and does its work
through. The Plugin's skills that work on one Application, and `find-jobs`, read and write it
through these tools, and stop when the server is not connected. `rolecall` must be on your
`PATH`, because the client starts it by name.

Each client adds the server with one command:

| Harness | Add | Check |
|---|---|---|
| Claude Code | `claude mcp add rolecall -- rolecall mcp` | `claude mcp list` |
| Codex | `codex mcp add rolecall -- rolecall mcp` | `codex mcp list` |
| Gemini CLI | `gemini mcp add rolecall rolecall mcp` | `gemini mcp list` |
| opencode | `opencode mcp add rolecall -- rolecall mcp` | `opencode mcp list` |

Claude Code and Gemini CLI add a server to the folder you run the command in by default:
Claude Code's local scope, Gemini CLI's project scope. opencode writes `opencode.json` into the
folder you run it in. Run the command in your Workspace, or add `-s user` to Claude Code or
Gemini CLI, or `--global` to opencode, to serve every folder.

### Point it at a Workspace

Without `--dir`, the server serves the Workspace in `config.toml`. Add the flag after
`rolecall mcp` in the command to serve another one:

```sh
claude mcp add rolecall -- rolecall mcp --dir /path/to/workspace
```

Use an absolute path: the client starts the server in a folder of its own choosing. Gemini
CLI takes the server's own flags after another `--`:

```sh
gemini mcp add rolecall rolecall mcp -- --dir /path/to/workspace
```

To check the connection, run the client's `list` command above: it names `rolecall` and, in
Claude Code, Gemini CLI and opencode, whether it is connected. `rolecall doctor` prints an
`MCP server` line too: it checks that the `rolecall` command is on your `PATH` and that the
Workspace resolves. It does not start the server.

The server and `rolecall serve` can run on one Workspace at once. Both take the Workspace lock
while they write, and a stale write is refused, never merged silently.

## Claude Code

### Install the Plugin

Add the Plugin folder as a local marketplace and install the Plugin. For a source build, the
folder is `plugin` in your clone:

```sh
claude plugin marketplace add /path/to/rolecall/plugin
claude plugin install rolecall@rolecall
```

For the install script, the folder is `~/.local/share/rolecall/plugin`. Restart Claude Code if it
was open.

If `install` says the Plugin is not found in marketplace `rolecall`, an older marketplace of
that name points elsewhere. Run `claude plugin marketplace remove rolecall` and add the folder
again.

### Update the Plugin

After updating Rolecall, refresh the marketplace:

```sh
claude plugin marketplace update rolecall
```

### Work in the Workspace

Open Claude Code in the Workspace and ask for what you want: "capture this ad", "find jobs",
"prepare documents for the Acme role". The skills appear as `/rolecall:capture-job`,
`/rolecall:assess-fit` and so on. Keep these sessions out of code repositories, since the
Workspace holds your personal data.

```sh
cd /path/to/your/workspace && claude
```

Run `/rolecall:help` (or ask, "which Rolecall skill finds jobs?") to learn how Rolecall or a
skill works. It changes nothing.

## Codex, Gemini CLI and opencode

These Harnesses load Agent Skills from disk. Link each skill folder into `~/.agents/skills`,
with `plugin` set to the Plugin folder from the table above:

```sh
plugin="/path/to/rolecall/plugin"
mkdir -p "$HOME/.agents/skills"
for skill in "$plugin"/skills/*; do
  ln -s "$skill" "$HOME/.agents/skills/$(basename "$skill")"
done
```

If a link already exists, inspect it before replacing it. Updates keep the Plugin at the same
path, so the links keep working. Start a new Harness session if one was open when you linked the
skills, then open it in your Workspace.

## Check it works

1. Run the client's `list` command for MCP servers: `rolecall` should show as connected.
2. In the client, ask "which Rolecall skill finds jobs?", or run a read-only one: "list my Leads".
3. Run `rolecall doctor` for the Workspace, Plugin and tool paths.

- Server not connected: check `rolecall` is on the `PATH` the client starts with, and that
  `rolecall mcp --help` runs. A v0.7.x binary has no `mcp` command.
- Skills not listed: check each `~/.agents/skills/<skill>` points to the matching folder under
  the Plugin's `skills/`, then start a new session.
- A skill stops and says the tools are not connected: add the server as above.

## Terminal app only: the `harness` setting

The terminal app (`rolecall` with no command) hands one Application to a Harness through the
`harness` command in `config.toml`. It stays until the Owner signs off desktop parity, then it is
dropped. The desktop app and the MCP server never read this setting, so skip it unless you still
use the terminal app. These are the commands it accepts, one per client:

```toml
harness = 'claude "/rolecall:{skill} {dir}"'
harness = 'codex exec --cd {dir} "Use the {skill} skill for this rolecall Application."'
harness = 'cd {dir} && gemini -p "Use the {skill} skill for this rolecall Application."'
harness = 'cd {dir} && opencode run "Use the {skill} skill for this rolecall Application."'
```
