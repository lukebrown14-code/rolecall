# Desktop app packaging

[Issue #510](https://github.com/lukebrown14-code/rolecall/issues/510) must apply these
checks to every package. The smoke test changes only its temporary copy of Electron.

## Before signing

Stage the app, then set and read back the fuses on the **actual staged app**. Run these
commands from the repository root with the desktop development dependencies installed.
Set `app` to the Electron executable on Windows or Linux, or the .app bundle on macOS.

```sh
node desktop/fuses.mjs "$app"
node desktop/tests/fuses.mjs "$app"
```

Stop packaging if either command fails. Sign only after both pass. Changing the fuses
changes the signed binary. Keep RunAsNode, NODE_OPTIONS and the Node inspector disabled
on every platform.

## When shipping app.asar

On macOS and Windows, include the archive integrity metadata in the package. Enable
`EnableEmbeddedAsarIntegrityValidation` and `OnlyLoadAppFromAsar` in
[the fuse settings](../../desktop/fuses.mjs) for those packages. Update
[the check](../../desktop/tests/fuses.mjs) to require both switches on there.
The current unpacked test app still needs both off.

## Ubuntu sandbox

Install and load an AppArmor profile that grants `userns` to the exact installed
Electron executable. Unload it on removal. Keep the system restriction and Chromium
sandbox enabled. Verify renderer isolation on Ubuntu 24.04 using the
[package test and namespace checks](../research/electron-ubuntu-24-04.md#linux-packaging).
