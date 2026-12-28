# Installing brench

brench is one static binary with no runtime dependencies. Pick whichever way
suits you; `brench version` afterwards tells you exactly what you have.

> Release builds (install scripts, archives, Homebrew, Scoop, container image)
> exist from the first tagged release, v0.2.0, **which is not published yet**.
> Until then, use `go install` or build from source; every section below that
> needs a release says "after the first release".

## Install script (Linux, macOS)

After the first release:

```bash
curl -fsSL https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.sh | sh
```

The script detects your OS (Linux, macOS) and CPU (amd64, arm64), downloads
the matching archive and `checksums.txt` from the latest GitHub release,
**checks the SHA-256** and refuses to install on a mismatch, then copies
`brench` to `~/.local/bin` (or `/usr/local/bin` when run as root). If that
folder is not on your `PATH` it prints the line to add. It never uses `sudo`
unless you pass `--sudo`, and sends nothing anywhere else: no telemetry, no
analytics.

| Option | Environment variable | What it does |
|---|---|---|
| `--version TAG` | `BRENCH_VERSION` | install that release (`v0.2.0`) instead of the latest (`latest`, or nothing, is the latest) |
| `--dir DIR` | `BRENCH_INSTALL_DIR` | install into `DIR` |
| `--sudo` | | use `sudo` when `DIR` is not writable (for `/usr/local/bin`) |
| `--dry-run` | | print the release, download URLs and target path; download and change nothing |
| `-h`, `--help` | | the option list |
| | `BRENCH_DOWNLOAD_URL` | base URL holding the release assets (a mirror); `https://` only |
| | `BRENCH_API_URL` | URL answering with the latest release as JSON (`tag_name`); `https://` only |
| | `BRENCH_ALLOW_HTTP=1` | **testing only**: accept `http://` in the two URLs above, for a local fake release server |

```bash
curl -fsSL .../install.sh | sh -s -- --dry-run                         # see first, change nothing
curl -fsSL .../install.sh | sh -s -- --version v0.2.0                  # a specific release
curl -fsSL .../install.sh | sh -s -- --dir /usr/local/bin --sudo       # system-wide
```

Prefer to read before you run? Download the script, read it, then
`sh install.sh --dry-run` and `sh install.sh`.

Every download is `https://` only, redirects included. curl refuses an
`http://` redirect itself (`--proto-redir =https`). wget cannot (GNU wget's
`--https-only` is for recursive downloads, busybox has no such option), so the
script logs the server's answers and throws away any download that was
redirected to an `http://` address, before reading it. A tag that is not shaped like `vX.Y.Z`
is refused. Rerunning the script upgrades or reinstalls in place: the new
binary is written next to the old one and renamed over it, and a download
that fails its checksum leaves the installed `brench` untouched.

## Install script (Windows)

After the first release, in PowerShell:

```powershell
irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1 | iex
```

It downloads the zip for your CPU, checks the SHA-256 against `checksums.txt`
and copies `brench.exe` to `%LOCALAPPDATA%\Programs\brench`. It changes your
user PATH **only with your consent**: it asks (default yes) when run in an
interactive window, and otherwise leaves PATH alone and says how to add it
later. It edits the raw user `Path` value (kept as `REG_EXPAND_SZ`, so entries
such as `%USERPROFILE%\...` stay as they are), adds the folder once, and
never touches the system PATH. No administrator rights needed. Rerunning it
upgrades in place; a download that fails its checksum installs nothing.
Downloads are `https://` only, redirects included: Windows PowerShell 5.1's
`Invoke-WebRequest` would follow a redirect to plain http, so the script
follows redirects itself, one at a time, and refuses any that leaves https.

| Parameter | Environment variable | What it does |
|---|---|---|
| `-Version TAG` | `BRENCH_VERSION` | install that release instead of the latest (`latest`, or nothing, is the latest) |
| `-Dir DIR` | `BRENCH_INSTALL_DIR` | install into `DIR` |
| `-AddToPath` | `BRENCH_ADD_TO_PATH=1` | add `DIR` to the user PATH without asking |
| `-NoPath` | | never touch PATH and do not ask |
| `-DryRun` | | print what would happen; download and change nothing |
| | `BRENCH_DOWNLOAD_URL`, `BRENCH_API_URL`, `BRENCH_ALLOW_HTTP` | as for install.sh |

`irm | iex` cannot pass parameters; use the environment variables, or:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/samanx10/brench/main/scripts/install.ps1))) -Version v0.2.0 -AddToPath
```

## Homebrew and Scoop

After the first release, once the maintainer has created the tap and bucket
repositories (see [maintainers.md](https://github.com/samanx10/brench/blob/main/docs/maintainers.md)):

```bash
brew install samanx10/tap/brench        # also installs the man pages and bash/zsh/fish completions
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
`checksums.txt` and an SPDX SBOM per archive. Each archive holds `brench`,
`LICENSE`, `README.md`, `CHANGELOG.md`, `man/` (`brench.1` and a page per
command, `brench-run.1` and so on) and `completions/` (`brench.bash`,
`_brench` for zsh, `brench.fish`, `brench.ps1`).

```bash
sha256sum --ignore-missing -c checksums.txt     # macOS: shasum -a 256 --ignore-missing -c checksums.txt
tar -xzf brench_0.2.0_linux_amd64.tar.gz
install -m 0755 brench ~/.local/bin/brench
install -Dm 0644 man/*.1 -t ~/.local/share/man/man1     # then: man brench, man brench-run
```

