# docs-site build architecture

This file documents how **this documentation site's own build tooling** works — the pipeline
under `docs-site/` that turns repo-root Markdown into the published
[styxworks.github.io/hermes](https://styxworks.github.io/hermes/) site. It is for a maintainer or
agent touching `docs-site/scripts/sync-docs.sh`, `docs-site/zensical.toml`, or
`.github/workflows/docs.yml`.

It is **not** the Hermes Go library's architecture — that is the repo-root
[`ARCHITECTURE.md`](../ARCHITECTURE.md), which this pipeline publishes as a page (`architecture.md`
on the site). Don't confuse the two: that one documents `transport.Wrapper`, the provider registry,
and the DI seams; this one documents the static-site generator wrapped around it.

**This file is deliberately unpublished.** It is not in `sync-docs.sh`'s `PAGES` list and not in
`zensical.toml`'s `nav`. It lives at `docs-site/ARCHITECTURE.md` the same way `CLAUDE.md`/
`GEMINI.md` sit at the repo root: read by whoever is working on the tooling, never shipped to a
reader of the site. Do not add it to either file — see "Keeping this file unpublished" below.

## Pipeline overview

```
 repo-root sources                    docs-site/ (generated, gitignored)
 ─────────────────                    ──────────────────────────────────
 README.md                 ┐
 docs/INTEGRATION.md       ├─ sync-docs.sh ──▶  docs-site/docs/*.md  ──▶  zensical build  ──▶  docs-site/site/
 ARCHITECTURE.md           ┘                     (+ docs-site/.cache/)        (strict)          (static HTML)
 docs/providers/*.md       ┘                                                                          │
                                                                                                        ▼
                                                                                      .github/workflows/docs.yml
                                                                                      uploads docs-site/site/ as a
                                                                                      Pages artifact and deploys it
```

Three things happen in sequence, always in this order:

1. **`docs-site/scripts/sync-docs.sh`** copies a fixed set of repo-root/`docs/` Markdown files into
   `docs-site/docs/`, rewriting every relative link along the way so it resolves on the built site
   instead of in the GitHub repo tree.
2. **`zensical build --strict`** (run from `docs-site/`) reads `docs-site/docs/` plus
   `docs-site/zensical.toml` and renders static HTML into `docs-site/site/`. `--strict` turns
   broken-link/broken-anchor warnings into a failed build — this is what caught the relative-path
   bug described below.
3. **`.github/workflows/docs.yml`** runs both of the above in CI and publishes the result to
   GitHub Pages — see "CI: `.github/workflows/docs.yml`" below.

Steps 1 and 2 are also what a human/agent runs locally to preview the site:

```sh
bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)
```

## Generated, gitignored directories — never hand-edit

| Directory | What it is | Gitignored? |
|---|---|---|
| `docs-site/docs/` | `sync-docs.sh`'s output: the Markdown `zensical` actually reads. Wiped (`rm -rf`) and rebuilt from scratch on every `sync-docs.sh` run. | Yes (`.gitignore`) |
| `docs-site/site/` | `zensical build`'s output: the static HTML/CSS/JS that gets deployed to Pages. | Yes (`.gitignore`) |
| `docs-site/.cache/` | `zensical`'s own build cache. Carries its own `.gitignore` (`*`) rather than an entry in the repo's top-level one. | Yes (nested `.gitignore`) |

If you edit a file under `docs-site/docs/` directly, the next `sync-docs.sh` run silently discards
the edit (it's regenerated from the repo-root source). Always edit the source: `README.md`,
`docs/INTEGRATION.md`, `ARCHITECTURE.md`, or a `docs/providers/*.md` page.

## `sync-docs.sh`: what's explicit vs. automatic

`PAGES` is a bash array of `"<repo-relative source> <site-relative destination>"` pairs. It has two
parts:

1. **A hardcoded, explicit list of the three top-level pages** — `README.md` → `index.md`,
   `docs/INTEGRATION.md` → `integration.md`, `ARCHITECTURE.md` → `architecture.md`. These three stay
   hardcoded on purpose: they rename and flatten (repo-root/`docs/`-nested sources all land at the
   site root, lowercased), which isn't a pattern worth generalizing for three files that essentially
   never change.
2. **A loop that globs `docs/providers/*.md`** and appends one `PAGES` entry per file, each mapping
   straight to `providers/<same filename>.md` — no renaming, no flattening. This is what makes
   adding a 12th provider page a zero-script-edit operation: drop `docs/providers/newprovider.md`
   in place, and the next `sync-docs.sh` run picks it up automatically. (`shopt -s nullglob` around
   the loop means an empty/missing `docs/providers/` directory just contributes zero entries instead
   of leaving the literal unexpanded glob pattern in the array.)

A new **top-level** page (a fourth file like README/INTEGRATION/ARCHITECTURE) still needs a new
hardcoded `PAGES` line — only the provider-page directory is auto-discovered. If Hermes ever grows a
second auto-discovered doc category (e.g. a `docs/guides/*.md`), add a second loop of the same
shape rather than hand-listing those files too.

## `resolve_link`: why replacement paths are relative to the *referring* page

Every published page can link to another published page with an ordinary relative Markdown link
(`[text](../ARCHITECTURE.md)`, `[text](gotify.md)`, etc.), written as it would resolve **in the
repo's own file tree**. `sync-docs.sh` rewrites each of those links so it resolves correctly **in
the site's file tree** instead — the two trees don't have the same shape, so this is a real
translation, not a copy.

The rewrite happens in two steps inside `resolve_link()`:

1. **Resolve the link against the repo tree.** `target` (e.g. `../../README.md`) is resolved
   relative to `dirname(src_rel)` (the *source* file's repo-relative directory) via
   `realpath -m -s --relative-to="$REPO_ROOT"`, giving a repo-root-relative path like `README.md`.
   `page_for_source()` then looks that path up in `PAGES` to get its site-relative destination —
   but relative to the **site root**, e.g. `index.md` or `providers/gotify.md`.
2. **Re-relativize against the referring page's own site directory.** This second step is the part
   that's easy to get wrong, and the part that actually broke when provider pages were introduced:
   a site-root-relative destination (`providers/gotify.md`) is only a *correct link* if the
   referring page is also at the site root. Once pages can live in subdirectories
   (`docs-site/docs/providers/*.md` → site `providers/*.md`), a same-directory link written as
   `providers/index.md` → `providers/gotify.md` is wrong: from a page that already lives *inside*
   `providers/`, the correct relative link to a sibling is bare `gotify.md`, not `providers/gotify.md`
   (which would resolve to the nonexistent `providers/providers/gotify.md`). Conversely, a link from
   a provider page back up to a root-level page (`providers/gotify.md` → `index.md`) needs `../`
   prepended.

   The fix: look up the *referring* source's own site destination too
   (`own_page="$(page_for_source "$src_rel")"`), take its directory (`own_dir`), and compute the
   final replacement as `realpath -m -s --relative-to="$OUT_DIR/$own_dir" "$OUT_DIR/$page"` — i.e.
   relative to where the referring page itself will sit on the site, not relative to the site root.
   When `own_dir` is `.` (the referring page is at the site root), this is a no-op and the
   site-root-relative path is already correct, which is why the bug was invisible before any page
   lived below the site root.

   **If you add another level of nesting later** (say `providers/<name>/index.md` per provider
   instead of flat `providers/<name>.md`), re-verify this logic against that case — the fix above
   handles "referring page nested one level deep", not an arbitrary depth, though `realpath`'s own
   relative-path math should generalize correctly as long as both `own_page` and `page` are looked
   up the same way.

   This was caught by `zensical build --strict` failing with ~28 "page does not exist" warnings
   (every cross-link inside `docs/providers/index.md`) and a few "anchor does not exist" warnings
   (links from provider pages up to `README.md#bringing-your-own-ssrf-policy`) the first time
   provider pages were added — `--strict` turning those into a failed build, rather than a
   silently-broken link, is the whole reason the bug was caught before it shipped.

A link to a file this pipeline does **not** publish (e.g. `SECURITY.md`, a diagram image) falls
through to a GitHub `blob`/`raw` URL instead (`kind="blob"` for pages, `kind="raw"` for image
extensions) — so a link to an unpublished file still works on the built site, it just leaves the
site and opens the file on GitHub.

## `zensical.toml`'s `nav`: explicit, and controls the menu — not what gets built

`nav` is a **hand-written, explicit list**, not derived from scanning `docs-site/docs/`. Nesting a
section uses an inline table whose value is an array (confirmed against the same pattern already in
use in the sibling `Charon` repo's `zensical.toml`):

```toml
nav = [
  { "Overview" = "index.md" },
  { "Providers" = [
    "providers/index.md",
    "providers/apprise.md",
    # ... one bare string per page, alphabetical ...
  ] },
  { "Architecture" = "architecture.md" },
]
```

**Important nuance, verified by testing, not assumed:** a Markdown file under `docs-site/docs/`
that has no `nav` entry still gets built into `docs-site/site/` and is reachable at its own URL —
`zensical build --strict` does not warn or fail on an orphaned page. What `nav` controls is the
site's navigation menu/sidebar: a page missing from `nav` is built but **undiscoverable** through
the site's own navigation (a reader would need the direct URL). In practice, treat a missing `nav`
entry as a bug anyway — an unreachable page is a dead-end for anyone using the site normally, even
though the build won't tell you about it. **Adding a new provider page needs both**: the file under
`docs/providers/` (auto-picked-up by `sync-docs.sh`) **and** a new line in `nav`'s `"Providers"`
array (not automatic — `nav` is never generated from a directory listing).

## CI: `.github/workflows/docs.yml`

Read directly from the workflow file, not summarized from memory:

- **Triggers**: `push` to `main` filtered by `paths`, plus `workflow_dispatch` (manual run). The
  `paths` filter is: `docs-site/**`, `README.md`, `ARCHITECTURE.md`, `docs/INTEGRATION.md`, and the
  workflow file itself.
  **Known gap, worth flagging rather than silently fixing here:** `docs/providers/**` is
  *not* in that `paths` list. A push to `main` that only adds or edits a `docs/providers/*.md` file
  — with no change under `docs-site/**` — will **not** trigger this workflow, so the deployed site
  won't pick up a provider-page-only change until some other covered file also changes (or someone
  runs `workflow_dispatch` manually). This is a real gap introduced by adding the provider-pages
  directory outside `docs-site/`; fixing it (adding `docs/providers/**` to `paths`) is a
  `.github/workflows/docs.yml` edit, which is CI/CD scope, not a docs-content change — flag it for
  the `devops` agent/a `chore(ci):` commit rather than folding it into a docs-only change.
- **`build` job**: checks out the repo, sets up Python (version pinned in the workflow, cache keyed
  on `docs-site/requirements.txt`), installs `docs-site/requirements.txt` (currently pins
  `zensical==0.1.7` — Python is docs-only tooling; the Go module itself has no Python dependency),
  then runs exactly the two local-preview commands in order: `bash docs-site/scripts/sync-docs.sh`,
  then `zensical build --strict` with `working-directory: docs-site`. It then configures GitHub
  Pages and uploads `docs-site/site` as the Pages artifact.
- **`deploy` job**: depends on `build`, needs `pages: write`/`id-token: write` permissions, and runs
  `actions/deploy-pages` against the uploaded artifact. The job has a `github-pages` environment
  with the deployed URL as its output.
- **Concurrency**: grouped as `pages` with `cancel-in-progress: false` — a second push won't cancel
  a deploy already in flight; it queues behind it instead.

Every action is pinned to a commit SHA (with a version comment), consistent with this repo's
general pin discipline for CI dependencies — Renovate bumps these, same as everywhere else in
`.github/workflows/`.

## Keeping this file unpublished

Both publishing mechanisms are opt-in (nothing scans the filesystem and auto-includes a found
file), so simply not adding entries is sufficient:

- Not in `sync-docs.sh`'s `PAGES` array (hardcoded list) and not matched by its `docs/providers/*.md`
  glob (this file lives at `docs-site/ARCHITECTURE.md`, a different path entirely) → never copied
  into `docs-site/docs/` → `zensical` never sees it.
- Not in `zensical.toml`'s `nav` → even if it *were* somehow copied in, it would be an orphaned,
  unlinked page rather than a navigable one — but per the point above, it isn't copied in at all,
  so this is a backstop, not the actual mechanism keeping it private.

If you add a new unpublished, tooling-facing doc file under `docs-site/` in the future, the same
two-part absence (no `PAGES` entry, no `nav` entry) is what keeps it unpublished — there is no
separate "exclude" list to maintain.
