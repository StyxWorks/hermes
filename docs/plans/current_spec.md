# Spec: ntfy notifications arrive as raw JSON (issue #165)

## 1. Introduction

`providers/ntfy` POSTs its JSON payload to the topic URL. ntfy parses JSON only at the server root,
with `topic` in the body, so the whole payload is delivered as the message text and `title`,
`priority` and `tags` are not applied. This fixes an existing provider; no provider or exported API
is added.

**Recommendation:** publish JSON to the server root. Forward only a fixed set of fields, dropping or
trimming optional values ntfy would reject. When a notification is too big for ntfy's JSON endpoint,
publish it to the topic URL as plain text, with the fields as query parameters, so long messages are
still delivered. `Config` does not change.

Section 8 lists the decisions that need the maintainer's call. The rest of the spec assumes the
recommended answers. Section 9 lists the work on the Charon side.

## 2. Research findings

### Code

- `providers/ntfy/ntfy.go` renders a template, checks that `message` exists and sends the rendered
  text to `Config.URL` unchanged.
- The `minimal` and `detailed` templates are shared (`providers/internal/render`) and also emit
  `time`, `event` and (`detailed`) `data`, none of which ntfy publishes.
- `providers/apprise` restricts template output to an allowlist of payload keys.
- `transport/wrapper.go` rejects the query keys `token`, `auth`, `apikey` and `api_key`, keeps the
  rest of the query, and refuses 301, 302 and 303. Of the headers ntfy could use for publishing
  (`Title`, `Priority`, `Tags`), none is in the outbound allowlist.
- `transport/retry.go` retries a 5xx. With the default policy a 500 is sent 3 times.

### ntfy v2.39.0 (local container on loopback, and server source)

| Request | Result |
|---|---|
| JSON to `/mytopic` | Delivered as raw text (the bug) |
| JSON to `/` with `topic` | Fields applied |
| `"priority":"high"`, `9` or `1.0`; `"tags":"a,b"`; non-string `message` | 400 |
| `null` fields, unknown keys (`data`, `event`, `time`), `priority` 0 | Accepted and ignored |
| JSON body over 8192 bytes | 413 |
| Message over 4096 bytes, JSON, attachments off | 400 `attachments not allowed` |
| Message over 4096 bytes, JSON, attachments on | **500** (`content length mismatch`), an ntfy bug |
| Title over 1024 bytes | 400 `title is too large` |
| Tags over 512 bytes, summed across tags | 400 `tags are too large` |
| `icon` not matching `^https?://` (`logo.png`, `ftp://...`) | 400 `icon URL is invalid` |
| Plain text to `/mytopic?x-title=...&x-priority=5&...`, 5000 bytes, attachments on | 200, `attachment.txt`, title, priority, tags and click applied |
| The same, attachments off | 400 `attachments not allowed` |
| `x-title` together with `title` / `t` in the query | `x-title` wins |
| POST `/mytopic/` | 404 |
| POST `/mytopic/publish` or `/mytopic/abc` | 200, publishes to `mytopic` (sequence ID form) |

- Field limits: JSON and query parameters go through the same checks (`parsePublishParams`). Of the
  fields this provider forwards, only `title`, `priority`, `tags` and `icon` are validated, plus
  `message` size and encoding. `click` and `markdown` have no check. Header and query values are
  trimmed of surrounding space before the checks.
- Topic names must match `^[-_A-Za-z0-9]{1,64}$` (a constant in the server). Reserved names such as
  `docs` are server configuration.
- JSON keys are matched case-insensitively.
- ntfy cannot itself be hosted under a sub-path (`base-url` must not have one). A sub-path works only
  behind a reverse proxy that strips the prefix, so the trailing slash of the publish URL matters:
  `/push/` must not become `/push`, which proxies commonly answer with a refused 301.

### Transport path escaping (verified, out of scope)

`buildSafeRequestURL` puts `EscapedPath()` into `URL.Path`, so `/my%20ntfy/topic` goes out as
`/my%2520ntfy/topic`. A sub-path that needs percent-escaping is broken today and stays broken. Plain
sub-paths are unaffected. This design does not depend on it and does not work around it.

