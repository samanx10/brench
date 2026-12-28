# Troubleshooting

What brench's messages mean and how to fix them. Each message below was copied from a real run of this version. Search this page for a few words of the message you got.

brench errors start with `brench:` (or `brench <command>:`), say what was wrong and, where it can, the fix. The exit code tells a script what kind of problem it was:

| Code | Meaning |
|---|---|
| 0 | The run finished; every SLO or assertion you set passed (or you set none). |
| 1 | The run finished, but something failed: an `--slo` check or assertion (also when `--abort-on-fail` stopped the run), `--fail-on-regression`, `brench gate`, **every request failed**, or **a `--check` failed on every response**. |
| 2 | A usage or config error, a blocked target, or a template that names a column, var or action that does not exist. Nothing was sent. |
| 3 | The run could not start or failed: the target refused the connect check before the run (nothing was sent), the first 3 s were all connection errors (brench stopped early), or an output file could not be written. `--no-preflight` turns the connect check and the early stop off. |
| 130 | Stopped with Ctrl-C (or `q`). The partial report is still printed. |

A run where every request failed exits 1, and its verdict names the top cause and what to check. A budget is still worth setting in scripts and CI (`--slo 'error-rate<1%'`): a run where *most* requests fail passes without one. The full table for every command is in the [CLI reference](https://samanx10.github.io/brench/docs/cli.md#exit-codes).

## Before the run: the target

### "is a private or loopback address"

```text
brench: 127.0.0.1 is a private or loopback address: brench blocks private and loopback targets by default so it cannot be aimed at internal networks; if you own this server, pass --allow-private (or set ALLOW_PRIVATE=true for brench serve); to allow only this machine, pass --allow-loopback (ALLOW_LOOPBACK=true)
If the server is yours:
  brench run http://127.0.0.1:20480/ -n 5 --allow-loopback
```

brench refuses loopback, private (10/8, 172.16/12, 192.168/16, 100.64/10, fc00::/7) and link-local targets so it cannot be pointed at an internal network by mistake. If the server is yours, copy the command it prints (`--allow-loopback` for this machine, `--allow-private` otherwise), or set `ALLOW_PRIVATE=true` in the environment (works for `run` too). For a service on this machine, `--allow-loopback` (`ALLOW_LOOPBACK=true`) is the narrower switch: 127.0.0.1, `::1` and `localhost` only, the rest of the private network stays blocked. `brench serve` and `brench mcp` take `--allow-private` when they start; MCP calls also need `"allowPrivate": true`. Exit 2. The full list of blocked ranges is in the [FAQ](https://samanx10.github.io/brench/docs/faq.md#privateinternal-ip-addresses-are-blocked).

### "unknown command" for a host name

```text
brench: unknown command "localhost:20480"
To benchmark a URL, include the scheme: brench http://localhost:20480
On this machine, brench :20480 is short for http://localhost:20480
```

A first argument without `://` is read as a command. Write the full URL (`https://` if the server speaks TLS). A port alone works as a shorthand: `brench :20480/` is `brench http://localhost:20480/`.

### "URL scheme ... is not supported"

```text
brench: URL scheme "htp" is not supported: brench tests HTTP servers, so use http:// or https://
```

A typo in the scheme. `brench ws` wants `ws://` or `wss://`:

```text
brench: WebSocket URL "http://127.0.0.1:20480/ws/echo" must start with ws:// or wss:// and name a host
```

### "the scheme, host and port cannot come from a template"

```text
brench: URL "http://{{.Data.host}}/": the scheme, host and port cannot come from a template: brench checks the target before the run. Write them out and put templates after the host, for example https://api.example.com/users/{{.Data.id}}; to send a host name to other addresses use --connect-to or --resolve (connection.connectTo, connection.resolve)
```

brench checks the target address before it sends anything, so the host must be written out. Templates are fine after it. To test several hosts, run once per host.

### "missing URL"

```text
brench: missing URL: brench run https://example.com (or -f config.yaml)
```

Give a URL or a config file. With neither, `brench run` uses `brench.yaml` (then `brench.yml`, `brench.json`) in the current folder and says so (`note: using brench.yaml from this folder`): this message means there is none here. `brench init` writes one.

## Flags

### "unknown flag" and "unknown command"

```text
brench: unknown flag --concurency (did you mean --concurrency?)
Run 'brench help run' for usage.

brench: unknown command "rnu"
Did you mean 'brench run'?
```

Follow the suggestion. `brench help run` lists every flag, grouped.

### A value brench cannot read

```text
brench: invalid value "5x" for -d: want a duration like 10s, 2m or 90 (seconds)
brench: --concurrency must be at least 1
brench: --rate must not be negative
brench: --slo: SLO check "p99<<3": the operator must be <, <=, > or >=
```

Durations take `ms`, `s`, `m`, `h` or plain seconds. SLO checks look like `p99<250ms,error-rate<1%` ([Thresholds](https://samanx10.github.io/brench/docs/cli.md#thresholds---slo)).

### Over a safety limit

```text
brench: workers is 50000 but must be between 1 and 1000 (--concurrency/-c, workers in a config file); MAX_WORKERS raises the cap
brench: duration is 7200s but must be between 1 and 3600 seconds (--duration/-d, durationSeconds in a config file); MAX_DURATION_SECONDS raises the cap
brench: timeout is 120s but must be between 1 and 60 seconds (--timeout, timeoutSeconds in a config file)
```

The limits stop a typo from turning into a flood. If you really need more, raise the environment variable the message names (`MAX_WORKERS`, `MAX_DURATION_SECONDS`, `MAX_REQUESTS_PER_SECOND`; [all of them](https://samanx10.github.io/brench/docs/cli.md#environment-variables)). The request timeout is always 1 to 60 s.

### Two flags that set the same thing

```text
brench: -H Content-Type and --content-type both set the Content-Type header: keep one
brench: use either --basic-auth or --bearer, not both (each sets the Authorization header)
brench: --stages sets the load over time: drop --rate (start with a low stage instead of --ramp or --warmup)
brench: --fail-on-regression needs --baseline FILE (a result saved by --save-baseline or --json)
brench: -n 250 at --rate 100 needs 2.5s, but -d is 2s: raise -d or drop it
```

Keep one of the two, or add what is missing, as each message says.

### Output flags

```text
brench: -o "out.txt": give a format (json, md, junit, html, csv, csv:steps, text, quiet) to print it, or a file ending in .json, .md, .xml, .html, .csv or .steps.csv
brench: only one output can go to stdout (-o FORMAT or a flag with -): send the others to files
```

`-o` takes a format or a file name whose extension names the format. Only one output can use stdout; write the rest to files (`--json run.json --md -`).

### Files that cannot be read

```text
brench: config file nope.yaml not found: check the path (examples/ has sample configs)
brench: data: data file missing.csv not found: paths in a config file are relative to the config file
brench: read -b @missing.json: open missing.json: The system cannot find the file specified. (to send a body that starts with @, use --body-file)
brench: input nope.json does not exist: check the path (relative paths start from the current directory)
```

Paths on the command line are relative to where you run brench; paths inside a config file (`data.file`, TLS files) are relative to the config file.

## Config files

### "unknown field"

```text
brench: config file typo.yaml: line 1: unknown field "worker" (did you mean "workers"?)
brench: config file typo2.yaml: line 2: unknown field "rps" (did you mean "requestsPerSecond"?)
```

Configs are strict so a typo never falls back to a default silently. Field names are camelCase. Times either end in their unit (`durationSeconds`, `timeoutSeconds`, `thinkTimeMs`) or take a duration string (`duration: 30s`, `timeout: 5s`) ([all fields](https://samanx10.github.io/brench/docs/config.md#top-level-fields)).

### "not valid YAML"

```text
brench: config file bad.yaml: not valid YAML: line 1: did not find expected ',' or ']'
```

A YAML syntax error at that line: often an unclosed `[`, `{` or quote, or a tab used for indentation. Quote values that contain `{{`, `:` or `#`.

### "is a path: add baseUrl" in a scenario step

```text
brench: config file ns.yaml: scenario.steps[0].url "/health" is a path: add baseUrl: https://your-host at the top of the file (or write the full URL)
```

A step URL that is only a path is joined to `baseUrl` when the file has one. Add `baseUrl: https://api.example.com` at the top (per environment if it differs: `environments: {staging: {baseUrl: ...}}`, picked with `-e staging`), or write every step's full URL ([Config files](https://samanx10.github.io/brench/docs/config.md#environments)).

### "the environment variable ... is not set"

```text
brench: config file me.yaml: headers.Authorization: ${env:API_TOKEN} is used but the environment variable API_TOKEN is not set (or is empty): set it before running (or give a default: ${env:API_TOKEN:-value})
```

The file uses `${env:API_TOKEN}`. Set the variable in the shell or in CI secrets, then run again. Nothing was sent. Write `$${env:NAME}` for the literal text.

### "already exists" from brench init

```text
brench init: brench.yaml already exists; pass --force to overwrite it, or -o another.yaml
```

## During and after the run: the report

When requests fail, the run still finishes and the report says why under "What this means", ending with a **Next** line. The common ones:

| Report says | Meaning | Fix |
|---|---|---|
| `100% of requests failed (all connection refused)` | Nothing listens on that address and port, or the server's accept queue overflowed. | Check the port and that the server is up. If it fails only under load: `--warmup 5s`, lower `-c`, or `--max-dials-per-sec 200` (see the [FAQ](https://samanx10.github.io/brench/docs/faq.md#connection-refused-at-the-start-of-a-fast-run-or-after-a-stall)). |
| `100% of requests failed (all DNS failure)` | The host name does not resolve from this machine. | Check the spelling, VPN and `/etc/hosts`. |
| `network error: http: server gave HTTP response to HTTPS client` | An `https://` URL pointing at a plain HTTP server. | Use `http://`. |
| `TLS failure` | The certificate is not trusted (self-signed, private CA) or the server does not speak TLS. | `--cacert ca.pem` for a private CA, `-k` for a throwaway test server. |
| `all HTTP 401` / `403` | The server wants credentials. | `-H "Authorization: Bearer $TOKEN"`, `--bearer`, `-u user:pass`, or `${env:TOKEN}` in a config. |
| `all HTTP 404` | Wrong path or method. | Send one request with curl or `brench doctor URL` and compare. |
| `all HTTP 503` (or other 5xx) | The server failed under load. | Look at its logs from the start of the run; rerun at a lower `--rate` to find where errors start. |
| `N requests (100%) timed out after 1 s` | The server took longer than `--timeout`, or stopped answering. | Raise `--timeout` (up to 60 s) if it is only slow; the per-second chart shows when it stopped. |
| `Reached 75.0 of the 500 req/s target (15%)` and `Requests queued` | The target, or the in-flight cap, could not keep up with `--rate`. | The finding prints numbers to try: raise `--max-in-flight`, or lower `--rate` to what it sustains. With `--rate`, `-c N` also caps requests in flight at N. |
| `Dropped N scheduled requests` | Requests fell due while `--max-in-flight` were already open. | The same as above; or treat it as the answer: at this rate the service falls behind ([Concepts](https://samanx10.github.io/brench/docs/concepts.md#dropped-requests)). |
| `Under 1,000 requests: p99.9 is close to the max` | Too few requests for that percentile. | Run longer or faster before you quote p99.9. |
| `Slow tail: p99 is 10x p50` (`service time p99` in a fixed-rate run) | A few requests were much slower: GC pauses, locks, cold caches, or a noisy machine. | Run longer with `--warmup`, check `brench doctor`, and compare with `brench vs` before blaming the code. |

A request that was still in flight when the run ended is counted as `cut off at end of run`, never dropped silently.

### "SLO MISSED" and "REGRESSION"

```text
brench: GET http://127.0.0.1:20480/sleep?ms=2 completed, 24,000 requests in 3 s, 8,000.0 req/s, ... SLO MISSED (p99 59.77ms (want < 20ms))
    result: REGRESSION, exit code 1
```

Not a bug: the run measured fine and missed the budget you set (exit 1). Check the run is long enough and the machine quiet before you tighten or loosen it. On shared CI runners prefer `brench gate` ([why](https://samanx10.github.io/brench/docs/ci.md#brench-gate)).

## Other commands

| Message | Fix |
|---|---|
| `brench vs: vs needs exactly two URLs, got 1: brench vs URL_A URL_B` | Give both targets. |
| `--rounds 3 is too few: with 3 gated metrics ... no difference can be significant with fewer than 7 paired rounds` (gate) | Use the default `--rounds 8`, or gate fewer metrics with `--metrics p50`. |
| `brench history trend`: `no run history yet (PATH does not exist): ...` | Nothing has been saved to the default run history yet (or every run used `--no-save` / `BRENCH_NO_SAVE=1`). Run once, or point at another file with `--store-path FILE` / `--history FILE` ([the run history](https://samanx10.github.io/brench/docs/dev-loop.md#the-run-history)). |
| `brench history: unknown subcommand "lsit" (list, show, rm or trend)` | Use one of the four; `brench history` alone lists runs. |
| `brench curl: the curl command has 2 URLs (...)` | Brench flags go before the curl command: `brench curl -n 5 -q -- curl http://...`. |
| `grpc: reflection failed: Unavailable: could not connect to the server (is it running, and is --plaintext right for it?)` | A plaintext server needs `--plaintext`; check the port. Exit 3. |
| `grpc: service brench.target.Target has no method Nope` | Check the method name: `brench grpc HOST:PORT --list` prints what the server offers. |
| `brench llm: no model given: pass --model NAME ...` | `GET BASE_URL/models` lists the loaded models. |
| `bad agent "host1": want host:port[#sha256:FINGERPRINT] or ssh://[user@]host` | Write agents as `ssh://user@host` or `host:port` ([Distributed load](https://samanx10.github.io/brench/docs/distributed.md)). |
| `share: upload to https://... failed` | The share server could not be reached; the run itself finished and its files were written. Exit 3. |
| `brench help`: `no help for "slos" (did you mean 'brench help slo'?)` | Follow the suggestion. |

## Still stuck?

- `brench doctor URL` checks this machine and connects to the target once, with advice for each problem it finds.
- The [FAQ](https://samanx10.github.io/brench/docs/faq.md) covers numbers that differ from other tools, noisy CI, Windows and macOS notes.
- Open an issue at [github.com/samanx10/brench](https://github.com/samanx10/brench/issues) with the `--json` report attached. It has the config, environment and numbers, without secrets.
