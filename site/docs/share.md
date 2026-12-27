# Share and badges

Turn a run or a comparison into an HTML report, a poster, a social card or a README badge, a static site, or a share link. Everything is rendered locally. Nothing is uploaded unless you run `brench share` (or pass `--share URL`) and name a server, which you host yourself.

## What you can make

| Output | Size | Good for |
|---|---|---|
| HTML report | one file | Sending the full report. Inline CSS and SVG, no scripts, no external requests. |
| Poster | 1080×1350 SVG or PNG | A tall image for a post or a slide. |
| Social card | 1200×630 SVG or PNG | Link previews (Open Graph size). |
| Badge | small SVG or PNG | A README, for example `p99 12ms @ 5k rps`. |
| Markdown | text | A pull request or an issue. |

A run poster shows the target, the load model and the headline numbers. A comparison poster shows the title, the verdict, the headline ratio, bars for p50, p99 and throughput, the environment and a method line, so readers can see how the numbers were made. All images use the system font stack, make no external requests, and come in light and dark. Every label you typed is escaped.

## brench report

```bash
brench run https://staging.example.com/ --rate 500 -d 30s --json run.json
brench report run.json --html run.html --svg poster.svg --og og.svg --badge badge.svg --md run.md
```

`brench report` reads a saved JSON file (or stdin with `-`) and works out whether it is a run, a comparison from `brench vs`, or an LLM run. Give only the outputs you want; with none it prints the summary to the terminal. At most one output can be `-` (stdout).