## 3. Technical specification

No exported identifier is added, removed or changed. All additions are unexported in
`providers/ntfy`. No new dependency.

### 3.1 URL handling

```go
// splitTopicURL splits a configured URL into the server URL to publish JSON to and the topic,
// which is the last path segment. topic is "" when the path is empty or ends in "/"; server is
// then the configured URL unchanged. Its errors never quote raw.
func splitTopicURL(raw string) (server *url.URL, topic string, err error)

// topicEndpoint returns a copy of server with topic appended to its path.
func topicEndpoint(server *url.URL, topic string) *url.URL
```

Rules:

- Parse with `url.Parse`. A parse error, or an empty scheme or host, is `ntfy topic URL is invalid`.
  Do not wrap the parse error: it quotes the URL.
- Split `EscapedPath()` after its last `/`. The server path keeps that `/`, so
  `https://h/push/my-topic` gives `https://h/push/` and `my-topic`. Set both `Path` (unescaped) and
  `RawPath` so the original encoding is preserved.
- A non-empty topic must match `^[-_A-Za-z0-9]{1,64}$`. Do not check reserved names; the server
  decides.
- Change only the path. Query, userinfo and fragment stay, so the `Wrapper` still rejects what it
  rejects today.

| Configured URL | Server URL | Topic |
|---|---|---|
| `https://ntfy.sh/t` | `https://ntfy.sh/` | `t` |
| `https://h/push/ntfy/t?priority=5` | `https://h/push/ntfy/?priority=5` | `t` |
| `https://ntfy.sh`, `https://ntfy.sh/`, `https://h/push/` | unchanged | none |
| `https://ntfy.sh/t/` | unchanged | none |
| `https://h/push` (meant as a sub-path server) | `https://h/` | `push` |
| `ntfy.sh/t`, `t`, `https:t` | invalid | |
| `https://ntfy.sh/a.b`, `/a,b`, `/a%2Db` | invalid topic | |

Topic selection:

- URL has a topic: it replaces any templated `topic`, whatever its type.
- URL has none (root, or trailing `/`): the template must render a string `topic` that matches the
  pattern, otherwise `ntfy topic URL has no topic` (or the invalid-topic error). A server root, or a
  sub-path ending in `/`, with a templated `topic` therefore keeps working.

**One working setup does not survive.** A sub-path server URL without the trailing slash
(`https://h/push`) plus a templated `topic` can render correctly today behind a proxy. After the fix
`push` is read as the topic, so the body and the token are POSTed to `https://h/`, another path on
the same host. The URL alone cannot tell the two meanings apart. A server URL used with a templated
`topic` must be the root or end in `/`; say so in the release note, the provider docs and the
`Config.URL` comment, and pin the behaviour with a test.

### 3.2 Payload

```go
// publishPayload holds the ntfy publish fields this provider forwards.
type publishPayload struct {
	Topic    string   `json:"topic"`
	Title    string   `json:"title,omitempty"`
	Message  string   `json:"message"`
	Priority int      `json:"priority,omitempty"`
	Tags     []string `json:"tags,omitempty"`
	Click    string   `json:"click,omitempty"`
	Icon     string   `json:"icon,omitempty"`
	Markdown bool     `json:"markdown,omitempty"`
}

// buildPayload decodes a rendered template, keeping only publishPayload's fields and only values
// ntfy accepts.
func buildPayload(rendered string) (publishPayload, error)
```

`message` is strict, every other field is best effort. None of the optional fields is applied today,
so dropping a bad one never leaves a notification worse off.

1. Decode into `map[string]any` and require a `message` key, as today (same two errors). Its value
   must be a string or `null`, otherwise `ntfy payload field "message" must be a string`. Never
   include the value.
2. Decode the same text into `publishPayload`. This drops every other key and matches keys
   case-insensitively as ntfy does. **Ignore `*json.UnmarshalTypeError`**: `json.Unmarshal` skips the
   offending value, fills the rest and reports the first such error afterwards. Verified on go1.27.5
   with and without `GOEXPERIMENT=nojsonv2`. A skipped value leaves the zero value, or an earlier
   value when a differently-cased duplicate key was valid. A wrong-typed `tags` element becomes `""`.
