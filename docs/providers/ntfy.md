# Ntfy

`providers/ntfy` publishes a message to an [ntfy](https://ntfy.sh/) topic — the public `ntfy.sh`
service or a self-hosted ntfy server.

## Config

| Field | Required | Description |
|---|---|---|
| `URL` | Yes | The ntfy topic push endpoint, e.g. `https://ntfy.sh/my-topic`. |
| `Token` | No | An ntfy access token. Sent as `Authorization: Bearer <token>` when non-empty — required only for a protected/private topic. |
| `Template` | No | JSON payload shape: `"minimal"` (default), `"detailed"`, or `"custom"` (uses `CustomTemplate`). |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is `"custom"`; must render a JSON object containing a `message` field. |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := ntfy.New(ntfy.Config{
	URL:   "https://ntfy.sh/my-topic",
	Token: os.Getenv("NTFY_TOKEN"), // omit for a public, unauthenticated topic
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("ntfy", map[string]any{
	"transport": wrapper,
	"url":       "https://ntfy.sh/my-topic",
	"token":     os.Getenv("NTFY_TOKEN"),
})
```

## Notes / caveats

- `Token` is sent in a request header (`Authorization: Bearer`), never in the URL — don't log
  headers, and don't print a `Config`.
- A topic on the public `ntfy.sh` service with no `Token` is, by ntfy's own design, readable and
  writable by anyone who knows its name — don't treat the topic name alone as access control.
- A self-hosted ntfy server is commonly on a private network or plain HTTP; use
  `transport.WithAllowHTTP(true)` and/or `transport.WithURLValidator` to allow it — see the
  README's ["Bringing your own SSRF policy"](../../README.md#bringing-your-own-ssrf-policy)
  section.
