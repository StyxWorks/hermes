# Matrix

`providers/matrix` sends a message to a [Matrix](https://matrix.org/) room through a homeserver's
Client-Server API, as one `m.room.message` event, or, with [encryption](#end-to-end-encryption) turned
on, one `m.room.encrypted` event.

**Messages are not end-to-end encrypted, even in encrypted rooms, unless you set `Encrypt` and supply
an `Encryptor`.** The provider does not detect encryption; a homeserver can accept the unencrypted
event, and can then read its text. An encryptor ships as a separate, experimental module,
[`providers/matrix/e2ee`](#the-e2ee-module).

## Config

| Field | Required | Description |
|---|---|---|
| `BaseURL` | Yes | Base URL of the homeserver's Client-Server API, e.g. `https://matrix.example.org`, optionally with a sub-path. Userinfo, a query and a fragment are rejected. |
| `RoomID` | Yes | Room ID, e.g. `!abc123:example.org`, or `!abc123` in newer room versions. Must start with `!` and be at most 255 bytes. Room aliases (`#name:server`) are not supported. |
| `AccessToken` | Yes | Access token of the sending account, sent as `Authorization: Bearer <token>`. |
| `MsgType` | No | `"m.text"` (default) or `"m.notice"`. |
| `Template` | No | JSON payload shape: `"minimal"` (default), `"detailed"`, or `"custom"` (uses `CustomTemplate`). An empty or unknown value with a non-empty `CustomTemplate` uses the custom one. |
| `CustomTemplate` | No | A Go `text/template` string; see [Custom templates](#custom-templates). |
| `Encrypt` | No | Turns on end-to-end encryption. If the message cannot be encrypted, `Send` returns an error and sends nothing. |
| `Encryptor` | With `Encrypt` | Your `matrix.Encryptor`; see [End-to-end encryption](#end-to-end-encryption). Ignored by the typed constructor when `Encrypt` is false. |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := matrix.New(matrix.Config{
	BaseURL:     "https://matrix.example.org",
	RoomID:      "!abc123:example.org",
	AccessToken: os.Getenv("MATRIX_ACCESS_TOKEN"),
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("matrix", map[string]any{
	"transport":    wrapper,
	"base_url":     "https://matrix.example.org",
	"room_id":      "!abc123:example.org",
	"access_token": os.Getenv("MATRIX_ACCESS_TOKEN"),
	"msg_type":     "m.text",
})
```

The registry also reads `template`, `custom_template`, `encrypt` and `encryptor`.

`base_url` was renamed from `homeserver_url` in v0.10.0 (`Config.HomeserverURL` is now
`Config.BaseURL`); the registry rejects the old key.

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
	BaseURL:     "https://matrix.example.org",
	RoomID:      "!abc123:example.org",
	AccessToken: os.Getenv("MATRIX_ACCESS_TOKEN"),
	Template:    "custom",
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

## End-to-end encryption

Encryption is off by default. You turn it on with `Encrypt` and a `matrix.Encryptor`, which does all
the Olm and Megolm work: device keys, sessions, key sharing, and deciding who gets a key. Use the
`e2ee` module, or write your own.

### The `e2ee` module

`github.com/styxworks/hermes/providers/matrix/e2ee` is a Go module of its own, so the root module
gets none of its dependencies, some of which are MPL-2.0 (`maunium.net/go/mautrix`,
`go.mau.fi/util`).

```sh
go get github.com/styxworks/hermes/providers/matrix/e2ee
```

It is **experimental**: no homeserver other than a local Synapse has been tried. There, an Element Web
device that was offline while 60 messages were sent, each by a new process, could read all of them
afterwards.

Read [its README](../../providers/matrix/e2ee/README.md) first: the bot needs a recovery key and a
new device of its own, and the README covers the `Store` you implement, who gets a key, and the
limits room members can exhaust.

```go
encryptor, err := e2ee.New(e2ee.Config{
	Wrapper:   wrapper,
	Store:     store,     // your e2ee.Store
	PickleKey: pickleKey, // at least 32 random bytes; secret
	OnSkipped: func(_ context.Context, s e2ee.Skipped) { // safe for concurrent use
		log.Printf("no Matrix room key for %s %s: %s", s.UserID, s.DeviceID, s.Reason)
	},
	AllowedUsers: []string{"@alice:example.org"},
})
if err != nil {
	return err
}

// Cross-signs the device. RecoveryKey is needed the first time.
if err := encryptor.Setup(ctx, e2ee.SetupRequest{
	HomeserverURL: "https://matrix.example.org",
	AccessToken:   os.Getenv("MATRIX_ACCESS_TOKEN"),
	RecoveryKey:   os.Getenv("MATRIX_RECOVERY_KEY"),
}); err != nil {
	return err
}
```

Inject it through either constructor:

```go
sender := matrix.New(matrix.Config{
	BaseURL:     "https://matrix.example.org",
	RoomID:      "!abc123:example.org",
	AccessToken: os.Getenv("MATRIX_ACCESS_TOKEN"),
	Encrypt:     true,
	Encryptor:   encryptor,
}, wrapper)
```

```go
sender, err := notify.New("matrix", map[string]any{
	"transport":    wrapper,
	"base_url":     "https://matrix.example.org",
	"room_id":      "!abc123:example.org",
	"access_token": os.Getenv("MATRIX_ACCESS_TOKEN"),
	"encrypt":      true,
	"encryptor":    encryptor,
})
```

### What `Send` does with `Encrypt` set

- It never falls back to plain text. A missing or nil `Encryptor` (including a nil pointer, map,
  slice, channel or function in the interface) is an error before anything is rendered or sent.
- An error from the encryptor is returned wrapped (`failed to encrypt matrix message: ...`), and the
  provider sends nothing.
- The result must be a JSON object with no fields but `algorithm`, `ciphertext`, `sender_key`,
  `session_id` and `device_id`, each a string. `algorithm` must be `m.megolm.v1.aes-sha2`, and
  `ciphertext` non-empty, unpadded standard base64. Anything else is an error. What passed the check
  is re-encoded and sent.
- That check catches mistakes such as echoing the content back. It cannot tell whether the ciphertext
  is really encrypted, or whether anyone in the room can read it: both are the encryptor's job, as is
  checking that the room is encrypted.
- Retries within one `Send` reuse the ciphertext and transaction ID.

In the registry, `encrypt` and `encryptor` are strict, `nil` included: `encrypt` must be a
`bool` (`"true"` and `nil` are errors), an `encryptor` key that is present must hold a non-nil
`matrix.Encryptor`, even with encryption off, and `encrypt: true` without one is an error.

### Writing your own encryptor

```go
type Encryptor interface {
	Encrypt(ctx context.Context, req EncryptRequest) (json.RawMessage, error)
}

type EncryptRequest struct {
	HomeserverURL string          // base URL, no trailing slash; NOT checked by the URLValidator
	AccessToken   string          // secret
	RoomID        string          // validated
	Content       json.RawMessage // the plain m.room.message content
}
```

A skeleton, with your encryption code behind the `seal` field:

```go
// encryptedContent is what Send accepts: these fields only, all strings.
type encryptedContent struct {
	Algorithm  string `json:"algorithm"` // "m.megolm.v1.aes-sha2"
	Ciphertext string `json:"ciphertext"`
	SenderKey  string `json:"sender_key"`
	SessionID  string `json:"session_id"`
	DeviceID   string `json:"device_id"`
}

type hostEncryptor struct {
	wrapper *transport.Wrapper
	// seal is your Olm/Megolm code. It reaches the homeserver only through
	// client, and must be safe for concurrent use.
	seal func(ctx context.Context, client *http.Client, req matrix.EncryptRequest) (encryptedContent, error)
}

var _ matrix.Encryptor = (*hostEncryptor)(nil)

func (e *hostEncryptor) Encrypt(ctx context.Context, req matrix.EncryptRequest) (json.RawMessage, error) {
	client, err := e.wrapper.HTTPClient(req.HomeserverURL, transport.HTTPClientLimits{})
	if err != nil {
		return nil, err
	}
	content, err := e.seal(ctx, client, req)
	if err != nil {
		return nil, err
	}
	return json.Marshal(content)
}
```

Set it as `Config.Encryptor` (or `"encryptor"`) as above, for example
`&hostEncryptor{wrapper: wrapper, seal: seal}`, where `seal` is your function.

- `HomeserverURL` has only had its form checked. Reach it only through
  `(*transport.Wrapper).HTTPClient` or an equivalent guard. If you wrap that client's `Transport`,
  forward `CloseIdleConnections`; never replace it.
- Honor `ctx`: `Send` waits for `Encrypt` to return.
- Keep secrets, including `AccessToken`, out of errors and logs. Errors from the client above can
  quote URLs.

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `base_url`: missing, not an `http` or `https` URL with a host, or with userinfo, a query or a
  fragment. The old `homeserver_url` key is reported under `base_url`.
- `room_id`: missing, not starting with `!`, or over 255 bytes.
- `access_token`: missing.
- `msg_type`: not `m.text` or `m.notice` (case-sensitive).
- `encrypt`, `encryptor`: see [What `Send` does with `Encrypt` set](#what-send-does-with-encrypt-set).

## Notes / caveats

**Room and account**

- Only a room ID works. In Element it is under the room's settings, "Advanced", "Internal room ID".
- The account must already have joined the room; the provider does not join rooms or accept invites.
- Use a dedicated bot account. An account is not notified of its own messages.
- The access token is not refreshed, and some homeservers issue short-lived ones. It is a secret:
  don't log headers, and don't print a `Config`.
- `m.notice` is meant for bots, but Matrix's default push rules do not notify for it.

**Base URL and network**

- `BaseURL` is the base URL, not the server name: no `.well-known` discovery is done. Do not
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
  often the server name) and the event type (`m.room.message` or `m.room.encrypted`). See the doc comment of
  `transport.Wrapper.Send`.
