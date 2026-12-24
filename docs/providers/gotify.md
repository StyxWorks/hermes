# Gotify

`providers/gotify` pushes a message to a self-hosted [Gotify](https://gotify.net/) server's message
endpoint.

## Config

| Field | Required | Description |
|---|---|---|
| `BaseURL` | Yes | The Gotify server address, e.g. `https://gotify.example.com`, sub-path allowed. `/message` is appended unless the path already ends in it. Userinfo and a fragment are rejected. |
| `Token` | No | The Gotify application token. Sent as the `X-Gotify-Key` header when non-empty — in practice required for Gotify to accept the message. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`; must render a JSON object containing a `message` field. |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := gotify.New(gotify.Config{
	BaseURL: "https://gotify.example.com",
	Token:   os.Getenv("GOTIFY_TOKEN"),
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("gotify", map[string]any{
	"transport": wrapper,
	"base_url":  "https://gotify.example.com",
	"token":     os.Getenv("GOTIFY_TOKEN"),
})
```

`base_url` was renamed from `url` in v0.10.0 (`Config.URL` is now `Config.BaseURL`); the registry
rejects the old key.

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `base_url`: missing, not an `http` or `https` URL with a host, or with userinfo or a fragment. The
  old `url` key is reported under `base_url`.

## Notes / caveats

- `/message` is appended to the path of `BaseURL` unless its last segment already is `message`, so a
  full `.../message` endpoint also works. Trailing slashes are removed and a query is kept. A server
  mounted under a path that itself ends in `/message` must be written `.../message/message`. A reverse
  proxy that publishes the endpoint under another path has to serve `<path>/message`.
- A sub-path holding both `%2F` and a character that needs escaping (such as `é`) must be written
  fully escaped, or `%2F` is sent as `/`.
- Gotify's `?token=` links are not supported: the transport rejects authentication keys in the query.
  Set `Token` instead.
- `Token` is sent in a request header (`X-Gotify-Key`), not embedded in the URL or body — don't log
  headers, and don't print a `Config`.
- A self-hosted Gotify server is commonly on a private network or plain HTTP; the default
  `transport.Wrapper` rejects both by default. Use `transport.WithAllowHTTP(true)` and/or
  `transport.WithURLValidator` to allow your Gotify destination — see the README's
  ["Bringing your own SSRF policy"](../../README.md#bringing-your-own-ssrf-policy) section.
