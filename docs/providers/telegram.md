# Telegram

`providers/telegram` sends a message through a [Telegram bot](https://core.telegram.org/bots/api)
to a configured chat.

## Config

| Field | Required | Description |
|---|---|---|
| `BotToken` | Yes | The Telegram bot token. Embedded directly in the dispatch URL path (`/bot<token>/sendMessage`) per the Telegram Bot API's own convention — not sent as a header. |
| `ChatID` | Yes | The destination chat ID, sent as the payload's `chat_id` field. |
| `BaseURL` | No | Overrides the Telegram Bot API base (default `https://api.telegram.org`). Intended for tests; leave empty in production. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`; must render a JSON object containing a `text` field (or a generic `message` field, which `Send` maps to `text`; see [Title and message](#title-and-message)). |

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

## Title and message

Telegram shows no title of its own. When the rendered payload has no `text` (as with the built-in
templates), the `text` sent is its `title` and `message` on separate lines.

- If that is over 4096 characters (counted in UTF-16 code units) and `message` alone is not, it is
  cut to 4096.
- `message` is sent without the title if it is over 4096 itself, or if the cut would keep nothing of it but spaces and line breaks.
- A payload with `parse_mode` or `entities` gets `message` alone, as a title or a cut could break its
  markup or shift its offsets.

**Upgrading:** earlier releases sent `message` alone. This also changes a custom template that
outputs `title` and `message`: output `text` yourself to control the text.

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `bot_token`: missing, or holding anything but letters, digits, `_`, `-` and `:` (surrounding space
  is removed first).
- `chat_id`: missing. It is a string: a number is an error.
- `base_url`: not an `http` or `https` URL with a host, or with userinfo, a query or a fragment.

## Notes / caveats

- `BotToken` rides in the dispatch URL (`.../bot<token>/sendMessage`), per Telegram's own API
  design, not this package's choice — it is a credential even though it's in the URL; do not log the
  full dispatch URL, for example in your own client or `URLValidator`. `Send` keeps the token out of
  its errors, within the [stated limits](../../SECURITY.md#scope).
- `transport.Wrapper`'s destination validation rejects URLs carrying credentials or `token`/`auth`-
  like query parameters, but a bot token in the URL *path* (as here) is Telegram's own API shape,
  not a query parameter, so it passes that check — the guard is for accidental secrets in query
  strings, not a statement that path-embedded tokens are safe to log.
