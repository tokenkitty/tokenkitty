# Installs the Tokenkitty collector on Windows.
#
#   irm https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.ps1 | iex
#
# Then connect the machine (this also starts the background task):
#
#   tokenkitty enroll --server https://tokenkitty.example.com --code <CODE> --email you@example.com
#
# Settings, all optional, as environment variables:
#   TOKENKITTY_VERSION       a release tag such as v0.1.0 (default: the latest release)
#   TOKENKITTY_INSTALL_DIR   where to put tokenkitty.exe (default: %LOCALAPPDATA%\Programs\tokenkitty)
#   TOKENKITTY_SERVER, TOKENKITTY_CODE, TOKENKITTY_EMAIL
#                            enroll right away, for device management (MDM) scripts
#   TOKENKITTY_DOWNLOAD_URL  where the release files are (default: GitHub releases)
#   TOKENKITTY_NO_MODIFY_PATH=1  leave the user's PATH alone
#
# The download is checked against the release's SHA-256 checksums before
# anything is installed. Nothing here needs administrator rights.

& {
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'
  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

  $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
  switch ($arch) {
    'AMD64' { $arch = 'amd64' }
    'ARM64' { $arch = 'arm64' }
    default { throw "tokenkitty install: unsupported processor $arch" }
  }

  if ($env:TOKENKITTY_DOWNLOAD_URL) {
    $base = $env:TOKENKITTY_DOWNLOAD_URL.TrimEnd('/')
  } elseif ($env:TOKENKITTY_VERSION) {
    $base = "https://github.com/tokenkitty/tokenkitty/releases/download/$($env:TOKENKITTY_VERSION)"
  } else {
    $base = 'https://github.com/tokenkitty/tokenkitty/releases/latest/download'
  }
  $dir = if ($env:TOKENKITTY_INSTALL_DIR) { $env:TOKENKITTY_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\tokenkitty' }
  $archive = "tokenkitty_windows_$arch.zip"

  $tmp = Join-Path ([IO.Path]::GetTempPath()) ("tokenkitty-" + [Guid]::NewGuid())
  New-Item -ItemType Directory -Path $tmp | Out-Null
  try {
    Write-Host "Downloading $archive"
    Invoke-WebRequest -UseBasicParsing -Uri "$base/$archive" -OutFile (Join-Path $tmp $archive)
    Invoke-WebRequest -UseBasicParsing -Uri "$base/checksums.txt" -OutFile (Join-Path $tmp 'checksums.txt')

    $want = $null
    foreach ($line in Get-Content (Join-Path $tmp 'checksums.txt')) {
      $parts = $line -split '\s+', 2
      if ($parts.Count -eq 2 -and $parts[1].TrimStart('*') -eq $archive) { $want = $parts[0].ToLower() }
    }
    if (-not $want) { throw "tokenkitty install: $archive is not in checksums.txt" }
    $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp $archive)).Hash.ToLower()
    if ($got -ne $want) { throw "tokenkitty install: checksum mismatch for $archive; the download is damaged or was tampered with" }

    Expand-Archive -Path (Join-Path $tmp $archive) -DestinationPath (Join-Path $tmp 'x') -Force
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    $exe = Join-Path $dir 'tokenkitty.exe'
    # a running background task locks tokenkitty.exe, but Windows lets it be renamed
    if (Test-Path $exe) {
      Remove-Item -Force -ErrorAction SilentlyContinue "$exe.old"
      Move-Item -Force $exe "$exe.old"
    }
    Copy-Item (Join-Path $tmp 'x\tokenkitty.exe') $exe
    Remove-Item -Force -ErrorAction SilentlyContinue "$exe.old"
    Write-Host "Installed $(& $exe version) to $exe"
  } finally {
    Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $tmp
  }

  # on the user's PATH, for new terminals and this one
  $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  if ($env:TOKENKITTY_NO_MODIFY_PATH -ne '1' -and -not (($userPath -split ';') -contains $dir)) {
    [Environment]::SetEnvironmentVariable('Path', ((@($userPath, $dir) | Where-Object { $_ }) -join ';'), 'User')
    Write-Host "Added $dir to your PATH."
  }
  if (-not (($env:Path -split ';') -contains $dir)) { $env:Path = "$env:Path;$dir" }

  Write-Host ''
  $config = Join-Path $env:APPDATA 'tokenkitty\config.json'
  if ($env:TOKENKITTY_SERVER -and $env:TOKENKITTY_CODE -and $env:TOKENKITTY_EMAIL) {
    if (Test-Path $config) {
      # running again from a management script: keep the existing enrollment
      Write-Host 'This machine is already enrolled; keeping it. To enroll again: tokenkitty enroll --force ...'
    } else {
      & $exe enroll --server $env:TOKENKITTY_SERVER --code $env:TOKENKITTY_CODE --email $env:TOKENKITTY_EMAIL
      if ($LASTEXITCODE -ne 0) { throw "tokenkitty install: enrolling failed (exit $LASTEXITCODE)" }
    }
  } elseif (Test-Path $config) {
    Write-Host 'Updated. The background task picks up the new version at your next sign-in.'
  } else {
    Write-Host 'Next, connect this machine to your Tokenkitty server:'
    Write-Host '  tokenkitty enroll --server <URL> --code <CODE> --email <your email>'
  }
}
