# Integrating `hermes` into your project

This guide is for someone bringing this module into their **own, unrelated** project — not for
working on this module itself (see [ARCHITECTURE.md](../ARCHITECTURE.md) for that) and not
specific to Charon, the project this module was originally extracted from.

## Who this is for

A Go developer building a self-hosted or small-team application who needs to fire outbound alerts
to chat/push/email destinations and doesn't want to hand-roll SSRF-safe HTTP dispatch, retries, or
per-service payload quirks. As the README puts it: most projects that need this end up
re-implementing the same things badly.

**This is explicitly not for you if:**

- You need an Apprise-style URL-scheme dispatcher (`discord://...`) today — not yet implemented
  (see the README's "Project status" section for the long-term direction).
- You need inbound or two-way messaging — this module is send-only.

## What it does / doesn't do

**Does:**

- SSRF-safe outbound HTTP dispatch with retry/backoff (`transport.Wrapper`) — destination
  validation, redirect re-validation, request/response size caps.
- A uniform `Sender` interface across the built-in providers: Discord, Slack, ntfy, generic
  webhook, email and more (see the [provider index](providers/index.md)). Email is the exception to
  the HTTP dispatch above: it hands off to a `Mailer` you supply and does not use
  `transport.Wrapper`.
- JSON payload templating with a shared `text/template` engine plus a `toJSON` helper.
- A self-registering factory/discovery layer (`notify.Register`/`notify.New`/
  `notify.RegisteredTypes`) for constructing a `Sender` by name at runtime.

**Doesn't:**

- Own any database, config file format, or HTTP framework.
- Provide inbound webhook receiving.
- Persist retries across a process restart — retries are in-process, in-request only.
- Provide a URL-scheme dispatch convention (yet).

## When to reach for it vs. rolling your own

**Reach for it if:**

- You need two or more of the destinations in the [provider index](providers/index.md).
- You want retry/backoff and SSRF hardening without writing it yourself.
- You're fine supplying your own HTTP client factory / SSRF policy / SMTP mailer via the module's
  dependency-injection seams (see "Why it's built this way" below).

**Roll your own if:**

- You need exactly one destination type with a very custom payload shape and don't want any of the
  shared machinery.
- You need transport types this module doesn't have (SMS, inbound webhooks, message queues).

## Where it fits in a typical app's architecture

```
 domain event                     startup (once)
      │                                 │
      ▼                                 ▼
 build a notify.Message      build one shared *transport.Wrapper
      │                      (+ Mailer/TemplateRenderer if using email)
      │                                 │
      └──────────────┬──────────────────┘
                      ▼
     construct Sender(s): typed New(cfg, wrapper) directly,
     OR notify.New(providerType, config) via providers/all
                      │
                      ▼
              sender.Send(ctx, msg)
                      │
                      ▼
        called from wherever your app fires alerts today
        (a notification service, an error handler, a monitor loop)
```

This module is a **dispatch layer your service layer calls into** — it does not own your request
lifecycle, your background job scheduler, or your config file format.

## Why it's built this way

The module has zero database/framework/HTTP-server knowledge by design: every environment-specific
concern is a constructor-injected interface (`transport.ClientFactory`, `transport.URLValidator`,
`email.Mailer`, `email.TemplateRenderer`, `matrix.Encryptor`, `mqtt.Dialer`). This is what makes it equally usable from a Gin+GORM web
app, a CLI tool, or a serverless function — nothing in the module assumes any of those. It's also
why the provider registry (`notify.New`) accepts a generic `map[string]any` rather than forcing a
specific config-file format, struct tag convention, or framework binding: the registry boundary has
to work for both plain-data providers (Discord's `WebhookURL` string) and providers whose config
carries actual Go values a host constructs at startup (email's `Mailer`/`TemplateRenderer`
interfaces) — see [ARCHITECTURE.md](../ARCHITECTURE.md) for the full rationale.

## How to integrate — end-to-end walkthrough

**1. Get the module:**

```sh
go get github.com/styxworks/hermes@latest
```

**2. Register the providers you want.** Either blank-import everything for zero-touch discovery:

```go
import _ "github.com/styxworks/hermes/providers/all"
```

or hand-pick individual providers if you'd rather control exactly what's linked into your binary
(smaller binary, no unused transitive dependencies):

```go
import (
	_ "github.com/styxworks/hermes/providers/discord"
	_ "github.com/styxworks/hermes/providers/email"
)
```

Both are equally supported; neither requires a different `notify.Register`/`New` API. Pick
`providers/all` if you want a new provider to become available automatically after a `go get`
version bump with no code change on your side; hand-pick if you'd rather that be a deliberate,
reviewed decision.

`providers/all` holds the root module's providers only. `mqtt` is a module of its own
(experimental, not released yet), so add it and import it separately; see
[The dialer seam](#the-dialer-seam):

```go
import _ "github.com/styxworks/hermes/providers/mqtt"
```

**3. Build a shared `transport.Wrapper` once, at startup:**

```go
wrapper := transport.NewWrapper(
	transport.WithAllowHTTP(false),
	// transport.WithClientFactory / transport.WithURLValidator: supply your own
	// SSRF-hardened HTTP client and destination-validation policy in production —
	// see the README's "Bringing your own SSRF policy" section.
)
```

**4. Construct a sender.** Via `notify.New` for a runtime-determined provider type (e.g. one row of
provider config loaded from your database):

```go
sender, err := notify.New("discord", map[string]any{
	"transport":   wrapper,
	"webhook_url": "https://discord.com/api/webhooks/123456789/abcDEF",
	"template":    "minimal",
})
if err != nil {
	log.Fatalf("unsupported or misconfigured provider: %v", err)
}
```

Or skip the registry and call the typed constructor directly when you already know the provider
type at compile time — this keeps full compile-time type safety and is the recommended path when
you don't need runtime discovery:

```go
sender := discord.New(discord.Config{WebhookURL: "https://discord.com/api/webhooks/..."}, wrapper)
```

Every provider follows this same two-path shape. `providers/email` is the one exception worth
flagging here: its `Mailer` (your own SMTP wrapper) is a host-constructed Go value, not plain data,
so it goes directly into the registry's config map rather than a string/number. A
`TemplateRenderer` of your own receives a `msg.Body` that can hold line breaks, and must show them
itself. See [providers/email](providers/email.md).

Each provider has its own page under `docs/providers/` with the full config-field reference, a
worked example in both constructor forms, and provider-specific notes/caveats — start at the
[provider index](providers/index.md). A few are worth a callout here:

- **Web Push** (`providers/webpush`) has a different `Config` shape than every other provider: one
  call site per subscriber, fanning a single message out across many `*Client` values that share
  the same VAPID identity (set up once with `webpush.GenerateVAPIDKeyPair()`). See
  [providers/webpush](providers/webpush.md) for the fan-out pattern.
- <a id="pinglet"></a><a id="apprise"></a>**Pinglet** (`providers/pinglet`) and **Apprise**
  (`providers/apprise`) each have provider-specific caveats worth reading before you wire either
  in — namespace/topic validation and the Pinglet Pro `data` field for Pinglet; mutually exclusive
  `ConfigKey`/`URLs` modes for Apprise, which also does not retry a request that may have been
  delivered (server-side fan-out), so your client timeout must cover the whole fan-out.
- **Matrix** (`providers/matrix`) sends to a room on a homeserver. Messages are not end-to-end
  encrypted, even in encrypted rooms, unless you [supply an encryptor](#the-encryptor-seam), and a
  homeserver on a private network needs your own `URLValidator`: see
  [providers/matrix](providers/matrix.md) before you wire it in.
- **Notifiarr** (`providers/notifiarr`) is a hosted service that posts to a Discord channel; the
  self-hosted Notifiarr client does not relay notifications. The API key is part of the request
  URL, and its success response has not been confirmed against a live account: see
  [providers/notifiarr](providers/notifiarr.md) before you wire it in.
- **Trigv** (`providers/trigv`) is a hosted push service. `Retry-After` is not honoured, `Send` can
  return an error for a push that was delivered, and calling it again can push twice. It has not been
  verified against a live account: see [providers/trigv](providers/trigv.md) before you wire it in.
- **Zulip** (`providers/zulip`) sends channel (stream) and direct messages to a Zulip Cloud or
  self-hosted server. Direct messages require Zulip Server 7.0+. It sets `RetryOnlyIfUnsent`
  (non-idempotent on servers before 14.0), `Retry-After` is not honoured, and a self-hosted
  plain-HTTP or private-network server needs `transport.WithAllowHTTP` and/or
  `transport.WithURLValidator`. It has not been verified against a live server: see
  [providers/zulip](providers/zulip.md) before you wire it in.
- **Twilio** (`providers/twilio`) sends SMS (and WhatsApp-prefixed) messages to a single recipient
  via Twilio's Programmable Messaging REST API. It sets `RetryOnlyIfUnsent` (Twilio's
  `Messages.json` endpoint does not accept `Idempotency-Key`), `Retry-After` is not honoured, and
  an error after sending does not prove nothing was accepted or billed — calling `Send` again may
  send a duplicate billable message. Prefer a least-privilege API Key (`APIKeySID` with its secret
  in `AuthToken`) over the Account Auth Token. It has not been verified against a live Twilio
  account, regional endpoint, or WhatsApp sender: see [providers/twilio](providers/twilio.md)
  before you wire it in.

**5. Dispatch a message:**

```go
err = sender.Send(ctx, notify.Message{
	Title:     "Disk usage high",
	Body:      "Volume /data is at 92% capacity.",
	EventType: "disk_usage",
	Data:      map[string]any{"Host": "db-01", "Percent": 92},
})
```

**6. Handle/log the error.** `Send` never panics; a failure (bad destination, provider rejected the
payload, network error after retries) is always a returned `error`:

```go
if err != nil {
	log.Printf("notify: failed to send to discord: %v", err)
	// decide your own policy: retry later, alert on a fallback channel, just log — this
	// module makes no decision for you beyond in-request retry/backoff.
}
```

A rejected setting is a `*notify.SettingError`, from `notify.New` or, with a typed constructor, from
`Send`: see [Describing providers](#describing-providers).

The HTTP providers keep configured secrets out of these errors, within the
[stated limits](../SECURITY.md#scope). Errors from your own `Mailer`, `TemplateRenderer` and
`Encryptor` are wrapped unchanged, so keep secrets out of them.

If you call `wrapper.Send` yourself, list the request's secrets in `transport.Request.Secrets`, so
that no excerpt of a provider's error message holding one is reported.

**Upgrading:** `transport.Request` has a new field, `Secrets`. An unkeyed `transport.Request{...}`
literal no longer compiles: use field names.

**Upgrading: webhook headers and method.** `transport.Request` has a new field, `CustomHeaders`, and
`webhook.Config` has new fields, `Headers` and `Method`.

- Unkeyed `transport.Request{...}` and `webhook.Config{...}` literals no longer compile: use field
  names.
- A `headers` or `method` key already stored in a webhook config was ignored before. Now a `headers`
  string is sent as headers, or fails `notify.New` if malformed, and `method` selects the method. A
  `method` other than `"POST"`, `"PUT"` or empty, or a non-string value under either key, fails
  `notify.New`. Check stored configs before you upgrade.
- `headers` is the first secret multiline setting. A form that renders every
  [multiline field](#describing-providers) unmasked would show credentials: honour `Secret`, mask the
  value and store it sealed. It is also a `Destination` setting.

**Upgrading: webhook form bodies.** `webhook.Config` has a new field, `BodyFormat`, and the registry a
new key, `body_format`; see [Form bodies](providers/webhook.md#form-bodies).

- Unkeyed `webhook.Config{...}` literals do not compile: use field names.
- A `body_format` key already stored in a webhook config was ignored before. Now a value other than
  `"json"`, `"form"` or empty, or a non-string value, fails `notify.New`. `"form"` changes how the
  payload is sent, and fails `notify.New` if `headers` sets a non-form `Content-Type`. Check stored
  configs before you upgrade.
- The excerpt of a provider's error message is left out in more cases, for every provider: `+` is
  also read as a space, and the values of a form body count as secrets.

### The encryptor seam

`matrix.Config.Encryptor` is where Matrix end-to-end encryption plugs in. You implement one method,
`Encrypt(ctx, matrix.EncryptRequest) (json.RawMessage, error)`, set `Config.Encrypt`, and `Send`
posts the result instead of the plain message, or fails without sending it. An experimental
implementation ships as a separate Go module,
[`providers/matrix/e2ee`](../providers/matrix/e2ee/README.md), so that hosts which do not encrypt get
no new dependencies; its `Store` and `OnSkipped` are seams that you supply. The contract and examples
are on [the Matrix page](providers/matrix.md#end-to-end-encryption).

### The dialer seam

A provider described as `notify.ConnectionDirect` speaks its own protocol, over a connection that a
dialer of yours opens. `mqtt` is the one so far:

```go
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}
```

Pass it as `mqtt.Config.Dialer` or `config["dialer"]`. It is required, and it is the whole network
policy of that provider: your `Wrapper`, `ClientFactory` and `URLValidator` do not apply. Use the
[guarded dialer](#guarded-dialer), or your own that checks the address it really connects to:

```go
sender, err := notify.New("mqtt", map[string]any{
	"dialer":     transport.NewDialer(),
	"broker_url": "mqtts://broker.example.com",
	"topic":      "alerts/hermes",
})
```

See [the MQTT page](providers/mqtt.md) for private networks, plaintext (`allow_plaintext`, which
your code decides) and what a successful `Send` means.

**Upgrading:** if you offer every `notify.RegisteredTypes()` entry without filtering on
`Connection`, `mqtt` appears once you import it, and fails with a `dialer` error until you supply
one.

### Calling a provider's API yourself

An encryptor, or other code of yours that must call a provider's API, can get a guarded client from
the same `Wrapper`, so your `ClientFactory` and `URLValidator` apply to it too:

```go
client, err := wrapper.HTTPClient("https://api.example.com", transport.HTTPClientLimits{
	MaxRequestBytes:  4 << 20, // zero means transport.MaxRequestBodyBytes
	MaxResponseBytes: 4 << 20, // zero means transport.MaxResponseBodyBytes
})
```

Use `Send` to deliver notifications; this client differs from it:

- It is bound to the origin of the base URL (the base URL's path is not used). A request elsewhere is
  refused.
- There are no retries, no header allowlist and no error sanitising: its errors can quote URLs.
- Framing and routing headers (`Host`, `Content-Length`, `Transfer-Encoding`, `Trailer`,
  `Connection`, `Upgrade`, `Accept-Encoding`) are removed. A request body is read into memory before
  it is sent.
- Cookies are dropped if your validator returns a URL of another origin, or you set another `Host`.
- The checks live in the client's `Transport`: wrap it if you need to, never replace it, and forward
  `CloseIdleConnections`. Keep its `CheckRedirect` too.
- As with `Send`, only dial-time checks in your `ClientFactory`'s client stop DNS rebinding.

The doc comment of `Wrapper.HTTPClient` has the full contract.

### Guarded dialer

`transport.NewDialer(allow...)` returns a `*net.Dialer` that connects only to public addresses, plus
those in the prefixes you give it. It checks each resolved address just before connecting, so it
stops DNS rebinding. It dials TCP and UDP only, and a refusal matches
`transport.ErrAddressNotAllowed`. Use it in your `ClientFactory` to add that check to the HTTP
providers:

```go
dialer := transport.NewDialer()
dialer.Timeout = 5 * time.Second

// One transport, shared by every client the factory returns.
roundTripper := &http.Transport{
	DialContext:         dialer.DialContext,
	Proxy:               nil, // with a proxy, only the proxy's address is checked
	ForceAttemptHTTP2:   true,
	TLSHandshakeTimeout: 5 * time.Second,
	IdleConnTimeout:     90 * time.Second,
}

wrapper := transport.NewWrapper(
	transport.WithClientFactory(func(bool, int) *http.Client {
		return &http.Client{Transport: roundTripper, Timeout: 10 * time.Second}
	}),
)
```

- A prefix is trusted in full: every port of every address in it, link-local and cloud metadata
  addresses included. Keep it as narrow as you can.
- A prefix only widens the dialer. The built-in `DefaultURLValidator` still rejects private
  destinations, so reaching one over HTTP also needs your own `WithURLValidator`.
- Loopback is refused unless a prefix covers it, even for `localhost` with
  `transport.WithAllowHTTP(true)`.

The doc comment of `transport.NewDialer` has the full rules.

### Template limits

The module needs `encoding/json/v2`: build it with Go 1.27 or later, without
`GOEXPERIMENT=nojsonv2`, or it does not compile.

Rendering a template, built-in or custom, is bounded. A `Send` or `webhook.RenderPreview` that passes
a limit returns an error and sends nothing.

| Limit | Value |
|---|---|
| Template source | 10 KiB |
| Rendered output | 1 MiB |
| One string from `print`, `printf`, `println`, `html`, `js`, `urlquery`, `toJSON`, a method with arguments or `call` | 1 MiB |
| All of those strings in one render, added together | 8 MiB |
| `range` iterations plus template invocations | 100,000 |
| Nesting of `template` and `block` invocations | 100 |
| Execution time | 5 seconds |

- The output limit also applies to the built-in templates, so a `Message` whose encoded form passes
  1 MiB fails to render. `transport.Wrapper` accepts request bodies up to 256 KiB.
- `print`, `println` and `printf` work out the size before building the string, rounding up
  slightly. `html`, `js`, `urlquery` and `toJSON` stop once their result passes the limit.
- A method or `call` target builds its result in your own code, so its size is checked only after it
  is built. A method without arguments is not counted.
- Time is checked at each `range` iteration, each template invocation and each call of `print`,
  `printf`, `println`, `html`, `js`, `urlquery` or `toJSON`. Your own code is not interrupted: a method, `call` target or iterator in `Message.Data` that blocks
  keeps `Send` waiting.
- `range` over a channel is not supported.

### Cancellation and deadlines

`transport.Wrapper.Send`, and so every HTTP-based provider, stops waiting and retrying once `ctx`
ends, including in the middle of a backoff delay. `providers/mqtt` does the same over your dialer's
connection. `providers/email` passes `ctx` to your `Mailer`,
and `providers/matrix` passes it to your `Encryptor`; each decides how to honor it.

The destination is validated before anything is sent, and each redirect target again. The built-in
validator's DNS lookup stops when `ctx` ends. A validator you supply with
`transport.WithURLValidator` receives no context, so `Send` waits for it to return: bound its
lookups with your own timeout. That includes `transport.DefaultURLValidator` passed explicitly; omit
the option to keep the context-aware behavior. Your client's `Timeout` does not bound the validation
lookup, only `ctx` does.

```go
ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
defer cancel()

err := sender.Send(ctx, msg)
if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
	// Delivery is unknown: the destination may already have the notification.
}
```

- **A context error does not mean the notification was not delivered.** A request may have reached
  the destination before `ctx` ended, so re-sending can duplicate it, notably with
  [Apprise](providers/apprise.md), which may still be fanning it out.
- **A nil error does not mean your `ctx` is still live.** Once a status below `300`, except `101`,
  has arrived, `Send` returns nil even if `ctx` ends while the body is being read. Check `ctx.Err()`
  if you need to know.
- A context error from `transport.Wrapper.Send` always means that `ctx` ended; a client timeout does
  not match. A `Mailer` or an `Encryptor` can return such an error for its own reasons.
- After `ctx` has ended, an interrupted backoff or built-in validator lookup, a failure to get a
  response, or a failure to read the body of a response with a status of `300` or more reads
  `outbound request cancelled: ...` (behind the provider's own prefix). It replaces the status or
  transport reason.
- Not every failure after `ctx` ends reads that way. A refused redirect keeps its own error (except
  as below), and so does a `101`, or a status of `300` or more whose body was read to its end or up to
  the size limit, unless a retry was about to wait.
- With the built-in validator and an already-ended `ctx`, a host name is not looked up, so one that
  would have been rejected (unresolvable or disallowed), as destination or redirect target, reports
  cancellation instead. It is still not sent to.

### Destination paths

`transport.Wrapper` sends the percent escapes in a URL path as written, and escapes characters such
as a space or `é`. If a path needs that escaping, the whole path is re-encoded, so `%2F` in it is sent
as `/`; write such a URL fully escaped. A `URLValidator` with
path rules should parse the URL and check the decoded path: a search of the raw string for `..` does
not match `%2e%2e`.

**Upgrading:** releases up to and including v0.6.4 escaped the path a second time (`%20` arrived as
`%2520`, and `(` as `%28`). If a server, proxy rule or `URLValidator` was set up to match that form,
change it to match the URL as configured. If a server now rejects a literal `[` or `]`, write it as
`%5B` or `%5D` (this works when nothing else in the path needs escaping).

### Redirects

`transport.Wrapper`, and so every HTTP-based provider, follows only `307` and `308` redirects,
which keep the method (`POST` or `PUT`) and body. A nil error means the final response status was
below `300` and not `101`.

- A redirect is followed only within the origin of the original URL: the same host name, with the
  same scheme and port, or an upgrade from `http` to `https` on the default ports. Another host name
  (subdomains included), another port and `https` to `http` are refused. Configure the final URL.
- `301`, `302` and `303` are never followed, and any other final `3xx` is an error too, including
  one your client leaves unfollowed by returning `http.ErrUseLastResponse`.
- A refused redirect (those statuses, a target outside the origin, a target your `URLValidator` rejects, or an error from your
  `CheckRedirect`) is not retried. Neither is a redirect whose `Location` cannot be parsed.
- **Post/redirect/get endpoints:** an endpoint that processes the `POST` or `PUT` and then answers
  `302` or `303` is reported as failed although it may have delivered. Do not blindly re-send on
  that error, or you may duplicate the notification.
- An `http` or otherwise outdated URL that the server redirects with `301`/`302` now fails: configure
  the final URL.
- A client from your `ClientFactory` with a nil `CheckRedirect` stops after 10 redirects; your own
  `CheckRedirect` sets its own limit. The `Wrapper` guards a copy of the client, so the one your
  factory returns is not modified.

### Response bodies

`transport.Wrapper.Send` reads at most 1 MiB (`transport.MaxResponseBodyBytes`) of a response body.
If the body is longer or cannot be read to its end, the status still decides the outcome:

- **Below `300`, except `101`:** a success, even if `ctx` ended during the read.
  `Result.ResponseBodyIncomplete` is true and `Result.ResponseBody` is nil, never a partial body. If
  you call `wrapper.Send` yourself and interpret the body, check that field first: the request was
  accepted, but what the body said is unknown.
- **`101`:** `provider returned status 101`, without a retry. The body is not read.
- **`300` or more:** `provider returned status N`, without the provider's message, after the usual
  retries (`Request.RetryOnlyIfUnsent` still applies). If `ctx` has ended and the body could not be
  read, it is the [cancellation error](#cancellation-and-deadlines) instead.

The built-in providers ignore the body of a success, except
[Notifiarr](providers/notifiarr.md#response-check), [Twilio](providers/twilio.md#response-check) and
[Zulip](providers/zulip.md#response-check), which can miss a rejection in an incomplete body.

**Upgrading:** earlier releases returned an error for any response body that was too large or could
not be read.

- Such a response with a status below `300`, except `101`, is now a nil error, from every provider that
  uses the `Wrapper`, also when `ctx` ended during the read. Code that treats nil as "`ctx` is still
  live" must check `ctx.Err()`.
- Such a `429` or `5xx` is now retried under the usual rules. A server that sends the headers and
  then stalls can hold `Send` for one client timeout per attempt, plus backoff. `ctx` still bounds
  it.
- `Send` no longer returns `response payload exceeds maximum size`, `read response body: ...` or
  `close response body: ...`. The first still comes from `Wrapper.HTTPClient` bodies.
- A `101` is now an error; releases before 0.14.0 could return nil for it. There, such a reply could
  also hold `Send`, or a request from a `Wrapper.HTTPClient` client, past `ctx` and the client
  timeout. Such a client now returns an empty body for a `101`. See the
  [security advisory](https://github.com/StyxWorks/hermes/security/advisories/GHSA-6j29-wwg4-mx4h).
- A client timeout while the body is read no longer matches `context.DeadlineExceeded`.
- `transport.Result` has a new field, `ResponseBodyIncomplete`. An unkeyed `transport.Result{...}`
  literal no longer compiles: use field names.

**Testing your integration:** see the README's ["Testing your own
integration"](../README.md#testing-your-own-integration) section for how to inject a fake HTTP
round-tripper and a passthrough URL validator so your tests never touch the network.

## Describing providers

Every built-in provider publishes a `notify.Description`, so your application can list providers,
group them by category and draw a settings form without per-provider code. Hermes renders nothing,
and all text is English.

```go
for _, name := range notify.RegisteredTypes() {
	d, ok := notify.Describe(name)
	if !ok {
		continue // a provider of your own, without a description
	}
	switch d.Connection {
	case notify.ConnectionHTTP, notify.ConnectionHost, notify.ConnectionDirect:
	default:
		continue // a connection your code does not support
	}
	for _, s := range d.Settings {
		if !s.HostProvided {
			addField(d, s) // your form code
		}
	}
}
```

Rules for your side:

- Offer a provider only if you support its `Connection` and can meet its `HostCode`. `http` sends
  through your `*transport.Wrapper`; `host` hands the message to your code (email's `Mailer`);
  `direct` means the provider opens its own connection through a dialer you supply, so your
  `Wrapper` and `URLValidator` do not apply to it (`mqtt` is the one so far; see
  [The dialer seam](#the-dialer-seam)). Treat a provider as a public service unless `SelfHosted`.
- Treat an unknown `Connection` or `InputType` as unsupported, and list an unknown `Category` under
  "other". The first category decides where a provider is listed.
- Pass each setting as the Go type of its `Type`. `nil` or an absent key is unset (except `matrix`'s
  `encrypt` and `encryptor`, which reject `nil`), and unknown keys are ignored.

  | `InputType` | Go type |
  |---|---|
  | `InputString`, `InputMultiline`, `InputURL`, `InputSelect` | `string` |
  | `InputList` | `[]string`, or `[]any` of strings |
  | `InputNumber` | `int`, `int64` or a whole `float64` |
  | `InputBool` | `bool` |
  | `InputObject` | a Go value your code builds; never typed by a user |

- `Secret`: mask the value and store it sealed, also when it is `InputMultiline` (webhook's
  `headers`). `Destination`: a change can change which server
  receives the request or a credential, or who receives the message; apply your own policy, such as
  asking for credentials again.
- `HostProvided`: your code supplies the value. `Needs`: offer the setting only if you can supply the
  one it names.
- Exactly one key of each `ExactlyOne` group must be set. `Default` is what an unset setting means,
  and `Example` is a fake value to use as a placeholder.
- A provider supports message templates if it has a `template` key. `"minimal"` and `"detailed"` use
  the built-in payload. `"custom"`, unset or any other value uses `custom_template` if it is not
  empty, and otherwise the minimal payload.
- `FormerKeys` lists old names that `New` rejects. Use them to migrate stored settings, and check the
  `Note`: it is empty when the stored value works unchanged.

### Checking settings on save

`notify.New` checks settings offline, so you can call it when a user saves them:

```go
_, err := notify.New(providerType, config)
var settingErr *notify.SettingError
if errors.As(err, &settingErr) {
	showFieldError(settingErr.Key, settingErr.Error()) // your form code
}
```

- Every error of a built-in factory is a `*notify.SettingError`, and its text never holds the value.
  "No provider registered" is not one.
- Passing does not mean a message will arrive: your `URLValidator` runs at `Send`, and templates are
  not parsed (check one with `webhook.RenderPreview`).
- If you classify errors by their text, or skip a check when building a sender fails, match
  `*notify.SettingError` too: these failures now come from `New` rather than `Send`.

### Upgrading: settings `New` now rejects

**Breaking.** `notify.New` used to check little more than `transport`, `mailer`, `matrix`'s
encryption keys and renamed keys. Other bad values failed at `Send`, or were read as unset. Stored
settings can therefore now fail at `New`: handle the error per destination, so that one bad row does
not stop your application.

| Provider | `New` rejects |
|---|---|
| all | A missing required setting. A value of the wrong Go type: for example `"60"` or `60.5` for `ttl`, a number for a `chat_id` or `channel_id`, or a list holding a non-string. |
| [apprise](providers/apprise.md#build-time-errors) | A bad `base_url`; both or neither of `config_key` and `urls`; a malformed `config_key`; a blank `urls` entry; an unknown `notify_type` or `format`. |
| [discord](providers/discord.md#build-time-errors) | A `webhook_url` that is not a Discord HTTPS URL. |
| [email](providers/email.md#build-time-errors) | No non-blank recipient; a `renderer` or `template_name` of the wrong type, a named func type included. |
| [gotify](providers/gotify.md#build-time-errors) | A bad `base_url`; the old `url` key. |
| [matrix](providers/matrix.md#build-time-errors) | A bad `base_url`, `room_id` or `msg_type`; an empty `access_token`; the old `homeserver_url` key. |
| [notifiarr](providers/notifiarr.md#build-time-errors) | A malformed `api_key`, `channel_id` or `color`; a bad `base_url`. |
| [ntfy](providers/ntfy.md#build-time-errors) | A bad `url` or topic; a `url` without a topic while a built-in template is in effect. |
| [pinglet](providers/pinglet.md#build-time-errors) | A bad `namespace`, `topic` or `base_url`; an unknown `priority` or `level`. |
| [pushover](providers/pushover.md#build-time-errors) | A bad `base_url`. |
| [slack](providers/slack.md#build-time-errors) | A `webhook_url` that is not an Incoming Webhook URL. |
| [telegram](providers/telegram.md#build-time-errors) | A malformed `bot_token`; an empty `chat_id`; a bad `base_url`. |
| [webhook](providers/webhook.md#build-time-errors) | A bad `url`, `headers`, `method` or `body_format`; with `body_format` `"form"`, a non-form `Content-Type` header. |
| [webpush](providers/webpush.md#build-time-errors) | Bad VAPID keys or subject, `endpoint`, `p256dh`, `auth`, `urgency` or `topic`; a negative `ttl`. |

Some of these settings delivered before. A wrong-typed optional value was ignored (a `ttl` of `"60"`
meant the default, a wrong-typed `base_url` the public service, a wrong-typed `renderer` the built-in
layout), and a fractional `ttl` was cut to a whole number.

`Send`, with either kind of constructor, also newly rejects: a URL setting that is not `http` or
`https`, or that has no host name, such as `https://:443` (both matter only with your own
`URLValidator`); an empty `telegram` `bot_token` or `chat_id`; a `telegram` token holding anything
but letters, digits, `_`, `-` and `:`; a `telegram` or `pushover` `base_url` with a query; and a
negative `webpush` `ttl`. A typed `webhook` client, and a `telegram` or `pushover` `base_url`, now
also reject userinfo or a non-empty fragment: these delivered before only with your own
`URLValidator` that strips them. Surrounding space in a `telegram` token is now removed.
