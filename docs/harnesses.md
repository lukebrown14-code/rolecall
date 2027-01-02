# Connect a Harness

Your Harness is the AI client you already use. Choose Claude Code, Codex, Gemini CLI or
opencode 2 in **Settings → Connect your AI**. **How to connect** on the first page opens the same
page.

1. Copy and run **Add the MCP server** in a terminal on macOS or Linux, or in PowerShell on Windows.
2. Copy and run **Install the Rolecall skill** if you haven't installed it before.
3. Start a new session in your AI client and ask it to list your saved Leads.
4. Return to Settings and choose **Refresh connection status**. The page shows the most
   recent client name and time for the open Workspace, or “No client has connected yet”.

The MCP server is available from any folder. The command includes the absolute path of
the Workspace you have open, including when you started the app with `--dir`. If you
switch Workspaces, update the `rolecall` entry in your client with the new command.
In Claude Code, first run `claude mcp remove --scope user rolecall`. If you used
Rolecall’s old first-run command, run `claude mcp remove --scope local rolecall`
from the folder where you added that entry.
The client starts the server itself. It needs `rolecall` on its PATH.

The Rolecall skill sends requests to the MCP tools and opens more guidance when it needs
it. Its install command links to the Plugin on this computer, so keep that folder in
place. If you already use the Rolecall Plugin through Claude Code's marketplace, keep
that installation and use `/rolecall:rolecall` to invoke it explicitly. You can refresh
that Plugin with `claude plugin marketplace update rolecall` after updating Rolecall.

## Connect the MCP server

In a headless install, use the command for your client below. Replace `/path/to/Workspace`
with your Workspace's absolute path and keep the quotes around it.