| Flag | Writes |
|---|---|
| `--html PATH` | Self-contained HTML report, the same as the web UI's. |
| `--svg PATH` | Poster, 1080×1350. |
| `--png PATH` | Poster as PNG. |
| `--og PATH` | Social card, 1200×630. |
| `--og-png PATH` | Social card as PNG: what X, LinkedIn and Slack accept for previews. |
| `--badge PATH` | Badge. |
| `--badge-png PATH` | Badge as PNG, 2× (40 px tall), for places that do not show SVG. |
| `--md PATH` | Markdown summary. |
| `--share-dir DIR` | All of the above plus `result.json` into DIR. |
| `--site DIR` | A static site, see [Static site](#static-site). |
| `--base-url URL` | Where `--site` will be served; makes `og:image` absolute. |
| `--theme T` | Poster and card theme: `dark` (default) or `light`. |

PNGs are drawn in pure Go with the embedded Go fonts (BSD licence): no browser, no `rsvg-convert`. Letter widths differ slightly from the system fonts a browser uses for the SVG, so the two are close but not pixel-identical.

## --share-dir

`brench run`, `brench vs`, `brench llm` and `brench report` take `--share-dir DIR`. They write `report.html`, `poster.svg`, `og.svg`, `poster.png`, `og.png`, `badge.svg`, `badge.png`, `summary.md` and `result.json` into DIR in one go (the directory is created if needed):

```bash
brench run https://staging.example.com/ --rate 500 -d 30s --share-dir share/

brench vs https://old.example.com/ https://new.example.com/ --rate 500 --share-dir share-vs/
brench report vs.json --share-dir share-vs/        # the same, from a saved --json
```

Distributed runs (`brench run --agents`) write the same files.

## Static site

`brench report --site DIR` writes a folder you can deploy to any static host (GitHub Pages, Netlify, S3, a plain web server):

```bash
brench report run.json --site public --base-url https://you.github.io/bench
```

| File | What |
|---|---|
| `index.html` | The HTML report with Open Graph and Twitter card tags. |
| `og.png`, `og.svg` | The 1200×630 card, used as the link preview. |
| `poster.png`, `poster.svg` | The tall poster. |
| `badge.svg` | README badge. |
| `result.json`, `summary.md` | The redacted result and its Markdown summary. |
| `.nojekyll` | Tells GitHub Pages to serve the folder as is. |

Link previews need an absolute `og:image` URL, so pass `--base-url` with the address the folder will be served from. Without it the tags use relative URLs (`og.png`), which some sites ignore; brench prints a note.

### GitHub Pages workflow

Commit `run.json` (or produce it in the job) and add `.github/workflows/bench-site.yml`. In the repository settings, set Pages → Source to GitHub Actions.

```yaml
name: bench site
on:
  push:
    branches: [main]
    paths: [bench/run.json]
  workflow_dispatch:
permissions:
  contents: read
  pages: write
  id-token: write
concurrency:
  group: pages
  cancel-in-progress: true
jobs:
  deploy:
    runs-on: ubuntu-latest
    environment:
      name: github-pages
      url: ${{ steps.deployment.outputs.page_url }}
    steps:
      - uses: actions/checkout@v5
      - uses: actions/setup-go@v6
        with:
          go-version: stable
      - run: go install github.com/samanx10/brench@latest
      - id: pages
        uses: actions/configure-pages@v5
      - run: brench report bench/run.json --site public --base-url "${{ steps.pages.outputs.base_url }}"
      - uses: actions/upload-pages-artifact@v4
        with:
          path: public
      - id: deployment
        uses: actions/deploy-pages@v4
```

## Share links

`brench share` uploads a result to a **brench share server** and prints a link whose preview is the social card. There is no public brench service: you run the server, and nothing is uploaded unless you name it.

```bash
# on a server you control (behind a TLS reverse proxy, see Deploy a share server)
brench share-server --data /var/lib/brench-share --public-url https://bench.example.com --token "$TOKEN" \
  --trusted-proxies 127.0.0.1,::1

# anywhere
export BRENCH_SHARE_SERVER=https://bench.example.com BRENCH_SHARE_TOKEN=...
brench share run.json --dry-run      # print exactly what would be sent
brench share run.json
# shared: https://bench.example.com/r/Kn9Pqg3xUBHKxNzmrv802A
# delete token (keep it; it is shown once): AjpJ...
brench share --delete https://bench.example.com/r/Kn9Pqg3xUBHKxNzmrv802A --delete-token AjpJ...

# straight after a benchmark (run, vs, llm); the link goes to stderr
brench run https://staging.example.com/ --rate 500 -d 30s --share https://bench.example.com
```

What is sent is the result JSON after redaction: secret-looking headers (`Authorization`, `Cookie`, anything with token, key, secret, auth, session or password in the name), request bodies, WebSocket messages and `expect` text, gRPC request data (its metadata is headers) and the directory of a `--protoset` path, user info and secret-looking query values in URLs (`api_key=…`), and agent error strings, which can name addresses. Fields brench does not know are dropped. The server applies the same redaction again, so an old or modified client cannot store more.

### Expiry

Reports expire. The server deletes each one `--max-age` after upload (90 days by default, `0` keeps them forever), and an uploader can ask for less:

```bash
brench share run.json --expires 7d
# shared: https://bench.example.com/r/Kn9Pqg3xUBHKxNzmrv802A
# expires: 2027-01-01T12:00:00Z (the server deletes it then)
```

A request longer than the server's `--max-age` (or `never`) is capped at it; under one minute is refused. An expired report returns 404 straight away and its files, including cached images, are removed by a sweep that runs every minute and at start. Lowering `--max-age` later applies to reports already stored.

### The server

| Route | Returns |
|---|---|
| `POST /api/share` | Upload a run, vs or llm JSON. `201 {"id","url","deleteToken","expiresAt"}`. `?expires=7d` asks for an earlier expiry. |
| `GET /r/{id}` | The HTML report with Open Graph and Twitter tags pointing at the card. |
| `GET /r/{id}/og.png`, `og.svg` | The 1200×630 card. |
| `GET /r/{id}/poster.png`, `poster.svg` | The poster. |
| `GET /r/{id}/badge.svg`, `badge.png` | The badge (the PNG is 2×, 40 px tall). |
| `GET /r/{id}.json` | The stored, redacted JSON. |
| `DELETE /api/share/{id}` | With header `X-Delete-Token`; `204` on success. |
| `GET /api/admin/reports` | With `--admin-token`: one page of reports, see [Admin](#admin). |
| `DELETE /api/admin/reports/{id}` | With `--admin-token`: delete any report. |
| `GET /health` | `{"status":"ok"}`. |

| Flag | Default | Meaning |
|---|---|---|
| `--data DIR` | required | Where reports are stored. |
| `--listen ADDR` | `127.0.0.1:8090` | Listen address. Loopback by default. |
| `--public-url URL` | `http://<listen>` | The address users reach, used in links and `og:image`. |
| `--token T` | `$BRENCH_SHARE_TOKEN` | Require `Authorization: Bearer T` for uploads. Empty means open uploads. |
| `--admin-token T` | `$BRENCH_SHARE_ADMIN_TOKEN` | Turn on the admin API. At least 16 characters, different from `--token`. Empty means no admin API (404). |
| `--max-bytes N` | 2 MiB | Largest single upload. |
| `--max-age D` | `90d` | Delete reports this long after upload (`12h`, `30d`, `0` = never). |
| `--max-reports N` | 0 (no limit) | Keep at most N reports. |
| `--max-total-bytes N` | 0 (no limit) | Keep at most N bytes of stored report JSON. Must be at least `--max-bytes`. |
| `--rate N` | 10 | Upload attempts per minute per client address (failed attempts count too). |
| `--trusted-proxies L` | none | Comma-separated CIDRs or addresses of your reverse proxies, see [Behind a proxy](#behind-a-proxy). |
| `--theme T` | dark | Card and poster theme; `?theme=light` per request. |
| `--quiet` | off | No access log on stderr. |

**Quotas.** When an upload takes the server over `--max-reports` or `--max-total-bytes`, the oldest reports (by upload time) are deleted until both hold again; the new upload is never the one evicted. `--max-total-bytes` counts the stored JSON (what `size` shows in the admin list); cached images are not counted, and are at most a few hundred KB per report, deleted with it.

**PNG cache.** PNGs take 50–150 ms to draw, so the server keeps each one under `DATA/cache/`, keyed by report id, image, theme and renderer version. A cached image is served in about a millisecond (on the test machine, `BenchmarkSharePosterPNG`: poster cold 77 ms, warm 1.1 ms). Images and SVGs carry an `ETag`; a matching `If-None-Match` gets `304` with no body. The cache is cleared for a report when it is deleted or expires, and images from another brench renderer version are removed at start. Deleting `DATA/cache` at any time is safe.

**Storage.** Per report: `<id>.json` (the redacted report), `<id>.del` (SHA-256 of the delete token), `<id>.meta` (kind, upload time, requested expiry, size). The server indexes the directory at start, so one data directory belongs to one running server. Reports from before expiry existed (no `.meta`) get their file time as upload time.

**Logs.** One line per request on stderr (`--quiet` turns it off): method, path with report ids replaced by `{id}` (an id is enough to read a report, so it never reaches a log), status, bytes, milliseconds and client address.

Security: IDs are 128-bit random, delete tokens 192-bit and stored only as SHA-256 hashes, compared in constant time; upload and admin tokens are compared in constant time too. HTML pages carry a Content-Security-Policy with `default-src 'none'` (no scripts at all), plus `nosniff`, `no-referrer` and `X-Frame-Options: DENY`. Uploads are size-limited and must decode as a brench run, comparison or LLM run. Without `--admin-token` there is no listing endpoint: a link is only known to the people it was given to, but anyone with the link can read it.

### Admin

Start the server with `--admin-token` (or `BRENCH_SHARE_ADMIN_TOKEN`) and send it as `Authorization: Bearer <admin token>`. Admin requests are limited to 60 a minute per client address.

```bash
export BRENCH_SHARE_SERVER=https://bench.example.com BRENCH_SHARE_ADMIN_TOKEN=...
brench share --list
# ID                      KIND        CREATED               SIZE        EXPIRES
# Kn9Pqg3xUBHKxNzmrv802A  run         2026-12-25T12:00:00Z  18342       2027-03-25T12:00:00Z
# 1 reports, 18342 bytes
brench share --admin-delete https://bench.example.com/r/Kn9Pqg3xUBHKxNzmrv802A
```

`GET /api/admin/reports?limit=50&cursor=0` returns the newest first:

```json
{"reports":[{"id":"Kn9Pqg3xUBHKxNzmrv802A","kind":"run","created":"2026-12-25T12:00:00Z","size":18342,"expires":"2027-03-25T12:00:00Z","url":"https://bench.example.com/r/Kn9Pqg3xUBHKxNzmrv802A"}],"total":1,"totalBytes":18342}
```

`limit` is 1 to 500 (default 50); pass the returned `next` as `cursor` for the next page (there is no `next` on the last page). Rows hold no delete tokens and no report content. `brench share --list` follows every page.

### Behind a proxy

By default the rate limit and the log use the connecting address, and `X-Forwarded-For` and `X-Real-IP` are ignored, because any client can send them. Behind a reverse proxy that would put every client in one bucket. Pass the proxy's address with `--trusted-proxies` (for a proxy on the same host, `127.0.0.1,::1`). Then, only for connections from those addresses:

- `X-Forwarded-For` is read from right to left, skipping trusted proxies; the first address that is not one is the client. Entries to its left were written by the client and are ignored, so a client cannot pick its own bucket by sending `X-Forwarded-For: 1.2.3.4`.
- `X-Real-IP` is used only when there is no `X-Forwarded-For`.
- A malformed entry stops the walk at the last trusted hop.

Connections from anywhere else keep their own address whatever headers they send. Make sure the proxy sets or appends these headers (both snippets below do) and that the server is not reachable except through it (keep `--listen 127.0.0.1:…`).

## Deploy a share server

The server is one process and one directory. These recipes all keep it on loopback and put a TLS proxy in front.

### Tokens

```bash
openssl rand -hex 24   # upload token, give it to the people who share
openssl rand -hex 24   # admin token, keep it to yourself
```

### Docker

The image's entrypoint is `brench`, so the subcommand goes first:

```bash
docker build -t brench .
docker volume create brench-share
docker run -d --name brench-share --restart unless-stopped \
  -p 127.0.0.1:8090:8090 -v brench-share:/data \
  -e BRENCH_SHARE_TOKEN -e BRENCH_SHARE_ADMIN_TOKEN \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  brench share-server --data /data/share --listen 0.0.0.0:8090 \
    --public-url https://bench.example.com --trusted-proxies 172.16.0.0/12
```

Inside the container it listens on all interfaces so the published port can reach it; the port is published on `127.0.0.1` only. A proxy on the host reaches it through Docker's bridge, so the connection arrives from the bridge gateway: trust that subnet (`172.16.0.0/12` covers Docker's defaults; `docker network inspect bridge` shows yours). With Compose, [packaging/share-server.compose.yaml](https://github.com/samanx10/brench/blob/main/packaging/share-server.compose.yaml) does the same:

```bash
export BRENCH_SHARE_TOKEN=... BRENCH_SHARE_ADMIN_TOKEN=...
docker compose -f packaging/share-server.compose.yaml up -d
```

### systemd

[packaging/brench-share.service](https://github.com/samanx10/brench/blob/main/packaging/brench-share.service) runs the server as a dynamic user with its data in `/var/lib/brench-share`, tokens from `/etc/brench/share.env` (mode 0600), loopback only and the proxy on the same host trusted. The install steps are at the top of the file. Edit `--public-url` before starting it.

### Caddy

```caddyfile
bench.example.com {
	encode gzip
	request_body {
		max_size 3MB
	}
	reverse_proxy 127.0.0.1:8090
}
```

Caddy gets the certificate and sets `X-Forwarded-For` itself. Start the server with `--trusted-proxies 127.0.0.1,::1`.

### nginx

```nginx
server {
    listen 443 ssl;
    http2 on;
    server_name bench.example.com;
    ssl_certificate     /etc/letsencrypt/live/bench.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/bench.example.com/privkey.pem;

    client_max_body_size 3m;
    location / {
        proxy_pass http://127.0.0.1:8090;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

`$proxy_add_x_forwarded_for` appends the address nginx saw, which is the rightmost entry brench uses. Start the server with `--trusted-proxies 127.0.0.1,::1`. If there is another proxy or a load balancer in front of nginx, add its addresses too.

### Back up

Everything is in the data directory. Copy `*.json`, `*.del` and `*.meta`; skip `cache/`, which is rebuilt on demand. The files are written atomically (temporary file, then rename), so copying a running server's directory gives whole files:

```bash
# systemd
sudo tar -C /var/lib/brench-share --exclude=cache -czf brench-share-$(date +%F).tgz .
# Docker volume
docker run --rm -v brench-share:/data:ro -v "$PWD":/backup alpine \
  tar -C /data/share --exclude=cache -czf /backup/brench-share-$(date +%F).tgz .
```

To restore, stop the server, unpack into an empty data directory and start it: it re-indexes the files. Reports past `--max-age` are swept at start, so restore an old backup with a larger `--max-age` if you want those back. Keep backups as private as the server: a backup holds every report id, and an id is a read link.

## From the web UI and API

Each run and comparison in the web UI has share buttons to download the poster, card and badge, and to copy Markdown. The same images are served by the API:

| Path | Image |
|---|---|
| `GET /api/tests/{id}/poster.svg` | Run poster. |
| `GET /api/tests/{id}/og.svg` | Run social card. |
| `GET /api/tests/{id}/badge.svg` | Run badge. |
| `GET /api/compare/{id}/poster.svg` | Comparison poster. |
| `GET /api/compare/{id}/og.svg` | Comparison social card. |
| `GET /api/compare/{id}/badge.svg` | Comparison badge. |
| `GET /api/llm/{id}/poster.svg`, `og.svg`, `badge.svg` | LLM run images. |
| `GET /api/tests/{id}/report.html` | HTML report (`?download=1` to save it). |
| `GET /api/compare/{id}/report.html`, `GET /api/llm/{id}/report.html` | Comparison and LLM run HTML reports (`?download=1` to save them), the same files as `brench vs --html` and `brench llm --html`. |

The SVG routes take `?theme=light` or `?theme=dark`, and `?download=1` to save the file.

## A badge in your README

Commit the badge file next to your README, and regenerate it when you rerun the benchmark:

```markdown
![p99 latency](docs/brench-badge.svg)
```

## Share honestly

- **Say how it was measured.** Keep the method line and environment on posters. A number without its load model and machine is not comparable to anything.
- **Share comparisons, not single runs, for "A beats B" claims.** A comparison carries a confidence interval and a p-value; one run of each does not.
- **Check before you post.** Reports leave out secret-looking headers, request bodies, host names, user names and IP addresses. Posters show the target without credentials or query strings, but the host and path are shown. Do not share a URL you would not post publicly.

See real examples in the [gallery](https://samanx10.github.io/brench/gallery/).
