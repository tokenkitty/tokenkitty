# Installing the Tokenkitty collector

The collector is one small program, `tokenkitty`, that runs on each developer
machine. It reads the usage your AI coding agents already record locally and
sends token counts, models and costs to your Tokenkitty server. It never reads
or sends prompts, responses, code, file paths or commands.

## Two commands

**macOS or Linux**

```sh
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh
tokenkitty enroll --server https://tokenkitty.example.com --code ENR-… --email you@example.com
```

**Windows (PowerShell)**

```powershell
irm https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.ps1 | iex
tokenkitty enroll --server https://tokenkitty.example.com --code ENR-… --email you@example.com
```

The enrollment code comes from your Tokenkitty admin
(`tokenkitty-server admin create-enroll-code`). Enrolling saves the server and a
device token, then starts a background service that sends new usage every few
minutes: a Task Scheduler task on Windows, a launchd agent on macOS, a systemd
user unit on Linux. None of them needs administrator rights. Add `--no-service`
to enroll without it.

Check it with `tokenkitty status`. Without a server, `tokenkitty local` prints a
report on the machine itself.

## What the installers do

1. Pick the build for your system and processor (amd64 or arm64).
2. Download it and `checksums.txt` from the latest
   [GitHub release](https://github.com/tokenkitty/tokenkitty/releases).
3. Check the download's SHA-256 against `checksums.txt`, and stop if it differs.
4. Put `tokenkitty` in `~/.local/bin` (macOS, Linux) or
   `%LOCALAPPDATA%\Programs\tokenkitty` (Windows), and add that folder to your
   PATH on Windows. On macOS and Linux they tell you if it is not on your PATH.

Read the scripts first if you like: [install.sh](install.sh), [install.ps1](install.ps1).

### Options

Set these as environment variables before running the installer.

| Variable | Meaning |
| --- | --- |
| `TOKENKITTY_VERSION` | A release tag such as `v0.1.0` instead of the latest release |
| `TOKENKITTY_INSTALL_DIR` | Where to put the program |
| `TOKENKITTY_SERVER`, `TOKENKITTY_CODE`, `TOKENKITTY_EMAIL` | Enroll right after installing (all three needed) |
| `TOKENKITTY_NO_MODIFY_PATH=1` | Windows: leave the PATH alone |
| `TOKENKITTY_DOWNLOAD_URL` | Download from a mirror instead of GitHub |

For example, on macOS or Linux:

```sh
curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh \
  | TOKENKITTY_SERVER=https://tokenkitty.example.com TOKENKITTY_CODE=ENR-… TOKENKITTY_EMAIL=you@example.com sh
```

### Homebrew and Scoop

Once the project's tap and bucket are published:

```sh
brew install --cask tokenkitty/tap/tokenkitty
```

```powershell
scoop bucket add tokenkitty https://github.com/tokenkitty/scoop-bucket
scoop install tokenkitty
```

The macOS build is not notarized yet. If macOS refuses to open a Homebrew
install, allow it once with `xattr -dr com.apple.quarantine "$(which tokenkitty)"`.
The `curl` installer is not affected.

### Updating and uninstalling

Run the installer again to update; it replaces the program in place, even while
the background service runs, and the service uses the new version from your next
sign-in. To remove it:

```sh
tokenkitty uninstall-service
```

then delete the program, its settings folder and its log folder:

| | Program | Settings | Log |
| --- | --- | --- | --- |
| Linux | `~/.local/bin/tokenkitty` | `~/.config/tokenkitty` | `~/.cache/tokenkitty` |
| macOS | `~/.local/bin/tokenkitty` | `~/Library/Application Support/tokenkitty` | `~/Library/Caches/tokenkitty` |
| Windows | `%LOCALAPPDATA%\Programs\tokenkitty` | `%APPDATA%\tokenkitty` | `%LOCALAPPDATA%\tokenkitty` |

## Device management (MDM)

The collector reads each developer's own agent logs and runs as that
developer, so install and enroll **as the signed-in user**, not as SYSTEM or
root. For the enrollment code, create one for many devices with an expiry, and
replace it when it expires:

```sh
tokenkitty-server admin create-enroll-code --uses 0 --expires 30d --label mdm
```

An enrollment code only lets a machine join; each machine then gets its own
device token, which an admin can revoke.

### Microsoft Intune (Windows)

Add a PowerShell script (Devices, Scripts and remediations, Platform scripts)
with **Run this script using the logged on credentials: Yes**:

```powershell
$env:TOKENKITTY_SERVER = 'https://tokenkitty.example.com'
$env:TOKENKITTY_CODE = 'ENR-…'
$env:TOKENKITTY_EMAIL = (whoami /upn)
irm https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.ps1 | iex
```

`whoami /upn` gives the Entra ID sign-in name; use it only if it matches the
email you want usage attributed to.

### Jamf Pro and Kandji (macOS)

Policy scripts (Jamf) and Custom Scripts (Kandji) run as root. Run the installer
as the console user instead:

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

In Jamf, the server, code and email can come from script parameters (`$4`,
`$5`, …) instead of being written in the script.

The installers can run again safely: on an enrolled machine they update the
program and keep the enrollment.
