# Providers

Every provider implements the same `notify.Sender` interface: a `Config` struct, `New(cfg,
wrapper) *Client` (the `New(cfg) *Client` of [Email](email.md) and [MQTT](mqtt.md) has no
`wrapper`), and
`(*Client).Send(ctx, notify.Message) error`. Each provider also self-registers with
`notify.Register` so it can be constructed by name at runtime via
`notify.New("<name>", map[string]any{...})` — see [INTEGRATION.md](../INTEGRATION.md) for the two
construction paths and when to reach for each.

This page lists every built-in provider, alphabetically. All are part of the root module except
[MQTT](mqtt.md), a module of its own. Each has its own
page with the full config-field reference, a runnable example in both constructor forms, and
provider-specific notes/caveats.

`notify.Describe("<name>")` returns a provider's categories and settings, and `notify.New` reports a
rejected setting as a `*notify.SettingError`; see
[Describing providers](../INTEGRATION.md#describing-providers).

| Provider | Description |
|---|---|
| [Apprise](apprise.md) | Forwards to a self-hosted [Apprise API](https://github.com/caronc/apprise-api) server; does not implement any Apprise URL scheme itself. |
| [Discord](discord.md) | Posts to a Discord webhook. |
| [Email](email.md) | Sends email through a host-supplied `Mailer`; the one provider not built on `transport.Wrapper`. |
| [Gotify](gotify.md) | Pushes to a self-hosted [Gotify](https://gotify.net/) server. |
| [Matrix](matrix.md) | Sends to a [Matrix](https://matrix.org/) room through a homeserver (end-to-end encryption is opt-in: the experimental `e2ee` module, or your own encryptor). |
| [MQTT](mqtt.md) | Publishes to a topic on an MQTT 3.1.1 broker, over TCP or WebSocket, through a host-supplied `Dialer` (a separate module, experimental and not released yet). |
| [Notifiarr](notifiarr.md) | Posts to a Discord channel through [Notifiarr](https://notifiarr.com)'s passthrough integration (hosted service). |
| [Ntfy](ntfy.md) | Publishes to an [ntfy](https://ntfy.sh/) topic. |
| [Pinglet](pinglet.md) | Publishes to a [Pinglet](https://pinglet.dev) topic (hosted push). |
| [Pushover](pushover.md) | Sends a [Pushover](https://pushover.net/) notification. |
| [Slack](slack.md) | Posts to a Slack Incoming Webhook. |
| [Telegram](telegram.md) | Sends a message through a Telegram bot. |
| [Trigv](trigv.md) | Publishes to a [Trigv](https://trigv.com) channel (hosted push). |
| [Twilio](twilio.md) | Sends SMS (and WhatsApp-prefixed) messages to a single recipient via Twilio's Programmable Messaging REST API. |
| [Webhook](webhook.md) | Generic/custom dispatch, as JSON or form fields, to an arbitrary destination — no host allowlist. |
| [Web Push](webpush.md) | Direct browser Web Push delivery (RFC 8030/8291/8292) — no relay. |
| [Zulip](zulip.md) | Sends channel (stream) and direct messages to a [Zulip](https://zulip.com) server via its REST API. |

See the [README](../../README.md#popular-services) for the most popular providers at a glance,
[issue #116](https://github.com/StyxWorks/hermes/issues/116) for planned services, or
[ARCHITECTURE.md](../../ARCHITECTURE.md) for how to add a new provider to this module itself.
