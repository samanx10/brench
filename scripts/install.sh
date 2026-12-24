#!/bin/sh
# Install brench from its GitHub release on Linux or macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh
#   curl -fsSL .../install.sh | sh -s -- --version v0.2.0 --dir "$HOME/bin"
#
# What it does: picks the archive for your OS and CPU, downloads it and
# checksums.txt from the release, checks the SHA-256, and copies the brench
# binary into the install directory. Nothing else is sent anywhere: no
# telemetry, no analytics, no install pings.
#
# Options (or environment variables):
#   --version TAG   BRENCH_VERSION      release tag, default: the latest release
#   --dir DIR       BRENCH_INSTALL_DIR  default: /usr/local/bin as root, else ~/.local/bin
#   BRENCH_DOWNLOAD_URL  base URL holding the release assets (mirrors, testing);
#                        default https://github.com/samanx10/brench/releases/download/TAG
#
# Windows: use scripts/install.ps1 instead.
set -eu

REPO="samanx10/brench"
VERSION="${BRENCH_VERSION:-}"
INSTALL_DIR="${BRENCH_INSTALL_DIR:-}"

say() { printf 'brench-install: %s\n' "$*" >&2; }
die() { say "error: $*"; exit 1; }

while [ $# -gt 0 ]; do
	case "$1" in
		--version) [ $# -ge 2 ] || die "--version needs a tag"; VERSION="$2"; shift 2 ;;
		--version=*) VERSION="${1#*=}"; shift ;;
		--dir) [ $# -ge 2 ] || die "--dir needs a directory"; INSTALL_DIR="$2"; shift 2 ;;
		--dir=*) INSTALL_DIR="${1#*=}"; shift ;;
		-h|--help) sed -n '2,20p' "$0" 2>/dev/null || true; exit 0 ;;
		*) die "unknown option: $1" ;;
	esac
done

# fetch URL OUT downloads URL to the file OUT ("-" for stdout).
if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL --proto '=https,http' --retry 3 -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -O "$2" "$1"; }
else
	die "need curl or wget"
fi

if command -v sha256sum >/dev/null 2>&1; then
	sha256() { sha256sum "$1" | awk '{print $1}'; }
elif command -v shasum >/dev/null 2>&1; then
	sha256() { shasum -a 256 "$1" | awk '{print $1}'; }
elif command -v openssl >/dev/null 2>&1; then
	sha256() { openssl dgst -sha256 -r "$1" | awk '{print $1}'; }
else
	die "need sha256sum, shasum or openssl to verify the download"
fi

case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	MINGW*|MSYS*|CYGWIN*) die "on Windows run scripts/install.ps1 in PowerShell" ;;
	*) die "unsupported OS $(uname -s); build from source: go install github.com/$REPO@latest" ;;
esac
case "$(uname -m)" in
	x86_64|amd64) arch=amd64 ;;
	aarch64|arm64) arch=arm64 ;;
	*) die "unsupported CPU $(uname -m); build from source: go install github.com/$REPO@latest" ;;
esac

if [ -z "$VERSION" ]; then
	VERSION=$(fetch "https://api.github.com/repos/$REPO/releases/latest" - |
		sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
	[ -n "$VERSION" ] || die "could not find the latest release; pass --version vX.Y.Z"
fi
case "$VERSION" in v*) ;; *) VERSION="v$VERSION" ;; esac

base="${BRENCH_DOWNLOAD_URL:-https://github.com/$REPO/releases/download/$VERSION}"
archive="brench_${VERSION#v}_${os}_${arch}.tar.gz"

tmp=$(mktemp -d 2>/dev/null || mktemp -d -t brench)
trap 'rm -rf "$tmp"' EXIT INT TERM

say "downloading $archive ($VERSION)"
fetch "$base/$archive" "$tmp/$archive" || die "download failed: $base/$archive"
fetch "$base/checksums.txt" "$tmp/checksums.txt" || die "download failed: $base/checksums.txt"

want=$(awk -v f="$archive" '$2 == f || $2 == "*" f {print $1}' "$tmp/checksums.txt")
[ -n "$want" ] || die "$archive is not listed in checksums.txt"
got=$(sha256 "$tmp/$archive")
[ "$want" = "$got" ] || die "checksum mismatch for $archive: want $want, got $got"
say "checksum ok ($got)"

tar -xzf "$tmp/$archive" -C "$tmp" brench || die "could not extract brench from $archive"

if [ -z "$INSTALL_DIR" ]; then
	if [ "$(id -u)" = 0 ]; then
		INSTALL_DIR=/usr/local/bin
	else
		INSTALL_DIR="$HOME/.local/bin"
	fi
fi
mkdir -p "$INSTALL_DIR" || die "cannot create $INSTALL_DIR"
[ -w "$INSTALL_DIR" ] || die "$INSTALL_DIR is not writable; rerun with --dir DIR or as root"

# Copy then rename so a running brench is never left half-written.
cp "$tmp/brench" "$INSTALL_DIR/.brench.new"
chmod 0755 "$INSTALL_DIR/.brench.new"
mv -f "$INSTALL_DIR/.brench.new" "$INSTALL_DIR/brench"

say "installed $("$INSTALL_DIR/brench" version 2>/dev/null || echo brench) to $INSTALL_DIR/brench"
case ":$PATH:" in
	*":$INSTALL_DIR:"*) ;;
	*) say "note: $INSTALL_DIR is not on your PATH; add: export PATH=\"$INSTALL_DIR:\$PATH\"" ;;
esac
