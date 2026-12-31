# Releasing

This page is the maintainer checklist for releases of ViaFrei API. The design
behind it is in the wiki: [Compatibility and Versioning](https://github.com/mavrovde/viafrei-api/wiki/Spec-Compatibility-and-Versioning)
and [CI/CD and Release](https://github.com/mavrovde/viafrei-api/wiki/Spec-CI-CD-and-Release).

Only the release maintainers (see `.github/CODEOWNERS`) create `v*` tags and
merge release pull requests.

## How a release happens

A release or a fix is never tied to a change of a pipeline: they go separately.

1. Every change reaches `main` through a pull request whose title is a
   [Conventional Commit](https://www.conventionalcommits.org/en/v1.0.0/)
   (`feat:`, `fix:`, `docs:`, `ci:`, `deps:`, … and `!` or a
   `BREAKING CHANGE:` footer for a breaking change). The title becomes the
   squash commit and the changelog line.
2. A push to `main` starts `.github/workflows/main.yml`. A tree is tested
   once: when the pull request the push merged has a green CI run of the very
   same tree, that run stands (`scripts/ci-gate.sh`; how it is proven is in
   `internal/release/cigate/tree.go`); any other tree is tested there in full.
   Once it has passed, [release-please](https://github.com/googleapis/release-please)
   (`.github/workflows/release-please.yml`, started by `workflow_run`) runs
   four jobs, each one step, with the built-in `GITHUB_TOKEN` and no other
   credential: `release` ("Release (draft)", step 4), `tag` ("Annotated tag
   and start the release", steps 4 and 5), `pull-request` ("Release pull
   request") and `approve`. The `pull-request` job opens or updates the
   **release pull request** `chore: release X.Y.Z`. It runs after `tag` (or
   when no release was cut), so the next version is computed from the tag
   just pushed, and it does not run after a failed `tag` job. GitHub holds
   the pull request's CI and Security runs as "action_required" because
   github-actions[bot] opened it, and branch protection reads only
   pull-request runs (a `workflow_dispatch` run on the same commit is not
   associated with the pull request), so the `approve` job approves them
   (`scripts/approve-release-runs.sh`: it asks for the runs on the head
   commit again every 10 seconds and fails when one of the workflows has no
   pull-request run there after 600 seconds). The pull request bumps
   `version.txt`, updates `.release-please-manifest.json` and adds the
   section to `CHANGELOG.md`
   ([Keep a Changelog](https://keepachangelog.com/en/1.1.0/) headings).
   These three files are all it changes, so CI does not test main's tree a
   second time: the job `change` of `ci.yml` proves that the pull request is a
   commit CI passed plus these files (`scripts/release-proposal.sh`), and then one
   short job, `Release proposal (its three files)`, checks what reads them (one
   version in each, the changelog block, the documentation portal, the tests of
   documents and workflows) and hands SonarCloud the coverage of the run that
   tested the code. Anything else in the pull request, and any answer that cannot
   be read, runs the whole CI. `CI passed` holds in both cases.
3. A maintainer reviews the release pull request (checklist below) and merges it
   once `CI passed` is green and no night has an open fault.
4. The `release` job (release-please) writes a **draft** release, which
   creates no tag. The `tag` job runs `scripts/ci-gate.sh` on the release
   commit: `CI passed`, the last job of `ci.yml`, must
   have **completed with success** for that commit's tree. It needs every
   other job of its workflow and fails when one failed, was cancelled or was
   skipped without the proof above; a missing, queued, running or failed check is
   a refusal (REL-015). Then `scripts/night.sh clear` asks for the nights,
   the insurance of a release: only a fault one of them found stops it, until the
   repair is on `main` and the red parts were repeated there. A night that never
   ran, was cut or is older than 48 hours is a notice
   ([what runs at night](nights.md)). A green night speaks for the commit it
   ran on: a release may hold changes merged since, which no night has seen yet;
   the next one judges them. Only a check run that GitHub Actions created inside a run of
   that workflow counts, in the pull-request run whose head has the very tree
   of the commit or in the `main.yml` run of the commit itself: any
   app or workflow holding `checks: write` can create a check run of any name,
   so a same-named run from elsewhere is not evidence. Only then does it create
   the **annotated** tag `vX.Y.Z` on the release commit and push it.
5. The `tag` job then starts `.github/workflows/release.yml` as a run of
   its own (`gh workflow run release.yml --ref main -f tag=vX.Y.Z`): a tag
   pushed with `GITHUB_TOKEN` starts no workflow, but a `workflow_dispatch`
   sent with it does. It is dispatched on `main`, the ref the `github-pages`
   environment deploys from, so the run's cosign identity is
   `release.yml@refs/heads/main` (a release from a tag a maintainer pushes
   carries `@refs/tags/vX.Y.Z`; the identity regexp accepts both). The
   Release Please run ends there; the release has its own run in the Actions
   tab. `release.yml` is the only workflow that pushes an image. Images exist for **confirmed releases only**: a push
   to `main` and a release candidate publish none. The workflow:
   - resolves the tag to its commit (an annotated tag is dereferenced; anything
     that is not a commit is refused), and refuses a tag that names another
     commit by the time it builds
   - checks the tag is an annotated `vX.Y.Z` with no suffix, that it equals
     `version.txt` at the tagged commit, and that its commit lies on
     `main` or a `hotfix/*` branch (`git merge-base --is-ancestor`); for a
     hotfix branch, also that the hotfix ruleset protects it (see Hotfix)
   - runs `scripts/ci-gate.sh` and `scripts/night.sh clear` for the tagged commit again, before
     anything is pushed or signed (this also covers a `vX.Y.Z` tag pushed by
     hand). It tests nothing a second time, so the image is there a few minutes
     after the tag
   - refuses, before anything is built, when the release of that tag is
     already published or the image `:X.Y.Z` already exists: a re-run never
     builds a second digest, never moves `:X.Y.Z`, and never
     appends the notes twice
   - builds `linux/amd64`, the one platform released, and pushes it to
     `ghcr.io/mavrovde/viafrei-api` as `:X.Y.Z`, plus `:X.Y` and `:latest`
     (`:X.Y` only when it is the highest patch of its minor, `:latest` only
     when it is the highest version, so a backported patch never moves
     either back)
   - signs the digest with cosign (keyless) and attests SLSA build provenance
     and the SPDX SBOM to the image
   - attaches `openapi.json`, `openapi-changelog.txt`, `openapi-breaking.txt`
     (oasdiff against the previous release), `sbom.spdx.json`,
     `sbom.cdx.json` and `SHA256SUMS`
   - appends the digest, the tags, the verify commands and the milestone link
     to the notes, marks every 0.x release as a pre-release, and
     publishes the draft and decides latest in one `gh release edit` call
     (`--draft=false` with `--latest`): GitHub refuses `--latest` on a
     release that is still a draft, and makes a newly published release
     latest by default, so a backport published without `--latest=false`
     would become latest
6. The `verify` job of the release run pulls the image by digest, runs
   `cosign verify` and `gh attestation verify`, checks `SHA256SUMS` against
   the downloaded assets, and smoke-tests `/healthz` of the published image.
   It then closes the milestone whose title starts with `X.Y.Z` if no issue in
   it is open, or lists the open issues in the job summary.
7. The `docs` job builds the documentation site from the tag
   (`scripts/docs-build.sh`: the guide from `README.md` and the guide pages
   under `docs/`, the endpoints page generated from `api/openapi.json` with its
   recorded examples, the changelog, the OpenAPI reference rendered from
   `api/openapi.json`, and the document itself) and uploads it as the
   artifact `github-pages-<attempt>`; the `pages` job waits until the run
   lists that artifact, deploys it to GitHub Pages,
   <https://mavrovde.github.io/viafrei-api/>, then reads the published
   `index.html`, `reference.html` and `openapi.json` back and fails unless
   they serve that version. Only the newest release publishes; a backported
   patch never replaces the site. CI builds the same site on
   every pull request and checks
   its links, diagrams and accessibility (`Documentation portal` job,
   [accessibility](accessibility.md)).

### When CI failed on the release commit, or a night found a fault

The `tag` job refuses and nothing is tagged or published. What was at fault
decides. If a night found it and only a test was at fault, repair the
test on `main`, repeat the red parts there
(`gh workflow run <workflow> --ref main -f repeat=<run id>`), and once that is
green re-run the failed jobs of the Release Please run as below, as long
as only the test was repaired since: then the program of the release commit is the
one the night passed. If the **program** was at fault
(a crash, a wrong row, a scan's finding, a slower answer), do not re-run the job:
it would tag the old commit, with the fault in it, behind a green gate. Take the
release commit back, as below. If CI failed and
the failure was
not in the code (a flaky runner, a registry outage), re-run the failed jobs of
the run that carries the check (`gh run rerun <run-id> --failed`): the CI run of
the release pull request, also after its merge, or the
Main run of the release commit when CI ran there;
once it has succeeded, re-run the failed jobs of the Release Please run
(`gh run rerun <release-please-run-id> --failed`), whose `tag` job runs the
gate again; the `pull-request` and `approve` jobs, skipped after the failed
`tag` job, run with it.

If the code is at fault, there or in a night, the version has no tag, and release-please
looks for the tag of the version in the manifest: without it, it reads the
whole history and proposes a wrong version. So a pull request also takes the
release commit back (`CHANGELOG.md`, `version.txt`, the manifest), and the draft
release is deleted by hand. The next proposal is the same version again, with
the repair in it (2.36.0, December 2026). After a finding of a night repeat its red parts
once the pull request is merged.

### When the release run was not started

If the `tag` job pushed the tag but its last step failed, start the release
by hand: `gh workflow run release.yml --ref main -f tag=vX.Y.Z`. If the code is at fault, fix it through a pull request and
release the next patch; the draft release of the refused version is deleted
by hand (it never had a tag).

### When the release run failed part-way

A re-run of `release.yml` is accepted only while the release page is still a
draft and `:X.Y.Z` does not exist. Once the image was pushed, the run is
refused by design; release the next patch instead.
A transparency-log (Rekor) 5xx at the attest step also leaves `:X.Y.Z` pushed and signed, so it too is released as the next patch (2.12.1, released as 2.12.2).

A failed `pages` job is re-run with "Re-run failed jobs" on the same run; it
deploys the artifact its `docs` job uploaded. A run whose `release.yml`
still builds and deploys in one `pages` job (2.5.1 and earlier) uploads every
attempt's site as `github-pages`, so a re-run there finds
two and fails: delete the run's `github-pages` artifacts first
(`gh api -X DELETE repos/mavrovde/viafrei-api/actions/artifacts/<id>`), then
re-run the failed jobs.

**1.0.0 and 1.0.1 were never published.** The 1.0.0 run stopped at the
inventory check, before anything was built. The 1.0.1 run built, signed and
attested the image and uploaded the assets, then set `--latest` while the page
was still a draft; GitHub answered 422 and the step stopped before the draft
was published, so `verify` and `pages` were skipped. Both tags and draft pages
remain; the 1.0.1 image exists in the registry, but no release page points at
it. 1.0.2 is the first published 1.x release.

### The inventory (REL-015)

`test/inventory` records what the site asks the API for, each file from the
release its first line names (`# source <consumer> <X.Y.Z> <commit>`). The
release run refuses a file older than its consumer's newest release
(`inventory age`); export it again from that release's tag first. Both files are frozen now, so `age` compares neither; `-web` is still read and must be an X.Y.Z. The MCP
server is not recorded here: the API checks only what comes before it (the
database it pins), and the MCP server checks the API it pins.

| File | Exported from | Compared with |
|---|---|---|
| `routes.tsv` | the platform's fragment service, last exported at platform 2.6.44 | nothing: **frozen**; the site reads only this API and the fragment service is retired. `age` prints it as skipped, frozen; it is never exported again |
| `web.tsv` | the site's `packages/web/src` at its release tag: `inventory web`, with one `-expand TEMPLATE=a,b` per `# expanded` line of the file's header, last exported at web 0.11.11 | nothing: **frozen**; from 0.12 the site asks only the API's public routes, and each level checks only the level below it (the API checks the database it pins, the site checks the API it reads). `age` prints it as skipped, frozen; it is never exported again |

Run the check as the release run does:

```sh
go run ./internal/release/inventory age -dir test/inventory -web X.Y.Z
```

### Version rules

| Change since the last release | Before 1.0.0 | From 1.0.0 |
|---|---|---|
| `fix:` | patch | patch |
| `feat:` | **minor** | minor |
| breaking (`!` / `BREAKING CHANGE:`) | **minor** | major |

Pre-1.0 releases are always pre-releases on GitHub. The OpenAPI diff flags a
breaking change on the release page even when the version rules allow it.

### The platform version in `/v1/meta`

`/v1/meta` reports `platformVersion` beside `apiVersion` and
`contractVersion`. The platform version is the API's own release version:
`platformVersion` states the same value as `apiVersion`, the version the
release workflow builds the image with. No file holds it and nothing syncs
it; the field keeps its name and its nullable string type, and this service
always states it (since 2.0.7; before, it was read from a file a version sync
wrote). A deployment checks the running service against a version and a
read-contract version with a subcommand that needs no shell in the image:

```sh
viafrei-api meta-check -platform X.Y.Z -contract M.m   # 0 match, 1 mismatch (both values named), 2 unreadable
```

`-platform` names the API release the deployment pins.

## Checklist for the release pull request

- [ ] `CI passed` is green on the release pull request, and no night has an open fault: an open issue "The night is red" says whether it found one ([what runs at night](nights.md)).
- [ ] The Coverage gate job shows 100 % for every package, and every line of `test/coverage-exclusions.txt` carries its reason ([coverage](coverage.md)).
- [ ] The `coverage` artifact of the CI run that tested the code (the job `change` names it) holds the requirement report and the draft test completion report, which the maintainers complete and attach to the release (TEST-002).
- [ ] For a minor release (`X.Y.0`): the manual accessibility pass of the documentation portal is done on the portal built from the release commit, and its result is recorded in section 6 of the test completion report ([accessibility](accessibility.md#manual-pass-once-per-minor-release)). The automated check (`Documentation portal` job) is green on every release.
- [ ] `make live-e2e` passed on a maintainer's machine at the release commit, with `LIVE_IMAGE` a live refresher image that reads the viafrei-database release `database.pin` names and `LIVE_SOURCES` its sources: a fuel refresh by Gemeinde and by motorway anchor and a train board refresh, each settled `refreshed` against the provider stub (the image is private, so CI does not run it). The API and the live refresher meet only in the database, so the API pins no live refresher release and waits for none.
- [ ] The CHANGELOG section reads correctly; every user-visible change has a line.
- [ ] Every breaking change is intended and is described with a migration note.
- [ ] `api/openapi.json` on `main` is the contract you mean to publish.
- [ ] The milestone's remaining open issues are moved or closed (otherwise it stays open and the run reports them).
- [ ] A second maintainer has approved.
- [ ] Merge with **squash**, keeping the title `chore: release X.Y.Z`.

After the run:

- [ ] The release page shows the digest, the tags, the assets and the verify commands.
- [ ] The `verify` job is green.
- [ ] `docker pull ghcr.io/mavrovde/viafrei-api:X.Y.Z` works from a clean machine.

## Release candidates

A release candidate publishes nothing: no image, no release page.
`release.yml` starts only on a `vX.Y.Z` tag push or a dispatch that names
such a tag, and refuses any other tag,
because an image exists for a confirmed release only. A candidate is the
commit itself: CI's `Image (build, lint, scan, healthz)` job builds, lints,
scans and smoke-tests the image of every pull request without pushing
it, and the documentation portal of every pull request is checked the same
way. To try a candidate, build it locally from that commit
(`docker build --target runtime .`) or run the Compose stack.

## Tags

- Only annotated tags `vX.Y.Z`. `release.yml` refuses a lightweight tag, a
  tag with a suffix (`-rc.N` or any other), a tag that differs from
  `version.txt`, and a tag that is not on the commit that set `version.txt`
  (the release commit), so a later commit cannot be released under it.
- A tag is never moved and never deleted. A broken release is followed by a
  new patch release.
- Two tag rulesets are live (below). Nobody, admins included, can create or
  move a `v*` tag that carries a suffix (`-…` or `+…`), and only a repository
  admin can move or delete any other `v*` tag.
- **The trust boundary is review plus the collaborators.** A tag push runs the
  `release.yml` of the TAGGED commit, so a tag on a commit older than the
  confirmed-release rule runs the older, wider workflow. GitHub cannot limit
  who CREATES a plain `vX.Y.Z` tag here, for the reason below. So anyone with
  write access, and release-please's `GITHUB_TOKEN`, can create one. Write access is
  limited to the repository's collaborators, who are trusted not to tag an
  old commit by hand. The suffix ruleset keeps an `-rc.N` tag away from every
  commit, old or new.

### Tag rulesets (live, applied by a repository admin)

No workflow applies these; a repository admin applied them once.

The first refuses any suffixed `v*` tag for everyone, with no bypass:

```sh
gh api -X POST repos/mavrovde/viafrei-api/rulesets --input - <<'JSON'
{
  "name": "release tags: plain vX.Y.Z only",
  "target": "tag",
  "enforcement": "active",
  "bypass_actors": [],
  "conditions": { "ref_name": {
    "include": ["refs/tags/v*-*", "refs/tags/v*+*"], "exclude": [] } },
  "rules": [ { "type": "creation" }, { "type": "update" } ]
}
JSON
```

The second protects every `v*` tag from being moved or deleted. Only the
repository admin role (id 5) may bypass it:

```sh
gh api -X POST repos/mavrovde/viafrei-api/rulesets --input - <<'JSON'
{
  "name": "release tags",
  "target": "tag",
  "enforcement": "active",
  "conditions": { "ref_name": { "include": ["refs/tags/v*"], "exclude": [] } },
  "bypass_actors": [
    { "actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "always" }
  ],
  "rules": [
    { "type": "update" },
    { "type": "deletion" },
    { "type": "non_fast_forward" }
  ]
}
JSON
```

Two rules are absent on purpose:

- **No `tag_name_pattern` rule.** GitHub accepts that rule only on Enterprise
  plans and refused it here. The suffix ruleset blocks `-rc.N` and any other
  suffix instead. `release.yml` itself refuses every name but `vX.Y.Z`, a
  tag that differs from `version.txt`, and a tag that is not on the release
  commit.
- **No `creation` rule on plain `vX.Y.Z` tags.** On a personal-account
  repository GitHub cannot list the GitHub Actions app as a bypass actor, so
  restricting creation would also block release-please's own tag. The
  remaining protection is `release.yml`'s refusals, review of the release
  commit, and the collaborators' trust.

Check them:

```sh
gh api repos/mavrovde/viafrei-api/rulesets --jq '.[] | {id, name, target, enforcement}'
gh api repos/mavrovde/viafrei-api/rulesets/27228883 --jq '{conditions, rules, bypass_actors}'   # suffix tags
gh api repos/mavrovde/viafrei-api/rulesets/27229441 --jq '{conditions, rules, bypass_actors}'   # release tags
```

With `update` and `deletion` restricted, a maintainer cannot move or delete a
tag without first changing the ruleset, which is the point.

## Rollback

Never by moving or deleting a tag. Every release is an immutable digest.

1. Find the previous good release on its release page and copy its digest.
2. Redeploy that digest (`ghcr.io/mavrovde/viafrei-api@sha256:…`) in the
   deployment configuration. Deployments reference digests, not tags.
3. Open an issue for the defect; the fix ships as a new patch release.

## Hotfix

For a fix that must not wait for what is already on `main`. A hotfix tag is
released only from a `hotfix/*` branch that the hotfix ruleset protects:
`release.yml` reads the branch's rules through the API and refuses unless
they require a pull request with at least one approving review and forbid
force pushes, because anyone with write access can push an unprotected
branch.

What this check cannot see, so the ruleset's owner keeps it true:

- **Bypass actors.** The rules API lists the rules that apply to the branch,
  not who may bypass them. Anyone in the ruleset's bypass list (an admin, a
  team, an app) can still push to the branch directly; keep that list empty
  for the hotfix ruleset, or as short as the tag ruleset's.
- **Time of check.** The rules are read when `release.yml` runs, not when
  each commit landed. A ruleset switched off, weakened or created after the
  fact is not detected for commits pushed while it did not hold; changes to
  rulesets are visible in the repository's audit log.

1. Branch `hotfix/X.Y.Z+1` from the tag `vX.Y.Z`, and as its first
   reviewed pull request bring the current `.github/workflows/release.yml`
   (and its helper scripts) from `main` onto it: a tag push runs the
   workflow file of the tagged commit, and the file at `vX.Y.Z` may be an
   older, wider one.
2. Land the fix there through a pull request (`fix:` title), with review.
   Merge with **squash**, one commit for one pull request, and with the branch
   up to date: that is what proves that the pull request's runs tested the
   merged tree. A tree they did not test is tested by the push to `hotfix/**`.
3. In a reviewed pull request on the same branch, bump `version.txt` to
   `X.Y.(Z+1)` and add the version's `CHANGELOG.md` entry. `release.yml`
   refuses a tag that differs from `version.txt` or does not sit on the
   commit that set it, so this commit is the one that is tagged.
4. A maintainer creates the annotated tag `vX.Y.(Z+1)` on that commit (the
   branch's head) and pushes it; `release.yml` publishes it from the tag
   push.
5. Merge or cherry-pick the fix into `main` and add the version to
   `.release-please-manifest.json` there, so release-please continues from it.

No heavy test runs for a hotfix by itself, and nothing but this paragraph says
so. `release.yml` asks for the nights of `main` here too: a red one blocks a
hotfix as it blocks every release, and is repaired on `main` first. The first
pull request therefore also brings the night workflows (`*-nightly.yml`,
`mutation.yml`) and their scripts, for the gate asks for those the tag holds. To
run the heavy tests on the branch, start them by hand and read them there; they
open no issue and open no gate:

```sh
for w in mutation fuzz load checks; do gh workflow run "$w-nightly.yml" --ref hotfix/X.Y.Z; done
```

### Hotfix ruleset (live, applied by a repository admin)

Applied once, like the tag rulesets; no workflow applies it.

```sh
gh api -X POST repos/mavrovde/viafrei-api/rulesets --input - <<'JSON'
{
  "name": "hotfix branches",
  "target": "branch",
  "enforcement": "active",
  "conditions": { "ref_name": { "include": ["refs/heads/hotfix/**"], "exclude": [] } },
  "rules": [
    { "type": "pull_request", "parameters": {
        "allowed_merge_methods": ["merge", "squash", "rebase"],
        "required_approving_review_count": 1,
        "dismiss_stale_reviews_on_push": true,
        "require_code_owner_review": false,
        "require_extra_approval_for_unattributed_changes": true,
        "require_last_push_approval": true,
        "required_review_thread_resolution": true,
        "required_reviewers": [] } },
    { "type": "non_fast_forward" },
    { "type": "deletion" }
  ]
}
JSON
```

Check what `release.yml` will see for a branch:

```sh
gh api repos/mavrovde/viafrei-api/rules/branches/hotfix/X.Y.Z --jq '[.[].type]'
```

## Yanking a release

A release is never deleted, because people may already depend on its digest.
To withdraw one:

1. Edit the release page: prefix the title with `[YANKED]` and put the reason
   and the replacement version at the top of the notes.
2. If it carried `:latest` or `:X.Y`, publish the fix so the moving tags
   point to a good image again (`release.yml` refuses to rebuild a published
   release).
3. Record the yank in `CHANGELOG.md` with the next release.
4. For a security reason, publish a GitHub security advisory.

## Required secrets and settings

| Item | Used by | Without it |
|---|---|---|
| `GITHUB_TOKEN` (built in) | every workflow | — |
| `SONAR_TOKEN` | CI `sonar` job | the job fails and names the secret |
| `SONAR_TOKEN` again as a **Dependabot secret** (Settings > Secrets and variables > Dependabot; **the owner adds it**) | the `sonar` job on a Dependabot pull request, which reads Dependabot secrets and never Actions secrets | the job fails on every Dependabot pull request, saying that the Dependabot secret is missing |
| Workflow permission "Allow GitHub Actions to create and approve pull requests" (on) | release-please opens the release pull request with `GITHUB_TOKEN` | no release pull request: the `pull-request` job fails with "GitHub Actions is not permitted to create or approve pull requests" |
| GHCR package visibility public, linked to this repository | image pulls | anonymous pulls fail |
| GitHub Pages on, source "GitHub Actions"; the `github-pages` environment deploys from `main` | release `pages` job | the deploy step fails |
