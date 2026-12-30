# Connect a Harness

The Harness is your AI client: Claude Code, Codex, Gemini CLI or opencode. It works on your
Workspace through MCP and the Rolecall skill.

- the **MCP server**, `rolecall mcp`, which the client starts itself. Its tools capture a Lead,
  read your Profile, set a Fit, write and build documents, sweep your Sources and record manual
  searches. [MCP contract](reference/mcp.md)
- the **Rolecall skill**, which routes your request to the tools and opens focused guidance
  when it needs it.

You read and edit the results in the Desktop app, `rolecall`. The client and app can run independently.

**Install v0.8.0 or later.** Every install option in [handbook/setup/install.md](handbook/setup/install.md) gives a current
release with `rolecall mcp`. Check with `rolecall --version`.

## Find the Plugin

| Installed with | Plugin folder |
|---|---|
| Install script (Linux, or the `nogui` variant on any OS) | `~/.local/share/rolecall/plugin` (or `$ROLECALL_PREFIX/share/rolecall/plugin`) |
| Install script or `.dmg` (macOS) | `Rolecall.app/Contents/Resources/plugin` |
| Build from source | the `plugin` folder of your clone |
| `go install` | none bundled: use the `plugin` folder of a clone of this repository |

`rolecall doctor` prints the path it found on the `Plugin path` line.

## Connect the MCP server

`rolecall mcp` is an MCP server over stdio that your Harness starts itself and does its work
through. The skill reads and writes Workspace records through these tools. `rolecall` must be on your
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

The server and the Desktop app can run on one Workspace at once. Both take the Workspace lock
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

### Ask Rolecall

Ask “save this ad”, “find platform engineering jobs near me”, or “tailor my Resume for Acme”.
Use `/rolecall:rolecall` to invoke it explicitly. The MCP server selects the Workspace, so you
can start the Harness from another directory.

## Other Harnesses

For a Harness that discovers skills in `~/.agents/skills`, link the one Rolecall folder:

```sh
plugin="/path/to/rolecall/plugin"
mkdir -p "$HOME/.agents/skills"
ln -s "$plugin/skills/rolecall" "$HOME/.agents/skills/rolecall"
```

Use your Harness's configured skill directory if it differs. Inspect an existing link before
replacing it. If you previously linked individual Rolecall skills, remove those old links from
your Harness configuration. Keep the whole Plugin installed so the bundled references and
writing style guide remain available.

If natural activation does not trigger, use the skill picker or `$rolecall` where supported.
Without skill discovery, ask the Harness to read `<plugin>/skills/rolecall/SKILL.md` in the
installed Plugin and give it your request.

## Check it works

1. Run the client's `list` command for MCP servers: `rolecall` should show as connected.
2. In the client, ask “list my saved Leads” or “where do I see overdue follow-ups?”.
3. Run `rolecall doctor` for the Workspace, Plugin and tool paths.

- Server not connected: check `rolecall` is on the `PATH` the client starts with, and that
  `rolecall mcp --help` runs. A v0.7.x binary has no `mcp` command.
- Skill not listed: check the `rolecall` link points to the Plugin’s `skills/rolecall` folder,
  then start a new session.
- A skill stops and says the tools are not connected: add the server as above.

## AI guardrails

Under **More › Settings › AI guardrails** in the Desktop app, you choose **Ask each time** (the
default), **Block** or **Allow** for six categories of client changes: **Profile**, **Form answers**,
**Applications**, **Documents and files**, **Tracks**, and **Search and settings**. Everyday work—saving
Leads, updating job ads, assessing Fit, writing drafts and building PDFs—always proceeds without a
guardrail prompt. See [AI guardrails, activity log and handoff](handbook/features/ai-guardrails-and-handoff.md) and [reference/mcp.md](reference/mcp.md#guardrails) for the full tool mapping.
