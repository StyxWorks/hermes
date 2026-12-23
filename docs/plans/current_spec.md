# Spec: destination paths are percent-escaped twice (issue #166)

## 1. Introduction

`transport.Wrapper` escapes the destination path twice, so the request reaches the wrong path. This is
a bug fix in `buildSafeRequestURL`. No exported API, dependency or provider is added.

The bug is wider than the issue says:

- It affects any path that needs escaping, including a literal space or `é`, not only paths written
  with `%XX`.
- "Paths that need no escaping are not affected" is not quite right: literal `! ' ( ) * [ ]` are sent
  today as `%21`, `%27` and so on.

Section 7 lists the two decisions for the maintainer. The spec assumes the recommended answers.

## 2. Cause

`validateDestination` parses the URL, so `destURL.Path` is decoded and `destURL.RawPath` keeps the
original spelling when it differs from the default encoding. `buildSafeRequestURL` stores
`destURL.EscapedPath()` in `Path`. `String()` then escapes it again.

## 3. The fix

In `transport/wrapper.go`, copy both path fields:

```go
// buildSafeRequestURL preserves the original hostname in the URL so Go's
// TLS layer derives the correct ServerName for SNI and certificate
// verification, while dropping any parts (userinfo, fragment) already
// rejected by validateDestination. Path and RawPath are copied together, so
// the path is escaped once, as net/url escapes destURL.
func buildSafeRequestURL(destURL *neturl.URL) *neturl.URL {
	safe := &neturl.URL{
		Scheme:   destURL.Scheme,
		Host:     destURL.Host,
		Path:     destURL.Path,
		RawPath:  destURL.RawPath,
		RawQuery: destURL.RawQuery,
	}
	if safe.Path == "" {
		safe.Path = "/"
	}
	return safe
}
```

Also extend the `Request.URL` doc comment, because this is now the contract:

```go
	// URL is the destination to POST Body to. Percent escapes in its path are
	// sent as written. A path holding a character that must be escaped, such
	// as a space or "é", is re-encoded as a whole, so an escaped "/" (%2F) in
	// that path is sent as "/". Write such a URL fully escaped.
	URL string
```

### Mixed paths

`URL.EscapedPath` uses `RawPath` only if every byte in it is legal in an encoded path. A space,
``" < > \ ^ ` { | }`` or any non-ASCII byte makes it illegal. `EscapedPath` then re-encodes the decoded
`Path`, so every `%XX` in that path is decoded and re-encoded by the default rules: `%2F` becomes `/`,
`%2E` becomes `.`, `%3A` becomes `:`. `%20`, `%3F`, `%23` and `%25` survive. Literal `! ' ( ) * [ ]` in
such a path are escaped too, and their `%XX` forms survive.

**Recommendation: accept this.** It is what `net/http` sends for the same string, the URL is not a
valid URI as written, and writing it fully escaped avoids it. `%2F` is already turned into `/` in this
case today. Handling it would mean a hand-written escaper that copies `net/url`'s byte table, which is
more code on a security boundary.

### Bytes on the wire

Measured through `Wrapper.Send` against an `httptest` server, before and after the change.

| Configured path | Today | After |
|---|---|---|
| `/a%20b`, `/a b` | `/a%2520b` | `/a%20b` |
| `/é`, `/%C3%A9` | `/%25C3%25A9` | `/%C3%A9` |
| `/%c3%a9` | `/%25c3%25a9` | `/%c3%a9` |
| `/a%2Fb` | `/a%252Fb` | `/a%2Fb` |
| `/a%3Fb`, `/a%23b`, `/100%25`, `/a%3Ab`, `/a%2Bb`, `/a%21b` | each `%` sent as `%25` | as written |
| `/x/%2e%2e/y` | `/x/%252e%252e/y` | `/x/%2e%2e/y` |
| literal ``" < > \ ^ ` { \| }`` | `%2522`, `%253C` ... | `%22`, `%3C` ... |
| literal `! ' ( ) * [ ]` (path needing no other escaping) | `%21 %27 %28 %29 %2A %5B %5D` | literal |
| `/a%2Fb c` (mixed) | `/a/b%2520c` | `/a/b%20c` |
| `/x/%2e%2e/y z` (mixed) | `/x/../y%2520z` | `/x/../y%20z` |
| empty path; letters, digits, `- . _ ~ $ & + , ; = : @ /`; literal `..` | unchanged | unchanged |
| any query | unchanged | unchanged |
| invalid escape (`%zz`), control byte, DEL | rejected | rejected |

## 4. Impact

### Providers and callers

| Caller | Effect |
|---|---|
| webhook, gotify | Caller URL passed through. Fixed. |
| ntfy | Server sub-paths are fixed. `splitTopicURL` and `topicEndpoint` already set `Path` and `RawPath` correctly; no change. |
| pinglet | `BaseURL` sub-paths are fixed. Namespace and topic are validated to characters `url.PathEscape` leaves alone. |
| apprise | `BaseURL` sub-paths are fixed. The config key is limited to `[A-Za-z0-9_-]`, so `url.PathEscape` changes nothing. |
| pushover, telegram | `BaseURL` override sub-paths are fixed. A normal bot token (`digits:base64url`) is unchanged. |
| slack | Its URL pattern allows nothing that needs escaping. No change. |
| discord | Real webhook URLs need no escaping. No change in practice. |
| webpush | An endpoint with escapes or `! ' ( ) * [ ]` in its path now goes out as the push service issued it. The VAPID `aud` uses scheme and host only. |
| email | Does not use the transport. |

