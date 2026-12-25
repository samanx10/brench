# Import from curl, HAR and OpenAPI

Start from what you already have: a curl command, a browser recording or an API spec. brench turns each into a run, or into a config file you can keep and edit.

| You have | Command | You get |
|---|---|---|
| A curl command | `brench curl [run flags] -- curl …` | A benchmark of that request, or its config with `--print-config` |
| A HAR file from the browser | `brench import har session.har` | A scenario config: the requests in order, with the pauses the browser made |
| An OpenAPI 3.0/3.1 or Swagger 2.0 spec | `brench import openapi openapi.yaml` | A weighted scenario: one step per operation it can fill in |

Only benchmark systems you own or may test. The usual [safety rules](faq.md) apply: private and loopback targets need `--allow-private`.

## brench curl

```bash
brench curl -c 50 -d 30s -- curl -X POST https://api.example.com/items \
  -H 'Content-Type: application/json' -d '{"name":"widget"}'
```

brench flags (`-c`, `-d`, `--rate`, `--json`, `--share-dir`, `--agents` and every other [run flag](cli.md#brench-run)) go before `--`. Everything after `--` is the curl command, with or without the word `curl`. curl's `-d` is data and brench's `-d` is duration, so the `--` matters. Without `--`, brench splits at the word `curl` if there is one, otherwise it reads every argument as curl's:

```bash
brench curl https://api.example.com/health            # all curl, default load
brench curl -c 20 curl https://api.example.com/health # split at the word curl
```

### Paste a command as one argument, or from stdin

"Copy as cURL" in Chrome, Edge and Firefox works as it is. Paste it in quotes, or pipe it in with `-`:

```bash
brench curl -c 10 -d 20s -- "$(pbpaste)"           # macOS clipboard
brench curl -c 10 -d 20s -- - < request.txt        # a saved command
```

brench reads the command the way the shell it was copied for would. POSIX shells: single and double quotes, `$'...'`, backslash escapes and `\` line continuations. Windows `cmd`: the `^"`, `^&` and `^` line endings the browsers write for "Copy as cURL (cmd)". Variables such as `$TOKEN` or `%TOKEN%` inside a pasted string are not expanded; let your shell expand them by not quoting the whole command.

### What is read from curl

| curl | brench |
|---|---|
| URL, `--url` | The target. No scheme means `http://`, as in curl. One URL per command. |
| `-X`, `--request` | The method. |
| `-H`, `--header` | Headers. Repeated names are joined with `, ` (cookies with `; `). `Name:` drops a header, `Name;` sends it empty. |
| `-d`, `--data`, `--data-ascii` | Body, joined with `&`; `@file` is read with newlines removed, as curl does. Implies POST and `Content-Type: application/x-www-form-urlencoded` unless you set one. |
| `--data-raw`, `--data-binary` | Body; `--data-binary @file` keeps the bytes as they are. |
| `--data-urlencode` | `content`, `=content`, `name=content`, `@file` and `name@file`. |
| `--json` | Body, plus `Content-Type` and `Accept: application/json` unless set. |
| `-G`, `--get` | Moves the data into the query string and sends GET. |
| `-I`, `--head` | HEAD. |
| `-u`, `--user`, `user:pass@` in the URL | `Authorization: Basic …`. A user without a password is an error (curl would prompt). |
| `--oauth2-bearer` | `Authorization: Bearer …`. |
| `-A`, `-e`, `-b name=value` | `User-Agent`, `Referer`, `Cookie`. A cookie *file* is not read. |
| `-m`, `--max-time` | The per-request timeout, rounded up to whole seconds, at most 60. |
| `-F`, `--form`, `--form-string` | A `multipart/form-data` body (see below). Implies POST. |
| URL globs `[1-10]`, `{a,b}` | One weighted scenario step per URL (see below). |
| `--variable`, `--expand-<option>` | curl 8.3+ variables (see below). |
| `-K`, `--config FILE` | Options read from a curl config file, in place (see below). |

Options that only change curl's output or transport (`-s`, `-S`, `-v`, `-o`, `-w`, `-L`, `--compressed`, `--http2`, `-k`, proxies, certificates, retries) do not change the request brench sends and are ignored, with a note on stderr for the ones that matter:

- `-k`/`--insecure`: brench always verifies TLS certificates.
- `--compressed`: no `Accept-Encoding` is added and brench does not decompress. Add `-H 'Accept-Encoding: gzip'` to measure compressed transfers.
- `-L`: brench follows up to 3 redirects on its own.

`-T` and `--next` are refused with an explanation, and an unknown option is an error with a "did you mean" hint, because an unknown option that takes a value would otherwise be read as the URL.

### Multipart forms

`-F name=value` adds a field, `-F name=@file` uploads a file (its name is the file name, its type guessed from the extension as curl does), `-F name=<file` sends a file's content as a plain field, and `;type=` and `;filename=` override the part's type and file name. `--form-string name=value` takes the value literally (no `@`, `<` or `;`). brench's engine sends a fixed body, so the form is built once: a `multipart/form-data` body with a boundary derived from the content (the same command gives the same config) and the matching `Content-Type`. A `-H 'Content-Type: multipart/mixed'` keeps its subtype and gets the boundary added. `-F` with `-d`/`--json` or `-G` is an error, as in curl. The file is read when you run the command; `--print-config` writes it into the YAML body, so use it for text files, not large binaries.

```bash
brench curl -c 10 -d 20s -- curl -F 'meta={"kind":"avatar"};type=application/json' -F 'file=@me.png' https://api.example.com/upload
```

### URL globbing

`[1-10]`, `[001-100]` (zero padded), `[a-z]`, `[0-100:10]` (step) and `{one,two}` expand as curl expands them, the rightmost pattern fastest. Each URL becomes a step of a [weighted scenario](config.md#weighted-mix) with weight 1, so the load is spread evenly over them; steps are named by method and path, such as `GET /items/3`. A scenario holds at most 20 steps, so a glob that expands to more is an error. `-g`/`--globoff` sends brackets and braces as written; `\[` and `\{` are literal; `http://[::1]:8080/` (an IPv6 host) is left alone.

### Variables

`--variable name=value`, `--variable name@file` and `--variable %NAME` (from the environment; `%NAME=default` when it is unset) set variables, and `--expand-url`, `--expand-header`, `--expand-data` and every other `--expand-<option>` fill `{{name}}` in that option's value. Functions follow curl 8.3+: `{{name:trim}}`, `{{name:json}}`, `{{name:url}}`, `{{name:b64}}` and `{{name:64dec}}`, chained as `{{name:trim:url}}`. Options without `--expand-` keep `{{...}}` as written, and an unset variable expands to nothing (with a note), as in curl.

```bash
brench curl -- curl --variable %TOKEN --expand-header 'Authorization: Bearer {{TOKEN:trim}}' https://api.example.com/me
```

### curl config files

`-K FILE`/`--config FILE` reads options from a curl config file at that point of the command: one option per line, with or without dashes, as `name value`, `name = value` or `name: value`; `#` starts a comment; double-quoted values take `\\`, `\"`, `\t`, `\n`, `\r` and `\v`. A config file may include another, up to 4 deep. `~/.curlrc` is not read.

```text
# api.cfg
url = "https://api.example.com/items"
request = POST
header = "Content-Type: application/json"
data-raw = {"name":"widget"}
```

### Save it as a config

```bash
brench curl -c 20 --rate 100 --print-config -- curl https://api.example.com/me \
  -H "Authorization: Bearer $TOKEN" > me.yaml
brench run -f me.yaml -d 1m
```

`--print-config` prints the YAML instead of running, with the run flags you gave and brench's defaults filled in. Secrets never appear in it unless you add `--show-secrets`: they become `${env:NAME}` placeholders (see [Secrets and placeholders](#secrets-and-placeholders)).

```yaml
# Generated by brench curl.
# Run it: brench run -f FILE (flags such as -c, -d and --rate override the file).
# Set these environment variables first: TOKEN.
url: https://api.example.com/me
method: GET
headers:
  Authorization: Bearer ${env:TOKEN}
workers: 20
requestsPerSecond: 100
durationSeconds: 10
timeoutSeconds: 10
```

When brench curl runs the request itself, it sends the real values. The report strips secret headers and bodies as it does for every run.

## brench import har

Record the flow in the browser (DevTools, Network tab, "Save all as HAR"), then:

```bash
brench import har checkout.har --include-host api.example.com -o checkout.yaml
brench run -f checkout.yaml -c 20 -d 1m
```

The result is a [sequence scenario](config.md#scenarios): each iteration replays the requests in the order the browser sent them. The pause between one request finishing and the next starting becomes that step's `thinkTimeMs` (at most 60 s, the scenario limit), so each worker behaves like one user clicking through the flow. `--no-think-time` drops the pauses.

What is left out, so the config is the API traffic and not the page load:

- **Static files**, on by default: images, CSS, scripts, fonts and media, by the browser's resource type, the response MIME type or the file extension. `--exclude-static=false` keeps them.
- **Other hosts** with `--include-host H` (repeat it or write `a,b`). A host also matches its subdomains: `--include-host example.com` keeps `api.example.com`.
- **CORS preflights** (`OPTIONS` with `Access-Control-Request-Method`): the browser sends them, a load generator does not need to.
- **Repeats**: an identical request (method, URL and body) is kept once. `--no-dedupe` keeps every copy.
- **Browser-only headers**: HTTP/2 pseudo-headers, `Host`, `Content-Length`, `Connection`, `sec-ch-*`, `sec-fetch-*`, `priority`, `upgrade-insecure-requests`. `--keep-browser-headers` keeps the `sec-*` ones.
- `data:` and `blob:` URLs, methods brench does not send, and bodies over 1 MiB are skipped and listed on stderr.

`--weighted` makes a [weighted scenario](config.md#weighted-mix) instead: each distinct request once, weighted by how often the browser made it. Use it for a traffic mix rather than a user journey.

### Redirects

A browser records a redirect as two entries: the `3xx` and the request it made to follow it. brench follows redirects itself (up to two hops per request), so replaying both would send the follow-up twice per iteration and split one page load over two steps. The import folds them into one step, named after the request with where it ended: `GET /welcome -> /home`. That step's latency, status codes and failures are those of the whole exchange, redirect included, and its status is the final response's (`200`, not `303`). stderr notes each folded redirect:

```
note: folded 1 recorded redirect(s) into the step that the redirect answered, which follows it on replay (--keep-redirects keeps them as separate steps): GET /welcome -> GET /home
```

An entry is folded only when it is the request that redirect makes: `303`, and `301`/`302` after anything but `GET` or `HEAD`, are followed with `GET` and no body; `307`/`308` keep the method and body; the URL is the `Location` resolved against the request URL (query included, fragment ignored); it comes within the next ten entries. A `301` after a `PUT` that the browser followed with `PUT` stays two steps, since brench would follow it with `GET`. A third hop in a chain stays a step of its own, as brench stops following there. Values the follow-up's response produced are extracted by the folded step, which sees the final response; cookies the `3xx` set still reach the [cookie jar](config.md#cookies). Values only in the `3xx` response itself (a token in its `Location` that a later request sends) are not extracted, since the step never sees that response: use `--keep-redirects` for such a flow.

`--keep-redirects` keeps every recorded request as a step, as before: the follow-up runs both inside the `3xx` step and as its own step.

A scenario holds at most 20 steps. If more requests are left, the first 20 are kept and the rest are listed; narrow the import with `--include-host`, or set a lower `--max-steps`.

HAR files hold your cookies and tokens. brench replaces them with placeholders, but delete the HAR when you are done and never commit it.

### Correlation: tokens, ids and cookies

A recorded session is full of values the server made for that one session: a CSRF token in the login form, the access token the login returned, the id of the item the flow created, the session cookie. Replayed as recorded, they are stale and the server answers 401, 403 or 404. So `brench import har` correlates them, on by default:

1. It collects the values each response handed out: JSON body fields (into arrays too), headers such as `Location`, cookies from `Set-Cookie`, and HTML hidden inputs and `<meta name="csrf-token">` tags.
2. It looks for each value in the later requests: URL path and query, headers (including `Authorization: Bearer ...`), cookies, JSON and form bodies.
3. For every match it adds an [`extract`](config.md#step-fields) rule to the step whose response produced the value, the most specific kind it can (a JSON path, else a header, a cookie, then a regex), and replaces the later occurrences with `{{.Vars.<name>}}`. When the value appears in more than one response, the latest one before the request wins.
4. Cookies the recorded responses set, redirects included, are left to a [cookie jar](config.md#cookies) (`cookies: true`): they are taken out of the recorded `Cookie` headers, and each virtual user gets its own jar, emptied every iteration. A cookie set on a `3xx` that brench follows reaches the jar too.

Every correlation is listed on stderr and in the comment at the top of the file. For a login form, a token login and a created item:

```text
correlated csrf_token = regex:name="csrf_token"[^>]*?value="([^"]*)" of step 1 -> step 2 body, step 3 header X-Csrf-Token
correlated access_token = access_token of step 2 -> step 3 header Authorization, step 4 header Authorization
correlated user_id = user.id of step 2 -> step 4 URL
correlated location = header:Location of step 3 -> step 4 URL
correlated cookie sid: set by step 2, sent back by the cookie jar (step 3, step 4)
```

```yaml
scenario:
  mode: sequence
  cookies: true
  steps:
    - name: GET /login
      url: https://app.example.com/login
      extract:
        csrf_token: regex:name="csrf_token"[^>]*?value="([^"]*)"
    - name: POST /login
      method: POST
      url: https://app.example.com/login
      body: csrf_token={{.Vars.csrf_token}}&password=${env:PASSWORD}&username=demo
      extract:
        access_token: access_token
        user_id: user.id
    - name: POST /api/items
      method: POST
      url: https://app.example.com/api/items
      headers:
        Authorization: Bearer {{.Vars.access_token}}
        X-Csrf-Token: '{{.Vars.csrf_token}}'
      body: '{"name":"demo item"}'
      extract:
        location: header:Location
    - name: GET /{location}
      url: https://app.example.com/{{slice .Vars.location 1}}
      headers:
        Authorization: Bearer {{.Vars.access_token}}
```

The password the browser typed is still a secret (`${env:PASSWORD}`); chained values are not, so they need no environment variable.

To avoid false links, values shorter than 6 characters, booleans, numbers that look like timestamps, dates, fractions, text with spaces, and words without a digit under 16 characters (`Bearer`, `active`) are never chained, nor is anything the client sent before the server echoed it back. A value is only replaced where it stands on its own: `it-42` inside `it-421` is left alone. The host must stay fixed, so a full URL is never put into a step's URL whole: a `Location: https://app.example.com/items/42` on the step's own scheme and host replaces only the path, `https://app.example.com/{{relpath .Vars.location}}`, and a URL on another host stays as recorded in the URL (headers such as `Referer` still get the whole value).

`--no-correlate` turns all of this off and replays every value as recorded (and no cookie jar).

Weighted mode (`--weighted`) correlates too, with the same `{{.Vars.<name>}}` references. Its steps are picked at random, so a step can be picked before the one that produces its value; such a step [waits](config.md#step-fields): a step that is ready runs in its place, and the early pick is counted in the step's `skipped` column (terminal, Markdown) and `steps[].skipped` (JSON), not as a failure. A step that sends back a cookie another step set gets `needsCookies` and waits for the cookie the same way. Extracted values and the cookie jar live as long as the virtual user, so a value is the one its producing step last returned to that user. What can still fail when a step is picked: values a step uses up, such as a CSRF token the login spends or an item a `DELETE` removed, are stale until their producer runs again. Use sequence mode to replay a session in order. (Configs imported before this change hold ``{{(or .Vars.x `recorded`)}}`` fallbacks; a use inside `or` does not wait, so they behave as they did.)

To check a session end to end, `scripts/sessionapp` is a small stateful app (CSRF form, token login, session cookies, created ids behind an absolute `Location`, a cookie set on a `303` the client follows) that can also record a session of itself: `go run ./scripts/sessionapp -record session.har`. Its tests import a fresh recording and replay it on both HTTP clients (`BRENCH_HTTP_CLIENT` unset and `nethttp`): in sequence mode every step is answered 2xx and the folded `GET /welcome -> /home` step reaches `/home` once per iteration (twice with `--keep-redirects`); in weighted mode every step succeeds at least once, no step that sends the bearer token is answered 401, and the early picks are counted as skipped.

## brench import openapi

```bash
brench import openapi openapi.yaml --base-url https://staging.example.com -o api.yaml
brench import openapi https://api.example.com/openapi.yaml -o api.yaml
brench run -f api.yaml -c 20 -d 30s
```

OpenAPI 3.0 and 3.1 and Swagger 2.0, in YAML or JSON, from a file or an `http(s)` URL.

- **A spec from a URL** is fetched with the same safety rules as a run: private and loopback addresses are refused, also after redirects and DNS, unless `--allow-private`; 10 s timeout; at most 4 MiB. Relative `$ref`s resolve against the URL, and those on the spec's own scheme and host are fetched without `--allow-remote-refs`; a `$ref` to another host still needs it. A relative server URL (`servers: [{url: /v1}]`, or a Swagger 2.0 spec without `host`) is resolved against the spec's URL. Only the command line fetches specs: `brench serve` and `brench mcp` have no import.

- **`$ref`s**: local ones (`#/components/...`, `#/definitions/...`) and ones to other files (`schemas/pet.yaml#/Pet`, `../common.yaml`), resolved relative to the file that holds them, with JSON pointers. Recursive schemas are fine: generation stops where a schema contains itself. `$ref`s to `http(s)` URLs are not fetched unless you pass `--allow-remote-refs`; then they are fetched with the same safety rules as a run (private and loopback addresses refused, also after redirects and DNS, unless `--allow-private`; 10 s timeout; 4 MiB per document; at most 50 documents).
- **Swagger 2.0** is converted as it is read: `schemes` (https preferred; without it the scheme the spec was fetched with, https for a file), `host` and `basePath` give the target; `body` parameters become the request body and `formData` ones a form body (`multipart/form-data` when one is a `file`, else `consumes`, else urlencoded); query, path and header parameters keep their `type`, `format`, `enum` and bounds, `collectionFormat` csv (the default) gives `a,b`; `consumes` picks the body type and `produces` the `Accept` header (JSON when listed); `securityDefinitions` work like OpenAPI 3 security schemes.

- **One weighted step per GET operation**, named by `operationId`, in the order of the spec. `--methods GET,POST,PUT` adds others. Every step has weight 1; edit the weights to match your traffic.
- **Target**: `servers[0]`, with server variables set to their defaults, or `--base-url`. A relative server URL such as `/v1` needs `--base-url`, unless the spec came from a URL.
- **Parameters**: path parameters and required query and header parameters are filled from, in order: `--param name=value`, the parameter's `example` or first `examples` value, the schema's `example`, `default`, first `examples` value, then first `enum` value. Optional parameters are left out unless you pass `--param` for them. Array examples become repeated query parameters (`fields=a&fields=b`).
- **Generated values**: a parameter or body with no example, default or enum gets a value generated from its schema: strings by `format` (`uuid`, `date-time`, `date`, `time`, `email`, `uri`, `hostname`, `ipv4` and `ipv6` from the documentation ranges, `byte`, `binary`), integers and numbers inside `minimum`/`maximum` (both forms of `exclusiveMinimum`/`exclusiveMaximum`) and on `multipleOf`, `minLength`/`maxLength`, `pattern` (a string that matches it: character classes, groups, alternation and repeats, as in `^[A-Z]{2}-\d{4}$`; a pattern brench cannot read, with lookarounds or backreferences, gets an ordinary value and a note saying so), `minItems`/`maxItems` and `uniqueItems` (distinct items; a note when the item schema allows too few), a random `enum` member, `const`, `allOf` merged, the first `oneOf`/`anyOf` that works, 3.1 type lists such as `[string, "null"]`. Objects get every property except `readOnly` ones that are not required. The values are random but reproducible: the same `--seed N` (default 0) gives the same config, and the import says how many values were generated. `--no-generate` never invents values and skips such operations instead, as before.
- **Bodies** for non-GET operations come from the request body's `example` or first `examples` value, the schema's `example`, or a generated value. The media type is picked in this order: `application/json`, other JSON types, `application/x-www-form-urlencoded` (fields in schema order, arrays repeated, objects as JSON), `multipart/form-data` (a part per property; `format: binary` or `contentMediaType` properties become file parts, `encoding.<name>.contentType` sets a part's type), XML (`application/xml`, `text/xml`, `+xml`: an example written as XML is sent as it is, otherwise the value is written from the schema: the root element is named by `xml.name` or the component's name, properties become elements, `xml.attribute` makes an attribute, arrays repeat their items, inside a wrapper with `xml.wrapped`, and `xml.prefix`/`xml.namespace` are kept), then text.
- **Auth**: the operation's (or the spec's) first security requirement becomes a placeholder: HTTP bearer, OAuth 2 and OpenID Connect give `Authorization: Bearer ${env:TOKEN}`, HTTP basic gives `Authorization: Basic ${env:BASIC_AUTH}`, and an API key becomes a header, query parameter or cookie named as in the spec, such as `X-API-Key: ${env:X_API_KEY}`.

An operation that cannot be filled in (with `--no-generate`, a path parameter with no example; or a body whose schema gives nothing to generate) is skipped and listed on stderr with the `--param` to add:

```text
skipped GET /owners/{ownerId}/pets: path parameter {ownerId} has no example or default: pass --param ownerId=VALUE
```

## Secrets and placeholders

Imported configs are meant to be saved and shared, so secret values are replaced with `${env:NAME}` placeholders:

| Where | Replaced | Example |
|---|---|---|
| Headers | `Authorization`, `Proxy-Authorization`, `Cookie`, and names containing token, secret, key, password, auth, session, csrf or xsrf | `Authorization: Bearer ${env:TOKEN}`, `X-Api-Key: ${env:X_API_KEY}` |
| Query strings | parameters such as `token`, `access_token`, `api_key`, `key`, `signature`, `password` | `?api_key=${env:API_KEY}` |
| JSON and form bodies | fields such as `password`, `token`, `client_secret`, `api_key` | `{"password":"${env:PASSWORD}"}` |

The same value gets the same variable everywhere; two different tokens get `TOKEN` and `TOKEN_2`. The command lists the variables to set, and so does the comment at the top of the file. `--show-secrets` keeps the real values instead.

brench fills placeholders in when it loads a config file (`brench run -f`, `gate`, `vs` and `run --agents`, which load files the same way), in `url`, `headers` and `body` at the top level and in every scenario step:

```bash
export TOKEN=...            # PowerShell: $env:TOKEN = "..."
brench run -f checkout.yaml
```

A placeholder whose variable is unset or empty stops the run with exit code 2 before any request is sent. `$${env:NAME}` is written out as the literal text `${env:NAME}`; imports escape text that already looks like a placeholder this way. Placeholders work in any config file, not just imported ones.

### brench serve and brench mcp

Configs sent to the `brench serve` API or to `brench mcp` tools come from a caller, perhaps remote, so placeholders are sent as written unless the operator opts in, and then only for named variables:

```bash
brench serve --expand-env --env-allow TOKEN,API_KEY
brench mcp --expand-env --env-allow TOKEN
```

With both flags, `POST /api/tests` and the `run_benchmark` tool fill `${env:NAME}` in `url`, `headers` and `body` (top level and every step), and `POST /api/tests` also in `websocket.message` and `grpc.data` (MCP tools take HTTP configs only), for the listed names only. The same rule covers the headers of `POST /api/grpc/methods` (gRPC discovery). Any other name is refused with HTTP 400 (or a tool error) naming the variable, and its value is never read; an allowed variable that is unset or empty is refused too. The values reach the engine only: API responses, stored history, HTML reports and tool results show the placeholders. Comparisons (`POST /api/compare`, `compare_targets`) are not expanded: a placeholder in one is refused while expansion is on. `--expand-env` without `--env-allow` is a usage error. Prefer headers for secrets: a value in a URL can still appear in an error message the target's network stack returns.

## See also

- [Config files](config.md): every field, scenarios, extract, cookies and templates, to chain a login token into later steps by hand.
- [CLI reference](cli.md#brench-curl): the flags in one place.
