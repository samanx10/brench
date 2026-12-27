# Coming from Locust or Artillery

Locust tests are Python classes; Artillery tests are YAML with a `config` and `scenarios`. Both describe users who log in, wait and call several endpoints. brench describes the same thing as a scenario in a YAML file, without code.

Facts about the other tools are from their docs, checked in December 2026: [Locust configuration](https://docs.locust.io/en/stable/configuration.html), [writing a locustfile](https://docs.locust.io/en/stable/writing-a-locustfile.html), [Artillery test script reference](https://www.artillery.io/docs/reference/test-script), [Artillery HTTP engine](https://www.artillery.io/docs/reference/engines/http), [Artillery CLI](https://www.artillery.io/docs/reference/cli/run). brench configs were run against brench's local test servers with this commit.

## Users or arrivals: pick the model first

- **Locust is a closed model:** `-u 50` users each run their tasks and wait between them. In brench that is `-c 50` (closed loop) with `thinkTimeMs` for the wait.
- **Artillery phases are arrivals:** `arrivalRate: 10` starts 10 new virtual users per second, each running the flow once ([test script](https://www.artillery.io/docs/reference/test-script)). In brench that is a sequence scenario at `--rate 10`: each iteration runs every step in order, and 10 iterations start per second on a fixed schedule.

## From Locust

```python
# locustfile.py
from locust import HttpUser, task, between

class ApiUser(HttpUser):
    wait_time = between(1, 2)

    def on_start(self):
        r = self.client.post("/login", json={"user": "load", "password": "secret"})
        self.token = r.json()["token"]

    @task(3)
    def list_items(self):
        self.client.get("/items", headers={"Authorization": f"Bearer {self.token}"})

    @task(1)
    def create_item(self):
        self.client.post("/items", json={"name": "x"}, headers={"Authorization": f"Bearer {self.token}"})
```

```bash
locust -f locustfile.py --headless -u 50 -r 5 -t 5m -H https://api.example.com --csv out
```

```yaml
# brench.yaml: a weighted mix; each user logs in before its first read or write
workers: 50
rampUpSeconds: 10            # Locust -r 5 with -u 50: start users over 10 s
durationSeconds: 300
scenario:
  mode: weighted
  steps:
    - name: login
      method: POST
      url: https://api.example.com/login
      headers: {Content-Type: application/json}
      body: '{"user": "load", "password": "${env:LOAD_PASSWORD}"}'
      once: true             # runs once per virtual user, before the other steps
      extract: {token: token}
    - name: list items
      url: https://api.example.com/items
      headers: {Authorization: "Bearer {{.Vars.token}}"}
      weight: 3
    - name: create item
      method: POST
      url: https://api.example.com/items
      headers: {Authorization: "Bearer {{.Vars.token}}", Content-Type: application/json}
      body: '{"name": "x"}'
      weight: 1
```

```bash
LOAD_PASSWORD=secret brench run -f brench.yaml --csv out.csv --html out.html
```

In weighted mode a step that uses `{{.Vars.token}}` waits until its user has run the step that extracts it, so every user logs in before its first read or write, like `on_start` ([how it works](https://samanx10.github.io/brench/docs/config.md#step-fields)). Unlike `on_start`, the login step stays in the mix at its weight afterwards (a weight of 0 counts as the default, 1), so give it the smallest weight and read its row separately in the per-step table.

| Locust | brench | Notes |
|---|---|---|
| `-u 50` | `-c 50` / `workers: 50` | |
| `-r 5` (users started per second) | `--ramp 10s` / `rampUpSeconds: 10` | brench takes the ramp time, not a rate: users ÷ spawn rate. |
| `-t 5m` | `-d 5m` | Locust's clock includes the ramp; brench's `-d` is the measured time after any `--warmup`. |
| `--headless` | the default | `brench serve` is the web UI. |
| `-H https://api.example.com` | full URLs in each step | |
| `@task(3)` | `weight: 3` in a weighted scenario | |
| `wait_time = between(1, 2)` | `thinkTimeMs: 1500` (sequence mode) | A fixed pause, not a random one. |
| `constant_throughput(1)` per user | `--max-rate N` (total) | A throttle on the closed loop. For a schedule, use `--rate`. |
| `on_start` | a step with `once: true` | Once per virtual user, before its other steps; its extracted values and cookies stay for that user. Run again only if it failed. At a fixed rate users start as the rate needs them (a handful against a fast target) and the set-up takes no arrival slot. |
| `catch_response=True` + `response.failure()` | `check:` | Counted per check; `--slo 'checks>99%'` fails the run. |
| `LoadTestShape` | `--stages 1m:10w,5m:50w` (users) or `--stages 1m:100,5m:100` (rate) | |
| `--csv out` | `--csv out.csv` (per second), `-o csv:steps` (per step) | |
| `--html report.html` | `--html report.html` | |
| `--master` / `--worker` | `--agents ssh://host1,ssh://host2` | [Distributed load](https://samanx10.github.io/brench/docs/distributed.md). |
| `--exit-code-on-error` (1 when any request failed) | `--slo 'error-rate<1%'` | brench exits 1 only when an SLO or assertion you set fails. |
| Test data (`csv` module in Python) | `--data users.csv`, `{{.Data.email}}` | |

## From Artillery

```yaml
# artillery.yml
config:
  target: https://api.example.com
  phases:
    - duration: 60
      arrivalRate: 5
      rampTo: 20
  payload:
    path: users.csv
    fields: [email, password]
scenarios:
  - flow:
      - post:
          url: /login
          json: {email: "{{ email }}", password: "{{ password }}"}
          capture: {json: "$.token", as: token}
      - think: 1
      - get:
          url: /me
          headers: {Authorization: "Bearer {{ token }}"}
```

```yaml
# brench.yaml
stages:
  - {durationSeconds: 1, rate: 5}      # start at 5 arrivals per second
  - {durationSeconds: 59, rate: 20}    # then ramp to 20
data:
  file: users.csv                      # header row: email,password
scenario:
  mode: sequence
  steps:
    - name: login
      method: POST
      url: https://api.example.com/login
      headers: {Content-Type: application/json}
      body: '{"email": "{{.Data.email}}", "password": "{{.Data.password}}"}'
      extract: {token: token}
      thinkTimeMs: 1000
    - name: me
      url: https://api.example.com/me
      headers: {Authorization: "Bearer {{.Vars.token}}"}
```

| Artillery | brench | Notes |
|---|---|---|
| `config.target` + relative `url` | a full URL in every step | |
| `phases: [{duration, arrivalRate}]` | `stages: [{durationSeconds, rate}]` or `--rate` | One iteration (the whole sequence) per arrival. |
| `rampTo` | the next stage's `rate` | Stages move linearly from the previous rate. |
| `arrivalCount: 100` over a phase | `-n 100` with `--rate` | |
| `maxVusers` | `--max-in-flight N` / `maxInFlight` | Arrivals beyond it are counted as dropped. |
| `pause` phase | a stage with `rate: 0` | |
| `flow` with several requests | `scenario: {mode: sequence, steps: [...]}` | |
| several `scenarios` with `weight` | `scenario: {mode: weighted}` with `weight` per step | Weighted picks one request, not a whole flow. |
| `capture: {json: "$.token", as: token}` | `extract: {token: token}` | Also `header:`, `cookie:`, `regex:`. |
| `think: 1` | `thinkTimeMs: 1000` | |
| `payload: {path, fields}` | `data: {file: users.csv}` | Column names come from the CSV header row. |
| `config.environments` + `-e staging` | one config file per environment, or `${env:NAME}` in URLs' paths, headers and bodies | The host of a URL cannot be a template. |
| `--env-file .env` | your shell, CI secrets, or `env $(cat .env) brench ...` | brench never reads `.env` files by itself. |
| `ensure` thresholds (`http.response_time.p99: 250`) | `slo: "p99<250ms"` | |
| legacy `ensure.maxErrorRate: 1` | `slo: "error-rate<1%"` | |
| `expect` plugin (`statusCode`, `hasProperty`, ...) | `check:` (`status`, `json`, `header`, `contains`, ...) | Built in, no plugin. |
| `artillery run --output report.json` | `--json report.json` | |
| `artillery report` (removed from the CLI) | `--html report.html`, or `brench report result.json --html report.html` | |

## What brench does differently

- **The schedule is honest.** At a fixed rate, latency counts from when each iteration was due, so a slow login that delays the next arrivals shows in the numbers. The report also shows service time, and how much of the tail was queueing.
- **Every request in the percentiles** (an HDR histogram), per step and in total, and **warmup excluded** (`--warmup`).
- **A plain-English reading**, a versus test (`brench vs`) and a statistical CI gate (`brench gate`).
- **One binary**, no Python or Node runtime and no plugins.

## What brench does not do

- **No setup for the whole test.** `once: true` runs a step once per virtual user (Locust `on_start`); Artillery's `before` (once for the whole test) has no equivalent.
- **No code.** No Python tasks, no Artillery processor functions, no conditionals or loops in a flow.
- **One load model per run.** No mix of Locust user classes with different wait times, and no several Artillery scenarios each running whole flows at their own weights.
- **No random think time.** `baseUrl` (Artillery `target`), named `environments` picked with `-e NAME` (Artillery `environments`) and `--env-file FILE` for `${env:NAME}` values do exist ([Config files](https://samanx10.github.io/brench/docs/config.md#environments)); brench never reads a `.env` file on its own.
- **No changing users while a run is going** (Locust's web UI and keys). Stop and start again, or use stages.

## Next

- [Recipes](https://samanx10.github.io/brench/docs/recipes.md): login flows, test data, CI.
- [Config files](https://samanx10.github.io/brench/docs/config.md): every scenario, extract, data and check field.
