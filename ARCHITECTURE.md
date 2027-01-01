# Architecture

This document describes how `hermes` is put together, with enough precision that a
human contributor **or a coding agent** can add a new provider correctly without guessing. For a
usage-focused quick-start, see [README.md](./README.md). For integrating this module into your own
project end-to-end, see [docs/INTEGRATION.md](./docs/INTEGRATION.md).

## 1. Module overview

`hermes` is a standalone Go module for outbound notification delivery.
It has four layers:

1. **Root package (`notify`)** — `Message` (the generic, provider-agnostic payload), `Sender` (the
   uniform dispatch interface every provider implements), and the provider **registry**
   (`Register`/`New`/`RegisteredTypes` in `factory.go`) that ties everything below together, plus the
   provider descriptions (`RegisterDescription`/`Describe`, §3.11).
2. **`transport`** — the shared, SSRF-safe outbound HTTP primitive (`transport.Wrapper`) that every
   HTTP-based provider dispatches through: destination validation, retry/backoff, redirect
   re-validation, and request/response size caps. `Wrapper.HTTPClient` gives code that speaks a
   provider's API itself a guarded `*http.Client` under the same validator and client factory.
   `transport.NewDialer` is a `*net.Dialer` that applies the built-in address rules at dial time, for
   a host's `ClientFactory` or a protocol other than HTTP.
3. **`providers/*`** — one package per notification service (`apprise`, `discord`, `slack`,
   `gotify`, `notifiarr`, `pushover`, `ntfy`, `telegram`, `pinglet`, `trigv`, `matrix`, `webhook`,
   `email`, `webpush`, `zulip`, `twilio`), each exposing a typed `Config` struct, a `New(...)` constructor, and a
   `Client` implementing `notify.Sender`. `mqtt` is one too, but is a nested module (§1.3).
4. **`providers/all`** — a blank-import bundle that registers every built-in provider package with
   the root registry in one line, for consumers who want zero-touch discovery.

The module never assumes anything about the host application. Every environment-specific concern —
the HTTP client, the SSRF policy, the SMTP transport, HTML templates — is a constructor-injected
interface supplied by the caller (`transport.ClientFactory`, `transport.URLValidator`,
`email.Mailer`, `email.TemplateRenderer`, `matrix.Encryptor`, `mqtt.Dialer`). This is why `hermes` must never import
anything from a host application's own module — see the non-negotiable design rule in
[CLAUDE.md](./CLAUDE.md).

### 1.1 Three ways out through `transport`

