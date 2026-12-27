# LLM endpoints

`brench llm` benchmarks an OpenAI-compatible streaming chat endpoint, such as vLLM, Ollama, a llama.cpp server or a hosted API, and reports time to first token, inter-token latency and tokens per second across a concurrency sweep.

## What it measures

brench sends `POST {base}/chat/completions` with `stream: true` and reads the server-sent events as they arrive. For every request it records:

| Metric | Read it as |
|---|---|
| **TTFT**, time to first token | From sending the request to the first content token. What a chat user feels as "thinking time". |
| **ITL**, inter-token latency | The gap between two consecutive tokens. Smooth streaming means a low and steady ITL. |
| **E2E** | From sending the request to the end of the stream. |
| **Output tokens/s** (aggregate) | All output tokens from all streams, per second. The server's total capacity. |
| **Tokens/s per stream** | A distribution over requests: how fast one user's answer streams. |

TTFT, ITL and E2E come from HDR histograms over every request, as in `brench run`, so p50 and p99 are real percentiles.

**Token counts.** When the server sends usage numbers (the OpenAI `stream_options.include_usage` field), brench uses them. Otherwise it estimates tokens by counting streamed content chunks and marks the result as estimated (`tokensEstimated: true` in JSON).

## The concurrency sweep

An LLM server behaves very differently with 1 user and with 16. `--concurrency 1,4,16` runs one level after another, each with that many streams open at once, for `--duration` or `--requests` per level.

The terminal report shows, for each level, TTFT p50 and p99, ITL p50 and p99, and tokens per second. The verdict points out the **knee**: the level after which throughput stops growing, for example "throughput stops scaling after concurrency 8". Past the knee, more users only make everyone wait longer.

## Goodput: the throughput that meets your SLO

Throughput tables flatter LLM servers: the level with the most tokens/s is often the one where users wait half a second for the first token. `--slo` counts a request as **good** only when it finished and met every check, and reports good requests per second per level:

```bash
brench llm --base-url http://127.0.0.1:8000/v1 --model qwen --allow-private -c 1,2,4,8 -n 24 --slo 'ttft<300ms,itl<30ms'
```

```text
Goodput  SLO ttft<300ms,itl<30ms, met by a level when 99% of its requests are good
 conc     good  good %    good/s  good tok/s  meets SLO
    1       24    100%      2.37        75.8  yes
    2       24    100%      4.86       155.6  yes
    4       24    100%      9.62       307.7  yes
    8        4  16.67%      1.61        51.5  no
```

and the verdict ends with "Goodput (ttft<300ms,itl<30ms for 99% of requests): the highest concurrency meeting it is 4 (9.62 good req/s). At 8 only 16.67% were good." (`scripts/fakellm --ttft 100ms --itl 10ms --tokens 32 --slots 4`: concurrency 8 still made the most tokens/s, 309, but most of its users waited over 500 ms for the first token.)

Checks are judged per request: `ttft` its time to the first token, `itl` (alias `tpot`) its **mean** gap between tokens (a one-chunk answer has no gap and meets any `itl` check), `e2e` its whole stream. Units ns, us, ms (default) or s; operators `<` and `<=`. A level meets the SLO when at least `--slo-attainment` (default 99%) of its requests are good. JSON adds `good`, `goodPct`, `goodPerSec`, `goodTokensPerSec` and `meetsSlo` to each level and a `goodput` summary; the CSV gets five more columns; the HTML report a Good column. The MCP tool `benchmark_llm` takes `slo` and `sloAttainment`.

## Flags

```text
brench llm --base-url URL --model NAME [flags]
```

