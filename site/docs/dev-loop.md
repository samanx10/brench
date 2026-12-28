# The dev loop: last, again, diff, watch, exec

Change the code, run the same benchmark, see what moved. brench keeps every run, so that loop needs no baseline files and no second terminal.

```bash
brench http://127.0.0.1:8080/api --rate 200 -d 10s --allow-private   # run
# ...change the code, restart the server...
brench again                      # the same run again, compared with the last one
brench again --rate 400           # the same run at 400 req/s
brench diff                       # the newest run against the one before it
brench last --open                # the newest run's HTML report in the browser
```

Or let brench restart the server and rerun on every save:

```bash
brench http://127.0.0.1:8080/api --rate 200 -d 5s \
  --exec "go run ./cmd/api" --watch ./
```

## The run history

Every `brench run` (and `curl`, `ws`, `grpc`, `run --agents`) is added to one history file, which every command shares:

| Command | Uses the history for |
|---|---|
| `brench run`, `curl`, `ws`, `grpc` | add each run (unless `--no-save` or `BRENCH_NO_SAVE=1`) |
| `brench serve` | the History view and Trends, live: a CLI run shows up without a restart |
| `brench mcp` | the runs an agent starts |
| `brench last`, `again`, `diff`, `history` | read it |

Where it is:

1. `STORE_PATH`, when set (`--store-path` or `--history FILE` on a command beat it);
2. else `data/runs.json` in the current folder when that file exists: the old `brench serve` default, kept so its runs stay visible (serve and history print a one-line note: move the file to the new place to see its runs from any folder);
3. else `<user config dir>/brench/runs.json`: `%AppData%\brench\runs.json` on Windows, `~/Library/Application Support/brench/runs.json` on macOS, `$XDG_CONFIG_HOME/brench/runs.json` or `~/.config/brench/runs.json` elsewhere. `brench mcp` used this file already.

What is kept: the run, redacted as `--history` does (no credentials in URLs, no sensitive headers, bodies replaced by their size), without the raw latency samples (the histogram, the percentiles and the per-second windows stay). Each file keeps the newest 1000 runs (`MAX_HISTORY`, as `brench serve`). Next to it, `runs.commands.json` keeps the command line of each run for `brench again`, with every secret replaced by `[redacted]`: `--bearer`, `-u`/`--basic-auth`, sensitive `-H` headers (Authorization, Cookie, API keys), inline `-b` bodies (`-b @file` is kept), ws `--message`, grpc `--data`, `--metrics-header`, `--agent-token`, credentials and token-like query values in URLs, request items that hold a secret (`Authorization:…`, `password=…`, `private_key=…`, `token==…`, a `field:=` JSON value with such a key inside; `brench again` then asks for the full command), the same values in a `:8080/path?token=…` shorthand URL, and in a `brench curl` command every sensitive header, data, form, cookie and user value. Other field values (`name=ada`, `email=…`) are kept as typed, so `brench again` can repeat the run. Nothing leaves the machine.

`--history FILE` on `brench run` works as before (the run is added to FILE and the trend finding reads it); the run is also added to the default history unless FILE is that history.

Turn saving off for one run with `--no-save`, for a shell or a CI job with `BRENCH_NO_SAVE=1`.

## brench last

The newest run's report, as `brench run` printed it, plus its id and command line.

```bash
brench last                 # the terminal report
brench last -q              # one line
brench last -o json | jq .latency.p99
brench last -o md >> "$GITHUB_STEP_SUMMARY"
brench last --open          # writes reports/run-<id>.html next to the history and opens it
```

## brench history

```text
$ brench history
Runs (3 of 3, newest first)
C:\Users\me\AppData\Roaming\brench\runs.json

  run       when                    p99        rps   errors  target
  70412311  2026-12-27 17:30      2.10 ms    199.9    0.00%  GET http://127.0.0.1:8080/api
  ...
Show one: brench history show 70412311 · again: brench again · compare: brench diff
```

