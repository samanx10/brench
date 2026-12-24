# Security policy

## Supported versions

brench is pre-1.0. Security fixes go into the latest release only; upgrade to
get them (`brench version` shows what you run).

## Reporting a vulnerability

Please do **not** open a public issue for a security problem. Report it
privately through GitHub: **Security → Report a vulnerability** on
[github.com/samanx10/brench](https://github.com/samanx10/brench/security/advisories/new).

Include the brench version, your OS, the command or config that triggers the
problem and what you expected. You should get a reply within a week. Once a fix
is released the advisory is published with credit, unless you prefer otherwise.

## What counts

brench is a load generator, so the interesting bugs are the ones that make it
unsafe to run or to expose:

- bypasses of the private-address block (SSRF) when `--allow-private` /
  `ALLOW_PRIVATE` is not set, including DNS rebinding and redirects;
- ways around the limits on workers, rate, duration or body size;
- secrets (auth headers, API keys, bodies) ending up in stored reports, logs,
  share images or MCP output;
- problems in the web UI or HTTP API of `brench serve`, the MCP server or the
  distributed agent protocol (`brench agent`, token handling);
- tampering with release artifacts or the install scripts.

Out of scope: load you point at systems you do not own (brench is for systems
you own or are allowed to test), and running `brench serve` on a public
interface with private targets allowed, which the docs warn against.

## Verifying downloads

Every release has a `checksums.txt` (SHA-256) and an SPDX SBOM per archive. The
install scripts check the checksum before installing anything.
