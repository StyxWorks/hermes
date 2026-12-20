# Gotify

`providers/gotify` pushes a message to a self-hosted [Gotify](https://gotify.net/) server's message
endpoint.

## Config

| Field | Required | Description |
|---|---|---|
| `URL` | Yes | The Gotify server's message push endpoint, e.g. `https://gotify.example.com/message`. |
| `Token` | No | The Gotify application token. Sent as the `X-Gotify-Key` header when non-empty — in practice required for Gotify to accept the message. |
| `Template` | No | JSON payload shape: `"minimal"` (default), `"detailed"`, or `"custom"` (uses `CustomTemplate`). |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is `"custom"`; must render a JSON object containing a `message` field. |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := gotify.New(gotify.Config{
	URL:   "https://gotify.example.com/message",
	Token: os.Getenv("GOTIFY_TOKEN"),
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
	"url":       "https://gotify.example.com/message",
	"token":     os.Getenv("GOTIFY_TOKEN"),
})
```

## Notes / caveats

- `Token` is sent in a request header (`X-Gotify-Key`), not embedded in the URL or body — don't log
  headers, and don't print a `Config`.
- A self-hosted Gotify server is commonly on a private network or plain HTTP; the default
  `transport.Wrapper` rejects both by default. Use `transport.WithAllowHTTP(true)` and/or
  `transport.WithURLValidator` to allow your Gotify destination — see the README's
  ["Bringing your own SSRF policy"](../../README.md#bringing-your-own-ssrf-policy) section.
