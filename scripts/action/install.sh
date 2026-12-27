#!/usr/bin/env bash
# Install step of the brench GitHub Action (action.yml): download a release
# archive for this runner, verify it against the release's checksums.txt and
# put brench on $BRENCH. Testable outside Actions: set the env below and point
# GITHUB_OUTPUT / GITHUB_ENV at files.
#
# Env: VERSION      "" or latest: the release named by ACTION_REF when that is a
#                   v* tag, else the newest release. vX.Y.Z: that release.
#                   source: skip the download (the next step builds brench).
#      ACTION_REF   the ref in `uses:` (github.action_ref)
#      BIN_DIR      where to put the binary
#      RUNNER_OS, RUNNER_ARCH   as on a runner (Linux/macOS/Windows, X64/ARM64)
#      GH_TOKEN     optional, for the GitHub API rate limit
#      BRENCH_REPO  owner/repo (default samanx10/brench)
#      GITHUB_API_URL, GITHUB_SERVER_URL   as on a runner (defaults: github.com)
# Outputs: installed=true|false, tag=<the release tag, when one was found>.
# Exit: 0 installed or nothing to download (the action then builds brench);
#       1 a download did not match its checksum, or could not be unpacked.
set -euo pipefail

: "${BIN_DIR:?}"
GITHUB_OUTPUT="${GITHUB_OUTPUT:-/dev/null}"
GITHUB_ENV="${GITHUB_ENV:-/dev/null}"
repo="${BRENCH_REPO:-samanx10/brench}"
api="${GITHUB_API_URL:-https://api.github.com}"
server="${GITHUB_SERVER_URL:-https://github.com}"
version="${VERSION:-latest}"
mkdir -p "$BIN_DIR"

not_installed() {
  echo "::notice title=brench::$1; building brench from source instead"
  echo "installed=false" >>"$GITHUB_OUTPUT"
  exit 0
}

if [ "$version" = source ]; then
  echo "installed=false" >>"$GITHUB_OUTPUT"
  exit 0
fi

case "${RUNNER_OS:-Linux}" in
Linux) os=linux ;;
macOS) os=darwin ;;
Windows) os=windows ;;
*) not_installed "no release archive for runner OS ${RUNNER_OS}" ;;
esac
case "${RUNNER_ARCH:-X64}" in
X64) arch=amd64 ;;
ARM64) arch=arm64 ;;
*) not_installed "no release archive for runner architecture ${RUNNER_ARCH}" ;;
esac

auth=()
[ -n "${GH_TOKEN:-}" ] && auth=(-H "Authorization: Bearer ${GH_TOKEN}")

tag=""
if [ "$version" = latest ]; then
  if [[ "${ACTION_REF:-}" =~ ^v[0-9] ]]; then
    tag="$ACTION_REF"
  else
    json=$(curl -fsSL ${auth[@]+"${auth[@]}"} -H "Accept: application/vnd.github+json" "$api/repos/$repo/releases/latest" 2>/dev/null || true)
    tag=$(printf '%s' "$json" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)
    [ -n "$tag" ] || not_installed "$repo has no published release yet"
  fi
else
  tag="$version"
fi
case "$tag" in v[0-9]*) ;; *) not_installed "\"$tag\" is not a release tag (vX.Y.Z)" ;; esac

ext=tar.gz
[ "$os" = windows ] && ext=zip
archive="brench_${tag#v}_${os}_${arch}.${ext}"
base="$server/$repo/releases/download/$tag"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

if ! curl -fsSL -o "$work/$archive" "$base/$archive"; then
  not_installed "no release archive $archive for $tag"
fi
if ! curl -fsSL -o "$work/checksums.txt" "$base/checksums.txt"; then
  echo "::error title=brench::release $tag has $archive but no checksums.txt; refusing an unverified binary"
  exit 1
fi

want=$(awk -v f="$archive" '$2 == f || $2 == "*" f { print $1; exit }' "$work/checksums.txt")
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$work/$archive" | awk '{ print $1 }')
else
  got=$(shasum -a 256 "$work/$archive" | awk '{ print $1 }')
fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
  echo "::error title=brench::checksum mismatch for $archive (want ${want:-none listed}, got $got); refusing to run it"
  exit 1
fi
echo "verified $archive sha256 $got"

mkdir -p "$work/x"
if [ "$ext" = zip ]; then
  if command -v unzip >/dev/null 2>&1; then
    unzip -q "$work/$archive" -d "$work/x"
  else
    # PowerShell needs Windows paths (Git Bash /tmp/... means nothing to it),
    # and .NET ZipFile avoids Expand-Archive, whose module may not autoload
    # when powershell.exe inherits PowerShell 7's PSModulePath.
    zip_w="$work/$archive" x_w="$work/x"
    if command -v cygpath >/dev/null 2>&1; then
      zip_w=$(cygpath -w "$zip_w") x_w=$(cygpath -w "$x_w")
    fi
    powershell -NoProfile -NonInteractive -Command "Add-Type -AssemblyName System.IO.Compression.FileSystem; [IO.Compression.ZipFile]::ExtractToDirectory('$zip_w', '$x_w')"
  fi
  exe=brench.exe
else
  tar -xzf "$work/$archive" -C "$work/x"
  exe=brench
fi
[ -f "$work/x/$exe" ] || { echo "::error title=brench::$archive has no $exe"; exit 1; }
cp "$work/x/$exe" "$BIN_DIR/$exe"
chmod +x "$BIN_DIR/$exe"
"$BIN_DIR/$exe" version
echo "BRENCH=$BIN_DIR/$exe" >>"$GITHUB_ENV"
{
  echo "installed=true"
  echo "tag=$tag"
} >>"$GITHUB_OUTPUT"
