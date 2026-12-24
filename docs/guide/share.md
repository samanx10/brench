# Share and badges

Turn a run or a comparison into an HTML report, a poster, a social card or a README badge. Everything is rendered locally; nothing is uploaded.

## What you can make

| Output | Size | Good for |
|---|---|---|
| HTML report | one file | Sending the full report. Inline CSS and SVG, no scripts, no external requests. |
| Poster | 1080×1350 SVG | A tall image for a post or a slide. |
| Social card | 1200×630 SVG | Link previews (Open Graph size). |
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
| `--og PATH` | Social card, 1200×630. |
| `--badge PATH` | Badge. |
| `--md PATH` | Markdown summary. |
| `--share-dir DIR` | All of the above plus `result.json` into DIR. |
| `--theme T` | Poster and card theme: `dark` (default) or `light`. |

Social sites want PNG previews. Convert the SVG with a browser or `rsvg-convert -w 1200 og.svg > og.png`.

## --share-dir

`brench run`, `brench vs`, `brench llm` and `brench report` take `--share-dir DIR`. They write `report.html`, `poster.svg`, `og.svg`, `badge.svg`, `summary.md` and `result.json` into DIR in one go (the directory is created if needed):

```bash
brench run https://staging.example.com/ --rate 500 -d 30s --share-dir share/

brench vs https://old.example.com/ https://new.example.com/ --rate 500 --share-dir share-vs/
brench report vs.json --share-dir share-vs/        # the same, from a saved --json
```

Distributed runs (`brench run --agents`) do not write `--share-dir` yet; save `--json` and use `brench report`.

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
