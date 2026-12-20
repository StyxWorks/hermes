# Pinglet

`providers/pinglet` publishes a message to a [Pinglet](https://pinglet.dev) topic (hosted push for
iOS/Android/desktop). The topic is created automatically on first publish.

## Config

| Field | Required | Description |
|---|---|---|
| `Namespace` | Yes | The Pinglet namespace that owns the topic and that `APIKey` is scoped to (the `acme` in `https://pinglet.dev/acme/alerts`). Only unreserved characters (letters, digits, `.`, `_`, `~`, `-`) are accepted. |
| `Topic` | Yes | The topic name within `Namespace`: 1-32 characters of `a-z`, `0-9`, `-` or `_`, starting and ending with a letter or digit. |
| `APIKey` | Yes | A Pinglet publish key (`"pinglet_"` + 64 hex characters), sent as `Authorization: Bearer <key>`. |
| `BaseURL` | No | Overrides the Pinglet API base (default `https://pinglet.dev`). Pinglet documents no self-hosted deployment, so this is a test/compatible-host override only. |
| `Priority` | No | Default message priority: `"silent"`, `"normal"`, or `"urgent"`. A `priority` key produced by a custom template wins. |
| `Level` | No | Default display level: `"info"`, `"success"`, `"warning"`, or `"error"`. A `level` key produced by a custom template wins. |
| `Template` | No | JSON payload shape: `"minimal"` (default) or `"detailed"` (adds `data`, a Pinglet Pro feature), or `"custom"` (uses `CustomTemplate`). |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is `"custom"`; must render a JSON object containing `message` (or its alias `body`). |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := pinglet.New(pinglet.Config{
	Namespace: "acme",
	Topic:     "alerts",
	APIKey:    os.Getenv("PINGLET_API_KEY"), // "pinglet_" + 64 hex chars; load from your secret store
	Priority:  "urgent",                     // optional: silent | normal | urgent
	Level:     "warning",                    // optional: info | success | warning | error
}, wrapper)
if err := sender.Send(ctx, msg); err != nil {
	// Errors never contain APIKey, but do not log the Config itself.
	log.Printf("pinglet send failed: %v", err)
}
```

Registry form:

```go
sender, err := notify.New("pinglet", map[string]any{
	"transport": wrapper,
	"namespace": "acme",
	"topic":     "alerts",
	"api_key":   os.Getenv("PINGLET_API_KEY"),
	"priority":  "urgent",
})
```

## Notes / caveats

- `APIKey` is sent as `Authorization: Bearer <key>`. Never log it or print a `Config`.
- The topic is created on first publish. `Priority`/`Level` are per-sender defaults; a `priority` or
  `level` produced by a custom template wins.
- The `data` field (sent by the `"detailed"` template) is a Pinglet Pro feature; the default
  `"minimal"` template does not send it. `"detailed"` omits `data` entirely when `Message.Data` is
  nil or empty (it never sends a `"data": null` field).
- There is no click-URL or icon field; `notify.Message` has nothing to map to one.
- `BaseURL` is a test/compatible-host override (default `https://pinglet.dev`); Pinglet documents no
  self-hosted deployment. The resulting URL still goes through your `URLValidator`.
- `Namespace` is validated to unreserved characters (letters, digits, `.`, `_`, `~`, `-`) because the
  transport currently escapes the request path twice, so anything needing escaping would reach the
  wrong path.
- Your `http.Client`/`CheckRedirect` must not re-add `Authorization` on a cross-host redirect; the
  transport's redirect guard re-validates the target but does not strip headers itself.
