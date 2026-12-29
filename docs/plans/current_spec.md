# Spec: custom request headers for `providers/webhook` (issue #308, HTTP/JSON)

Branch: `feat/webhook-custom-headers` (off `development`). Planning is signed off by the maintainer;
implementation waits for approval of this plan.

## 1. Introduction

`providers/webhook` already sends JSON to any URL. It cannot send request headers, so it cannot
reach an endpoint that authenticates with one. This plan adds custom headers, treats their values as
secrets, and keeps the header allowlist of every other provider as it is.

In scope because the maintainer asked to start issue #308 (part of #116).

Out of scope: HTTP/Form (#234, see §3.6 and §7), changes to the
redirect or retry rules, `Wrapper.HTTPClient`, other providers.

## 2. Research findings

- `transport.sanitizeOutboundHeaders` sends ten allowlisted names and silently drops the rest.
- `Wrapper.applyRedirectGuard` follows only `307` and `308`, only within the previous hop's origin
  (same host name and port and scheme, or `http` to `https` on the default ports).
- `net/http` copies the first request's headers to each redirect. On a change of domain it strips
  only `Authorization`, `WWW-Authenticate` and `Cookie`, and it keeps them for subdomains. A header
  such as `X-API-Key` would follow anywhere. The guard's same-origin rule is what prevents that: a
  refused redirect sends nothing. The rule therefore needs tests that name custom headers.
- Secrets are redacted only from the provider error excerpt, from two sources: `Request.Secrets`
  (whole value, any length) and `requestSecrets` (8-character runs; it reads only `Authorization`
  and `X-Gotify-Key` among headers). Other errors are fixed strings.
- Transport failures, redirect errors and request creation errors never quote headers.
- `webhook.Config` holds three strings, so it is comparable.
- `notify.InputType` has no map type. `providers/all` requires the exported `Config` fields to be the
  described keys, each with the Go type of its `InputType`.
- `transport.Request` already accepts `POST` and `PUT` (`Method`); `webhook` does not set it.

## 3. Technical specification

### 3.1 Extend or new package

**Recommendation: extend `providers/webhook`.** The missing part is a setting, not a protocol.

Alternative: `providers/httpjson`. It would duplicate the URL checks, templates and secret handling,
and add a second permanent registered name that differs by one field.

### 3.2 `webhook.Config`

```go
// Headers holds extra request headers, one "Name: value" per line. Blank lines
// are ignored. Every value is treated as a secret, except those of Content-Type,
// Accept and User-Agent, which replace the provider's own. Names that control
// the connection or the framing of the request are rejected. Optional.
Headers string
```

Config key: `headers`. The name is permanent once released.

**Why a string, not `[]string` or `map[string]string`:** a slice or map field would make
`webhook.Config` non-comparable, so a host that compares it with `==` or uses it as a map key would
stop compiling. A string also fits the existing `notify.InputMultiline`.

Alternatives: `[]string` of `"Name: value"` (matches apprise `urls` and `InputList`, breaks
comparability); `map[string]string` (nicest in Go, also needs a new `InputType`, which current hosts
must treat as unsupported).

Cost of the string: a host that builds it from untrusted input can gain an extra header line from an
embedded newline. Each line is checked by the same rules, so nothing forbidden can be added. The
docs say to reject newlines in any value placed into `Headers`.

Parsing (in `webhook`, used by `validate`, so by the factory and by `Send`):

- Split on `"\n"`; trim each line with `strings.TrimSpace`; skip empty lines.
- Cut at the first `":"`. No colon is an error. Trim both sides.
- A name repeated ignoring case is an error.
- Each pair, and the set, is checked with the rules of §3.4.

Errors are `regconfig.Invalid("webhook", "headers", ...)`. They give the line number and a fixed
reason, and never quote the name or the value (a mistyped line can put a token where the name goes).
Examples: `webhook header line 2 must be "Name: value"`,
`webhook header line 2: header is not allowed`.

`Send` passes the parsed map as `transport.Request.CustomHeaders`. `Headers`, `Body`, `URL` and
`Secrets` are filled as today.

Description: add after `url`:
`Key: "headers"`, `Label: "Request headers"`, `Type: notify.InputMultiline`, `Secret: true`,
`Destination: true` (a routing or credential header can decide who receives, as the gotify token
does), no `Example` (multiline). `Help` gives the line format with `Authorization: Bearer ...` as
the sample. `register.go` reads it with `regconfig.StringField` and lists the key in its comment.

### 3.3 `transport.Request.CustomHeaders`

```go
// CustomHeaders are extra headers chosen by the caller's user. Unlike Headers,
// they are not limited to the allowlist. Send returns an error and sends
// nothing if one is not allowed or malformed: the name must be an HTTP token
// that does not control the connection or the framing of the request, and the
// value must be non-empty and free of control characters. At most 32 headers
// and 8 KiB of names and values are accepted. A custom header replaces the one
// of the same name in Headers. Every value is treated as part of Secrets,
// except those of Content-Type, Accept and User-Agent.
CustomHeaders map[string]string
```

`Headers` and `sanitizeOutboundHeaders` do not change, so no existing provider or caller sends
anything new. The capability exists only for code that sets the new field.

Alternatives considered:

- Wrapper option that extends the allowlist: hosts share one `Wrapper`, so it would widen every
  provider, and the user's header names would have to be known at construction.
- Add names to the allowlist: impossible for arbitrary names.
- `webhook` uses `Wrapper.HTTPClient`: loses retries and error redaction.

Behaviour in `Send`:

1. Check `CustomHeaders` before destination validation, iterating names in sorted order so the
   reported error is deterministic. Fixed error texts, never quoting input.
2. Merge the checked, canonicalised, trimmed pairs over the sanitised `Headers`. The existing
   default `Content-Type` still applies if neither sets one.
3. The merged headers are set on every attempt, so retries are unchanged.

No new constants or functions are exported.

### 3.4 Validation rules

New package `internal/headerrule` (stdlib only), shared by `transport` and `webhook`, so that both
apply one set of rules without a new public function.

```go
// Check returns the canonical name and trimmed value of a custom header.
func Check(name, value string) (canonical, trimmed string, err error)

// CheckAll checks every header, the count, the total size and repeated names.
func CheckAll(headers map[string]string) (map[string]string, error)
```

- **Name:** non-empty, only RFC 9110 `tchar` bytes. This excludes spaces, `:`, CR, LF, non-ASCII
  and HTTP/2 pseudo-headers. Canonicalised with `http.CanonicalHeaderKey`.
- **Value:** trimmed with `strings.TrimSpace`, then non-empty, and no byte below `0x20` except tab,
  and no `0x7F`. Interior CR, LF and NUL are therefore rejected. Surrounding newlines, common in a
  token read from a file, are removed.
- **Limits:** 32 headers; 8192 bytes of names plus values.
- **Rejected names** (ignoring case):

| Group | Names | Reason |
|---|---|---|
| Routing and framing | `Host`, `Content-Length`, `Transfer-Encoding`, `Trailer` | Set from the validated URL and body |
| Hop-by-hop | `Connection`, `Keep-Alive`, `TE`, `Upgrade`, `Proxy-Connection`, `Proxy-Authenticate`, `Proxy-Authorization` | Belong to one connection or a proxy |
| Protocol behaviour | `Expect`, `Accept-Encoding`, `Content-Encoding` | Change how the body is sent or the reply read; the body is not encoded |
| Cloud metadata | `Metadata`, `Metadata-Flavor`, `X-Google-Metadata-Request`, `X-Aws-Ec2-Metadata-Token`, `X-Aws-Ec2-Metadata-Token-Ttl-Seconds`, `X-Aliyun-Ecs-Metadata-Token`, `X-Aliyun-Ecs-Metadata-Token-Ttl-Seconds`, `Metadata-Token`, `Metadata-Token-Expiry-Seconds`, `X-Identity-Header` | Partial defence in depth (the URL validator and dial-time IP check are the real control; Oracle's `Authorization: Bearer Oracle` stays possible): they unlock metadata services if a lax validator or DNS rebinding lets a request reach one |

`Authorization` and `Cookie` are allowed. `Content-Encoding` stays available to providers through
`Headers`.

### 3.5 Redaction, redirects and transport security

**Redaction** (all inside `transport`, so direct callers of `Send` are covered):

- For each custom header except `Content-Type`, `Accept` and `User-Agent`: add the value to a copy
  of `req.Secrets` (never modify the caller's slice). For `Authorization`, also add the credential
  after the scheme, and for `Basic` (padded or not) the decoded string, user name and password, so that a short credential echoed alone is
  caught. `TrimSpace` the credential after the cut, so extra spaces do not defeat the match.
- For `Cookie`, also add each pair's value, and for a quoted value the unquoted form too. For
  other non-exempt values of the form `<scheme> <credential>`, also add the last field.
- Add the percent-decoded form of each custom value and cookie value when it differs, with a test
  (messages are decoded before matching, secrets are not).
- Pass the same values to `requestSecrets`, so the 8-character run rule covers them.
- The three exempt names are ordinary text; treating `application/json` as a secret would hide
  useful error messages.

Existing limits stay (`SECURITY.md`): a short secret glued to other characters, or one the server
transforms, can show.

**Redirects:** no rule changes. Custom headers reach only the origin they were configured for,
because cross-host (subdomains included), other-port and `https` to `http` redirects are refused
before anything is sent, and `301`, `302` and `303` are never followed. They are kept on an allowed
same-origin `307`/`308` and on an `http` to `https` upgrade. A `ClientFactory` whose transport
follows redirects itself is outside this guarantee, as for `Authorization` today.

**Plain HTTP:** only possible with `WithAllowHTTP(true)`, and then headers travel in clear text, as
`Authorization` does for other providers. Documented, not blocked.

**Configurable method** (maintainer decision: include it now):

```go
// Method is the HTTP method: "POST" or "PUT", matched exactly. Empty means
// "POST". A failed send is retried with the same method, so a PUT endpoint
// sees the same request again.
Method string
```

- Config key `method`, read with `regconfig.StringField`. Described as `InputSelect`, `Advanced`,
  choices `POST` and `PUT`, `Default: "POST"`, not secret, not a destination.
- `validate` rejects any other value with `regconfig.Invalid("webhook", "method", ...)`, without
  quoting it. `Send` passes it as `transport.Request.Method`; `transport` needs no change.
- Retries repeat the method. Same-origin `307`/`308` keep it. Document that idempotency depends on
  the URL.
- Tests: default is `POST`; `PUT` reaches the server and is repeated on retry; bad value fails from
  both constructor forms. The description test tables and golden file gain `method`.
- Docs: `Method` row in `docs/providers/webhook.md`; the `url` help text no longer says "by POST".

### 3.6 HTTP/Form (#234)

**Recommendation: leave room only; build nothing here.** It could later be one additive field, such
as `Config.Format` (`""` or `"json"`, or `"form"`), that turns the rendered JSON object into a
form-encoded body and sets `Content-Type`. Headers, URL checks and redaction would be reused, and
the current default would not change. It still needs decisions that #308 does not (how to encode
nested values, arrays and `null`).

Alternative: add it now. Not recommended without the maintainer's ask (§7, question 1).

### 3.7 Public API diff and compatibility

| Change | Kind |
|---|---|
| `webhook.Config.Headers string` | new field, type stays comparable |
| `transport.Request.CustomHeaders map[string]string` | new field |
| `webhook.Config.Method string` | new field |
| `webhook` settings `headers`, `method` | new config keys |

No signature or default changes. One behaviour change: a stored webhook config that already has a
`headers` or `method` key is ignored today (a `method` other than `POST`/`PUT` will fail
`notify.New`). After this change a string there is sent as headers (or rejected if
malformed), and any other type makes `notify.New` fail. Say so in the upgrade note. As with `Secrets`, an unkeyed
`transport.Request{...}` or `webhook.Config{...}` literal no longer compiles; say so in the upgrade
note.

This is the first secret multiline setting. The upgrade note must tell hosts that a form which
renders multiline fields unmasked would show credentials.

A fixed header such as `Idempotency-Key` is sent with every message, so the endpoint may treat
later messages as duplicates. Document it.

## 4. Implementation plan

Each commit goes Red then Green: write the tests, see them fail, then implement. Do not commit a
failing state.

All test runs are capped:

```bash
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
```

Every redirect or retry stub stops on its own after a fixed number of requests. Oversize inputs are
built with a fixed size just past the limit.

### Tests

`internal/headerrule` (table tests; `main_test.go` with `testguard.Run(m)`): each rejected name in
mixed case; bad name bytes; CR, LF, NUL, DEL; empty value; trimming; tab allowed; count and size at
and past the limit; repeated names by case; no error quotes input.

`transport` (new `custom_headers_test.go`):

- Headers are sent, on each retry attempt too; `Headers` allowlist still drops an unknown name.
- A bad header gives an error and no request, and the validator is not asked.
- `Content-Type`, `Accept`, `User-Agent` override; a custom header beats the same name in `Headers`.
- `307` to another host, a subdomain, another port and `https` to `http`: the second server or
  round tripper receives nothing. Same-origin `307` and `http` to `https` upgrade keep the headers.
  A factory `CheckRedirect` returning `nil` changes none of this.
- Echoed values (whole, percent-encoded, a run of 8, a short value alone, a short Bearer and Basic
  credential) withhold the excerpt; an unrelated message and an echoed `application/json` are shown.
- The caller's `Request.Secrets` and `CustomHeaders` are not modified.

`providers/webhook`: parsing (blank lines, CRLF input, colon inside a value, missing colon,
duplicate, forbidden name); the headers reach the request; `New` and typed `Send` return the same
`*notify.SettingError`; no error quotes the line.

`providers/all`:

- `description_test.go`: `headers` in the webhook `wiringFixtures`; webhook flags
  `secret: {headers, url}`, `destination: {headers, url}`.
- `construction_test.go`: a header line in the webhook `usableConfigs`; rules for `headers`.
- `secrets_test.go`: `headers` with markers in the webhook case, its values as `parts`, and
  `invalid` values holding `Mk1`.
- `testdata/settings.golden`: regenerate with `-run TestSettingNamesAreStable -update` (capped).

## 5. Commit slicing strategy

One PR into `development`. Each commit builds and passes on its own.

| # | Commit | Files | Depends on | Gate |
|---|---|---|---|---|
| 0 | `docs:` this spec | `docs/plans/current_spec.md` | none | none (docs only) |
| 1 | `feat(transport):` custom request headers, redacted and origin-bound | `internal/headerrule/{headerrule,headerrule_test,main_test}.go`, `transport/wrapper.go`, `transport/hint_filter.go` if a helper is needed, `transport/custom_headers_test.go` | 0 | build, vet, staticcheck, tests, coverage 85% or more for both packages |
| 2 | `feat(webhook):` custom request headers | `providers/webhook/{webhook,register,describe}.go`, `webhook_test.go`, `register_test.go`, `example_test.go`, `providers/all/{description,construction,secrets}_test.go`, `providers/all/testdata/settings.golden` | 1 | same, coverage for `providers/webhook` and `providers/all` |
| 3 | `docs:` custom headers | `docs/providers/webhook.md`, `README.md`, `docs/INTEGRATION.md`, `SECURITY.md`, `ARCHITECTURE.md` | 2 | docs site: `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` |

Doc comments for the new identifiers, the `Send` doc comment (redaction and redirects) and the
package comment land in commits 1 and 2 with the code.

`example_test.go` gains `Example_headers`: typed constructor, `Authorization: Bearer
not-a-real-token` and `X-Api-Key: not-a-real-key`, no `// Output:` comment.

Documentation content:

- `docs/providers/webhook.md`: `Headers` row, both usage forms, rejected names and limits, secrecy,
  redirects, plain HTTP, newlines in untrusted values, fixed idempotency keys, build-time errors,
  canonicalised names (`X-API-KEY` is sent as `X-Api-Key`, so case-sensitive servers will not match),
  and that short values such as `1` can withhold a useful error excerpt.
- `README.md`: the header allowlist bullet mentions `CustomHeaders`.
- `docs/INTEGRATION.md`: upgrade note (new fields, unkeyed literals), the build-time error table
  row for webhook (`url` or `headers`), hosts mask and seal `headers`.
- `SECURITY.md`: custom headers under outbound dispatch and credentials, including what is redacted
  and the metadata-header rejection (described as partial defence in depth).
- `ARCHITECTURE.md`: `internal/headerrule` and the two header paths.

`CHANGELOG.md` is left to release-please.

## 6. Acceptance criteria

- `webhook` sends the configured headers, from both constructor forms.
- Each rejected name or malformed value fails at `notify.New`, at `Send` for a typed client, and in
  `transport.Wrapper.Send`, with nothing sent and no input quoted.
- No custom header reaches another origin through a redirect.
- No custom header value appears in an error, within the limits stated in `SECURITY.md`.
- Other providers and `Request.Headers` behave as before; their tests pass unchanged.
- `go build ./...`, `go vet ./...`, `staticcheck ./...` clean; tests pass with coverage 85% or more
  per touched package.
- New exported fields have doc comments; `providers/webhook/example_test.go` updated.
- No import of `github.com/Wikid82/charon/*`; no third-party import in the root module.

## 7. Maintainer decisions

1. HTTP/Form (#234) gets its own PR, to be done next.
2. `Headers` is a newline-separated string.
3. Cloud metadata header names are rejected.
4. `Config.Method` (`POST`/`PUT`) is included now.