| Harness | Add | Check |
|---|---|---|
| [Claude Code](https://code.claude.com/docs/en/mcp) | `claude mcp add --scope user rolecall -- rolecall mcp --dir '/path/to/Workspace'` | `claude mcp list` |
| [Codex](https://learn.chatgpt.com/docs/extend/mcp?surface=cli) | `codex mcp add rolecall -- rolecall mcp --dir '/path/to/Workspace'` | `codex mcp list` |
| [Gemini CLI](https://geminicli.com/docs/tools/mcp-server/) | `gemini mcp add --scope user rolecall rolecall mcp -- --dir '/path/to/Workspace'` | `gemini mcp list` |
| [opencode 2](https://opencode.ai/docs/mcp-servers/) | `opencode mcp add rolecall --global -- rolecall mcp --dir '/path/to/Workspace'` | `opencode mcp list` |

In Windows PowerShell, run the client through `cmd /c`. That finds the client's `.exe` or
`.cmd` and never a PowerShell script, so you do not need to change your PowerShell execution
policy. The `set` part stops cmd.exe from looking in the current folder for programs, so a
project you downloaded cannot start its own copy of a client. It ends with the command. Copy the
line for your client exactly, and change only the path:

```powershell
cmd /d /v:off /c --% set NoDefaultCurrentDirectoryInExePath=1& claude mcp add --scope user rolecall -- rolecall mcp --dir "C:\Rolecall Files\Workspace"
cmd /d /v:off /c --% set NoDefaultCurrentDirectoryInExePath=1& codex mcp add rolecall -- rolecall mcp --dir "C:\Rolecall Files\Workspace"
cmd /d /v:off /c --% set NoDefaultCurrentDirectoryInExePath=1& gemini mcp add --scope user rolecall rolecall mcp -- --dir "C:\Rolecall Files\Workspace"
cmd /d /v:off /c --% set NoDefaultCurrentDirectoryInExePath=1& opencode mcp add rolecall --global -- rolecall mcp --dir "C:\Rolecall Files\Workspace"
```

If Settings shows no command, your Workspace path contains a percent sign or ends with a
backslash. See [when a path cannot go in a command](#when-a-path-cannot-go-in-a-command).
Each client's MCP documentation, linked in the table above, shows its settings file.

If the client requires a trusted folder before starting local servers, open the client in
a folder you trust. The client and Desktop app can serve one Workspace at the same time.
Both take the Workspace lock while they write and refuse stale writes.

## When a path cannot go in a command

Settings shows no command when the Workspace path contains `%` or ends with a backslash. A
Windows command cannot carry such a path safely. Add the server to your client's settings file
instead. Save a copy of that file first, then:

- **It already has a `rolecall` entry:** change that entry. Do not add a second one.
- **It already has other servers:** add only the `rolecall` part beside them, inside the same
  `mcpServers` or `servers` braces, with a comma between entries. A second `mcpServers` can hide
  the servers you have.
- **It is new or empty:** use the whole example.

Write the path with the escaping the format needs:

- JSON: double each backslash. `D:\` becomes `"D:\\"`.
- TOML: use single quotes, which take the path literally. `D:\` becomes `'D:\'`.

The examples below use `D:\` as the Workspace. Replace it with your own path, with the same
escaping. Start a new session in your client afterwards.

### Claude Code

Add the entry under `mcpServers` in `~/.claude.json`, the user-level settings file. See
[Claude Code's MCP documentation](https://code.claude.com/docs/en/mcp).

```json
{
  "mcpServers": {
    "rolecall": {
      "type": "stdio",
      "command": "rolecall",
      "args": ["mcp", "--dir", "D:\\"]
    }
  }
}
```

### Codex

Add the table at the end of `~/.codex/config.toml`. If the file already has
`[mcp_servers.rolecall]`, change that table, because Codex cannot read a file with two. See
[Codex's MCP documentation](https://developers.openai.com/codex/mcp).

```toml
[mcp_servers.rolecall]
command = "rolecall"
args = ["mcp", "--dir", 'D:\']
```

### Gemini CLI

Add the entry under `mcpServers` in `~/.gemini/settings.json`. See
[Gemini CLI's MCP documentation](https://geminicli.com/docs/tools/mcp-server/).

```json
{
  "mcpServers": {
    "rolecall": {
      "command": "rolecall",
      "args": ["mcp", "--dir", "D:\\"]
    }
  }
}
```

### opencode 2

Add the server under `mcp.servers` in `~/.config/opencode/opencode.json`, or in
`opencode.jsonc` in the same folder if you already have that file. Check the file's
location in [opencode's MCP documentation](https://opencode.ai/docs/mcp-servers/) for your
version, because older versions put servers directly under `mcp`.

```json
{
  "mcp": {
    "servers": {
      "rolecall": {
        "type": "local",
        "command": ["rolecall", "mcp", "--dir", "D:\\"]
      }
    }
  }
}
```

## Install the Rolecall skill

Run `rolecall doctor` to find the **Plugin path**. If it's missing, reinstall the Plugin
or set `ROLECALL_PLUGIN` or the `plugin` field in Rolecall's `config.toml` to its folder.
The [install guide](handbook/setup/install.md) explains where the Plugin comes from.

Link the Plugin's `skills/rolecall` folder into your client's personal skill directory.
[Claude Code](https://code.claude.com/docs/en/skills) uses `~/.claude/skills`.
[Codex](https://learn.chatgpt.com/docs/build-skills),
[Gemini CLI](https://geminicli.com/docs/cli/skills/) and
[opencode](https://opencode.ai/docs/skills/) all read `~/.agents/skills`.
Use your client's configured skill directory if it differs.

On macOS or Linux, for a client that reads `~/.agents/skills`:

```sh
mkdir -p "$HOME/.agents/skills" && ln -s '/path/to/Plugin/skills/rolecall' "$HOME/.agents/skills"
```

On Windows, run this in PowerShell:

```powershell
$skills = "$HOME/.agents/skills"
New-Item -ItemType Directory -Force -Path $skills | Out-Null
New-Item -ItemType Junction -Path "$skills/rolecall" -Target 'C:\path\to\Plugin\skills\rolecall'
```

For Claude Code, use `$HOME/.claude/skills` in place of `$HOME/.agents/skills` in both lines.

If the directory already contains a `rolecall` entry, check it before replacing it.
Start a new session after installing. If the skill doesn't activate, open your client's
skill picker or use `$rolecall` where supported.

See the [MCP contract](reference/mcp.md) for the server's tools and resources.

## AI guardrails

Under **More › Settings › AI guardrails** in the Desktop app, you choose **Ask each time** (the
default), **Block** or **Allow** for six categories of client changes: **Profile**, **Form answers**,
**Applications**, **Documents and files**, **Tracks**, and **Search and settings**. Everyday work—saving
Leads, updating job ads, assessing Fit, writing drafts and building PDFs—always proceeds without a
guardrail prompt. See [AI guardrails, activity log and handoff](handbook/features/ai-guardrails-and-handoff.md) and [reference/mcp.md](reference/mcp.md#guardrails) for the full tool mapping.
