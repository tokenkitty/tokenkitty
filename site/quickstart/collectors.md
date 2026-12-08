# Connect machines

The collector runs on each developer machine as that developer. It reads the usage their agents already record in local files, and sends token counts, models and timestamps to your server. [What we collect](../what-we-collect) lists every field.

## Enrollment codes

A code only lets a machine join. Each machine then gets its own device token, which an admin can revoke.

```sh
tokenkitty-server admin create-enroll-code --uses 1 --expires 7d --label "Ana's laptop"
```

`--uses 0` means unlimited until the code expires, which suits a rollout to many machines. Codes are random, 100 bits long, and stored hashed.

When someone enrolls, the person is found by the email they give (ignoring case) or created, and the machine's usage is attributed to them. An admin can map a machine to a different person later in **Manage**, and past usage follows, because attribution is worked out when you ask for a report, not when the event arrives.

## Check a machine

```sh
tokenkitty status
```

It shows the server, the connection, the last time it sent, the number of events waiting, any error, and a line for each source it has scanned, with the files and events read and the time of the last scan. Events wait in a local buffer (capped at 50 MB, oldest dropped first) when the server is unreachable, and are sent when it is back. `tokenkitty status --offline` skips the connection check.

To see exactly what would be sent, without sending or changing anything:

```sh
tokenkitty scan --dry-run
```

It prints one JSON event per line. `tokenkitty scan --rescan` reads every log from the start and sends it again, for example after a billing plan is detected. The server ignores events it already has.

## Roll it out with device management

Install and enroll **as the signed-in user**, not as SYSTEM or root, because the collector reads that user's own agent logs. Create a multi-use code that expires, and replace it before it does:

```sh
tokenkitty-server admin create-enroll-code --uses 0 --expires 30d --label mdm
```

The installers can run again safely. On an enrolled machine they update the program and keep the enrollment.

### Microsoft Intune (Windows)

Add a PowerShell script (Devices, Scripts and remediations, Platform scripts) with **Run this script using the logged on credentials** set to **Yes**:

```powershell
$env:TOKENKITTY_SERVER = 'https://tokenkitty.example.com'
$env:TOKENKITTY_CODE = 'ENR-…'
$env:TOKENKITTY_EMAIL = (whoami /upn)
irm https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.ps1 | iex
```

`whoami /upn` gives the Entra ID sign-in name. Use it only if it matches the email you want usage attributed to.

### Jamf Pro and Kandji (macOS)

Policy scripts (Jamf) and Custom Scripts (Kandji) run as root, so run the installer as the console user:

```sh
#!/bin/sh
server="https://tokenkitty.example.com"
code="ENR-…"
user=$(stat -f%Su /dev/console)
[ "$user" = "root" ] || [ -z "$user" ] && exit 0   # nobody signed in: try again later
email="$user@example.com"                          # or your directory's email for $user
sudo -u "$user" -H sh -c "curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh \
  | TOKENKITTY_SERVER='$server' TOKENKITTY_CODE='$code' TOKENKITTY_EMAIL='$email' sh"
```

In Jamf, the server, code and email can come from script parameters (`$4`, `$5`, …) instead of being written in the script.

### Installer options

Set these as environment variables before running an installer:

| Variable | Meaning |
| --- | --- |
| `TOKENKITTY_VERSION` | A release tag such as `v0.1.0` instead of the latest release. |
| `TOKENKITTY_INSTALL_DIR` | Where to put the program. |
| `TOKENKITTY_SERVER`, `TOKENKITTY_CODE`, `TOKENKITTY_EMAIL` | Enroll right after installing. All three are needed. |
| `TOKENKITTY_NO_MODIFY_PATH=1` | Windows: leave the PATH alone. |
| `TOKENKITTY_DOWNLOAD_URL` | Download from a mirror instead of GitHub. |

## Homebrew

On macOS:

```sh
brew install --cask tokenkitty/tap/tokenkitty
```

The macOS build is not notarized yet. If macOS refuses to open a Homebrew install, allow it once with `xattr -dr com.apple.quarantine "$(which tokenkitty)"`. The `curl` installer is not affected. A Scoop bucket for Windows is planned; until then use `install.ps1`.

## Updating

Run the installer again. It replaces the program in place, even while the service runs, and the service uses the new version from the next sign-in.

## Uninstalling

Stop and remove the service, then delete the program, its settings folder and its log folder:

```sh
tokenkitty uninstall-service
```

| | Program | Settings | Log |
| --- | --- | --- | --- |
| Linux | `~/.local/bin/tokenkitty` | `~/.config/tokenkitty` | `~/.cache/tokenkitty` |
| macOS | `~/.local/bin/tokenkitty` | `~/Library/Application Support/tokenkitty` | `~/Library/Caches/tokenkitty` |
| Windows | `%LOCALAPPDATA%\Programs\tokenkitty` | `%APPDATA%\tokenkitty` | `%LOCALAPPDATA%\tokenkitty` |

An admin can also revoke the machine on the server, which makes its token stop working at once:

```sh
tokenkitty-server admin list-devices
tokenkitty-server admin revoke-device <device-id>
```
