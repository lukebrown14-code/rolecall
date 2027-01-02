# Troubleshooting and diagnostics

Start diagnosis with `rolecall doctor`: it inspects your Workspace, file permissions, `config.toml`, `workspace.json` search settings, external Editor, `pandoc` and `typst` binaries, Plugin fonts, and MCP path resolution without starting a window or modifying data.

```sh
rolecall doctor            # report problems and warnings (exits non-zero on problems)
rolecall doctor --fix      # tighten Workspace permissions to 0700/0600 and update .gitignore
```

## Common symptoms and fixes

| Symptom | Cause | Resolution |
| --- | --- | --- |
| **Desktop opens on the Recovery screen** | `~/.rolecall/workspace` is non-empty and not a Workspace (`default-conflict`), the configured Workspace is missing (`missing-workspace`), or `config.toml` has a syntax/type error (`broken-config`) | For `broken-config`, click **Edit config.toml** (Rolecall never overwrites a broken config), fix the named line, and click **Retry**; otherwise choose an existing Workspace or create a new folder |
| **Write refused after 10 seconds naming `.rolecall-lock`** | Another `rolecall` or `rolecall mcp` process holds the `flock` lock during a write or backup | Wait for the active write or backup to finish; `flock` releases automatically when a crashed process exits, so an idle `.rolecall-lock` file blocks nothing |
| **`a newer Rolecall has upgraded this Workspace`** | An older `rolecall` or `rolecall mcp` process stayed running while a newer release upgraded `rolecall.sqlite` | Quit and reopen Rolecall, and reconnect the MCP server in your AI client (run `/mcp` in Claude Code) |
| **Settings or `doctor` reports invalid `workspace.json` or RE2 blocker** | A `blockers` entry fails RE2 compilation, or a Track/Source field has the wrong shape | Fix the reported entry under **More › Settings** or via `update_settings`, then re-run `rolecall doctor` |
| **Status moves refused while submission is `verify`** | An approved `browser_submission` attempt has not been reconciled | Ask your AI client to check `browser_submission` with `action: "status"`, verify whether the employer received the application, and resolve with `confirm` or `not_received` |
| **Editor button warns or fails to open files** | `editor` resolves to a terminal editor (`vi`) or a missing binary | Set a GUI Editor with a wait flag—such as `code --wait`—under **More › Settings › Folders and editor** |
| **`The Editor is not approved`** | Browser mode, or two cancelled questions in one run | If you chose the command shown, run `rolecall approve-editor` in a terminal ([Approve your Editor](../setup/configuration.md#approve-your-editor)); otherwise change the Editor in Settings |
| **`Could not save the Editor approval`** | Your account cannot write to or read `.editor-approval` or its folder, beside `config.toml` | Run the `chmod` command in the message, then try again. If it is refused, another account owns them, often after running Rolecall with `sudo`: run `sudo chown "$USER"` on the same paths first. Until then, open the file named in the message yourself |
| **No window opens on Linux or over SSH** | Missing `DISPLAY` / `WAYLAND_DISPLAY`, missing GTK4/WebKitGTK libraries, or running the `nogui` build | Install GTK4 and WebKitGTK 6.0 ([Install](../setup/install.md#linux)), or run `rolecall --browser --no-open` ([Browser mode](../setup/browser-mode.md)) |
| **Unexpected network hosts or AI refusals** | An AI client called `fetch_ad` / `run_sweep` or hit a Guardrail mode | Inspect `<workspace>/.rolecall-activity.log` (`tail -n 20 ~/.rolecall/workspace/.rolecall-activity.log`) to review contacted hostnames, tools, and guardrail outcomes |
