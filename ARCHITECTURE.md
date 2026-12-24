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
   (`Register`/`New`/`RegisteredTypes` in `factory.go`) that ties everything below together.
2. **`transport`** — the shared, SSRF-safe outbound HTTP primitive (`transport.Wrapper`) that every
   HTTP-based provider dispatches through: destination validation, retry/backoff, redirect
   re-validation, and request/response size caps. `Wrapper.HTTPClient` gives code that speaks a
   provider's API itself a guarded `*http.Client` under the same validator and client factory.
3. **`providers/*`** — one package per notification service (`apprise`, `discord`, `slack`,
   `gotify`, `notifiarr`, `pushover`, `ntfy`, `telegram`, `pinglet`, `matrix`, `webhook`, `email`,
   `webpush`), each exposing a typed `Config` struct, a `New(...)` constructor, and a `Client`
   implementing `notify.Sender`.
4. **`providers/all`** — a blank-import bundle that registers every built-in provider package with
   the root registry in one line, for consumers who want zero-touch discovery.

The module never assumes anything about the host application. Every environment-specific concern —
the HTTP client, the SSRF policy, the SMTP transport, HTML templates — is a constructor-injected
interface supplied by the caller (`transport.ClientFactory`, `transport.URLValidator`,
`email.Mailer`, `email.TemplateRenderer`, `matrix.Encryptor`). This is why `hermes` must never import
anything from a host application's own module — see the non-negotiable design rule in
[CLAUDE.md](./CLAUDE.md).

### 1.1 Two ways out through `transport`

| | `Wrapper.Send` | `Wrapper.HTTPClient` |
|---|---|---|
| Used by | every HTTP-based provider | code that needs a real `*http.Client`, such as a `matrix.Encryptor` |
| Destination | one URL per request | bound to one origin |
| Methods | `POST`, `PUT` | any |
| Retries, header allowlist, error sanitising | yes | no |
| `URLValidator` on requests and redirect targets, redirect rules, body limits | yes | yes (limits are per client) |

`HTTPClient` puts its checks in the client's `RoundTripper` and redirect hook, so a wrapper must keep
both and forward `CloseIdleConnections`. It lives in `transport` so there is one copy of the SSRF
code.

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
  register.go       # init()-time notify.Register("<name>", factory) — kept separate from
                     # <name>.go so registry plumbing doesn't clutter the core constructor logic
  register_test.go  # registration round-trip tests
  example_test.go   # Example functions shown on pkg.go.dev (§3.8)
```

`<name>` is lowercase, no underscores (`webpush`, not `web_push`) — see §3.6 on why this matters.

### 3.2 The `Config` struct convention

- An exported `Config` struct with exported fields, documented with doc comments.
- HTTP-based providers include `Template` and `CustomTemplate string` fields, feeding the shared
  `providers/internal/render` template engine (`Template` selects `"minimal"`/`"detailed"`/
  `"custom"`; `CustomTemplate` supplies the template string when `"custom"`).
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
- `email` is the one exception: `func New(cfg Config) *Client` — no `*transport.Wrapper` parameter,
  because email never dials HTTP itself (it hands off to `cfg.Mailer`).

### 3.4 Compile-time interface assertion

Every provider package includes, right after its `Client` type:

```go
var _ notify.Sender = (*Client)(nil)
```

This is required, not optional — it turns "`Client` stopped implementing `Sender`" into a build
failure at the point of the mistake, rather than a runtime type-assertion failure somewhere else.

### 3.5 The `Register`/factory pattern

`register.go`'s exact template (HTTP-based providers — see `providers/discord/register.go` for the
canonical example):

```go
package <name>

import (
	"fmt"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/internal/regconfig"
	"github.com/styxworks/hermes/transport"
)

