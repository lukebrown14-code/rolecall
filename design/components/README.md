# Desktop component catalogue

> This catalogue maps the layout before [Daybook](../../DESIGN.md). Its captures and selectors no longer match the app.

The catalogue combines real screenshots of the example Workspace with the Go
templates from the same checkout. Search by label, CSS selector or template name.
Choose **Isolate** to crop a part, **In context** to locate it on the screen or
the source path to read its template. **Templates** also lists files and named
definitions without screenshots, including recovery and native-only actions.

## Rebuild

Use the same Playwright installation as [the app checks](../app.cjs). Run the
commands from the repository root. Use fresh, disposable Workspaces. The script
simulates a failed follow-up, records one, then undoes it. Screenshots include
the displayed Workspace paths and example data. Keep the output outside Git.

In one terminal, build once and start the example app.

```sh
demo=$(mktemp -d)
cp -R examples/workspace "$demo/example"
mkdir "$demo/empty"
cp examples/workspace/workspace.json "$demo/empty/"
go build -tags nogui -o "$demo/rolecall" ./cmd/rolecall
"$demo/rolecall" --browser --no-open --dir "$demo/example"
```

In another terminal, capture the example screens. Paste the local sign-in URL
at the hidden prompt. Keep it private.

```bash
export ROLECALL_SHOTS=$(mktemp -d)
read -rs -p 'Example URL ' ROLECALL_APP_URL
ROLECALL_APP_URL="$ROLECALL_APP_URL" node design/components/capture.cjs example
```

Stop the example server and start the empty Workspace in the first terminal.

```sh
"$demo/rolecall" --browser --no-open --dir "$demo/empty"
```

Return to the second terminal. Capture the first-run states and build the
standalone HTML file. Open the printed path in a browser.

```bash
read -rs -p 'Empty Workspace URL ' ROLECALL_APP_URL
ROLECALL_APP_URL="$ROLECALL_APP_URL" node design/components/capture.cjs empty
unset ROLECALL_APP_URL
node design/components/build.cjs
```

## Extend coverage

Add a screen to [capture.cjs](capture.cjs) and map its visible parts in
[examples.cjs](examples.cjs). The builder checks that every screen is used,
each selected element has visible bounds and every source points to one
template or file. Use the filename for definitions such as `content` shared
by several screens. The original [design reference](index.html) is separate.
