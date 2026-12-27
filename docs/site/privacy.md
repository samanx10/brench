# Privacy

This site and the brench program collect nothing about you. There are no accounts, no cookies, no analytics and no tracking. This page lists every fact behind that sentence, so you can check each one.

Last reviewed: 2026-12-27. This is a plain statement of how the code behaves, written by the project; it has not been reviewed by a lawyer. If anything here stops being true, that is a bug: [report it](https://github.com/samanx10/brench/issues/new/choose).

## This website

- **No cookies.** No page sets one.
- **No analytics, no tracking pixels, no ads.** No page loads a script that counts or follows visitors.
- **No requests to other sites.** Pages, styles, scripts, fonts, images and sample data are all served from this site. Your browser only talks to other sites when you follow a link to them (for example GitHub), or when you use a share link (X, LinkedIn, email), which opens that service with the page address filled in.
- **Local storage holds display choices only.** When you switch the colour theme, the site remembers it in your browser's `localStorage` under keys that start with `brench-` (for example `brench-theme`). The value never leaves your browser. Clear it with your browser's site-data settings.
- **Search runs in your browser.** The docs search downloads a small index file from this site and matches your words on your device. What you type is not sent anywhere.
- **Hosting.** The site is hosted on GitHub Pages. GitHub receives the requests your browser makes to load these pages and may keep server logs, as described in the [GitHub General Privacy Statement](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement). The project has no access to those logs.

## The brench program

- **No telemetry.** brench does not report usage, crashes or anything else to anyone.
- **No update checks of its own.** `brench version --check` is the only command that asks the internet anything: one HTTPS request to `api.github.com` to read the latest release, with a 3-second timeout, and only when you pass `--check`.
- **Load goes only where you point it.** brench sends requests to the targets you name, and to endpoints you configure yourself: an LLM server (`brench llm`), a metrics collector (`--prometheus`, `--otlp`, `--influx`), your own share server (`brench share`, `--share URL`), or your own agents (`brench run --agents`).
- **Reports leave out personal data.** Saved reports record the brench and Go versions, OS, architecture and CPU count, never host names, user names or local IP addresses. Authorization headers, API keys and secret-looking headers are stripped before anything is stored, and request bodies are kept as a size only.
- **The web UI is local.** `brench serve` binds to `127.0.0.1` by default and its pages make no requests to other sites.
- **AI.** brench calls no AI service of its own. `brench llm` talks only to the endpoint you give it, and `brench mcp` runs on your machine and acts only when your coding agent calls one of its tools.

## Questions

Ask in a [GitHub issue](https://github.com/samanx10/brench/issues/new/choose). For a security problem, use a [private security advisory](https://github.com/samanx10/brench/security/advisories/new) instead.
