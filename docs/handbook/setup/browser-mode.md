# Browser mode (`--browser`)

Browser mode serves the full Desktop app on `127.0.0.1` in your own web browser when you use the headless `nogui` build, work over WSL without GUI libraries, or troubleshoot a native WebView problem.

## Start browser mode

Keep unused sign-in links private: each printed URL carries a secret token that opens your Workspace on `127.0.0.1`. Run `rolecall` with the hidden `--browser` flag (intentionally omitted from `rolecall --help`):

```sh
rolecall --browser                # start on 127.0.0.1 and open your default browser
rolecall --browser --no-open      # print the single-use sign-in URL without launching a browser
rolecall --browser --dir ~/jobs   # open a specific Workspace in your browser
```

You know it worked when the terminal prints an `http://127.0.0.1:<port>/...` sign-in URL and your browser lands on the **Today** screen.

## Manage the session

- **Issue a fresh sign-in link:** Each link signs in once. If you close your browser or clear cookies, press `Enter` in the terminal running `rolecall --browser` to print a new single-use link.
- **Native-only actions:** Folder pickers and **Reveal** buttons that rely on the native desktop shell hide automatically in browser mode; type folder paths directly on **More › Settings › Backup and export** instead. Use a folder on this computer: network paths are refused.
- **Open files in your Editor:** Run `rolecall approve-editor` in a terminal once, and again whenever the Editor command changes ([Approve your Editor](configuration.md#approve-your-editor)).
- **Stop the server:** Press `Ctrl+C` in the terminal. Quitting closes the loopback server, stops reminder checks, and invalidates all session tokens in memory.
