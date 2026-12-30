# Electron on Ubuntu 24.04

[Rolecall #506](https://github.com/lukebrown14-code/rolecall/issues/506) checks two conditions for
[ADR-0025](../adr/0025-electron-desktop-shell-on-three-platforms.md). The installed Desktop app
has to open with Chromium's sandbox active, and idle memory has a 350 MiB limit including Go.

**The Ubuntu sandbox passed. Default graphics exceeded the memory limit in all five runs.**
Pause the Electron rollout for review under ADR-0025.

## Results

The existing `electron` job ran on GitHub's hosted amd64 Ubuntu 24.04.5 runner with kernel
`7.0.0-1018-aws` and `kernel.apparmor_restrict_unprivileged_userns=1`. The package opened Today
and passed the navigation and MCP refresh smoke test. In each of the ten memory runs, the browser
process was attached to `rolecall-506 (unconfined)`. The Today renderer ran in separate user, PID
and network namespaces with `NoNewPrivs=1` and `Seccomp=2`. The renderer had one seccomp filter
and the browser had zero. The job purged the package and checked that the profile was unloaded
and the system restriction was still `1`.

| Graphics acceleration | PSS per run (MiB) | Median (MiB) | Min–max (MiB) | Within 350 MiB |
| --- | --- | ---: | ---: | ---: |
| On (Electron default) | 353.51, 351.21, 352.11, 352.41, 353.98 | 352.41 | 351.21–353.98 | 0 of 5 |
| Off | 273.97, 276.86, 276.05, 277.92, 276.41 | 276.41 | 273.97–277.92 | 5 of 5 |

The Go process used about 35 MiB in each run. Swapped PSS was zero. The job returned a failure
because of the memory limit. [Runner log and per-process measurements](https://github.com/lukebrown14-code/rolecall/actions/runs/52734083146/job/163210652603).

**Recommended default for review is off.** It saved 76 MiB at the median in the software-rendering
case and left at least 72 MiB of headroom in each run. The runner reported
`gpu_compositing=disabled_software` for both settings and had no DRI device nodes.
The benchmark leaves the app's setting alone pending the gate review and a test on an Ubuntu
machine with working GPU acceleration.

## Method

The [framework comparison](desktop-framework-comparison.md#later-benchmark-all-three-on-one-machine)
sums proportional set size (PSS) plus swapped PSS over the process tree 20 seconds after launch. This
test uses the same calculation, counting shared pages proportionally and reading
`/proc/PID/smaps_rollup` for Electron, all its child processes and the Go program. It also checks for
detached helpers in the same run. A fresh copy of the 13-Application `examples/workspace` and a
fresh Electron profile are used for each launch. The test alternates graphics acceleration on and
off, five runs each. The on setting uses Electron's default. The off setting calls
`app.disableHardwareAcceleration()` before Electron is ready.

The comparison used Electron 45.8.2 in an ARM64 Ubuntu 26.04 container and a trial shell. This test
uses the pinned Electron 45.8.3, the installed V1 shell and the private pipe from #518. Both use Xvfb.
No window opens on a physical display. A hidden X11 display without a GPU measures a software
rendering case. The gap between the two settings can differ on a GPU-equipped machine.

## Linux packaging

- **Ubuntu 24.04 `.deb`.** The test package installs under `/opt/rolecall-506`. Its
  `postinst` loads an AppArmor profile that grants `userns` to the exact Electron executable.
  `prerm` unloads it on removal. The helper `chrome-sandbox` is omitted, so Electron must use
  Chromium's namespace sandbox. The Ubuntu-wide user namespace restriction stays enabled.
  See the [Ubuntu release notes](https://documentation.ubuntu.com/release-notes/24.04/) and
  [Chromium's sandbox description](https://chromium.googlesource.com/chromium/src/+/main/sandbox/linux/README.md).
- **Fedora `.rpm`.** Test the namespace sandbox with Fedora's SELinux policy enforcing.
  The Ubuntu AppArmor install hook is specific to systems that use that AppArmor restriction.
  See the [Fedora SELinux test](https://fedoraproject.org/wiki/QA:Testcase_base_selinux).
- **Arch package.** Test the namespace sandbox on the standard kernel. Arch's hardened kernel
  disables unprivileged user namespaces by default. Supporting that setup would need a separate
  sandbox test, such as one with Chromium's root-owned setuid helper, under the target kernel's
  policy. See [Arch's namespace settings](https://wiki.archlinux.org/title/Security#Disable_unprivileged_user_namespaces).

The Fedora and Arch package notes describe what to validate on those systems. The test package is
Ubuntu-specific and uses only fictional Workspaces. Before using this profile for a release,
review Electron's package-time [fuses](https://www.electronjs.org/docs/latest/tutorial/fuses/) so
the namespace grant also accounts for Electron's general-purpose Node mode.

On a disposable Ubuntu 24.04 host with Go, Node, Xvfb, xauth and passwordless sudo, run
`desktop/tests/ubuntu-sandbox.sh` from the repository root to build, install, check and purge it.
The [measurement commit](https://github.com/lukebrown14-code/rolecall/commit/2ef494128880899a5f81e4fab308b8ca6bfec8e3)
shows the temporary edit to the existing CI job. The report restores the regular smoke job.
