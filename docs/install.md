# Installing brench

brench is one static binary with no runtime dependencies. Pick whichever way
suits you; `brench version` afterwards tells you exactly what you have.

> Release builds (install scripts, archives, Homebrew, Scoop, container image)
> exist from the first tagged release, v0.2.0. Until it is published, use
> `go install` or build from source.

## Install script (Linux, macOS)

```bash
curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh
```

The script detects your OS (Linux, macOS) and CPU (amd64, arm64), downloads
the matching archive and `checksums.txt` from the latest GitHub release,
**checks the SHA-256** and refuses to install on a mismatch, then copies
`brench` to `/usr/local/bin` when run as root or `~/.local/bin` otherwise. It
sends nothing anywhere else: no telemetry, no analytics.

Options:

```bash
curl -fsSL .../install.sh | sh -s -- --version v0.2.0     # a specific release
curl -fsSL .../install.sh | sh -s -- --dir "$HOME/bin"    # another directory
```

The same settings work as environment variables: `BRENCH_VERSION`,
`BRENCH_INSTALL_DIR`, and `BRENCH_DOWNLOAD_URL` for a mirror that holds the
release assets. Prefer to read before you run? Download the script, read it,
then `sh install.sh`.

## Install script (Windows)

In PowerShell:

```powershell
irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1 | iex
```

It downloads the zip for your CPU, checks the SHA-256 against `checksums.txt`,
copies `brench.exe` to `%LOCALAPPDATA%\Programs\brench` and adds that folder to
your user PATH (open a new terminal afterwards). With parameters:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1))) -Version v0.2.0 -Dir C:\tools -NoPath
```

## Homebrew and Scoop

The release pipeline generates a Homebrew cask for the tap
`samanx10/homebrew-tap` and a Scoop manifest for the bucket
`samanx10/scoop-bucket`. They are published once those repositories exist;
until then use the install scripts.

```bash
brew install samanx10/tap/brench
```

```powershell
scoop bucket add samanx10 https://github.com/samanx10/scoop-bucket
scoop install brench
```

## go install

Needs Go (the version in `go.mod`, currently 1.27.5, or newer):

```bash
go install github.com/samanx10/brench@latest
```

The binary lands in `$(go env GOPATH)/bin`. `brench version` shows the module
version and the commit Go embedded at build time.

## Manual download

Every release has archives named `brench_<version>_<os>_<arch>.tar.gz`
(`.zip` on Windows) for linux, darwin and windows on amd64 and arm64, plus
`checksums.txt` and an SPDX SBOM per archive.

```bash
sha256sum --ignore-missing -c checksums.txt     # macOS: shasum -a 256 --ignore-missing -c checksums.txt
tar -xzf brench_0.2.0_linux_amd64.tar.gz brench
sudo install -m 0755 brench /usr/local/bin/brench
```

## Container image

Multi-arch (amd64, arm64), distroless, runs as a non-root user:

```bash
docker run --rm ghcr.io/samanx10/brench:latest version
docker run --rm -p 127.0.0.1:8080:8080 -v brench-data:/data ghcr.io/samanx10/brench:latest   # web UI
```

Publish the port on `127.0.0.1` only: brench is a load generator, keep it off
your network. Inside a container, loopback means the container itself; to
benchmark a service on the host use its host address and `--allow-private`.

From a clone, `docker compose up` builds the image and serves the UI on
`http://127.0.0.1:8080` (see `compose.yaml`).

## Build from source

```bash
git clone https://github.com/samanx10/brench && cd brench
make build                 # ./brench with version, commit and date stamped in
# without make:
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(git describe --tags --always) -X main.commit=$(git rev-parse --short HEAD) -X main.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o brench .
```

## Long-running UI with systemd

[packaging/brench.service](../packaging/brench.service) runs `brench serve` on
`127.0.0.1:8080` with a dynamic user and a sandboxed filesystem. Reach it with
an SSH tunnel (`ssh -L 8080:127.0.0.1:8080 host`).

## Check what you have

```console
$ brench version
brench v0.2.0 (commit abc1234, built 2026-12-24T00:00:00Z, go1.27.5, linux/amd64)
```

`brench serve` reports the same fields on `GET /health`:
`{"status":"ok","service":"brench","version":"v0.2.0","commit":"abc1234","date":"…","goVersion":"go1.27.5"}`.

## Uninstall

Delete the binary (`rm ~/.local/bin/brench` or `/usr/local/bin/brench`;
on Windows the `%LOCALAPPDATA%\Programs\brench` folder and its PATH entry).
History lives in the store file the UI uses (`STORE_PATH`, default
`data/runs.json` relative to where you ran `brench serve`).
