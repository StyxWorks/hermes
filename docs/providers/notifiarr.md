# Notifiarr

`providers/notifiarr` posts a message to a Discord channel through
[Notifiarr](https://notifiarr.com)'s passthrough integration.

**Notifiarr is a hosted service, not a self-hosted receiver.** Messages leave your network, and you
need a notifiarr.com account and a Discord server. The self-hosted Notifiarr client connects local
apps to the service; it does not receive or relay custom notifications, so do not point `BaseURL` at
it.

**Not confirmed against a live account:** `Send` treats `"success"` as the success word in the
response body (see [Response check](#response-check)). It comes from Notifiarr's published example
and client test code, not from a real delivery. Which kind of API key passthrough expects has not
been confirmed either.

## Config

| Field | Required | Description |
|---|---|---|
| `APIKey` | Yes | The Notifiarr API key: 16-128 characters of letters, digits, `_` or `-`. **Secret**: it is part of the request URL. |
| `ChannelID` | Yes | The Discord channel ID, as a decimal string (no leading zero, at most 20 digits). Always replaces any `discord.ids` a template renders. |
| `Name` | No | Application name Notifiarr records (default `"Hermes"`). A non-empty `notification.name` from a template wins; a rendered name that is not a string or `null` is an error. |
| `Color` | No | Default embed color, six hex digits without `#`. Empty omits it. A non-empty `discord.color` from a template wins. |
| `BaseURL` | No | Overrides `https://notifiarr.com`, for a proxy or a test server. **It receives the API key.** Userinfo, query and fragment are rejected. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. `"detailed"` renders the same as `"minimal"`. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`. See [Custom templates](#custom-templates). |

Surrounding white space is trimmed from `APIKey`, `ChannelID`, `Name`, `Color` and `BaseURL`. An
invalid value makes `notify.New`, or `Send`, fail without a request.

The built-in templates send `Message.Body` as the embed description and `Message.Title`, when set,
as the embed title. `Message.Data` and `Message.EventType` are not sent, and nothing is put in
`content`, the text above the embed. An empty `Body` is an error.

## Usage

Typed constructor:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

sender := notifiarr.New(notifiarr.Config{
	APIKey:    os.Getenv("NOTIFIARR_API_KEY"),
	ChannelID: "735481457153277994",
}, wrapper)

err := sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
})
```

Registry form:

```go
sender, err := notify.New("notifiarr", map[string]any{
	"transport":  wrapper,
	"api_key":    os.Getenv("NOTIFIARR_API_KEY"),
	"channel_id": "735481457153277994", // a string; a number is an error
})
```

The other registry keys are `name`, `color`, `base_url`, `template` and `custom_template`, all
strings.

## Custom templates

A custom template must render a JSON object whose only top-level keys are `notification` and
`discord`, with a non-empty `discord.text.description` or `discord.text.fields`. Everything else
under those two keys (`ping`, `images`, `content`, `footer`, `update`, `event` and so on) is passed
on for Notifiarr to check, except `discord.ids`, which `ChannelID` replaces. Templates get
`.Title`, `.Message`, `.Time`, `.EventType`, `.Data` and the `toJSON` helper.

This one adds two fields, and pings a user when `Data["PingUser"]` is set:

```go
const diskTemplate = `{
  "discord": {
    {{with .Data.PingUser}}"ping": {"pingUser": {{toJSON .}}, "pingRole": 0},{{end}}
    "text": {
      "title": {{toJSON .Title}},
      "description": {{toJSON .Message}},
      "fields": [
        {"title": "Host", "text": {{toJSON .Data.Host}}, "inline": true},
        {"title": "Usage", "text": {{toJSON (printf "%v%%" .Data.Percent)}}, "inline": true}
      ]
    }
  }
}`

// Discord IDs exceed 2^53: hold them as uint64 or int64, never float64.
pingUser, err := strconv.ParseUint(os.Getenv("DISCORD_PING_USER"), 10, 64)
if err != nil {
	return err
}

sender := notifiarr.New(notifiarr.Config{
	APIKey:         os.Getenv("NOTIFIARR_API_KEY"),
	ChannelID:      "735481457153277994",
	Color:          "E74C3C",
	Template:       "custom",
	CustomTemplate: diskTemplate,
}, wrapper)

return sender.Send(ctx, notify.Message{
	Title: "Disk usage high",
	Body:  "Volume /data is at 92% capacity.",
	Data:  map[string]any{"Host": "db-01", "Percent": 92, "PingUser": pingUser},
})
```

## Response check

A non-2xx status is an error. A 2xx response is an error only if its body is a JSON object whose
`result` is a non-empty string other than `"success"` (ignoring case):
`notifiarr rejected the notification (result was not "success")`. Anything else on a 2xx, including
an empty or non-JSON body, is success. The error does not include the server's `result`, `reason` or
`details`.

**A rejection can be missed.** A 2xx response whose body is over 1 MiB or cannot be read to its end,
even because `ctx` ended, counts as sent: `Send` returns nil. If that body held a rejection, you are
not told. This is deliberate: the status says the request was accepted, and an error would invite a
re-send that can post the message twice.

Because `"success"` is unconfirmed, if passthrough answers with another word, delivered messages are
reported as errors, and re-sending them posts them twice.

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `api_key`, `channel_id`: missing or malformed. A number for `channel_id` is an error.
- `color`: not six hex digits.
- `base_url`: not an `http` or `https` URL with a host, or with userinfo, a query or a fragment.

## Notes / caveats

- **The key is in the URL** (`/api/v1/notification/passthrough/<key>`). Your `URLValidator`, your
  `ClientFactory`'s transport and any proxy see it, so do not log request URLs, and do not print a
  `Config`. Point `BaseURL` only at a host you trust, and prefer `https`: an `http` (not `https`)
  `BaseURL` sends the API key unencrypted. A plain-HTTP or private-network `BaseURL` also
  needs `transport.WithAllowHTTP` and/or `transport.WithURLValidator`: see the README's
  ["Bringing your own SSRF policy"](../../README.md#bringing-your-own-ssrf-policy).
- **Errors and the key:** the `Wrapper` keeps request secrets out of the errors it returns. It
  reports only the status, without the server's error message, when that message repeats 8 or more
  characters of the key (in any case, plain or percent-encoded). The underlying error from reading a
  response body is never shown. A server message can still show up to 7 characters of the key, and a
  key transformed in some other way is not detected. See `transport.Wrapper.Send` for the limits.
- **Retries:** to avoid duplicate Discord messages, `Send` sets
  `transport.Request.RetryOnlyIfUnsent`. It retries only if the connection could not be dialled or
  the response was `429`, and never after a followed redirect. After a timeout or a `5xx` the
  message may already be posted, so re-sending can post it twice.
- **Rate limits:** Notifiarr rate limits requests, and does not document the limit for passthrough.
  Hermes does not throttle, and the `Wrapper`'s short backoff (by default 3 attempts, starting at
  200 ms) may not outlast a `429`. Pace your sends.
- **Timeout:** the default client times out after 10 s. If no response status arrives by then,
  `Send` returns an error although the message may be posted. To allow longer (the Shoutrrr library
  allows Notifiarr 30 s), pass `transport.WithClientFactory`, which also makes you responsible for
  that client's SSRF hardening.
- **Ping IDs from `Data`:** hold them as `int64` or `uint64` (parse strings first) and render them
  with `toJSON`. A `float64` has already lost digits. Never insert a `Data` string into a template
  without `toJSON`: it can inject arbitrary JSON.
- **Template authors are trusted:** a custom template controls pings and `content`, so it can notify
  people in the channel.
