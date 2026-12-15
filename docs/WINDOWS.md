# cuttle on Windows

cuttle runs on Windows 11 and Windows 10 22H2, on x64 (amd64) and Arm64.
There it routes, chains, accepts remote clients, forwards TCP ports and
serves as an RD Gateway, serves the admin UI and statistics, reloads,
and stops with a drain, as on macOS, but it cannot select network
interfaces. This guide gives the Windows steps. The
[README](../README.md) describes what cuttle does and how to configure it,
and [design 0011](design/0011-windows-platform.md) records the decisions
behind this guide.

Every release from 0.3.0 on has Windows zips, which the project's
release workflow builds into a draft GitHub release. The first Windows
release is published only after a tester outside the project has run
the [Windows checklist](WINDOWS_CHECKLIST.md) on its zips
([design 0011 D15](design/0011-windows-platform.md#d15-outside-tester-and-milestone-close)).
No release has passed that check yet, so none is published and no
Windows zip can be downloaded. Until one is, build the zips from the
release tag
([Build the zips from the tag](#build-the-zips-from-the-tag)). Below,
`X.Y.Z` stands for the version you install.

Conventions:

- Commands are PowerShell, valid in Windows PowerShell 5.1, which every
  Windows has, and in PowerShell 7. Run them in a window of your own
  account, without "Run as administrator", unless a step says
  **administrator**.
- `<you>` stands for your user name, `<PC>` for the computer's name, and
  `C:\Users\<you>` for your user folder. Addresses such as `198.51.100.6`
  are examples.
- Some Windows behavior has not yet been tried on a Windows machine. A
  note marked **Unverified** names the step of the
  [Windows checklist](WINDOWS_CHECKLIST.md) that checks it.

## Requirements

- Windows 11, or Windows 10 22H2.
- The zip for your processor: `cuttle-X.Y.Z-windows-amd64.zip` for x64
  and `cuttle-X.Y.Z-windows-arm64.zip` for Arm64.
  `(Get-CimInstance Win32_Processor).Architecture` prints `9` on x64 and
  `12` on Arm64. Windows 10 on Arm cannot run x64 programs, so it needs
  the Arm64 zip; Windows 11 on Arm runs both, the Arm64 one natively.
- A machine where Smart App Control is not On
  ([Unsigned binaries](#unsigned-binaries)).
- A standard account. Only the firewall rules of non-loopback listeners,
  the hosts entry of an RD Gateway client, a Name Resolution Policy
  Table rule, and the WinHTTP proxy setting need an administrator.

## Install

cuttle goes into `%LOCALAPPDATA%\Programs\cuttle`, the per-user programs
folder. The path stays the same across upgrades, which the logon task and
a firewall rule rely on, and nothing is installed for other accounts.

### Build the zips from the tag

While no Windows release is published, build the zips on a Mac or a
Linux machine with Git and Go. The `go` that comes first on the `PATH`
must be exactly the Go version that `tools/release/main.go` pins at the
tag (`pinnedGo`), such as go1.27.4 for v0.3.0 to v0.6.0: the build
refuses any other version, and it ignores `GOTOOLCHAIN`, so a newer Go
does not fetch the pinned one for it. The block below reads the pinned
version and puts it first on `PATH`: when your `go` is another version,
Go 1.21 or later downloads the pinned one into its module cache, checks
it against the Go checksum database, and prints where it is. You can
instead download that version's archive for your system from
<https://go.dev/dl/>, unpack it, and put its `go/bin` directory first on
`PATH`. If you were given the draft's zip and `SHA256SUMS`, as a tester
is, skip the build.

```sh
git clone https://github.com/neutrospec/cuttle.git
cd cuttle
git checkout vX.Y.Z
pinned=$(awk -F'"' '/pinnedGo =/ { print $2 }' tools/release/main.go)
goroot=$(GOTOOLCHAIN=$pinned go env GOROOT) && export PATH="$goroot/bin:$PATH"
go version          # go version <the pinned version> ...
go run ./tools/release build -ref vX.Y.Z -out ../cuttle-X.Y.Z-windows
```

- The checkout must be clean and at the tag, and the output directory
  outside the checkout and empty or new.
- The output directory then holds `cuttle-X.Y.Z-windows-amd64.zip`,
  `cuttle-X.Y.Z-windows-arm64.zip`, `SHA256SUMS`, and `notes.md`. The
  zips and `SHA256SUMS` are the same, byte for byte, as those of the
  release workflow's draft: the project's release check rebuilds them
  this way for each release and has found them identical. The build
  checks its output before it exits.
- Copy the zip for your processor and `SHA256SUMS` to the Windows
  machine, into `Downloads`, by any means. Then run the
  [Download and check](#download-and-check) block without its two
  `curl.exe` lines, and continue from there.

### Download and check

```powershell
$v    = "X.Y.Z"   # the version to install
$arch = if ((Get-CimInstance Win32_Processor).Architecture -eq 12) { "arm64" } else { "amd64" }
$zip  = "cuttle-$v-windows-$arch.zip"
$base = "https://github.com/neutrospec/cuttle/releases/download/v$v"
Set-Location "$env:USERPROFILE\Downloads"
curl.exe -fLO "$base/$zip"
curl.exe -fLO "$base/SHA256SUMS"
$got  = (Get-FileHash -Algorithm SHA256 $zip).Hash.ToLower()
$want = (-split (Select-String -Path SHA256SUMS -SimpleMatch "  $zip").Line)[0]
if ($got -and $got -eq $want) { "SHA-256 OK: $got" } else { "SHA-256 MISMATCH: do not install $zip" }
```

The last line must print `SHA-256 OK`. On `MISMATCH`, delete both files
and stop. `SHA256SUMS` has one line per zip: the 64 hex digits of its
SHA-256, two spaces, and its name. `curl.exe` is the curl that ships with
Windows; in Windows PowerShell 5.1, plain `curl` is a different command.
Once a release is published, you can also download both files from the
release page with a browser into Downloads and run the block without
its two `curl.exe` lines. Until then the `curl.exe` lines fail, and the
files come from your own build
([Build the zips from the tag](#build-the-zips-from-the-tag)).

With the [GitHub CLI](https://cli.github.com/), this also checks that
the zip was built by the project's release workflow,
`windows-release.yml`, on GitHub's own runners:

```powershell
gh attestation verify $zip --repo neutrospec/cuttle `
    --signer-workflow neutrospec/cuttle/.github/workflows/windows-release.yml `
    --deny-self-hosted-runners
```

For a zip that you built from the tag, the same command shows whether
it is the file that the workflow built and attested for the draft.

### Unpack and add to the PATH

Run this in the same window, only after `SHA-256 OK`:

```powershell
Unblock-File $zip
$dir = "$env:LOCALAPPDATA\Programs\cuttle"
New-Item -ItemType Directory -Force $dir | Out-Null
Expand-Archive -Path $zip -DestinationPath $dir -Force
Get-ChildItem $dir | Unblock-File
$key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment", $true)
$p = [string]$key.GetValue("Path", "", "DoNotExpandEnvironmentNames")
if (($p -split ";") -notcontains $dir) {
    $key.SetValue("Path", (@(@($p -split ";") | Where-Object { $_ }) + $dir) -join ";", "ExpandString")
}
$key.Close()
$env:Path += ";$dir"   # this window; other windows after your next sign-in
cuttle version
```

The folder then holds `cuttle.exe`, `LICENSE`, and `README.txt`, and
`cuttle version` prints `cuttle X.Y.Z` with the Go version.

- `Unblock-File` removes the Mark of the Web
  ([Unsigned binaries](#unsigned-binaries)). It runs on the zip before
  unpacking, so the unpacked files carry no mark, and once more on the
  unpacked files. On a file without a mark it does nothing.
- The block adds the folder to your user `Path` in the registry. It reads
  the value unexpanded and writes it back as `REG_EXPAND_SZ`, because
  `[Environment]::SetEnvironmentVariable` would rewrite it as `REG_SZ`
  and freeze every `%VARIABLE%` entry in it. The registry write notifies
  no running program, so other windows find `cuttle` after your next
  sign-in; until then, use this window or the full path
  `& "$env:LOCALAPPDATA\Programs\cuttle\cuttle.exe"`.

> **Unverified.** Step
> [A24](WINDOWS_CHECKLIST.md#a24--install-and-remove-with-the-guides-commands-required)
> runs both blocks without the two `curl.exe` lines, because the files of
> an unpublished release cannot be downloaded yet, and checks that the
> `Path` keeps its type and entries.
> [A3](WINDOWS_CHECKLIST.md#a3--download-check-and-unblock-required) and
> [A4](WINDOWS_CHECKLIST.md#a4--version-and-paths-required) check the
> hash comparison, `Unblock-File`, `Expand-Archive`, and
> `cuttle version` on their own.

## Unsigned binaries

The Windows builds are not code-signed. Windows treats such a program as
follows:

- **Mark of the Web.** A browser marks a downloaded file with a
  `Zone.Identifier` stream, and Windows checks marked files more strictly.
  `Unblock-File` removes the stream; the install commands run it on the
  zip and on the unpacked files.
- **SmartScreen.** A marked, unsigned program opened from Explorer shows
  "Windows protected your PC"; "More info" and then "Run anyway" start
  it. Each new version starts again without reputation. Unblocked files do
  not show the warning. Programs started from a console most likely do
  not show it either, by a secondary source, and nothing documents the
  case of a scheduled task, so this guide relies on unblocking alone.
- **Smart App Control.** Where Smart App Control is On, Windows blocks
  every unsigned program without a positive reputation, wherever it came
  from, and offers no exception for one file: cuttle does not run on such
  a machine. Its state is in Windows Security, App & browser control,
  Smart App Control settings; Windows 10 has no such setting. Recent
  Windows versions let it be turned on without a clean installation,
  after which cuttle no longer starts. Turning it off affects the whole
  machine; this guide states that and does not recommend it.
- **Antivirus.** Antivirus programs often flag Go programs by mistake.
  Check the download with `SHA256SUMS` and the attestation first; then a
  detection can be reported to its vendor, for Microsoft Defender
  through Microsoft's file submission page.

> **Unverified.** Step
> [A2](WINDOWS_CHECKLIST.md#a2--smart-app-control-required) records
> what Smart App Control does to `cuttle.exe`, and the optional part of
> [A3](WINDOWS_CHECKLIST.md#a3--download-check-and-unblock-required)
> records the SmartScreen warning.

## First run

```powershell
cuttle init                 # writes the starter configuration and prints its path
notepad "$env:LOCALAPPDATA\cuttle\config.toml"
cuttle check                # after every edit
cuttle admin passwd         # 12 to 128 bytes, typed twice without echo
cuttle serve                # runs in this window; Ctrl+C stops it
```

- The starter configuration puts the proxy on `127.0.0.1:3128` and the
  admin UI on `http://127.0.0.1:3129/`, sends everything `direct`, and
  holds commented examples. The [README](../README.md) describes the
  rules, upstreams, and remote clients it can hold.
- `cuttle check` prints `<path>: ok, N warning(s)`, or each error with
  its key and line followed by `<path>: N error(s), N warning(s)`, and
  then exits 1.
- `cuttle serve` writes its log to `cuttle.log` and, in a console, to the
  window as well. The line with `msg=started` means it serves. Then open
  `http://127.0.0.1:3129/` in a browser and sign in with the password.
  Sign-in stays disabled until `cuttle admin passwd` has set one; a new
  password needs no restart.
- From another window: `cuttle status` shows the listeners, upstreams,
  counters, tunnels, and paths (`open files  n/a` is normal on Windows);
  `cuttle reload` applies an edited configuration without dropping
  tunnels; `cuttle stop` stops cuttle ([Stop and restart](#stop-and-restart)).
  `cuttle paths` lists every file.
- Run cuttle as yourself, not from an administrator window. Files that an
  elevated window creates may belong to Administrators, which cuttle
  accepts, but nothing needs elevation.
- The admin password prompt works in Windows Terminal, PowerShell, and
  `cmd.exe`. In a terminal without a Windows console, such as Git Bash's,
  cuttle says `standard input is not a terminal; use --stdin to read the
  password from it`, and `cuttle admin passwd --stdin` reads the password
  as one line from standard input.

> **Unverified.** The default listeners use only loopback addresses and
> most likely raise no firewall prompt
> ([A9](WINDOWS_CHECKLIST.md#a9--serve-and-status-required)). The
> password prompt in each terminal is
> [A8](WINDOWS_CHECKLIST.md#a8--the-admin-password-prompt-required-other-terminals-optional),
> and the owner of files made in an elevated window is
> [A7](WINDOWS_CHECKLIST.md#a7--default-permissions-of-new-files-required-admin-part-optional).

## Clients

Point clients at the HTTP proxy `http://127.0.0.1:3128`; cuttle carries
HTTPS through `CONNECT` tunnels without decrypting them.

- **System proxy.** Settings, Network & internet, Proxy, Manual proxy
  setup: turn it on with address `127.0.0.1` and port `3128`. Chrome and
  Edge, and most programs that use the Windows (WinINET) proxy setting,
  follow it.
- **Microsoft Store apps.** A system proxy on `127.0.0.1` cuts packaged
  (Store) apps off the network: Windows drops their connections to a
  proxy on loopback by design, and only an administrator can exempt an
  app from that isolation. If you use such apps, prefer the per-program
  settings below to the system proxy.
- **Per program.** Chrome and Edge also take
  `--proxy-server=http://127.0.0.1:3128` on their command line; the flag
  most likely applies only when it starts the browser, not to a window
  that joins one already running. `curl.exe` takes
  `-x http://127.0.0.1:3128`, or reads `$env:HTTPS_PROXY` and
  `$env:HTTP_PROXY` set in its window, as many command-line tools do:

  ```powershell
  curl.exe -x http://127.0.0.1:3128 https://example.com/
  $env:HTTPS_PROXY = "http://127.0.0.1:3128"   # this window only
  ```

- **Certificate revocation.** `curl.exe` and other programs that use
  Windows' own TLS (Schannel) fetch certificate revocation data through
  the separate WinHTTP proxy setting, not through cuttle. Where the
  machine reaches the internet directly, those fetches go directly and
  bypass cuttle's rules. Where it reaches the internet only through
  cuttle, they most likely fail, and `curl.exe` then aborts the request;
  `curl.exe --ssl-revoke-best-effort` continues when the revocation data
  cannot be fetched.
- **WinHTTP proxy (administrator).** An administrator can instead send
  WinHTTP through cuttle with `netsh winhttp set proxy 127.0.0.1:3128`,
  and undo it with `netsh winhttp reset proxy`. The setting is
  machine-wide, with these effects:
  - Windows Update and the other services that run as SYSTEM, and the
    WinHTTP clients of every account, send their traffic to
    `127.0.0.1:3128`. They depend on your cuttle and fail while you are
    signed out or cuttle is stopped.
  - Whenever your cuttle is not running, including while you are signed
    out, any other local account can listen on `127.0.0.1:3128` and
    receive that traffic. It then sees the host names of HTTPS
    connections, and it can read and answer plain-HTTP requests.
  - Packaged apps whose WinHTTP traffic goes to a proxy on loopback lose
    it.

  The choice is yours.

> **Unverified.** Step
> [A10](WINDOWS_CHECKLIST.md#a10--traffic-through-cuttle-required)
> records whether `curl.exe` through cuttle meets a revocation error, and
> [A20](WINDOWS_CHECKLIST.md#a20--browser-and-store-apps-through-the-system-proxy-optional)
> checks Edge and the Store app with the system proxy.

## Start at logon

A per-user scheduled task starts `cuttle serve` each time you sign in. It
is meant to need no administrator (see the note below), runs as your
account with your files, and changes the Task Scheduler defaults that
would hurt a proxy:

| Setting | Task Scheduler's default | This task |
| --- | --- | --- |
| Execution time limit | Stopped 72 hours after it starts | None (`PT0S`) |
| Battery | Not started on battery, and stopped when the PC switches to battery | Started and kept running |
| Priority | 7, below-normal process priority | 4, normal process priority |
| Another start while it runs | Ignored (`IgnoreNew`) | Ignored, set explicitly |
| Restart after a failure | — | Up to 3 times, 1 minute apart |

Stop any `cuttle serve` that runs in a console first, because a second
instance is refused. Then:

```powershell
$exe  = "$env:LOCALAPPDATA\Programs\cuttle\cuttle.exe"
$user = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
$action    = New-ScheduledTaskAction -Execute $exe -Argument "serve"
$trigger   = New-ScheduledTaskTrigger -AtLogOn -User $user
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
$settings  = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -Priority 4 `
    -MultipleInstances IgnoreNew -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName "cuttle" -Description "cuttle proxy" `
    -Action $action -Trigger $trigger -Principal $principal -Settings $settings
Start-ScheduledTask -TaskName "cuttle"
```

To see the settings:

```powershell
$s = (Get-ScheduledTask -TaskName cuttle).Settings
$s.ExecutionTimeLimit; $s.DisallowStartIfOnBatteries; $s.StopIfGoingOnBatteries; $s.Priority
```

These print `PT0S`, `False`, `False`, and `4`.

- The trigger names your account, so the task starts at your sign-in
  only. It runs only while you are signed in.
- The task most likely opens a console window with cuttle's log at each
  sign-in. Minimize it; closing it stops cuttle.
- Stop with `cuttle stop`, not with Task Scheduler's End or
  `Stop-ScheduledTask`, which end cuttle without a drain. Start again with
  `Start-ScheduledTask -TaskName cuttle`.
- Whether Task Scheduler restarts cuttle after it exits with an error,
  such as at an invalid configuration, is not known yet. Run
  `cuttle check` after every edit, and read `cuttle.log` when cuttle is
  not running ([Troubleshooting](#troubleshooting)).
- The task sees the user environment variables in the registry as they
  were at your sign-in, not variables set in a PowerShell window
  ([Files and privacy](#files-and-privacy)).
- A variant without a window, a task with `-LogonType S4U`, is not
  offered until the checklist has shown that a standard user can
  register it and that it finds your files and control socket.
- Remove the task with
  `Unregister-ScheduledTask -TaskName cuttle -Confirm:$false`.

> **Unverified.** Microsoft's documentation implies that a standard user
> can register this task for their own account, and the console window,
> the battery settings, the restart after a kill and after an invalid
> configuration, and the S4U variant are untried.
> [A22](WINDOWS_CHECKLIST.md#a22--start-at-logon-with-a-scheduled-task-required-if-possible)
> checks each of them, with the task pointed at the `cuttle.exe` that
> [A24](WINDOWS_CHECKLIST.md#a24--install-and-remove-with-the-guides-commands-required)
> installs.

## Stop and restart

| How cuttle stops | What it finishes |
| --- | --- |
| `cuttle stop` from any window | The full drain: in-flight plain-HTTP requests get up to 5 s, tunnels close, and statistics are written. It waits until cuttle has exited, 15 s by default (`--timeout 30s` for longer), prints `stopped (pid N)`, and exits 0. |
| Ctrl+C or Ctrl+Break in cuttle's console | The same full drain. A second Ctrl+C exits at once. |
| Closing cuttle's console window | A shorter drain of at most 4 s, because Windows ends the process 5 s after the window closes. |
| Signing out, shutting down, Task Scheduler's End, `Stop-ScheduledTask`, `Stop-Process` | No drain: Windows ends cuttle at once. At most the last 10 s of statistics are lost; decision lines are already in the log, and the next start replaces the leftover control socket. |

`cuttle stop` reaches cuttle through its control socket. When nothing
answers there, it exits 1 with
`cuttle: cannot reach the running service at <path>: …`; when cuttle is
still running after the timeout, it exits 1 with
`cuttle: the service (pid N) is still running after 15s`.

**Reload or restart.** `cuttle reload` and every save in the admin UI
apply a changed configuration without dropping tunnels. Changes to
`proxy.listen` and `admin.listen` take effect only at the next start:
`cuttle reload` then prints `restart required: proxy.listen`, and
`cuttle status` shows it under `config`. Windows has no `SIGHUP`, so
reload only these two ways. To restart, run `cuttle stop`, then
`Start-ScheduledTask -TaskName cuttle` with the logon task, or
`cuttle serve` again in a console.

> **Unverified.** The stop request, Ctrl+C, the console-close drain,
> and the leftover socket are
> [A14](WINDOWS_CHECKLIST.md#a14--stop-request-required) to
> [A17](WINDOWS_CHECKLIST.md#a17--hard-termination-and-the-stale-socket-required);
> A16 records whether the 4 s drain completes.

## Upgrade

1. Read the [changelog](../CHANGELOG.md): its "Upgrading" notes list
   changes that make a new version refuse a file that the old one
   accepted, and other changes that an upgrade brings.
2. `cuttle stop`. `Expand-Archive` cannot replace `cuttle.exe` while it
   runs.
3. Run both [install](#install) blocks with the new version in `$v`,
   after building its zips while no release is published. The `Path` is
   already set, and `-Force` replaces the files.
4. `cuttle check`, and fix what it reports.
5. `Start-ScheduledTask -TaskName cuttle`, or `cuttle serve` in a
   console.

## Remove

This deletes the configuration, password, statistics, logs, and the RD
Gateway's certificate and key; copy `%LOCALAPPDATA%\cuttle\config.toml`
elsewhere first if you want to keep it.

```powershell
cuttle stop
Unregister-ScheduledTask -TaskName "cuttle" -Confirm:$false
$dir = "$env:LOCALAPPDATA\Programs\cuttle"
Remove-Item -Recurse -Force $dir, "$env:LOCALAPPDATA\cuttle"
$key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment", $true)
$p = [string]$key.GetValue("Path", "", "DoNotExpandEnvironmentNames")
$key.SetValue("Path", (@(@($p -split ";") | Where-Object { $_ -and $_ -ne $dir }) -join ";"), "ExpandString")
$key.Close()
```

A command that has nothing to remove, such as `Unregister-ScheduledTask`
without a task, prints an error, and the others still run.

If you set `XDG_*` user variables for cuttle
([Files and privacy](#files-and-privacy)), the next block deletes their
`cuttle` folders, the variables, and `C:\cuttle-run`. It deletes every
one of the four variables that is set for your account, so run it only
if you set them for cuttle alone. A value that is not an absolute path,
which cuttle ignores, loses its variable but no folder:

```powershell
foreach ($n in "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR") {
    $d = [Environment]::GetEnvironmentVariable($n, "User")
    if ($d -match '^([A-Za-z]:\\|\\\\)') {
        Remove-Item -LiteralPath (Join-Path $d "cuttle") -Recurse -Force -ErrorAction SilentlyContinue
    }
    if ($d) { [Environment]::SetEnvironmentVariable($n, $null, "User") }
}
Remove-Item -LiteralPath C:\cuttle-run -Recurse -Force -ErrorAction SilentlyContinue
```

Also:

- Turn off the system proxy if you set it.
- An **administrator** removes the firewall rule of a gateway instance
  with `Remove-NetFirewallRule -DisplayName "cuttle gateway listener"`,
  those of [forwards and the RD Gateway](#forwards-and-the-rd-gateway)
  with the display names `"cuttle forward listener"` and
  `"cuttle RD Gateway listener"`, and the WinHTTP proxy with
  `netsh winhttp reset proxy` if it was set.
- On a PC that used the RD Gateway, remove its certificate from your
  trusted roots in `certmgr.msc` and its line from the hosts file
  ([mstsc on this PC](#mstsc-on-this-pc)).

> **Unverified.** Part 2 of
> [A24](WINDOWS_CHECKLIST.md#a24--install-and-remove-with-the-guides-commands-required)
> runs the first block and checks that the folders, the task, and the
> `Path` entry are gone and that the `Path` keeps its type and other
> entries. No step runs the block for `XDG_*` variables.

## Gateway instance and the firewall

A gateway instance listens on a non-loopback address, such as its private
link's, for remote clients such as an edge instance
([0003 D9–D13](design/0003-upstream-chaining-and-exposure.md#d9-listeners)).
For example, with the gateway machine at `198.51.100.6` on the private
link and the edge machine at `198.51.100.2`:

```toml
[proxy]
listen = ["127.0.0.1:3128", "198.51.100.6:3128"]

[proxy.remote]
sources = ["198.51.100.2/32"]
```

Windows Defender Firewall blocks inbound connections that no rule allows.
When a program without a rule starts to listen, Windows shows a "Windows
Security Alert", and for a standard user it creates block rules whatever
is chosen; block rules win over allow rules. An **administrator**
therefore adds an allow rule for the program and removes any block rules
for it. In an administrator PowerShell, with your own folder typed for
`<you>` (`(Get-Command cuttle).Source` prints the path in your own
window):

```powershell
$exe = "C:\Users\<you>\AppData\Local\Programs\cuttle\cuttle.exe"
Get-NetFirewallApplicationFilter -Program $exe | Get-NetFirewallRule |
    Where-Object { $_.Action -eq "Block" } | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName "cuttle gateway listener" -Direction Inbound -Action Allow `
    -Program $exe -Protocol TCP -LocalAddress 198.51.100.6 -LocalPort 3128 `
    -RemoteAddress 198.51.100.2 -Profile Any
```

- `-LocalAddress` and `-RemoteAddress` confine the rule to the private
  link, whatever network profile Windows gives its adapter; a VPN or
  overlay adapter is often an unidentified network with the Public
  profile. `-RemoteAddress` takes the same sources as
  `proxy.remote.sources`, comma-separated.
- The rule names the program's path, which upgrades keep.
- When the private link is down at start, cuttle retries the listener
  every 30 s and `cuttle status` shows it as `retrying`, as on macOS.
- A gateway started by the logon task runs only while you are signed in
  on the gateway machine. After a restart of the machine, it starts at
  your next sign-in.

> **Unverified.** What the alert offers, the rules it creates, and
> whether `Get-NetFirewallApplicationFilter -Program` finds them are
> [A21](WINDOWS_CHECKLIST.md#a21--gateway-listener-and-the-firewall-optional-admin).
> If it finds none, list every rule for a program named `cuttle.exe`:
> `Get-NetFirewallApplicationFilter | Where-Object { $_.Program -like "*\cuttle.exe" } | Get-NetFirewallRule | Format-Table DisplayName, Direction, Action, Profile`.

## Forwards and the RD Gateway

Forwards (`[[forward]]`) and the RD Gateway (`[rd_gateway]`) work on
Windows as on macOS, so that `mstsc` and Windows App reach Windows PCs
through cuttle. The [RD Gateway guide](RD_GATEWAY.md) gives the
configurations, the certificate, the client steps, and troubleshooting;
this section adds what Windows needs.

### Listeners and the firewall

A forward or an RD Gateway listener (`rd_gateway.listen`) on a
non-loopback address needs an inbound allow rule for its own `listen`
address and port, as the proxy port of a gateway instance does
([above](#gateway-instance-and-the-firewall)). A loopback listener
needs none, and a handoff to the RD Gateway needs no new port: it
arrives on the proxy port. For example, with an edge instance on its
LAN at `192.168.1.20`, the forward `rdg-lan` on `192.168.1.20:8443` as
in the [RD Gateway guide](RD_GATEWAY.md#edge-instance), and `mstsc` on
the PC at `192.168.1.30`, in an administrator PowerShell:

```powershell
$exe = "C:\Users\<you>\AppData\Local\Programs\cuttle\cuttle.exe"
Get-NetFirewallApplicationFilter -Program $exe | Get-NetFirewallRule |
    Where-Object { $_.Action -eq "Block" } | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName "cuttle forward listener" -Direction Inbound -Action Allow `
    -Program $exe -Protocol TCP -LocalAddress 192.168.1.20 -LocalPort 8443 `
    -RemoteAddress 192.168.1.30 -Profile Any
```

- `-LocalAddress` and `-LocalPort` are the forward's `listen` address
  and port. A forward on port 443 needs `-LocalPort 443` instead, and
  its clients then type the gateway name without a port; whether a
  Windows edge can bind 443 is still to be checked
  ([RD Gateway guide](RD_GATEWAY.md#what-is-still-to-be-checked)).
- For an RD Gateway listener, use its address and port, and the display
  name `"cuttle RD Gateway listener"`.
- `-RemoteAddress` takes the same sources as `proxy.remote.sources`,
  comma-separated, which admits the clients of both kinds of listener.
- The second line removes the block rules that Windows may create when
  the new listener starts, as for the proxy port.
- A forward's `listen` and `rd_gateway.listen` apply at the next start:
  run `cuttle stop`, then `Start-ScheduledTask -TaskName cuttle` or
  `cuttle serve`.

### mstsc on this PC

Once per PC, before `mstsc` connects through the RD Gateway:

1. **Hosts entry (administrator).** Open Notepad with "Run as
   administrator", open `C:\Windows\System32\drivers\etc\hosts` (choose
   "All files"), and add the gateway name with the address of the
   forward that this PC uses: the edge's LAN address, or `127.0.0.1`
   when that forward runs on this PC.

   ```text
   192.168.1.20 rdg.internal.example
   ```

   `ping -n 1 rdg.internal.example` then shows the address in brackets.
2. **Trust.** Copy the certificate file that
   `cuttle rd-gateway export --out cuttle-rd-gateway.crt` writes on the
   gateway machine, and in a window of the account that runs `mstsc`,
   without "Run as administrator":

   ```powershell
   certutil -user -addstore Root cuttle-rd-gateway.crt
   ```

   Windows shows a security warning that names the certificate and asks
   whether to install it; answer Yes. The certificate then sits in your
   account's Trusted Root Certification Authorities, which `certmgr.msc`
   shows, and vouches only for the gateway names. Delete it there when
   you no longer need it.
3. **Gateway settings.** Set `mstsc` as the
   [RD Gateway guide](RD_GATEWAY.md#mstsc-on-windows) says.

On a gateway instance, the RD Gateway's certificate and key live in
`%LOCALAPPDATA%\cuttle\rd-gateway\`, with the private access list of
the admin password ([Files and privacy](#files-and-privacy)).

> **Unverified.** No checklist step runs a forward or the RD Gateway on
> Windows; the firewall rule follows the one that
> [A21](WINDOWS_CHECKLIST.md#a21--gateway-listener-and-the-firewall-optional-admin)
> checks for the proxy port. Whether `mstsc` accepts the certificate
> after this trust step, without a revocation or name warning, is the
> user's check RD2 of
> [design 0013](design/0013-rd-gateway-relay.md#device-checks).

## Files and privacy

By default every file lives in `%LOCALAPPDATA%\cuttle`, which does not
roam with the profile:

| File | Holds | Written by |
| --- | --- | --- |
| `config.toml`, and `config.toml.bak` | The configuration, and its version before the last admin UI save | `cuttle init`, the first `cuttle serve`, the admin UI |
| `admin-password` | The Argon2id hash of the admin password | `cuttle admin passwd`, the admin UI's Account page |
| `rd-gateway\cert.pem` and `rd-gateway\key.pem` | The RD Gateway's certificate and its private key, only with `[rd_gateway]` | `cuttle serve`, `cuttle rd-gateway renew`, the admin UI's RD Gateway page |
| `stats.db`, with `stats.db-wal` and `stats.db-shm` | Hourly statistics per host | `cuttle serve` |
| `cuttle.log`, rotated at 10 MiB to `cuttle.log.1`–`.5` | The log, with one decision line per request | `cuttle serve` |
| `crash.log` | A panic's trace; empty unless cuttle crashed | `cuttle serve` |
| `control.sock` | The control socket of `cuttle status`, `reload`, and `stop` | `cuttle serve`, which removes it at exit |

The log and the statistics name every destination your clients reached,
and the configuration describes your networks; share them only after
removing what you would not publish.

`cuttle paths` prints each path with its source:

```text
config      C:\Users\<you>\AppData\Local\cuttle\config.toml      LOCALAPPDATA; XDG_CONFIG_HOME unset
password    C:\Users\<you>\AppData\Local\cuttle\admin-password   LOCALAPPDATA; XDG_DATA_HOME unset; missing
stats       C:\Users\<you>\AppData\Local\cuttle\stats.db         LOCALAPPDATA; XDG_STATE_HOME unset
log         C:\Users\<you>\AppData\Local\cuttle\cuttle.log       LOCALAPPDATA; XDG_STATE_HOME unset
control     C:\Users\<you>\AppData\Local\cuttle\control.sock     LOCALAPPDATA; XDG_RUNTIME_DIR unset
rd-gateway  C:\Users\<you>\AppData\Local\cuttle\rd-gateway       LOCALAPPDATA; XDG_DATA_HOME unset
```

**Owner-only access.** Windows has no file modes. In their place, every
folder and file that cuttle creates gets a protected access list with
full control for you, SYSTEM, and Administrators and nothing inherited
from the parent folder; new files in its folders inherit those three
entries. `icacls "$env:LOCALAPPDATA\cuttle"` lists the three with
`(OI)(CI)(F)`, and `icacls` on a file lists them with `(F)`. SYSTEM and
Administrators can take any file anyway. Folders that existed before keep
their own lists.

cuttle checks these lists and refuses, as it refuses loose modes on
macOS:

| File | Refused when | Effect |
| --- | --- | --- |
| Configuration | Another account can change it, its owner is another account, or it has no access list | `cuttle check` reports an error, `cuttle serve` does not start, and a reload keeps the running configuration |
| `config.toml.bak` | As the configuration | The Advanced page does not offer it for restore, and says why |
| Admin password | As the configuration, or another account can read it | Sign-in stays disabled, with the reason in the log |
| RD Gateway key, `rd-gateway\key.pem` | As the admin password | The RD Gateway is unavailable, with the reason in `cuttle status` and the log; the proxy and forwards serve on |
| Control socket folder | As the password, counting entries that new files inherit, or it is a link or junction | `cuttle serve` runs without the control socket, and `cuttle status`, `reload`, and `stop` refuse it |
| Existing statistics, log, and crash files | Their owner is another account | Statistics become unavailable; a refused log stops `cuttle serve` at start; a refused crash file leaves cuttle without crash output |

"Another account" is any account other than you, SYSTEM,
Administrators, CREATOR OWNER, and OWNER RIGHTS. The messages name the
account, its SID, and the `icacls` command that fixes the entry. For an
entry added to the file itself:

```text
error: C:\Users\<you>\AppData\Local\cuttle\config.toml: NT AUTHORITY\Authenticated Users (S-1-5-11) can change it; run icacls "C:\Users\<you>\AppData\Local\cuttle\config.toml" /remove:g "NT AUTHORITY\Authenticated Users"
```

For an entry inherited from a folder, the fix removes inheritance and
leaves only you: `/inheritance:r /grant:r "<PC>\<you>:F"`, or
`"<PC>\<you>:(OI)(CI)F"` for a folder. Run the printed command, then
`cuttle check` again. A file copied into `%LOCALAPPDATA%\cuttle`, such as
a restored backup, takes the folder's entries. `cuttle admin passwd`
writes a new private password file, which also replaces one with a loose
list.

**Other locations.** The four XDG variables of macOS override the folders
on Windows too: `XDG_CONFIG_HOME` for the configuration, `XDG_DATA_HOME`
for the password and the RD Gateway's certificate and key,
`XDG_STATE_HOME` for statistics, the log, and `crash.log`, and
`XDG_RUNTIME_DIR` for the control socket, each followed by `\cuttle`.
A value must be an absolute path; `cuttle paths` shows why an empty or
relative one is ignored. A variable set in a PowerShell
window applies only to that window. For the logon task, set it as a user
variable and sign out and in again:

```powershell
[Environment]::SetEnvironmentVariable("XDG_STATE_HOME", "D:\cuttle-state", "User")
```

`cuttle status` warns when the running cuttle resolved a path
differently from the command, for example when one of them saw a variable
that the other did not.

`XDG_RUNTIME_DIR` is used only when it names a private folder, and the
control socket path must fit in 107 bytes. When it is set but its folder
is missing or not private, or the path is longer, there is no control
socket: `cuttle paths` shows the path under `XDG_RUNTIME_DIR` with the
reason, such as `XDG_RUNTIME_DIR missing; no control socket`, cuttle runs
without the socket, and `cuttle status`, `reload`, and `stop` fail with
that reason. They never use the default socket in
`%LOCALAPPDATA%\cuttle` instead, because that one belongs to the cuttle
of the logon task. When `XDG_RUNTIME_DIR` is not set and the default
path is longer than 107 bytes, `cuttle paths` ends the control line with
`too long (N bytes, limit 107): no control socket`, and cuttle runs
without the socket. The fix is a short private folder:

```powershell
$me = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
New-Item -ItemType Directory -Force C:\cuttle-run | Out-Null
icacls C:\cuttle-run /inheritance:r /grant:r "${me}:(OI)(CI)F"
[Environment]::SetEnvironmentVariable("XDG_RUNTIME_DIR", "C:\cuttle-run", "User")
```

Then sign out and in again, so that every window and the logon task see
it, and check that the control line of `cuttle paths` shows
`C:\cuttle-run\cuttle\control.sock` with the source `XDG_RUNTIME_DIR`;
otherwise it names what to fix. The same fix applies if the socket does
not work under a user folder whose name has characters outside A–Z,
a–z, and 0–9. To use the default socket again, remove the variable with
`[Environment]::SetEnvironmentVariable("XDG_RUNTIME_DIR", $null, "User")`
and sign out and in again.

> **Unverified.** The access lists that new files get, the owner of
> files from an elevated window, a socket under a non-ASCII user folder,
> and whether another account can reach the socket are
> [A5](WINDOWS_CHECKLIST.md#a5--the-configuration-file-and-its-permissions-required)
> to
> [A9](WINDOWS_CHECKLIST.md#a9--serve-and-status-required) and
> [A23](WINDOWS_CHECKLIST.md#a23--a-second-account-cannot-read-or-connect-optional-second-account-powershell-7),
> which also tries a private `XDG_RUNTIME_DIR` made with `icacls` as
> above.

## Names and DNS

cuttle resolves names through Windows' own resolver, the DNS Client
service, which honors the Name Resolution Policy Table (NRPT) and the
servers of every network adapter. Windows differs from macOS here:

- **Which servers see a name.** On macOS every lookup goes to the
  primary network's resolver. On Windows, a name goes first to the first
  server of the adapter with the lowest metric; when it has no answer
  within a second, it goes to the first server of every adapter, a VPN's
  or a tethered phone's included. Smart multi-homed name resolution may
  also query every network at once. The Group Policy setting
  `DisableSmartNameResolution`, set by an administrator, turns off the
  parallel queries; the one-second fallback stays.
- **Per-domain servers.** To send the names of one domain to its own
  servers, an **administrator** adds an NRPT rule, which cuttle follows
  like every other program:

  ```powershell
  Add-DnsClientNrptRule -Namespace ".internal.example" -NameServers "192.0.2.53"
  ```

- **Rules on looked-up addresses.** A decision lookup for a rule's
  `resolved_cidrs` may be answered by any adapter's server, or through
  the NRPT by a restricted network's own servers. Rules on names that come
  before address rules still keep the names they list from being looked
  up ([design 0010](design/0010-resolved-address-rules-and-remote-private-reach.md)).
- **Address order** follows Windows' prefix policy table
  (`netsh interface ipv6 show prefixpolicies`), which changes only the
  order cuttle dials and logs, not which rule matches.
- **This PC's own addresses** are those of every adapter, disconnected
  and virtual ones (Hyper-V, WSL, VPN) included. As on macOS, a local
  client reaches a name that resolves to one of them only through a rule
  with `allow_loopback`, and a remote client never reaches them
  ([0003 D11](design/0003-upstream-chaining-and-exposure.md#d11-destination-address-policy-for-direct-routes)).

> **Unverified.** Which servers receive a lookup with two networks up is
> the optional step
> [B2](WINDOWS_CHECKLIST.md#b2--dns-lookups-with-two-networks-w15-optional-admin).

## Not available on Windows

- **Interface selection.** Every key that selects interfaces is a
  configuration error, with the message
  `is not available on Windows: interface selection works only on macOS`
  at its key and line: each `[[interface]]` table, `proxy.interfaces`,
  a rule's or an upstream's `interfaces`, and `bind_private` and
  `failover_private` with any value. `cuttle check`, `cuttle serve`,
  reload, and the admin UI all refuse such a file, so remove these keys
  from a configuration copied from a Mac.
  `proxy.interface_attempt_timeout`, `proxy.interface_demotion`, and
  `proxy.interface_recheck_max` are accepted and have no effect. Direct
  routes and upstreams follow Windows routing, and `cuttle explain`
  prints `interfaces  system routing`. `cuttle interfaces` prints
  `cuttle: interface selection is not available on Windows; cuttle
  interfaces works only on macOS` and exits 1, and the admin UI's
  navigation has no Interfaces entry.
- **Reload on `SIGHUP`.** Use `cuttle reload` or the admin UI.
- **A Windows service, an installer, and the Event Log.** cuttle runs in
  a console or as the logon task, and logs to `cuttle.log`. Homebrew and
  `brew services` are macOS only, and there is no Scoop, WinGet, or MSI
  package.
- **An open-file limit.** Windows has none; `cuttle status` prints
  `open files  n/a`.

## Limits

- A refused connection to a remote host answers after about 1–2 s,
  because Windows repeats the connection attempt before it reports the
  refusal; the client still gets `502`. Refusals from loopback addresses
  answer at once.
- Signing out, shutting down, and Task Scheduler's End stop cuttle
  without a drain ([Stop and restart](#stop-and-restart)).
- The logon task runs cuttle only while you are signed in.
- Names may reach every connected network's resolver
  ([Names and DNS](#names-and-dns)).
- Where Smart App Control is On, cuttle does not run
  ([Unsigned binaries](#unsigned-binaries)).
- The control socket path must fit in 107 bytes
  ([Files and privacy](#files-and-privacy)).

> **Unverified.** The refusal time is
> [A19](WINDOWS_CHECKLIST.md#a19--refused-connections-required).

## Troubleshooting

When cuttle does not run, its reason is at the end of `cuttle.log`:

```powershell
Get-Content "$env:LOCALAPPDATA\cuttle\cuttle.log" -Tail 20
Get-ScheduledTaskInfo -TaskName cuttle   # when the logon task last ran, and its result
```

- **`cuttle` is not recognized.** PowerShell windows other than the one
  you installed from find `cuttle` only after your next sign-in; until then,
  use the full path `& "$env:LOCALAPPDATA\Programs\cuttle\cuttle.exe"`.
- **Windows blocks `cuttle.exe` and offers no "Run anyway".** Smart App
  Control is On ([Unsigned binaries](#unsigned-binaries)). An antivirus
  quarantine looks similar; check its history.
- **`cuttle check` reports `… can change it; run icacls …`.** Run the
  printed command ([Files and privacy](#files-and-privacy)). The same
  text in the log stops `cuttle serve` and refuses a reload.
- **Sign-in is disabled.** The log has
  `admin login disabled until cuttle admin passwd runs` with the reason:
  no password yet, or a password file that is not private. Run
  `cuttle admin passwd`.
- **`cuttle status` shows `rd-gateway  unavailable: the key file … is
  not private: …`.** Run the `icacls` command that the message gives,
  then `cuttle reload`. Other RD Gateway and forward problems are in the
  [RD Gateway guide](RD_GATEWAY.md#troubleshooting).
- **`cuttle status` says `cannot reach the running service at <path>`.**
  cuttle is not running, or it runs with other paths: compare
  `cuttle paths` in this window with the `control` path in the log's
  `msg=started` line. A window whose `XDG_RUNTIME_DIR` differs from the
  logon task's does not reach the task's cuttle.
- **The log says `control socket unavailable; running without it`.** The
  error names the cause: a path over 107 bytes, a socket folder that is
  not private, or a socket that Windows refuses. The fixes are in
  [Files and privacy](#files-and-privacy). The log line
  `removed stale control socket` after a hard stop is normal.
- **`cuttle serve` says `control socket: another cuttle instance is
  running`.** One already runs, perhaps the logon task. Use
  `cuttle status`, or `cuttle stop` it first.
- **`cuttle serve` stops with `bind 127.0.0.1:3128`.** Another program
  uses the port, or Windows reserves it, which
  `netsh interface ipv4 show excludedportrange protocol=tcp` lists.
  Choose another port in `proxy.listen`.
- **Requests through cuttle hang while its console window shows a
  highlighted selection.** In the classic console window, a selection,
  made by a click when QuickEdit is on, pauses every program that writes
  to the window until Esc or Enter ends it. cuttle writes its log there,
  so a request waits for its decision line; a short answer that cuttle
  makes itself, such as its `502` for `http://127.0.0.1:9/`, shows it
  first. Press Esc, and avoid clicking in the window.
- **An admin UI save fails after about 2 s with a sharing violation.**
  Another program holds `config.toml` open without letting it be
  replaced. Close that program and save again; Notepad does not hold the
  file.
- **`cuttle status` shows rotation failures.** A program, such as a log
  viewer, holds a log file open without letting it be renamed, so
  rotation waits for the next 10 MiB. cuttle keeps logging.
- **`cuttle status` shows `stats  unavailable`.** The reason follows;
  cuttle serves without statistics until the next start fixes it. The
  log line `statistics directory is not private` means new statistics
  files there are readable by other accounts.
- **`Expand-Archive` fails because the file is in use.** cuttle still
  runs: run `cuttle stop`, then the unpack block again.
- **Microsoft Store apps lose the network.** The system proxy points at
  `127.0.0.1` ([Clients](#clients)).
- **`curl.exe` fails with a revocation error.** See certificate
  revocation in [Clients](#clients).
- **The logon task did not start cuttle.**
  `Get-ScheduledTask -TaskName cuttle` should show the task as `Ready` or
  `Running`; the end of `cuttle.log` gives cuttle's own reason, such as a
  configuration error.
- **A crash.** `crash.log` holds the trace. Report it with the version
  from `cuttle version`, after removing names you would not publish.

> **Unverified.** The sharing violation and Notepad are
> [A12](WINDOWS_CHECKLIST.md#a12--reload-and-saving-from-the-admin-ui-required),
> rotation with a held log is
> [A18](WINDOWS_CHECKLIST.md#a18--log-rotation-required-held-file-optional),
> and the second instance is
> [A13](WINDOWS_CHECKLIST.md#a13--a-second-instance-is-refused-required).
> The console selection is the optional part of
> [A9](WINDOWS_CHECKLIST.md#a9--serve-and-status-required).