## Shell completion and man pages

Any install, including `go install`, can generate completions itself:

```bash
echo 'source <(brench completion bash)' >> ~/.bashrc                 # bash
echo 'source <(brench completion zsh)' >> ~/.zshrc                   # zsh
brench completion fish > ~/.config/fish/completions/brench.fish      # fish
```

```powershell
brench completion powershell | Out-String | Invoke-Expression   # add to $PROFILE to keep it
```

The man pages are the `brench help <command>` text; Homebrew installs them,
the archives carry them in `man/`, and `brench help run` shows the same text
anywhere.

## Container image

After the first release; multi-arch (amd64, arm64), distroless, runs as a
non-root user (65532), no shell inside:

```bash
docker run --rm ghcr.io/samanx10/brench version
docker run --rm ghcr.io/samanx10/brench https://example.com -d 10s           # a CLI run
docker run --rm -p 127.0.0.1:8080:8080 -v brench-data:/data ghcr.io/samanx10/brench   # web UI
```

From a clone you can build the same image now: `docker build -t brench .`
(or `docker compose up` for the UI on `http://127.0.0.1:8080`, see
`compose.yaml`).

### Running `brench serve` in a container safely

brench is a load generator: whoever reaches its UI can send load from your
machine. The image's defaults keep it to you:

- **Publish on loopback only**: `-p 127.0.0.1:8080:8080`, never `-p 8080:8080`
  (that listens on every interface of the host, and Docker's port rules
  bypass most host firewalls).
- Inside the container brench listens on `0.0.0.0` (`HOST=0.0.0.0`), because
  the container's own loopback cannot be reached through a published port.
  That turns off the loopback-only `Host` check `brench serve` has on your
  machine, so the image sets **`ALLOWED_HOSTS=loopback`**: requests must name
  `localhost` or a loopback IP, and a web page using DNS rebinding to reach
  `127.0.0.1:8080` under its own name gets 403. Same-origin checks stop other
  sites from starting runs through your browser.
- **Private targets stay blocked** (`ALLOW_PRIVATE=false`). Inside a
  container, `localhost` is the container itself; to benchmark a service on
  your host use `host.docker.internal` (Docker Desktop) or the host's address,
  and add `--allow-private` to that run.

When you really need it on a network (a shared lab box), there is **no
built-in login**, so put it behind something that has one:

```bash
docker run -d -p 127.0.0.1:8080:8080 -v brench-data:/data \
  -e ALLOWED_HOSTS=loopback,bench.internal ghcr.io/samanx10/brench
```

then put a reverse proxy with authentication (Caddy `basic_auth`, nginx
`auth_basic`, an SSO proxy) or an SSH tunnel (`ssh -L 8080:127.0.0.1:8080
host`) in front of it, and list in `ALLOWED_HOSTS` exactly the names users
browse to. The same applies to `brench serve --host 0.0.0.0` outside a
container: add `--allowed-hosts` with the names you use, and never combine it
with `--allow-private`. Kubernetes probes can use `GET /readyz` and
`/health`, which answer any `Host`. `ALLOWED_HOSTS=*` answers every `Host`
(serve logs a warning): use it only behind a proxy that checks `Host` itself.
The built-in `/demo` target answers requests from the machine itself only
(brench's own runs reach it on the listener's address), never from the
network, whatever `ALLOWED_HOSTS` and `--cors` say.

## Build from source

```bash
git clone https://github.com/samanx10/brench && cd brench
make build                 # ./brench with version, commit and date stamped in
# without make:
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(git describe --tags --always) -X main.commit=$(git rev-parse --short HEAD) -X main.date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o brench .
```

## Long-running UI with systemd

[packaging/brench.service](https://github.com/samanx10/brench/blob/main/packaging/brench.service) runs `brench serve` on
`127.0.0.1:8080` with a dynamic user and a sandboxed filesystem. Reach it with
an SSH tunnel (`ssh -L 8080:127.0.0.1:8080 host`).

## Check what you have

```console
$ brench version
brench v0.2.0 (commit abc1234, built 2026-12-24T00:00:00Z, go1.27.5, linux/amd64)
$ brench version --check
brench v0.2.0 (commit abc1234, built 2026-12-24T00:00:00Z, go1.27.5, linux/amd64)
You have the latest release, v0.2.0.
```

`--check` makes one HTTPS request to the GitHub releases API (3 s timeout)
and only when you pass it: brench never checks for updates on its own and
sends no telemetry. When a newer release exists it prints the link and the
upgrade command for each install method. `brench version --json` prints the
same fields for scripts.

`brench serve` reports the same fields on `GET /health`:
`{"status":"ok","service":"brench","version":"v0.2.0","commit":"abc1234","date":"…","goVersion":"go1.27.5"}`.

## Uninstall

Delete the binary (`rm ~/.local/bin/brench` or `/usr/local/bin/brench`,
plus any man pages you copied; on Windows the
`%LOCALAPPDATA%\Programs\brench` folder and its PATH entry), or
`brew uninstall brench` / `scoop uninstall brench`.
History lives in the run history file (`STORE_PATH`, default
`<user config dir>/brench/runs.json`, or an older `data/runs.json` in the
folder you ran `brench serve` from); see `brench help history`.
