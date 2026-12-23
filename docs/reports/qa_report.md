# QA / Security Report: publish ntfy notifications as JSON to the server root (#165)

- **Date**: 2026-12-22
- **Scope**: `git diff origin/development..HEAD` on `fix/ntfy-json-publish` (HEAD `602cd81`):
  `providers/ntfy` (code, tests, `register.go`), `docs/providers/ntfy.md` and the spec.
- **Reference**: `docs/plans/current_spec.md`.
- **Verdict: PASS. No blocking findings.** Two LOW findings, neither a release blocker. No code was
  changed by this pass.

The first pass, at `07c0d32`, raised two LOW findings. Both are fixed and verified here:

- A `click` or `icon` over 4096 bytes is now dropped, so a 2 MiB value no longer goes into the URL.
- A configured `message`, `m` or `x-message` parameter is now removed, so it no longer replaces a
  long message.

## 1. Gates

All `go test` and coverage runs were memory-capped (8 GB, no swap) with a test timeout.

| Gate | Result |
|---|---|
| `gofmt -l .` | PASS (empty) |
| `go build ./...`, `go vet ./...`, `staticcheck ./...` | PASS |
| `go test -count=1 ./...`, and with `-race` | PASS |
| `go test -race -count=20 -shuffle=on ./providers/ntfy/` | PASS |
| `scripts/test-coverage.sh` (minimum 85%) | PASS: total 95.6%, `providers/ntfy` 97.1%, lowest package 87.1% |
| Docs-site sync and `zensical build --strict` (scratch copy) | PASS |
| Charon import grep (`*.go`, `go.mod`, `go.sum`) | PASS (no hits) |
| `go.mod` / `go.sum` | Unchanged |
| govulncheck v1.11.0 (source mode) | PASS: no vulnerabilities |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`, git-tracked files) | PASS: no findings |
| Grype 0.124.0 (`dir:.`, `docs-site/.venv` excluded) | PASS: no vulnerabilities |
| gitleaks (the six branch commits) | PASS: no leaks |
| CodeQL 2.27.6, local, `security-and-quality` | PASS: no results |
| Trivy | **Not run**: not installed locally. Check the CI job on the PR |

- **govulncheck** needs `GOROOT` and `PATH` pointed at the downloaded go1.27.5 toolchain
  (`GOTOOLCHAIN=local`); the system `go` is 1.26.8 and it otherwise fails to load packages.
- **CodeQL**: the local database holds `providers/ntfy` and `transport` (36 of 71 Go files), and the
  build log has no Go version error. This does not stand in for CI: check the `autobuild` log on the
  PR run for "requires newer Go version" (see `CLAUDE.md`).

## 2. Review

Probes ran on scratch copies. Live checks used `binwiederhier/ntfy:v2.39.0` containers bound to
`127.0.0.1`, since stopped. Nothing was sent to an external ntfy server.

### Query filtering (`dropIgnoredParams`)

**No bypass found.** Go and ntfy v2.39.0 parse the query with the same `url.ParseQuery` rules, and
ntfy looks names up in lower case only.

- A 40 second fuzz (about 1.4 million runs) against `url.ParseQuery` found no surviving message,
  template or filename parameter, no new or reordered parameter, no removal outside the two rules,
  and a stable result on a second pass.
- Percent-encoded names (`%74emplate`, `%6D`), encoded braces, duplicate keys, empty segments and
  bad escapes behave as ntfy reads them. A segment containing `;` is ignored by ntfy, so keeping or
  removing it changes nothing that is sent.
- The names match those ntfy reads for message, template and filename.
- The filter only removes. It cannot add a parameter or change the scheme, host or path. `?auth=`
  is still rejected.

### Regressions against v0.6.3

The same 1220 sends (61 query strings, ten message shapes, attachments on and off) ran through
v0.6.3 and HEAD. 180 sends that failed before now succeed. These worked before and now fail:

| Case | Assessment |
|---|---|
| `message` is not a string | Deliberate and documented |
| Attachments off, message over 4096 bytes, templating parameters in the URL | LOW-2 |
| Four HTTP 500 responses | ntfy "database table is locked" under the probe's load; not from this change |

URL forms that stop working (`/topic/publish`, a sub-path without its slash) are documented in the
spec and were not part of this matrix.

### URL rewriting, secrets, forwarded fields

- The `URLValidator` receives the URL that is requested. A destination fuzz and targeted cases found
  no request to a different scheme or host. Templated topics outside `[-_A-Za-z0-9]{1,64}` are
  refused before any request.
- No error contained the token, topic, title or URL.
- `email`, `call`, `actions`, `attach`, `delay` and `filename` set by a template are not sent, on
  either path. CR/LF and `&` in titles or tags add no parameter.

### Size limits and retry

- One `Send` makes at most 3 requests with the default policy: 429 and 5xx are retried; 400, 413,
  414 and 431 are not. There is no fallback between the two publish paths.
- A message over 256 KiB is refused locally. Title, tags, `click` and `icon` are now all bounded on
  the plain path. `transport` is unchanged.

**Tests.** Mutants of the new code (each filtered name, both rules, decoding, rejoining, both link
limits) were all detected, as were the earlier mutants of `ntfy.go` at `07c0d32`.

## 3. Findings

No CRITICAL, HIGH or MEDIUM findings.

### LOW-1: a configured `filename` is removed even when it names an external attachment

With `?attach=<url>&filename=report.pdf` (or `a=` and `f=`), v0.6.3 delivered the attachment as
`report.pdf`. HEAD removes the filename, so ntfy names it after the URL path (`dl` in the probe).
The notification still arrives. A filename causes the 500 only without `attach`: the root JSON
publish with both returned 200 and kept the name.

**Remediation**: keep the filename parameters when a non-empty `attach`, `a` or `x-attach` parameter
is present, with a test; or document that the name is lost.

### LOW-2: a URL that used ntfy templating to shorten long messages can now fail

On a server without attachments (ntfy's default), v0.6.3 delivered a message over 4096 bytes when
the URL built a short one, for example `?template=yes&message={{.title}}`,
`message={{trunc 100 .message}}` or `template=grafana`. HEAD removes these, publishes the full
message as plain text and gets 400 `attachments not allowed`. It needs that unusual combination.
(`?template=yes` alone also returned 200 before, but delivered only "triggered".)

**Remediation**: add it to the upgrade notes and release note. A custom template can shorten the
message instead: `{{toJSON (printf "%.1000s" .Message)}}`.

### Accepted risk (already disclosed)

A server URL with a sub-path and no trailing slash, used with a templated `topic`, POSTs the body
and token to the parent path on the same host. It is in the spec, the `Config.URL` comment and the
provider docs, and pinned by a test. It must also appear in the PR's release note (spec 3.6).

### Info

- With templating on, a literal `{{` in `click`, `tags` or `actions` is also removed. v0.6.3 showed
  it unrendered.
- With a configured `attach` URL, ntfy cuts a long message to 4096 bytes. v0.6.3 did the same.
- On the plain path the title, tags, click and icon are in the URL, so validators, proxies and
  access logs can see them. Documented. A templated topic there picks one path segment under the
  server URL (same origin).
- `transport` rejects `?auth=` but not ntfy's longer alias `?authorization=` (not from this change).
- A custom template writing a number outside float64 range (such as `"priority":1e400`) fails the
  send instead of dropping the field.
- `scripts/test-coverage.sh` gates the total, not each package (not from this change).
