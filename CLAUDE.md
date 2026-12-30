# hermes — Claude Code Instructions

Do NOT use worktrees. Bounded work (defined under "Orchestration Model" below) is made directly on
the current working branch. Feature-scale work gets its own branch instead — a regular branch
checked out in this same working directory, never a worktree — created off `development` before
planning begins, named `feat/<slug>` (matching the existing `feat/pinglet-provider` convention),
merged back to `development` via PR once the pipeline below completes.

## Big Picture

A standalone Go module for notification delivery: SSRF-safe outbound HTTP
dispatch with retries, and a per-provider `Sender` interface (Apprise, Notifiarr, Discord, Slack, Gotify,
Pushover, Ntfy, Pinglet, webhook, Telegram, email, webpush, Matrix). Extracted from Charon (`github.com/Wikid82/charon`) so Charon and
future projects can `go get` it instead of re-implementing notification delivery each time.

Long-term direction: a Go equivalent of [Apprise](https://github.com/caronc/apprise) — one common
interface across a large, open-ended catalog of notification services. The catalog is meant to grow:
planned services are tracked in [issue #116](https://github.com/StyxWorks/hermes/issues/116), which
the maintainer adds to over time. Being listed there is not a request to build it. Add a provider
only when the maintainer asks for that one, and add each without changing the existing public API.

Layout: a feature that needs third-party libraries is a nested Go module with its own `go.mod`, so
only its users pull them in. `providers/matrix/e2ee` (Matrix encryption) is the one so far. `./...`
at the root does not reach it; `scripts/test-coverage.sh` tests every module.

## Non-negotiable design rule

**This module must never import anything from `github.com/Wikid82/charon/*`.** It has no GORM, no
database, no HTTP framework, no Charon config/env assumptions. Every point where the module needs
something environment-specific (an HTTP client, a URL validator, an SMTP sender, a template) is a
constructor-injected interface (`ClientFactory`, `URLValidator`, `Mailer`, `TemplateRenderer`, ...),
supplied by the host application. If you find yourself wanting to reach for a Charon package,
that's a sign the seam is wrong — stop and reconsider the interface instead.

## Workflow

- **Run**: `go run ./...` (library — no `main` package at the root; use `go build ./...` /
  `go vet ./...` to verify).
- **Test**: `go test ./...` from repo root. TDD: write the failing test first, then the
  implementation (Red/Green).
- **Coverage**: minimum 85% per package, enforced by `scripts/test-coverage.sh` (mirrors the
  intent of Charon's gate, scaled to this repo — create this script during scaffolding if it
  doesn't exist yet).
- **Lint**: `go vet ./...` and `staticcheck ./...` must be clean before a commit is considered done.
- **JSON/exported API**: keep the public surface (`notify.Message`, `notify.Sender`,
  `transport.Wrapper`, `providers/*`) intentionally small and documented with doc comments — this
  is a library other repos import, so breaking exported signatures is a breaking change for every
  consumer, not just Charon.

## Definition of Done (per commit)

1. `go build ./...` succeeds.
2. `go vet ./...` and `staticcheck ./...` clean.
3. `go test ./...` passes, coverage ≥ 85% for the package(s) touched.
4. New/changed exported identifiers have doc comments.
5. No import of `github.com/Wikid82/charon/*` anywhere in the module (grep to confirm if unsure).
6. A new provider ships with `providers/<name>/example_test.go` in the same commit: at least one
   `Example` function in package `<name>_test`, shown on pkg.go.dev. Examples never touch the
   network (one that would send has no `// Output:` comment, so it is compiled but not run) and
   use obviously fake credentials.

## What this repo deliberately does NOT have

Scaled down from Charon's much larger surface because none of it applies to a small,
Go library with a single maintainer:

- No GORM security scans — no SQL, no web-facing surface of its own.
- No Playwright / E2E — no frontend, no UI. The agent roster below has no `frontend-dev` or
  `playwright-dev` equivalent for the same reason.
- No Docker build — this ships as a Go module via `go get`, not a binary or image. The `devops`
  agent below does not manage containers.

## Orchestration Model

Mirrors Charon's orchestration model, scaled to this repo's surface. There is no separate
"management" wrapper agent — **the main Claude Code session IS the orchestrator.** It delegates
directly to the specialized agents below, reviews their output, and enforces the Definition of
Done, rather than bouncing through an intermediate agent that does the same thing one hop removed.

The orchestrating session is not banned from reading source (`.go`) directly — read whatever's
needed for scoping, verification, or a bounded fix. What still always gets delegated is
implementation: never hand-edit library code yourself.

- **Bounded work** (a well-scoped fix, chore, or CI/docs change to an existing flow — no written
  spec needed): read what you need, then dispatch straight to the one specialist agent that owns
  it (`go-dev`, `devops`, `docs-writer`) with a self-contained prompt. No planning-agent detour
  required.
- **Feature-scale work** (a new exported API, a change to an existing provider's contract, or
  anything that changes the public surface): run the full pipeline —
  1. Create the feature branch described above, off `development`, before any planning work
     starts. Delegate to `planning` to research and write `docs/plans/current_spec.md` (with a
     Commit Slicing Strategy), and commit that spec as the first commit **on the feature branch**
     — never directly on `development` — so the plan travels with the implementation it describes,
     in the same branch and PR.
  2. Delegate to `supervisor` to review the plan; iterate with `planning` until approved.
  3. Present the plan to the user and get explicit approval before implementation begins.
  4. Delegate implementation commit-by-commit to `go-dev` (and `devops` for CI/release-adjacent
     commits); each commit must pass its own validation gate before the next starts.
  5. Delegate to `supervisor` again to review the implementation against the plan — the
     no-Charon-import rule and any public-API change are blocking findings, not suggestions.
  6. Delegate to `qa-security` last — after every other change has landed — to run the lint/
     coverage/security gates and write `docs/reports/qa_report.md`. Loop back to step 1 if it finds
     blocking issues.
  7. Delegate to `docs-writer` for README/INTEGRATION.md/doc-comment updates, then summarize the
     work and provide the final conventional-commit message.

**Team roster** (`.claude/agents/`):

- **planning** — Principal Architect; writes `docs/plans/current_spec.md`.
- **supervisor** — Code Review Lead; reviews plans and implementations (read-only). Treats a
  `github.com/Wikid82/charon/*` import and any undisclosed exported-API break as blocking.
- **go-dev** — Senior Go Engineer; implements providers, transport/retry logic, and factory wiring
  (strict TDD, Red/Green).
- **qa-security** — QA & Security Engineer; lint/coverage gates, SSRF/URL-validation and
  retry-behavior review, writes `docs/reports/qa_report.md`. Always runs last.
- **devops** — CI/CD specialist for the GitHub Actions workflows, GoReleaser, and Renovate — no
  Docker, no deployable artifact.
- **docs-writer** — Technical writer for `README.md`, `docs/INTEGRATION.md`, and doc comments,
  aimed at the Go engineer integrating this module — not an end-user audience.

**Rules carried over from Charon's pipeline:**
- When multiple implementation options exist, prefer the long-term fix over a quick patch.
- Parallelize independent delegations freely, but never dispatch a second implementation pass onto
  files a previous delegation's `qa-security` review is still validating — let one delegation,
  including its QA, fully land before starting the next one on the same files.
- Every subagent prompt that involves running commands must explicitly instruct it to run them in
  the foreground/blocking (see "Execution Discipline" below) — state it in the dispatch prompt
  itself, don't assume the subagent already knows.

## Execution Discipline: Foreground-Only Commands (MANDATORY)

**All agents — the orchestrating session and every subagent — MUST run commands in the foreground
and block until they complete.** Never background a long-running command (`run_in_background:
true`, `&`, `nohup`, or any detached/async invocation) and end your turn to "check back later" or
"wait for the notification."

**Why:** Backgrounding a command and pausing your turn to wait for it does not reliably resume
you. Ending a turn on that assumption leaves whoever dispatched the work waiting on a result that
never arrives on its own.

**Rule:**
- Run `go build`, `go vet`, `staticcheck`, `go test`, `scripts/test-coverage.sh`, and integration
  tests as blocking, foreground calls with a generous timeout.
- If a command genuinely needs longer than a single call's timeout, re-issue a blocking wait within
  your own turn until you have a real result. Do not end your turn assuming something else will
  wake you back up.
- If a call auto-backgrounds anyway (the tool's own timeout forces this): that is NOT permission to
  end your turn and wait for a notification. Immediately re-attach to it in the same turn until you
  have a real result.
- Never report a task as "running, will report when it lands" and then go idle.

## Execution Discipline: Memory-Capped Test Runs (MANDATORY)

**Every command that runs test binaries** (`go test`, `go run`, `scripts/test-coverage.sh`), by the
orchestrating session or any subagent, MUST run inside a memory-capped scope with a test timeout:

```bash
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 go test -timeout 60s ./...
systemd-run --user --scope -q -p MemoryMax=8G -p MemorySwapMax=0 bash scripts/test-coverage.sh
```

**Why:** on 2026-12-21 a mutation test disabled the check that stopped a redirect, a test stub
redirected forever, and `transport.test` grew to about 51 GB. The system's OOM protection then killed the
maintainer's editors and other apps.

**Rules:**
- **Mutation testing** (deliberately breaking code to see that a test fails) is done only on a
  scratch copy, always capped. Removing a bound (redirect cap, retry limit, size limit, timeout) is
  the dangerous case: never run it uncapped.
- A test that exercises a bound must end on its own when the bound is missing, for example a fake
  server that stops redirecting after 50 requests.
- If `systemd-run --user` is unavailable, do not run uncapped: report it and stop.
- State this rule in every dispatch prompt that involves running tests.
- Every directory with tests has a `TestMain` that calls `testguard.Run(m)`. New providers add it
  with their first test. `testguard_coverage_test.go` fails when one is missing.
- Never raise or remove the `testguard` limit to get a test passing. Find out what is using the
  memory and report it.
- Every stub or fake server that can repeat (redirects, retries, pagination) stops on its own.
- Inputs that expand (templates, repeats, random or fuzz cases) are bounded in the test itself.
- Temporary probe, comparison and mutation tests follow the same rules.
- `Terminated` or exit 143 from a capped scope likely means the memory cap was hit. Check
  `journalctl -k` before retrying.

`testguard` (`internal/testguard`, 1 GiB per test binary) is an extra layer, not a replacement for
the `systemd-run` cap: it does not cover `go run` programs or scratch modules, it counts Go memory
only (a `-race` process can be about 3 times larger), it samples every 50 ms, and the limit is per
binary, so several can run at once.

## CI / Release

- CI (`.github/workflows/ci.yml`): `go build`, `go vet`, `staticcheck`, `go test` + coverage gate,
  on every push/PR. Nothing heavier in this workflow; scanners live in their own.
- Security scan (`.github/workflows/security-scan.yml`, CI only): govulncheck blocks on called
  vulnerabilities, Semgrep on ERROR, Grype and Trivy (`fs`) on High/Critical; all upload SARIF.
  The `comment` job posts one sticky PR comment listing the blocking findings and any scanner that
  produced no usable report (`scripts/security/render-scan-comment.sh`, `post-scan-comment.sh`; tests
  in `test-scan-comment.sh`). It is the only job with `pull-requests: write`, and it runs the base
  branch's scripts, never the PR's.
  Every known finding is listed in `SECURITY.md`. Suppress only findings with no available fix, in
  `.grype.yaml` / `.trivyignore.yaml`, with a reason and review date. Scanner pins are bumped by
  Renovate as `chore:`.
- CodeQL (`.github/workflows/codeql.yml`): `go` only — this repo has no JS/TS source, so don't
  re-add `javascript-typescript` to the matrix. Go setup points at the root `go.mod`/`go.sum`
  (unlike Charon, there is no `backend/` subdirectory here). Findings gate logic lives in
  `scripts/security/codeql-findings-gate.sh`; documented exceptions go in
  `.github/codeql/codeql-suppressions.yml`.
  **Known gap (as of 2026-08-21):** CodeQL's bundled Go extractor trails the `go 1.27.0` directive
  in `go.mod`, so extraction fails for every file and the scan finds nothing real — the job still
  goes green because "0 findings" and "extraction failed" look identical unless you check for it.
  The job summary now carries a permanent note pointing at the `autobuild` step's log (grep for
  `requires newer Go version`) as the way to confirm real coverage for a given run — don't trust
  the pass/fail color alone until GitHub ships a CodeQL bundle whose Go extractor supports 1.27.
- Docs site (`docs-site/`): Zensical (Python, docs tooling only — the Go module has no Python
  dependency). Never hand-edit `docs-site/docs/` (generated by `docs-site/scripts/sync-docs.sh`);
  edit the repo-root `README.md`, `docs/INTEGRATION.md`, or `ARCHITECTURE.md` instead. Verify with
  `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)`. Deployed by
  `.github/workflows/docs.yml`; the Zensical pin is CI-only tooling, so Renovate bumps it as `chore:`.
- Release: GoReleaser (`.goreleaser.yaml`), tag-triggered, changelog + GitHub release only — no
  binary/archive/Docker artifacts (this is a library, not a deployable).
- Versioning: semver tags (`vX.Y.Z`), driven by Conventional Commits (`feat:`, `fix:`, `chore:`,
  `refactor:`, `docs:` — same convention as Charon, for the maintainer's own consistency).

## Commit Conventions

Same as Charon: `feat:`, `fix:`, `chore:`, `refactor:`, `docs:` prefixes. One logical change per
commit; each commit should build and pass tests on its own (bisectable).

Dependency bumps use `fix(deps):` (Renovate emits this automatically —
`.github/renovate.json` → `semanticCommitType: deps`). `fix(deps):` is a release-triggering
prefix for release-please, so a bumped transitive dep cuts a patch release and reaches
downstream consumers — that's the intent. Only `feat:`, `fix:`, `perf:`, and breaking changes trigger a
release; `chore:` / `ci:` / `deps:` / `docs:` do not.

## Git and Commit Guidelines

- Do not append boilerplate text, disclaimers, or watermarks such as
  "Claude Code helped produce this change." to commit messages, pull
  request descriptions, or summaries.
- Keep pull request summaries strictly focused on the changes introduced.

### Attribution (no session links)

It's fine to note that a commit or PR was produced with Claude Code — do not go out of your way
to hide that. But **do not include a Claude session ID or `claude.ai/code/session_...` link** in
commit messages, PR descriptions, code comments, or issue/PR comments in this repo. That link
resolves to the maintainer's personal Claude account, which is not information this repo's commit
history or public GitHub artifacts should carry. This applies regardless of any default
attribution template a session's tooling may otherwise append — for this repo, drop the session
link line specifically; a plain `Co-Authored-By: Claude <noreply@anthropic.com>` (no session URL)
is acceptable if attribution is desired at all.

## Source of Truth for Scope

`docs/plans/notifications_extraction_spec.md` in the Charon repo (`/projects/Charon`) is the
design brief this module was extracted from — provider inventory, public API shapes, DI seam
design, and commit slicing all originate there. Consult it for the "why" behind this repo's
structure rather than re-deriving decisions already made.