| Flag | Default | Meaning |
|---|---|---|
| `--base-url URL` | required | API base, for example `http://127.0.0.1:11434/v1`. brench appends `/chat/completions`. |
| `--model NAME` | required | Model name sent in the request. |
| `-c, --concurrency LIST` | 1 | Levels to sweep, for example `1,4,16`. |
| `-d, --duration D` | 30s | Time per level. |
| `-n, --requests N` | | Requests per level, instead of a duration. |
| `--max-tokens N` | 256 | `max_tokens` per request. |
| `--prompt TEXT` | | The prompt to send. |
| `--prompt-file PATH` | | Read the prompt from a file. |
| `--prompt-set NAME` | medium | Built-in prompt: `short`, `medium` or `long`. |
| `--temperature F` | 0 | Sampling temperature. |
| `--timeout D` | 120s | Per-request timeout, including the stream. |
| `--api-key-env NAME` | | Read the API key from environment variable NAME. |
| `--no-usage` | | Do not ask for `stream_options.include_usage`, for servers that reject it. |
| `--allow-private` | | Allow a server on loopback or a private network. |
| `--slo LIST` | | Per-request goodput checks, for example `ttft<500ms,itl<50ms` (see Goodput above). |
| `--slo-attainment P` | 99% | Share of good requests a level needs to meet the SLO (1-100). |
| `-o, --output F` | text | Print one format to stdout (`json`, `md`, `html`, `csv`, `text`), or write a file whose extension names it (`.json`, `.md`, `.html`, `.csv`). |
| `--json PATH` | | Full result as JSON. `-` writes to stdout. |
| `--md PATH` | | Markdown summary. `-` writes to stdout. |
| `--html PATH` | | Self-contained HTML report (the same file the web UI downloads). |
| `--csv PATH` | | One row per concurrency level (the same columns as `/api/llm/{id}/csv`). |
| `--share-dir DIR` | | Write `report.html`, `poster.svg`, `og.svg`, `badge.svg`, `summary.md` and `result.json` into DIR. See [Share](https://samanx10.github.io/brench/docs/share.md). |
| `--name S` | | A label stored with the result. |

The terminal and written outputs show the endpoint without its login or secret query values (`--base-url http://user:pass@host/v1?api_key=...` is shown as `http://redacted@host/v1?api_key=redacted`).

Without `--prompt` or `--prompt-file`, brench uses the medium built-in prompt (or the one named by `--prompt-set`). Prompt length changes TTFT a lot, so keep it the same when you compare servers.

In `brench serve`, the LLM tab starts and follows sweeps, and every run has a self-contained HTML report (`/api/llm/{id}/report.html`) and a per-level CSV (`/api/llm/{id}/csv`), also under **Share or download** in its report. See the [web UI guide](https://samanx10.github.io/brench/docs/web-ui.md#llm-view).

## API keys

```bash
export OPENAI_API_KEY=...            # set it in your shell or CI secret store
brench llm --base-url https://api.openai.com/v1 --model gpt-4o-mini \
  --api-key-env OPENAI_API_KEY -c 1,4 -d 20s
```

You pass the **name** of an environment variable, never the key itself, so the key does not end up in your shell history or process list. brench reads it at start, sends it to the endpoint, and never stores or prints it. Reports do not contain it.

`brench serve` (`POST /api/llm`) and `brench mcp` take the key from the variable named by `BRENCH_LLM_API_KEY_ENV`. Their callers choose the base URL, so the key is sent only to the hosts in `BRENCH_LLM_API_KEY_HOSTS` (comma-separated, `host` or `host:port`, for example `api.openai.com`); with a key and no list, a run is refused instead of sending the key wherever a request points.

## Ollama and other local servers

A model server on your own machine is a loopback address, which brench blocks by default. Add `--allow-private`:

```bash
ollama serve &                       # listens on 127.0.0.1:11434
brench llm --base-url http://127.0.0.1:11434/v1 --model llama3.2 \
  --allow-private -c 1,2,4 -n 20
```

The same safety rules as `brench run` apply: private, loopback and link-local addresses need `--allow-private`, and limits on duration and concurrency stay.

> [!NOTE]
> Benchmarking a hosted API costs money and counts against your rate limits. Start with low concurrency and `--requests`, and check the provider's terms for load testing.

## JSON output

`--json` writes an `LLMRun`:

| Field | Meaning |
|---|---|
| `config` | `baseUrl`, `model`, `prompt` or `promptSet`, `maxTokens`, `concurrency`, `durationSeconds` or `requestsPerLevel`, `timeoutSeconds`, `temperature`. No API key. |
| `levels` | One per concurrency level: `concurrency`, `requests`, `failed`, `ttft`, `itl`, `e2e` (latency stats in ms), `outputTokensPerSec`, `perStreamTokensPerSec`, `promptTokens`, `outputTokens`, `tokensEstimated`, `statusCodes`, `errors`. |
| `verdict` | One sentence, including the knee if there is one. |
| `environment` | brench and Go version, OS, architecture, CPUs. |

The web UI shows LLM runs with TTFT, ITL and tokens per second plotted against concurrency. The API is `POST /api/llm`, `GET /api/llm`, `GET /api/llm/{id}` and `POST /api/llm/{id}/stop`; `/api/llm/{id}/poster.svg`, `og.svg` and `badge.svg` render share images. `--share-dir`, or `brench report llm.json --share-dir share/` on a saved `--json`, writes the same files locally.
