# S16 trace-mcp: brench import mcp

Branch `s16/trace-mcp`, on top of 8b332ba (once steps).

## What landed

- `brench import mcp URL`: connects to a Streamable HTTP MCP endpoint (initialize, notifications/initialized, tools/list with `nextCursor`, DELETE to end the session), reads JSON or SSE answers (4 MiB, 10 s per request, guarded client: private/loopback need `--allow-private`), and writes a weighted scenario: `initialize` and `notifications/initialized` as `once: true` steps (extract `session: header:Mcp-Session-Id` only when the server issued one), then one `tools/call NAME` step per tool with `{{.RandInt}}` ids, `MCP-Protocol-Version` (negotiated) and the session header.
- Flags: `--args FILE` (JSON/YAML; object or raw JSON text; templates; a single-template value for an integer/number/boolean schema property goes in unquoted), `--tools`, `--weight NAME=N`, `--include-destructive` (destructiveHint: true skipped by default, also when named), `-H/--header`, `--bearer`, `--show-secrets`, `--protocol-version`, `--allow-private`, `-o`, `--name`, `--max-steps` (3..20, set-up included).
- Checks per tool step: `status: 2xx`; `JSON-RPC result, not error` (`matches: '"result"\s*:'`); `no isError: true` (`notContains`, spacing taken from the server's own JSON at import). Body patterns so they work on SSE bodies.
- Step bodies are not run through the redactor (they come from the user's args file; `${env:NAME}` there stays a placeholder); headers are.
- No `--run` shortcut: import commands only write configs; docs show `import ... -o mcp.yaml && brench run -f mcp.yaml`.
- `scripts/fakemcp`: stdlib fake (stateful/-stateless, -sse, -page-size, -slow; tools echo, add, slow, fail, delete_all), port 20475.
- Docs: import.md "brench import mcp", cli.md table, mcp.md cross-link, guide README, getting-started title, examples/README recipe, `examples/mcp-load.yaml` + `examples/mcp-load/args.yaml` (args file lives in a subdirectory because TestExamples parses every top-level examples/*.yaml as a config).

## Shared files touched (expect conflicts)

`internal/cli/cmd_import.go` (usage line, `kind == "mcp"` hook, suggestion list, `importHelpText()` on help), `internal/cli/app.go` (help import + main help line), `internal/cli/cmd_completion.go` (`importHelpText()`, `mcp` sub-word, `--args` file completion), `scripts/mangen/main.go` (import summary), `docs/guide/cli.md`, `docs/guide/README.md`, `docs/guide/getting-started.md`, `examples/README.md`, regenerated `packaging/` and `site/docs/` (site also picked up the base commits' config.md and report-schema changes that were not regenerated yet).

## Left / ideas

- Sessions are not renewed: a server that expires sessions mid-run shows 404s on the tool steps; the once set-up does not re-run after it succeeded. An engine option "re-run once steps when a step gets status X" would fix it.
- A `json` check cannot read SSE bodies; an SSE-aware check (parse the last `data:` event as JSON) would allow `json: result.isError` checks instead of patterns.
- No body-check negation (`notMatches`) in the engine, hence the spacing detection for isError.
