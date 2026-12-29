<a id="hermes"></a>

<p align="center">
  <img src="https://raw.githubusercontent.com/StyxWorks/hermes/refs/heads/main/public/banner.png" alt="Hermes" width="350">
</p>

# Hermes: Go notification library

<p align="center">
  <a href="https://pkg.go.dev/github.com/styxworks/hermes"><img src="https://pkg.go.dev/badge/github.com/styxworks/hermes.svg" alt="Go Reference"></a>
  <a href="https://github.com/StyxWorks/hermes/actions/workflows/ci.yml"><img src="https://github.com/StyxWorks/hermes/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://app.codecov.io/gh/StyxWorks/hermes"><img src="https://codecov.io/gh/StyxWorks/hermes/branch/main/graph/badge.svg" alt="Coverage"></a>
  <a href="https://github.com/StyxWorks/hermes/releases"><img src="https://img.shields.io/github/v/release/StyxWorks/hermes?filter=v*" alt="Latest release"></a>
  <a href="https://github.com/StyxWorks/hermes/blob/main/LICENSE"><img src="https://img.shields.io/github/license/StyxWorks/hermes" alt="License: MIT"></a>
</p>

Hermes is a Go notification library for sending alerts from your application as push
notifications, chat messages, webhooks or email. Send to Discord, Slack, Telegram, email, ntfy,
Gotify, Pushover, webhooks and more through one `Sender` interface. HTTP-based providers share
SSRF-checked outbound dispatch with retries.

```
go get github.com/styxworks/hermes
```

Full documentation (this README, the integration guide, and the architecture reference) is published
at **https://styxworks.github.io/hermes/**.

## Popular services

[Discord](./docs/providers/discord.md) · [Slack](./docs/providers/slack.md) ·
[Telegram](./docs/providers/telegram.md) · [Email](./docs/providers/email.md) ·
[ntfy](./docs/providers/ntfy.md) · [Gotify](./docs/providers/gotify.md) ·
[Pushover](./docs/providers/pushover.md) · [Webhook](./docs/providers/webhook.md)