3. Set `Message` from the map value in step 1.
4. Make the optional fields acceptable to ntfy:
   - `Priority` outside 0 to 5 becomes 0 (unset).
   - Remove empty strings from `Tags`, then keep leading tags while their total length is at most
     512 bytes and drop the rest.
   - Cut `Title` to at most 1024 bytes on a rune boundary.
   - Trim `Icon` and keep it only if it matches `^https?://` (case-sensitive, as in the server).
   - `Click` and `Markdown` need nothing.

`{"message": null}` or `""` is sent and ntfy shows `triggered`.

### 3.3 Choosing how to publish

```go
const (
	maxJSONMessageBytes = 4096 // ntfy's default message-size-limit
	maxJSONBodyBytes    = 8192 // twice that, ntfy's JSON body limit
	maxTitleBytes       = 1024
	maxTagsBytes        = 512
)

// publishRequest returns the URL, content type and body that publish p.
func publishRequest(server *url.URL, p publishPayload) (target, contentType string, body []byte, err error)
```

- **JSON (normal):** encode with `json.Encoder` and `SetEscapeHTML(false)`, so `<`, `>` and `&` stay
  one byte each. `target` is `server`, content type `application/json`.
- **Plain text (oversize):** when `len(p.Message) > 4096` or the encoded body is over 8192 bytes.
  `target` is `topicEndpoint(server, p.Topic)`, content type `text/plain; charset=utf-8`, body is the
  message. Non-empty fields become `x-title`, `x-priority`, `x-tags` (comma-joined), `x-click`,
  `x-icon` and `x-markdown=yes`.
- Put the generated parameters **before** any configured query
  (`params.Encode() + "&" + server.RawQuery`, with no stray `&` when either is empty). ntfy reads the
  first value and prefers `x-` names, so templated fields win over configured ones, as they do in
  JSON mode. The configured query is not re-encoded.

The limits are the server's defaults. Guessing them wrong on a server with a higher limit costs
nothing, because plain publishing delivers the same content.

On the plain path the title, tags, click and icon are part of the URL. So they reach the injected
`URLValidator` and the HTTP client built by the `ClientFactory` (its transport and `CheckRedirect`),
and may appear in server or proxy access logs. A very long `click` or `icon` may get 414 from a
proxy. The `Wrapper`'s errors never include the URL.

### 3.4 `Send` order and errors

1. Empty URL: `ntfy topic URL is not configured` (unchanged).
2. `splitTopicURL`.
3. Render the template, then `buildPayload`.
4. Select the topic (3.1).
5. `publishRequest`, then `wrapper.Send` with `User-Agent`, `Content-Type` and, when `Token` is set,
   `Authorization`. Send errors keep the `failed to send webhook: %w` wrapping.

Every local error returns before any request. The retry policy is unchanged.

### 3.5 Query strings

Keep the configured query on whichever URL is used. It remains the operator's way to set options
that templates cannot (`?delay=`, `?email=`). `?auth=` stays rejected by the `Wrapper`; `Token` is
the supported way.

Added during implementation: some parameters worked only because the body was the raw payload, and
would now replace the message or fail the send. Two rules remove them, on both paths:

1. Always: the message (`message`, `m`, `x-message`), template (`template`, `tpl`, `x-template`)
   and filename (`filename`, `file`, `f`, `x-filename`) parameters. `?template=yes` returned 400 and
   a filename 500 once published to the root.
2. When a template parameter was non-empty: every other parameter whose decoded value contains
   `{{`. ntfy rejects a placeholder `priority` with 400 and shows a placeholder `title` literally.

A templated `priority` and a configured `filename` are therefore no longer applied.

### 3.6 Behaviour changes and release note

Commit subject, which becomes the changelog line:

> `fix(ntfy): publish JSON to the server root so title, priority and tags apply`

Do **not** add `!` or a `BREAKING CHANGE` footer: `release-please-config.json` has no
`bump-minor-pre-major`, so that would release 1.0.0. Put this in the PR body and, in shorter form, in
the provider docs:

