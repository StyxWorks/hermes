# Trigv

`providers/trigv` publishes a message to a [Trigv](https://trigv.com) channel (hosted push). One
`Sender` publishes to one channel.

What this page says about Trigv's side comes from [Trigv's documentation](https://trigv.com/docs/api/).
The provider has not been verified against a live Trigv account.

## Config

| Field | Required | Description |
|---|---|---|
| `APIKey` | Yes | A Trigv API key with the `events:write` scope, sent as `Authorization: Bearer <key>`. |
| `Channel` | Yes | The slug of the channel to publish to: case-sensitive, at most 120 characters. |
| `BaseURL` | No | Overrides the Trigv API base (default `https://api.trigv.com`): an `http` or `https` URL with a host, without userinfo, query or fragment. `/v1/events` is appended. |
| `Level` | No | Default level: `"info"`, `"success"`, `"warning"` or `"error"`, in any case. Empty omits the field, and Trigv's default is `info`. A `level` produced by a custom template wins. |
| `DeliveryUrgency` | No | Default delivery urgency: `"standard"` or `"time_sensitive"`, in any case. Empty omits the field, and Trigv's default is `standard`. A `delivery_urgency` produced by a custom template wins. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` (adds `event_type`) or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`; must render a JSON object. See [Custom templates](#custom-templates). |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := trigv.New(trigv.Config{
	APIKey:          os.Getenv("TRIGV_API_KEY"), // such as "trgv_not-a-real-key"; load from your secret store
	Channel:         "general",
	Level:           "warning",        // optional: info | success | warning | error
	DeliveryUrgency: "time_sensitive", // optional: standard | time_sensitive
}, wrapper)
if err := sender.Send(ctx, msg); err != nil {
	// Errors never contain APIKey, but do not log the Config itself.
	// The push may still have been delivered: see "Errors after delivery".
	log.Printf("trigv send failed: %v", err)
}
```

Registry form:

```go
sender, err := notify.New("trigv", map[string]any{
	"transport":        wrapper,
	"api_key":          os.Getenv("TRIGV_API_KEY"),
	"channel":          "general",
	"level":            "warning",
	"delivery_urgency": "time_sensitive",
})
```

## Payload

| Template | Sends from the `Message` |
|---|---|
| minimal (default) | `Body` as `description`, `Title` as `title`. |
| detailed | The same, and `EventType` as `event_type` when it is not empty. |

The provider adds `channel`, a new `idempotency_key`, and `level` and `delivery_urgency` when they
are set.

- `Message.Data` and `Message.Timestamp` are **not sent** by either built-in template, and `Data` is
  not folded into the description.
- Only `detailed` sends `EventType`. Trigv's limit is 120 characters; a longer value is sent as is,
  and Trigv rejects it.

### Title

Trigv requires a title.

- A title that is not blank is sent as is.
- Otherwise it is derived from the description: the first line that is not blank, trimmed and cut to
  255 characters, with no ellipsis. The description is unchanged.
- With neither a title nor a description that is not blank, `Send` returns an error and sends
  nothing.
- A title with an empty body is valid: `description` is omitted.

Your text is never cut: a title over 255 characters or a description over 1000 is sent as is, and
Trigv rejects it. Only a derived title is shortened.

## Custom templates

The template receives `.Title`, `.Message` (`Message.Body`), `.Time`, `.EventType` and `.Data`, plus
the `toJSON` helper, within the shared [template limits](../INTEGRATION.md#template-limits).

```go
const trigvTemplate = `{
	"title": {{toJSON .Title}},
	"message": {{toJSON .Message}}
	{{- with .Data.url}}, "url": {{toJSON .}}{{end}}
	{{- with .Data.image_url}}, "image_url": {{toJSON .}}{{end}}
}`

