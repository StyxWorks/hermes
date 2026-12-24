# Spec: align the server address setting names

## 1. Introduction

Make Gotify and Matrix follow the setting-name rules in `ARCHITECTURE.md` §3.10
([issue #198](https://github.com/StyxWorks/hermes/issues/198)). Branch: `feat/align-setting-names`,
off `development`. No new provider, no new DI seam, no new exported identifier.

**Decided by the maintainer (not reopened here):**

- Gotify `url` / `Config.URL` becomes `base_url` / `Config.BaseURL`: the server address, sub-path
  allowed; the provider appends `/message`. A stored value ending in `/message` keeps working.
- Matrix `homeserver_url` / `Config.HomeserverURL` becomes `base_url` / `Config.BaseURL`.
- `ntfy` and `webhook` keep `url`. No other renames.
- Using an old name is a clear error that names the new one.
- A Gotify link carrying `?token=` must work.
- The release is v0.10.0, not v1.0.0 (`bump-minor-pre-major` on the root package).

**Not renamed:** `matrix.EncryptRequest.HomeserverURL` and `e2ee.SetupRequest.HomeserverURL`. They
are not provider settings, and `providers/matrix/e2ee` v0.1.0 depends on the first.

## 2. Research findings

- `providers/gotify/gotify.go` posts to `Config.URL` as given (only outer space trimmed).
- **A `?token=` link does not work today.** `transport.Wrapper` rejects any `token`, `auth`,
  `apikey` or `api_key` query key before dispatch, with any URL validator
  (`destination URL query authentication is not allowed`; confirmed with a probe on a scratch copy).
  So this requirement is new behaviour. The transport rule stays; the provider moves the token into
  the `X-Gotify-Key` header, which Gotify accepts
  ([`auth/authentication.go`](https://github.com/gotify/server/blob/master/auth/authentication.go):
  query `token`, then `X-Gotify-Key`).
- `providers/matrix/matrix.go` `resolveBaseURL` already builds `scheme://host` + `EscapedPath()`
  with trailing slashes removed. Gotify reuses this shape, which keeps percent escapes (#166).
  `apprise`, `pinglet` and `notifiarr` also trim trailing slashes and reject userinfo, query and
  fragment.
- `providers/matrix/e2ee` is a nested module: its `go.mod` requires the root at **v0.9.0**, there is
  no committed `replace` or `go.work`, and release-please versions it separately. Its library code
  uses only `matrix.EncryptRequest` and `matrix.Encryptor`, which do not change. Its
  `example_test.go` and `integration_test.go` set `matrix.Config.HomeserverURL`, and its `README.md`
  uses both `HomeserverURL` and `"homeserver_url"`.
- The repository allows **merge commits only** (squash and rebase are disabled; merge title =
  PR title, merge body = PR body).

## 3. Technical specification

### 3.1 Exported API diff (breaking)

```go
// providers/gotify
type Config struct {
	// BaseURL (was URL)
	BaseURL        string
	Token          string
	Template       string
	CustomTemplate string
}

// providers/matrix
type Config struct {
	// BaseURL (was HomeserverURL); all other fields unchanged.
	BaseURL string
	// ...
}
```

Registry keys: `gotify` reads `"base_url"` instead of `"url"`; `matrix` reads `"base_url"` instead
of `"homeserver_url"`. `New`, `Send` and `Client` signatures are unchanged.

`gotify.Config.BaseURL` doc comment must say: the Gotify server address, e.g.
`https://gotify.example.com`, sub-path allowed; `/message` is appended unless the path already ends
in it; a `token` query parameter is sent as `X-Gotify-Key` when `Token` is empty; userinfo and a
fragment are rejected; required. A `BaseURL` that carries `?token=` is a secret; prefer `Token`.

`gotify.Config.Token` doc comment gains: takes precedence over a `token` query parameter in
`BaseURL`.

### 3.2 Old names

Each `register.go`, after the existing `transport` check, rejects the old key when it is **present**,
whatever its value or type, and whether or not `base_url` is also set. There is no precedence and no
fallback. Exact messages (never include a value):

- `gotify: config["url"] was renamed to config["base_url"]`
- `matrix: config["homeserver_url"] was renamed to config["base_url"]`

Inline check in each file; no shared helper. Both `register.go` doc comments list `"base_url"` and
state that the old key is an error. Typed callers get a compile error from the field rename.

### 3.3 Gotify: from `base_url` to the request URL

An unexported function in `gotify.go` returns the request URL and the query token. `Send` calls it
first, before rendering, as it checks the URL today. Rules, in order:

1. Trim outer space. Empty: `gotify base URL is not configured`.
2. `url.Parse`. A parse error, an empty `Scheme` (so `//host` too) or an empty `Host`:
   `gotify base URL is invalid`. The parse error is not wrapped.
3. Userinfo, or any `#` in the trimmed value:
   `gotify base URL must not contain userinfo or a fragment`.
4. Query: split the raw query on `&`. A pair is a token pair when its unescaped key is exactly
   `token`, the pair holds no `;`, and its value unescapes without error. Remove every token pair;
   the first non-empty value (space trimmed) is the query token. Every other pair is kept, in order
   and as written. So `Token=`, `auth=`, `apikey=`, `api_key=` and malformed `token` pairs stay, and
   the transport rejects them as today.
5. Path: take `EscapedPath()` and remove all trailing slashes. If the last segment, unescaped, is
   exactly `message`, use the path as is; otherwise append `/message`. No other cleaning.
6. Result: the origin, built as `(&url.URL{Scheme: u.Scheme, Host: u.Host}).String()` as Matrix's
   `resolveBaseURL` does (plain concatenation breaks an IPv6 zone such as `[fe80::1%25eth0]`), then
   the path, plus `?` and the kept query only when it is not empty.

The scheme is left to the URL validator. `X-Gotify-Key` is the trimmed `Config.Token`, else the
query token, else omitted. The query token is never sent in the URL and never appears in an error;
as a header value the transport already redacts it from provider error hints (values of 8 or more
characters). A query token holding a control character is rejected with
`gotify token in the base URL is invalid`.

| `base_url` | Request URL |
|---|---|
| `https://g.example` or `https://g.example/` | `https://g.example/message` |
| `https://g.example/message` or `.../message/` | `https://g.example/message` |
| `https://g.example/gotify/` | `https://g.example/gotify/message` |
| `https://g.example/gotify/message` | unchanged |
| `https://g.example/a%2Fb` | `https://g.example/a%2Fb/message` |
| `https://g.example/message?token=T` | `https://g.example/message`, header `T` |
| `https://g.example?a=1&token=T` | `https://g.example/message?a=1`, header `T` |
| `https://g.example/message?` | `https://g.example/message` |

A server mounted under a path that itself ends in `/message` must be written `.../message/message`.

### 3.4 Gotify: stored values that behave differently

Values ending in `/message` (with or without other query parameters) reach the same endpoint.
Differences from v0.9.0:

- **Breaks:** a path that does not end in `/message` but works today, such as a reverse-proxy rewrite
  (`https://host/gotify-push`) or a non-Gotify receiver. `/message` is now appended. There is no
  in-library workaround; the proxy has to serve `<path>/message`.
- **Breaks:** an empty fragment (`.../message#`) was sent; it is now rejected.
- **Breaks, custom `URLValidator` only:** values it repaired before (no scheme, stripped userinfo or
  fragment) are now rejected by the provider.
- **Changes:** `.../message/` is sent as `.../message`, without relying on a server redirect.
- **Changes:** a custom `URLValidator` sees the resolved URL, not the stored string.
- **Now works:** a server root or sub-path without `/message`, and a `?token=` link.

### 3.5 Matrix

Rename only; URL handling is unchanged. The three error strings change from
`matrix homeserver URL ...` to `matrix base URL ...` (`is not configured`, `is invalid`,
`must not contain userinfo, a query or a fragment`). `EncryptRequest.HomeserverURL` is still filled
with the resolved base URL.

## 4. Implementation plan

Before commit 2, bring the §3.10 text (`fc89d04`, on `origin/main`) onto this branch: merge PR #258
into `development` (it is still a draft, so mark it ready first), then merge `origin/development`
into the branch. Merge, never rebase.

Every code commit is Red (failing tests), Green, then `go vet`, `staticcheck` and coverage. Test
runs use the capped form from `CLAUDE.md`.

### Test cases

- Gotify (`gotify_test.go`, table-driven, fake round tripper): every row of the §3.3 table; `Token`
  beats the query token; repeated and empty `token` pairs; `Token=x` and `token=x;a=1` still
  rejected with nothing sent; each error in rules 1 to 3, using a marker secret that must not appear
  in the error. A 4xx response echoing a query token of 8 or more characters must not show it.
  A recording `URLValidator` never receives the query token. With `Token` also set, the query token
  is absent from the URL and the header holds `Token`. `//host` and a query token with CR/LF give
  their fixed errors.
- Both `register_test.go`: `base_url` is threaded through; old key alone, old key with `base_url`,
  and old key with an empty, `nil` or non-string value all return the exact §3.2 error and a nil Sender.
- Matrix: rename in `matrix_test.go`, `encrypt_test.go`, `register_test.go`; update the expected
  error strings; `providers/all/error_hint_test.go` uses `base_url`.

### Every place with an old name

| File | Change | Commit |
|---|---|---|
| `providers/gotify/{gotify,register}.go` | field, key, doc comments, errors | 3 |
| `providers/gotify/{gotify_test,register_test,example_test}.go` | new name; example uses the server address | 3 |
| `docs/providers/gotify.md` | table and examples; `/message` and `?token=` behaviour, saying such a `base_url` is a secret and `Token` is preferred; one line "renamed from `url` in v0.10.0" | 3 |
| `providers/matrix/{matrix,register}.go` | field, key, doc comments, errors | 4 |
| `providers/matrix/{matrix_test,encrypt_test,register_test,example_test}.go` | new name | 4 |
| `providers/all/error_hint_test.go` | new key | 4 |
| `docs/providers/matrix.md` | table, `matrix.Config` examples, registry examples, the "base URL" caveat; one "renamed in v0.10.0" line. Keep `EncryptRequest.HomeserverURL` | 4 |
| `providers/matrix/e2ee/{example_test,integration_test}.go`, `README.md` | `matrix.Config.BaseURL`, `"base_url"`. Keep `SetupRequest.HomeserverURL` | 5 |
| `ARCHITECTURE.md` | see commit 6 | 6 |

`README.md`, `docs/INTEGRATION.md`, `SECURITY.md` and `docs-site/scripts` name neither setting; no
change. `CHANGELOG.md` files are generated; never edit them.

## 5. Commit slicing strategy

One PR. In order:

### Commit 1: `docs: plan the setting name alignment`

This file. Then the merge of `origin/development` described in §4.

### Commit 2: `chore: keep breaking changes on minor versions before 1.0` (devops)

- `release-please-config.json`: add `"bump-minor-pre-major": true` to `packages["."]` only.
- Gate: the file parses as JSON.

Effect, from release-please's
[`DefaultVersioningStrategy`](https://github.com/googleapis/release-please/blob/main/src/versioning-strategies/default.ts):
a breaking commit gives a minor bump when the version is below 1.0.0 and the option is `true`, and a
major bump otherwise. 0.9.0 therefore becomes 0.10.0. The config is read from `main`, so it must be
there when release-please runs on the breaking commits; shipping it in the same PR ensures that.

### Commit 3: `feat(gotify)!: replace the url setting with base_url`

- Files: the Gotify rows in §4. Depends on commit 1.
- Footer: `BREAKING CHANGE: gotify's "url" setting and Config.URL are now "base_url" and
  Config.BaseURL, the server address; /message is appended unless the path already ends in it.`
- Gate: `go build ./...`, `go vet ./...`, `staticcheck ./...`, capped
  `bash scripts/test-coverage.sh`.

### Commit 4: `feat(matrix)!: replace the homeserver_url setting with base_url`

- Files: the Matrix rows for commit 4. No file under `providers/matrix/e2ee`.
- Footer: `BREAKING CHANGE: matrix's "homeserver_url" setting and Config.HomeserverURL are now
  "base_url" and Config.BaseURL.`
- Gate: as commit 3. The e2ee module still passes with `GOWORK=off` (it pins v0.9.0). Its tests do
  **not** compile against this root until commit 5; that is expected, and CI only runs on the PR.

### Commit 5: `chore(matrix/e2ee): follow the matrix base_url rename`

CI builds the nested module twice: with `GOWORK=off` against its pinned root, and with a temporary
`go.work` against this checkout. The tests can only satisfy both if the pin includes the rename.

1. **Push the branch** (from the main session; a hook blocks subagent pushes) so that commit 4 is
   fetchable. Settle the messages and footers of commits 3 and 4 first. From here on, do not rebase or amend it; the
   pin names its hash, which merge commits preserve.
2. In `providers/matrix/e2ee`: `GOWORK=off go get github.com/styxworks/hermes@<commit 4 hash>`,
   then `GOWORK=off go mod tidy`.
3. Update the two test files and `README.md`.

- Files: only under `providers/matrix/e2ee` (`go.mod`, `go.sum`, tests, `README.md`).
- Type must stay `chore:`, so that neither package releases from it.
- Gate, in the module with `GOWORK=off`: `go build`, `go vet`, `go vet -tags=integration`,
  `staticcheck`; capped `scripts/test-coverage.sh`. Then, as `ci.yml` does, with `GOWORK` pointing at
  a temporary file outside the checkout: `go work init . ./providers/matrix/e2ee` and a capped
  `go test -timeout 60s ./...` in the module.

### Commit 6: `docs: record the aligned setting names`

`ARCHITECTURE.md`:

- §3.10: remove the "Existing names that do not yet follow these rules" list. Add: a renamed
  setting's factory rejects the old key with an error naming the new one.
- §3.9: add old-key rejection to what the registry layer validates.
- §5: before 1.0, a breaking change bumps the minor version, not the major.

Gate: `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)`.

## 6. Merging and release

- **Feature PR into `development`:** "Create a merge commit". **Title:
  `chore: align server address setting names`**, not `feat!:`. release-please gives a PR's merge
  commit the PR's whole file list, which here includes e2ee files, so a `feat!:` title would also
  release the e2ee module as breaking (the reason #211 was titled `chore:`). In the PR body (it
  becomes the merge body) no line may start with a conventional type such as `feat:` or `fix:`, or
  with `BREAKING CHANGE`. Use `Refs #198`; the issue stays open for categories.
- **Promotion PR into `main`:** "Create a merge commit", default title. Commits 3 and 4 reach `main`
  intact with their `!` and footers, which is what release-please reads.
- **Check the release PR before merging it:** version 0.10.0, two breaking entries (plus a Bug Fixes entry for `00ab9c1`, expected), no e2ee release.
  If it proposes 1.0.0, do not merge it.
- **After the v0.10.0 tag:** move e2ee's requirement from the pseudo-version to `v0.10.0` with a
  `fix(deps):` PR into `development` (do it by hand if Renovate does not), which releases e2ee
  v0.1.1 with the updated README. Until then, e2ee v0.1.0 still works with root v0.10.0.

## 7. Host migration (Charon)

Charon pins hermes v0.7.2, so this bump also brings 0.8.0 and 0.9.0.

Required:

1. `backend/go.mod`: `github.com/styxworks/hermes` to v0.10.0.
2. `backend/internal/services/notify_provider_adapter.go`, `providerConfigMap`, `case "gotify"`:
   `config["url"]` becomes `config["base_url"]`; update the mapping comment above it. Without this,
   every Gotify send and preview fails with the §3.2 error. `ntfy`, `webhook` and `generic` keep
   `config["url"]`.
3. No data migration. Stored Gotify URLs ending in `/message` behave as before; check for rows that
   do not (§3.4).

Check:

- `notify_preview.go` uses `https://gotify.example` for Gotify; the captured request now goes to
  `/message`. It goes through `providerConfigMap`, so no code change.
- `notify_provider_adapter_test.go` (`TestBuildNotifySenderGotifySetsAuthHeader`) uses a
  `/message` URL and should pass unchanged. Any test that asserts the dispatch path of a Gotify URL
  without `/message` needs updating.
- No Charon code sets `gotify.Config` fields or imports `providers/matrix`.
- Save-time validation still refuses `?token=`, so hermes's new support is not reachable through
  Charon's form unless Charon changes that rule.
- Optional: the frontend placeholder `https://gotify.example.com/message` still works.

From 0.8.0 and 0.9.0:

- Query authentication keys are now found in every query pair, including `;`-separated and badly
  escaped ones (#206). Such a webhook, ntfy or Gotify URL now fails at send. Charon's save-time check
  uses `url.Query()`, which drops those pairs, so it can still accept one.
- The rest is additive: the Matrix provider, `transport.Request.Method`,
  `Wrapper.HTTPClient` and the Matrix encryptor seam.

## 8. Acceptance criteria

- [ ] `go build ./...`, `go vet ./...`, `staticcheck ./...` clean in both modules.
- [ ] Capped `bash scripts/test-coverage.sh` passes; every package at 85% or more.
- [ ] Every PR CI step passes, including both nested-module builds.
- [ ] §3.3 table and §3.2 errors are covered by tests; no error echoes a URL or token.
- [ ] Changed exported fields have doc comments; `Example`s compile and use fake credentials.
- [ ] No import of `github.com/Wikid82/charon/*`.
- [ ] `git grep -n homeserver_url` shows only the old-key rejection code, its tests, rename notes,
      generated changelogs and this plan.
- [ ] The release PR proposes v0.10.0 for the root and nothing for e2ee.