> ntfy notifications now show the title and message instead of raw JSON. Check the following.
>
> - Requests go to the server root (or the sub-path), not the topic URL. A proxy or firewall rule
>   that allows only the topic path must allow this too.
> - The URL must end in the topic name. Forms such as `/topic/publish` no longer work.
> - If your template sets `topic` and the URL names only the server, the URL must be the root or end
>   in `/`. Without the slash, `https://host/push` now means topic `push` on `https://host/`.
> - Only `title`, `message`, `priority`, `tags`, `click`, `icon` and `markdown` are sent from a
>   template. `time`, `event`, `data` and all other keys are dropped.
> - If you use `detailed` with your own `Data`, those values are no longer shown. A custom template
>   can put a value into `message`.
> - `message` must be a string (or `null`). A number, object or list now fails the send instead of
>   arriving as text.
> - Other fields with a wrong type or value are dropped and the rest is sent: `priority` must be a
>   number from 1 to 5, `tags` a list of strings, `icon` an `http://` or `https://` URL. Titles over
>   1024 bytes and tags over 512 bytes in total are cut.

## 4. Implementation plan

### Phase 1: failing tests (`providers/ntfy/ntfy_test.go`)

Use the existing `capturingRoundTripper` and assert `lastRequest.URL.String()`, the headers and the
decoded body. Rejections also assert that no request was made. Table-driven where rows share a shape.

| # | Case | Expectation |
|---|---|---|
| 1 | `https://ntfy.sh/my-topic`, `minimal` | POST `https://ntfy.sh/`; `topic`, `title`, `message`; no `time`/`event` |
| 2 | `https://h.example/push/ntfy/my-topic` | POST `https://h.example/push/ntfy/`, `topic` `my-topic` |
| 3 | Custom template with `topic`, `Topic`, `TOPIC`, numeric `topic` | Sent; topic from the URL |
| 4 | Root, `/` and `/push/` URLs, `minimal`; also `/my-topic/` | `has no topic` |
| 5 | The same URLs with a templated topic | POST the configured URL, templated `topic` |
| 6 | Server URL, templated topic `a.b`; numeric | Invalid topic; `has no topic` |
| 7 | URL topics `a.b`, `a,b`, `a%2Db`, 65 characters; 64 characters | Invalid topic; 64 accepted |
| 8 | `ntfy.sh/t`, `t`, `https:t`, unparseable URL | `URL is invalid`, input not in the error |
| 9 | `?priority=5` | Query kept on the root URL |
| 10 | `?auth=x`, userinfo, fragment | Rejected by the `Wrapper` |
| 11 | `detailed` with `Data` | No `data`, `time` or `event` |
| 12 | All allowed fields | Forwarded with the right JSON types |
| 13 | `email`, `call`, `delay`, `attach`, `actions`, `filename`, unknown key | Absent from the body |
| 14 | `priority` `"high"`, 9, -1, 4.0; `tags` `"a,b"`, `[1,"a",""]`; numeric `title`, `click`; object `icon`; `markdown` `"yes"` | **Sent**; the bad field absent (`tags` `["a"]`), other fields intact |
| 15 | `null` fields, `priority` 0 | Omitted |
| 16 | Title of 1024 bytes; longer multi-byte title | Unchanged; cut to at most 1024 bytes, valid UTF-8 |
| 17 | Message of 4096 bytes; of 4097; multi-byte over 4096 bytes | JSON; plain; plain |
| 18 | Plain path, all fields, `Token` | Topic URL, `x-` parameters, `text/plain`, body is the message, `Authorization` set |
| 19 | Message under 4096 bytes whose JSON exceeds 8192 (control characters) | Plain |
| 20 | 4000 `<` characters | JSON, not escaped |
| 21 | Plain path with `?x-title=cfg&delay=1h` | Templated title first, configured query intact |
| 22 | Plain path with no optional fields, with and without a configured query | No `x-` parameters, no stray `&` |
| 23 | Plain path from a sub-path URL, and from a server URL with a templated topic | `.../push/my-topic` |
| 24 | `https://h.example/push` with templated topic `t1` | POST `https://h.example/`, `topic` `push` (pins the change in 3.1) |
| 25 | `icon` `logo.png`, `ftp://h/i`, `HTTPS://h/i`; `" https://h/i "` | Sent without `icon`; trimmed and forwarded |
| 26 | Tags totalling 512 bytes; one byte more; first tag over 512; multi-byte | All kept; last dropped; no `tags`; counted in bytes |
| 27 | Plain-path send answered with an error status, and one failing in the transport | Error contains no title, token, topic or URL |
| 28 | `message` as number, object, list, boolean; `null` | `must be a string`, no request; sent |