### Could anything delivered today fail?

A client cannot have compensated: every character that needs escaping is doubled however the URL is
written. Only a receiving side built around the wrong form can break:

- a route, proxy rule or resource name made to match the doubled path (or literal `%21`, `%28`);
- a server or WAF that refuses `%2F` or `%2e%2e` (Apache refuses `%2F` by default), where it used to
  see the harmless `%252F`;
- a server that rejects a literal `[` or `]` in a path, where it used to receive `%5B` or `%5D`.
  Writing `%5B` or `%5D` in the URL keeps the old bytes if nothing else in the path needs escaping.

Both are unlikely, but the change is visible on the wire, so it gets a short upgrade note (section
5.4). The `fix:` subject is what appears in the changelog.

### Security

- **Scheme and host** are written from their own fields and do not change. A path starting `%2F` in a
  mixed URL goes out as `//...` in the request target, not as a new authority. It does so today too.
- **Validator against request:** the validator receives the same string as before, and the request now
  carries the encoding `net/url` gives that URL, instead of a different path. In the mixed case the
  bytes differ from the string (`%2F` to `/`), as they do today. A custom validator with path rules
  should check the parsed URL, not the raw string.
- **Encoded dot segments and `%2F`** now reach the server as written, and a server may decode and
  normalise them. This adds no real capability: a literal `/x/../y` is already sent as is, including from a
  Web Push endpoint, which comes from the subscriber's browser and not from host configuration. The
  host is still limited by the `URLValidator`.
- **Provider-supplied values** cannot inject them: pinglet rejects `.`, `..` and reserved characters,
  and the ntfy, apprise and pinglet patterns allow no `.`, `/` or `%` in topics and keys. The telegram
  bot token is concatenated unescaped; it is a configured secret and can already carry `..` or `?`.
- **CR and LF** stay encoded (`%0D%0A`); the request line cannot be injected.
- **Redirects:** `applyRedirectGuard` validates `req.URL.String()`, which is what is sent. A probe with
  a relative 307 confirmed the validator saw the exact request URIs. `sameOrigin` ignores the path.

## 5. Implementation plan

### 5.1 Red: tests in `transport/wrapper_test.go`

Assert the request URI the server receives, not the `url.URL` struct.

```go
func TestWrapperSendEscapesDestinationPathOnce(t *testing.T) {
	var got string
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = r.RequestURI
	}))
	defer server.Close()

	w := newTestWrapper(WithRetryPolicy(RetryPolicy{MaxAttempts: 1}))
	for _, tc := range []struct{ name, path, want string }{ /* rows below */ } {
		t.Run(tc.name, func(t *testing.T) {
			got = ""
			if _, err := w.Send(context.Background(), Request{URL: server.URL + tc.path}); err != nil {
				t.Fatalf("Send: %v", err)
			}
			if got != tc.want {
				t.Errorf("request URI = %q, want %q", got, tc.want)
			}
		})
	}
}
```

| name | path | want | fails today |
|---|---|---|---|
| empty path | (empty) | `/` | no |
| issue example | `/my%20ntfy/topic` | `/my%20ntfy/topic` | yes |
| literal space | `/a b` | `/a%20b` | yes |
| literal non-ASCII | `/é` | `/%C3%A9` | yes |
| lower-case escape | `/%c3%a9` | `/%c3%a9` | yes |
| escaped slash | `/a%2Fb` | `/a%2Fb` | yes |
| escaped question mark and hash | `/a%3Fb%23c` | `/a%3Fb%23c` | yes |
| escaped percent | `/100%25` | `/100%25` | yes |
| encoded dot segment | `/x/%2e%2e/y` | `/x/%2e%2e/y` | yes |
| literal pipe | `/a\|b` | `/a%7Cb` | yes |
| literal sub-delims | `/a!'()*[]` | `/a!'()*[]` | yes |
| unaffected characters | `/a:b@c$&+,;=~` | `/a:b@c$&+,;=~` | no |
| leading double slash | `//x/y` | `//x/y` | no |
| escaped path with query | `/a%20b?x=%2F+y` | `/a%20b?x=%2F+y` | yes |
| mixed, slash is decoded | `/a%2Fb c` | `/a/b%20c` | yes |
| header injection stays encoded | `/a%0D%0Ab` | `/a%0D%0Ab` | yes |

Add one redirect test, `TestWrapperSendValidatesTheRequestedRedirectPath`: the first request to
`/a%2Fb/c%20d/post` gets a 307 with `Location: next%2Fx`. Assert that the server received
`/a%2Fb/c%20d/post` then `/a%2Fb/c%20d/next%2Fx`, and that a recording validator saw exactly
`server.URL` plus each. The server answers 200 from the second request on, so the test ends even
without the redirect cap. Set `WithMaxRedirects(1)`.