- `brench history` or `history list [--last N|--all] [-o json]`: the newest runs.
- `history show RUN [-o json|md|html] [--open] [-q]`: one run.
- `history rm RUN...`: remove runs (a running `brench serve` drops them too).
- `history trend [TARGET]`: the trend over time ([Trends](https://samanx10.github.io/brench/docs/trends.md)).

RUN is the 8-character id the list prints (a prefix is enough when it is unique), the full id, `last`, or `last~N` for the run N before the newest (`last~1` is the one before it). `~N` works too where the shell leaves it alone; bash and zsh turn `~0` into the current folder and zsh refuses `~1` without a directory stack, so `last~N` is the safe spelling.

## brench again

Runs the newest run again with its saved command line, from the folder it ran in, and compares the new run with it. The comparison is the report's Baseline section (and `baseline` in `--json`): p50, p95, p99, rps and the error rate, each tested over the per-second windows (Mann-Whitney, Holm-adjusted, medium confidence; runs shorter than 5 seconds are compared without a test).

```bash
brench again                  # the same run
brench again --rate 400 -d 30s   # flags you add override the saved ones
brench again 70412311         # repeat an older run
```

A config file given with `-f` is read again, so `${env:NAME}` values come from the environment as it is now. A run that used a secret needs it again; brench says which:

```text
$ brench again
brench: that run used --bearer, which brench never saves: pass it again, for example brench again --bearer "$TOKEN"
```

A run started with `--watch` is repeated once (the saved command line leaves `--watch` out); `--exec` is kept, so the server is started again.

A secret in the URL or inside a `brench curl` command cannot be added back with a flag: run the full command again. Runs that read stdin (`-f -`, `brench curl -`) cannot be repeated.

## brench diff

```bash
brench diff                     # the newest run against the run before it with the same target
brench diff ~3                  # the run 3 before the newest, against the newest
brench diff 70412311 81623412   # two runs
brench diff before.json last    # a saved result file against the newest run
brench diff -o md               # a Markdown table for a PR
brench diff -o json             # {kind: "brench.diff", a, b, comparison}
```

Without arguments, diff prefers an earlier run with the same load shape (load model, rate, workers, duration); when there is none it takes the newest run of the target and says the loads differ. Two runs measured at different times share the machine's drift: for a decision that has to hold up, use `brench vs` (interleaved rounds) or `brench gate`.

## brench run --watch

Runs, then runs again each time a watched file changes. Each run prints one line and the change against the previous run:

```text
brench: GET http://127.0.0.1:8080/api completed, 1,000 requests in 5 s, 200 req/s, p50 1.02 ms, p99 2.31 ms, 100.00% ok
  change vs run 70412311 (medium confidence):
    metric      before       now    change  test
    p50        1.10 ms   1.02 ms       -7%  not significant, p = 0.31
    p99        2.20 ms   2.31 ms       +5%  not significant, p = 0.44
    ...
watch: run 2 done (exit 0). Watching brench.yaml and src/ for changes; Ctrl-C to stop.
```

Watched by default: the config file (`-f`, or the project file of a named benchmark), `--env-file`, the data files (`--data`, `data:` and each step's `data:`), the TLS files (`--cacert`, `--cert`, `--key`, `tls:` in the config), `--body-file`, `-b @file` and `--header-file`. Add files or folders after `--watch` (`--watch src/ cmd/`) or as a list (`--watch=bin/server,config/`). Folders are searched recursively, skipping `.git`, `node_modules` and editor folders; the files brench writes (`--json`, `--md`, `--html`, `--share-dir`, the history) never start a run. brench polls every half second and waits for the files to settle (an editor's save, a build writing a binary) before it runs.

brench reruns the benchmark; it does not rebuild your server. Pair it with `--exec` to restart the server on each run, or keep a reloader (air, nodemon, cargo watch) running and watch its output binary. Ctrl-C stops the run in progress (its partial report is printed) or the wait. `--watch` does not work with `--agents`.

## --exec: start the server for me

```bash
brench http://127.0.0.1:8080/ --exec "go run ./cmd/api"
brench http://127.0.0.1:8080/ --exec "./server --port 8080" --wait-for http://127.0.0.1:8080/healthz
brench vs http://127.0.0.1:3000/ http://127.0.0.1:3001/ \
  --exec-a "./old --port 3000" --exec-b "./new --port 3001"
```

brench starts the command, waits until the server is ready, runs the benchmark and then stops the server and every process it started (go run's child, npm's node): SIGTERM to its process group and SIGKILL after 3 seconds on Linux and macOS; CTRL_BREAK and then `taskkill /T /F` on Windows.

- **Ready** means: `--wait-for host:port` accepts a TCP connection, or `--wait-for URL` answers 2xx or 3xx. Without `--wait-for`, the target's own host and port. `--exec-timeout` (default 60s) bounds the wait; a server that exits or never gets ready fails the run with exit code 3 and the last lines of its log.
- **Output** goes to `--exec-log FILE` (default `brench-exec/server-PID.log` in the temp folder, PID being brench's process id so two runs at once keep separate logs; `server-a-PID.log` and `server-b-PID.log` for `vs`); brench prints the path when the server starts, never to brench's report.
- **No shell** unless your command needs one: the command is split into words (quotes group words; on Windows backslashes stay path separators) and started directly. A command with shell syntax (`|`, `&&`, `;`, `<`, `>`, `$VAR`, `%VAR%`, globs, a leading `NAME=value`) runs through `sh -c` (`cmd /C` on Windows) exactly as written. cmd has no `NAME=value cmd` form, so on Windows brench sets a leading `NAME=value` itself; inside a cmd command write `%VAR%`, not `$VAR`.
- **Loopback**: you started the server on this machine, so a literal loopback target (`localhost`, `127.x.x.x`, `[::1]`) is allowed without `--allow-private`, with a note. Any other private address still needs the flag.

`--exec` works with `run`, `curl`, `ws`, `grpc`, `vs` and `--watch` (the server restarts on every run). For `vs`, `--exec` starts one server for both targets, `--exec-a` and `--exec-b` one each.

## Named benchmarks: brench run NAME

A project file (`brench.yaml`, `brench.yml` or `brench.json` in the current folder, or `-f FILE`) may name several runs under `benchmarks:`. The other top-level fields are defaults every benchmark starts from; a benchmark's own fields beat them, and mappings such as `headers` merge name by name.

```yaml
url: http://127.0.0.1:8080/
durationSeconds: 10
headers:
  Accept: application/json
benchmarks:
  home: {}
  api:
    url: http://127.0.0.1:8080/api/items
    requestsPerSecond: 200
    slo: p99<50ms
  login:
    method: POST
    url: http://127.0.0.1:8080/login
    body: '{"user":"${env:BENCH_USER}"}'
```

```bash
brench ls                    # the names, targets, loads and each one's newest run
brench run api               # or: brench api
brench run api --rate 400    # flags still override
brench run -f bench/brench.yaml login
brench api --watch src/
```

Every field of a [config file](https://samanx10.github.io/brench/docs/config.md) works in the defaults and in each benchmark; a typo is reported with its line, as in any config. A benchmark's name becomes its run name (`--name` and `name:` beat it), so the history, `brench ls` and the web UI tell the runs apart. Names use letters, digits, `-` and `_`. A file with `benchmarks:` run without a name lists the names to pick from. `brench ls --names` prints only the names; the bash and fish completions use it to complete `brench run <TAB>`.