sender := trigv.New(trigv.Config{
	APIKey:         os.Getenv("TRIGV_API_KEY"),
	Channel:        "general",
	Template:       "custom",
	CustomTemplate: trigvTemplate,
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Build failed",
	Body:  "main is red",
	Data:  map[string]any{"url": "https://ci.example.com/builds/42"},
})
```

| Key | Behaviour |
|---|---|
| `title` | A string. Left out or blank, it is derived from the rendered description, **not** from `Message.Title`: set `"title": {{toJSON .Title}}` to use the caller's. |
| `message`, `description` | The same field: `message` is sent as `description`. A string. Setting both is an error. |
| `body` | Not an alias. Without `message` or `description` it is an error. **Beside either one, Trigv ignores it** and its text is not shown. |
| `level`, `delivery_urgency` | Win over the configured defaults. Must be one of the values above, in lower case. |
| `url`, `image_url` | Passed through. Trigv's limit is 2048 characters each. |
| `event_type` | Passed through. |
| `channel`, `idempotency_key` | **Overwritten**, whatever the template sets. |

- For `title`, `message`, `description`, `body`, `level` and `delivery_urgency`, `null` or `""`
  counts as not set.
- Every other key passes through to Trigv. Trigv documents that it ignores unknown fields, but
  rejects `api_key` and `icon` with a 422.

## Retries and errors

Under the default retry policy `Send` makes at most 3 requests, all with the same idempotency key.
A status below 300, except 101, is success (Trigv documents `202` for a new event and `200`
for one already stored); the response body is discarded.

| Case | Retried | `Send` returns |
|---|---|---|
| Network error or client timeout before the response headers | Yes | `nil` if a retry succeeds, otherwise `outbound request failed: <reason>` |
| Response body over 1 MiB or not readable, status below 300 except 101 | No | `nil`, even if the context ended during the read |
| The same, any other status, context live | `429` and `5xx` only | `provider returned status N`, without `<message>`, if it persists |
| `429`, `503` and other `5xx` | Yes | `provider returned status N: <message>` if it persists |
| `409` (another request is delivering the key) | No | `provider returned status 409: <message>` |
| `401`, `403`, `404` (unknown or inactive channel), `422` | No | `provider returned status N: <message>` |
| Context ends, unless a status below 300 has arrived | No | Normally an error matching `context.Canceled` or `context.DeadlineExceeded` |

These errors start with `failed to send trigv notification:`. `<message>` is a short excerpt of
Trigv's `message` field (the `errors` object of a 422 is not shown). It is left out, leaving the
status, if it could repeat the API key or the text you sent: see the `transport.Wrapper.Send` doc
comment.

### `Retry-After` is not honoured

Trigv asks for it on `429` and `503`; the provider ignores it on both. Retries follow within about a
second, so a longer wait normally ends in an error after three requests. `transport.WithRetryPolicy`
changes the attempts and backoff, for every sender sharing the `Wrapper`.

### Errors after delivery

`Send` can return an error for a push that was delivered. For example, the request can time out, or
the context can end, before Trigv's response arrives, and a retry after an ambiguous failure can get
`409` while the earlier attempt is still being delivered. See also
[Cancellation and deadlines](../INTEGRATION.md#cancellation-and-deadlines).

**Calling `Send` again can push twice.** Each call uses a new idempotency key, which is not exposed
and cannot be chosen, so Trigv sees a new event. Its "retry with the same `idempotency_key`" advice
cannot be followed from outside `Send`.

### Rate limit

Trigv documents 60 requests per minute per workspace. Each retry is a request, and the provider does
no rate limiting of its own.

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. A missing `transport` and wrong Go types are checked
by `notify.New` only.

- `channel`, `api_key`: missing; or a `channel` over 120 characters.
- `level`, `delivery_urgency`: an unknown value.
- `base_url`: not an `http` or `https` URL with a host, or with userinfo, a query or a fragment.

Neither the key format nor the channel slug is checked. Templates are not checked until `Send`.

## Notes / caveats

- Never log `APIKey` or print a `Config`.
- A nil error does not prove that a device received the push: the response is discarded.
- `BaseURL` is for a test or compatible server. It is not a sign that Trigv can be self-hosted:
  Trigv documents no such deployment. The API key is sent to it, and the resulting URL still goes
  through your `URLValidator`.
- Redirects to another origin are not followed; see
  [Redirects](../INTEGRATION.md#redirects).
