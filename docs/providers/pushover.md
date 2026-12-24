# Pushover

`providers/pushover` sends a notification through [Pushover](https://pushover.net/)'s messages API.

## Config

| Field | Required | Description |
|---|---|---|
| `UserKey` | Yes | The Pushover user (or group) key identifying the recipient. |
| `APIToken` | Yes | The Pushover application API token. |
| `BaseURL` | No | Overrides Pushover's API base (default `https://api.pushover.net`). Intended for tests; leave empty in production. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`; must render a JSON object containing a `message` field. |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := pushover.New(pushover.Config{
	UserKey:  os.Getenv("PUSHOVER_USER_KEY"),
	APIToken: os.Getenv("PUSHOVER_API_TOKEN"),
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("pushover", map[string]any{
	"transport": wrapper,
	"user_key":  os.Getenv("PUSHOVER_USER_KEY"),
	"api_token": os.Getenv("PUSHOVER_API_TOKEN"),
})
```

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `user_key`, `api_token`: missing.
- `base_url`: not an `http` or `https` URL with a host, or with userinfo, a query or a fragment.

## Notes / caveats

- `UserKey` and `APIToken` are injected into the JSON request body (`token`/`user`), not sent as
  headers or query parameters — avoid logging the rendered payload.
- Emergency priority (numeric `2`) is rejected: it requires Pushover's `retry`/`expire` parameters,
  which this package does not yet support. Send a lower priority instead.
