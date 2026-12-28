#!/bin/sh
# Install brench from its GitHub release on Linux or macOS.
#
#   curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh
#   curl -fsSL .../install.sh | sh -s -- --version v0.2.0 --dir "$HOME/bin"
#   curl -fsSL .../install.sh | sh -s -- --dry-run
#
# What it does: picks the archive for your OS and CPU, downloads it and
# checksums.txt from the release, checks the SHA-256, and copies the brench
# binary into the install directory. Nothing else is sent anywhere: no
# telemetry, no analytics, no install pings. It never uses sudo unless you
# pass --sudo.
#
# Windows: use scripts/install.ps1 instead.
set -eu

REPO="samanx10/brench"
VERSION="${BRENCH_VERSION:-}"
INSTALL_DIR="${BRENCH_INSTALL_DIR:-}"
DRY_RUN=0
USE_SUDO=0

usage() {
	cat <<'EOF'
Install brench from its GitHub release (Linux, macOS).

Usage: install.sh [--version TAG] [--dir DIR] [--sudo] [--dry-run]
       curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh -s -- [options]

Options (or environment variables):
  --version TAG   BRENCH_VERSION      release to install, e.g. v0.2.0 (default, or
                                      "latest": the latest release)
  --dir DIR       BRENCH_INSTALL_DIR  where to put brench (default: /usr/local/bin as
                                      root, else ~/.local/bin)
  --sudo                              use sudo if DIR is not writable (e.g. --dir /usr/local/bin)
  --dry-run                           print what would be downloaded and where it would go;
                                      download and change nothing
  -h, --help                          show this help

  BRENCH_DOWNLOAD_URL  base URL holding the release assets (a mirror, or testing);
                       default https://github.com/samanx10/brench/releases/download/TAG
  BRENCH_API_URL       URL that answers with the latest release as JSON (tag_name);
                       default https://api.github.com/repos/samanx10/brench/releases/latest
  BRENCH_ALLOW_HTTP=1  testing only: accept plain http:// in the two URLs above
                       (a local fake release server); otherwise only https is used

The download is checked against the release's checksums.txt (SHA-256) and
refused on a mismatch. No telemetry.
EOF
}

say() { printf 'brench-install: %s\n' "$*" >&2; }
die() { say "error: $*"; exit 1; }

while [ $# -gt 0 ]; do
	case "$1" in
		--version) [ $# -ge 2 ] || die "--version needs a tag, e.g. --version v0.2.0"; VERSION="$2"; shift 2 ;;
		--version=*) VERSION="${1#*=}"; shift ;;
		--dir) [ $# -ge 2 ] || die "--dir needs a directory"; INSTALL_DIR="$2"; shift 2 ;;
		--dir=*) INSTALL_DIR="${1#*=}"; shift ;;
		--sudo) USE_SUDO=1; shift ;;
		--dry-run) DRY_RUN=1; shift ;;
		-h|--help) usage; exit 0 ;;
		*) say "error: unknown option: $1"; usage >&2; exit 2 ;;
	esac
done

# Downloads use https only (redirects included). BRENCH_ALLOW_HTTP=1 lets the
# tests point BRENCH_DOWNLOAD_URL / BRENCH_API_URL at a plain-http server on
# 127.0.0.1; never set it for a real install.
ALLOW_HTTP="${BRENCH_ALLOW_HTTP:-0}"
proto='=https'
[ "$ALLOW_HTTP" = 1 ] && proto='=https,http'
check_url() {
	case "$1" in
		https://*) ;;
		http://*) [ "$ALLOW_HTTP" = 1 ] || die "refusing plain-http URL $1 (https only; BRENCH_ALLOW_HTTP=1 is for local tests)" ;;
		*) die "not an https URL: $1" ;;
	esac
}

tmp=$(mktemp -d 2>/dev/null || mktemp -d -t brench)
trap 'rm -rf "$tmp"' EXIT INT TERM

# fetch URL OUT downloads URL to the file OUT ("-" for stdout).
if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL --proto "$proto" --proto-redir "$proto" --retry 3 -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
	# wget cannot refuse a redirect to plain http up front (GNU's
	# --https-only is for recursive downloads only; busybox has no such
	# option), so the server's answers are logged (-S) and a download whose
	# redirects went to an http:// Location is thrown away. The body always
	# goes to a file first, so a downgraded answer is never read, not even
	# the release API's.
	fetch() {
		out=$2
		[ "$out" = - ] && out="$tmp/stdout"
		rm -f "$out" "$tmp/wget.log"
		ok=0
		wget -S -O "$out" "$1" 2>"$tmp/wget.log" && ok=1
		if [ "$ALLOW_HTTP" != 1 ] && grep -iq '^[[:space:]]*location:[[:space:]]*http://' "$tmp/wget.log"; then
			rm -f "$out"
			say "error: $1 redirected to plain http: $(grep -i '^[[:space:]]*location:[[:space:]]*http://' "$tmp/wget.log" | head -n 1 | sed 's/^[[:space:]]*//') (https only; nothing used)"
			return 1
		fi
		[ "$ok" = 1 ] || return 1
		[ "$2" = - ] && cat "$out"
		return 0
	}
