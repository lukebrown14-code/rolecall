# Connect a Harness

Your Harness is the AI client you already use. Choose Claude Code, Codex, Gemini CLI or
opencode 2 in **Settings → Connect your AI client**. The first-run summary links to the same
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

In Windows PowerShell, put single quotes around the standalone `--` as well:

```powershell
claude mcp add --scope user rolecall '--' rolecall mcp --dir 'C:\Rolecall Files\Workspace'
codex mcp add rolecall '--' rolecall mcp --dir 'C:\Rolecall Files\Workspace'
gemini mcp add --scope user rolecall rolecall mcp '--' --dir 'C:\Rolecall Files\Workspace'
opencode mcp add rolecall --global '--' rolecall mcp --dir 'C:\Rolecall Files\Workspace'
```

If the client requires a trusted folder before starting local servers, open the client in
a folder you trust. The client and Desktop app can serve one Workspace at the same time.
Both take the Workspace lock while they write and refuse stale writes.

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