Existing tests keep passing unchanged.

### Phase 2: implementation (`providers/ntfy/ntfy.go`)

As in section 3. Update the doc comments:

- Package, and `Send` (both publish paths).
- `Config.URL`: the topic URL; or, with a templated `topic`, the server root or a sub-path ending in
  `/`.
- `Config.Template`: `detailed` sends the same fields as `minimal`, so `Message.Data` is not shown; a
  custom template can put a value into `message`.
- `Config.CustomTemplate`: the allowed keys, `message` must be a string, other bad values are dropped
  or cut.

Update the URL descriptions in `register.go`.

### Phase 3: hardening

`go build`, `go vet`, `staticcheck`, the coverage script and `-race` on `providers/ntfy`. Every test
run goes inside `systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0` with a
`-timeout`.

Unit tests cannot show how ntfy reads a request, which is how this bug shipped. So also send through
the provider to a disposable `binwiederhier/ntfy:v2.39.0` container bound to `127.0.0.1`, with
attachments on (never `ntfy.sh`). Scratch code stays outside the repository.

- A normal message: title and message shown.
- 4096 bytes: delivered inline. 4097 bytes: delivered as an attachment with its title.
- A custom template with `"icon": "logo.png"`: delivered, without an icon.

### Phase 4: documentation (`docs/providers/ntfy.md`)

`URL` and template rows, including the trailing-slash rule; the allowed fields and what is dropped or
cut; the long-message behaviour (needs attachments enabled on the server, as today; title, tags,
click and icon then travel in the URL, as described in 3.3); the upgrade notes from 3.6.

## 5. Commit Slicing Strategy

One PR from `fix/ntfy-json-publish`. The URL change, payload filtering, field limits and plain-text
path go in one commit: without the last three, the URL change alone would turn some delivered
notifications into failures.

| # | Commit | Files | Depends on | Gate |
|---|---|---|---|---|
| 1 | `docs: add spec for the ntfy JSON publish fix` | `docs/plans/current_spec.md` | none | n/a |
| 2 | `fix(ntfy): publish JSON to the server root so title, priority and tags apply` | `providers/ntfy/ntfy.go`, `ntfy_test.go`, `register.go` | 1 | full Definition of Done, smoke test |
| 3 | `docs: describe how ntfy publishes and what templates may set` | `docs/providers/ntfy.md` | 2 | `sync-docs.sh` and `zensical build --strict` |

## 6. Acceptance criteria

- `go build ./...`, `go vet ./...` and `staticcheck ./...` are clean.
- `go test ./...` passes and `providers/ntfy` coverage is at least 85%.
- Changed doc comments match the behaviour; no exported API change.
- No `github.com/Wikid82/charon/*` import and no new dependency.
- The real-server checks in Phase 3 pass.
- `Config` is unchanged, so existing topic URLs need no edits.

## 7. Risks

| Risk | Handling |
|---|---|
| Sub-path server URL without trailing slash plus templated topic: body and token go to `https://h/` | Release note, docs, `Config.URL` comment, test 24 |
| Server `message-size-limit` below 4096: a message between that limit and 4096 goes as JSON and gets 500 (attachments on, retried) or 400 | Accepted; unusual setting. Documented. |
| Server limit above 4096: long messages take the plain path | No loss; same content |
| Oversize notifications put title, tags, click and icon in the URL | Only when oversize. Documented (3.3). |
| Dropped or cut fields are silent; the provider has no logger | Documented; save-time checks belong to the host |
| A custom `URLValidator` or proxy that restricts paths now sees the root | Release note |
| A sub-path proxy that does not forward POSTs on the prefix itself | Release note |
| A sequence-ID or `/publish` URL now fails (404) | Release note; niche form |
| Operators relied on template keys such as `actions` having effect | They had none before this fix (raw text) |

