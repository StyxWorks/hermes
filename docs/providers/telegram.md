# Telegram

`providers/telegram` sends a message through a [Telegram bot](https://core.telegram.org/bots/api)
to a configured chat.

## Config

| Field | Required | Description |
|---|---|---|
| `BotToken` | Yes | The Telegram bot token. Embedded directly in the dispatch URL path (`/bot<token>/sendMessage`) per the Telegram Bot API's own convention — not sent as a header. |
| `ChatID` | Yes | The destination chat ID, sent as the payload's `chat_id` field. |
| `BaseURL` | No | Overrides the Telegram Bot API base (default `https://api.telegram.org`). Intended for tests; leave empty in production. |
| `Template` | No | JSON payload shape: `"minimal"` (default), `"detailed"`, or `"custom"` (uses `CustomTemplate`). |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is `"custom"`; must render a JSON object containing a `text` field (or a generic `message` field, which `Send` maps to `text`). |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := telegram.New(telegram.Config{
	BotToken: os.Getenv("TELEGRAM_BOT_TOKEN"),
	ChatID:   "-1001234567890",
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("telegram", map[string]any{
	"transport": wrapper,
	"bot_token": os.Getenv("TELEGRAM_BOT_TOKEN"),
	"chat_id":   "-1001234567890",
})
```

## Notes / caveats

- `BotToken` rides in the dispatch URL (`.../bot<token>/sendMessage`), per Telegram's own API
  design, not this package's choice — it is a credential even though it's in the URL; avoid logging
  the full dispatch URL or any error that might embed it.
- `transport.Wrapper`'s destination validation rejects URLs carrying credentials or `token`/`auth`-
  like query parameters, but a bot token in the URL *path* (as here) is Telegram's own API shape,
  not a query parameter, so it passes that check — the guard is for accidental secrets in query
  strings, not a statement that path-embedded tokens are safe to log.
