# Electron, React Native and Tauri for the Desktop app

Researched 29 December 2026. This is evidence for a decision, not a decision.

> **Update, 30 December 2026.** The Owner then chose Electron for V1, on macOS, Linux and Windows. See
> [ADR-0025](../adr/0025-electron-desktop-shell-on-three-platforms.md). A later benchmark of all three
> shells is [below](#later-benchmark-all-three-on-one-machine). It replaces this report's estimate for
> Tauri and its rough Electron comparison. The recommendation that follows was written before both.

Labels: **[S]** sourced, **[M]** measured or counted, **[I]** inference. Points about Rolecall's own
code were read from this repository.

## Recommendation

Keep the Qt Quick plan if lower memory use is still the goal. None of the three has been shown to
meet its limit of 150 MiB for the finished app.

- **Electron** can show the current screens unchanged, but it used 274 to 335 MiB in a trial.
- **Tauri** can also keep the current screens, but it uses the same WebKit engine as today, so a
  large saving is unlikely. It was not measured.
- **React Native** might use less memory, but it has no official Linux version and reuses none of
  the current HTML, CSS or JavaScript directly.

If the goal changes, the answer changes:

| If the main goal is | Look first at |
| --- | --- |
| Low memory on old laptops | Qt Quick, as planned |
| Keeping the current screens and one engine on every system | Electron shell |
| Keeping the current screens with ready-made installers and updates | Tauri shell |
| A phone app | React Native, as a separate companion app |

## Side by side

| | Electron | React Native | Tauri |
| --- | --- | --- | --- |
| Current stable | 45.8.2 [S1] | 0.89.1 [S2] | 2.13.1 [S3] |
| Linux | Official, amd64 and arm64 [S4] | Community ports only [S5] | Official, on GTK3 [S6] |
| macOS | Official, 13 or later [S4] | Microsoft version, 0.83.2 [S7] | Official |
| Windows | Official [S4] | Microsoft version, 0.85 [S8] | Official |
| iOS and Android | No | Official | Yes, but not with a Go sidecar [S9] |
| Reuse of current screens | All, with a shell [M] | None directly [I] | Almost all, with a shell [I] |
| Idle memory with Go | 274 to 335 MiB [M] | No figure found | Not measured |
| Engine download | 121 to 125 MB per system, zipped [S1] | No figure found | Uses system WebKit; AppImages 70 MB or more [S10] |
| Who patches the engine | Rolecall | Rolecall, through its dependencies | The operating system, except in AppImages |
| New languages | JavaScript | TypeScript, plus native code | Rust |

Windows needs more work with any of them, because the Workspace lock supports only Linux and macOS.

Rolecall v0.10.1 downloads are 8.5 to 9.3 MB on Linux and 20.7 MB for the universal macOS DMG [M].

## Memory

| Build | Idle memory | Source |
| --- | ---: | --- |
| Current app with performance changes | 279 to 281 MiB | [#448][448] |
| The same with #447 | 239 to 258 MiB | [#448][448] |
| Electron shell, default | 333 to 335 MiB | This research |
| Electron shell, hardware acceleration off | 274 to 276 MiB | This research |
| Qt Quick trial, one screen | 99 MiB | [#448][448] |
| Limit in the Qt plan, finished app | 150 MiB | ADR-0021 on `rewrite/qt-quick` |

**Compare the Electron rows with the others only roughly.** All use PSS plus swapped PSS over the
whole process tree, including Go, but Electron ran on a different machine. The current app was not
measured on that machine, so there is no baseline there.

Electron method: version 45.8.2 loading `rolecall --browser` (`nogui` build) with a fresh copy of
`examples/workspace`. Three runs per setting, read 20 seconds after launch, on ARM64 Linux with
30 GiB of RAM, Xvfb, no GPU and the sandbox off.

For Tauri, an earlier v0.9.0 run in #448 had about 283 of 399 MiB in WebKit's web and network
processes. Tauri keeps those processes [I]. It uses GTK3 rather than GTK4, which could move the
figure either way.

### Later benchmark: all three on one machine

Medians of three runs each. Memory uses the 13-Application example, with Go included. Speed uses 520
fictional Applications.

| Build | Idle memory | Screen switch | Scrolling |
| --- | ---: | ---: | ---: |
| Electron, default | 361 MiB | 130 ms | 60 fps |
| Electron, graphics acceleration off | 304 MiB | 211 ms | 60 fps |
| Tauri, default | 671 MiB | 1,001 ms | 12 fps |
| Tauri, low memory | 393 MiB | 324 ms | 20 fps |
| Tauri, low memory and no DMA-BUF | 315 MiB | 329 ms | 22 fps |
| Current shell, default | 772 MiB | 1,293 ms | 8 fps |
| Current shell, low memory | 388 MiB | 344 ms | 18 fps |
| Current shell, low memory and no DMA-BUF | 331 MiB | 299 ms | 21 fps |

- **Low memory** for the current shell is the mode it turns on by itself with 8 GB of RAM or less
  (`GSK_RENDERER=cairo`, `GDK_DISABLE=gl,vulkan`). Tauri had WebKit acceleration off and the same
  cache setting. **No DMA-BUF** adds `WEBKIT_DISABLE_DMABUF_RENDERER=1`.
- **Method:** `main` at `3f3acac`, Electron 45.8.2, Tauri 2.13.1, WebKitGTK 2.52.6 and GTK 4.22.4 in
  one Ubuntu 26.04 container. Memory is PSS plus swapped PSS over the process tree, 20 seconds after
  launch. Electron and the current shell ran with their sandboxes on.
- **Limits:** ARM64 Linux with 30 GiB of RAM, Xvfb and no graphics card, so everything was drawn in
  software. A working graphics card could change the results a lot. Other jobs were running, so the
  speed figures are approximate. macOS, Windows and old laptops were not tested. The Electron and
  Tauri shells were bare windows without native features.

The [Ubuntu 24.04 package test](electron-ubuntu-24-04.md) applies this method to the installed V1 shell.

## Ways to build it

| | What changes | Size of the work [I] |
| --- | --- | --- |
| Shell around the current app (Electron or Tauri) | The native window code and packaging. Screens stay | Small |
| New interface over the Go backend (any of the three) | About 17,700 lines of desktop Go, plus templates, CSS, JavaScript and about 440 screen tests | Large |
| Full rewrite | The above, plus storage (about 19,300 lines), MCP (about 6,500) and the rest | Very large |

In the first two, `rolecall mcp`, SQLite and the Workspace lock stay in Go unchanged. A new
interface could reuse the private typed interface designed on `rewrite/qt-quick`.

A full rewrite has no memory case. The Go backend used about 23 MiB on its own in #448.

## Electron

**For**

- The current screens rendered correctly with no code changes [M].
- The same Chromium engine runs on every system.
- Text selection, tables and form behaviour stay those of a browser [I].

**Against**

- Rolecall would ship Chromium and Node, and their security fixes with them. Electron supports the
  latest three major versions and releases a new one every 8 weeks [S11].
- The built-in updater does not support Linux [S12]. electron-builder has one that does [S13].
- Ubuntu 24.04 restricts the feature Electron's sandbox relies on. This stopped Electron apps from
  opening [S14], so packages need extra setup.
- On Linux, spell-check dictionaries download from a Google server by default [S15]. That needs
  turning off or bundling to respect ADR-0005.

## React Native

**For**

- It is the only one of the three whose main target is phones.
- Native controls without a web engine could plausibly use much less memory [I].

**Against**

- The Linux ports are new. `react-native-gtk` began in November 2026 and is x86-64 only [S16].
  `react-native-gtk4` supports arm64, but began in October 2026 and has one human contributor [S17].
- Core supports 0.87 to 0.89 [S2]. The macOS version is on 0.83 and Windows on 0.85, so both are
  behind that window.
- On `react-native-gtk4`, text selection stops at each paragraph [S18]. The Qt plan rejected Slint
  partly for this.
- Core has no Markdown component. One library draws tables on macOS but not GTK, and its VoiceOver
  support on macOS is only a stub [S19].

`react-native-web` inside a browser shell avoids the Linux gap, but brings back a web engine and its
memory. Plain React would do the same job [I].

A phone app also needs a way to reach the Workspace. ADR-0005 keeps Owner data on the computer, so
any sync or network link needs a new decision.

## Tauri

**For**

- It keeps the current screens and has ready-made installers and a signed updater [S20].
- The operating system patches the web engine, as it does today.

**Against**

- Stable Tauri uses GTK3 and `webkit2gtk-4.1` [S6]. Rolecall already uses GTK4 and WebKitGTK 6.0.
  The changes to move Tauri [S21] and its web view library [S22] to GTK4 are still open.
- Tauri 3 is in alpha, so adopting version 2 now could mean another migration soon.
- Open Linux reports cover missing dialogs in the accessibility tree [S23] and a misplaced input
  method window [S24]. The first is blamed on WebKitGTK, so today's app may share it.

ADR-0012 and ADR-0014 rejected Tauri. Their reasons mostly stand:

| Reason | Now |
| --- | --- |
| Adds Rust beside Go | Still true if Go stays |
| Two processes | Still true, but the Qt plan accepts two |
| A localhost server to secure | True for a shell, not for a new interface |
| Adds nothing Rolecall needs | Mostly true. It adds installers and an updater, but no memory saving is shown |

## Decisions that would need changing

- **ADR-0014** (one native window, one process): superseded by any of the three.
- **ADR-0012** (Go and HTMX, no Node): amended for an Electron shell, and its Tauri rejection
  reversed for Tauri. Superseded by any new interface.
- **ADR-0003** (one place starts processes): needs an exception for the shell starting Go.
- **ADR-0005** (data stays local): stands, but update checks and dictionary downloads need a ruling.
- **ADR-0021 on `rewrite/qt-quick`**: replaced by any of the three. `main` has a different ADR-0021,
  so the Qt one needs a new number before it merges.

## Not verified

- Memory for Tauri and React Native, and Electron memory on macOS, on a 4 GB machine or with the
  sandbox on.
- A real screen reader, Japanese or Chinese input and high contrast, on any of the three.
- Signing and notarising a macOS app that contains the Go program.
- Startup on an old laptop. The Electron trial loaded Today in about 0.3 seconds, but that was a
  warm start on a fast machine and left out Go's startup.

## If you want to test one

Wrap the current app in Tauri and measure it beside the current app and Electron on the #448
machine. It answers the largest open question here at the lowest cost. Stop if it is over 150 MiB.

## Sources

Checked again against the source when merging: S1, the 0.89.1 release in S2, S7, S8, S14, S18, S21
to S24, the age and contributors of the two GTK ports, and Rolecall's download sizes. The rest come
from the individual research passes.

- S1: [Electron 45.8.2 release](https://github.com/electron/electron/releases/tag/v45.8.2)
- S2: [React Native releases and support](https://reactnative.dev/docs/releases)
- S3: [Tauri 2.13.1 release](https://github.com/tauri-apps/tauri/releases/tag/tauri-v2.13.1)
- S4: [Electron platform support](https://github.com/electron/electron/blob/main/README.md#platform-support)
- S5: [React Native out-of-tree platforms](https://reactnative.dev/docs/out-of-tree-platforms)
- S6: [Tauri web view versions](https://v2.tauri.app/reference/webview-versions/) and [wry README](https://github.com/tauri-apps/wry/blob/dev/README.md)
- S7: [react-native-macos releases](https://github.com/microsoft/react-native-macos/releases)
- S8: [react-native-windows releases](https://github.com/microsoft/react-native-windows/releases)
- S9: [Tauri shell plugin](https://v2.tauri.app/plugin/shell/)
- S10: [Tauri AppImage guide](https://v2.tauri.app/distribute/appimage/)
- S11: [Electron version support policy](https://github.com/electron/electron/blob/main/docs/tutorial/electron-timelines.md#version-support-policy)
- S12: [Electron autoUpdater platform notices](https://github.com/electron/electron/blob/main/docs/api/auto-updater.md#platform-notices)
- S13: [electron-builder auto update](https://www.electron.build/docs/features/auto-update/)
- S14: [Electron issue 41066](https://github.com/electron/electron/issues/41066), now closed
- S15: [Electron spell checker](https://github.com/electron/electron/blob/main/docs/tutorial/spellchecker.md)
- S16: [react-native-gtk status](https://react-native-gtk.dev/getting-started/status/)
- S17: [react-native-gtk4](https://github.com/curiosity26/react-native-gtk4)
- S18: [react-native-gtk4 components](https://github.com/curiosity26/react-native-gtk4/blob/main/docs/components.md)
- S19: [enriched-markdown macOS guide](https://github.com/software-mansion/enriched-markdown/blob/main/docs/docs/react-native/guides/macos.md)
- S20: [Tauri distribution](https://v2.tauri.app/distribute/) and [updater](https://v2.tauri.app/plugin/updater/)
- S21: [Tauri pull request 14684](https://github.com/tauri-apps/tauri/pull/14684)
- S22: [wry pull request 1767](https://github.com/tauri-apps/wry/pull/1767)
- S23: [Tauri issue 16733](https://github.com/tauri-apps/tauri/issues/16733)
- S24: [Tauri issue 11412](https://github.com/tauri-apps/tauri/issues/11412)

[448]: https://github.com/lukebrown14-code/rolecall/issues/448