## 8. Decisions for the maintainer

| # | Question | Recommendation and reason | Alternatives |
|---|---|---|---|
| 1 | Long messages | **Plain-text publish to the topic URL.** Keeps today's delivery, nothing lost, avoids the ntfy 500. Costs a second code path. | Local error (delivered today, failing after). Truncate (silent loss, and the limit is server-specific). Always publish with query parameters (one path, no URL split, but every title lands in access logs). |
| 2 | Which fields may a template set | **`title`, `message`, `priority`, `tags`, `click`, `icon`, `markdown`; drop the rest silently.** `email` and `call` have real side effects and can cost money; none of the dropped keys works today. Rejecting unknown keys would break the built-in templates. Adding a key later is additive. | Also `actions` and `attach`. Pass everything through. |
| 3 | `detailed` template's `data` | **Drop it.** ntfy has no field for it, and folding it in needs a text format nobody has asked for and pushes messages towards the limit. `detailed` users with their own `Data` lose it; a custom template can put a value into `message`. | Append it to `message`. |
| 4 | URL with no topic | **Allow it when the template supplies `topic`.** It works today for a root URL or one ending in `/`. | Always reject, as a simpler rule. |
| 5 | Optional field with a wrong type or value | **Drop it and send the rest.** Never worse than today, since no field is applied now, and an alert still arrives. `message` stays strict. | Fail locally, naming the field: the mistake is visible, but a notification that is delivered today stops arriving. Convert `"high"` and `"a,b"` (a dialect to maintain). |

## 9. Charon follow-up

All of this is Charon-side work; none of it changes Hermes. Checked against
`/home/jeremy/Server/Projects/Charon` (`development`). `notify_provider_adapter.go` already passes
`url` and `token` straight through, so dispatch needs no code change for the URL.

- **Bump Hermes** in `backend/go.mod` (currently `v0.6.3`) to the release with this fix.
- **Fix two tests** in `backend/internal/services/notification_service_test.go`:
  `..._TestProvider_NtfyUsesNotifyPath` and `..._SendExternal_NtfyUsesNotifyPath` use `server.URL`,
  which has no topic, so they will fail. Add a topic and assert request path `/` and the body's
  `topic`.
- **`detailed` loses host details.** ntfy has no `NativeDetailedTemplate` flag, so
  `resolveTemplateFields` rewrites `detailed` into `legacyDetailedTemplate`, whose `host`,
  `host_ip`, `service_count`, `services` and `data` keys will now be dropped. To keep them visible,
  give ntfy its own template that puts them into `message` (they are `nil` for most events, so guard
  each). Setting the flag instead only makes the selector honest: it renders the same as `minimal`
  and still shows none of them. This template is optional: the host-down message body already has
  the host name, IP, service count and service names (`uptime_service.go`), and batched alerts list
  names and reasons. What disappears is mainly each monitor's ID and URL.
- **Preview.** `RenderTemplate` has its own `detailed` template, so an ntfy preview would show
  fields that are no longer sent.
- **Save-time checks.** `validateCustomProviderTemplate` checks Apprise and Pinglet payloads, not
  ntfy. Require a string `message`. Optionally flag a bad `priority`, `tags` or `icon`: Hermes drops
  them silently, so this is where a user would learn of it. A send error is only logged by
  `dispatchViaNotify`; the Test action does return it.
- **Release note and docs** (the Ntfy section of `docs/features/notifications.md`, the ntfy
  manual-testing doc): the URL form, the proxy path (POST to the root or sub-path) and the dropped
  keys. Both template examples in that section set `"topic"`, which is ignored when the URL names a
  topic, so remove the line.
- **URL parameters** (release note): `message`, `filename` and `template` parameters on an ntfy URL
  are now ignored, and with templating on so is any parameter containing `{{` (section 3.5). A URL
  that used templating to shorten long messages now needs attachments enabled on the server, or a
  custom template that shortens `message`.
- **Optional:** reject an ntfy URL with no topic on save, while still allowing a root or
  trailing-slash URL with a custom template that sets `topic`.