**[See all built-in providers](./docs/providers/index.md)** ·
[See planned services](https://github.com/StyxWorks/hermes/issues/116)

## Why

Most projects that need to fire off a Discord/Slack/email alert end up re-implementing the same
things badly: no retry on transient failures, no SSRF protection on the outbound URL, ad hoc JSON
templating, and provider-specific quirks (auth headers vs. query params vs. URL path segments)
scattered across the codebase. This module packages that once, behind a small, uniform API, so a
project can wire up outbound notifications without re-solving delivery mechanics from scratch.

**Design principle**: this module never assumes anything about your environment. It has no
database, no HTTP framework, no config system of its own. Every environment-specific concern (the
HTTP client, SSRF policy, SMTP transport, HTML templates) is a constructor-injected interface you
supply — see [Bringing your own SSRF policy](#bringing-your-own-ssrf-policy) below.

## Quick start

```go
package main

import (
	"context"
	"log"

	"github.com/styxworks/hermes/providers/discord"
	"github.com/styxworks/hermes/transport"

	notify "github.com/styxworks/hermes"
)

func main() {
	// One shared transport.Wrapper per process is typical — every provider
	// package dispatches through it.
	wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

	sender := discord.New(discord.Config{
		WebhookURL: "https://discord.com/api/webhooks/123456789/abcDEF",
	}, wrapper)

	err := sender.Send(context.Background(), notify.Message{
		Title:     "Disk usage high",
		Body:      "Volume /data is at 92% capacity.",
		EventType: "disk_usage",
		Data:      map[string]any{"Host": "db-01", "Percent": 92},
	})
	if err != nil {
		log.Fatal(err)
	}
}
```

Every HTTP-based provider package follows the same shape: a `Config` struct, `New(cfg, wrapper) *Client`, and
`(*Client).Send(ctx, notify.Message) error` — implementing the shared `notify.Sender` interface, so
a caller that fans a notification out to several configured destinations can treat them uniformly:

```go
senders := []notify.Sender{discordSender, slackSender, webhookSender}
for _, s := range senders {
	if err := s.Send(ctx, msg); err != nil {
		log.Printf("notify: %v", err)
	}
}
```

## The `notify.Message` type

```go
type Message struct {
	Title     string         // short headline
	Body      string         // human-readable message text
	EventType string         // free-form, host-defined category (opaque to this module)
	Timestamp time.Time      // defaults to time.Now() if zero
	Data      map[string]any // arbitrary structured extras, exposed to templates as {{toJSON .Data}}
}
```

`Data` is where your application's own domain fields go (hostnames, IDs, counts, whatever) — this
module has no opinion on your event vocabulary.

## Provider packages

Each built-in provider is its own package under `providers/`. The
[provider index](./docs/providers/index.md) links to a page for each, with its config fields,
examples and caveats.

Every HTTP-based provider's `Config.Template` selects the JSON payload shape: `"minimal"`,
`"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `Config.CustomTemplate` (a Go
`text/template` string with a `toJSON` helper function available, e.g. `{{toJSON .Message}}`) if it
is not empty, and otherwise the minimal payload. The
[webhook provider](./docs/providers/webhook.md#form-bodies) can also send the rendered object as
form fields (`Config.BodyFormat`). Rendering has fixed
[size, step and time limits](./docs/INTEGRATION.md#template-limits).

## Provider registry

Every provider package self-registers with a small, generic factory registry at the module root,
mirroring the `database/sql` driver pattern: `notify.Register(name, factory)` is called from each
package's `init()`, and `notify.New(name, config)` looks up and constructs a `Sender` by name at
runtime — useful when the provider type is only known at runtime (e.g. loaded from a database row
or config file), not hardcoded at compile time.

```go
import (
	notify "github.com/styxworks/hermes"
	_ "github.com/styxworks/hermes/providers/all" // registers all built-in providers
)

wrapper := transport.NewWrapper()
sender, err := notify.New("discord", map[string]any{
	"transport":   wrapper,
	"webhook_url": "https://discord.com/api/webhooks/123456789/abcDEF",
})
```

`notify.RegisteredTypes()` returns the sorted list of provider names currently linked into your
binary — handy for populating a UI dropdown or validating a config value against exactly what's
compiled in, without hardcoding your own list.

The registry is an **additive convenience/discovery layer**, not a replacement for the typed
constructors — `discord.New(discord.Config{...}, wrapper)` remains the recommended path when you
don't need runtime discovery, since it keeps full compile-time type safety. See
[ARCHITECTURE.md](./ARCHITECTURE.md) for how to add a new provider to the registry, and
[docs/INTEGRATION.md](./docs/INTEGRATION.md) for a full integration walkthrough into your own
project.

`notify.Describe(name)` returns a provider's display name, categories and settings, so that a host
can list providers and draw a settings form without per-provider code. `notify.New` checks the
settings and returns a `*notify.SettingError` naming the key. **Upgrading:** it now rejects stored
settings that it used to accept; see [Describing providers](./docs/INTEGRATION.md#describing-providers).

`providers/all` holds the providers of the root module only. A provider shipped as its own module
needs its own blank import as well. [`providers/mqtt`](./docs/providers/mqtt.md) (experimental, not
released yet) is one:

```go
import _ "github.com/styxworks/hermes/providers/mqtt" // registers "mqtt"
```

It connects through a dialer that you supply, not through the `transport.Wrapper`, so the Wrapper's
policy covers the HTTP providers only.

## Transport: SSRF-safe dispatch with retries

`transport.Wrapper` is the shared delivery primitive every HTTP-based provider package dispatches
through:

- Retries on `429`/`5xx`/transient network errors with exponential backoff + jitter (configurable
  via `RetryPolicy`). For requests that are not safe to repeat, set
  `Request.RetryOnlyIfUnsent`: it then retries only when the connection could not be dialled or the
  response was `429`, and never after a followed redirect. Anything it cannot classify (timeouts,
  `5xx`, proxy or TLS failures) is returned without a retry. This limits what the `Wrapper`
  re-sends; it does not guarantee single delivery. It assumes your `ClientFactory`'s transport
  does not retry or follow redirects itself.
- Sends `POST` by default. `Request.Method` also accepts `PUT`, and nothing else. Retries repeat the
  same method, URL and body, so a repeated `PUT` is idempotent only if the URL identifies the
  operation.
- Stops waiting and retrying once the `Send` context ends; `errors.Is` then normally matches
  `context.Canceled` or `context.DeadlineExceeded`, but a success status that has already arrived is
  still a success. The built-in validator's DNS lookup stops too; a validator you supply is not
  interrupted. A context error does **not** mean the notification was not delivered, so re-sending
  can duplicate it. See
  [Cancellation and deadlines](./docs/INTEGRATION.md#cancellation-and-deadlines).
- Validates the destination URL (and every redirect target) through a pluggable `URLValidator`.
- Follows only `307` and `308` redirects, which keep the method and body, and only within the
  original origin (or an `http` to `https` upgrade on the default ports, never back). Any final `3xx` is an
  error, and a refused redirect is not retried. See
  [Redirects](./docs/INTEGRATION.md#redirects).
- Caps request bodies at 256 KiB and response bodies at 1 MiB. The response status decides the
  outcome: a success status whose body is larger or cannot be read is a success with
  `Result.ResponseBodyIncomplete` set. A `101` is an error. See
  [Response bodies](./docs/INTEGRATION.md#response-bodies).
- Allowlists outbound headers (`Content-Type`, `User-Agent`, `Accept`, `X-Request-ID`,
  `X-Gotify-Key`, `Authorization`, `Content-Encoding`, `TTL`, `Urgency`, `Topic`), matching names
  ignoring case — anything else you pass in `Request.Headers` is silently dropped. Headers that your
  own user chooses go in `Request.CustomHeaders`, which is not limited to that list: framing,
  hop-by-hop, encoding and cloud metadata names are rejected, and the values are treated as secrets.
  The [webhook provider](./docs/providers/webhook.md#request-headers) sets it from
  `Config.Headers`.
- Rejects destination URLs carrying credentials, fragments, or common auth-looking query
  parameters (`token`, `auth`, `apikey`, `api_key`).

The list above describes `Send`. For code that has to speak a provider's API itself,
`(*transport.Wrapper).HTTPClient(baseURL, limits)` returns an `*http.Client` that is bound to that
origin, validates every request and redirect, and caps bodies, but has no retries, header allowlist
or error sanitising. It serves, for example, a `matrix.Encryptor`, the seam for Matrix end-to-end
encryption. An experimental one ships as a separate Go module,
[`providers/matrix/e2ee`](./providers/matrix/e2ee/README.md), so its dependencies reach only hosts
that use it. See [the Matrix page](./docs/providers/matrix.md#end-to-end-encryption).

```go
wrapper := transport.NewWrapper(
	transport.WithAllowHTTP(false),          // reject plain HTTP (and loopback) destinations
	transport.WithRetryPolicy(transport.RetryPolicy{
		MaxAttempts: 5,
		BaseDelay:   250 * time.Millisecond,
		MaxDelay:    5 * time.Second,
	}),
)
```

### Bringing your own SSRF policy

With no options, `NewWrapper()` uses a conservative, dependency-free built-in `DefaultURLValidator`
(rejects non-HTTPS unless `allowHTTP`, rejects IP literals and DNS-resolved addresses in RFC 1918 /
loopback / link-local / other reserved ranges and a few cloud platform addresses; see
[SECURITY.md](SECURITY.md#scope) for the list and its gaps) and a plain `*http.Client` with no
additional hardening. That's enough to be useful standalone, but a production host with its own SSRF
infrastructure (DNS-rebinding protection at dial time, a shared IP-blocklist, etc.) should override
both:

```go
wrapper := transport.NewWrapper(
	transport.WithClientFactory(func(allowHTTP bool, maxRedirects int) *http.Client {
		return myapp.NewSafeHTTPClient(allowHTTP, maxRedirects) // your own hardened client
	}),
	transport.WithURLValidator(func(rawURL string, allowHTTP bool) (string, error) {
		return myapp.ValidateExternalURL(rawURL, allowHTTP) // your own SSRF policy
	}),
)
```

A `URLValidator` receives no context, so bound its DNS lookups with your own timeout: neither the
`Send` context nor your client's `Timeout` interrupts it. The same applies if you pass
`transport.DefaultURLValidator` to `WithURLValidator` (or wrap it); omit the option to keep the
built-in lookup context-aware.

## Email

Unlike the HTTP providers, `providers/email` never dials SMTP and never renders HTML by default —
both are host-supplied interfaces, since this module has no opinion on your mail transport or
branding:

```go
type Mailer interface {
	Send(ctx context.Context, recipients []string, subject, htmlBody string) error
}

type TemplateRenderer interface {
	Render(templateName string, msg notify.Message) (htmlBody string, err error)
}
```

```go
sender := email.New(email.Config{
	Recipients:    []string{"ops@example.com"},
	SubjectPrefix: "[MyApp] ", // "" by default — no branding baked in
	Mailer:        myMailer,   // required: your SMTP wrapper
	// Renderer and TemplateName are optional — omit them to use the
	// built-in neutral, unbranded HTML template.
})
```

If you don't supply a `Renderer`, `Send` renders one neutral, inline-styled HTML template (no logo,
no product name) — good enough to get working email out of a fresh integration with zero config.
Supply your own `Renderer`/`TemplateName` to plug in branded, event-differentiated templates.

## Testing your own integration

Every provider's `Config` takes a `*transport.Wrapper`, and `transport.NewWrapper` takes a
`ClientFactory` — so tests can inject a fake `http.RoundTripper` that fabricates responses without
touching the network, and a passthrough `URLValidator` that skips SSRF checks against a local test
server. See any `providers/*/*_test.go` file in this repo for the pattern.

## Comparison with shoutrrr and notify

As of December 2026. All three are MIT-licensed Go notification libraries, and the other two cover
far more services than Hermes does.

- [shoutrrr](https://github.com/nicholas-fedor/shoutrrr) configures each destination as a URL and
  has more than 30 services, including Microsoft Teams, Matrix, PagerDuty and Twilio. It also has a
  built-in SMTP client, a CLI, a container image and a GitHub Action, and it accepts your own HTTP
  client and dialer for egress control. This refers to the `nicholas-fedor/shoutrrr` fork, which is
  releasing actively; the latest tagged release of the original
  [containrrr/shoutrrr](https://github.com/containrrr/shoutrrr) is v0.8.0, from August 2023.
- [nikoksr/notify](https://github.com/nikoksr/notify) has more than 30 services, including Amazon
  SES and SNS, Firebase Cloud Messaging, Twilio and Web Push, many of them built on third-party
  client libraries. One `Send` call fans a subject and message out to every service you registered.

Hermes is worth a look if you want:

- a typed `Config` struct per provider, with a registry for choosing one by name at runtime;
- one replaceable transport that applies destination validation, redirect rules, retries and size
  limits to every HTTP-based provider.

Hermes has no CLI, no built-in SMTP client (you supply a `Mailer`) and no built-in fan-out (you loop
over your senders).

## Project status

Hermes is pre-1.0. It was extracted from [Charon](https://github.com/Wikid82/charon)'s notification
engine, and the long-term direction is an [Apprise](https://github.com/caronc/apprise)-style common
interface over a larger provider catalog. Planned services are tracked in
[issue #116](https://github.com/StyxWorks/hermes/issues/116); comment there, or open an issue, before
writing a new provider. (`providers/apprise` is something else: it forwards to an Apprise API server
that you run.)

## Contributing

Bug reports and pull requests are welcome; see [CONTRIBUTING.md](./CONTRIBUTING.md).

## Security

See [SECURITY.md](./SECURITY.md) for how to report a vulnerability privately, the known
vulnerabilities list, and what the built-in SSRF protection does and does not cover.

## License

MIT — see [LICENSE](./LICENSE). The optional
[Matrix encryption module](./providers/matrix/e2ee/README.md#dependencies-and-licences) depends on
`maunium.net/go/mautrix` and `go.mau.fi/util`, which are MPL-2.0. The
[MQTT module](./providers/mqtt/README.md#dependencies-and-licences) depends on
`github.com/coder/websocket`, which is ISC.
