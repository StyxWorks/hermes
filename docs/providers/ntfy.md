# Ntfy

`providers/ntfy` publishes a message to an [ntfy](https://ntfy.sh/) topic — the public `ntfy.sh`
service or a self-hosted ntfy server.

## Config

| Field | Required | Description |
|---|---|---|
| `URL` | Yes | The ntfy topic URL, e.g. `https://ntfy.sh/my-topic`: its last path segment is the topic. If the template sets `topic` instead, `URL` is the server root or a sub-path **ending in `/`**. See [Publish URL](#publish-url). |
| `Token` | No | An ntfy access token. Sent as `Authorization: Bearer <token>` when non-empty — required only for a protected/private topic. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. `"detailed"` sends the same fields as `"minimal"` for this provider, so `Message.Data` is not shown. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`; must render a JSON object with a `message` that is a string (or `null`). See [Template fields](#template-fields). |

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

## Publish URL

`Send` POSTs JSON to `URL` with the topic segment removed, and puts the topic in the body. A query
string is kept, except for parameters that no longer work, which are removed so that the rendered
message is the one sent:

1. Always: the message (`message`, `m`, `x-message`), template (`template`, `tpl`, `x-template`) and
   filename (`filename`, `file`, `f`, `x-filename`) parameters.
2. If the query turns ntfy templating on (a non-empty template parameter): every other parameter
   whose value contains `{{`.

| Configured `URL` | JSON is POSTed to | Topic |
|---|---|---|
| `https://ntfy.sh/my-topic` | `https://ntfy.sh/` | `my-topic` |
| `https://host/push/my-topic` | `https://host/push/` | `my-topic` |
| `https://ntfy.sh` or `https://host/push/` | the URL as configured | from the template |
| `https://host/push` | `https://host/` | `push` |

- A topic is 1 to 64 characters of `A-Z`, `a-z`, `0-9`, `-` or `_`.
- A topic in `URL` overrides a templated `topic`. If `URL` names none, the template must render a
  `topic` string, so the built-in templates fail there.
- **Keep the trailing slash** on a sub-path server URL used with a templated `topic`. Without it,
  `push` is read as the topic, and the body and `Token` are sent to `https://host/`.

## Template fields

Only the fields below are sent. Every other key a template renders (including `time`, `event` and
`data` from the built-in templates) is dropped.

| Field | Accepted value | Otherwise |
|---|---|---|
| `message` | A string or `null`. Required, with this exact lowercase key. | `Send` fails. |
| `topic` | A valid topic. Used only when `URL` names none. | `Send` fails if it is needed. |
| `title` | A string, up to 1024 bytes. | A longer title is cut; a non-string is dropped. |
| `priority` | An integer from 1 to 5. | Dropped. |
| `tags` | A list of strings, up to 512 bytes in total. | Non-string and empty elements are removed. The first tag that takes the total past 512 bytes, and every tag after it, is dropped. A non-list is dropped. |
| `click` | A string, up to 4096 bytes. | Dropped. |
| `icon` | A URL starting with `http://` or `https://` (lowercase), up to 4096 bytes. | Dropped. |
| `markdown` | A boolean. | Dropped. |

Dropping or cutting an optional field is silent: `Send` still succeeds. To show values from
`Message.Data`, use a custom template that puts them into `message`.

## Long messages

If the message is over 4096 bytes, or the encoded JSON over 8192 bytes, `Send` instead POSTs the
message as `text/plain` to the topic URL. The other fields become `x-title`, `x-priority`, `x-tags`,
`x-click`, `x-icon` and `x-markdown` query parameters, placed before any configured query so that
they take precedence.

- A message over ntfy's size limit (4096 bytes by default) needs **attachments enabled on the ntfy
  server**, as before. ntfy then delivers it as an attachment; otherwise `Send` returns an error.
- **The title, tags, click and icon then travel in the URL.** They reach your `URLValidator` and the
  client built by your `ClientFactory`, and may appear in server or proxy access logs. A proxy may
  also reject a very long URL.
- These thresholds are fixed. On a server with a `message-size-limit` below 4096, a message between
  that limit and 4096 bytes is still sent as JSON. Before ntfy v2.40.0 it fails. From v2.40.0
  ([fix](https://github.com/binwiederhier/ntfy/pull/2348)) ntfy delivers it as an attachment, if
  attachments are enabled and the JSON body is at most twice the server's limit; otherwise it still
  fails.

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `url`: missing, not an `http` or `https` URL with a host, an invalid topic, or no topic while a
  built-in template is in effect.

A custom template that renders no `topic` for a `url` without one still fails at `Send`.

## Notes / caveats

- `Token` is sent in a request header (`Authorization: Bearer`), never in the URL — don't log
  headers, and don't print a `Config`.
- A topic on the public `ntfy.sh` service with no `Token` is, by ntfy's own design, readable and
  writable by anyone who knows its name — don't treat the topic name alone as access control.
- A query string on `URL` can set ntfy options that templates cannot, such as `?delay=` or
  `?email=`. The `Wrapper` rejects `?auth=`; use `Token`. Some parameters are ignored (see
  [Publish URL](#publish-url)).
- A reverse proxy serving ntfy under a sub-path must accept the `POST` on `/push/` itself. A `301`
  redirect is not followed; see [Redirects](../INTEGRATION.md#redirects).
- A self-hosted ntfy server is commonly on a private network or plain HTTP; use
  `transport.WithAllowHTTP(true)` and/or `transport.WithURLValidator` to allow it — see the
  README's ["Bringing your own SSRF policy"](../../README.md#bringing-your-own-ssrf-policy)
  section.

## Upgrade notes

Releases up to and including v0.6.3 POSTed the JSON to the topic URL, so ntfy showed it as raw text
and applied no title, priority or tags. The exported API is unchanged. When upgrading, check the
following:

- Requests now go to the server root (or sub-path); only [long messages](#long-messages) go to the
  topic URL. A proxy, firewall or `URLValidator` rule that allows only the topic path must allow
  both.
- `URL` must end in the topic name. Forms such as `/my-topic/publish` no longer work.
- If your template sets `topic` and `URL` names only the server, `URL` must be the root or end in
  `/`. `https://host/push` now means topic `push` on `https://host/`.
- Only the [template fields](#template-fields) above are sent. If you use `"detailed"` with your own
  `Message.Data`, those values are no longer shown.
- `message` must be a string or `null`. A number, boolean, object or list now fails the send.
- Message, template and filename parameters in `URL` (such as `?message=`, `?template=yes` or
  `?filename=`) are now ignored, and with templating on, so is any parameter containing `{{`. See
  [Publish URL](#publish-url). This includes `filename` next to `attach=`: the attachment is then
  named after the attach URL.
- If `URL` used ntfy templating to shorten long messages, a message over 4096 bytes now needs
  attachments enabled on the server. To shorten it instead, render
  `"message": {{toJSON (printf "%.1000s" .Message)}}` in a custom template.
- An optional field with the wrong type or value is dropped or cut, and the rest is sent.
