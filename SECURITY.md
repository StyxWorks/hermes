# Security Policy

## Supported Versions

Hermes is pre-1.0. Security fixes are released for the latest minor line only.

| Version        | Supported |
| -------------- | --------- |
| Latest 0.x     | Yes       |
| Older 0.x      | No        |

## Reporting a Vulnerability

Report vulnerabilities privately through
[GitHub private vulnerability reporting](https://github.com/styxworks/hermes/security/advisories/new).
Please do not open a public issue, pull request or discussion for a suspected vulnerability.

Include a description, reproduction steps, an impact assessment and, where possible, a
non-destructive proof of concept. Do not include real tokens, webhook URLs or keys.

- We will acknowledge your report within **48 hours**.
- We will provide a remediation timeline within **7 days**.
- Please allow **90 days** from the initial report before public disclosure.
- Reporters are credited in release notes, with their consent.
- We do not pursue legal action against good-faith security researchers.

## Scope

Hermes is a library: the host application supplies configuration, stores credentials and decides
where notifications go. Areas of particular interest:

**Outbound dispatch (`transport.Wrapper`)**

- The destination URL, and each redirect target, goes through a `URLValidator`. URLs with
  userinfo, fragments, or `token`, `auth`, `apikey` or `api_key` query parameters are rejected.
- Only `307` and `308` redirects are followed, and only within the original origin: the same host
  name, with the same scheme and port, or an upgrade from `http` to `https` on the default ports.
  A later redirect never goes back from `https` to `http`.
  Any final `3xx` status is reported as an error.
  A client with a nil `CheckRedirect` stops after 10 redirects; a `CheckRedirect` you supply sets
  its own limit. The client returned by your `ClientFactory` is not modified.
- The built-in `DefaultURLValidator` requires HTTPS unless plain HTTP is explicitly allowed, and
  rejects private (RFC 1918 and IPv6 unique local), loopback, link-local, multicast, unspecified,
  `0.0.0.0/8` and `240.0.0.0/4` addresses, the cloud platform addresses `100.100.100.200`,
  `192.0.0.192` and `168.63.129.16`, and the NAT64 local-use prefix `64:ff9b:1::/48`, whether given
  literally or returned by DNS. NAT64 (`64:ff9b::/96`) and 6to4 (`2002::/16`) addresses are judged
  by the IPv4 address they carry. It is not a list of every special-purpose range.
- The rest of `100.64.0.0/10` is deliberately allowed, because Tailscale hosts self-hosted servers
  there. Also not recognized: an operator's own NAT64 prefix and other forms that carry an IPv4
  address, such as IPv4-compatible `::/96` and Teredo `2001::/32`. On a network whose DNS64 uses
  `64:ff9b:1::/48`, every IPv4-only host is rejected, so such hosts need their own
  `WithURLValidator`.
- It does **not** re-check the address at connection time, so it does not stop DNS rebinding, and
  the default `*http.Client` adds no SSRF hardening. Hosts that accept untrusted destinations
  should supply their own `WithClientFactory` and `WithURLValidator`.
- A host that replaces either of those owns the SSRF policy it supplies.

**Guarded dialer (`transport.NewDialer`)**

- It checks each resolved address just before connecting, with the address rules of
  `DefaultURLValidator` above, so a changed DNS answer cannot get past it. It dials TCP and UDP
  only. Unspecified and multicast addresses are always refused; loopback is refused unless an allowed
  prefix covers it.
- An allowed prefix exposes **every port** of every address in it, link-local and cloud metadata
  addresses included.
- `100.64.0.0/10` is treated as public, except `100.100.100.200`: no prefix is needed to reach the
  rest of it.
- It protects only connections made through it: the default `Wrapper` does not use it. In an
  `http.Transport` with a proxy, only the proxy's address is checked.
- Replacing or clearing its `ControlContext` removes the check.

**MQTT (`providers/mqtt`, a separate module)**

- It connects only through the host's `Dialer`, which is the whole network policy: the module checks
  no address, and the `Wrapper`, `URLValidator` and `ClientFactory` do not apply. A custom dialer
  is not checked at all: it must itself refuse private addresses and stop DNS rebinding.
  `transport.NewDialer` does both.
- Plaintext `mqtt` and `ws` are refused unless the host sets `AllowPlaintext`, which sends the
  password and message in clear text. TLS is 1.2 or later, always verified.
- Reads from the broker are bounded: fixed four-byte replies, and over WebSocket at most 8 KiB of
  handshake response, 64 KiB after it, 4 KiB a message and 32 messages. Redirects are not followed.
- Errors do not quote settings or anything the broker sent, except that template errors can quote a
  custom template.
- It has not been tried against a real broker.

**Custom request headers (`transport.Request.CustomHeaders`, webhook `headers`)**

- `Request.Headers` stays limited to an allowlist. `CustomHeaders` is for names that a host's user
  chooses, and is not limited to it.
- Names must be HTTP tokens. Framing and routing names (such as `Host` and `Content-Length`),
  hop-by-hop names (including `Proxy-Authorization`), `Expect`, `Accept-Encoding` and
  `Content-Encoding` are rejected. Values with control characters other than tab are rejected. At
  most 32 headers and 8 KiB are accepted. A bad header means nothing is sent, and the error does not
  quote it.
- Known cloud metadata header names are rejected too. This is partial defence in depth only: URL
  validation and dial-time address checks are the control, and an allowed header such as
  `Authorization` can still be what a metadata service asks for.
- Method override names such as `X-HTTP-Method-Override` are allowed.
- The headers reach only the origin of the destination, by the redirect rules above. A
  `ClientFactory` transport that follows redirects itself is outside this guarantee. With plain HTTP
  allowed, they can travel in clear text.
- Every value except those of `Content-Type`, `Accept` and `User-Agent` is redacted as a secret, within the
  limits below.

**Guarded HTTP client (`transport.Wrapper.HTTPClient`)**

- The client is bound to the origin of its base URL. A request outside it is refused before the
  `URLValidator` is asked. Each request and redirect target goes through the validator and is sent to
  the URL the validator returns. Redirects follow the rules above.
- Headers that could change how a request is framed or routed are removed. Cookies are dropped when
  the destination origin or `Host` differs from the request's.
- Request and response bodies are capped. There are no retries, no header allowlist and no error
  sanitising: its errors can quote URLs.
- The checks live in the returned client's `Transport` and `CheckRedirect`. Replacing them removes
  the checks. DNS rebinding is not stopped here either.

**Matrix end-to-end encryption**

- Matrix messages are not end-to-end encrypted unless `matrix.Config.Encrypt` is set and the host
  supplies an `Encryptor`. An experimental one ships as a separate Go module,
  [`providers/matrix/e2ee`](providers/matrix/e2ee/README.md).
- With `Encrypt` set, the provider never falls back to plain text, and sends only an
  `m.room.encrypted` event whose content has the expected fields. It cannot verify that the
  ciphertext is really encrypted or who can read it: that is the encryptor's job.
- The encryptor receives the access token and the plain content. The homeserver URL it receives has
  not been through the `URLValidator`; it must reach it only through a guard such as `HTTPClient`.
- The `e2ee` module reaches the homeserver only through `HTTPClient`, and never persists Olm or
  Megolm sessions. The host supplies the recovery key to `Setup` (not stored), the `PickleKey` that
  seals the state, and the storage.
- It trusts the first cross-signing identity it sees for a user, and without `AllowedUsers` gives the
  key to any member the homeserver lists. Room members can exhaust limits that stop sends. See
  [what it does not protect against](providers/matrix/e2ee/README.md#what-it-does-not-protect-against)
  and its [limits](providers/matrix/e2ee/README.md#limits).
- A way to make the provider send plain text with `Encrypt` set, or to make the module give a key to
  a device that it documents as excluded, is in scope.

**Credentials in providers**

- Provider credentials are supplied by the host in each `Config`; Hermes has no storage of its own.
- Some provider APIs put the secret in the URL (Discord and Slack webhook URLs, the Telegram bot
  token and the Notifiarr API key in the path) or in the request body (Pushover). Notifiarr's
  `BaseURL` override receives that key. Gotify, ntfy, Pinglet, Trigv and
  Matrix send their token in a request header (Pinglet's and Trigv's keys and Matrix's access token
  go in `Authorization: Bearer`, so they never appear in the URL); Web Push sends a signed VAPID
  token, not the private key. Apprise sends its optional HTTP Basic Auth
  credentials (`BasicAuthUser`/`BasicAuthPassword`) as an `Authorization: Basic` header when
  configured, never in the URL or body. Zulip sends `BotEmail` and `APIKey` in an
  `Authorization: Basic` header to `BaseURL` (never in the URL or request body), so `BaseURL`
  receives the credentials and should be HTTPS and trusted; `APIKey` is also passed in
  `Request.Secrets` for redaction alongside the `Authorization` and form-body filters described
  below. Twilio sends `AccountSID` (or `APIKeySID` when set) and `AuthToken` (or the matching API
  Key Secret) in an `Authorization: Basic` header to `BaseURL`, and places `AccountSID` in the
  request URL path (`/2010-04-01/Accounts/{AccountSID}/Messages.json`), so `BaseURL` receives the
  credentials and should be HTTPS and trusted; `AuthToken` is also passed in `Request.Secrets` for
  redaction alongside the URL-path, `Authorization`, and form-body filters described below (the
  form-body filter covers E.164 `To`/`From`, `MessagingServiceSID`, and `Body` words of 8 or more
  characters). The webhook provider's `headers` setting can carry any
  credential in a header. Treat provider configuration as secret.
- When a request fails in transit, `transport.Wrapper` returns a generic reason instead of the
  underlying error, which could contain the destination URL. `Send` never returns the underlying
  error from reading a response body either: it goes by the status, or, for a status of 300 or
  more, reports the cancellation if `ctx` ended. Error responses from a provider may include a short
  excerpt of the provider's own error message. It is left out when the whole message holds a value
  of `transport.Request.Secrets`, in which each HTTP provider names its secrets and the secret parts
  of its URLs, or a secret value of `Request.CustomHeaders`, or when the excerpt shares 8 or more
  consecutive characters with a secret found in the request (a URL path segment, query value or
  userinfo, a custom header value, an `Authorization` or `X-Gotify-Key` value, a word of a string
  in a JSON body, or a value of a form body). Both comparisons read the text as written,
  percent-decoded, and with `+` read as a space. The doc comment of `transport.Wrapper.Send` has the
  exact rules.
- A body is read as a form when the `Content-Type` sent is
  `application/x-www-form-urlencoded`. Each value counts as sent and by its decoded words (in a JSON
  object or array, the words of its strings); field names do not count.
- Webhook templates should always insert values with `toJSON`: anything else lets message data change
  the payload's structure, including the fields of a
  [form body](docs/providers/webhook.md#form-bodies). `{{toJSON .Data}}` as the whole template lets
  the data choose the field names.

`providers/email` does not use `transport.Wrapper`: SMTP delivery is the host's `Mailer`. Neither
does `providers/mqtt`, which sends the user name and password in its `CONNECT` packet.

**Limits of secret redaction.** Do not treat errors as guaranteed free of secrets:

- Errors from your `Mailer`, `TemplateRenderer` and `Encryptor` are wrapped unchanged.
- A secret you write into `custom_template` can appear in an error about the template or the payload
  it renders. This includes a form field such as `token=...`; use a header where the endpoint allows.
- In a body, only parts of at least 8 characters are matched. A body that is neither JSON nor sent
  with the form `Content-Type` is not read.
- For a word of a form body, the only JSON-escaped spelling matched is the one Go's `encoding/json`
  writes. A server that escapes it another way can get it into the excerpt.
- A raw form value is matched as sent, so an otherwise harmless excerpt can be withheld: for example
  when it repeats a key or a nested number of a JSON-text field, or part of a JSON body sent with a
  form `Content-Type`.
- `Wrapper.HTTPClient` errors can quote URLs.
- A secret shorter than 8 characters that a server echoes directly against other letters or digits is
  shown.
- A part of a URL is not matched as a secret if it is a common route or option word (such as `api`,
  `webhook`, `send`, `yes` or `v1`), or if it is in the host name (Apprise URLs excepted).
- A secret in a value the provider does not treat as one, such as a key in the query of a Gotify
  `BaseURL`, is covered only by the 8-character rule.
- A server that transforms a secret before echoing it (HTML entities, a split value, up to 7
  characters of a longer secret) can still get it into the excerpt.
- A part shorter than 8 characters inside a structured header value is matched on its own only in
  these forms, listed in the `Send` doc comment: the credential after the scheme of `Authorization`
  (for `Basic`, also the decoded string, user name and password), each value in `Cookie` (also without
  surrounding quotes), the second word of a two-word value, and the percent-decoded form of each.
  Only one level is extracted. Other parts can be shown if a server echoes them alone: `abc12` from
  `Authorization: Token token=abc12`, `q7Zq7` from `Authorization: Token token="q7Zq7"`, `abc` from
  `X-Auth: Token abc def`, or `quoted1` from `X-Api-Key: "quoted1"`.

## Known vulnerabilities

**None known as of 2026-12-05.** govulncheck 1.10.0, Grype 0.122.1, Trivy 0.76.2 and Semgrep
1.188.0 reported no findings at any severity, and nothing is suppressed.

| ID (CVE/GHSA) | Package | Version | Severity | Fix status | Ships to consumers | Suppressed | Reason | Review by |
| ------------- | ------- | ------- | -------- | ---------- | ------------------ | ---------- | ------ | --------- |

This list is maintained by hand and reflects the date above. Newer results appear in each run of the
[Security Scan workflow](https://github.com/styxworks/hermes/actions/workflows/security-scan.yml).

Limits of that result:

- "Ships to consumers" matters because the root module's packages import no third-party modules.
  The requirements in its `go.mod` come from the development-only `lefthook` tool directive. They are
  not compiled into your build, although scanners that read the module graph may still list them.
- The separate `providers/matrix/e2ee` module does compile third-party modules (mautrix and its
  dependencies) into a host that uses it. The dated result above predates it. On 2026-12-24
  govulncheck 1.11.0 and Grype 0.124.0 reported no vulnerabilities with it included, and Semgrep no
  findings; Trivy was not run.
- The separate `providers/mqtt` module compiles `github.com/coder/websocket` into a host that uses
  it. The dated result above predates it.
- The documentation site's Python requirements pin only the direct dependency, so its transitive
  dependencies are not covered.

### How findings are listed and suppressed

1. Every known finding gets a row above, at every severity, whether or not it blocks CI. "Ships to
   consumers" is checked per finding (for Go modules, with `go list -deps ./...` in each module).
2. If a fix exists, the dependency is upgraded. It is not suppressed.
3. A Critical or High finding with no available fix may be suppressed in
   [`.grype.yaml`](.grype.yaml) and/or [`.trivyignore.yaml`](.trivyignore.yaml), with a reason and a
   review date. Once that date passes, CI fails until the entry is renewed or removed.
4. CI fails if a suppressed ID has no row in this section.
5. Rows and suppressions are removed once a fixed version is in use.

## Security Scanning

| Scanner | What it checks | Fails the build on |
| ------- | -------------- | ------------------ |
| [govulncheck](https://go.dev/doc/security/vuln/) | Known Go vulnerabilities, including the standard library | Vulnerabilities the code calls |
| Semgrep (`p/golang`, `p/secrets`) | Static analysis and committed secrets | ERROR (high) severity |
| Grype | Known vulnerabilities in dependencies | High and Critical |
| Trivy (filesystem mode) | Known vulnerabilities in dependencies, and secrets | High and Critical |
| CodeQL | Static analysis of Go code | Any unsuppressed result |

The first four run in `.github/workflows/security-scan.yml` on pushes and pull requests to `main`
and `development`, weekly, and on demand. Their results, including lower severities, are uploaded to
GitHub code scanning. A scanner that errors fails its job.

### Scanner integrity

Every scanner version is pinned. Where a signature is checked, a failure fails the job before the
scanner runs.

| Scanner | Delivered as | Signature checked in CI |
| ------- | ------------ | ----------------------- |
| Trivy | Image pinned by digest | Yes. `cosign verify` on the image, requiring the certificate identity of Trivy's release workflow at the matching tag, issued by GitHub Actions. |
| Grype | Release tarball at a pinned version | Yes. `cosign verify-blob` on Anchore's checksums file, requiring the identity of Grype's release workflow on `main`, issued by GitHub Actions; the tarball must then match its SHA-256 in that file. |
| Semgrep | Image pinned by digest | No. No cosign signature is published for the image. |
| govulncheck | Go module at a pinned version | No cosign signature check. Installed with `go install`, which verifies modules against the Go checksum database by default. |

CodeQL runs separately. Its Go extractor can lag behind the Go version in `go.mod`, in which case a
passing run has not analysed the code. It does not count as covering `providers/matrix/e2ee` or
`providers/mqtt` until a run's log shows that module analysed.
