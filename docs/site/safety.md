# Safety by design

## Safe by default

brench is a load generator, so it is built to be hard to misuse:

- **Private networks are blocked.** Loopback, private, link-local and other internal addresses are refused unless you pass `--allow-private` (or set `ALLOW_PRIVATE=true`). Host names are resolved before the run and checked again when connecting and on every redirect, so a public name that points at a private address is blocked too.
- **Limits stay on.** There are limits on workers, rate, duration and body size.
- **No stealth.** brench will never ship stealth features, IP rotation or protection bypasses.
- **No telemetry.** brench sends nothing about you or your runs to anyone. See [Privacy](privacy.md).
- **Secrets stay out of reports.** Authorization headers, API keys and other secret-looking headers are stripped before a run is stored, shared or shown to a coding agent, and request bodies are kept as a size only.
- **Local by default.** `brench serve` binds to `127.0.0.1` unless you change it, `brench mcp` talks to your coding agent over stdio, and the docs warn against exposing the web UI on a public interface with private targets allowed.

## Responsible use

Only test systems you own or have written permission to test. That includes staging environments run by other teams and third-party APIs: a load test of someone else's service, even a small one, can look like and work like a denial-of-service attack.
