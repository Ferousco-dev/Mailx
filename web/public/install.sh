#!/bin/sh
# Install the MailX CLI on macOS or Linux.
#
#   curl -fsSL https://<your MailX site>/install.sh | sh
#
# Downloads the right `mailx` file for this computer from the latest GitHub
# release, checks it against the release's checksums, and puts it in
# ~/.local/bin (or $MAILX_INSTALL_DIR). Nothing else is needed to run it.
# Pin a version with MAILX_VERSION=v0.50.0. Run it again any time to update.
set -eu

REPO="Ferousco-dev/Mailx"
VERSION="${MAILX_VERSION:-latest}"
DIR="${MAILX_INSTALL_DIR:-$HOME/.local/bin}"

say() { printf '%s\n' "$*"; }
fail() { printf 'mailx install: %s\n' "$*" >&2; exit 1; }

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "this script is for macOS and Linux. On Windows, use install.ps1." ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "no build for $(uname -m) yet." ;;
esac

if [ "$VERSION" = latest ]; then
  base="https://github.com/$REPO/releases/latest/download"
else
  base="https://github.com/$REPO/releases/download/$VERSION"
fi
file="mailx_${os}_${arch}"

if command -v curl >/dev/null 2>&1; then
  fetch() { curl -fsSL --proto '=https' --tlsv1.2 -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
  fetch() { wget -q --https-only -O "$2" "$1"; }
else
  fail "needs curl or wget."
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Downloading mailx for $os/$arch..."
fetch "$base/$file" "$tmp/$file" || fail "download failed. Check your connection, or the version name."
fetch "$base/checksums.txt" "$tmp/checksums.txt" || fail "could not download the checksums."

want="$(awk -v f="$file" '$2 == f || $2 == "*"f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || fail "no checksum listed for $file."
if command -v sha256sum >/dev/null 2>&1; then
  got="$(sha256sum "$tmp/$file" | awk '{ print $1 }')"
else
  got="$(shasum -a 256 "$tmp/$file" | awk '{ print $1 }')"
fi
[ "$got" = "$want" ] || fail "the download doesn't match its checksum, so it was not installed."

mkdir -p "$DIR"
chmod 755 "$tmp/$file"
mv "$tmp/$file" "$DIR/mailx"

say "Installed $("$DIR/mailx" version) to $DIR/mailx"
case ":$PATH:" in
  *":$DIR:"*) say "Next: run  mailx login" ;;
  *)
    say ""
    say "$DIR is not on your PATH yet. Add this line to your shell profile (~/.zshrc or ~/.bashrc):"
    say "  export PATH=\"$DIR:\$PATH\""
    say "Then open a new terminal and run  mailx login"
    ;;
esac