### 5.2 Green

The change in section 3. With it applied to a scratch copy, the existing `go test ./...`, and `go vet`
and `staticcheck` on `transport`, pass.

### 5.3 Pinglet

Keep the validation as it is (decision 1), and replace the reason, which becomes false.

- `providers/pinglet/pinglet.go`, `Config.Namespace`: end the second sentence at "rejected"; drop
  "because the transport currently escapes the request path twice".
- `validateNamespace` comment:

```go
// validateNamespace accepts only RFC 3986 unreserved characters
// ([A-Za-z0-9._~-]) and rejects "." and "..", so a namespace is always one
// path segment that is sent as written. This is a conservative rule of this
// package; Pinglet's own rule may differ.
```

- `providers/pinglet/pinglet_test.go`: update the `TestNamespaceRejectsReservedCharacters` comment the
  same way. No assertion changes.
- `docs/providers/pinglet.md`: replace "because the transport ... wrong path" with "so that it is
  always a single path segment sent as written".

### 5.4 Docs

`docs/INTEGRATION.md`, a short section before `### Redirects`:

```markdown
### Destination paths

`transport.Wrapper` sends the percent escapes in a URL path as written, and escapes characters such
as a space or `é`. If a path needs that escaping, the whole path is re-encoded, so `%2F` in it is sent
as `/`; write such a URL fully escaped.

**Upgrading:** releases up to and including v0.6.4 escaped the path a second time (`%20` arrived as
`%2520`, and `(` as `%28`). If a server, proxy rule or `URLValidator` was set up to match that form,
change it to match the URL as configured.
```

No change to `ARCHITECTURE.md`, `SECURITY.md`, `README.md` or `docs/providers/ntfy.md`: none describes
path escaping. `CHANGELOG.md` is generated. Do not edit `docs-site/docs/`; run the strict docs build.

## 6. Commit slicing strategy

| # | Commit | Files | Gate |
|---|---|---|---|
| 1 | `docs: add spec for transport path escaping` | `docs/plans/current_spec.md` | none |
| 2 | `fix(transport): escape destination URL paths only once` (body: `Closes #166`) | `transport/wrapper.go`, `transport/wrapper_test.go`, `providers/pinglet/pinglet.go`, `providers/pinglet/pinglet_test.go`, `docs/providers/pinglet.md`, `docs/INTEGRATION.md` | full Definition of Done, docs strict build |

Commit 2 depends on 1. Tests and fix stay in one commit so each commit passes. The pinglet and docs
edits belong in it because the old wording turns false with the fix. No `!` and no `BREAKING CHANGE`
footer.

Test commands run capped:

```bash
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
```

### Risks

- A receiving side that depends on the doubled form (section 4).
- A host's own `RoundTripper` or `CheckRedirect` that reads `req.URL.Path` now gets the decoded path
  (`%2F` as `/`, `%2e%2e` as `..`), the normal `net/url` meaning. It used to get the escaped form.
- The mixed case still differs from the configured string (section 3).

## 7. Decisions for the maintainer

1. **Relax the pinglet namespace rule here? Recommended: no.** It changes what a provider accepts,
   Pinglet's namespace rule is not recorded here, no user has needed it, and Charon mirrors the current
   rule. Only the stated reason changes.
2. **Mixed paths: accept `net/url` behaviour? Recommended: yes** (section 3). The alternative is about
   15 lines that escape only the illegal bytes of `RawPath`.

## 8. Charon follow-up

**No Charon code change is needed.** Checked read-only on `development` (`958bcb373`); Charon's tests
were not run.

- Charon pins Hermes v0.6.3 and picks this up with a version bump.
- Nothing compensates for the doubling. Its `URLValidator` returns `url.String()`, which agrees with
  the new behaviour, and its `RoundTripper` reads only the scheme.
- `pingletNamespacePattern` mirrors the Hermes rule, which stays.
- Behaviour change for users: saved webhook or Gotify URLs, and ntfy, Apprise or Pinglet server
  sub-paths, that need escaping will now reach the configured path. A release-note line is enough.

## 9. Out of scope, verified

- The transport rejects any `token`, `auth`, `apikey` or `api_key` query key, which also applies to
  Web Push endpoints. A push service that puts `?token=` in its endpoint cannot be used. Windows (WNS,
  used by Edge) endpoints are generally of that form, though that was not confirmed against Microsoft's
  documentation or a real subscription. Worth its own issue.
- A literal space in a query is sent unescaped and the server answers 400, before and after this fix.
  `net/http` does the same with such a URL.

## 10. Acceptance criteria

- [ ] The tests in 5.1 fail before the change (rows marked "yes") and pass after.
- [ ] `go build ./...`, `go vet ./...` and `staticcheck ./...` are clean.
- [ ] `go test ./...` passes, with coverage at least 85% for `transport` and `providers/pinglet`.
- [ ] Doc comments, `docs/providers/pinglet.md` and `docs/INTEGRATION.md` match the behaviour, and the
      strict docs build passes.
- [ ] No exported API change, no new dependency, no `github.com/Wikid82/charon/*` import.
