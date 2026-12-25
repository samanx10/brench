# Share and badges

Turn a run or a comparison into an HTML report, a poster, a social card or a README badge, a static site, or a share link. Everything is rendered locally. Nothing is uploaded unless you run `brench share` (or pass `--share URL`) and name a server, which you host yourself.

## What you can make

| Output | Size | Good for |
|---|---|---|
| HTML report | one file | Sending the full report. Inline CSS and SVG, no scripts, no external requests. |
| Poster | 1080×1350 SVG or PNG | A tall image for a post or a slide. |
| Social card | 1200×630 SVG or PNG | Link previews (Open Graph size). |
| Badge | small SVG | A README, for example `p99 12ms @ 5k rps`. |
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
| `--md PATH` | Markdown summary. |
| `--share-dir DIR` | All of the above plus `result.json` into DIR. |
| `--site DIR` | A static site, see [Static site](#static-site). |
| `--base-url URL` | Where `--site` will be served; makes `og:image` absolute. |
| `--theme T` | Poster and card theme: `dark` (default) or `light`. |

PNGs are drawn in pure Go with the embedded Go fonts (BSD licence): no browser, no `rsvg-convert`. Letter widths differ slightly from the system fonts a browser uses for the SVG, so the two are close but not pixel-identical.

## --share-dir

`brench run`, `brench vs`, `brench llm` and `brench report` take `--share-dir DIR`. They write `report.html`, `poster.svg`, `og.svg`, `poster.png`, `og.png`, `badge.svg`, `summary.md` and `result.json` into DIR in one go (the directory is created if needed):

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
# on a server you control (behind a TLS reverse proxy)
brench share-server --data /var/lib/brench-share --public-url https://bench.example.com --token "$TOKEN"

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

### The server

| Route | Returns |
|---|---|
| `POST /api/share` | Upload a run, vs or llm JSON. `201 {"id","url","deleteToken"}`. |
| `GET /r/{id}` | The HTML report with Open Graph and Twitter tags pointing at the card. |
| `GET /r/{id}/og.png`, `og.svg` | The 1200×630 card. |
| `GET /r/{id}/poster.png`, `poster.svg` | The poster. |
| `GET /r/{id}/badge.svg` | The badge. |
| `GET /r/{id}.json` | The stored, redacted JSON. |
| `DELETE /api/share/{id}` | With header `X-Delete-Token`; `204` on success. |
| `GET /health` | `{"status":"ok"}`. |

| Flag | Default | Meaning |
|---|---|---|
| `--data DIR` | required | Where reports are stored, one `<id>.json` each. |
| `--listen ADDR` | `127.0.0.1:8090` | Listen address. Loopback by default. |
| `--public-url URL` | `http://<listen>` | The address users reach, used in links and `og:image`. |
| `--token T` | `$BRENCH_SHARE_TOKEN` | Require `Authorization: Bearer T` for uploads. Empty means open uploads. |
| `--max-bytes N` | 2 MiB | Largest upload. |
| `--rate N` | 10 | Upload attempts per minute per client address (failed attempts count too). |
| `--theme T` | dark | Card and poster theme; `?theme=light` per request. |

Security: IDs are 128-bit random, delete tokens 192-bit and stored only as SHA-256 hashes, compared in constant time. HTML pages carry a Content-Security-Policy with `default-src 'none'` (no scripts at all), plus `nosniff`, `no-referrer` and `X-Frame-Options: DENY`. Uploads are size-limited and must decode as a brench run, comparison or LLM run. The rate limit keys on the connecting address, so behind a reverse proxy all clients share one bucket; size `--rate` for that. There is no listing endpoint: a link is only known to the people it was given to, but anyone with the link can read it.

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

See real examples in the [gallery](../../site/gallery/index.html).
