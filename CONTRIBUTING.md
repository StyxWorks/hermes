# Contributing to Hermes

Hermes is a small Go library that other projects import, so the public API is kept small and changes
to it are made deliberately.

## Before you start

- **Bugs and features:** open an issue using one of the templates.
- **New providers:** planned services are tracked in
  [issue #116](https://github.com/StyxWorks/hermes/issues/116). Comment there, or open an issue for a
  service that is not listed, and wait for it to be discussed before writing code. A pull request for
  an undiscussed provider may be declined.
- **Exported API changes:** raise them in an issue first. Changing an exported signature breaks every
  consumer.
- **Security vulnerabilities:** do not open an issue or pull request. Follow
  [SECURITY.md](./SECURITY.md).

Never paste real webhook URLs, tokens, API keys or passwords into an issue, pull request, commit or
test. Replace them with obvious placeholders.

## Pull requests

Target the **`development`** branch. `main` is updated by promoting `development` to it, and releases
are cut from `main`.

Use [Conventional Commits](https://www.conventionalcommits.org/): `feat:`, `fix:`, `perf:`,
`refactor:`, `docs:`, `chore:` or `ci:`. `feat:`, `fix:`, `perf:` and breaking changes trigger a
release. Keep each commit to one logical change that builds and passes tests on its own.

## Development

Use the Go version in [`go.mod`](./go.mod). Work test-first: write a failing test, then the code that
makes it pass.

Before opening a pull request, run:

```sh
go build ./...
go vet ./...
staticcheck ./...                 # go install honnef.co/go/tools/cmd/staticcheck@latest
bash scripts/test-coverage.sh     # tests with coverage
go test -tags=integration ./...
```

Every package needs at least 85% coverage; the script fails if one is below it. It tests every
module, each with `GOWORK=off`. The other `./...` commands above cover only the module you run them
in.

Git hooks are optional and configured in [`lefthook.yml`](./lefthook.yml); they also need
`shellcheck` and `actionlint`.

### The nested modules

`providers/matrix/e2ee` and `providers/mqtt` are Go modules of their own. To build them against your checkout of the root
instead of the version its `go.mod` requires, make a workspace at the repository root:

```sh
go work init . ./providers/matrix/e2ee ./providers/mqtt
```

**Never commit `go.work` or `go.work.sum`** (both are ignored). CI also builds each module with
`GOWORK=off`, which is what consumers get, so run that before opening a pull request:

```sh
cd providers/matrix/e2ee          # and again in providers/mqtt
GOWORK=off go build ./...
GOWORK=off go vet ./...
GOWORK=off staticcheck ./...
```

- A `feat:`, `fix:` or `perf:` commit for one of these modules must touch only files under its
  directory, or it releases the root module too.
- A nested module may use only the root `internal` identifiers listed in
  `providers/all/nested_api_test.go`; see
  [Compatibility](./ARCHITECTURE.md#310-compatibility-and-setting-names).
- The required mautrix version is pinned by a test (`version_test.go`): change both by hand, after
  reading what changed.

## Code rules

- Never import anything from `github.com/Wikid82/charon/*`.
- Library packages of the root module have no third-party imports. Only the nested modules have
  them.
- Anything specific to the host application (HTTP client, URL validation, SMTP, templates) is an
  interface or function passed in by the caller.
- Every exported identifier has a doc comment that starts with its name.

## Test rules

- Every directory with tests has a `TestMain` that calls `testguard.Run(m)` from
  `internal/testguard`, which stops a test binary that uses too much memory. A repository test fails
  when one is missing. Do not raise or remove the limit to make a test pass.

  ```go
  func TestMain(m *testing.M) {
  	testguard.Run(m)
  }
  ```

- Tests must end on their own, even when the code under test is broken. A fake server that redirects
  or asks for a retry stops after a fixed number of requests, and repeated, random or fuzzed inputs
  are bounded in the test.
- Tests do not call real notification services.
- If you remove a limit (redirects, retries, sizes, timeouts) to check that a test catches it, do it
  on a scratch copy, under a memory cap.

## Adding an agreed provider

Follow [Adding a new provider](./ARCHITECTURE.md#3-adding-a-new-provider--step-by-step), then
add an `example_test.go` with at least one `Example` function (no network access, fake
credentials). Then document it:

- add `docs/providers/<name>.md` and an entry in [`docs/providers/index.md`](./docs/providers/index.md);
- add the page to `nav` in `docs-site/zensical.toml`;
- only if it is one of the most popular services, add it to "Popular services" and the introduction in
  [`README.md`](./README.md). Otherwise the README does not change.

## Documentation

Edit `README.md`, `ARCHITECTURE.md` and `docs/`. The files in `docs-site/docs/` are generated.

## License

Contributions are licensed under the [MIT License](./LICENSE).
