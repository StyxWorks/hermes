# Spec: form-encoded bodies for `providers/webhook` (issue #234, HTTP/Form)

Branch: `feat/webhook-form`, stacked on `feat/webhook-custom-headers` (PR #328, not yet merged).
The maintainer asked to start the issue; implementation waits for approval of this plan.

## 1. Introduction

`providers/webhook` sends only JSON. Legacy and simple endpoints (PHP scripts, older gateways)
expect `application/x-www-form-urlencoded`. This plan adds one setting that sends the rendered
template as a form, and makes error redaction understand form-encoded text.

In scope because the maintainer asked to start issue #234 (part of #116) and, on #308, said it gets
its own PR, next.

Out of scope: `GET`, `PATCH`, `multipart/form-data`, file uploads, a separate package, settings
that rename or add form fields, changes to JSON mode, redirects or retries.

## 2. Research findings

### 2.1 This module

- `webhook.Send` renders a template, requires valid JSON, and sends it with
  `Content-Type: application/json`. A `Content-Type` line in `Config.Headers` replaces that and does
  not change the body.
- `webhook.Config` holds strings only, so it is comparable.
- `transport.Wrapper.Send` accepts any body up to 256 KiB, only `POST` and `PUT`, and allows
  `Content-Type` through both `Headers` and `CustomHeaders`.
- Redaction of the provider error excerpt (`transport/hint_filter.go`) has two gaps for forms:
  - `requestSecrets` collects body words only from a JSON body. A form body yields nothing, so an
    echoed token from the body would be shown.
  - `messageHoldsSecret` and `hintRepeatsSecret` read the text as written and percent-decoded.
    Neither reads `+` as a space. The `Send` doc comment lists this as a limit.
- The response excerpt still comes only from a JSON error response. This plan does not change that.
- `providers/apprise` already has a setting `format`, which means text, Markdown or HTML.
- `url.ParseQuery` limits the number of parameters in current Go releases, so redaction must not
  depend on it.

### 2.2 Other tools

- **Apprise** (`form://`, `forms://`): form-encoded `POST` by default, switching to multipart when
  there are attachments. It sends a flat set of fields (version, title, message and type), lets the
  URL add (`:name=value`) or rename fields, sets headers with `+name`, and also offers `GET`, `PUT`,
  `DELETE`, `PATCH` and `HEAD`.
  Sources: the `Notify_Custom_Form` wiki page and `apprise/plugins/custom_form.py`.
- **Shoutrrr** (`containrrr/shoutrrr`, `generic`): no form encoding in its payload builder. It sends
  the raw message, JSON or a named template; `contenttype` changes only the header.
- **Not verified:** the `nicholas-fedor/shoutrrr` fork; how Apprise's HTTP library encodes values
  that are not strings; any particular legacy endpoint's handling of nested fields. No endpoint was
  contacted.

There is no vendor API here, so authentication, size limits, rate limits and retry safety are those
of the user's endpoint. They are handled as for JSON webhooks.

## 3. Technical specification

### 3.1 Option or new package

**Recommendation: an option on `providers/webhook`.** Only the encoding differs. URL checks,
templates, headers, method and secrets are the same.

Alternative: `providers/httpform`, as the issue suggests. It duplicates all of that, adds a second
registered name that is permanent, and makes a host list two webhooks.

### 3.2 `webhook.Config`

```go
// BodyFormat is how the rendered template is sent: "json" or "form", matched
// exactly. Empty means "json", which sends the rendered text as it is. "form"
// sends the fields of the rendered JSON object as
// application/x-www-form-urlencoded: a string as its text, a number or boolean
// as written, an object or array as JSON text, and null not at all. Fields are
// sent sorted by name. Optional.
BodyFormat string
```

Config key: `body_format`, read with `regconfig.StringField`. The name is permanent once released.

Alternative name: `Format` / `format`, as sketched in the #308 spec. Not recommended: `apprise`
uses `format` for the message's markup, and a host or stored config is more likely to hold that key
already.

Description: after `method`, `Key: "body_format"`, `Label: "Body format"`,
`Type: notify.InputSelect`, `Advanced: true`, `Default: "json"`, choices `json` (`JSON`) and `form`
(`Form`), not secret, not a destination. The `url` help becomes "Address that receives the
payload."

No new exported constants, functions or DI seams.

### 3.3 Field mapping

The template is rendered as today. In form mode the result must be one JSON object.

| JSON value | Form field |
|---|---|
| string | the decoded string (empty string gives `name=`) |
| number | the literal as written in the rendered JSON (no float rounding) |
| `true`, `false` | `true`, `false` |
| `null` | omitted |
| object, array | one field holding the compacted JSON text |

- Names are the top-level keys. Encoding is `url.Values.Encode`: space as `+`, keys sorted, so the
  output is deterministic. A repeated JSON key keeps its last value.
- `{}` or an all-`null` object gives an empty body, which is sent.

**Recommendation for nested values: JSON text.** One rule, lossless, and the receiver can decode it.
A user who wants flat fields writes them in `custom_template`, for example
`"service": {{toJSON .Data.service}}`.

Alternatives: bracket names (`data[service]`, `tags[]`), which only some frameworks parse and which
have no agreed array form; repeated names for arrays; rejecting nested values, which would break the
detailed template whenever `Data` is set.

`null`: recommendation is omit. Alternative: `name=`, which cannot be told apart from an empty
string.

Order: recommendation is sorted. Alternative: template order, which needs a token-level decoder for
a property form receivers do not rely on.

Built-in templates in form mode:

| Template | Fields |
|---|---|
| `minimal` | `event`, `message`, `time`, `title` |
| `detailed` | `data` (JSON text; absent when `Message.Data` is nil), `event`, `message`, `time`, `title` |

Endpoints that want other names (`text`, `subject`) use `custom_template`.

Implementation notes (new file `providers/webhook/form.go`, unexported):

- Check that the first non-space byte is `{`, then decode into `map[string]json.RawMessage`.
  Decoding `null` into a map succeeds, so the byte check is needed.
- Per value, by first byte: `"` unmarshal to a string; `n` skip; `{` or `[` `json.Compact`;
  otherwise the raw bytes.

### 3.4 Errors

| Case | Error | When |
|---|---|---|
| `body_format` is not empty, `json` or `form` | `SettingError` on `body_format`: `webhook body format must be "json" or "form"` | `New`, `Send` |
| form mode with a conflicting `Content-Type` header | `SettingError` on `headers`: `webhook Content-Type header does not match the form body format` | `New`, `Send` |
| rendered text is not valid JSON | `invalid JSON payload` (unchanged) | `Send` |
| form mode, rendered JSON is not an object | `form payload must be a JSON object` | `Send` |

No error quotes input. Nothing is sent in any of these cases. `validate` checks `body_format`
before the `Content-Type` conflict, so a config with both faults reports `body_format`.

### 3.5 Content-Type and method

Form mode sets `Content-Type: application/x-www-form-urlencoded`.

**Recommendation:** in form mode a `Content-Type` line in `Headers` is accepted only if
`mime.ParseMediaType` gives `application/x-www-form-urlencoded` (so `; charset=utf-8` can be added).
Anything else is rejected, including a value that does not parse. A different type mislabels the body and would also switch off the form
redaction of §3.6.

Alternative: the user's header always wins, as in JSON mode. It serves an endpoint that wants an odd
type, but echoed body secrets would then not be collected.

JSON mode is unchanged: any `Content-Type` still replaces the default.

`PUT` works the same in both formats. Retries and allowed `307`/`308` redirects resend the same
bytes.

### 3.6 Redaction (`transport`)

Both changes are inside `transport`, so direct callers of `Send` are covered. No API change.

1. **`+` as a space.** `messageHoldsSecret` and `hintRepeatsSecret` check a third form of the text:
   every `+` replaced by a space, then percent escapes decoded (in that order, so `%2B` stays `+`).
   The as-written and percent-decoded forms stay, so secrets that contain a literal `+` still match.
   This applies to every request. It can only withhold more.
2. **Form body words.** `requestSecrets` also reads the body as a form when the effective
   `Content-Type` of the outgoing headers is a form type: the text before the first `;`, trimmed,
   equals `application/x-www-form-urlencoded` under `strings.EqualFold`. Do not use
   `mime.ParseMediaType` here, so that a malformed parameter does not switch redaction off.
   - Split on `&` and cut each pair at the first `=`. A pair without `=` is taken whole. Do not use
     `url.ParseQuery`.
   - Decode the value by replacing every `+` with a space, then applying `decodeEscapes`. Add both
     the raw value and the decoded one.
   - A decoded value that parses as a JSON object or array goes through `addJSONStrings`, otherwise
     it adds its whitespace-separated words.
   - For each word, of a top-level value or of a string inside such an object or array, also add
     its JSON-escaped form (as `json.Marshal` writes it, without the quotes). A server that echoes
     the field text then matches: the word `ab&cd123` is echoed as `ab\u0026cd123`.
   - Top-level numbers and booleans are words in form mode, so a number of 8 or more characters
     counts, unlike in a JSON body.
   - A raw value is matched as sent, so an echo of the encoded body can be withheld for ordinary
     text too.
   - Field names of a `name=value` pair are not collected, like JSON keys.

The JSON read of the body stays as it is and runs whatever the header says, so a JSON body with an
overridden `Content-Type` loses nothing.

`webhook` still sets `Secrets` to the URL and its parts, and passes `CustomHeaders`; those checks
are independent of the body format. A form response body is not parsed, so it is never quoted.

Alternative: put the body values into `Request.Secrets` from `webhook`. Rejected: `Secrets` matches
short values alone, so ordinary words would withhold most excerpts, and direct callers would stay
uncovered.

Remaining limits: parts under 8 characters in the body are not matched, as for JSON; a form body
sent with another `Content-Type` by a direct caller is not read.

Update the `Wrapper.Send` doc comment: the third decoded form, form body words, and remove `"+" for
a space` from the list of limits.

### 3.7 Size limits

- Render output stays bounded at 1 MiB, so encoding (at most about three times larger) is bounded.
- `transport.MaxRequestBodyBytes` (256 KiB) applies to the encoded body. Non-ASCII text and JSON
  punctuation become `%XX`, so a message that fits as JSON can be too large as a form. `Send` returns
  the existing `request payload exceeds maximum size`. No truncation and no new limit.

### 3.8 GET and multipart

Both out of scope. `GET` would put the message in the URL, where servers and proxies log it, and
needs a method `transport` does not accept, plus rules for merging with the URL's own query.
Multipart is for file uploads, and `notify.Message` has no attachments. Both can be added later
without breaking anything.

### 3.9 Public API and compatibility

| Change | Kind |
|---|---|
| `webhook.Config.BodyFormat string` | new field, type stays comparable |
| `webhook` setting `body_format` | new config key |
| excerpt withheld in more cases (`+` forms, form bodies) | behaviour, `transport` |

No signature or default changes. A stored webhook config that already has `body_format` is ignored
today; afterwards a wrong value or type fails `notify.New`. An unkeyed `webhook.Config{...}` literal
no longer compiles (already true after #308 if both ship in one release). Note both in the upgrade
note. `webhook.RenderPreview` is unchanged: it shows the JSON before form encoding, and does not
report a non-object.

### 3.10 Secrets in the body

Form endpoints often want `token=...` in the body. Today that means writing it in
`custom_template`, which is not a secret setting: a host shows it unmasked, template errors can
quote it (`SECURITY.md`), and only a value of 8 or more characters is redacted when echoed. Docs
must say so and recommend `headers` or the URL where the endpoint allows. See question 2.

## 4. Implementation plan

Each code commit goes Red then Green: write the tests, see them fail, then implement. Do not commit
a failing state. All test runs are capped:

```bash
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
```

Retry and redirect stubs stop after a fixed number of requests. Oversize inputs have a fixed size
just past the limit.

### Tests

`transport` (new `form_hint_test.go`):

- A secret with spaces in `Request.Secrets`, echoed with `+`, withholds the excerpt; a short one too.
- A secret with a literal `+` still matches as written; `%2B` echoes match.
- Form body: a token of 8 or more characters echoed raw, encoded or in part withholds it; so does a
  token inside a JSON-text value. For a nested word `ab&cd123`, an error message holding the
  literal text `ab\u0026cd123` withholds it, and so does one holding `ab&cd123`.
- A pair without `=` counts whole. A top-level number of 8 or more digits counts.
- Field names and short words do not withhold; an unrelated message is shown.
- `Content-Type` with parameters, other case or a malformed parameter (`; charset`) is recognised;
  from `Headers` and `CustomHeaders`.
- A bad escape and more than 10000 pairs (fixed count, body under the limit) do not stop matching.
- A JSON body sent with the form content type still has its JSON string words collected.

`providers/webhook`:

- Mapping table: each JSON type, large integer and exponent kept, nested values, non-ASCII, `&`, `=`,
  `+`, newline, sorted order, repeated key, `{}`.
- `minimal` and `detailed` (with and without `Data`) decoded with `url.ParseQuery`.
- Non-object results (array, string, number, `null`) and invalid JSON send nothing.
- `Content-Type` sent; `; charset=utf-8` accepted; `application/json` rejected in form mode and
  still accepted in JSON mode.
- `PUT` with form, and the same body on retry.
- Encoded body past 256 KiB fails; bad `body_format` fails from `New` and typed `Send` with the same
  `*notify.SettingError`.
- Default and `"json"` produce today's bytes and headers.
- End to end: a `custom_template` in form mode holds a token of 8 or more characters that needs
  encoding (for example `tok+en/1=&x9`). The stub answers with an error that echoes the request body
  in a JSON `message`; the returned error shows neither the token nor its encoded form.
- A config with a bad `body_format` and a conflicting `Content-Type` reports `body_format`.

`providers/all`:

- `description_test.go`: `body_format` in the webhook fixture and any rejected-value table.
- `construction_test.go`: the `body_format` error rule and the `Content-Type` conflict.
- `secrets_test.go`: a second webhook case named `webhook form`, so echo tests cover it.
- `testdata/settings.golden`: regenerate with `-run TestSettingNamesAreStable -update` (capped).

`providers/webhook/main_test.go` already calls `testguard.Run(m)`. `example_test.go` gains
`Example_form` (typed constructor, custom template with flat fields, fake URL, no `// Output:`).

## 5. Commit slicing strategy

One PR into `development`, opened after PR #328 merges (rebase first, so it shows only its own
commits). Each commit builds and passes on its own.

| # | Commit | Files | Depends on | Gate |
|---|---|---|---|---|
| 0 | `docs:` this spec | `docs/plans/current_spec.md` | #308 branch | none (docs only) |
| 1 | `feat(transport):` redact secrets echoed from form-encoded requests | `transport/hint_filter.go`, `transport/wrapper.go` (doc comment), `transport/form_hint_test.go` | 0 | build, vet, staticcheck, tests, coverage 85% or more |
| 2 | `feat(webhook):` send the payload as a form | `providers/webhook/{webhook,form,register,describe}.go`, `form_test.go`, `register_test.go`, `example_test.go`, `providers/all/{description,construction,secrets}_test.go`, `providers/all/testdata/settings.golden`; comments in `webhook.go` (package, `URL`, `Headers`) | 1 | same, for `providers/webhook` and `providers/all` |
| 3 | `docs:` form-encoded webhooks | `docs/providers/webhook.md`, `docs/providers/index.md`, `README.md`, `docs/INTEGRATION.md`, `SECURITY.md`, `ARCHITECTURE.md` | 2 | `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` |

Transport comes first so that no commit sends a form body without its redaction. Doc comments land
with the code in commits 1 and 2. In commit 2 that includes the `webhook.go` package comment, the
`URL` and `Headers` field comments (they speak of a JSON payload, and of `Content-Type` replacing
the provider's own) and the `Send` comment.

Documentation content:

- `docs/providers/webhook.md`: `BodyFormat` row, a "Form bodies" section (mapping table, template
  fields, custom-template example, `Content-Type` rule, size, preview shows JSON, secrets in the
  body), build-time errors. The intro no longer says JSON only, and the sentence that
  `Content-Type` replaces the provider's own and leaves the body JSON is qualified for form mode.
  Say to always insert values with `toJSON`, and that `{{toJSON .Data}}` as the whole template lets
  the message data choose the field names.
- `docs/providers/index.md`: the Webhook row (line 32) no longer says JSON only.
- `README.md`: the webhook mention and template paragraph.
- `docs/INTEGRATION.md`: upgrade note, build-time error row.
- `SECURITY.md`: form body words and `+` decoding in the redaction text and its limits.
- `ARCHITECTURE.md`: where the webhook payload is described as JSON.

`CHANGELOG.md` is left to release-please.

## 6. Acceptance criteria

- `body_format: "form"` sends the mapping of §3.3 from both constructor forms.
- Unset and `"json"` behave exactly as before; existing tests pass unchanged apart from the setting
  tables.
- The errors of §3.4 send nothing and quote no input.
- Secrets echoed in form-encoded text do not appear in errors, within the stated limits.
- `go build ./...`, `go vet ./...`, `staticcheck ./...` clean; tests pass with coverage 85% or more
  per touched package.
- The new field has a doc comment; `example_test.go` updated.
- No import of `github.com/Wikid82/charon/*`; no third-party import in the root module.
- Issue #234's `providers/httpform` checkbox is replaced by the option (note in the PR).

## 7. Open questions for the maintainer

1. Option on `webhook` named `body_format` (recommended), or `format`, or a `providers/httpform`
   package?
2. Is a secret setting for fixed form fields (`token=...`) wanted now? Recommendation: no, add it
   when an endpoint needs it.
3. In form mode, reject a non-form `Content-Type` header (recommended) or let it win?
4. Nested values as JSON text and `null` omitted: agreed?
5. `GET` and multipart out of scope: agreed?