| | `Wrapper.Send` | `Wrapper.HTTPClient` | `NewDialer` |
|---|---|---|---|
| Used by | every HTTP-based provider | code that needs a real `*http.Client`, such as a `matrix.Encryptor` | a host, as the dialer of a `direct` provider (`mqtt`) or inside its `ClientFactory` |
| Destination | one URL per request | bound to one origin | any address the dial-time check allows |
| Methods | `POST`, `PUT` | any | not HTTP |
| Retries, header allowlist, error sanitising | yes | no | no (the provider's own) |
| `URLValidator` on requests and redirect targets, redirect rules, body limits | yes | yes (limits are per client) | no |

`HTTPClient` puts its checks in the client's `RoundTripper` and redirect hook, so a wrapper must keep
both and forward `CloseIdleConnections`. It lives in `transport` so there is one copy of the SSRF
code.

`Wrapper.Send` takes headers by two paths:

| | `Request.Headers` | `Request.CustomHeaders` |
|---|---|---|
| Chosen by | provider code | the host's user (`webhook.Config.Headers`) |
| Names | a fixed allowlist; others are dropped | any HTTP token not rejected; a bad one fails `Send` |
| Redaction | `Authorization` and `X-Gotify-Key` | every value but `Content-Type`, `Accept` and `User-Agent` |

A custom header replaces the one of the same name in `Headers`. The rules for custom names and values
are in `internal/headerrule` (standard library only), shared by `transport` and `webhook`, so that
build-time checks and `Send` agree without a new public function. Neither path changes the redirect
rules, which keep headers within the destination's origin.

### 1.2 The Matrix encryptor seam

With `matrix.Config.Encrypt`, the Matrix `Client` builds the plain event content, hands it to
`Config.Encryptor`, checks the returned `m.room.encrypted` content against an allowlist of fields,
and sends that through `Wrapper.Send`. It never falls back to plain text.

The encryptor is not part of the root module. `providers/matrix/e2ee` is a nested Go module with its
own `go.mod`, which keeps mautrix and its dependencies (some MPL-2.0) out of the root. It requires a
released version of the root module and imports only `transport` and `providers/matrix` from it in
non-test code, so that a refactor of `internal` packages cannot break a consumer's build. It reaches
the homeserver through `Wrapper.HTTPClient`, and persists its state through a host-supplied
`e2ee.Store`; sessions stay in memory. Its use and limits are in
[its README](./providers/matrix/e2ee/README.md).

### 1.3 The MQTT module

`providers/mqtt` is the second nested module: it keeps `github.com/coder/websocket` out of the root.
It is not released yet, and has not been tried against a real broker. It has its own publish-only
MQTT 3.1.1 packet code, and reaches the broker only through the host's `mqtt.Dialer`; TLS and
WebSocket are layered on that connection. Unlike `e2ee`, its non-test code imports
`providers/internal/render` and `providers/internal/regconfig`, so the additive-only rule of §3.10
applies to what it uses. Its use and limits are on [its page](./docs/providers/mqtt.md).

## 2. The `Sender` contract

```go
type Sender interface {
	Send(ctx context.Context, msg Message) error
}
```

Every provider package's `Client` implements this one method, and every implementation is expected
to:

- **Respect `ctx`** — honor cancellation/deadlines rather than blocking indefinitely (the HTTP-based
  providers get this for free via `transport.Wrapper.Send`, which threads `ctx` through
  `http.NewRequestWithContext`).
- **Wrap errors, never swallow them** — `Send` returns a descriptive, `fmt.Errorf`-wrapped error on
  failure; it never logs-and-returns-nil.
- **Never panic** — a bad destination, a malformed template, or a provider's non-2xx response is
  always a returned `error`, never a panic. Panicking is reserved for the registry's own
  programmer-error checks (§5) — a `Sender.Send` call is a runtime data-flow path, not a
  configuration-time assertion.

The "why": a host application typically fans one `Message` out to N configured destinations
(`[]notify.Sender`). A uniform contract — same method, same error-vs-panic discipline, same
context-respecting behavior — lets that fan-out loop treat every provider identically, regardless
of whether it's an HTTP webhook or email:

```go
for _, s := range senders {
	if err := s.Send(ctx, msg); err != nil {
		log.Printf("notify: %v", err)
	}
}
```

## 3. Adding a new provider — step-by-step

### 3.1 File/package layout

```
providers/<name>/
  <name>.go         # Config, Client, New(cfg, w) / New(cfg), Send — the core implementation
  <name>_test.go    # table-driven Send tests, config validation tests
  register.go       # init()-time notify.RegisterDescription and notify.Register("<name>", factory),
                     # kept out of <name>.go
  describe.go       # the unexported notify.Description (§3.11)
  register_test.go  # registration round-trip tests
  example_test.go   # Example functions shown on pkg.go.dev (§3.8)
```

`<name>` is lowercase, no underscores (`webpush`, not `web_push`) — see §3.6 on why this matters.

### 3.2 The `Config` struct convention

- An exported `Config` struct with exported fields, documented with doc comments.
- HTTP-based providers include `Template` and `CustomTemplate string` fields, feeding the shared
  `providers/internal/render` template engine (`Template` selects `"minimal"`/`"detailed"`/
  `"custom"`; `CustomTemplate` supplies the template string when `Template` is not `"minimal"` or
  `"detailed"`). The rendered JSON is the payload; `webhook` can instead send its top-level keys as
  form fields (`Config.BodyFormat`). The encoding is in `providers/webhook`; `transport` only reads
  the outgoing `Content-Type` to redact a form body.
- `email` is the **documented exception**: its `Config` has no `Template`/`CustomTemplate` fields at
  all, because email doesn't dispatch a JSON payload — it composes an HTML body via a host-supplied
  `TemplateRenderer` instead. Don't force every provider into the HTTP-shaped `Config` convention;
  follow what the provider's transport actually needs.
- `webpush` is the first provider whose `Config` mixes two conceptually distinct field groups in one
  flat struct: application-wide VAPID identity (shared across every subscription) and one
  subscriber's `PushSubscription` destination (per-recipient). It's still one flat exported struct
  fed through the same `New(cfg, w)` constructor shape as every other provider — flagged here only
  so a future reader doesn't assume every `Config` field is per-recipient.

### 3.3 The `New` constructor convention

- HTTP-based providers: `func New(cfg Config, w *transport.Wrapper) *Client` — `w` is the shared
  dispatch primitive (see `transport.NewWrapper`), constructed once per host application and
  threaded into every HTTP-based provider's `New`. Never construct your own `*http.Client` inside a
  provider package; always dispatch through the injected `*transport.Wrapper` (`HTTPClient` where a
  real client is unavoidable, §1.1).
- `email` and `mqtt` are the exceptions: `func New(cfg Config) *Client` — no `*transport.Wrapper`
  parameter, because email hands off to `cfg.Mailer` and MQTT connects through `cfg.Dialer`.

### 3.4 Compile-time interface assertion

Every provider package includes, right after its `Client` type:

```go
var _ notify.Sender = (*Client)(nil)
```

This is required, not optional — it turns "`Client` stopped implementing `Sender`" into a build
failure at the point of the mistake, rather than a runtime type-assertion failure somewhere else.

### 3.5 The `Register`/factory pattern

`register.go` for an HTTP-based provider (`providers/discord/register.go` is the canonical example):

```go
package <name>

import (
	"errors"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

func init() {
	notify.RegisterDescription(description)
	notify.Register("<name>", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, regconfig.Invalid("<name>", "transport",
				errors.New(`<name>: config["transport"] must be a non-nil *transport.Wrapper`))
		}
		if err := regconfig.CheckFormerKeys(description, config); err != nil {
			return nil, err
		}
		if err := regconfig.CheckTypes(description, config); err != nil {
			return nil, err
		}
		cfg := Config{
			SomeField: regconfig.StringField(config, "some_field"),
			// ... one line per Config field
		}
		if err := cfg.validate(); err != nil {
			return nil, err
		}
		return New(cfg, w), nil
	})
}
```

`providers/all` reads this source, so these rules are enforced:

- Each package has exactly one `notify.Register` call, with its directory's name and a function
  literal.
- The `config` parameter appears only as `config["literal"]`,
  `regconfig.XField(config, "literal")`, `regconfig.CheckFormerKeys(description, config)` or
  `regconfig.CheckTypes(description, config)`, each check exactly once. Any other use (passing it to
  a helper, ranging over it) fails the test. The literal keys equal the described keys.
- The `Client` keeps its `Config` in a field named `cfg` and the `*transport.Wrapper` in a field
  named `wrapper`. The exported `Config` fields, in snake_case (`URLs` is `urls`), equal the
  described keys other than `transport`.

Key/type conventions:

- `"transport"` is reserved for the shared `*transport.Wrapper`, required by every HTTP-based
  provider's factory.
- Every other `Config` field is expected under its **lowercase snake_case field name**: for example
  `Config.WebhookURL` is `config["webhook_url"]`.
- Read plain values with `regconfig.StringField`, `StringSliceField` and `IntField`. They return the
  zero value for a wrong type, which is why `CheckTypes` comes first.
- Behavioral values (interfaces, closures; see `providers/email/register.go`) are type-asserted
  directly out of the map, and a wrong type is an error.
- A key that switches a safety property on is strict: `providers/matrix` rejects a wrong-typed or
  nil `"encrypt"` or `"encryptor"` rather than defaulting, so a mistake cannot turn encryption off.
- **Factories return an error, never panic, on bad config.** That is a caller mistake at run time.
  `Register` itself panics on a nil or duplicate registration (§4), which is a programmer mistake.

### 3.6 Adding to `providers/all`

Add one blank-import line to `providers/all/all.go` (unless the provider is its own module, §3.10):

```go
_ "github.com/styxworks/hermes/providers/<name>"
```

**This step has no compiler safety net.** A new provider that registers itself correctly but isn't
added to `providers/all` still works fine for a consumer that hand-picks
`import _ "…/providers/<name>"` directly — it just silently isn't part of the "one import gets
everything" bundle. `providers/all/all_test.go` has a `TestAll_RegistersEveryBuiltInProvider` test
asserting `len(notify.RegisteredTypes()) == wantProviderCount` — **bump `wantProviderCount` in that
test whenever you add a provider**, or the test fails loudly instead of silently missing your
addition.

### 3.7 Naming conventions

Provider package names are lowercase, no underscores, and **must match the `Register` key exactly**
(package `webpush` registers as `notify.Register("webpush", ...)`, not `"web_push"` or `"WebPush"`).
This matters because `Register` panics on a duplicate name (§5) — two providers accidentally
choosing the same string is a same-binary collision, and consistent naming is the only thing
preventing an easy, avoidable one.

### 3.8 Test expectations

Every provider package's tests should cover, mirroring the existing providers' patterns:

- **Table-driven `Send` tests** against a fake `transport.Wrapper`, built via an injected
  `ClientFactory` returning a `capturingRoundTripper` (see any `providers/*/*_test.go` for the
  pattern) — no real network calls.
- **Config validation error-path tests** — e.g. a missing required field returns an error before any
  dispatch is attempted.
- **≥85% coverage per package**, per this repo's `CLAUDE.md` coverage bar.
- **A registration round-trip test** (in `register_test.go`) asserting `notify.New("<name>",
  validConfig)` succeeds and returns a working `Sender` (behaviorally equivalent to the typed
  constructor).
- **A missing-required-key test** asserting a config missing `"transport"` (or, for email,
  `"mailer"`) returns an `error`, not a panic.
- **At least one `Example` function** in `example_test.go`, in package `<name>_test`, so pkg.go.dev
  shows how to use the provider. It must not touch the network: an example that would send has no
  `// Output:` comment, so it is compiled but not run. Use obviously fake credentials.

The conformance tests in `providers/all` check every registered provider: its description, the config
keys and fields, the construction rules, that no error shows a secret, and title and body delivery.
For a new provider, add it to:

- `all.go`, and `wantProviderCount` in `all_test.go`;
- `wiringFixtures` (a distinct valid value per key) and the `Secret`/`Destination` table of
  `TestDescriptions_Flags` in `description_test.go`;
- `usableConfigs` and `constructionCases` in `construction_test.go`;
- the tables of `secrets_test.go` and `content_test.go`;
- `testdata/settings.golden`, regenerated with
  `go test ./providers/all -run TestSettingNamesAreStable -update` (memory-capped, see
  [CLAUDE.md](./CLAUDE.md)).

### 3.9 Construction checks

Each provider has an unexported `(Config) validate() error`, called by the factory and by `Send`, so
`notify.New` and a typed-constructor `Client` reject the same values. Typed `New` returns no error;
its callers see it on `Send`.

- **Offline only:** no DNS and no `URLValidator`. Reject only what can never succeed or is unsafe,
  and do not guess a service's key formats.
- **URL settings** must be `http` or `https` (`regconfig.IsHTTP`, `regconfig.CheckAPIBaseURL`).
- **Types:** `regconfig.CheckTypes` (factory only) rejects a present, non-nil value whose Go type the
  setting's `InputType` does not take. Objects are checked by each factory. Unknown keys are ignored.
- **Errors:** every factory error is a `*notify.SettingError` (`regconfig.Invalid`) with a fixed
  message that never holds the value. An error about two settings names one: `encryptor` for
  `encrypt` without an encryptor, `vapid_private_key` for a VAPID pair that does not match, the
  group's first key for `ExactlyOne`.
- **Templates are not parsed** at build: a parse error quotes the template, and hosts log build
  errors. `webhook.RenderPreview` checks a template on save.

### 3.10 Compatibility and setting names

Compatibility:

- Import paths are permanent: a provider stays at `providers/<name>`.
- Registered type names (the `notify.New` name, such as `"discord"`) are permanent, because host
  applications may store them.
- Categories are data that a provider's description reports (§3.11), never folders or import paths.
  Category blank-import packages are deferred until a consumer wants smaller builds.
- A released setting name is public API, and renaming it is a breaking change. A renamed setting adds
  a `FormerKeys` entry, which is never removed; `regconfig.CheckFormerKeys` then rejects the old key
  with an error naming the new one. Removing or renaming a choice value is breaking too.
  `providers/all/testdata/settings.golden` records these names.
- Every internal identifier that a released nested module uses is **additive-only**, in signature and
  in the behaviour relied on. A host that updates the root module alone builds the released nested
  module against the new internals, so a changed signature would break that host's build. To change
  one, add a new identifier. `providers/all/nested_api_test.go` pins the signatures; a nested module
  uses no internal identifier that is not listed there, and a new one is listed, in a released root,
  first.

Setting names for new providers (the config map key is the snake_case form of the `Config` field
name, §3.5):

- `base_url`: the address of a server or API. The provider adds the API path itself.
- `webhook_url`: a secret link that the service generates, posted to as given (Discord, Slack).
- `url`: a full destination address that the user chooses (`webhook`, the `ntfy` topic URL).
- Credentials use the service's own term (`bot_token`, `api_key`, `user_key`, `token`,
  `access_token`).