else
	die "need curl or wget to download the release"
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
	MINGW*|MSYS*|CYGWIN*) die "on Windows run scripts/install.ps1 in PowerShell (see docs/install.md)" ;;
	*) die "no release build for $(uname -s); build from source: go install github.com/$REPO@latest" ;;
esac
case "$(uname -m)" in
	x86_64|amd64) arch=amd64 ;;
	aarch64|arm64) arch=arm64 ;;
	*) die "no release build for CPU $(uname -m); build from source: go install github.com/$REPO@latest" ;;
esac

# "latest" is the same as no version (CI files keep BRENCH_VERSION=latest
# until you pin one).
[ "$VERSION" = latest ] && VERSION=""
if [ -z "$VERSION" ]; then
	api="${BRENCH_API_URL:-https://api.github.com/repos/$REPO/releases/latest}"
	check_url "$api"
	VERSION=$(fetch "$api" - |
		sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1) || true
	[ -n "$VERSION" ] || die "could not find the latest release at $api (none published yet, offline, or rate-limited); pass --version vX.Y.Z"
fi
case "$VERSION" in v*) ;; *) VERSION="v$VERSION" ;; esac
case "$VERSION" in
	v[0-9]*[!A-Za-z0-9.+-]* | v[!0-9]*) die "not a release tag: $VERSION (want vX.Y.Z)" ;;
	v[0-9]*) ;;
	*) die "not a release tag: $VERSION (want vX.Y.Z)" ;;
esac

base="${BRENCH_DOWNLOAD_URL:-https://github.com/$REPO/releases/download/$VERSION}"
base="${base%/}"
check_url "$base"
archive="brench_${VERSION#v}_${os}_${arch}.tar.gz"

if [ -z "$INSTALL_DIR" ]; then
	if [ "$(id -u)" = 0 ]; then
		INSTALL_DIR=/usr/local/bin
	else
		INSTALL_DIR="$HOME/.local/bin"
	fi
fi

# A directory we can write, or create, without sudo?
writable() {
	d=$1
	while [ ! -e "$d" ]; do d=$(dirname "$d"); done
	[ -w "$d" ]
}
SUDO=""
if ! writable "$INSTALL_DIR"; then
	if [ "$USE_SUDO" = 1 ]; then
		command -v sudo >/dev/null 2>&1 || die "--sudo given but sudo is not installed"
		SUDO=sudo
	else
		die "$INSTALL_DIR is not writable by $(id -un 2>/dev/null || echo you); rerun with --dir DIR (e.g. --dir \"\$HOME/.local/bin\") or add --sudo"
	fi
fi

if [ "$DRY_RUN" = 1 ]; then
	say "dry run: nothing is downloaded or changed"
	say "release:   $VERSION ($os/$arch)"
	say "download:  $base/$archive"
	say "checksums: $base/checksums.txt (SHA-256 must match)"
	say "install:   $INSTALL_DIR/brench${SUDO:+ (with sudo)}"
	exit 0
fi

say "downloading $archive ($VERSION)"
fetch "$base/$archive" "$tmp/$archive" || die "download failed: $base/$archive (does release $VERSION exist?)"
fetch "$base/checksums.txt" "$tmp/checksums.txt" || die "download failed: $base/checksums.txt"

want=$(awk -v f="$archive" '$2 == f || $2 == "*" f {print $1}' "$tmp/checksums.txt")
[ -n "$want" ] || die "$archive is not listed in checksums.txt"
got=$(sha256 "$tmp/$archive")
[ "$want" = "$got" ] || die "checksum mismatch for $archive: want $want, got $got (nothing installed)"
say "checksum ok ($got)"

tar -xzf "$tmp/$archive" -C "$tmp" brench || die "could not extract brench from $archive"

[ -n "$SUDO" ] && say "using sudo to write $INSTALL_DIR"
$SUDO mkdir -p "$INSTALL_DIR" || die "cannot create $INSTALL_DIR"
# Copy then rename so a running brench is never left half-written.
$SUDO cp "$tmp/brench" "$INSTALL_DIR/.brench.new"
$SUDO chmod 0755 "$INSTALL_DIR/.brench.new"
$SUDO mv -f "$INSTALL_DIR/.brench.new" "$INSTALL_DIR/brench"

say "installed $("$INSTALL_DIR/brench" version 2>/dev/null || echo brench) to $INSTALL_DIR/brench"
case ":$PATH:" in
	*":$INSTALL_DIR:"*) say "next: brench quickstart" ;;
	*)
		say "note: $INSTALL_DIR is not on your PATH. Add it, then open a new terminal:"
		say "  echo 'export PATH=\"$INSTALL_DIR:\$PATH\"' >> ~/.profile"
		say "next: $INSTALL_DIR/brench quickstart"
		;;
esac
say "tab completion for your shell: brench help completion"
