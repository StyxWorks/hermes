# Spec: providers describe themselves

Issue [#198](https://github.com/StyxWorks/hermes/issues/198), epic
[#116](https://github.com/StyxWorks/hermes/issues/116). v0.10.0 is released; merge
`origin/development` into the branch before the first code commit.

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

No new provider is added. Delivery is **two PRs**:

- **PR A** (§3): live delivery and secrecy fixes that do not depend on descriptions.
- **PR B** (§4): descriptions, construction checks, dependency rule.

## 2. Research findings

| # | Charon requirement | Today |
|---|---|---|
| 1 | Descriptions enforced by test | No descriptions. |
| 2 | Stable names | Documented (`ARCHITECTURE.md` §3.10); no test. `providers/all` also does not detect a new provider left out of both `all.go` and the count. |
| 3 | Address and secret flags | Nothing machine-readable. |
| 4 | Connection type, dialer | All 12 network providers use `transport`; `email` hands off to a host `Mailer`. Nothing dials raw TCP. |
| 5 | Plain title and body | **Not met** for `discord`, `slack`, `telegram`: the title is sent as a top-level `title` key the service ignores. `email` strips line breaks from the body. |
| 6 | No secrets in errors | Mostly met. The provider error excerpt is withheld only for secrets, and parts of secret URLs, of 8 characters or more; `apprise`, `pinglet`, `webpush` quote configured (non-secret) values. |
| 7 | Format checks at build | **Not met.** Factories check `transport`, `mailer` and Matrix encryption only; wrong-typed values read as empty (`"ttl": "60"` silently means the default). |
| 8 | No heavy SDKs | Met: root non-test code imports only the standard library and this module (`go.mod`'s `// indirect` lines come from the `lefthook` tool directive). No test keeps it so. |

Also found:

- `telegram` and `pushover` do not check `base_url`. `transport` already rejects userinfo and
  fragments at send, but a **query** is accepted and swallows the API path. For `telegram` the bot
  token then travels in the query string of the same host instead of the path.
- An unset or unknown `template` uses `custom_template` whenever that is non-empty
  (`render.SelectTemplate`); it does not mean `minimal`.

## 3. PR A: delivery and secrecy fixes

### 3.1 Secrets in errors (requirement 6)

Already safe: `transport` destination, redirect, network, context and body errors are fixed strings;
custom validator and client errors are not passed through; provider URL parse errors are not
wrapped; `e2ee` reports only Matrix error codes.

`transport.Request` gains an **exported field**:

```go
// Secrets holds secret values of this request, such as a token or the secret part of a URL. If the
// provider's error message contains one, ignoring case, no excerpt of it is reported. A value shorter
// than 8 characters counts only where no letter or digit is directly next to it. Empty strings are
// ignored.
Secrets []string
```

It is additive for keyed literals; an unkeyed `transport.Request{...}` literal stops compiling.

Changes:

1. `Send` checks the provider's message, as written and percent-decoded, against `Secrets` with that
   rule, **before** it is cut to 100 characters, so a secret split by the cut is still found. The
   existing 8-character-run check stays, and still reads only the cut excerpt: only the `Secrets`
   check reads the full message. The boundary condition keeps a short value such as `ab1` from
   withholding every excerpt that happens to contain those letters inside a word.
2. Each HTTP provider fills `Secrets` with its whole secret values, trimmed as sent, **and** the
   secret parts below. `transport` does not guess which part of a URL is secret; the provider does.
3. No error quotes a configured value: `apprise` type and format, `pinglet` priority and level,
   `webpush` urgency and topic. Each keeps its `<provider>` prefix, which Charon matches.
4. `Send`'s `create outbound request: %w` becomes a fixed message (a parse error would quote the
   URL).

| Provider | Passed besides the whole secret values |
|---|---|
| discord | the token: the segment after the ID in `/webhooks/{id}/{token}`. Another path shape: the generic split |
| slack | the last path segment (the existing regex fixes the shape) |
| webhook, webpush (`endpoint`) | the generic split: every path segment and query value |
| ntfy | the generic split (which covers the topic) |
| apprise | each of `urls`: the text after `://` split at `/ @ : ? & = ,`, without parsing it as a URL; after the first `?`, a piece that directly follows that `?` or a `&` and is followed by `=` is a parameter name (`to`, `user`) and is left out |
| telegram | the part of `bot_token` after `:` |
| gotify, matrix, notifiarr, pinglet, pushover | nothing: the whole value is the secret |

The generic split takes a query pair without `=` whole, as `requestSecrets` does today. Parts are
passed as written and percent-decoded. The generic split and the `apprise` split leave out
route and option words, so ordinary excerpts survive: `api`, `hook`, `hooks`, `webhook`, `webhooks`,
`services`, `send`, `message`, `messages`, `notify`, `yes`, `no`, `true`, `false`, and `v` followed by
digits. The splitting lives in one new package, `providers/internal/secretparts`, with its own tests.
An excerpt that only happens to contain a part (a host piece of an `apprise` URL, or a path segment
such as `1` standing alone) is lost; the status code is always reported.

Limits, stated in the `Send` doc and `SECURITY.md`:

- Errors from a host's `Mailer`, `TemplateRenderer` and `Encryptor` are wrapped unchanged.
- A secret the user writes into `custom_template` can appear in a template parse error.
- `Wrapper.HTTPClient` errors can quote URLs (existing).
- A value shorter than 8 characters echoed directly against other letters or digits is shown.
- A secret that is one of the skipped words, or sits in a URL's host name (outside `apprise`), is not
  matched as a part.
- A secret kept in a setting not marked secret (a key in a `gotify` `base_url` query) is covered only
  by the 8-character rule.
- A server that transforms a secret before echoing it (HTML entities, split values, up to 7
  characters of a longer secret) can still get it into the excerpt.

Proof: `providers/all/secrets_test.go` builds each provider with a marker in every secret and
drives: a 400 reply echoing the whole request URL, headers and body; a transport error quoting them;
a validator error quoting the URL; template parse and execution errors; an invalid value in each
secret; a secret that straddles the 100-character cut. For every URL-shaped secret and for
`bot_token`, further replies echo **only the secret part** (for example just the webhook token),
plain, as `key=<part>` and percent-encoded, with a short part (under 8 characters) where the format
allows. No error may contain a marker. Unrelated excerpts (`invalid_payload`, `no_service`, `chat
not found`, `invalid api version`) must still be shown. Secret keys and parts are a hand-written
table in the test.

### 3.2 Plain title and body (requirement 5)

`apprise`, `gotify`, `ntfy`, `notifiarr`, `pinglet`, `pushover` and `matrix` already deliver both.
`webhook` and `webpush` send them as the payload keys `title` and `message`; the receiver reads them.

**`discord`, `slack`, `telegram`.** Every name in this subsection is a key of the **rendered
payload**, not a setting. The rule applies only when the payload has no `content`/`embeds`
(Discord), `text`/`blocks` (Slack) or `text` (Telegram), where `Send` already copies `message`:

| Rendered payload | Text sent |
|---|---|
| string `message`, non-empty string `title` | `title + "\n" + message` |
| empty `message`, non-empty `title` | `title` |
| `title` absent, empty or not a string | `message`, as today |
| `message` not a string | `message`, as today (title not added) |
| `title` but no `message` key | the existing "requires ..." error |
| Telegram payload with `parse_mode` or `entities` | `message`, as today: a title or a cut could break the markup or shift the entity offsets and lose the message |

No markup is added.

**Length.** A message delivered today must still be delivered. The limits are Discord 2000 and
Telegram 4096, counted in UTF-16 code units, the strictest way the service could count:

1. If the combined text is within the limit, send it.
2. Else, if `message` alone is within it, cut the combined text to the limit, on a rune boundary.
   If that would keep nothing but whitespace of a `message` that holds more, send `message` alone: a
   body is never cut away entirely. With an empty or blank `message` the title is cut.
3. Else send `message` alone, as today.

Slack truncates long text itself, so no cut. Implementation confirms both limits against the service
docs.

The change also affects custom templates that output `title` and `message` but no `content`/`text`,
including Charon's "detailed" shape.

**`email`.** The body keeps `\n` and `\t`; `\r\n` and a lone `\r` each become `\n`; other control
characters are removed. The title is unchanged, so the subject stays one line. A host's
`TemplateRenderer` now receives line breaks. A host's HTML renderer must preserve them (Charon's
templates collapse them; follow-up StyxWorks/charon#2423). Hermes's built-in default template
changes too: it writes each line break as `<br>`.

Proof: `providers/all/content_test.go` sends a marker title and body with no template to every
provider and looks for both in **the field the service displays** (a test-owned table; `webpush` is
decrypted with the fixture's subscriber key; `email` checks subject and HTML).

## 4. PR B: descriptions and construction checks

### 4.1 Exported API (root package)

New file `description.go`:

```go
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

type Choice struct {
    _     struct{}
    Value string // what to store and pass, exactly
    Label string
}

type Setting struct {
    _            struct{} // forces keyed literals, so fields can be added
    Key          string   // the notify.New config key
    Label        string
    Type         InputType
    Required     bool
    Secret       bool     // mask it, store it sealed
    Destination  bool     // see §4.3
    Advanced     bool     // may be collapsed in a form
    HostProvided bool     // the host's code supplies it, not the user
    Needs        string   // key of the HostProvided setting this one depends on; see below
    FormerKeys   []FormerKey // earlier names of Key, which New rejects
    Help         string
    Example      string
    Default      string   // the value used when unset, in string form; see below
    Choices      []Choice // InputSelect only
}

// FormerKey is an earlier name of a setting, for a host migrating stored settings.
type FormerKey struct {
    _    struct{}
    Key  string // the old config key
    Note string // empty: a stored value works unchanged under the new key; else what differs
}

type Description struct {
    _           struct{}
    Name        string
    DisplayName string
    Categories  []Category // at least one; the first is primary
    Connection  Connection
    SelfHosted  bool       // the user supplies their own server
    HostCode    string     // what the host must write beyond settings and a transport; empty if nothing
    Settings    []Setting  // every key the factory accepts, in form order
    ExactlyOne  [][]string // in each group exactly one key must be set
}

// RegisterDescription stores d under d.Name. For init(); panics on an empty name or a duplicate.
func RegisterDescription(d Description)

// Describe returns a deep copy of the description of name, or false if there is none.
func Describe(name string) (Description, bool)
```

New file `setting_error.go`:

```go
// SettingError reports a setting that a built-in provider rejects. It never holds the value.
type SettingError struct {
    _        struct{}
    Provider string // registered name
    Key      string // the config key; for an ExactlyOne group, the group's first key
    Err      error  // the fixed message
}

func (e *SettingError) Error() string // Err's text, or a fixed fallback if Err is nil
func (e *SettingError) Unwrap() error // Err
```

Contract:

- Every error a built-in factory returns is a `*SettingError`. The text is what it is today, or what
  `Send` says today, so no message changes. `Send` returns it too, since it runs the same check.
  `New`'s "no provider registered" error is not one.
- An error about two settings names one: `encryptor` for `encrypt` without an encryptor,
  `vapid_private_key` for a VAPID pair that does not match, and the group's first key for
  `ExactlyOne`.
- `Needs` is the machine-readable dependency: the named key is a `HostProvided` setting in the same
  description, and it must be supplied whenever this setting is on (a `bool` that is true; any other
  type that is non-empty). `New` fails otherwise, naming the needed key. A host offers this setting
  only if it can supply that one. Today: `matrix` `encrypt` needs `encryptor`.
- **Former names.** A renamed setting lists its old keys in `FormerKeys`, and they are never removed.
  A factory rejects a config that holds one (even as nil) with a `SettingError` naming the **new**
  key; the message is unchanged, `gotify: config["url"] was renamed to config["base_url"]`. The
  rejection is driven by the description (`regconfig.CheckFormerKeys(description, config)`), which
  replaces the two hand-written checks, so the list and the behaviour cannot differ. A former name is
  never a current key of the same provider. The two that exist (both v0.10.0):

  | Provider | Former key | Now | Note |
  |---|---|---|---|
  | gotify | `url` | `base_url` | The old value was the full message address, posted to as given. `base_url` gets `/message` appended unless its path already ends in it, so check a stored link that does not end in `/message`. |
  | matrix | `homeserver_url` | `base_url` | none: the value works unchanged |

- `RegisterDescription` and `Describe` normalise names as `Register` and `New` do
  (`ToLower(TrimSpace)`). Both deep-copy, so neither side can change stored data.
- A host lists providers with `RegisteredTypes()` plus `Describe`. A provider with no description
  (a host's own) stays valid.
- Template support is `Settings` having a `template` key; there is no separate flag.
- `Default`: on a select, a non-empty value is one of `Choices`; empty means the select may be left
  unset.
- `Example` is non-empty for every user-typed `string`, `url`, `list` (one element) and `number`
  setting, obviously fake and accepted by `New`. It is empty for `select`, `bool`, `multiline`,
  `object` and `HostProvided` settings.
- Unknown `Connection` or `InputType`: a host treats it as unsupported. Unknown `Category`: list it
  under "other".
- Descriptions live in `providers/<name>/describe.go` (unexported), registered from the same `init`
  as the factory. Shared entries come from helpers in `providers/internal/regconfig`. No new package.
- Factories are not generated from descriptions; only the former-key and type checks are driven by
  them (§4.5).

**`template` contract** (help text and doc comment). `minimal` and `detailed` use the built-in
payload. `custom`, unset or any other value uses `custom_template` if it is non-empty, else
`minimal`. So `Default` is empty, and `template` carries `Destination` wherever `custom_template`
does.

**Select values.** All are trimmed. Case is ignored for `template`, `apprise` `notify_type` and
`format`, `pinglet` `priority` and `level`; `matrix` `msg_type` and `webpush` `urgency` are
case-sensitive. An unknown value is rejected, except for `template`.

### 4.2 Categories and connection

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

Matrix encryption is optional, so `HostCode` is empty; `encrypt` has `Needs: "encryptor"`, so a form
offers it only when the application can supply one. A host offers `SelfHosted` false as a public
service.

### 4.3 Settings

`Destination` means: a change can change which server receives the request or a credential, or which
recipient, room, channel, topic or thread receives the message. For `custom_template` it is set only
where the service documents a routing key that Hermes forwards. Object settings are host code and
carry no flag.

Flags: **R** required, **S** secret, **D** destination, **A** advanced, **H** host-provided.

Every `http` provider has `transport` (object, R H). Every provider except `email` has `template`
(select `minimal`|`detailed`|`custom`, A) and `custom_template` (multiline, A), both **D** where the
last column says yes.

| Provider | key: type, flags (choices, default) | template and custom_template D |
|---|---|---|
| apprise | `base_url` url R D; `config_key` string S D; `urls` list S D; `tag` string D A; `notify_type` select A (info, success, warning, failure); `format` select A (text, markdown, html); `basic_auth_user` string A; `basic_auth_password` string S A. ExactlyOne: `config_key`, `urls` | yes: `tag` |
| discord | `webhook_url` url R S D | yes: `thread_name` |
| email | `mailer` object R H; `recipients` list R D; `subject_prefix` string A; `renderer` object A H; `template_name` object A H | none |
| gotify | `base_url` url R D; `token` string S D | no |
| matrix | `base_url` url R D; `room_id` string R D; `access_token` string R S; `msg_type` select A (m.text, m.notice; `m.text`); `encrypt` bool A (`false`, needs `encryptor`); `encryptor` object A H | no |
| notifiarr | `api_key` string R S; `channel_id` string R D; `name` string A (`Hermes`); `color` string A; `base_url` url D A (`https://notifiarr.com`; receives the API key) | no: the channel is always overwritten |
| ntfy | `url` url R S D (the topic name works as a password on public servers); `token` string S | yes: `topic`, used only when `url` names none |
| pinglet | `namespace` string R D; `topic` string R D; `api_key` string R S; `base_url` url D A (`https://pinglet.dev`; receives the key); `priority` select (silent, normal, urgent); `level` select (info, success, warning, error) | no: no documented routing key |
| pushover | `user_key` string R S D; `api_token` string R S; `base_url` url D A (`https://api.pushover.net`; receives both keys) | yes: `device` |
| slack | `webhook_url` url R S D | yes: `channel` on legacy webhooks |
| telegram | `bot_token` string R S; `chat_id` string R D; `base_url` url D A (`https://api.telegram.org`; receives the token) | yes: `message_thread_id` |
| webhook | `url` url R S D | no: no documented routing key |
| webpush | `vapid_public_key` string R H; `vapid_private_key` string R S H; `vapid_subject` string R; `endpoint` url R S D H; `p256dh` string R H; `auth` string R S H; `ttl` number A (`2419200`); `urgency` select A (very-low, low, normal, high); `topic` string A (replaces a pending message; not a destination) | no |

### 4.4 Enforcement (requirements 1 to 3)

All in `providers/all`; test code only.

1. **Presence.** Every registered name has a description with a matching `Name`, display name, at
   least one known category, a connection, labels and help. `Choices` exist exactly for selects; the
   `Default` and `Example` rules of §4.1 hold; `ExactlyOne` names described keys that are not
   `Required`; `Needs` names a described `HostProvided` object setting; former keys are unique within
   a provider and none is a current key of it.
2. **Keys read equal keys described (source check).** Parse each `providers/*` package with `go/ast`
   and find its `notify.Register` calls (by the call, not by file name): exactly one, with a function
   literal. Its config parameter may appear only as `config["literal"]`,
   `regconfig.XField(config, "literal")`, `regconfig.CheckFormerKeys(description, config)` or
   `regconfig.CheckTypes(description, config)`; any other use fails. The literals equal the described
   keys exactly.
3. **Config fields equal described keys.** By reflection, the exported fields of each sender's `cfg`,
   in snake_case (one exception: `URLs` is `urls`), equal the described keys without `transport`.
4. **Wiring.** A hand-written fixture per provider has a distinct valid value for every key (a key
   without one fails). `New` is called once per member of each `ExactlyOne` group, with the other
   members left out; each `cfg` field (and `wrapper` for `transport`) holds its value.
5. **Flags.** A hand-written table lists each provider's `Secret` and `Destination` keys; the flags
   must equal it exactly. The marker test (§3.1) keeps using the table, never the flags.
6. **Required, choices, types.** Removing a `Required` key fails. The required keys plus one key from
   each `ExactlyOne` group succeed, once per member; both members or none fail. Each choice value is
   accepted; an unknown one is rejected (except `template`); a wrong Go type is rejected; each
   non-empty `Example` builds; `encrypt` without `encryptor` fails. Every failure is checked with
   `errors.As` for `*SettingError` with the expected `Provider` and `Key`. Each former key is
   rejected under its new key; the existing `gotify` and `matrix` rename tests stay as the
   hand-written check that neither entry goes missing.
7. **Stable names.** `providers/all/testdata/settings.golden` records, per provider: categories,
   connection, `SelfHosted`, `ExactlyOne`, whether `HostCode` is set; per setting: key, type, flags,
   `Needs`; every choice value; and every former key with whether it has a `Note`. Regenerate with
   `-update`. A removed or renamed key or choice is a breaking change; a former key is never removed.
8. **No provider left out.** Every `providers/*` directory, other than nested modules, whose
   non-test files call `notify.Register` is blank-imported in `all.go`.

Cannot be detected: a setting that `New` stores but `Send` ignores; a label, category or flag that
is wrong in both the description and the hand table; a rule `Send` enforces on values the fixtures
do not try.

### 4.5 Construction checks (requirement 7)

Signatures do not change. Each package gets an unexported `(Config) validate() error` returning
`*SettingError`, called by the factory and by `Send`, so **every check below applies to both**. Typed
`New` still returns no error; its callers see it on `Send`.

Rules: offline only (no DNS, no `URLValidator`); only what can never succeed, or is unsafe, is
rejected. No guessing of a service's key formats (Charon's preview keys must keep building).

`regconfig.CheckTypes(description, config) error` (factory only) rejects a present, non-nil value
whose Go type does not match the setting's `Type`. Objects stay checked by each factory; `email` now
rejects a wrong-typed `renderer` or `template_name`. Unknown keys are still ignored.

| Provider | `validate()` checks | Newly rejected by `Send` as well |
|---|---|---|
| apprise | existing base URL rules, http/https; exactly one of `config_key`/`urls`; key pattern; no empty URL; enums | non-http(s) `base_url` |
| discord | `ValidateWebhookURL`, http/https | nothing |
| email | `Mailer`; a non-blank recipient | nothing |
| gotify | existing `messageURL` rules, http/https | non-http(s) `base_url` |
| matrix | existing room ID, message type, base URL, encryptor rules; http/https; required values | non-http(s) `base_url` |
| notifiarr | existing `resolveConfig`, http/https | non-http(s) `base_url` |
| ntfy | existing URL and topic rules, http/https; a URL without a topic when the template in effect is built in | non-http(s) `url` |
| pinglet | existing rules, http/https | non-http(s) `base_url` |
| pushover | required keys; `base_url` http/https without userinfo, query or fragment | `base_url` with a query or another scheme |
| slack | existing regex | nothing |
| telegram | `bot_token` and `chat_id` non-empty; token limited to letters, digits, `_`, `-`, `:`; `base_url` as pushover | empty token or chat ID, other token characters, `base_url` with a query or another scheme |
| webhook | http/https with a host, no userinfo or fragment | non-http(s) `url` |
| webpush | existing checks; `p256dh` and `auth` decoding and length; `ttl` not negative; endpoint http/https | negative `ttl`, non-http(s) `endpoint` |

`DefaultURLValidator` already refuses other schemes, so the scheme rows matter only to a host with a
looser validator. `transport` already refuses userinfo and fragments at send.

Every ntfy `url` error reads `ntfy topic URL ...` or `ntfy topic is invalid`, as today. Templates are
**not** parsed at build: parse errors quote the template, hosts log build errors, and
`webhook.RenderPreview` already checks a template on save.

### 4.6 Connection dialer (requirement 4)

The seam is **not** defined now: there is no consumer. `email` needs no dialer: Hermes opens no
connection, and the host's `Mailer` applies its own network rules. Binding rule, recorded in
`ARCHITECTURE.md`, for every provider whose connection is neither `http` nor `host`:

- Its factory requires a host-supplied `"dialer"` (an object setting) with the shape
  `DialContext(ctx context.Context, network, address string) (net.Conn, error)`. No default
  `net.Dialer`.
- Every connection it or its libraries open goes through it. A library that cannot take one is not
  used.
- It passes the host name, so the host checks the address it dials.
- The seam and a new `Connection` value are added with the first such provider.

HTTP providers go through `Wrapper.Send` or `Wrapper.HTTPClient`; `matrix/e2ee` already complies.

### 4.7 Dependencies (requirement 8)

Rule for `ARCHITECTURE.md`: standard library first; write request signing and small protocols here
rather than link a vendor SDK; a third-party library only in a nested module, and only when
unavoidable. `dependencies_test.go` at the root parses the imports of every non-test file, **skipping
nested modules (directories with their own `go.mod`), hidden directories, `testdata` and `vendor`**,
and fails on any path outside the standard library and this module.

Nested modules are not in `providers/all`. A host that wants every provider imports each nested one,
and a nested provider module runs the §3 and §4.4 checks itself. None exists today, so a shared
conformance package waits for the first.

### 4.8 Deferred

| Item | Why |
|---|---|
| Category blank-import packages | Decided: when a consumer wants smaller builds. |
| Dialer interface | §4.6. |
| Exported `Config.Validate` | `notify.New` covers a host saving settings. Additive later. |
| Query authentication keys at build | The rule is private to `transport`; `Send` enforces it. |
| Translation keys | `Name` plus `Key` identify every string. |
| Shared conformance package | §4.7. |

## 5. Host integration (Charon)

Charon pins v0.7.2 and hand-codes per-type facts in
`backend/internal/services/notification_provider_types.go`:

| Charon field | Source after PR B |
|---|---|
| `JSONTemplates` | a `template` key in `Settings` |
| `HasToken` | Charon (storage layout); `Setting.Secret` says which values to seal |
| `TokenOptional` | `!Setting.Required` of that credential |
| `requiredTokenMessages` | `Setting.Label` |
| `SelfHostedServer` | `Description.SelfHosted`; differs for `pinglet` (Charon: true), keep an override |
| `OriginBoundToken` | Charon policy; `Setting.Destination` tells which changes matter |
| `FlagKey`, `FlagDefault`, the allowlist | Charon policy |
| `TypedSettings`, `NativeDetailedTemplate` | Charon |

The column mapping in `providerConfigMap` and the preview placeholders stay in Charon. A host that
stores settings by key migrates them with `FormerKeys`. Charon keeps the Gotify address in its own
column, so only the mapping changes for it.

**PR A** needs the v0.10.0 `gotify` rename, as **any** Hermes bump past v0.9.x does: in
`providerConfigMap` (`services/notify_provider_adapter.go`), `case "gotify"`, `config["url"]` becomes
`config["base_url"]`. Without it every Gotify send and preview fails. A stored Gotify link that does
not end in `/message` now has it appended. Charon does not link `matrix`. Nothing else needs a code
change; Discord, Slack and Telegram messages now start with the title.

**PR B** needs, in the same dependency bump:

1. The v0.10.0 rename, if it was not already taken with PR A.
2. **`classifyProviderTestFailure`** (`api/handlers/notification_provider_handler.go`). Its
   `pinglet`/`apprise` settings rules use `strings.HasPrefix(errText, "pinglet "/"apprise ")`.
   Settings errors now come from `buildNotifySender`, wrapped as
   `build notify sender: notify provider adapter: ...`, so they would fall to the generic answer. In
   that branch also match `errors.As(err, &settingErr)` (`*notify.SettingError`). Keep the prefix
   test: payload errors still come from `Send`.
3. **`checkNtfyTopic`** (`services/notify_typed_settings.go`) returns nil when `buildNotifySender`
   fails. Treat a build error that is a `*SettingError` with `Provider == "ntfy"` and `Key == "url"`
   as the topic refusal. Without this it is silently passed on every path that calls it: save, preview
   (`CheckProviderTopic`), Send Test, the saved-template edit check (including its "already broken"
   test, which would then blame the edit) and the start-up template check.
4. Optional: call `notify.New` on save and report `SettingError.Key` as the form field. The duplicate
   Slack and Discord URL validators can then go.

Charon's preview placeholders satisfy §4.5. Its tests were not run. Existing handler tests that pass
plain strings keep passing; new tests should use real `notify.New` errors.

A host offers a provider only if it supports its `Connection` and can meet its `HostCode`, and treats
it as a public service unless `SelfHosted`.

## 6. Implementation and commit slicing

Strict Red/Green. Tests run only as
`systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 ...` with `-timeout 60s`. Fake
servers and marker loops are bounded in the test.

**Gate G** (every code commit): `go build ./...`, `go vet ./...`, `staticcheck ./...`, capped
`bash scripts/test-coverage.sh`.

**Gate G+** (A1, A2 and B3): gate G, then as `ci.yml` does: `go vet -tags=integration ./...` and capped
`go test -timeout 60s -tags=integration ./...` at the root; `go vet -tags=integration ./...` in
`providers/matrix/e2ee` with `GOWORK=off`; and, with `GOWORK` naming a temporary file outside the
checkout, `go work init . ./providers/matrix/e2ee` and capped `go test -timeout 60s ./...` in the
module.

Neither PR body may have a line starting with a conventional type (such as `feat:` or `fix:`), or
with `BREAKING CHANGE` unless it is meant to be read as one. Merge with a merge commit, so each commit
reaches `main` with its own type.

### PR A (this branch, after merging `origin/development`)

| # | Commit | Scope and files | Gate |
|---|---|---|---|
| A0 | `docs: plan ...` | this spec (committed, then its revision) | |
| A1 | `feat(transport): add Request.Secrets` | the field and its filtering: `transport/wrapper.go`, `hint_filter.go`, unit tests of the matching rule | G+ |
| A2 | `fix: keep configured secrets out of send errors` | each HTTP provider passes `Secrets`; `providers/internal/secretparts`; stop quoting values; fixed create-request message; `providers/all/secrets_test.go` | G+ |
| A3 | `fix: deliver the title in discord, slack and telegram` | the three providers; `providers/all/content_test.go` | G |
| A4 | `fix(email): keep line breaks in the body` | `providers/email` | G |
| A5 | `docs: record the delivery and secrecy fixes` | `SECURITY.md`, `docs/INTEGRATION.md`, `docs/providers/{discord,slack,telegram,email}.md` | docs site build |

`qa-security` runs on PR A before it merges.

### PR B (new branch off `development` after PR A merges)

| # | Commit | Scope and files | Depends | Gate |
|---|---|---|---|---|
| B1 | `feat: add provider descriptions and setting errors` | `description.go`, `setting_error.go`, tests, `example_test.go`; `regconfig` shared settings | A | G |
| B2 | `feat: describe every built-in provider` | 13 `describe.go` and `register.go`; `regconfig.CheckFormerKeys`; §4.4 items 1-5, 7, 8 | B1 | G |
| B3 | `feat!: check settings when a provider is built` | each `validate()`; `regconfig.CheckTypes`; §4.4 item 6; update tests that use placeholder values | B2 | G+ |
| B4 | `test: keep the root module free of third-party imports` | `dependencies_test.go` | | G |
| B5 | `docs: document provider descriptions and host rules` | below | B3 | docs site build |

`BREAKING CHANGE` footer of B3: `notify.New` now rejects missing, malformed and wrong-typed settings,
including a non-whole `ttl` and a list holding a non-string; and `New` and `Send` now reject a URL
setting that is not http or https, a `telegram` bot token or chat ID that is empty, a `telegram` token
with other than letters, digits, `_`, `-`, `:`, a `telegram` or `pushover` `base_url` with a query,
and a negative `webpush` `ttl`.

B5: `ARCHITECTURE.md` new §3.11 "Describing a provider" (required for every new provider, including
those tracked in #116); §3.1 `describe.go`; §3.5 allowed forms of config access and the
`cfg`/`wrapper` field names; §3.8 conformance tests; §3.9 construction checks; §3.10 categories as
data; renaming a key adds a `FormerKeys` entry, and renamed choices are breaking; dialer and dependency
rules. `docs/INTEGRATION.md` "Describing
providers" with the host rules of §5. `README.md` short paragraph, including nested-module imports.
`docs/providers/*.md` build-time errors. `ExampleDescribe` is in B1.

The docs site gate is `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)`.
Nothing under `providers/matrix/e2ee` changes, so it gets no release.

## 7. Open questions for Charon and the maintainer

| Question | Recommended answer |
|---|---|
| Release PR A on its own, or batch it? | **Decided: release PR A on its own**, so Charon picks up the titles with a small upgrade. Promote and release it before PR B merges. Charon needs the Gotify rename. |
| Near the length limit, cut title plus body, or send the body alone? | Cut: the title names the event. The body's tail is lost, which sending the body alone would avoid. |
| Mark the `webhook` and `ntfy` URLs secret? | Yes. Charon may still show them; that is its policy. |
| Report `pinglet` as not self-hosted? | Yes; Charon keeps its own override. |
| Categories: `apprise` push and automation, `notifiarr` media and chat, `webhook` automation? | Yes. |
| Should Charon ask for credentials again when `template` or `custom_template` changes? | No. Apply its origin rule to URL settings; the flag stays truthful for hosts that want more. |
| Is `SettingError` (provider and key, no reason code) enough for Charon? | Yes; codes can be added as a field. |
| Reject an ntfy URL with no topic at build? | Yes, with the Charon fix in §5 item 3. |

## 8. Acceptance criteria

PR A:

- [ ] The §3.1 marker test, including the secret-part echoes and the excerpts that must survive, and
      the §3.2 title/body test pass for every provider; each row of the §3.2 table and each of the
      three length steps have a test.

PR B:

- [ ] All 13 providers return a description; §4.4 tests pass and each fails when its property is
      broken (checked once on a scratch copy, capped).
- [ ] Both former keys are listed, rejected under their new key and in the golden file.
- [ ] Every §4.5 rule has a test; every factory error is a `*SettingError`; no error echoes a value.

Both:

- [ ] `Register`, `New`, `Factory` and every typed `New` signature unchanged.
- [ ] `go build`, `go vet`, `staticcheck` clean; coverage 85% or more per package; new exported
      identifiers documented; no `github.com/Wikid82/charon/*` import.
- [ ] Every PR CI step passes, including both nested-module builds.
