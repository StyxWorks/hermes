# Apprise

`providers/apprise` forwards notifications to a **self-hosted**
[Apprise API](https://github.com/caronc/apprise-api) server you already run. It does not
reimplement any of Apprise's own `discord://`/`slack://`/`mailto://` URL-scheme catalog, and it does
not give this module a URL-scheme dispatch convention of its own — all of that logic runs on your
Apprise server; this package only talks to its `/notify` (or `/notify/{key}`) HTTP endpoint.

## Config

| Field | Required | Description |
|---|---|---|
| `BaseURL` | Yes | The root of the Apprise API server, e.g. `http://apprise.internal:8000`. No default — unlike `providers/ntfy`/`providers/pinglet`, Apprise API has no documented public/hosted instance. Userinfo, query and fragment are rejected. |
| `ConfigKey` | One of `ConfigKey`/`URLs` | Selects **stateful** mode: `Send` POSTs to `{BaseURL}/notify/{ConfigKey}`, the Apprise server's own saved configuration. 1-128 characters, alphanumeric plus `_`/`-`. Mutually exclusive with `URLs` — setting both is a validation error. |
| `URLs` | One of `ConfigKey`/`URLs` | Destination Apprise URLs (e.g. `discord://...`, `mailto://user:pass@example.com`) for **stateless** mode, sent in the request's `urls` field. Opaque to this package — never parsed, resolved, or dialed here; your Apprise server interprets and dispatches each one. |
| `Tag` | No | An Apprise tag expression. A space (or `+`, `&`) means AND and a comma (or <code>&#124;</code>) means OR: `"devops urgent"` matches destinations with both tags, `"devops, qa"` matches either. There is no NOT operator and no `and`/`or` keyword. `all` is a special tag. Sent in *both* modes whenever non-empty. Passed through verbatim, not locally validated. A non-empty `Tag` overrides a template `tag`; when `Tag` is empty, the template author chooses the audience. |
| `NotifyType` | No | Default Apprise `"type"`: `"info"` (default), `"success"`, `"warning"`, or `"failure"` (case-insensitive). A `type` key produced by the template wins. |
| `Format` | No | Default Apprise content format: `"text"`, `"markdown"`, `"html"`, or `""` (case-insensitive; empty omits the field). A `format` key produced by the template wins. |
| `BasicAuthUser` / `BasicAuthPassword` | No | HTTP Basic Auth credentials for an Apprise server with `APPRISE_AUTH_REQUIRED=yes`. Sent whenever either is non-empty. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. `"minimal"` and `"detailed"` render identically here — Apprise's JSON schema has no field equivalent to `notify.Message.Data`. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`; must render a JSON object containing `body`. Allowed top-level keys are `body`, `title`, `type`, `format`, `tag` and `template`; any other key makes `Send` fail without a request, so `urls` and attachments cannot be set from a template. A non-empty `Tag` overrides a template `tag`; when `Tag` is empty, the template author chooses the audience. |

## Usage

Stateless mode — you supply the destination Apprise URLs on every call:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(true)) // self-hosted Apprise server, often on a private network

sender := apprise.New(apprise.Config{
	BaseURL: "http://apprise.internal:8000",
	URLs:    []string{"discord://webhook_id/webhook_token", "mailto://user:pass@example.com"},
}, wrapper)
if err := sender.Send(ctx, msg); err != nil {
	log.Printf("apprise send failed: %v", err)
}
```

Stateful mode — the Apprise server already has destinations saved under a key:

```go
sender = apprise.New(apprise.Config{
	BaseURL:   "http://apprise.internal:8000",
	ConfigKey: "ops-alerts",
	Tag:       "urgent",
}, wrapper)
if err := sender.Send(ctx, msg); err != nil {
	log.Printf("apprise send failed: %v", err)
}
```

Registry form (stateless mode):

```go
sender, err := notify.New("apprise", map[string]any{
	"transport": wrapper,
	"base_url":  "http://apprise.internal:8000",
	"urls":      []string{"discord://webhook_id/webhook_token"},
})
```

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `base_url`: missing, not an `http` or `https` URL with a host, or with userinfo, a query or a
  fragment.
- `config_key`: both or neither of `config_key` and `urls` set, or a malformed key.
- `urls`: a blank entry.
- `notify_type`, `format`: an unknown value.

## Notes / caveats

- `BaseURL` has no default — unlike `providers/ntfy`/`providers/pinglet`, Apprise API has no
  documented public/hosted instance, so it's always required. It's commonly on a private network or
  plain HTTP; use `transport.WithAllowHTTP(true)` and/or `transport.WithURLValidator` to allow it —
  see the README's ["Bringing your own SSRF policy"](../../README.md#bringing-your-own-ssrf-policy)
  section.
- `ConfigKey` and `URLs` are mutually exclusive: configure exactly one (stateful vs. stateless
  mode), never both and never neither.
- `URLs` are opaque strings from this package's point of view — SSRF protection for whatever a
  given Apprise URL points at is entirely your Apprise server's responsibility, outside
  `transport.Wrapper`'s destination-validation boundary (which only ever sees `BaseURL`).
- `Tag` is sent in both modes whenever non-empty, and then overrides any `tag` a custom template
  renders. When `Tag` is empty, a rendered `tag` (including `"all"`) passes through, so the template
  author chooses the audience.
- `"detailed"` renders identically to `"minimal"` for this provider — Apprise's JSON schema has no
  generic extra-data field equivalent to `notify.Message.Data`.
- Apprise's own `template`/substitution feature (server-side `${NAME}` variable substitution into a
  saved configuration) is never set by this package itself, but a custom template may render the
  `template` key.
- **Retries and timeouts:** the Apprise server blocks on `/notify` until every destination in the
  request's fan-out has been attempted, so repeating a request can duplicate notifications. This
  provider therefore sets `transport.Request.RetryOnlyIfUnsent`: the `Wrapper` does not re-send
  after an ambiguous failure (a timeout, a `5xx` and so on). It retries only if the connection could
  not be dialled or the response was `429`, and never after a followed redirect. `RetryPolicy` still
  sets the attempt count and backoff.
- **You still need a long enough timeout:** a stateful `ConfigKey` with many saved destinations, or
  a large `URLs` list, can take longer to fan out than your host's `ClientFactory` timeout. `Send`
  then returns an error although delivery may succeed, and a caller that re-sends it will duplicate
  notifications. Raise the timeout with `transport.WithClientFactory`.
- `BasicAuthUser`/`BasicAuthPassword` are secrets: never logged, never included in returned errors.
