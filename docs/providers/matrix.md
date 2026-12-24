# Matrix

`providers/matrix` sends a message to a [Matrix](https://matrix.org/) room through a homeserver's
Client-Server API, as one `m.room.message` event.

**Messages are not end-to-end encrypted, even in encrypted rooms.** The provider does not detect
encryption; a homeserver can accept the unencrypted event, and can then read its text. Encryption is
tracked in [issue #199](https://github.com/StyxWorks/hermes/issues/199).

## Config

| Field | Required | Description |
|---|---|---|
| `HomeserverURL` | Yes | Base URL of the homeserver's Client-Server API, e.g. `https://matrix.example.org`, optionally with a sub-path. Userinfo, a query and a fragment are rejected. |
| `RoomID` | Yes | Room ID, e.g. `!abc123:example.org`, or `!abc123` in newer room versions. Must start with `!` and be at most 255 bytes. Room aliases (`#name:server`) are not supported. |
| `AccessToken` | Yes | Access token of the sending account, sent as `Authorization: Bearer <token>`. |
| `MsgType` | No | `"m.text"` (default) or `"m.notice"`. |
| `Template` | No | JSON payload shape: `"minimal"` (default), `"detailed"`, or `"custom"` (uses `CustomTemplate`). An empty or unknown value with a non-empty `CustomTemplate` uses the custom one. |
| `CustomTemplate` | No | A Go `text/template` string; see [Custom templates](#custom-templates). |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := matrix.New(matrix.Config{
	HomeserverURL: "https://matrix.example.org",
	RoomID:        "!abc123:example.org",
	AccessToken:   os.Getenv("MATRIX_ACCESS_TOKEN"),
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("matrix", map[string]any{
	"transport":      wrapper,
	"homeserver_url": "https://matrix.example.org",
	"room_id":        "!abc123:example.org",
	"access_token":   os.Getenv("MATRIX_ACCESS_TOKEN"),
	"msg_type":       "m.text",
})
```

The registry also reads `template` and `custom_template`.

## What is sent

With a title and a body, the event's `body` is the two joined by a newline, and `formatted_body` is
the title in `<strong>`, then the body, both HTML-escaped, with line breaks turned into `<br>`. With
only a body, no HTML is sent. `Send` returns an error if there is nothing to show.

Every event carries an empty `m.mentions`, so text such as `@room` in an alert mentions nobody.

`"detailed"` sends the same content as `"minimal"`: `Message.Data` is not shown.

## Custom templates

The template must render a JSON object with a string `message` (or `body`, which wins when present).
It may also set `title` and `formatted_body`. Other keys are dropped.

`formatted_body` is HTML and is sent as written: escaping is your job. Build it from `html` values
and pass the whole string to `toJSON`:

```go
sender := matrix.New(matrix.Config{
	HomeserverURL: "https://matrix.example.org",
	RoomID:        "!abc123:example.org",
	AccessToken:   os.Getenv("MATRIX_ACCESS_TOKEN"),
	Template:      "custom",
	CustomTemplate: `{
		"message": {{toJSON (printf "%s\n%s" .Title .Message)}},
		"formatted_body": {{toJSON (printf "<h4>%s</h4><p>%s</p>" (html .Title) (html .Message))}}
	}`,
}, wrapper)
```

- Never write `{{html .Message}}` inside a quoted JSON string. `html` escapes for HTML only, so a
  backslash or line break in the value breaks or changes the JSON.
- Line breaks in a value are not turned into `<br>`, and HTML clients collapse runs of spaces.
- When `formatted_body` is non-empty, `title` is not sent: include the title in both `message` and
  `formatted_body`, as above.

## Notes / caveats

**Room and account**

- Only a room ID works. In Element it is under the room's settings, "Advanced", "Internal room ID".
- The account must already have joined the room; the provider does not join rooms or accept invites.
- Use a dedicated bot account. An account is not notified of its own messages.
- The access token is not refreshed, and some homeservers issue short-lived ones. It is a secret:
  don't log headers, and don't print a `Config`.
- `m.notice` is meant for bots, but Matrix's default push rules do not notify for it.

**Homeserver URL and network**

- `HomeserverURL` is the base URL, not the server name: no `.well-known` discovery is done. Do not
  append `/_matrix/client`; the provider adds the API path.
- A sub-path holding both `%2F` and a character that needs escaping (such as `é`) must be written
  fully escaped, or `%2F` is sent as `/`.
- The built-in validator rejects private addresses, so a homeserver on a private network needs your
  own `URLValidator`. For example, one that allows a single host:

  ```go
  func allowHomeserver(rawURL string, _ bool) (string, error) {
  	u, err := url.Parse(rawURL)
  	if err != nil || u.Scheme != "https" || u.Host != "matrix.internal.example:8448" {
  		return "", errors.New("destination not allowed")
  	}
  	return rawURL, nil
  }

  wrapper := transport.NewWrapper(transport.WithURLValidator(allowHomeserver))
  ```

  See the README's
  ["Bringing your own SSRF policy"](../../README.md#bringing-your-own-ssrf-policy) section.
- With the built-in validator, plain HTTP needs `transport.WithAllowHTTP(true)`. It sends the access
  token in clear, and the same option also allows loopback destinations.

**Delivery**

- Each `Send` uses a new transaction ID, which its retries reuse. A second `Send` after an ambiguous
  failure (a timeout, say) can post a duplicate.
- `Retry-After` is ignored. The default short backoff may not outlast a homeserver's send rate limit
  (Synapse has one, for example), and `Send` then returns an error.
- The homeserver enforces the event size limit (65536 bytes for the whole event); the provider does
  not truncate. With a title, the text is carried twice, in `body` and `formatted_body`.

**Errors**

- The Matrix `errcode` is not surfaced.
- The server's `error` text is left out, leaving only the status, when it shares 8 or more
  consecutive characters with a secret of the request. For Matrix that includes the room ID (so
  often the server name) and the event type `m.room.message`. See the doc comment of
  `transport.Wrapper.Send`.
