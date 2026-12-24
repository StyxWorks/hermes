# Slack

`providers/slack` posts to a [Slack Incoming Webhook](https://api.slack.com/messaging/webhooks). It
validates that the destination matches Slack's own Incoming Webhook URL shape
(`https://hooks.slack.com/services/T.../B.../xxx`) before dispatch, and normalizes the rendered
JSON payload to Slack's expected shape (`text`/`blocks`).

## Config

| Field | Required | Description |
|---|---|---|
| `WebhookURL` | Yes | The Slack Incoming Webhook URL. `Send` rejects any URL that doesn't match `https://hooks.slack.com/services/T.../B.../xxx`. |
| `Template` | No | JSON payload shape: `"minimal"` (default), `"detailed"`, or `"custom"` (uses `CustomTemplate`). |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is `"custom"`; must render a JSON object containing `text` or `blocks` (or a generic `message` field, which `Send` maps to `text`; see [Title and message](#title-and-message)). |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := slack.New(slack.Config{
	WebhookURL: "https://hooks.slack.com/services/T.../B.../xxx", // load the real value from your secret store
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("slack", map[string]any{
	"transport":   wrapper,
	"webhook_url": "https://hooks.slack.com/services/T.../B.../xxx", // load the real value from your secret store
})
```

## Title and message

Slack shows no title of its own. When the rendered payload has neither `text` nor `blocks` (as with
the built-in templates), the `text` sent is its `title` and `message` on separate lines. Nothing is
cut: Slack shortens long text itself.

**Upgrading:** earlier releases sent `message` alone. This also changes a custom template that
outputs `title` and `message`: output `text` yourself to control the text.

## Notes / caveats

- Like Discord's, the webhook URL *is* the secret — Slack Incoming Webhooks carry no separate auth
  header. Treat it like a credential.
- `slack.ValidateWebhookURL` is exported if a host wants to validate a webhook URL (e.g. in its own
  config UI) without constructing a full `Client`.
- The destination still goes through the `transport.Wrapper`'s `URLValidator` — the Slack-specific
  shape check is in addition to that, not instead of it.
