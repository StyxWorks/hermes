# QA / Security Report: form-encoded bodies for the webhook provider (issue #234, HTTP/Form)

- **Date**: 2026-12-29
- **Scope**: `feat/webhook-custom-headers..fc8afc9` on `feat/webhook-form` (5 commits), against
  `docs/plans/current_spec.md`.
- **Verdict: PASS. No blocking findings.** No Critical, High or Medium findings, one Low. Commit 3
  of the plan (user docs and `SECURITY.md`) is still to be written and should land in the same PR.

## 1. Gates

Test runs were capped (`MemoryMax=8G`, `MemorySwapMax=0`, test timeout).

| Check | Result |
|---|---|
| `go build`, `go vet`, `staticcheck` (root and `providers/matrix/e2ee`), `gofmt -l` | clean |
| `go test -count=1 ./...` | pass |
| `go test -race` on `transport`, `providers/webhook`, `providers/all` | pass |
| `scripts/test-coverage.sh` | pass, every package at least 85% (root 95.1%, e2ee 95.7%) |
| Coverage of touched packages | `transport` 98.6%, `providers/webhook` 91.8%, `providers/all` has no statements |
| govulncheck v1.11.0 (root and e2ee) | no vulnerabilities |
| Semgrep 1.190.0 (`p/golang`, `p/secrets`) and gate | 0 findings |
| Grype 0.124.0 and gate | no blocking findings |
| Trivy 0.52.2 (`fs`, vuln and secret, High and Critical) | exit 0, limited (see section 5) |
| gitleaks on the 5 commits | 2 hits, both fake fixtures (INFO-2) |
| `github.com/Wikid82/charon` in Go files, `go.mod`, `go.sum` | zero hits |

## 2. Security review

Probes ran on a scratch clone, capped, against stubs that end on their own.

- **Secret leakage:** tokens in form bodies, top-level, nested and in arrays, were withheld when
  echoed literally, query-encoded, path-encoded, in lower-case hex, as the whole body or as the
  field text. One gap: LOW-1. The new form errors are fixed strings and quote no input. Echo tests
  in `providers/all` now cover the webhook in form mode.
- **Field injection:** names and values are encoded by `url.Values.Encode`. Message text holding
  `&`, `=` or JSON quotes added no field in the `minimal` or `detailed` templates. A custom
  template that inserts values without `toJSON` can still have fields added or overridden, as in
  JSON mode (INFO-3).
- **Content-Type:** form mode rejects a header naming another type, so a form body cannot be sent
  with redaction switched off through `providers/webhook`. The provider and `transport` agree on
  what counts as the form type.
- **Size limits:** the 1 MiB render bound and the 256 KiB request limit are unchanged, and the
  latter applies to the encoded body. The added redaction work took under 200 ms for bodies of 132
  and 240 KB with a long error reply.
- **PUT and retries:** `transport/retry.go` is unchanged. A retried `PUT` resends the same form
  bytes (`TestFormPUTResendsTheSameBody`). The body is built once, before `Send`.
- **SSRF:** `transport/validate_default.go`, the redirect guard and the header rules are unchanged.
  Form mode changes only the body and `Content-Type`.
- **JSON mode:** bytes and headers are unchanged. The `+` reading can only withhold more excerpts.
- **Examples:** `Example_form` is compiled only and uses a fake URL.

## 3. Findings

| # | Severity | Finding | Remediation |
|---|---|---|---|
| LOW-1 | LOW | In form mode, a **top-level** string value echoed in JSON-escaped form can appear in the error, while the same value nested in an object is withheld. Reproduced with `{"token":"pa\"ss\"wo\"rd\"1"}` and an error message holding `pa\"ss\"wo\"rd\"1`. It needs a secret with `"`, `\`, `&`, `<`, `>` or a control character, and a server that re-encodes it inside its message. JSON mode already behaves this way, the plan asks for the escaped form only for nested values, and `Send` documents transformed echoes as a limit | In `addFormValues` (`transport/hint_filter.go`), add each word's `json.Marshal` form in the `default` branch too, with a test; or state the limit in the `SECURITY.md` text of commit 3 |
| INFO-1 | INFO (docs) | `docs/providers/webhook.md`, `README.md`, `docs/INTEGRATION.md`, `SECURITY.md` and `ARCHITECTURE.md` do not yet describe `body_format` | Write commit 3 before merge |
| INFO-2 | INFO | gitleaks `generic-api-key` flags `transport/form_hint_test.go` lines 66 and 102 (commit `bb9efdd`). The values are invented test data. No workflow or hook here runs gitleaks | None needed |
| INFO-3 | INFO (docs) | Without `toJSON`, message text can add or override form fields, and `{{toJSON .Data}}` as the whole template lets message data choose field names | Say so in `docs/providers/webhook.md`, as the plan already lists |

LOW-1 was fixed after this report: top-level words are now also collected as `json.Marshal` writes them.

## 4. Not repeated

The supervisor's mutation run was not repeated, as instructed. Its findings are addressed by
`fc8afc9`, which has tests.

## 5. Not covered

- **CodeQL was not run.** Its Go extractor has trailed this module's `go` directive (see
  `CLAUDE.md`). A green run counts only after the `autobuild` log is checked for
  `requires newer Go version`.
- **Trivy:** the local version is older than the CI pin and reported no language files scanned, so
  its pass says nothing about Go dependencies. govulncheck and Grype cover them.
- **`scripts/security/check-suppressions.sh`** was not run. The branch does not change the ignore
  files.
- The docs site build (no docs changes yet), GitHub Actions on this branch, cloud scanners and live
  endpoints.
