# README badges

Put your p99 in your README. brench draws a badge from any saved run, and there is a plain "benchmarked with brench" badge for projects that use it.

## Your own number

Every run can write a badge with the number that matters. Save the run as JSON, then draw the badge from it:

```sh
brench run https://api.example.com/health --rate 1000 -d 30s --json result.json
brench report result.json --badge docs/brench-badge.svg
```

Commit the SVG next to your README and link it:

```markdown
![p99 latency](docs/brench-badge.svg)
```

Regenerate it when you rerun the benchmark, so the number never goes stale. `--badge-png PATH` writes a PNG (2×, 40 px tall) for places that do not show SVG, and `--share-dir DIR` writes the badge together with the HTML report, poster and social card. These badges are real, from the case studies:

| Badge | From |
|---|---|
| ![brench: p99 511ms @ 1k rps](../case-studies/p99-hiding/open/badge.svg) | [The hidden p99](../case-studies/p99-your-load-tester-is-hiding.md), fixed rate of 1,000 requests a second |
| ![brench: p99 22.5ms @ 3.2k rps](../case-studies/p99-hiding/closed/badge.svg) | The same server under a closed loop of 10 connections |
| ![brench vs: v1 (10 ms) ≈ v2 (11 ms) at p99](../case-studies/is-it-faster/slower-12-rounds/badge.svg) | [Is it actually faster?](../case-studies/is-it-actually-faster.md), 12 interleaved rounds |

The badge is red when the run missed its `slo` or failed an assertion, green only when every gate it set passed, and blue when it set none.

A badge shows one number. Link it to the full report, or to the case study that explains the run, so readers can see how it was measured.

## Benchmarked with brench

If you use brench to measure your project, you can say so with a static badge. It shows no number, so it never goes stale:

![benchmarked with brench](../../site/badges/benchmarked-with-brench.svg)

```markdown
[![benchmarked with brench](https://samanx10.github.io/brench/badges/benchmarked-with-brench.svg)](https://samanx10.github.io/brench/)
```

Or in HTML:

```html
<a href="https://samanx10.github.io/brench/"><img src="https://samanx10.github.io/brench/badges/benchmarked-with-brench.svg" alt="benchmarked with brench" height="20"></a>
```

The image is a 1 KB SVG served from this site. Loading it sends the usual request to GitHub Pages and nothing else: no tracking, no counter. You can also download it and commit it to your repository.

## More

- [Share and badges](../guide/share.md): every image brench can draw, the share server and the web UI's share buttons.
- [Gallery](../../site/gallery/index.html): real reports, posters and cards.
