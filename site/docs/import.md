# Import from curl, HAR, OpenAPI, .http, Postman, Bruno and MCP servers

Start from what you already have: a curl command, a browser recording, an API spec, the requests you already keep next to your code, or an MCP server. brench turns each into a run, or into a config file you can keep and edit.

| You have | Command | You get |
|---|---|---|
| A curl command | `brench curl [run flags] -- curl …` | A benchmark of that request, or its config with `--print-config` |
| A HAR file from the browser | `brench import har session.har` | A scenario config: the requests in order, with the pauses the browser made |
| An OpenAPI 3.0/3.1 or Swagger 2.0 spec | `brench import openapi openapi.yaml` | A weighted scenario: one step per operation it can fill in |
| A `.http` / `.rest` file (VS Code REST Client, JetBrains HTTP Client) | `brench import http api.http --env dev` | A sequence scenario in file order (a plain config for one request) |
| A Postman collection v2.1 (and environment) | `brench import postman shop.json -e staging.json` | A sequence scenario, folders in order |
| A Bruno collection folder | `brench import bruno ./notes-api --env local` | A sequence scenario, by `seq` |
| A one-off request in httpie / xh style | `brench run POST :8080/users name=ada` | A run (see [request items](https://samanx10.github.io/brench/docs/cli.md#request-items-httpie-style)) |
| An MCP server (Streamable HTTP) | `brench import mcp https://host/mcp` | A weighted scenario: a session per virtual user, then one `tools/call` step per tool |

Only benchmark systems you own or may test. The usual [safety rules](https://samanx10.github.io/brench/docs/faq.md) apply: private and loopback targets need `--allow-private`.

## brench curl

```bash
brench curl -c 50 -d 30s -- curl -X POST https://api.example.com/items \
  -H 'Content-Type: application/json' -d '{"name":"widget"}'
```

brench flags (`-c`, `-d`, `--rate`, `--json`, `--share-dir`, `--agents` and every other [run flag](https://samanx10.github.io/brench/docs/cli.md#brench-run)) go before `--`. Everything after `--` is the curl command, with or without the word `curl`. curl's `-d` is data and brench's `-d` is duration, so the `--` matters. Without `--`, brench splits at the word `curl` if there is one, otherwise it reads every argument as curl's:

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

`-F name=value` adds a field, `-F name=@file` uploads a file (its name is the file name, its type guessed from the extension as curl does), `-F name=<file` sends a file's content as a plain field, and `;type=` and `;filename=` override the part's type and file name (`;type=text/plain;charset=utf-8` is one type; a file name with `;` or `,` is quoted, `-F 'f=@"a;b.txt"'`, as in curl). An uploaded file's bytes are sent as they are: a `{{` in them is not a template. `--form-string name=value` takes the value literally (no `@`, `<` or `;`). brench's engine sends a fixed body, so the form is built once: a `multipart/form-data` body with a boundary derived from the content (the same command gives the same config) and the matching `Content-Type`. A `-H 'Content-Type: multipart/mixed'` keeps its subtype and gets the boundary added. `-F` with `-d`/`--json` or `-G` is an error, as in curl. The file is read when you run the command; `--print-config` writes it into the YAML body, so use it for text files, not large binaries.

```bash
brench curl -c 10 -d 20s -- curl -F 'meta={"kind":"avatar"};type=application/json' -F 'file=@me.png' https://api.example.com/upload
```

### URL globbing

`[1-10]`, `[001-100]` (zero padded), `[a-z]`, `[0-100:10]` (step) and `{one,two}` expand as curl expands them, the rightmost pattern fastest. Each URL becomes a step of a [weighted scenario](https://samanx10.github.io/brench/docs/config.md#weighted-mix) with weight 1, so the load is spread evenly over them; steps are named by method and path, such as `GET /items/3`. A scenario holds at most 20 steps, so a glob that expands to more is an error. `-g`/`--globoff` sends brackets and braces as written; `\[` and `\{` are literal; `http://[::1]:8080/` (an IPv6 host) is left alone.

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

The result is a [sequence scenario](https://samanx10.github.io/brench/docs/config.md#scenarios): each iteration replays the requests in the order the browser sent them. The pause between one request finishing and the next starting becomes that step's `thinkTimeMs` (at most 60 s, the scenario limit), so each worker behaves like one user clicking through the flow. `--no-think-time` drops the pauses.

What is left out, so the config is the API traffic and not the page load:

- **Static files**, on by default: images, CSS, scripts, fonts and media, by the browser's resource type, the response MIME type or the file extension. `--exclude-static=false` keeps them.
- **Other hosts** with `--include-host H` (repeat it or write `a,b`). A host also matches its subdomains: `--include-host example.com` keeps `api.example.com`.
- **CORS preflights** (`OPTIONS` with `Access-Control-Request-Method`, or Chrome's `preflight` resource type): the browser sends them, a load generator does not need to. `--keep-preflight` keeps them.
- **Requests that got no response**: status `0` in the HAR, which is how browsers record a request an extension blocked (`net::ERR_BLOCKED_BY_CLIENT`), one cancelled when the page moved on (`net::ERR_ABORTED`) or a network error. Their checks could only fail. `--keep-failed` keeps them.
- **Requests the server never saw**: answered from the browser's memory or disk cache (Chrome's `_fromCache`) or by the page's service worker (`_fetchedViaServiceWorker`; a request the worker sends on to the server is recorded as its own entry and kept). `--keep-cached` keeps them.
- **WebSockets** (`ws://`, `wss://` or a `101` upgrade): load test them with [`brench ws`](https://samanx10.github.io/brench/docs/websocket.md).
- **Repeats**: an identical request (method, URL and body) is kept once. `--no-dedupe` keeps every copy.
- **`br` and `zstd` in `Accept-Encoding`**, on steps that extract a value: browsers ask for `gzip, deflate, br, zstd`, and brench decodes only gzip and deflate bodies, so a server answering with `br` would leave nothing to extract. Those steps ask for `gzip, deflate`, with a note; other steps keep the recorded header.
- **Browser-only headers**: HTTP/2 pseudo-headers, `Host`, `Content-Length`, `Connection`, `sec-ch-*`, `sec-fetch-*`, `priority`, `upgrade-insecure-requests`. `--keep-browser-headers` keeps the `sec-*` ones.
- `data:` and `blob:` URLs, methods brench does not send, and bodies over 1 MiB are skipped. Everything in this list but static files, other hosts, repeats and headers is listed on stderr, one line per entry with the reason (`skipped GET https://.../collect: no response was recorded (status 0: ...: net::ERR_BLOCKED_BY_CLIENT; --keep-failed keeps it)`).

`--weighted` makes a [weighted scenario](https://samanx10.github.io/brench/docs/config.md#weighted-mix) instead: each distinct request once, weighted by how often the browser made it. Use it for a traffic mix rather than a user journey.

### Redirects

A browser records a redirect as two entries: the `3xx` and the request it made to follow it. brench follows redirects itself (up to two hops per request), so replaying both would send the follow-up twice per iteration and split one page load over two steps. The import folds them into one step, named after the request with where it ended: `GET /welcome -> /home`. That step's latency, status codes and failures are those of the whole exchange, redirect included, and its status is the final response's (`200`, not `303`). stderr notes each folded redirect:

```
note: folded 1 recorded redirect(s) into the step that the redirect answered, which follows it on replay (--keep-redirects keeps them as separate steps): GET /welcome -> GET /home
```

An entry is folded only when it is the request that redirect makes: `303`, and `301`/`302` after anything but `GET` or `HEAD`, are followed with `GET` and no body; `307`/`308` keep the method and body; the URL is the `Location` resolved against the request URL (query included, fragment ignored); it comes within the next ten entries. A `301` after a `PUT` that the browser followed with `PUT` stays two steps, since brench would follow it with `GET`. A third hop in a chain stays a step of its own, as brench stops following there. Values the follow-up's response produced are extracted by the folded step, which sees the final response; cookies the `3xx` set still reach the [cookie jar](https://samanx10.github.io/brench/docs/config.md#cookies). Values only in the `3xx` response itself (a token in its `Location` that a later request sends) are not extracted, since the step never sees that response: use `--keep-redirects` for such a flow.

`--keep-redirects` keeps every recorded request as a step, as before: the follow-up runs both inside the `3xx` step and as its own step.

A scenario holds at most 20 steps. If more requests are left, the first 20 are kept and the rest are listed; narrow the import with `--include-host`, or set a lower `--max-steps`.

HAR files hold your cookies and tokens. brench replaces them with placeholders, but delete the HAR when you are done and never commit it.

### Correlation: tokens, ids and cookies

A recorded session is full of values the server made for that one session: a CSRF token in the login form, the access token the login returned, the id of the item the flow created, the session cookie. Replayed as recorded, they are stale and the server answers 401, 403 or 404. So `brench import har` correlates them, on by default:

1. It collects the values each response handed out: JSON body fields (into arrays too), headers such as `Location`, cookies from `Set-Cookie`, and HTML hidden inputs and `<meta name="csrf-token">` tags.
2. It looks for each value in the later requests: URL path and query, headers (including `Authorization: Bearer ...`), cookies, JSON and form bodies.
3. For every match it adds an [`extract`](https://samanx10.github.io/brench/docs/config.md#step-fields) rule to the step whose response produced the value, the most specific kind it can (a JSON path, else a header, a cookie, then a regex), and replaces the later occurrences with `{{.Vars.<name>}}`. When the value appears in more than one response, the latest one before the request wins.
4. Cookies the recorded responses set, redirects included, are left to a [cookie jar](https://samanx10.github.io/brench/docs/config.md#cookies) (`cookies: true`): they are taken out of the recorded `Cookie` headers, and each virtual user gets its own jar, emptied every iteration. A cookie set on a `3xx` that brench follows reaches the jar too.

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

### Status checks and the summary

Every step also gets a [check](https://samanx10.github.io/brench/docs/config.md#checks) for the status the recording got (for a folded redirect, the final status): `check: [{status: "201"}]`. Correlation is a guess until a replay proves it, and a check that fails says which step drifted from the recording (a 401 where the browser got 200 means a token was not chained). Checks do not fail requests; read them in the checks table, or gate on them with `--slo 'checks>99%'`. `--no-checks` leaves them out.

After the correlated lines, the import sums up and points at values it could not chain:

```text
summary: 4 values chained from 3 responses, 2 cookies in the cookie jar, 6 of 6 steps check the recorded status (--no-checks leaves them out); try it once with brench run -f FILE -n 1 -c 1 and read the checks
suggestion: step 4 (GET /orders/3f2b...) sends 3f2b9c1e-8d4... as recorded: it looks made by the server, but no recorded response holds it. If it changes per session, add an extract rule to the step whose response returns it and use {{.Vars.NAME}} here, or take it from a --data column
```

A suggestion is a value in a URL path or query that looks made by a server for one session (a UUID, a long hex id, a long token) that no recorded response contained, for example because the response that created it was filtered out by `--include-host` or was not in the recording. Up to five are listed.

Weighted mode (`--weighted`) correlates too, with the same `{{.Vars.<name>}}` references. Its steps are picked at random, so a step can be picked before the one that produces its value; such a step [waits](https://samanx10.github.io/brench/docs/config.md#step-fields): a step that is ready runs in its place, and the early pick is counted in the step's `skipped` column (terminal, Markdown) and `steps[].skipped` (JSON), not as a failure. A step that sends back a cookie another step set gets `needsCookies` and waits for the cookie the same way. Extracted values and the cookie jar live as long as the virtual user, so a value is the one its producing step last returned to that user. What can still fail when a step is picked: values a step uses up, such as a CSRF token the login spends or an item a `DELETE` removed, are stale until their producer runs again. Use sequence mode to replay a session in order. (Configs imported before this change hold ``{{(or .Vars.x `recorded`)}}`` fallbacks; a use inside `or` does not wait, so they behave as they did.)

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
- **Swagger 2.0** is converted as it is read: `schemes` (https preferred; without it the scheme the spec was fetched with, https for a file), `host` and `basePath` give the target; `body` parameters become the request body and `formData` ones a form body (`multipart/form-data` when one is a `file`, else `consumes`, else urlencoded); query, path and header parameters keep their `type`, `format`, `enum` and bounds, `collectionFormat` csv (the default) gives `a,b`, `ssv` `a%20b`, `pipes` `a|b` and `multi` `x=a&x=b`; `consumes` picks the body type and `produces` the `Accept` header (JSON when listed); `securityDefinitions` work like OpenAPI 3 security schemes.

- **One weighted step per GET operation**, named by `operationId`, in the order of the spec. `--methods GET,POST,PUT` adds others. Every step has weight 1; edit the weights to match your traffic.
- **Target**: `servers[0]`, with server variables set to their defaults, or `--base-url`. A relative server URL such as `/v1` needs `--base-url`, unless the spec came from a URL.
- **Parameters**: path parameters and required query and header parameters are filled from, in order: `--param name=value`, the parameter's `example` or first `examples` value, the schema's `example`, `default`, first `examples` value, then first `enum` value. Optional parameters are left out unless you pass `--param` for them. Array examples become repeated query parameters (`fields=a&fields=b`), or one with `explode: false`, its delimiter written as it is and each value escaped: `fields=a,b` (`pipeDelimited` `a|b`, `spaceDelimited` `a%20b`); a path array is `3,4`. An object value is written in the parameter's `style`, as the OpenAPI specification shows it for `{"min": 5, "max": 9}`: a query parameter `min=5&max=9` (form, the default), `deep=min,5,max,9` (`explode: false`) or `deep[min]=5&deep[max]=9` (`deepObject`); a path or header parameter `min,5,max,9` (`explode: true`: `min=5,max=9`); a cookie `deep=min,5,max,9`. A parameter described by `content` (a media type) is sent as JSON.
- **Generated values**: a parameter or body with no example, default or enum gets a value generated from its schema: strings by `format` (`uuid`, `date-time`, `date`, `time`, `email`, `uri`, `hostname`, `ipv4` and `ipv6` from the documentation ranges, `byte`, `binary`), integers and numbers inside `minimum`/`maximum` (both forms of `exclusiveMinimum`/`exclusiveMaximum`) and on `multipleOf`, `minLength`/`maxLength`, `pattern` (a string that matches it: character classes, groups, alternation and repeats, as in `^[A-Z]{2}-\d{4}$`; a pattern brench cannot read, with lookarounds or backreferences, gets an ordinary value and a note saying so), `minItems`/`maxItems` and `uniqueItems` (distinct items; a note when the item schema allows too few), a random `enum` member, `const`, `allOf` merged, the first `oneOf`/`anyOf` that works, with its `discriminator` property set to the type's mapping key or schema name (`"petType":"Cat"`; also for a schema that inherits a discriminator through `allOf`), 3.1 type lists such as `[string, "null"]`. Objects get every property except `readOnly` ones (required or not: that applies to responses). The values are random but reproducible: the same `--seed N` (default 0) gives the same config, and the import says how many values were generated. `--no-generate` never invents values and skips such operations instead, as before.
- **Bodies** for non-GET operations come from the request body's `example` or first `examples` value, the schema's `example`, or a generated value. The media type is picked in this order: `application/json`, other JSON types, `application/x-www-form-urlencoded` (fields in schema order, arrays repeated, objects as JSON), `multipart/form-data` (a part per property; `format: binary` or `contentMediaType` properties become file parts, `encoding.<name>.contentType` sets a part's type), XML (`application/xml`, `text/xml`, `+xml`: an example written as XML is sent as it is, otherwise the value is written from the schema: the root element is named by `xml.name` or the component's name, properties become elements, `xml.attribute` makes an attribute, arrays repeat their items, inside a wrapper with `xml.wrapped`, and `xml.prefix`/`xml.namespace` are kept), then text.
- **Auth**: the operation's (or the spec's) first security requirement becomes a placeholder: HTTP bearer, OAuth 2 and OpenID Connect give `Authorization: Bearer ${env:TOKEN}`, HTTP basic gives `Authorization: Basic ${env:BASIC_AUTH}`, and an API key becomes a header, query parameter or cookie named as in the spec, such as `X-API-Key: ${env:X_API_KEY}`.

An operation that cannot be filled in (with `--no-generate`, a path parameter with no example; or a body whose schema gives nothing to generate) is skipped and listed on stderr with the `--param` to add:

```text
skipped GET /owners/{ownerId}/pets: path parameter {ownerId} has no example or default: pass --param ownerId=VALUE
```

## brench import http

VS Code REST Client and JetBrains HTTP Client files (`.http`, `.rest`) are often already in the repository. Import one and run it:

```bash
brench import http api.http --env dev -o api.yaml
brench run -f api.yaml -c 20 -d 30s
```

```http
@contentType = application/json

### Log in
# @name login
POST {{baseUrl}}/login
Content-Type: {{contentType}}

{"username": "{{user}}", "password": "{{password}}"}

> {%
  client.global.set("auth_token", response.body.token);
%}

### Create an item
POST {{baseUrl}}/items
Authorization: Bearer {{auth_token}}
X-Request-Id: {{$guid}}

{"name": "widget"}

### Read it back
GET {{baseUrl}}/items/{{login.response.body.$.user.id}}
```

What is read:

| In the file | In the config |
|---|---|
| `###` separators (the text after `###` names the step), `# @name x` / `// @name x` | One step per request, in order. `--weighted` makes a mix with weight 1 each. One request gives a plain run config. |
| `METHOD URL [HTTP/1.1]`, a URL alone (GET), `?a=1` / `&b=2` on indented lines below it, headers, a blank line, then the body | The step's method, URL, headers and body. No scheme means `http://`; a path-only URL takes its host from a `Host:` header. |
| `@name = value` file variables, `{{name}}` | Filled in when you import (file variables beat the environment). |
| `http-client.env.json`, `http-client.private.env.json` next to the file, REST Client's `rest-client.environmentVariables` in `.vscode/settings.json` (this folder or up to four parents), `$shared` | `--env NAME` picks one; `--env-file` and `--private-env-file` name other files. **Private values are never written out**, even with `--show-secrets`: they become `${env:NAME}` placeholders to set before the run. |
| `client.global.set("x", response.body.a.b)` or `response.headers.valueOf("X")` in a `> {% %}` handler, REST Client `{{login.response.body.$.a.b}}` / `{{login.response.headers.X}}` | An [`extract`](https://samanx10.github.io/brench/docs/config.md#step-fields) rule on that step and `{{.Vars.x}}` in later ones (listed as `chained ...`). |
| `client.assert(response.status === 201)`, `client.assert(response.body.state === "ok")`, `client.assert(response.headers.valueOf("X") === "v")`, also `>`, `>=`, `<`, `<=` against a number | A [check](https://samanx10.github.io/brench/docs/config.md#checks) on the step (`status: 201`, `json: state` `equals: ok`, `header: X` `equals: v`, `gt` ...), named after its `client.test("...")`. |
| `{{$guid}}`, `{{$uuid}}`, `{{$random.uuid}}`, `{{$randomInt 1 10}}`, `{{$random.integer(1, 10)}}`, `{{$random.alphanumeric(8)}}`, `{{$random.email}}`, `{{$random.hexadecimal(8)}}`, `{{$random.name.firstName}}` ... | `{{uuid}}`, `{{randInt 1 10}}`, `{{randString 8}}`, `{{fake "email"}}`, `{{randHex 8}}`, `{{fake "firstName"}}` ...: random per request. The full list is in [Dynamic and fake variables](#dynamic-and-fake-variables). |
| `{{$timestamp}}`, `{{$timestamp -3 h}}` (REST Client offset: `w`, `d`, `h`, `m`, `s`, `ms`), `{{$isoTimestamp}}`, `{{$datetime iso8601}}`, `{{$datetime rfc1123 1 d}}`, `{{$datetime "DD-MM-YYYY"}}`, `{{$localDatetime iso8601}}` | `{{timestamp}}`, `{{timestamp "-3h"}}`, `{{now "iso8601"}}`, `{{now "rfc1123" "1d"}}`, `{{now "02-01-2006"}}`, `{{localNow "rfc3339"}}`: the [time functions](https://samanx10.github.io/brench/docs/config.md#templates), filled in per request. A month or year offset (no fixed length) or a format token Go has no layout for skips the request with the reason. |
| `{{$processEnv NAME}}`, `{{$env.NAME}}` | `${env:NAME}`, filled in from the environment when the config loads. |
| `{{$dotenv NAME}}` (REST Client) | `${env:NAME}` as well: brench never reads a `.env` file on its own, so set `NAME` or run with `--env-file .env`. |
| `< ./body.json` (sent as it is), `<@ ./body.json` (variables filled in) | The file's content as the body, relative to the `.http` file, up to 1 MiB. |
| A `multipart/form-data` body (the `Content-Type` header with its boundary, then the parts) whose parts include `< ./file` or `<@ ./file` | The parts as written with CRLF line endings, as both clients send them; each `< file` line becomes the file's bytes (as they are; `<@` fills in its variables), up to 1 MiB per file. The files are read when you import, so the config holds their content. |
| `Authorization: Basic user:password` or `Basic user password` | Encoded to base64 as both clients do (already-encoded values stay). From variables that are placeholders or chained values: `Basic ${env:BASIC_AUTH}`, with a note to set it to base64 of `user:password`. |
| `GRAPHQL` requests, `X-Request-Type: GraphQL` | A `POST` with `{"query": ..., "variables": ...}`. |

What is not imported, and said so: the rest of a JavaScript response handler (`not imported: request 2 (login): the response handler is JavaScript; ...`), handler scripts in files (`> ./check.js`), pre-request scripts (`< {% %}`), `< file` lines in a body that is not multipart, `WEBSOCKET` and `GRPC` requests (use [brench ws](https://samanx10.github.io/brench/docs/websocket.md) or [brench grpc](https://samanx10.github.io/brench/docs/grpc.md)), and dynamic variables brench has no template for, such as `{{$aadToken}}` or `{{$random.beer.name}}` (that request is skipped with the reason; use a fixed value or a [`--data`](https://samanx10.github.io/brench/docs/config.md#test-data) column). Request settings such as `# @no-redirect` are ignored with a note.

**Hosts stay literal.** The scheme, host and port must be known when you import: brench checks the target before a run, so a host can never come from a template or an `${env:}` placeholder. A request whose `{{baseUrl}}` has no value is skipped, and the message names the environments to pick from:

```text
skipped request 1 (Health): the scheme and host must be written out (brench checks the target before a run), but here they come from {{baseUrl}}, which has no value: pick an environment with --env (environments: dev, staging)
```

A variable without a value after the host (a path segment, a header, the body) becomes an `${env:NAME}` placeholder, with a note. Secret-looking values written in the file (an `Authorization` header, a `password` field, a variable named `apiKey`) become placeholders too, unless you pass `--show-secrets`. When a target is `localhost` or a private address, the suggested command adds `--allow-private`.

## brench import postman

Export the collection (Collection v2.1) and, if you use one, the environment, then:

```bash
brench import postman shop.postman_collection.json -e staging.postman_environment.json -o shop.yaml
brench import postman shop.postman_collection.json -e staging.json --folder Products   # one folder
```

- **Order and names.** Requests run in the collection's order, folders included; a step is named `Folder / Request`. `--folder NAME` (or `Users/Admin`) keeps one folder.
- **Variables.** Collection variables, then the environment's (which win). Environment values of type `secret` are never written out: they become `${env:NAME}`. Variables with secret-looking names (`token`, `password`, `apiKey` ...) become placeholders unless `--show-secrets`. Path variables (`/users/:id`) are filled in; disabled headers, query parameters and form fields are left out. Dynamic variables: all of Postman's documented ones, `{{$guid}}`, `{{$randomInt}}` (0 to 1000), `{{$timestamp}}` (`{{timestamp}}`), `{{$isoTimestamp}}` (`{{now "iso8601"}}`) and the faker ones such as `{{$randomEmail}}` (`{{fake "email"}}`), each new per request (the list is in [Dynamic and fake variables](#dynamic-and-fake-variables)); one Postman does not document skips the request with the reason.
- **Auth**, inherited from folders and the collection unless a request sets its own: bearer gives `Authorization: Bearer ...`, basic `Authorization: Basic ...` (from variables: `Basic ${env:BASIC_AUTH}`, which you set to base64 of `user:password`), API key a header or a query parameter, OAuth 2.0 the saved access token where Postman puts it (`Authorization` with the header prefix, `Bearer` by default, or `access_token` in the query; brench does not fetch or refresh tokens). Other types (AWS signature, digest, Hawk, NTLM ...) are listed as not imported.
- **Bodies**: raw (when the request has no `Content-Type`, the one of the body's language, as Postman sends it: JSON `application/json`, XML `application/xml`, Text `text/plain`, HTML `text/html`, JavaScript `application/javascript`; a body that looks like JSON gets `application/json`), `x-www-form-urlencoded` (values query-escaped), form-data (a multipart body; text values may hold variables, filled in per request; a file part's `src` is read relative to the collection file, up to 1 MiB, and sent empty with a note when it is not there), GraphQL. A binary file body is skipped.
- **Test scripts.** `pm.environment.set("token", pm.response.json().access_token)` (also `pm.collectionVariables`, `pm.globals`, `pm.variables`, a `var data = pm.response.json()` or `JSON.parse(responseBody)` alias and `pm.response.headers.get("X")`) becomes an extract and `{{.Vars.token}}` in later steps. Assertions become [checks](https://samanx10.github.io/brench/docs/config.md#checks), named after their `pm.test("...")` (or `tests["..."]`):

  | In the script | Check |
  |---|---|
  | `pm.response.to.have.status(201)`, `pm.expect(pm.response.code).to.eql(201)`, `.to.be.oneOf([200, 201])`, `pm.response.to.be.ok` / `.success` / `.created` / `.notFound` ..., `tests["..."] = responseCode.code === 200` | `status: 201`, `200,201`, `200`, `2xx` ... |
  | `pm.expect(data.user.name).to.eql("Ada")`, `.to.include("Ad")`, `.to.match(/re/)`, `.to.be.above(0)` / `.below` / `.at.least` / `.at.most`, `.to.exist`, `.to.be.undefined`, `pm.expect(data).to.have.property("id"[, value])`, `pm.response.to.have.jsonBody("a.b")`, `tests["..."] = data.name === "Ada"` | `json: user.name` with `equals`, `contains`, `matches`, `gt` / `lt` / `gte` / `lte`, `exists: true` / `false` |
  | `pm.response.to.have.header("X"[, "v"])`, `pm.expect(pm.response.headers.get("X")).to.include("json")`, `pm.response.to.be.json` | `header: X` (with `equals` / `contains`) |
  | `pm.expect(pm.response.text()).to.include("ok")` / `.not.include("error")`, `tests["..."] = responseBody.has("ok")` | `contains` / `notContains` |
  | `pm.expect(pm.response.responseTime).to.be.below(500)`, `tests["..."] = responseTime < 500` | `maxMs: 500` |

  What has no check (lengths, types, values from variables, deep object equality, `!==`, `postman.setNextRequest`, `console.log`) and every pre-request script is listed line by line, per request, as not imported:

```text
chained accessToken = access_token of step 1 -> step 2 header Authorization, step 3 header Authorization
not imported: Create user: 1 test script line was not imported (brench reads variables set from the response and pm.expect / pm.response.to checks on the status, a header, the body, a JSON value or the response time): pm.expect(jsonData.roles).to.have.lengthOf(2);
not imported: Create user: the pre-request script (1 line) was not imported; scripts do not run in brench: pm.collectionVariables.set("requestedAt", new Date().toISOString());
```

## brench import bruno

Point it at the collection folder (the one with `bruno.json`):

```bash
brench import bruno ./notes-api --env local -o notes.yaml
```

Requests in a folder run by their `seq`, then sub-folders (by their `folder.bru` `seq`, then name); `--folder users` keeps one. `--env NAME` reads `environments/NAME.bru`; names under `vars:secret` are never written out (Bruno keeps their values outside the file), so they become `${env:NAME}`. `{{process.env.NAME}}` becomes `${env:NAME}` (the collection's `.env` file is not read). Dynamic variables (`{{$randomEmail}}`, `{{$guid}}` ...) import as for Postman. Headers apply from `collection.bru`, then each `folder.bru` down to the request, then the request itself; a header set again lower down replaces the one above (a request's `Content-Type: text/plain` wins over the collection's). `auth: inherit` takes the auth of the nearest folder whose `folder.bru` has its own `auth` mode, else the collection's. A folder's `vars:pre-request` fill in the requests inside it (the request's own win). Bodies: `json`, `text`, `xml`, `form-urlencoded`, `multipart-form` and `graphql`; a `multipart-form` field `@file(files/logo.png)` is read relative to the collection folder (up to 1 MiB) and `@contentType(text/plain)` sets a part's type; the body is built when you import, with a boundary derived from its content. `params:query` and `params:path` are filled in, `~disabled` entries left out. `vars:post-response` (`token: res.body.token`, `sid: res.headers['x-session']`) and `bru.setVar("x", res.body.x)` in scripts become extracts. `assert` lines become [checks](https://samanx10.github.io/brench/docs/config.md#checks): `eq`, `gt`, `gte`, `lt`, `lte`, `contains`, `notContains`, `matches`, `startsWith`, `endsWith`, `isDefined` and `isUndefined` on `res.status` (also `in 200,201`), `res.body.PATH`, `res.headers.NAME` and `res.responseTime` (`lt`: `maxMs`); `expect(res.body.x).to.equal(1)` in `tests` as for Postman. Other assertions (`isArray`, `length`, `neq` ...) and scripts, collection- or folder-level too, are listed as not imported.

## brench import mcp

Load test a [Model Context Protocol](https://modelcontextprotocol.io) server that speaks the **Streamable HTTP** transport: the endpoint (usually `/mcp`) that takes JSON-RPC messages by `POST`. brench connects once as a client, asks the server for its tools and writes an ordinary brench config that calls them. The run itself is plain HTTP, with every brench flag, report and check.

```bash
brench import mcp https://mcp.example.com/mcp --bearer "$TOKEN" --args mcp-args.yaml -o mcp.yaml
brench run -f mcp.yaml -c 20 -d 60s
```

This is not `brench mcp`, which is brench's *own* MCP server for coding agents ([MCP and agents](https://samanx10.github.io/brench/docs/mcp.md)). `brench import mcp` points brench at *your* MCP server to measure it. A server that only speaks stdio cannot be load tested over HTTP; the older HTTP+SSE transport (a `GET /sse` stream plus a separate `POST` endpoint) is not supported either.

**At import**, brench sends `initialize` (asking for protocol `2025-06-18`, or `--protocol-version`), keeps the `Mcp-Session-Id` the server returns, sends `notifications/initialized`, then `tools/list`, following `nextCursor` (at most 100 pages and 1,000 tools), and finally ends the session with `DELETE`. Answers may be `application/json` or `text/event-stream` (SSE `data:` events; log and progress notifications before the answer are skipped). Each response is read up to 4 MiB with a 10 s timeout. The address is checked like a run's: private and loopback addresses need `--allow-private`, also after redirects and DNS.

**The config** is a weighted scenario:

| Step | Runs | Sends |
|---|---|---|
| `initialize` | once per virtual user (`once: true`) | the same `initialize`; extracts `session: header:Mcp-Session-Id` when the server issued one at import |
| `notifications/initialized` | once per virtual user, after it | the notification, with `Mcp-Session-Id: {{.Vars.session}}` |
| `tools/call NAME` | every iteration, picked by `weight` | `{"jsonrpc":"2.0","id":{{.RandInt}},"method":"tools/call","params":{"name":"NAME","arguments":{...}}}` |

Every request sends `Accept: application/json, text/event-stream` and `Content-Type: application/json`; after `initialize` also `MCP-Protocol-Version` with the version the server chose. So each virtual user opens its own session and keeps it for the run, the way an agent's client does, and the per-step table shows `initialize` (the session set-up cost) apart from each tool's latency. A **stateless** server (no `Mcp-Session-Id`) gets the same steps without the session header. A virtual user whose set-up fails tries it again on its next iteration (see [once steps](https://samanx10.github.io/brench/docs/config.md#step-fields)). **Expired sessions are renewed:** when a tool call that sent `Mcp-Session-Id` gets `404` (the MCP answer for a session the server no longer knows), that virtual user runs `initialize` and `notifications/initialized` again before its next call, as an MCP client must, once per expiry. The `404` itself stays a failed request in the step's status codes, nothing is retried, and the report says how often it happened (`MCP session renewed N times` under the step table; `steps[].sessionRenewals` in the JSON). At a fixed rate (`--rate`) users start only as the rate needs them, so a fast server sees a handful of `initialize` calls, not one per arrival, and those calls take no arrival slot: every scheduled arrival is a tool call.

**Arguments** come from `--args FILE`, JSON or YAML, a map from tool name to its arguments ([example](https://github.com/samanx10/brench/blob/main/examples/mcp-load/args.yaml)):

```yaml
search:
  query: "shoes {{randString 4}}"       # templates work in values
  limit: "{{randInt 1 50}}"             # one template, a number in the schema: sent as 23, not "23"
get_order: '{"id": {{randInt 1 1000}}}'  # text: sent as written (any JSON object)
recent:                                  # empty: {}
```

Values may use every [template](https://samanx10.github.io/brench/docs/config.md#templates) (`{{randInt}}`, `{{uuid}}`, `{{randItem "a" "b"}}`, `{{.Data.column}}` with `data:` added to the config). A value that is exactly one template, for an argument the tool's `inputSchema` types as `integer`, `number` or `boolean`, is written without quotes. Arguments written as text are sent as written. `${env:NAME}` in the file stays a placeholder that `brench run` fills in. A tool with no entry is called with `{}` when its schema requires nothing; otherwise it is **skipped** with a line naming the required arguments:

```text
skipped tool add: needs arguments a, b: add them to the --args file
skipped tool delete_all: marked destructive (destructiveHint: true); pass --include-destructive to call it under load
note: not marked read-only, called on every pick: create_ticket; benchmark a server whose data you may change
```

**Which tools.** By default every tool the server lists, in its order, at most 18 (the scenario limit of 20 steps, less the two set-up steps; the rest are listed as skipped). `--tools a,b` picks tools in that order, `--weight NAME=N` sets a tool's weight (repeat; default 1). Tools whose annotations say `destructiveHint: true` are skipped unless `--include-destructive`, also when named in `--tools`. A tool without annotations is not skipped (MCP treats it as possibly destructive), but it is named in the note above, as is any tool not marked `readOnlyHint: true`. Point the run at a server whose data you may change.

**Checks.** Each `tools/call` step has three [checks](https://samanx10.github.io/brench/docs/config.md#checks). They count in the report and do not turn a request into a failure, so latency stays comparable; add `--slo 'checks>99%'` to fail the run on them.

| Check | Fails when |
|---|---|
| `status is 2xx` | the server answered 4xx/5xx: an expired session (404, then renewed), a bad header (400), auth (401) |
| `JSON-RPC result, not error` (`matches: '"result"\s*:'`) | the answer is a JSON-RPC error, such as an unknown tool or bad arguments (`-32602`): a response holds `result` or `error`, never both |
| `no isError: true` (`notContains`) | the tool ran and reported a failure in its result (`"isError":true`) |

They are body patterns (no JSON parse per call, and a large result cut at the response body limit still matches); they read SSE answers, as `json` checks also do (a `json: result.content.0.text` check reads the JSON-RPC answer of an SSE body). The `isError` pattern is written the way the server wrote its own JSON at import (`"isError":true`, or `"isError": true` for a server that puts a space after colons). A quote inside a JSON string is escaped, so a tool whose *text* mentions `"result":` does not pass the second check by accident. A result whose `structuredContent` has its own `isError: true` would be counted as a tool error.

**Auth and headers.** `-H 'Name: value'` (repeat) and `--bearer TOKEN` are sent at import and copied into the config. In the file, `Authorization`, cookies and API-key or token headers become `${env:NAME}` placeholders ([below](#secrets-and-placeholders)); `--show-secrets` keeps the values. An MCP session that expires is renewed (above); an auth token that expires is not: those calls show up as `401`s.

Flags: `--args FILE`, `--tools LIST`, `--weight NAME=N`, `--include-destructive`, `-H/--header`, `--bearer`, `--show-secrets`, `--protocol-version V`, `--allow-private`, `-o/--output`, `--name` (default: the server's `serverInfo.name`) and `--max-steps N` (3 to 20, the set-up included). The config sets `workers: 10` and `durationSeconds: 30` like the other imports. Import commands only write configs; run the result with `brench run -f`:

```bash
brench import mcp https://mcp.example.com/mcp --args mcp-args.yaml -o mcp.yaml && brench run -f mcp.yaml
```

**Try it locally** with the fake server in this repository. It has the tools `echo`, `add`, `slow`, `fail` (always `isError`) and `delete_all` (destructive), and runs stateful or `-stateless`, answering JSON or `-sse`; `-expire-after N` ends each session after N tool calls (the next call gets `404`), to see renewals:

```bash
go run ./scripts/fakemcp &                         # http://127.0.0.1:20475/mcp
brench import mcp http://127.0.0.1:20475/mcp --allow-private \
  --args examples/mcp-load/args.yaml --weight echo=3 -o mcp.yaml
brench run -f mcp.yaml --allow-private -c 4 -d 5s
```

```text
  Steps                                                    per scenario step
    step                        requests   failed        p50        p99
    initialize                         4        0     831 ms     835 ms
    notifications/initialized          4        0    3.07 ms    3.47 ms
    tools/call echo                1,300        0    2.13 ms    12.0 ms
    tools/call add                   423        0    2.17 ms    12.4 ms
    tools/call slow                  430        0    23.3 ms    33.2 ms
    tools/call fail                  433        0    2.37 ms    16.2 ms
  ...
  ✓ tools/call fail: JSON-RPC result, not error        433        0   100.00%
  ✗ tools/call fail: no isError: true                    0      433     0.00%
```

Four virtual users, four sessions: `initialize` ran once for each. It is each user's first request, so its latency includes opening the connection (see Connect under "Where the time went"; this run was on a busy Windows machine). `fail` answers every call quickly with `isError: true`, so its requests succeed and its check fails: that is how a tool error under load looks. Because that check fails on every response, the run exits 1 and its verdict names the check (import with `--tools` that leaves `fail` out to keep it out of the run).

**When to use it**: to size an MCP server before agents use it at scale (how many concurrent sessions, which tool is slow, where the p99 is), and in CI with [`brench gate`](https://samanx10.github.io/brench/docs/ci.md) to catch a tool that got slower. brench measures the server; an agent's end-to-end time also includes its model.

## Dynamic and fake variables

Postman, Bruno and the two `.http` clients fill some variables in per request: ids, numbers, times, and made-up test data such as names and emails. Each imports as a brench [template](https://samanx10.github.io/brench/docs/config.md#templates) that does the same per request, so a collection's sign-up requests still send a new email each time. The fake values come from brench's `fake` function: small built-in word lists, emails and URLs under `example.com`/`.org`/`.net`, IP addresses in the documentation ranges, phone numbers `555-555-01xx` (see [Fake data](https://samanx10.github.io/brench/docs/config.md#fake-data)). With `brench run --seed N` they repeat from run to run. A variable not listed here skips its request with the reason, as before.

**Postman and Bruno.** Every variable in [Postman's list](https://learning.postman.com/docs/tests-and-scripts/write-scripts/variables-list/):

| Postman | brench |
|---|---|
| `$guid`, `$randomUUID` | `{{uuid}}` |
| `$randomInt` | `{{randInt 0 1001}}` (0 to 1000) |
| `$timestamp`, `$isoTimestamp` | `{{timestamp}}`, `{{now "iso8601"}}` |
| `$randomAlphaNumeric` | `{{randString 1}}` |
| `$randomBoolean`, `$randomColor`, `$randomHexColor`, `$randomAbbreviation` | `{{fake "boolean"}}`, `"color"`, `"hexColor"`, `"abbreviation"` |
| `$randomIP`, `$randomIPV6`, `$randomMACAddress`, `$randomPassword`, `$randomLocale`, `$randomUserAgent`, `$randomProtocol`, `$randomSemver` | `{{fake "ipv4"}}`, `"ipv6"`, `"mac"`, `"password"`, `"locale"`, `"userAgent"`, `"protocol"`, `"semver"` |
| `$randomFirstName`, `$randomLastName`, `$randomFullName`, `$randomNamePrefix`, `$randomNameSuffix` | `{{fake "firstName"}}`, `"lastName"`, `"fullName"`, `"namePrefix"`, `"nameSuffix"` |
| `$randomJobArea`, `$randomJobDescriptor`, `$randomJobTitle`, `$randomJobType` | `{{fake "jobArea"}}`, `"jobDescriptor"`, `"jobTitle"`, `"jobType"` |
| `$randomPhoneNumber`, `$randomPhoneNumberExt`, `$randomCity`, `$randomStreetName`, `$randomStreetAddress`, `$randomCountry`, `$randomCountryCode`, `$randomLatitude`, `$randomLongitude` | `{{fake "phone"}}`, `"phoneExt"`, `"city"`, `"streetName"`, `"streetAddress"`, `"country"`, `"countryCode"`, `"latitude"`, `"longitude"` |
| `$randomAvatarImage`, `$randomImageUrl`, `$randomImageDataUri` | `{{fake "avatarUrl"}}`, `"imageUrl"`, `"imageDataUri"` |
| `$randomAbstractImage`, `$randomAnimalsImage`, `$randomCatsImage` ... (the twelve image topics) | A fixed URL per topic: `https://images.example.com/640/480/cats` |
| `$randomBankAccount`, `$randomBankAccountName`, `$randomCreditCardMask`, `$randomBankAccountBic`, `$randomBankAccountIban`, `$randomTransactionType`, `$randomCurrencyCode`, `$randomCurrencyName`, `$randomCurrencySymbol`, `$randomBitcoin` | `{{fake "bankAccount"}}`, `"bankAccountName"`, `"creditCardMask"`, `"bic"`, `"iban"`, `"transactionType"`, `"currencyCode"`, `"currencyName"`, `"currencySymbol"`, `"bitcoin"` |
| `$randomCompanyName`, `$randomCompanySuffix`, `$randomBs`, `$randomBsAdjective`, `$randomBsBuzz`, `$randomBsNoun` | `{{fake "company"}}`, `"companySuffix"`, `"bs"`, `"bsAdjective"`, `"bsBuzz"`, `"bsNoun"` |
| `$randomCatchPhrase`, `$randomCatchPhraseAdjective`, `$randomCatchPhraseDescriptor`, `$randomCatchPhraseNoun` | `{{fake "catchPhrase"}}`, `"catchPhraseAdjective"`, `"catchPhraseDescriptor"`, `"catchPhraseNoun"` |
| `$randomDatabaseColumn`, `$randomDatabaseType`, `$randomDatabaseCollation`, `$randomDatabaseEngine` | `{{fake "dbColumn"}}`, `"dbType"`, `"dbCollation"`, `"dbEngine"` |
| `$randomDateFuture`, `$randomDatePast`, `$randomDateRecent`, `$randomWeekday`, `$randomMonth` | `{{fake "dateFuture"}}`, `"datePast"`, `"dateRecent"` (RFC 3339 UTC, `2027-04-02T09:12:44Z`; Postman writes JavaScript's `Tue Mar 17 2027 ...`), `"weekday"`, `"month"` |
| `$randomDomainName`, `$randomDomainSuffix`, `$randomDomainWord`, `$randomEmail`, `$randomExampleEmail`, `$randomUserName`, `$randomUrl` | `{{fake "domain"}}`, `"domainSuffix"`, `"domainWord"`, `"email"` (both), `"userName"`, `"url"` |
| `$randomFileName`, `$randomFileType`, `$randomFileExt`, `$randomCommonFileName`, `$randomCommonFileType`, `$randomCommonFileExt`, `$randomFilePath`, `$randomDirectoryPath`, `$randomMimeType` | `{{fake "fileName"}}`, `"fileType"`, `"fileExt"`, `"commonFileName"`, `"commonFileType"`, `"commonFileExt"`, `"filePath"`, `"dirPath"`, `"mimeType"` |
| `$randomPrice`, `$randomProduct`, `$randomProductAdjective`, `$randomProductMaterial`, `$randomProductName`, `$randomDepartment` | `{{fake "price"}}`, `"product"`, `"productAdjective"`, `"productMaterial"`, `"productName"`, `"department"` |
| `$randomNoun`, `$randomVerb`, `$randomIngverb`, `$randomAdjective`, `$randomWord`, `$randomWords`, `$randomPhrase` | `{{fake "noun"}}`, `"verb"`, `"ingVerb"`, `"adjective"`, `"word"`, `"words"`, `"phrase"` |
| `$randomLoremWord`, `$randomLoremWords`, `$randomLoremSentence`, `$randomLoremSentences`, `$randomLoremParagraph`, `$randomLoremParagraphs`, `$randomLoremText`, `$randomLoremSlug`, `$randomLoremLines` | `{{fake "loremWord"}}`, `"loremWords"`, `"loremSentence"`, `"loremSentences"`, `"loremParagraph"`, `"loremParagraphs"`, `"loremText"`, `"loremSlug"`, `"loremLines"` (on one line: no line breaks, unlike Postman) |

**JetBrains HTTP client and REST Client (`.http` files).**

| `.http` | brench |
|---|---|
| `$uuid`, `$guid`, `$random.uuid` | `{{uuid}}` |
| `$randomInt`, `$random.integer()`, `$random.integer(1, 10)`, `$randomInt 1 10` | `{{randInt 0 1001}}`, `{{randInt 1 10}}` (`from` included, `to` not) |
| `$random.float()`, `$random.float(10.5, 20.3)` | `{{randFloat 0 1000}}`, `{{randFloat 10.5 20.3}}` |
| `$random.alphabetic(8)`, `$random.alphanumeric(8)`, `$random.hexadecimal(8)` | `{{randAlpha 8}}`, `{{randString 8}}` (letters and digits, no `_`), `{{randHex 8}}` |
| `$random.email` | `{{fake "email"}}` |
| `$timestamp`, `$isoTimestamp`, `$datetime ...`, `$localDatetime ...` | The time functions (see [brench import http](#brench-import-http)) |
| `$processEnv NAME`, `$env.NAME`, `$dotenv NAME` | `${env:NAME}` |
| `$random.address.city`, `.cityName`, `.streetName`, `.streetAddress`, `.fullAddress`, `.zipCode`, `.state`, `.country`, `.countryCode`, `.latitude`, `.longitude`, `.buildingNumber` | `{{fake "city"}}` (both), `"streetName"`, `"streetAddress"`, `"fullAddress"`, `"zipCode"`, `"state"`, `"country"`, `"countryCode"`, `"latitude"`, `"longitude"`, `{{randInt 1 10000}}` |
| `$random.name.firstName`, `.lastName`, `.fullName`, `.name`, `.nameWithMiddle`, `.username`, `.prefix`, `.suffix`, `.title` | `{{fake "firstName"}}`, `"lastName"`, `"fullName"` (both), two names, `"userName"`, `"namePrefix"`, `"nameSuffix"`, `"jobTitle"` |
| `$random.internet.emailAddress`, `.safeEmailAddress`, `.url`, `.domainName`, `.domainWord`, `.domainSuffix`, `.ipV4Address`, `.publicIpV4Address`, `.privateIpV4Address`, `.ipV6Address`, `.macAddress`, `.password`, `.userAgentAny`, `.uuid`, `.slug`, `.avatar`, `.image` | `{{fake "email"}}` (both), `"url"`, `"domain"`, `"domainWord"`, `"domainSuffix"`, `"ipv4"` (all three), `"ipv6"`, `"mac"`, `"password"`, `"userAgent"`, `{{uuid}}`, `"loremSlug"`, `"avatarUrl"`, `"imageUrl"` |
| `$random.phoneNumber.phoneNumber`, `.cellPhone`, `.extension` | `{{fake "phone"}}` (both), `{{randInt 100 10000}}` |
| `$random.company.name`, `.suffix`, `.buzzword`, `.catchPhrase`, `.bs`, `.url` | `{{fake "company"}}`, `"companySuffix"`, `"bsBuzz"`, `"catchPhrase"`, `"bs"`, `"url"` |
| `$random.commerce.price`, `.productName`, `.material`, `.department`, `.color` | `{{fake "price"}}`, `"productName"`, `"productMaterial"`, `"department"`, `"color"` |
| `$random.color.name`, `.hex`; `$random.bool.bool` | `{{fake "color"}}`, `"hexColor"`; `"boolean"` |
| `$random.finance.iban`, `.bic` | `{{fake "iban"}}`, `"bic"` |
| `$random.lorem.word`, `.character`, `.sentence`, `.paragraph` | `{{fake "loremWord"}}`, `{{randAlpha 1}}`, `"loremSentence"`, `"loremParagraph"` |
| `$random.number.digit`, `.randomDigit`, `.randomDigitNotZero`, `.randomNumber` | `{{randInt 0 10}}` (both), `{{randInt 1 10}}`, `{{randInt 0 1000000000}}` |

Skipped, with the reason: the Faker classes brench has no values for (`beer`, `business`, `ChuckNorris`, `code`, `crypto`, `educator`, `hacker`, `idNumber`, `shakespeare`, `superhero`, `team`, `university`), a method of a mapped class not in the table, `$random.locale....` (brench's values are English only), `$dotenv %NAME`, `$aadToken`, `$exampleServer`, and a month or year time offset.

```text
$ brench import http api.http
skipped request 2 (beer): {{$random.beer.name}}: brench has no fake beer values; use a fixed value, {{randItem "a" "b"}} or a --data column
```

## Secrets and placeholders

Imported configs are meant to be saved and shared, so secret values are replaced with `${env:NAME}` placeholders:

| Where | Replaced | Example |
|---|---|---|
| Headers | `Authorization`, `Proxy-Authorization`, `Cookie`, and names containing token, secret, key, password, auth, session, signature, csrf or xsrf | `Authorization: Bearer ${env:TOKEN}`, `X-Api-Key: ${env:X_API_KEY}` |
| Query strings | parameters such as `token`, `access_token`, `api_key`, `key`, `signature`, `password` | `?api_key=${env:API_KEY}` |
| URL login | the password of `user:password@` (percent-encode reserved characters in the variable); a user part alone (`TOKEN@host`); also in an OpenAPI `servers` URL or `--base-url` | `https://ann:${env:URL_PASSWORD}@api.example.com/` |
| JSON and form bodies | fields such as `password`, `token`, `client_secret`, `api_key` | `{"password":"${env:PASSWORD}"}` |

Names are the header, field or variable name in upper case with `_` for every other character, keeping camelCase word breaks: `X-Api-Key` and `apiKey` are `X_API_KEY` and `API_KEY`, a Postman or Bruno variable `adminToken` is `ADMIN_TOKEN`. The same value gets the same variable everywhere; two different tokens get `TOKEN` and `TOKEN_2`. The command lists the variables to set, and so does the comment at the top of the file. `--show-secrets` keeps the real values instead.

brench fills placeholders in when it loads a config file (`brench run -f`, `gate`, `vs` and `run --agents`, which load files the same way), in `url`, `headers` and `body` at the top level and in every scenario step:

```bash
export TOKEN=...            # PowerShell: $env:TOKEN = "..."
brench run -f checkout.yaml
```

A placeholder whose variable is unset or empty stops the run with exit code 2 before any request is sent. `$${env:NAME}` is written out as the literal text `${env:NAME}`; imports escape text that already looks like a placeholder this way. Placeholders work in any config file, not just imported ones.

### brench serve and brench mcp

Configs sent to the `brench serve` API or to `brench mcp` tools come from a caller, perhaps remote, so placeholders are sent as written unless the operator opts in, and then only for named variables and only to named hosts:

```bash
brench serve --expand-env --env-allow TOKEN,API_KEY --env-hosts api.example.com,*.staging.example.com
brench mcp --expand-env --env-allow TOKEN --env-hosts api.example.com
```

With these flags, `POST /api/tests`, `POST /api/find` and the `run_benchmark` and `find_rate` tools fill `${env:NAME}` in `url`, `headers` and `body` (top level and every step), and `POST /api/tests` also in `websocket.message` and `grpc.data` (MCP tools take HTTP configs only), for the listed names only. The same rule covers the headers of `POST /api/grpc/methods` (gRPC discovery). Any other name is refused with HTTP 400 (or a tool error) naming the variable, and its value is never read; an allowed variable that is unset or empty is refused too. The values reach the engine only: API responses, stored history, HTML reports and tool results show the placeholders. Comparisons (`POST /api/compare`, `compare_targets`) are not expanded: a placeholder in one is refused while expansion is on. `--expand-env` without `--env-allow` and `--env-hosts` is a usage error (exit code 2). Prefer headers for secrets: a value in a URL can still appear in an error message the target's network stack returns.

`--env-hosts` lists the hosts a filled-in value may be sent to. An entry is a host (`api.example.com`, any port), a host and port (`api.example.com:8443`, that port only), `*.domain` (`*.staging.example.com`: every subdomain, not `staging.example.com` itself; list both for both) or an IP address (`203.0.113.7`, `::1`, `[::1]:8080`). Matching ignores case and a trailing dot, and an international name matches in Unicode or punycode (`bücher.example` = `xn--bcher-kva.example`). A URL without a port uses its scheme's (80 for http and ws, 443 for https and wss).

What `--env-hosts` guarantees: a request with a filled-in value goes only to a listed host. Before it reads any variable, brench checks every place the run can send a request: `url`, the `url` of every scenario step (also steps without placeholders, since a step can copy a value from an earlier response), the WebSocket or gRPC target, `connection.proxy`, the addresses `connection.resolve` and `connection.connectTo` dial, and the target of `POST /api/grpc/methods`. A config with one of them on an unlisted host is refused (HTTP 400 or a tool error) naming the field, the host and the flag, for example `${env:NAME} values are sent only to the hosts in brench serve --env-hosts; url goes to evil.example:443, which is not listed`. A host built from a template (`https://{{.Vars.host}}/`) or a placeholder (`https://${env:HOST}/`) is refused, since it cannot be checked before the run; placeholders in the login part, path, query, headers and body are fine. A redirect from a listed host to an unlisted one is not followed: that request fails with `redirect to HOST refused` and counts as an error, so the filled header or body is not passed on. Redirects between listed hosts are followed as usual.

What it does not cover: a listed host is trusted with the value (brench cannot stop it from logging it, passing it on, or returning it in a response). A listed name is trusted to resolve to its owner's servers: whoever controls its DNS, or this machine's hosts file, decides which server gets the value (the private-address rule still applies). A `Host` header in the config is sent as written, to the listed address. Configs without placeholders are not limited by `--env-hosts`, and the CLI (`brench run` with a config file) fills placeholders from the whole environment with no host list: it runs as you, with your files.

## See also

- [Config files](https://samanx10.github.io/brench/docs/config.md): every field, scenarios, extract, cookies and templates, to chain a login token into later steps by hand.
- [CLI reference](https://samanx10.github.io/brench/docs/cli.md#brench-curl): the flags in one place.
