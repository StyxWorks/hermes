# Webhook

`providers/webhook` is the generic/custom webhook provider: it renders a JSON template and sends it
to an arbitrary destination, as JSON or as [form fields](#form-bodies), with no provider-specific
payload requirements and no destination host allowlist (unlike Discord/Slack). It can send your own
request headers, for endpoints that authenticate with one, and can use `POST` or `PUT`.

## Config

| Field | Required | Description |
|---|---|---|
| `URL` | Yes | The arbitrary destination to send the rendered payload to. The `transport.Wrapper`'s `URLValidator` is the only SSRF gate — there is no host allowlist. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`. In JSON mode any valid JSON is accepted, with no field requirements. In form mode the output must be a JSON object. |
| `Headers` | No | Extra request headers, one `Name: value` per line. The values are secrets; see [Request headers](#request-headers). |
| `Method` | No | `"POST"` or `"PUT"`, matched exactly. Empty means `"POST"`. See [Method](#method). |
| `BodyFormat` | No | `"json"` or `"form"`, matched exactly. Empty means `"json"`. See [Form bodies](#form-bodies). |

The registry keys are `url`, `template`, `custom_template`, `headers`, `method` and `body_format`, all
strings.

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := webhook.New(webhook.Config{
	URL: "https://example.com/hooks/incoming",
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("webhook", map[string]any{
	"transport": wrapper,
	"url":       "https://example.com/hooks/incoming",
})
```

With request headers and `PUT`:

```go
sender := webhook.New(webhook.Config{
	URL: "https://example.com/hooks/incoming",
	Headers: "Authorization: Bearer not-a-real-token\n" +
		"X-Api-Key: not-a-real-key",
	Method: "PUT",
}, wrapper)
```

```go
sender, err := notify.New("webhook", map[string]any{
	"transport": wrapper,
	"url":       "https://example.com/hooks/incoming",
	"headers":   "Authorization: Bearer not-a-real-token\nX-Api-Key: not-a-real-key",
	"method":    "PUT",
})
```

## Form bodies

Set `BodyFormat` (`body_format`) to `"form"` for an endpoint that reads
`application/x-www-form-urlencoded` rather than JSON. The template is rendered as usual, must produce
one JSON object, and each top-level key becomes a field:

| JSON value | Form field |
|---|---|
| string | the decoded string (an empty string gives `name=`) |
| number | as written in the rendered JSON, with no float rounding |
| `true`, `false` | `true`, `false` |
| `null` | not sent |
| object, array | one field holding the compacted JSON text |

Fields are sorted by name, a space is sent as `+`, and a repeated key keeps its last value. `{}`, or
an object whose values are all `null`, sends an empty body.

The built-in templates give these fields:

| `Template` | Fields |
|---|---|
| `"minimal"` | `event`, `message`, `time`, `title` |
| `"detailed"` | `data` (JSON text, not sent when `Message.Data` is nil), `event`, `message`, `time`, `title` |

For other names or flat fields, use a custom template:

```go
sender := webhook.New(webhook.Config{
	URL:        "https://hooks.example.com/notify.php",
	BodyFormat: "form",
	Template:   "custom",
	CustomTemplate: `{"subject": {{toJSON .Title}}, "text": {{toJSON .Message}},` +
		` "service": {{toJSON .Data.service}}}`,
}, wrapper)
```

```go
sender, err := notify.New("webhook", map[string]any{
	"transport":   wrapper,
	"url":         "https://hooks.example.com/notify.php",
	"body_format": "form",
	"template":    "custom",
	"custom_template": `{"subject": {{toJSON .Title}}, "text": {{toJSON .Message}},` +
		` "service": {{toJSON .Data.service}}}`,
})
```

### Inserting values

**Always insert values with `toJSON`.** A value written into the template any other way, such as
`"{{.Title}}"`, can break the JSON, or close its string and add keys of its own. In form mode those
are extra fields, and a repeated key overrides the earlier value.

`{{toJSON .Data}}` as the whole template lets the message data choose the field names. Use it only if
you control every key in `Data`. With a nil `Data` it renders `null`, and `Send` fails in form mode.

### Content-Type, errors and size

- The request has `Content-Type: application/x-www-form-urlencoded`. A `Content-Type` line in
  `Headers` may add parameters (`; charset=utf-8`) but not name another type, and must parse.
- `Send` returns `form payload must be a JSON object` for any other JSON value, and
  `invalid JSON payload` for invalid JSON. Nothing is sent.
- The 256 KiB request limit (`transport.MaxRequestBodyBytes`) applies to the encoded body. Encoding
  can make non-ASCII text and punctuation up to three times larger, so a message that fits as JSON
  can be too large as a form. It is not truncated.
- `PUT`, retries and followed redirects send the same encoded body.
- A form response body is not parsed, so no excerpt is taken from one.

### Secrets in the body

Some endpoints expect a field such as `token=...`. The only way to send one is to write it in
`CustomTemplate`, which is not a secret setting: a UI built from `notify.Describe` shows it unmasked,
errors about the template or payload can quote it, and it is kept out of a provider's error excerpt
only if it is at least 8 characters long (with the limits in
[SECURITY.md](../../SECURITY.md#scope)). Where the endpoint allows, put the credential in `Headers` or
in the URL instead (`token`, `auth`, `apikey` and `api_key` query parameters are rejected).

## Request headers

### Format

- One `Name: value` per line, split at the first colon, so a value can hold colons.
- Space around each line, name and value is removed. Blank lines are ignored, and `\r\n` line
  endings work.
- A name must be an HTTP token (no spaces or non-ASCII characters) and must not be repeated, ignoring
  case.
- A value must be non-empty and hold no control character except tab.
- At most 32 headers, and 8 KiB (8192 bytes) of names and values together.
- Names are canonicalised as by `http.CanonicalHeaderKey`: `X-API-KEY` is sent as `X-Api-Key`. A
  server that matches header names case-sensitively will not match another spelling.
- `Content-Type`, `Accept` and `User-Agent` replace the provider's own. `Content-Type` never changes
  the body. In JSON mode any value is accepted and the body is still the rendered JSON. In form mode
  it must be `application/x-www-form-urlencoded`, with or without parameters; see
  [Form bodies](#form-bodies).

**Reject newlines in any untrusted value that you place into `Headers`.** A newline starts another
header line. That line is checked by the same rules, but it is still a header you did not intend.

### Rejected names

These are rejected ignoring case:

| Group | Names |
|---|---|
| Routing and framing | `Host`, `Content-Length`, `Transfer-Encoding`, `Trailer` |
| Hop-by-hop | `Connection`, `Keep-Alive`, `TE`, `Upgrade`, `Proxy-Connection`, `Proxy-Authenticate`, `Proxy-Authorization` |
| Protocol behaviour | `Expect`, `Accept-Encoding`, `Content-Encoding` |
| Cloud metadata | `Metadata`, `Metadata-Flavor`, `X-Google-Metadata-Request`, `X-Aws-Ec2-Metadata-Token`, `X-Aws-Ec2-Metadata-Token-Ttl-Seconds`, `X-Aliyun-Ecs-Metadata-Token`, `X-Aliyun-Ecs-Metadata-Token-Ttl-Seconds`, `Metadata-Token`, `Metadata-Token-Expiry-Seconds`, `X-Identity-Header` |

Rejecting the metadata names is partial defence in depth only. Your `URLValidator`, and dial-time
address checks in your `ClientFactory`, are what keep requests away from metadata services.

`Authorization` and `Cookie` are allowed. So is `X-HTTP-Method-Override` (and similar names): a
server that honours it can treat the request as another method than `Method`.

### Secrecy

- Every value except those of `Content-Type`, `Accept` and `User-Agent` is treated as a secret. Mask
  it in your UI and store it sealed.
- If an error response repeats one, the provider's error excerpt is left out; the status is still
  reported. This has limits: see [SECURITY.md](../../SECURITY.md#scope). For example, only one level
  of credential is extracted: with `Authorization: Token token=abc12`, a server that echoes `abc12`
  alone has it shown.
- A very short value, such as `1`, can withhold an otherwise useful excerpt, because the message
  holds it by chance.
- Errors about a rejected header never quote the name or value. They give a fixed reason, with the
  line number unless the limit on the number or total size of headers is what failed.

### Redirects and plain HTTP

Headers are sent on every retry. Only `307` and `308` redirects within the original origin (or an
`http` to `https` upgrade on the default ports) are followed, and they keep the headers. Another host
(subdomains included), another port and `https` to `http` are refused before anything is sent. A
`ClientFactory` whose transport follows redirects itself is outside this guarantee. See
[Redirects](../INTEGRATION.md#redirects).

With `transport.WithAllowHTTP(true)` and an `http` URL, the headers travel in clear text.

### Fixed idempotency keys

A header holds the same value for every message. With a fixed `Idempotency-Key` (or similar), the
endpoint may treat every later message as a duplicate and drop it.

## Method

`PUT` changes only the method. A failed send is retried with the same method, headers and body, as
are followed redirects. Whether a repeated `PUT` is harmless depends on the URL: it is idempotent
only if the URL identifies the operation.

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `url`: missing, not an `http` or `https` URL with a host, or with userinfo or a fragment.
- `headers`: a line without a colon, an invalid or rejected name, an empty value or one with a
  control character, a repeated name, more than 32 headers, or more than 8 KiB.
- `method`: anything but empty, `"POST"` or `"PUT"` (`"put"` is rejected).
- `body_format`: anything but empty, `"json"` or `"form"` (`"Form"` is rejected).
- `headers`, in form mode: a `Content-Type` that is not `application/x-www-form-urlencoded`.

## Notes / caveats

- No destination allowlist: the `transport.Wrapper`'s `URLValidator` (default or your own) is the
  entire SSRF boundary for this provider. If you accept the destination URL from an untrusted
  caller, make sure your `URLValidator` policy reflects that.
- `webhook.RenderPreview(tmplStr, msg)` renders a template against a message without dispatching
  it — useful for a provider-editor UI that wants to validate a custom template (for any of the
  JSON-payload provider types, not just this one) before saving it. For a form webhook it shows the
  JSON before form encoding, and does not check that it is an object.
- `webhook.MinimalTemplate`/`webhook.DetailedTemplate` re-export the module's built-in templates as
  package-level constants, if you want to start a `CustomTemplate` from one of them.
