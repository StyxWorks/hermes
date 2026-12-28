# Web Push

`providers/webpush` implements direct browser
[Web Push](https://developer.mozilla.org/en-US/docs/Web/API/Push_API) delivery (RFC
8030/8291/8292) — no third-party relay. Unlike every other provider's `Config`, this one mixes two
conceptually distinct groups of fields: one application's VAPID identity (shared across every
subscription it pushes to) and one subscriber's `PushSubscription` destination. A host application
fanning a message out to many subscribers constructs one `*Client` per subscription (cheap — `New`
does no I/O) and calls `Send` on each.

## Config

| Field | Required | Description |
|---|---|---|
| `VAPIDPublicKey` | Yes | The application server's VAPID public key: an uncompressed P-256 point (65 bytes), base64url (no padding) encoded. Same value given to the browser as `PushManager.subscribe({applicationServerKey: ...})`. Shared across every subscriber. |
| `VAPIDPrivateKey` | Yes | The application server's VAPID private key: a 32-byte P-256 scalar, base64url (no padding) encoded. Never transmitted — `Send` signs a JWT with it locally. Shared across every subscriber. |
| `VAPIDSubject` | Yes | A `"mailto:"` or `"https:"` URI identifying the application operator (RFC 8292 `sub` claim). Some push services reject an empty/malformed `sub`. Shared across every subscriber. |
| `Endpoint` | Yes | The subscription's push service URL, from `PushSubscription.endpoint`: `http` or `https`. Per-subscriber. |
| `P256dh` | Yes | The subscriber's P-256 Diffie-Hellman public key, from `PushSubscription.getKey('p256dh')`, base64url encoded. Per-subscriber. |
| `Auth` | Yes | The subscriber's 16-byte authentication secret, from `PushSubscription.getKey('auth')`, base64url encoded. Per-subscriber. |
| `TTL` | No | Seconds the push service should retain the message if the subscriber is offline, sent as the `TTL` header. `0` uses `DefaultTTL` (four weeks); it must not be negative. |
| `Urgency` | No | RFC 8030 `Urgency` header: one of `"very-low"`, `"low"`, `"normal"`, `"high"`. Empty omits the header. `Send` rejects any other value. |
| `Topic` | No | RFC 8030 `Topic` header: up to 32 URL-and-filename-safe base64 characters. When set, a pending undelivered message with the same `Topic` is replaced rather than queued alongside it. |
| `Template` | No | JSON payload shape: `"minimal"`, `"detailed"` or `"custom"`. Unset, `"custom"` or any other value uses `CustomTemplate` if it is not empty, and otherwise the minimal payload. This is the plaintext that gets RFC 8291-encrypted; the receiving service worker's `push` handler is responsible for `JSON.parse`-ing it. |
| `CustomTemplate` | No | A Go `text/template` string used when `Template` is not `"minimal"` or `"detailed"`. |

## Usage

Generating a VAPID keypair once, at application setup time:

```go
publicKey, privateKey, err := webpush.GenerateVAPIDKeyPair()
if err != nil {
	log.Fatal(err)
}
// Persist publicKey/privateKey yourself — rotating them invalidates every
// subscription already collected, since the browser binds each subscription
// to the exact public key it was created with.
```

Fanning a message out to every subscriber your application has collected, reusing the same VAPID
identity across all of them:

```go
wrapper := transport.NewWrapper(transport.WithAllowHTTP(false))

for _, sub := range subscriptions { // e.g. loaded from your own storage
	sender := webpush.New(webpush.Config{
		VAPIDPublicKey:  vapidPublicKey,  // same for every subscriber
		VAPIDPrivateKey: vapidPrivateKey, // same for every subscriber
		VAPIDSubject:    "mailto:ops@example.com",
		Endpoint:        sub.Endpoint,
		P256dh:          sub.P256dh,
		Auth:            sub.Auth,
	}, wrapper)
	if err := sender.Send(ctx, msg); err != nil {
		// Log the endpoint's host, not the full endpoint: for push services like
		// FCM, sub.Endpoint's path commonly embeds a bearer-token-equivalent
		// segment that shouldn't end up in your logs.
		host := "unknown"
		if u, parseErr := neturl.Parse(sub.Endpoint); parseErr == nil {
			host = u.Host
		}
		log.Printf("webpush to %s failed: %v", host, err)
	}
}
```

Registry form, for one subscriber:

```go
sender, err := notify.New("webpush", map[string]any{
	"transport":         wrapper,
	"vapid_public_key":  vapidPublicKey,
	"vapid_private_key": vapidPrivateKey,
	"vapid_subject":     "mailto:ops@example.com",
	"endpoint":          sub.Endpoint,
	"p256dh":            sub.P256dh,
	"auth":              sub.Auth,
})
```

## Build-time errors

`notify.New` returns a `*notify.SettingError` naming the key, and `Send` returns it for the same
values on a client from the typed constructor. Wrong Go types are checked by `notify.New` only.

- `vapid_public_key`, `vapid_private_key`: missing, badly encoded, or not a matching pair (reported
  as `vapid_private_key`).
- `vapid_subject`: missing, or not starting with `mailto:` or `https://`.
- `endpoint`: missing, or not an `http` or `https` URL with a host.
- `p256dh`, `auth`: missing, not unpadded base64url, or the wrong length.
- `ttl`: negative, fractional, outside the range of `int`, or a Go type other than `int`, `int64` or
  `float64` (an `int32` or `uint` is an error).
- `urgency`, `topic`: not a value described above.

The messages for `endpoint`, `p256dh` and `auth` read like the send-time ones
(`webpush: encrypt payload: ...`, `webpush: build VAPID header: ...`).

## Notes / caveats

- `VAPIDPrivateKey` never leaves the process and is never logged by this package — but it is a
  credential like any other; don't log it yourself either.
- `Send` encrypts the rendered payload with the `aes128gcm` content encoding (RFC 8291). It must be
  valid JSON, but no particular fields are required: the shape is up to your service worker.
- **Payload size:** the rendered payload can be at most `webpush.MaxPlaintextSize` (3800) bytes;
  over that, `Send` fails without a request. It is not padded, and encryption adds 103 bytes.
  **If subscribers may use Firefox for Android, keep it to 2641 bytes or less.** According to
  [ntfy's fix](https://github.com/binwiederhier/ntfy/pull/2308), Mozilla's push service limits the
  request body to 2744 bytes there and answers `413` above that. Hermes has not tested this on a
  device.
- **A `413` does not mean that the subscription is gone**, so do not delete it for that status. An
  expired or removed subscription is normally reported as `404` or `410`.
- `notify.New` and `Send` verify that `VAPIDPublicKey`/`VAPIDPrivateKey` are a matching pair before dispatching
  anything, catching a copy-pasted mismatched keypair locally instead of deferring it to an opaque
  remote 401/403 from the push service.
- `Endpoint` is sent as the dispatch destination as-is; its path commonly embeds a
  bearer-token-equivalent segment for push services like FCM — avoid logging it in full (see the
  fan-out example above).
- There is no relay and no third-party service in the dispatch path: `Send` talks directly to the
  browser's push service, authenticated with a VAPID JWT it signs itself per request.
