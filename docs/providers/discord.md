# Discord

`providers/discord` posts a [Discord webhook](https://discord.com/developers/docs/resources/webhook)
message. It validates that the destination is a genuine `discord.com`/`canary.discord.com` webhook
URL (never an IP literal) before dispatch, and normalizes the rendered JSON payload to Discord's
expected shape (`content`/`embeds`).

## Config

| Field | Required | Description |
|---|---|---|
| `WebhookURL` | Yes | The Discord webhook destination, e.g. `https://discord.com/api/webhooks/<id>/<token>`. Must be HTTPS and resolve to `discord.com` or `canary.discord.com` — `Send` rejects anything else, including IP literals. |
| `Template` | No | JSON payload shape: `"minimal"` (default), `"detailed"`, or `"custom"` (uses `CustomTemplate`). |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is `"custom"`; must render a JSON object containing `content` or `embeds` (or a generic `message` field, which `Send` maps to `content`). |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := discord.New(discord.Config{
	WebhookURL: "https://discord.com/api/webhooks/123456789/abcDEF",
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("discord", map[string]any{
	"transport":   wrapper,
	"webhook_url": "https://discord.com/api/webhooks/123456789/abcDEF",
})
```

## Notes / caveats

- The webhook URL itself *is* the secret — Discord webhooks carry no separate auth header. Treat it
  like a credential: don't log it, don't commit it.
- `discord.ValidateWebhookURL` and `discord.NormalizeURL` are exported if a host wants to validate
  or display a webhook URL (e.g. in its own config UI) without constructing a full `Client`.
- The destination still goes through the `transport.Wrapper`'s `URLValidator` like every other
  HTTP-based provider — the Discord-specific host check is in addition to that, not instead of it.
