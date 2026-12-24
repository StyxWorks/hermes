# Spec: providers describe themselves

Issue [#198](https://github.com/StyxWorks/hermes/issues/198), epic
[#116](https://github.com/StyxWorks/hermes/issues/116). Branch `feat/provider-descriptions`.
Target release: the one after v0.10.0 (release PR #261). Do not promote to `main` before v0.10.0 is
tagged.

## 1. Introduction

A host application (Charon) must be able to list providers, group them by category and draw a
settings form without per-provider code. Each provider publishes a **description** of its settings.
Hermes renders nothing: no HTML, layout or translation. All text is English.

Decided by the maintainer and not reopened here:

- Categories are data a provider reports, not folders or import paths. Import paths and registered
  names never change. Category blank-import packages are deferred.
- Categories: `push`, `chat`, `email`, `sms`, `devops`, `social`, `media`, `automation`. A provider
  may have several; the first decides where it is listed.
- `Register`, `New` and `Factory` keep their signatures.
- Breaking changes are acceptable before 1.0.

No new provider is added.

## 2. Research findings

What the code does today, against the Charon team's eight requirements:

| # | Requirement | Today |
|---|---|---|
| 1 | Descriptions enforced by test | No descriptions. |
| 2 | Stable names | Documented (`ARCHITECTURE.md` §3.10); no test. `providers/all` also does not detect a new provider that is left out of `all.go` and the count. |
| 3 | Address and secret flags | Nothing machine-readable. `telegram` and `pushover` do not check `base_url` at all, so a query or userinfo in it is accepted and the token moves with it. |
| 4 | Connection type, dialer | All 12 network providers use `transport`; `email` hands off to a host `Mailer`. Nothing dials raw TCP. |
| 5 | Plain title and body | **Not met** for `discord`, `slack`, `telegram`: the title is sent as a top-level `title` key that the service ignores. `email` strips every control character from the body, so line breaks are lost. |
| 6 | No secrets in errors | Mostly met. Gaps: the provider error excerpt is only withheld for secrets of 8 characters or more; `apprise`, `pinglet`, `webpush` quote configured (non-secret) values. |
| 7 | Format checks at build | **Not met.** Factories check `transport`/`mailer`/Matrix encryption only; wrong-typed values read as empty (`"ttl": "60"` silently means the default). |
| 8 | No heavy SDKs | Met. Root module non-test code imports only the standard library and itself; `go.mod`'s `// indirect` lines come from the `lefthook` tool directive. No test keeps it so. |

The title loss is a live bug in the three chat providers.

## 3. Technical specification

### 3.1 Exported API (root package, new file `description.go`)

```go
// Category groups providers for a host's listing.
type Category string
const (
    CategoryPush, CategoryChat, CategoryEmail, CategorySMS,
    CategoryDevOps, CategorySocial, CategoryMedia, CategoryAutomation Category // "push", "chat", ...
)

// Connection says who opens the network connection, and how.
type Connection string
const (
    ConnectionHTTP Connection = "http" // through the host's *transport.Wrapper
    ConnectionHost Connection = "host" // host code delivers (email's Mailer)
)

// InputType is the kind of value a setting takes, and the Go types accepted for it.
type InputType string
const (
    InputString    InputType = "string"    // string
    InputMultiline InputType = "multiline" // string
    InputURL       InputType = "url"       // string
    InputSelect    InputType = "select"    // string, see Choices
    InputList      InputType = "list"      // []string, or []any of strings
    InputNumber    InputType = "number"    // int, int64, or a whole float64
    InputBool      InputType = "bool"      // bool
    InputObject    InputType = "object"    // a Go value built by the host; never typed by a user
)

type Choice struct{ Value, Label string }

type Setting struct {
    _            struct{} // forces keyed literals, so fields can be added
    Key          string   // the notify.New config key
    Label        string
    Type         InputType
    Required     bool     // New fails without it
    Secret       bool     // mask it, store it sealed
    Destination  bool     // see §3.3
    Advanced     bool     // may be collapsed in a form
    HostProvided bool     // the host's code supplies it, not the user
    Help         string
    Example      string   // obviously fake; empty for objects and keys
    Default      string   // the value used when unset, in string form; empty if none
    Choices      []Choice // InputSelect only
}

type Description struct {
    _           struct{}
    Name        string     // the registered name
    DisplayName string
    Categories  []Category // at least one; the first is primary
    Connection  Connection
    SelfHosted  bool       // the user supplies their own server
    Templates   bool       // has "template" and "custom_template"
    HostCode    string     // what the host must write beyond passing settings and a transport; empty if nothing
    Settings    []Setting  // every key the factory accepts, in form order
    ExactlyOne  [][]string // in each group exactly one key must be set
}

// RegisterDescription stores d under d.Name (case-insensitive). Like Register, it is for init() and
// panics on an empty name or a second description of one name.
func RegisterDescription(d Description)

// Describe returns a deep copy of the description of name, or false if there is none.
func Describe(name string) (Description, bool)
```

Design points:

- A host lists providers with `RegisteredTypes()` and calls `Describe` on each. No third accessor.
- `RegisterDescription` deep-copies its argument and `Describe` deep-copies the result, so neither
  side can change the stored data.
- New fields are added to the two structs; the `_` field makes unkeyed literals a compile error
  now, so that stays non-breaking. New enum values are additive: a host must treat an unknown
  `Connection` or `InputType` as unsupported, and list an unknown `Category` under "other".
- A provider registered without a description (a host's own) stays valid; `Describe` returns false.
- `SelfHosted` false means: treat as a public service. True: `apprise`, `gotify`, `matrix`,
  `ntfy`, `webhook`.
- Descriptions live in `providers/<name>/describe.go` (unexported) and are registered from the same
  `init` as the factory. Shared entries (`transport`, `template`, `custom_template`) are built by
  helpers in `providers/internal/regconfig`. No new package.
- Factories are **not** generated from descriptions. They stay hand-written; tests hold the two
  together (§3.4). The one thing driven by the description is type checking (§3.7).

`transport.Request` gains one field (§3.6):

```go
// Secrets holds secret configuration values of this request. A provider error excerpt that contains
// one of them whole, ignoring case, is left out, however short it is. Empty strings are ignored.
Secrets []string
```

### 3.2 Categories and connection

| Provider | Categories | Connection | SelfHosted | HostCode |
|---|---|---|---|---|
| apprise | push, automation | http | yes | |
| discord | chat | http | no | |
| email | email | host | no | A `Mailer` that delivers the message (the host owns SMTP and its credentials). |
| gotify | push | http | yes | |
| matrix | chat | http | yes | |
| notifiarr | media, chat | http | no | |
| ntfy | push | http | yes | |
| pinglet | push | http | no | |
| pushover | push | http | no | |
| slack | chat | http | no | |
| telegram | chat | http | no | |
| webhook | automation | http | yes | |
| webpush | push | http | no | VAPID keys (`GenerateVAPIDKeyPair`), a service worker that reads `title` and `message`, and one sender per browser subscription. |

Matrix encryption is optional, so Matrix has no `HostCode`; the `encrypt` and `encryptor` help text
says an encryptor from the application is needed.

### 3.3 Settings of all 13 providers

`Destination` means: a change to the value can change which server receives the request or a
credential, or which recipient, room, channel, topic or thread receives the message. A host should
ask for stored credentials again when such a value changes (its own policy). Object settings are
host code and carry no flag.

Flags: **R** required, **S** secret, **D** destination, **A** advanced, **H** host-provided.

Every `http` provider has `transport` (object, R H). Every provider except `email` has `template`
(select `minimal`|`detailed`|`custom`, default `minimal`, A) and `custom_template` (multiline, A,
plus D where noted). They are not repeated below.

| Provider | key: type, flags (choices, default) | custom_template D, and why |
|---|---|---|
| apprise | `base_url` url R D; `config_key` string S D; `urls` list S D; `tag` string D A; `notify_type` select A (info, success, warning, failure); `format` select A (text, markdown, html); `basic_auth_user` string A; `basic_auth_password` string S A. ExactlyOne: `config_key`, `urls` | yes: sets `tag` when `tag` is empty |
| discord | `webhook_url` url R S D | yes: `thread_name` |
| email | `mailer` object R H; `recipients` list R D; `subject_prefix` string A; `renderer` object A H; `template_name` object A H | none |
| gotify | `base_url` url R D; `token` string S | no |
| matrix | `base_url` url R D; `room_id` string R D; `access_token` string R S; `msg_type` select A (m.text, m.notice; `m.text`); `encrypt` bool A (`false`); `encryptor` object A H | no |
| notifiarr | `api_key` string R S; `channel_id` string R D; `name` string A (`Hermes`); `color` string A; `base_url` url D A (`https://notifiarr.com`; receives the API key) | no: the channel is always overwritten |
| ntfy | `url` url R S D (the topic name works as a password on public servers); `token` string S | yes: `topic`; also `click`, `icon` links |
| pinglet | `namespace` string R D; `topic` string R D; `api_key` string R S; `base_url` url D A (`https://pinglet.dev`; receives the key); `priority` select (silent, normal, urgent); `level` select (info, success, warning, error) | yes (conservative: the whole payload is forwarded) |
| pushover | `user_key` string R S D; `api_token` string R S; `base_url` url D A (`https://api.pushover.net`; receives both keys) | yes: `device` |
| slack | `webhook_url` url R S D | yes: `channel` on legacy webhooks |
| telegram | `bot_token` string R S; `chat_id` string R D; `base_url` url D A (`https://api.telegram.org`; receives the token) | yes: `message_thread_id` |
| webhook | `url` url R S D | no |
| webpush | `vapid_public_key` string R H; `vapid_private_key` string R S H; `vapid_subject` string R; `endpoint` url R S D H; `p256dh` string R H; `auth` string R S H; `ttl` number A (`2419200`); `urgency` select A (very-low, low, normal, high); `topic` string A (replaces a pending message; not a destination) | no |

### 3.4 Enforcement (requirements 1 and 2)

All in `providers/all`, which sees every provider. New test files; no production code.

1. **Presence.** Every registered name has a description whose `Name` matches, with a display name,
   at least one known category, a connection, labels and help. `Templates` agrees with the
   `template`/`custom_template` settings; `Choices` exist exactly for selects; `Default` is one of
   them; `ExactlyOne` names described keys that are not `Required`.
2. **Keys read equal keys described (source check).** Parse each `providers/<name>` package with
   `go/ast`. There must be one `notify.Register` call with a function literal. Its config parameter
   may appear only as `config["literal"]`, `regconfig.XField(config, "literal")` or
   `regconfig.CheckTypes(description, config)`; any other use fails the test. The set of literals
   must equal the described keys plus a test-owned list of rejected old names
   (`gotify: url`, `matrix: homeserver_url`). This is independent of the description's content.
3. **Config fields equal described keys (reflection).** For each sender, the exported fields of its
   `cfg` field, converted to snake_case (one exception: `URLs` is `urls`), equal the described keys
   without `transport`.
4. **Wiring (behaviour).** A hand-written fixture per provider gives a distinct valid value for every
   key (the test fails if a key has no fixture). After `notify.New`, each `cfg` field (and `wrapper`
   for `transport`) holds its value, read by reflection.
5. **Required, choices, types (behaviour).** Removing a `Required` key fails `New`; keeping only the
   required keys succeeds; `ExactlyOne` rejects both and neither; every choice value is accepted and
   an unknown one rejected (except `template`, which stays lenient); a wrong Go type is rejected;
   each non-empty `Example` builds.
6. **Stable names.** A golden file `providers/all/testdata/settings.golden`, one line per provider,
   setting (key, type, flags) and choice value. Regenerate with `-update`. A removed or renamed line
   is a breaking change and needs `!` and a rejected-old-name entry.
7. **No provider left out.** Every `providers/*` directory with its own `register.go` (excluding
   `internal`, `all` and nested modules) is blank-imported in `all.go`.

Cannot be detected: a setting that `New` stores but `Send` ignores; a wrong flag, label, category or
`Destination` value (the golden file puts flags in front of a reviewer); a rule that only `Send`
enforces on values the fixtures do not try.

### 3.5 Connection dialer (requirement 4)

The seam is **not** defined now: there is no consumer, and TCP, TLS and UDP needs are unknown.
Binding rule, recorded in `ARCHITECTURE.md`, for every provider whose connection is not
`ConnectionHTTP` or `ConnectionHost`:

- Its factory requires a host-supplied `"dialer"` (an `InputObject` setting) with the shape
  `DialContext(ctx context.Context, network, address string) (net.Conn, error)`. No default
  `net.Dialer`.
- Every connection it or its libraries open goes through that dialer. A library that cannot take one
  is not used.
- It passes the host name, not a resolved address, so the host checks the address it dials.
- The seam and a new `Connection` value are added in the commit of the first such provider.

For HTTP providers the existing seams are the rule: everything goes through `Wrapper.Send` or
`Wrapper.HTTPClient`. `matrix/e2ee` already complies (mautrix is given the guarded client). A
host-written `Encryptor` or `Mailer` is the host's own code.

### 3.6 Secrets in errors (requirement 6)

Already safe: `transport` destination, redirect, network, context and body errors are fixed strings;
custom validator and client errors are not passed through; provider URL parse errors are not wrapped;
`e2ee` reports only Matrix error codes.

Changes:

1. `Request.Secrets` (§3.1), checked in `hintRepeatsSecret`'s caller as whole-value containment,
   also against the percent-decoded excerpt. Every HTTP provider passes each of its `Secret` values,
   trimmed as sent; `apprise` passes each URL, `ntfy` also the topic.
2. No error quotes a configured value: `apprise` type/format, `pinglet` priority/level, `webpush`
   urgency/topic.
3. `Send`'s "create outbound request: %w" becomes a fixed message (a parse error would quote the
   URL).
4. All new construction errors are fixed text naming the setting, never its value.

Limits, stated in the `Send` doc and `SECURITY.md`:

- Errors from a host's `Mailer`, `TemplateRenderer` and `Encryptor` are wrapped unchanged.
- A secret the user writes into `custom_template` can appear in a template parse error.
- `Wrapper.HTTPClient` errors can quote URLs (existing).
- A server that transforms a secret before echoing it (the existing list: HTML entities, split
  values, up to 7 characters of a longer secret, host names) can still get it into the excerpt.

Proof: a marker test in `providers/all`. Each provider is built with a marker in every `Secret`
setting (including a short one where the format allows), then driven through: a 400 reply echoing
the whole request URL, headers and body; a transport error quoting them; a validator error quoting
the URL; template parse and execution errors; an invalid value in each secret. No error may contain a
marker.

### 3.7 Construction checks (requirement 7)

Signatures do not change. Each package gets an unexported `(Config) validate() error`, called by the
factory and by `Send`. The factory therefore returns the same error text `Send` would. Typed `New`
still returns no error; its callers see the error on `Send`.

Rules: offline only (no DNS, no `URLValidator`); only what can never succeed, or is unsafe, is
rejected. No guessing of a service's key formats (Charon's preview keys must keep building).

`regconfig.CheckTypes(description, config) error` rejects a present, non-nil value whose Go type does
not match the setting's `Type`. Objects stay checked by each factory; `email` now rejects a
wrong-typed `renderer` or `template_name` instead of ignoring it. Unknown keys are still ignored.

| Provider | Checked at build |
|---|---|
| all `http` | required settings non-empty |
| apprise | existing base URL rules plus http/https; exactly one of `config_key`/`urls`; key pattern; no empty URL; type and format enums |
| discord | `ValidateWebhookURL` and http/https (the `discord://` form already fails at send) |
| email | `Mailer`; at least one non-blank recipient |
| gotify | existing `messageURL` rules plus http/https |
| matrix | existing room ID, message type and base URL rules; encryptor when encrypting |
| notifiarr | existing `resolveConfig` |
| ntfy | existing URL and topic rules plus http/https; a URL without a topic is rejected when the template in effect is built in |
| pinglet | existing rules |
| pushover | required keys; `base_url` http/https without userinfo, query or fragment (**new**) |
| slack | existing regex |
| telegram | `bot_token` and `chat_id` non-empty (**new**); token limited to letters, digits, `_`, `-`, `:` (**new**); `base_url` as pushover (**new**) |
| webhook | http/https with a host, no userinfo or fragment |
| webpush | existing checks, `p256dh` and `auth` decoding and length, `ttl` not negative (**new**), endpoint http/https |

Items marked **new** apply to `Send` too. Templates are **not** parsed at build: parse errors quote
the template, hosts log build errors, and `webhook.RenderPreview` already checks a template on save.

### 3.8 Plain title and body (requirement 5)

| Provider | Today | Change |
|---|---|---|
| apprise, gotify, ntfy, notifiarr, pinglet, pushover, matrix | both delivered | none |
| webhook, webpush | both sent as `title` and `message` JSON keys | document that the receiver reads them |
| discord, slack, telegram | **title lost** | when the payload lacks `content`/`embeds` (`text`/`blocks`; `text`), build it from `title` and `message`: `title + "\n" + message`, omitting an empty part. No markup. Non-string values: unchanged behaviour |
| email | title delivered; body loses line breaks | keep `\n` and `\t` in the body (`\r\n` becomes `\n`); title unchanged, so the subject stays one line |

The chat change also affects custom templates that output `title` and `message` but no
`content`/`text`; that includes Charon's "detailed" shape. A message near Discord's 2000 or
Telegram's 4096 character limit can now exceed it.

Proof: a conformance test in `providers/all` sends a marker title and body with no template to every
provider and looks for both in **the field the service displays** (a test-owned table; `webpush` is
decrypted with the fixture's subscriber key; `email` checks subject and HTML).

### 3.9 Dependencies (requirement 8)

Rule for `ARCHITECTURE.md`: standard library first; write request signing and small protocols here
rather than link a vendor SDK; a third-party library only in a nested module, and only when
unavoidable. A root test (`dependencies_test.go`) parses the imports of every non-test file of the
root module and fails on any path outside the standard library and this module.

The tension: nested modules are not in `providers/all`. A host that wants every provider imports
each nested one too, and each nested provider module must run the §3.4, §3.6 and §3.8 checks itself.
No nested *provider* exists today, so a shared conformance package is deferred to the first one.

### 3.10 Deferred

| Item | Why |
|---|---|
| Category blank-import packages | Decided: when a consumer wants smaller builds. |
| Dialer interface | §3.5: no consumer; the rule is binding now. |
| Exported `Config.Validate` | `notify.New` covers a host saving settings. Additive later. |
| Error type naming the bad setting | Not required. Additive later (`errors.As`). |
| Query authentication keys at build | The rule is private to `transport`; `Send` still enforces it. |
| Translation keys | `Name` plus `Key` identify every string. |
| Shared conformance package | §3.9. |

## 4. Host integration (Charon)

Charon pins v0.7.2 and hand-codes per-type facts in
`backend/internal/services/notification_provider_types.go`:

| Charon field | Source after this |
|---|---|
| `JSONTemplates` | `Description.Templates` |
| `HasToken` | Charon (storage layout); `Setting.Secret` says which values to seal |
| `TokenOptional` | `!Setting.Required` of that credential |
| `requiredTokenMessages` | `Setting.Label` |
| `SelfHostedServer` | `Description.SelfHosted`; differs for `pinglet` (Charon: true), keep an override |
| `OriginBoundToken` | Charon policy; `Setting.Destination` tells it which changes matter |
| `FlagKey`, `FlagDefault`, the allowlist | Charon policy |
| `TypedSettings`, `NativeDetailedTemplate` | Charon (its own storage and template history) |

The column mapping in `providerConfigMap` and the preview placeholders stay in Charon. The duplicate
Slack and Discord URL validators can be replaced by the `notify.New` error.

A host offers a provider only if it supports its `Connection` and can meet its `HostCode`, and treats
it as a public service unless `SelfHosted`.

Charon must:

1. Take the v0.10.0 renames first (`gotify` `url` to `base_url`).
2. **Fix `checkNtfyTopic`** (`notify_typed_settings.go`): it returns nil when
   `buildNotifySender` fails, so a topic error now raised at build would pass the save check.
   Apply `isNtfyTopicFailure` to the unwrapped build error.
3. Expect errors from `buildNotifySender` that used to come from `Send` (Send Test, preview); the
   text is the same, inside the adapter's prefix.
4. Accept that Discord, Slack and Telegram messages now start with the title.

Charon's preview placeholders satisfy every check in §3.7. Its tests were not run.

## 5. Implementation plan

Strict Red/Green in each commit. Tests run only as
`systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 ...` with `-timeout 60s`. Fake
servers and marker loops are bounded in the test.

Docs:

- `ARCHITECTURE.md`: new §3.11 "Describing a provider" (required for every new provider, including
  all those tracked in #116); §3.1 adds `describe.go`; §3.5 allowed forms of `config` access and the
  `cfg`/`wrapper` field names; §3.8 fixtures and conformance tests; §3.9 construction checks; §3.10
  categories are data, blank-import packages deferred; dialer and dependency rules; §5 a renamed key
  or choice value is breaking.
- `docs/INTEGRATION.md`: "Describing providers" (listing, grouping, drawing a form, flags, the host
  rules of §4).
- `README.md`: short paragraph under "Provider registry", including nested-module imports.
- `docs/providers/*.md`: build-time errors; title handling for the three chat providers;
  `index.md` notes that `Describe` is the machine-readable list.
- `SECURITY.md`: the §3.6 guarantee and limits.
- Root `example_test.go`: `ExampleDescribe`. No new provider, so no new provider example.

## 6. Commit slicing strategy

One PR into `development`. Every commit's gate is: `go build ./...`, `go vet ./...`,
`staticcheck ./...`, capped `bash scripts/test-coverage.sh`.

| # | Commit | Scope and files | Depends |
|---|---|---|---|
| 1 | `docs: plan provider descriptions` | this file | |
| 2 | `fix: keep configured secrets out of send errors` | `transport/wrapper.go`, `hint_filter.go`, tests; each HTTP provider passes `Secrets`; stop quoting values; marker test `providers/all/secrets_test.go` (secret keys listed by the test) | 1 |
| 3 | `fix: deliver the title in discord, slack and telegram` | the three providers; `providers/all/content_test.go` | 2 (shares fixtures) |
| 4 | `fix(email): keep line breaks in the body` | `providers/email` | 1 |
| 5 | `feat: add provider descriptions to the registry` | `description.go`, tests, `example_test.go`; `regconfig` shared settings | 1 |
| 6 | `feat: describe every built-in provider` | 13 `describe.go` and `register.go`; tests §3.4 items 1-4, 6, 7; the marker test now takes secrets from the flags | 2, 3, 5 |
| 7 | `feat!: check settings when a provider is built` | each `validate()`; `regconfig.CheckTypes`; §3.4 item 5; existing tests with placeholder values updated | 6 |
| 8 | `test: keep the root module free of third-party imports` | `dependencies_test.go` | 1 |
| 9 | `docs: document provider descriptions and host rules` | §5 list; gate adds `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` | 7 |

`BREAKING CHANGE` footer of commit 7: `notify.New` now rejects missing, malformed and wrong-typed
settings; `telegram` requires a bot token and chat ID, and `telegram` and `pushover` reject a
`base_url` with userinfo, a query or a fragment.

Nothing under `providers/matrix/e2ee` changes, so it gets no release. CI still builds it against
this checkout. The PR body must have no line starting with a conventional type.

## 7. Acceptance criteria

- [ ] All 13 providers return a description; §3.4 tests pass and each fails when its property is
      broken (checked once on a scratch copy, capped).
- [ ] §3.6 marker test and §3.8 title/body test pass for every provider.
- [ ] Every rule of §3.7 has a test; no error echoes a setting value.
- [ ] `Register`, `New`, `Factory` and every typed `New` signature unchanged.
- [ ] `go build`, `go vet`, `staticcheck` clean; coverage 85% or more per package; new exported
      identifiers documented; no `github.com/Wikid82/charon/*` import.
- [ ] Every PR CI step passes, including both nested-module builds.
