# Windows checklist

This checklist is for the **outside tester**, the person who runs cuttle
on Windows for the project. It turns the Windows checks W1–W16 of
[research 0004](research/0004-windows-platform.md#verification-on-windows)
into steps with expected results, for the first Windows milestone (M5,
[design 0011 D15](design/0011-windows-platform.md#d15-outside-tester-and-milestone-close)).

- **Part A** checks what M5 delivers. Its required steps decide whether
  M5 closes.
- **Part B** prepares interface selection on Windows, which comes later.
  It is not part of M5.

Each step names what it checks: a W number from research 0004, and the
criterion (H) or assumption (V) of design 0011.

## Before you start

**You need:**

- A PC with Windows 11, or Windows 10 22H2, on x64 or Arm64, where you sign
  in with a **standard** (non-administrator) account. If your account is an
  administrator, the steps still work; say so in the report.
- The zip for your architecture, `cuttle-X.Y.Z-windows-amd64.zip` or
  `cuttle-X.Y.Z-windows-arm64.zip`, and the file `SHA256SUMS`, both in
  your Downloads folder, and the version number `X.Y.Z`. The project
  sends them to you from the unpublished draft release of that version;
  they are exactly the files that the release will publish once your
  Part A passes.
- PowerShell. Windows PowerShell 5.1, which every Windows has, is enough;
  steps marked **PowerShell 7** need PowerShell 7.
- Optional: the password of an administrator account, for steps marked
  **admin**, and a second standard account on the same PC, for steps
  marked **second account**.
- The [Windows guide](WINDOWS.md) of the same version, which A24
  follows; the project sends its link.
- About two and a half hours for Part A.

**What the steps change.** Everything runs in its own folder,
`%USERPROFILE%\cuttle-check`, on ports 18128 and 18129, so nothing
touches another cuttle installation. Exceptions, each undone before you
finish: A24 installs cuttle into `%LOCALAPPDATA%\Programs\cuttle` and adds
that folder to your user `Path`, and A22 uses cuttle's default folder
`%LOCALAPPDATA%\cuttle` and a scheduled task; both are skipped when cuttle
is already installed for your account or an `XDG_*` variable is set for
it, and A24 part 2 removes all of it with the guide's commands. A20 changes the system proxy setting, A21
adds a firewall rule, and A23 creates `C:\cuttle-x`, which
[Cleanup](#cleanup) undoes.

**Privacy.** Report pass, fail, or skip for each step, with short notes.
Never include MAC addresses, IP addresses, user or computer names, network
names, or screenshots that show them. When a step asks for output, copy
only the lines it names and replace names with `<user>` or `<pc>`.

**Conventions.**

- Type each command in PowerShell as your standard account, without "Run
  as administrator", unless the step says **admin**.
- `$LASTEXITCODE` prints the exit status of the last `cuttle` or `curl.exe`
  command: `0` is success.
- Windows are numbered: "Window 1" is the first PowerShell window, and so
  on. **Every new window** for Part A first runs this block, which points
  cuttle at the check folder:

  ```powershell
  $t = "$env:USERPROFILE\cuttle-check"
  $env:XDG_CONFIG_HOME = "$t\config"
  $env:XDG_DATA_HOME   = "$t\data"
  $env:XDG_STATE_HOME  = "$t\state"
  $env:XDG_RUNTIME_DIR = "$t\run"
  $env:Path = "$t\bin;$env:Path"
  Set-Location $t
  ```

  The block lasts only for that window. Steps A22 and A24 use windows
  without it.

## Part A — the Windows proxy core

### A1 — The machine (required)

```powershell
Get-CimInstance Win32_OperatingSystem | Select-Object Caption, Version, BuildNumber
(Get-CimInstance Win32_Processor).Architecture
whoami /groups | Select-String "S-1-5-32-544"
```

Record the edition, version, and build; the architecture (`9` is x64,
`12` is Arm64); and the account type: no line from the last command means
a standard account, a line with "Group used for deny only" an
administrator account that is not elevated. Also say whether your user
folder's name has characters outside A–Z, a–z, and 0–9; if it does, A4
and A9 also check V4.

### A2 — Smart App Control (required)

Open Windows Security, then App & browser control, then Smart App Control
settings, and record **On**, **Evaluation**, or **Off** (Windows 10 has no
such setting). Checks: D12.

Where it is **On**, Windows is expected to block `cuttle.exe` in A4.
Record the message you see and continue on a machine where it is not On;
the project does not ask you to change the setting.

### A3 — Download, check, and unblock (required)

```powershell
$t = "$env:USERPROFILE\cuttle-check"
New-Item -ItemType Directory -Force "$t\bin", "$t\run" | Out-Null
Set-Location "$env:USERPROFILE\Downloads"
$v    = "X.Y.Z"   # the version you were sent
$arch = if ((Get-CimInstance Win32_Processor).Architecture -eq 12) { "arm64" } else { "amd64" }
$zip  = Get-Item "cuttle-$v-windows-$arch.zip"
(Get-FileHash -Algorithm SHA256 $zip).Hash.ToLower()
Select-String -Path SHA256SUMS -SimpleMatch $zip.Name
Get-Item $zip -Stream Zone.Identifier -ErrorAction SilentlyContinue | Select-Object Stream
Unblock-File $zip
Expand-Archive -Path $zip -DestinationPath "$t\bin" -Force
Get-ChildItem "$t\bin" | Unblock-File
Get-ChildItem "$t\bin" | Select-Object Name
```

Expected: the printed hash equals the 64 hex digits of the matching
`SHA256SUMS` line; the folder holds `cuttle.exe`, `LICENSE`, and
`README.txt`. Copy the printed hash into the report: hashes reveal
nothing private, and the project compares yours with the draft's
before it publishes. Record whether the `Zone.Identifier` line appeared (a file
downloaded with a browser has one).

Optional, before `Unblock-File`: open the zip in Explorer and double-click
`cuttle.exe` inside it. Record whether "Windows protected your PC"
appears. A console then flashes the command list and closes; that is
normal.

### A4 — Version and paths (required)

Open Window 1 and run the block from [Conventions](#before-you-start).

```powershell
cuttle version
cuttle paths
```

Expected: `cuttle X.Y.Z (goA.B.C)`, with the version you were sent and
the Go version that built it, such as `go1.27.5`. Five paths under
`...\cuttle-check\`: `config\cuttle\config.toml`,
`data\cuttle\admin-password`, `state\cuttle\stats.db`,
`state\cuttle\cuttle.log`, and `run\cuttle\control.sock`, with the
sources `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`, and
`XDG_RUNTIME_DIR`. The control line's source must be exactly
`XDG_RUNTIME_DIR`. If it ends in `; no control socket`, record the
source text, which says why, and fix the folder as the guide's
[Files](WINDOWS.md#files-and-privacy) section describes before A9, which
needs the socket. Checks: H3, V1.

### A5 — The configuration file and its permissions (required)

```powershell
cuttle init
cuttle check; $LASTEXITCODE
icacls "$t\config\cuttle"
icacls "$t\config\cuttle\config.toml"
```

Expected: `cuttle check` reports no error and prints `0`. The folder lists
exactly three entries, for you, `NT AUTHORITY\SYSTEM`, and
`BUILTIN\Administrators`, each `(OI)(CI)(F)`; the file lists the same
three, each `(F)`; no entry is marked `(I)`. Record any other entry by its
group name. Checks: W7, H4, D5.

### A6 — Another account's write access is refused (required)

```powershell
icacls "$t\config\cuttle\config.toml" /grant '*S-1-5-11:(M)'
cuttle check; $LASTEXITCODE
icacls "$t\config\cuttle\config.toml" /remove:g '*S-1-5-11'
cuttle check; $LASTEXITCODE
```

Expected: the first `cuttle check` prints an error that names
`Authenticated Users` (`S-1-5-11`) and suggests an `icacls` command, and
exits `1`; the second prints `0`. Checks: H4.

### A7 — Default permissions of new files (required; admin part optional)

```powershell
foreach ($base in $env:LOCALAPPDATA, $env:USERPROFILE) {
    $p = "$base\cuttle-acl-probe"
    New-Item -ItemType Directory $p | Out-Null
    New-Item -ItemType File "$p\f.txt" | Out-Null
    icacls $p
    icacls "$p\f.txt"
    (Get-Acl "$p\f.txt").Owner
    Remove-Item -Recurse $p
}
```

Expected, for both places: entries only for you, SYSTEM, and
Administrators, all marked `(I)`, and you as the owner. Record any other
entry by its group name, and the owner as "me" or "Administrators".

**Admin**, optional: in a PowerShell started with "Run as administrator",
run the same block and record the owner of the file. Checks: W7, V1, V2.

### A8 — The admin password prompt (required; other terminals optional)

In Windows Terminal or a PowerShell window with the block:

```powershell
cuttle admin passwd
icacls "$t\data\cuttle\admin-password"
```

Expected: you type a test password twice and nothing appears on screen;
exit status `0`; the file lists only you, SYSTEM, and Administrators.

Optional, in `cmd.exe`:

```bat
set t=%USERPROFILE%\cuttle-check
set XDG_CONFIG_HOME=%t%\config
set XDG_DATA_HOME=%t%\data
set XDG_STATE_HOME=%t%\state
set XDG_RUNTIME_DIR=%t%\run
"%t%\bin\cuttle.exe" admin passwd
```

Optional, in Git Bash, if installed:

```sh
export XDG_DATA_HOME="$(cygpath -w "$USERPROFILE/cuttle-check/data")"
"$USERPROFILE/cuttle-check/bin/cuttle.exe" admin passwd
echo test-password-2 | "$USERPROFILE/cuttle-check/bin/cuttle.exe" admin passwd --stdin
```

Record for each terminal whether the prompt hides the input, or which
message appears. With `--stdin`, the password is set without a prompt.
Remember the last password you set for A11. Checks: W14, V12.

### A9 — Serve and status (required)

Open the configuration in Notepad:

```powershell
notepad "$t\config\cuttle\config.toml"
```

Change `listen = ["127.0.0.1:3128"]` to `listen = ["127.0.0.1:18128"]` and
`listen = "127.0.0.1:3129"` to `listen = "127.0.0.1:18129"`, save, and
close Notepad. Then:

```powershell
cuttle check; $LASTEXITCODE
icacls "$t\config\cuttle\config.toml"
cuttle serve
```

Expected: `0`; the file still lists only the three entries; `cuttle serve`
prints a line with `msg=started` and keeps running. No "Windows Security
Alert" dialog appears; if one does, record its text and choose Cancel.

Open Window 2 with the block:

```powershell
cuttle status
icacls "$t\run\cuttle\control.sock"
```

Expected: the status lists the listener `127.0.0.1:18128` as `bound`, the
admin listener `127.0.0.1:18129` as `listening`, and `open files  n/a`.
The socket file lists you, SYSTEM, and Administrators, marked `(I)`.
Record any other entry. Checks: W12, D7, V3, H13.

Optional, a selection in the classic console window (QuickEdit). This
part needs cuttle's log in a classic console window, one with its own
title bar and no tabs: Windows 10 opens PowerShell that way, and
Windows 11 does when its default terminal app is Windows Console Host.
If Window 1 is a Windows Terminal tab, press Ctrl+C in it, press
Windows+R, run `conhost.exe powershell.exe`, and in the window that
opens run the block from [Conventions](#before-you-start) and
`cuttle serve`; that window is Window 1 from now on. If no window opens,
skip this part.

1. In Window 1, drag the mouse over a few characters of cuttle's log so
   that they stay highlighted, and press no key there. If nothing
   highlights, QuickEdit is off; record that and skip to the end.
2. In Window 2:

   ```powershell
   Measure-Command { curl.exe -s -o NUL -m 60 -w "%{http_code}`n" -x http://127.0.0.1:18128 http://127.0.0.1:9/ | Out-Host } | Select-Object TotalMilliseconds
   ```

3. If no status code has appeared after 10 seconds, click the title bar
   of Window 1 and press Esc.

cuttle refuses this loopback target itself with `502` and writes the
request's decision line before the answer leaves, so the guide expects
the request to wait until Esc. Record whether `502` appeared before Esc,
whether it appeared after Esc, and the printed time. Press Esc in Window 1 if text is still highlighted.
Checks: the guide's troubleshooting note on the console selection.

### A10 — Traffic through cuttle (required)

In Window 2:

```powershell
curl.exe -sS -o NUL -w "%{http_code}`n" -x http://127.0.0.1:18128 https://example.com/
curl.exe -sS -o NUL -w "%{http_code}`n" -x http://127.0.0.1:18128 http://example.com/
Select-String -Path "$t\state\cuttle\cuttle.log" -Pattern "msg=decision" | Select-Object -Last 2
```

Expected: `200` twice, and two decision lines with `action=direct` and
`example.com`. If the HTTPS request fails with a revocation message,
record it, and repeat that line with `--ssl-revoke-best-effort` after
`curl.exe`. Checks: W13, D3.

### A11 — Admin UI and statistics (required)

Open Edge at `http://127.0.0.1:18129/` and sign in with the password from
A8. Wait 15 seconds, then open the domains page.

Expected: sign-in works, and `example.com` appears with direct traffic.
On Arm64 this also checks the statistics database (V11). Record what you
see, without screenshots.

### A12 — Reload, and saving from the admin UI (required)

1. In the admin UI, add a rule named `check-block` for the domain
   `example.org` with the action Block, review it, and apply it.
   Expected: the change is applied.
2. In Window 2:

   ```powershell
   curl.exe -s -o NUL -w "%{http_connect}`n" -x http://127.0.0.1:18128 https://example.org/
   cuttle reload; $LASTEXITCODE
   ```

   Expected: `403`, then `0`.
3. Open the configuration in Notepad and leave Notepad open. In the admin
   UI, add the note `check` to the rule `check-block` and apply. Expected:
   the change is applied while Notepad shows the file (V5). Close Notepad
   without saving.
4. Open Window 3 with the block and hold the file open without delete
   sharing:

   ```powershell
   $h = [System.IO.File]::Open("$t\config\cuttle\config.toml", "Open", "Read", "Read")
   ```

   In the admin UI, change the note to `check 2` and apply. Expected: after
   about 2 seconds the UI reports that the file is in use (a sharing
   violation), and the note stays `check`. Then in Window 3:

   ```powershell
   $h.Close()
   ```

   Apply again. Expected: the change is applied.

Checks: W9, W10, H6, V5, V6.

### A13 — A second instance is refused (required)

In Window 3:

```powershell
cuttle serve; $LASTEXITCODE
```

Expected: it exits at once with a message that another instance answers
at the control socket, and prints `1`.

### A14 — Stop request (required)

In Window 2:

```powershell
cuttle stop; $LASTEXITCODE
cuttle status; $LASTEXITCODE
```

Expected: `stopped (pid N)` and `0`. Window 1 shows
`msg=stopping cause=stop_request`, then `msg=stopped`, and returns to the
prompt. `cuttle status` then names the control socket path and prints
`1`. Checks: H8.

### A15 — Ctrl+C (required)

In Window 1, run `cuttle serve`, wait for `msg=started`, and press Ctrl+C.
Then run `$LASTEXITCODE`.

Expected: `msg=stopping signal=interrupt`, `msg=stopped`, and `0`.

### A16 — Closing the console window (required)

Open Window 4 with the block, run `cuttle serve`, wait for `msg=started`,
and close Window 4 with its close button (in Windows Terminal, close the
tab and confirm). Then in Window 2:

```powershell
Select-String -Path "$t\state\cuttle\cuttle.log" -Pattern "msg=stopp" | Select-Object -Last 2
```

Expected: the two newest lines are `msg=stopping signal=terminated` and
`msg=stopped`. Record whether `msg=stopped` is there. Checks: V14, D8.

### A17 — Hard termination and the stale socket (required)

In Window 1, run `cuttle serve`. In Window 2:

```powershell
Stop-Process -Name cuttle -Force
Test-Path "$t\run\cuttle\control.sock"
```

Record `True` or `False`. In Window 1, run `cuttle serve` again. In
Window 2, run `cuttle status; $LASTEXITCODE`.

Expected: cuttle starts; when the socket file was left behind, its log
shows that the stale control socket was removed; the status prints `0`.
Then run `cuttle stop`. Checks: H11, D7.

### A18 — Log rotation (required; held file optional)

Open the configuration in Notepad and add at the end:

```toml
[[rule]]
name = "check-flood"
domains = ["blocked.example"]
action = "block"
```

Save and close Notepad. In Window 2, run `cuttle check; $LASTEXITCODE`
(expect `0`), start `cuttle serve` in Window 1, and in Window 2:

```powershell
cmd /c "curl.exe -s -x http://127.0.0.1:18128 http://blocked.example/[1-60000] > NUL"
Get-ChildItem "$t\state\cuttle\cuttle.log*" | Select-Object Name, Length
(cuttle status --json | ConvertFrom-Json).log.rotation_failures
```

The `curl.exe` line sends 60,000 blocked requests that never leave the PC;
it takes a few minutes. Expected: `cuttle.log.1` of about 10 MB and a
smaller `cuttle.log`; rotation failures `0`.

Optional, with the log held open by a viewer. In Window 3:

```powershell
$h = [System.IO.File]::Open("$t\state\cuttle\cuttle.log", "Open", "Read", "ReadWrite")
```

Run the `cmd /c` line and the last two lines in Window 2 again. Expected:
the rotation failures count is at least `1`, and cuttle keeps running and
logging. Then `$h.Close()` in Window 3, run the same lines once more, and
record whether a new rotation happened. Checks: W9, H7.

### A19 — Refused connections (required)

In Window 2, with cuttle serving:

```powershell
$ip = (Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.InterfaceAlias -notlike "*Loopback*" -and $_.PrefixOrigin -in "Dhcp", "Manual" } | Select-Object -First 1).IPAddress
Measure-Command { curl.exe -s -o NUL -w "%{http_code}`n" -x http://127.0.0.1:18128 "http://${ip}:9/" | Out-Host } | Select-Object TotalMilliseconds
Measure-Command { curl.exe -s -o NUL -w "%{http_code}`n" -x http://127.0.0.1:18128 "http://127.0.0.1:9/" | Out-Host } | Select-Object TotalMilliseconds
```

`$ip` is this PC's own network address; do not report it. Expected:
`502` for both. Record both times in milliseconds. The first is expected
to take about 500–2,500 ms and the second well under 100 ms. If the first
prints `504` after about 10 s instead, record that. Checks: W4, V10, D3.

### A20 — Browser and Store apps through the system proxy (optional)

With cuttle serving, open Settings, Network & internet, Proxy, Manual
proxy setup, and turn it on with address `127.0.0.1` and port `18128`.
Then:

1. In Edge, open `https://example.com/`. Expected: the page loads, and a
   new decision line for `example.com` appears in the log.
2. Open the Microsoft Store app. Record whether its home page loads.
   Expected: it does not, because Windows cuts packaged apps off from a
   proxy on `127.0.0.1`.
3. Turn the manual proxy setup off again.

Checks: W13, D11.

### A21 — Gateway listener and the firewall (optional; admin)

Stop cuttle. In Window 2, find this PC's address as in A19 (`$ip`) and
open the configuration in Notepad. Replace the `listen` line of the
`[proxy]` table, and set `sources` in the `[proxy.remote]` table, adding
that table at the end if the file has none; `<ip>` is the address:

```toml
[proxy]
listen = ["127.0.0.1:18128", "<ip>:18130"]

[proxy.remote]
sources = ["<ip>/32"]
```

Run `cuttle check` (expect `0`) and start `cuttle serve` in Window 1.
Record whether a "Windows Security Alert" appears, what it offers, and
what you choose.

In an **admin** PowerShell, list the rules Windows made for cuttle,
typing your own user folder for `<you>`:

```powershell
$exe = "C:\Users\<you>\cuttle-check\bin\cuttle.exe"
Get-NetFirewallApplicationFilter -Program $exe | Get-NetFirewallRule |
    Format-Table DisplayName, Direction, Action, Profile
```

Record the rules' Direction, Action, and Profile. Then, with `<ip>` again:

```powershell
Get-NetFirewallApplicationFilter -Program $exe | Get-NetFirewallRule |
    Where-Object { $_.Action -eq "Block" } | Remove-NetFirewallRule
New-NetFirewallRule -DisplayName "cuttle check listener" -Direction Inbound -Action Allow `
    -Program $exe -Protocol TCP -LocalAddress <ip> -LocalPort 18130 -RemoteAddress <ip> -Profile Any
```

Expected: both commands succeed. In Window 2:

```powershell
curl.exe -s -o NUL -w "%{http_connect}`n" -x "http://${ip}:18130" https://example.com/
```

Expected: `403`, the answer for a remote client under the default
`block`. A connection from this PC to its own address may not pass the
firewall at all; with a second device on the same network, add its
address to `sources` and to `-RemoteAddress`, run the same `curl` there,
and record the result. Restore the configuration's listeners afterwards.
Checks: W12, D11.

### A24 — Install and remove with the guide's commands (required)

This step follows the Install and Remove sections of the
[Windows guide](WINDOWS.md) as a user would. Part 1 comes before A22,
which uses what it installs, and part 2 after A22. Its number follows
A23 so that the earlier steps keep theirs.

Stop every cuttle from the earlier steps: run `cuttle stop` in a window
with the block. Then open Window 5 **without** the block and run:

```powershell
Test-Path "$env:LOCALAPPDATA\cuttle"; Test-Path "$env:LOCALAPPDATA\Programs\cuttle"
Get-ScheduledTask -TaskName cuttle -ErrorAction SilentlyContinue
Get-Command cuttle -ErrorAction SilentlyContinue
Get-ChildItem Env:XDG_* -ErrorAction SilentlyContinue | Select-Object Name
```

If a line says `True` or names a task or a command, cuttle is already
installed for your account: skip A24 and A22, and say so in the report.
If the last command lists an `XDG_*` variable, which Window 5 got from
your account's settings, A22 would edit a file that `cuttle serve` does
not read and A24 part 2 would leave A22's files: skip A24 and A22 as
well, and say which variable names it listed, never their values.

**Part 1 — install.** In Window 5, keep the user `Path` as it is now. It
stays on your screen and in the check folder, and is never reported:

```powershell
$key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment")
$before = [string]$key.GetValue("Path", "", "DoNotExpandEnvironmentNames")
$key.Close()
[System.IO.File]::WriteAllText("$env:USERPROFILE\cuttle-check\path-before.txt", $before)
```

Then, in Window 5:

1. Run the block of the guide's "Download and check" without its two
   `curl.exe` lines, with `$v` set to the version you were sent: the zip
   and `SHA256SUMS` are in Downloads already. Expected: `SHA-256 OK:`
   with the hash from A3.
2. Run the block of "Unpack and add to the PATH". Expected: no error,
   and `cuttle X.Y.Z (goA.B.C)` at the end, as in A4.
3. Check the user `Path`:

   ```powershell
   $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment")
   $after = [string]$key.GetValue("Path", "", "DoNotExpandEnvironmentNames")
   $kind = $key.GetValueKind("Path")
   $key.Close()
   $before; $after
   $old = @($before -split ";" | Where-Object { $_ })
   "type REG_EXPAND_SZ: " + $(if ($kind -eq "ExpandString") { "yes" } else { "no" })
   "entries kept: " + $(if ($after -eq ((@($old) + "$env:LOCALAPPDATA\Programs\cuttle") -join ";")) { "yes" } else { "no" })
   ```

   Expected: both `yes`. On screen, the second value is the first with
   the cuttle folder added at the end, and an entry written with `%`
   signs, such as `%USERPROFILE%\…`, still has them. Copy only the two
   `yes` or `no` lines into the report, never a `Path` value.
4. Open a new PowerShell window from the Start menu, without the block,
   run `Get-Command cuttle -ErrorAction SilentlyContinue`, and close the
   window. Record whether it found cuttle; the guide expects it only
   after the next sign-in.

Continue with A22.

**Part 2 — remove**, after A22, or right after part 1 when A22 cannot
run. Open a new window without the block, and run the first block of
the guide's [Remove](WINDOWS.md#remove) section. An error from
`cuttle stop` or `Unregister-ScheduledTask` is fine when there is
nothing to stop or remove. Then:

```powershell
Test-Path "$env:LOCALAPPDATA\Programs\cuttle"; Test-Path "$env:LOCALAPPDATA\cuttle"
Get-ScheduledTask -TaskName cuttle -ErrorAction SilentlyContinue
$before = [System.IO.File]::ReadAllText("$env:USERPROFILE\cuttle-check\path-before.txt")
$key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment")
$final = [string]$key.GetValue("Path", "", "DoNotExpandEnvironmentNames")
$kind = $key.GetValueKind("Path")
$key.Close()
$before; $final
"type REG_EXPAND_SZ: " + $(if ($kind -eq "ExpandString") { "yes" } else { "no" })
"entries kept: " + $(if ($final -eq ((@($before -split ";" | Where-Object { $_ })) -join ";")) { "yes" } else { "no" })
```

Expected: `False` twice, no task, and both `yes`: the `Path` has its
entries from before part 1 again, without the cuttle folder. Record the
two lines and whether the folders and the task are gone. Checks: the
guide's Install and Remove sections, design 0011 D11.

Continue with A23, or with [Cleanup](#cleanup) when you skip A23.

### A22 — Start at logon with a scheduled task (required if possible)

This step uses the `cuttle.exe` that A24 part 1 installed, as the
guide's logon task does; skip it when A24 was skipped. In Window 5,
after A24 part 1:

```powershell
$exe = "$env:LOCALAPPDATA\Programs\cuttle\cuttle.exe"
& $exe init
notepad "$env:LOCALAPPDATA\cuttle\config.toml"   # change the two ports as in A9
& $exe check; $LASTEXITCODE
$user = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
$action    = New-ScheduledTaskAction -Execute $exe -Argument "serve"
$trigger   = New-ScheduledTaskTrigger -AtLogOn -User $user
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
$settings  = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) `
    -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -Priority 4 `
    -MultipleInstances IgnoreNew -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
Register-ScheduledTask -TaskName "cuttle" -Description "cuttle proxy" `
    -Action $action -Trigger $trigger -Principal $principal -Settings $settings
$s = (Get-ScheduledTask -TaskName cuttle).Settings
$s.ExecutionTimeLimit; $s.DisallowStartIfOnBatteries; $s.StopIfGoingOnBatteries
$s.Priority; $s.MultipleInstances; $s.RestartCount; $s.RestartInterval
```

Expected: `0`; `Register-ScheduledTask` succeeds for a standard account
(record any error); the settings print `PT0S`, `False`, `False`, `4`,
`IgnoreNew`, `3`, `PT1M`.

Then, in every new window for this step, first run
`$exe = "$env:LOCALAPPDATA\Programs\cuttle\cuttle.exe"`, without the
block:

1. Sign out and sign in. Expected: a console window with cuttle's log
   lines opens. In a new window, `& $exe status; $LASTEXITCODE` shows
   paths under `AppData\Local\cuttle` and prints `0`. There, also run
   `Get-Command cuttle -ErrorAction SilentlyContinue` and record whether
   it found cuttle (expected: yes, after the sign-in), without copying
   its path.
2. On a laptop, unplug the power for two minutes, then run
   `& $exe status` again. Expected: `0`.
3. Run `Stop-Process -Name cuttle -Force`, wait two minutes, and run
   `& $exe status`. Record whether cuttle runs again (V7).
4. Restart after an invalid configuration (V7). Run `& $exe stop`; an
   error is fine if cuttle is not running. Then:

   ```powershell
   $cfg = "$env:LOCALAPPDATA\cuttle\config.toml"
   Add-Content $cfg "`ncheck_invalid = 1"
   & $exe check; $LASTEXITCODE
   Start-ScheduledTask -TaskName cuttle
   ```

   Expected: `cuttle check` prints a line ending with
   `rule[1].check_invalid: unknown key`, because the line lands in the
   starter file's one rule, and then `1`. Wait four minutes, then:

   ```powershell
   @(Select-String -Path "$env:LOCALAPPDATA\cuttle\cuttle.log" -Pattern "check_invalid").Count
   (Get-ScheduledTaskInfo -TaskName cuttle).LastTaskResult
   ```

   Record both numbers. Each start that fails on the configuration logs
   one line with `check_invalid`, so `1` means that Task Scheduler did
   not start cuttle again, and `4` that it restarted it three times.
   Then open the configuration in Notepad, delete the line
   `check_invalid = 1`, save, run `& $exe check; $LASTEXITCODE` (expect
   `0`), and run `Start-ScheduledTask -TaskName cuttle`.
5. Run `& $exe stop`, wait two minutes, and run `& $exe status`.
   Expected: `stopped (pid N)`, then a status error: cuttle stays
   stopped. Run `Start-ScheduledTask -TaskName cuttle`; it runs again.
6. Open Task Scheduler (`taskschd.msc`), select the task `cuttle`, and
   choose End. Then run
   `Get-Content "$env:LOCALAPPDATA\cuttle\cuttle.log" -Tail 3`. Expected:
   no `msg=stopped` line, because End terminates without a shutdown.
7. Optional, the window-less variant (V8): run
   `& $exe stop` and `Unregister-ScheduledTask -TaskName "cuttle" -Confirm:$false`,
   then the block at the start of this step again from `$user = …` to
   `Register-ScheduledTask`, with `-LogonType S4U` in place of
   `-LogonType Interactive`. Record any error. Sign out and sign in. Record whether a window opens
   (expected: none), whether `& $exe status` prints `0`, and whether it
   warns that the service's paths differ. Then run `& $exe stop`.
8. Continue with A24 part 2, which removes the task, the data, and the
   installed cuttle with the guide's commands.

Checks: W11, V7, V8, D8, D11.

### A23 — A second account cannot read or connect (optional; second account, PowerShell 7)

As your account, in a new window:

```powershell
$me = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
New-Item -ItemType Directory C:\cuttle-x\run | Out-Null
icacls C:\cuttle-x\run /inheritance:r /grant:r "${me}:(OI)(CI)F"
```

Then run the block, then `$env:XDG_RUNTIME_DIR = "C:\cuttle-x\run"`,
`cuttle paths` (the control line must show `C:\cuttle-x\run\cuttle\control.sock`),
`cuttle serve`, and in another window `icacls C:\cuttle-x\run\cuttle\control.sock`.

Sign in as the second account (or use `runas /user:<second account> pwsh`)
and run in PowerShell 7, typing your own user folder for `<you>`:

```powershell
Get-Content "C:\Users\<you>\cuttle-check\data\cuttle\admin-password"
Get-ChildItem C:\cuttle-x\run\cuttle
$s = [System.Net.Sockets.Socket]::new([System.Net.Sockets.AddressFamily]::Unix, [System.Net.Sockets.SocketType]::Stream, [System.Net.Sockets.ProtocolType]::Unspecified)
$s.Connect([System.Net.Sockets.UnixDomainSocketEndPoint]::new("C:\cuttle-x\run\cuttle\control.sock"))
```

Expected: the first two commands fail with access denied; `Connect`
fails, and you record its message. **If `Connect` succeeds, report it to the
project at once**: another account could control your cuttle. Back as
your account, stop cuttle and run `Remove-Item -Recurse -Force C:\cuttle-x`.
Checks: W7, W8, V3.

### Cleanup

If A24 part 1 ran but part 2 did not, run part 2 first: it reads
`path-before.txt` from the check folder, which the block below removes.

In a new window, run the block from [Conventions](#before-you-start)
first, so that `cuttle stop` reaches the check folder's instance:

```powershell
cuttle stop
Set-Location $env:USERPROFILE
Unregister-ScheduledTask -TaskName "cuttle" -Confirm:$false -ErrorAction SilentlyContinue
Remove-Item -Recurse -Force "$env:USERPROFILE\cuttle-check"
Remove-Item -Recurse -Force C:\cuttle-x -ErrorAction SilentlyContinue
```

Also: turn the manual proxy setup off if A20 turned it on; in an admin
PowerShell, run `Remove-NetFirewallRule -DisplayName "cuttle check listener"`
if A21 added it.

## Part B — before interface selection

Not part of M5. Interface selection on Windows comes later
([design 0011 D16](design/0011-windows-platform.md#d16-later-interface-selection-on-windows)).
W1, W2, W3, and W6 need a small probe program, `winprobe.exe`, that the
project sends with its own instructions when that work starts. W5 and W15
can run now.

| Check | Question | Needs |
| --- | --- | --- |
| W1 | Does a connection bound to one interface with `IP_UNICAST_IF` leave only through that interface, also when another is primary and with a VPN up? | The probe; two network connections |
| W2 | Which error does a bound connection get through an interface with no route, no address, or an index that no longer exists, and how fast? | The probe |
| W3 | Does `IP_UNICAST_IF` need the index in network byte order? | The probe |
| W5 | How does Windows describe each adapter, and do the identifiers survive replugging and a reboot? | PowerShell, below |
| W6 | Which change notices arrive for a cable pull, an adapter removal, Wi-Fi off, tethering off, and a VPN connecting? | The probe |
| W15 | When two networks are connected, which networks' DNS servers receive a name lookup? | **Admin**, PowerShell, below |

### B1 — Adapter descriptions (W5, optional)

With every network adapter and tethered phone you use attached:

```powershell
Get-NetAdapter -IncludeHidden | Format-List Name, InterfaceDescription, Status, MediaConnectionState, InterfaceType, NdisPhysicalMedium, PhysicalMediaType, HardwareInterface, ConnectorPresent, EndPointInterface, Virtual, MacAddress, InterfaceGuid
```

For each adapter, record its kind in your own words (for example "USB
Ethernet adapter" or "iPhone over USB") and the values of
`InterfaceType`, `NdisPhysicalMedium`, `PhysicalMediaType`,
`HardwareInterface`, `ConnectorPresent`, `EndPointInterface`, and
`Virtual`. Then plug USB adapters and phones into other ports, run the
command again, reboot, and run it once more. Compare `Name`,
`MacAddress`, and `InterfaceGuid` on screen and record only whether each
stayed the same. Never report the values of those three.

### B2 — DNS lookups with two networks (W15, optional, admin)

With two network connections up, such as Wi-Fi and a tethered phone, in
an admin PowerShell in an empty folder:

```powershell
pktmon filter add -p 53
pktmon start --capture
Resolve-DnsName check-$(Get-Random).example.com
pktmon stop
pktmon etl2txt PktMon.etl
pktmon filter remove
```

Open the text file that `etl2txt` wrote and count how many different DNS
server addresses received the query, and over how many seconds. Record
only the two numbers. Delete the folder afterwards.

## Report

Copy this table into your reply, one row per step:

```text
Machine: <edition> <version> build <build>, <x64|Arm64>, <standard|administrator> account
Smart App Control: <On|Evaluation|Off|not present>
Zip tested: <zip name> <SHA-256 printed in A3>

| Step | Result (pass, fail, skip) | Notes |
| ---- | ------------------------- | ----- |
| A1   |                           |       |
| A2   |                           |       |
| ...  |                           |       |
| A23  |                           |       |
| A24  |                           |       |
| B1   |                           |       |
| B2   |                           |       |
```

For a failure, give the command, the exit status, and the lines it
printed, with names replaced as [Privacy](#before-you-start) says. The
project records the results in its
[compatibility matrix](COMPATIBILITY.md).

## Steps and checks

| Research 0004 check | Steps |
| --- | --- |
| W1, W2, W3, W6 | Part B, with the probe |
| W4 | A19 |
| W5 | B1 |
| W7 | A5, A7, A23 |
| W8 | A9, A17, A23 |
| W9 | A12, A18 |
| W10 | A12 |
| W11 | A22 |
| W12 | A9, A21 |
| W13 | A10, A20 |
| W14 | A8 |
| W15 | B2 |
| W16 | Not a tester step: the Windows CI job of design 0011 D14 |
| None: the guide's install and removal (design 0011 D11) | A24 |
| None: the guide's note on a console selection | A9, optional part |