- `template` and `custom_template` for message templates.
- A name defined by an outside standard keeps that name (`webpush`: `endpoint`, `p256dh`, `auth`).

**Dependencies.** Standard library first: write request signing and small protocols here rather than
link a vendor SDK. A third-party library goes only in a nested module, and only when unavoidable.
`dependencies_test.go` fails on any other import in the root module. A nested provider module is not
in `providers/all` or in any category list built from it, so a host imports it separately; it runs
the construction and conformance checks itself.

**Network connections.** HTTP providers go through `Wrapper.Send` or `Wrapper.HTTPClient`. For any
provider whose connection is neither `http` nor `host`, described as `notify.ConnectionDirect`
(`mqtt` is the one so far):

- its factory requires a host-supplied `"dialer"` object setting with the shape
  `DialContext(ctx context.Context, network, address string) (net.Conn, error)`, with no default
  `net.Dialer`;
- every connection it or its libraries open goes through it (a library that cannot take one is not
  used), and it passes the host name, so that the host checks the address it dials
  (`transport.NewDialer` is the ready-made guarded dialer);
- the provider's dialer interface is added with the provider.

### 3.11 Describing a provider

Required for every new provider, including those tracked in
[issue #116](https://github.com/StyxWorks/hermes/issues/116). `describe.go` holds an unexported
`notify.Description`, registered in the same `init` as the factory, so that a host can list providers
and draw a settings form without per-provider code. Hermes renders nothing; all text is English.

- `Name` matches the `Register` key. `DisplayName`, at least one of the `Category` constants (the
  first decides where it is listed) and `Connection` are set. `SelfHosted` means that the user
  supplies their own server. `HostCode` says what the host writes beyond settings and a transport.
- `Settings` lists every key the factory accepts, in form order, each with a label and help. Take the
  shared ones from `regconfig.TransportSetting()` and `regconfig.TemplateSettings(destination)`.
- `Secret`: a host should mask and seal the value. `Destination`: a change can change which server
  receives the request or a credential, or which recipient, room, channel, topic or thread receives
  the message. Set it on the template keys only where the service documents a routing key that Hermes
  forwards. Object settings are host code and carry neither.
- `HostProvided`: the host's code supplies the value. `Needs` names a `HostProvided` setting that
  must be supplied whenever this one is on.
- `Choices` exist exactly for `InputSelect`. A non-empty `Default` on a select is one of them.
- `Example` is an obviously fake value that `New` accepts (one element for a list) for every
  user-typed string, URL, list and number; it is empty for select, bool, multiline, object and
  `HostProvided` settings.
- `ExactlyOne` names described keys that are not `Required`.

Factories are not generated from descriptions: only the former-key and type checks read them.

## 4. The registry internals

`Register`, `New`, and `RegisteredTypes` live at the module root (`factory.go`, `package notify`) —
not a subpackage — because every provider package already imports the root `notify` package (for
`Sender`/`Message`), so this is the only placement with zero new import edges. Behavior:

- **`Register(name string, factory Factory)`** stores `factory` under `strings.ToLower(name)` in a
  `sync.RWMutex`-guarded map. It **panics** if `factory` is nil, if `name` is empty, or if `name` is
  already registered — mirroring `database/sql.Register` exactly. This is a programmer error caught
  at `init()` time (a build-time-discoverable defect, e.g. two packages both registering
  `"webhook"`), not a runtime condition — panicking fails the program immediately and loudly rather
  than silently shadowing one provider with another.
- **`New(name string, config map[string]any) (Sender, error)`** looks up the registered factory
  (case-insensitively) and invokes it. Returns an error — **never panics** — if `name` isn't
  registered; the opposite discipline from `Register`, because "provider type X isn't registered" is
  a legitimate runtime condition (a host forgot to blank-import the package, or a config references
  a typo'd/future type) that calling code must be able to handle gracefully.
- **`RegisteredTypes() []string`** returns the sorted list of currently registered names —
  introspection for a host that wants to validate a config value or populate a UI dropdown against
  exactly what's compiled in.
- **`RegisterDescription(d Description)`** and **`Describe(name string) (Description, bool)`**
  (`description.go`) keep the descriptions in a second map. Names are normalised as above, both
  deep-copy, and `RegisterDescription` panics on an empty or duplicate name. A provider without a
  description (a host's own) stays valid.
- The `sync.RWMutex` exists because registrations happen at `init()` time (effectively
  single-threaded, before `main` runs) but `New`/`RegisteredTypes` may be called concurrently from a
  host application's request-handling goroutines.

**The registry is an additive convenience/discovery layer — not a replacement for the typed
constructors.** `discord.New(discord.Config{...}, wrapper)` remains fully supported, fully
type-safe, and is the recommended path for a caller that doesn't need runtime discovery. `notify.New`
trades compile-time type safety at this one boundary (a caller can put a `string` under a key a
factory expects to be a `*transport.Wrapper` and won't find out until `New` returns an error) for a
single uniform mechanism that also accommodates providers like `email` whose `Config` can't
round-trip through a plain-data boundary (JSON) at all.

## 5. Versioning note

Under this module's semver policy:

- **Adding a new provider package** (a new `providers/<name>` with its own `Register` call) is a
  `feat:`/**minor**-version change — it's additive; no existing provider's API surface changes.
- **Changing `Register`, `New`, `Factory`, or `RegisteredTypes`'s signature** is a **breaking**
  change — every provider package's `register.go` and every host application calling `notify.New`
  directly depends on these exact shapes.
- **Changing an existing provider's typed `Config`/`New`/`Send` signature** is also breaking,
  unchanged from this module's policy before the registry existed — the registry doesn't relax this.

Before 1.0, a breaking change bumps the **minor** version, not the major (`bump-minor-pre-major` in
`release-please-config.json`). From 1.0.0 on, it bumps the major version.

The nested modules are versioned on their own, with tags `providers/matrix/e2ee/vX.Y.Z` and
`providers/mqtt/vX.Y.Z` (the first MQTT release will be `v0.1.0`). A commit counts toward the root
module's release unless all its files are under those directories.

This is stated explicitly here so a contributor (or a coding agent) doesn't have to guess at PR/tag
time.

After a release of the root module, `release-please.yml` calls `e2ee-bump.yml`, which opens a pull
request into `main` for each nested module, moving it to the new version (`scripts/module-bump.sh`).
Each pull request merges itself with a merge commit once the required checks pass, and
release-please then proposes that module's release. A release of only a nested module does not start
it. To run it by hand, start the `e2ee-bump` workflow (which covers both modules despite its name),
optionally with a root tag.

The workflow needs the `HERMES_BOT_TOKEN` Actions secret: a fine-grained personal access token for
this repository with Contents and Pull requests read/write. The default `GITHUB_TOKEN` would not
start the required checks on the pull request, or release-please after the merge. The token
**expires**: replace the secret before it does, or the workflow fails.

## 6. Repository layout and documentation site

The repository holds three Go modules: the root, `providers/matrix/e2ee` and `providers/mqtt`.
`./...` at the root does not reach the nested ones, so CI, the hooks and `scripts/test-coverage.sh` loop over the modules listed
by `scripts/list-go-modules.sh`. See [CONTRIBUTING.md](./CONTRIBUTING.md#the-nested-modules).

Beyond the Go packages above, the repository carries these non-library directories:

- `docs-site/` — the published documentation site, built with [Zensical](https://pypi.org/project/zensical/)
  (pinned in `docs-site/requirements.txt`; Python is used only for this docs tooling, never by the Go
  module). `docs-site/zensical.toml` defines the nav (Overview, Integration, Architecture).
  `docs-site/scripts/sync-docs.sh` copies `README.md`, `docs/INTEGRATION.md`, and `ARCHITECTURE.md` into
  the git-ignored `docs-site/docs/` and rewrites cross-file links; the originals are never edited, so
  there is no duplicated hand-maintained content.
- `.github/workflows/docs.yml` — builds the site with `zensical build --strict` and deploys it to GitHub
  Pages on pushes to `main` that touch the docs sources.
