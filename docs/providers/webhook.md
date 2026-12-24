# Webhook

`providers/webhook` is the generic/custom JSON provider: it dispatches the rendered payload as-is
to an arbitrary destination, with no provider-specific payload requirements and no destination
host allowlist (unlike Discord/Slack).

## Config

| Field | Required | Description |
|---|---|---|
| `URL` | Yes | The arbitrary destination to POST the rendered JSON payload to. The `transport.Wrapper`'s `URLValidator` is the only SSRF gate — there is no host allowlist. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`. Any valid JSON is accepted — `Send` only checks that the rendered output is valid JSON; it imposes no field requirements. |

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := webhook.New(webhook.Config{
	URL: "https://example.com/hooks/incoming",
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("webhook", map[string]any{
	"transport": wrapper,
	"url":       "https://example.com/hooks/incoming",
})
```

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `url`: missing, not an `http` or `https` URL with a host, or with userinfo or a fragment.

## Notes / caveats

- No destination allowlist: the `transport.Wrapper`'s `URLValidator` (default or your own) is the
  entire SSRF boundary for this provider. If you accept the destination URL from an untrusted
  caller, make sure your `URLValidator` policy reflects that.
- `webhook.RenderPreview(tmplStr, msg)` renders a template against a message without dispatching
  it — useful for a provider-editor UI that wants to validate a custom template (for any of the
  JSON-payload provider types, not just this one) before saving it.
- `webhook.MinimalTemplate`/`webhook.DetailedTemplate` re-export the module's built-in templates as
  package-level constants, if you want to start a `CustomTemplate` from one of them.