func init() {
	notify.Register("<name>", func(config map[string]any) (notify.Sender, error) {
		w, ok := config["transport"].(*transport.Wrapper)
		if !ok || w == nil {
			return nil, fmt.Errorf(`<name>: config["transport"] must be a non-nil *transport.Wrapper`)
		}
		cfg := Config{
			SomeField: regconfig.StringField(config, "some_field"),
			// ... one line per Config field
		}
		return New(cfg, w), nil
	})
}
```

Key/type conventions:

- `"transport"` is reserved for the shared `*transport.Wrapper`, required by every HTTP-based
  provider's factory.
- Every other `Config` field is expected under its **lowercase snake_case field name** — e.g.
  `Config.WebhookURL` → `config["webhook_url"]`, `Config.APIToken` → `config["api_token"]`.
- Use the shared `providers/internal/regconfig` helpers (`StringField`, `StringSliceField`) to
  extract plain string/`[]string` values — don't hand-roll the same type-assert-with-default
  boilerplate in every `register.go`.
- Behavioral/non-serializable values (interfaces, closures — see `providers/email/register.go`) are
  type-asserted directly out of the map under their own well-known key; there is no generic
  extraction helper for these because they're inherently provider-specific.
- A key that switches a safety property on is strict: `providers/matrix` rejects a wrong-typed or
  nil `"encrypt"` or `"encryptor"` rather than defaulting, so a mistake cannot turn encryption off.
- **Factories must return an error, never panic, on bad/missing config.** A missing `"transport"`
  key is a *caller* mistake at runtime (e.g. Charon's
  adapter built the map wrong) — return `fmt.Errorf`, not `panic`. Contrast with `Register` itself
  (§5), which panics on a nil/duplicate registration — that's a *programmer* mistake, caught once at
  `init()` time.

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

### 3.9 Config validation/error handling conventions

The registry's factory layer validates *structurally* the keys that cannot default (`transport`,
`mailer`, `matrix`'s `encrypt`/`encryptor`) and returns an error naming the key. It also rejects the
old key of a renamed setting (§3.10). Other settings read as empty when missing or wrong-typed.
The underlying `Config`-consuming `New`/`Send` still perform their own **semantic** validation
exactly as they do today (e.g. Discord's webhook-host allowlist, Slack's URL-shape regex, Pushover's
required user key/API token). The registry layer is a validation step *in front of*, not *instead
of*, each provider's existing validation.

### 3.10 Compatibility and setting names

Compatibility:

- Import paths are permanent: a provider stays at `providers/<name>`.
- Registered type names (the `notify.New` name, such as `"discord"`) are permanent, because host
  applications may store them.
- Categories are not built yet ([issue #198](https://github.com/StyxWorks/hermes/issues/198)). If
  added, each is a separate blank-import package alongside `providers/<name>`, never a folder that
  providers move into. A provider may be in several. A category only grows: removing a provider from
  one still compiles, but makes `notify.New` fail at run time.
- A provider that needs a third-party library is its own nested module from the start. It is left
  out of `providers/all` and of any category, so that other users do not inherit the dependency.
- A released setting name is public API, and renaming it is a breaking change. Factories read a
  missing string key as empty, so a caller still using the old name gets no compile error. A renamed
  setting's factory therefore rejects the old key with an error naming the new one.

Setting names for new providers (the config map key is the snake_case form of the `Config` field
name, §3.5):

- `base_url`: the address of a server or API. The provider adds the API path itself.
- `webhook_url`: a secret link that the service generates, posted to as given (Discord, Slack).
- `url`: a full destination address that the user chooses (`webhook`, the `ntfy` topic URL).
- Credentials use the service's own term (`bot_token`, `api_key`, `user_key`, `token`,
  `access_token`).
- `template` and `custom_template` for message templates.
- A name defined by an outside standard keeps that name (`webpush`: `endpoint`, `p256dh`, `auth`).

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

`providers/matrix/e2ee` is versioned on its own, with tags `providers/matrix/e2ee/vX.Y.Z`. A commit
counts toward the root module's release unless all its files are under that directory.

This is stated explicitly here so a contributor (or a coding agent) doesn't have to guess at PR/tag
time.

After a release of the root module, `release-please.yml` calls `e2ee-bump.yml`, which opens a pull
request into `main` that moves the e2ee module to the new version. The pull request merges itself
with a merge commit once the required checks pass, and release-please then proposes the e2ee release.
A release of only the e2ee module does not start it. To run it by hand, start the `e2ee-bump`
workflow, optionally with a root tag.

The workflow needs the `HERMES_BOT_TOKEN` Actions secret: a fine-grained personal access token for
this repository with Contents and Pull requests read/write. The default `GITHUB_TOKEN` would not
start the required checks on the pull request, or release-please after the merge. The token
**expires**: replace the secret before it does, or the workflow fails.

## 6. Repository layout and documentation site

The repository holds two Go modules: the root and `providers/matrix/e2ee`. `./...` at the root does
not reach the nested one, so CI, the hooks and `scripts/test-coverage.sh` loop over the modules listed
by `scripts/list-go-modules.sh`. See [CONTRIBUTING.md](./CONTRIBUTING.md#the-nested-module).

Beyond the Go packages above, the repository carries these non-library directories:

- `docs-site/` — the published documentation site, built with [Zensical](https://pypi.org/project/zensical/)
  (pinned in `docs-site/requirements.txt`; Python is used only for this docs tooling, never by the Go
  module). `docs-site/zensical.toml` defines the nav (Overview, Integration, Architecture).
  `docs-site/scripts/sync-docs.sh` copies `README.md`, `docs/INTEGRATION.md`, and `ARCHITECTURE.md` into
  the git-ignored `docs-site/docs/` and rewrites cross-file links; the originals are never edited, so
  there is no duplicated hand-maintained content.
- `.github/workflows/docs.yml` — builds the site with `zensical build --strict` and deploys it to GitHub
  Pages on pushes to `main` that touch the docs sources.
