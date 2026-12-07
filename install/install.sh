#!/bin/sh
# Installs the Tokenkitty collector on macOS or Linux.
#
#   curl -fsSL https://raw.githubusercontent.com/tokenkitty/tokenkitty/main/install/install.sh | sh
#
# Then connect the machine (this also starts the background service):
#
#   tokenkitty enroll --server https://tokenkitty.example.com --code <CODE> --email you@example.com
#
# Settings, all optional, as environment variables:
#   TOKENKITTY_VERSION       a release tag such as v0.1.0 (default: the latest release)
#   TOKENKITTY_INSTALL_DIR   where to put the binary (default: ~/.local/bin)
#   TOKENKITTY_SERVER, TOKENKITTY_CODE, TOKENKITTY_EMAIL
#                            enroll right away, for device management (MDM) scripts
#   TOKENKITTY_DOWNLOAD_URL  where the release files are (default: GitHub releases)
#
# The download is checked against the release's SHA-256 checksums before
# anything is installed. Nothing here needs root.
set -eu

say() { printf '%s\n' "$*"; }
fail() { printf 'tokenkitty install: %s\n' "$*" >&2; exit 1; }

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "unsupported system $(uname -s); on Windows use install.ps1" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "unsupported processor $(uname -m)" ;;
esac

if [ -n "${TOKENKITTY_DOWNLOAD_URL:-}" ]; then
  base="${TOKENKITTY_DOWNLOAD_URL%/}"
elif [ -n "${TOKENKITTY_VERSION:-}" ]; then
  base="https://github.com/tokenkitty/tokenkitty/releases/download/${TOKENKITTY_VERSION}"
else
  base="https://github.com/tokenkitty/tokenkitty/releases/latest/download"
fi
dir="${TOKENKITTY_INSTALL_DIR:-$HOME/.local/bin}"
archive="tokenkitty_${os}_${arch}.tar.gz"

fetch() {
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 -o "$2" "$1"
  elif command -v wget >/dev/null 2>&1; then
    wget -q -O "$2" "$1"
  else
    fail "curl or wget is needed"
  fi
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | cut -d' ' -f1
  else
    fail "sha256sum or shasum is needed to check the download"
  fi
}

tmp="$(mktemp -d)"
# keep the exit status: some shells (dash) would report the cleanup's instead
trap 'status=$?; rm -rf "$tmp"; exit $status' EXIT
trap 'exit 130' INT TERM

say "Downloading $archive"
fetch "$base/$archive" "$tmp/$archive" || fail "could not download $base/$archive"
fetch "$base/checksums.txt" "$tmp/checksums.txt" || fail "could not download $base/checksums.txt"

want="$(awk -v f="$archive" '$2 == f || $2 == "*" f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || fail "$archive is not in checksums.txt"
got="$(sha256 "$tmp/$archive")"
[ "$got" = "$want" ] || fail "checksum mismatch for $archive: the download is damaged or was tampered with"

tar -xzf "$tmp/$archive" -C "$tmp" tokenkitty
mkdir -p "$dir"
# replace atomically, so a running background service keeps its old file
cp "$tmp/tokenkitty" "$dir/.tokenkitty.new"
chmod 0755 "$dir/.tokenkitty.new"
mv -f "$dir/.tokenkitty.new" "$dir/tokenkitty"
say "Installed $("$dir/tokenkitty" version) to $dir/tokenkitty"

case ":$PATH:" in
  *":$dir:"*) ;;
  *)
    say ""
    say "$dir is not on your PATH. Add it, for example:"
    say "  echo 'export PATH=\"$dir:\$PATH\"' >> ~/.profile && . ~/.profile"
    ;;
esac

if [ "$os" = darwin ]; then
  config="$HOME/Library/Application Support/tokenkitty/config.json"
else
  config="${XDG_CONFIG_HOME:-$HOME/.config}/tokenkitty/config.json"
fi

if [ -n "${TOKENKITTY_SERVER:-}" ] && [ -n "${TOKENKITTY_CODE:-}" ] && [ -n "${TOKENKITTY_EMAIL:-}" ]; then
  say ""
  if [ -f "$config" ]; then
    # running again from a management script: keep the existing enrollment
    say "This machine is already enrolled; keeping it. To enroll again: tokenkitty enroll --force ..."
  else
    "$dir/tokenkitty" enroll --server "$TOKENKITTY_SERVER" --code "$TOKENKITTY_CODE" --email "$TOKENKITTY_EMAIL"
  fi
elif [ -f "$config" ]; then
  say ""
  say "Updated. The background service picks up the new version at your next sign-in."
else
  say ""
  say "Next, connect this machine to your Tokenkitty server:"
  say "  tokenkitty enroll --server <URL> --code <CODE> --email <your email>"
fi
