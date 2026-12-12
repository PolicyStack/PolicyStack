# Contributing

This page is for changes sent upstream to PolicyStack itself: the framework (`install/`,
`lifecycle/`, `lib/`, `tools/`, `.github/`, `docs/`) and the starter elements in `stack/`. Running
PolicyStack from your own repository is covered in [Upgrading PolicyStack](guides/upgrading.md);
elements you write or eject there are yours and need nothing here.

| Repository | Holds | Versioned by |
|---|---|---|
| [PolicyStack](https://github.com/PolicyStack/PolicyStack) | The framework, the starter elements and policy-library (`lib/`) | One `vX.Y.Z` tag line for the framework and every element ([Releases](#releases)). policy-library also has its own chart version ([Library changes](#library-changes)) |
| [PolicyStack/.github](https://github.com/PolicyStack/.github) | Org defaults, including the Renovate preset | Not versioned |

What each version promises: [Compatibility](reference/compatibility.md). Element deprecation and
ejecting: [Versions and deprecation](develop/elements.md#versions-and-deprecation).

## Setup

Tool versions live in `mise.toml`, which adopters get too, and `mise.upstream.toml`, which copier
leaves out. [mise](https://mise.jdx.dev) loads the second on top of the first when
`MISE_ENV=upstream`. It adds Go, golangci-lint, helm-unittest (`untt`) and the framework's linters
(actionlint, zizmor, shellcheck, ruff), and turns off the validator binary `mise.toml` pins: upstream
builds the validator from source instead (`make -C tools/validator build`, run by every target that
needs it), and the release PR moves that pin to a version whose binary exists only once the release
is cut. Without `MISE_ENV=upstream` there is no Go, so the validator targets fail.

```sh
git clone https://github.com/<you>/PolicyStack.git && cd PolicyStack
export MISE_ENV=upstream       # (1)!
mise install                   # run `mise trust` first if mise says the config is not trusted
eval "$(mise activate bash)"   # (2)!
pip install -r tools/requirements-docs.txt
prek install                   # optional: run the hooks on each commit
```

1.  Put this and the next line in your shell rc.
2.  `mise install` only downloads. Until the tools are on `PATH`, `prek`, `go` and the hooks fail,
    and `make` silently uses your system's `helm`, which may not render the way the hub does.

Before opening a PR, run what [CI](reference/ci.md#ci) and [Upstream CI](#upstream) run (`ct lint`
runs in CI only):

```sh
mise run lint                              # lint and upstream lint: both hook files
gitleaks git --log-opts="--diff-merges=first-parent origin/main..HEAD" --redact   # lint: secret scan
make -C tools/validator validate           # validate (Helm floor leg): fixtures, element tests, fleet
make -C tools/validator lint test          # validator
helm dependency update --skip-refresh lib/tests/fixtures/policy-stack-test && untt --strict lib/tests/fixtures/policy-stack-test   # library
uv run --frozen --group dev --project tools/policystack pytest -q tools/policystack/tests   # launcher
uv run --with-requirements tools/doc-generator.py python -m unittest tools/test_doc_generator.py && zensical build --strict   # docs
```

## Pull requests

- The title is a Conventional Commit, such as `feat(validator): real POLICY080`
  ([PR Title](reference/ci.md#pr-title)).
- A breaking change is anything that changes the [Public API](reference/compatibility.md#public-api),
  a stable element's values keys, Policy names or output, a stable lifecycle engine, or anything
  [Lifecycle](reference/compatibility.md#lifecycle) holds for a major at every maturity. Mark it
  with `!`. Any other break to a preview element or engine ships in a minor: no `!`, and a subject
  starting `breaking:` that says what to change, such as
  `feat(odf): breaking: rename config.pools to config.ipAddressPools`
  ([Element stability](reference/compatibility.md#element-stability)).
- `ci`, `upstream`, `pr-title` and [`stable`](#stable) must pass, plus one approval from
  `.github/CODEOWNERS` (`@PolicyStack/maintainers`).
- Update `docs/` in the same PR.
- A fix for a bad render that reached a cluster adds a test that would have caught it: a case in
  `stack/<element>/tests.yaml` ([Tests](develop/elements.md#tests)), or a Go test for validator
  rules, the ACM template evaluator, lifecycle engines and `customMessage` evaluation. A mistake
  every element could make is a rule.

## Validator rules

- A rule ID is never reused.
- A new rule, or a new error case, that can fail a repository that passes today ships as a warning
  for at least one framework minor, and the notes of both minors say so. A rule that prevents an
  outage or a security problem may be an error from the start (the comment above `All()` in
  `tools/validator/internal/checks/checks.go` repeats this). The severity is the `Severity` of the
  `Finding` the rule's `Run` returns.
- Check files are named by topic: `grep -l POLICY033 tools/validator/internal/checks/*.go` finds
  `prune.go`.
- A new rule needs a row in the rules table of `tools/validator/README.md` (`make test` checks) and
  in the phase table of [What it checks](develop/validation.md#what-it-checks) (nothing checks).

### Validator targets

| Target | Runs |
| ------ | ---- |
| `fixtures` | Run first by `validate` wherever `tools/validator/testdata/clusters` exists. Pass 1: the fixture clusters plus `tools/sample-element`, with POLICY071. Pass 2: `--all-on` with `testdata/inputs.yaml`, then each `testdata/profiles` file ([Profiles](develop/validation.md#profiles)) |
| `test` | `go test ./...`, then `go test -race` on the packages that run `run.Run`, the only code that starts goroutines, without `TestProfileCoverage`. Tests that need Helm 3.18.4 on `PATH` skip without it, or fail when `CI` is set. A rule missing from the README table fails |
| `lint` | golangci-lint (gofmt and goimports included; `make fmt` fixes them), `go mod tidy -diff`, govulncheck (fetches the Go vulnerability database, so it needs network; `VULN_ALLOW` in the Makefile lists the IDs it lets pass, with why) |
| `ci` | `lint`, `validate`, `test` |
| `crds` | Refetches `tools/validator/crds/` from the SHAs pinned in `tools/validator/Makefile` |

copier leaves the validator's Go source, its tests and their test data out of copies, which run the
release binary `mise.toml` pins, so these targets run upstream only. Renovate moves
each `*_SHA` to its branch head; a new ACM floor changes the `branch=` comments and SHAs by hand
(`git ls-remote https://github.com/<repo> refs/heads/<branch>`). To add a CRD, add its raw URL to
`CRD_URLS`, plus a `# renovate:` comment and `*_SHA` line for a new repo. After any of these, run
`make crds` and commit `tools/validator/crds/`: the `validator` job fails while they differ.

## Upstream CI { #upstream }

`upstream.yml` checks PolicyStack itself, then publishes the site and cuts releases. It runs on
every PR and `main` push; copier leaves it out of copies.

| Job | Runs |
| --- | ---- |
| `lint` | The hooks in `.pre-commit-config.upstream.yaml`: actionlint and zizmor on `.github/workflows/`, shellcheck, `ruff check` and `ruff format --check`. copier leaves the file out, so they lint only the framework's own files |
| `library` | `ct lint --config lib/ct.yaml` (fails a `lib/policy-library` change without a `version` bump; runs `helm lint --strict`), then `untt --strict` on `lib/tests`, failing on an uncommitted snapshot |
| `validator` | Three parallel legs: `lint` (`make -C tools/validator lint`, then `make crds`, failing when `crds/` differs from the pins), `test` (`make test`) and `stable-gate` (the [Stable](#stable) gate's tests, `.github/scripts/stable-gate-test.sh`) |
| `launcher` | `uv lock --check`, then `pytest tools/policystack/tests`: unit tests, checks of this checkout's `stack/` and `values/`, and install, add and update end to end through copier against a synthetic upstream |
| `docs` | The doc generator tests, then `zensical build --strict` |
| `upstream` | The required check over the five above |
| `release` | `main` pushes in `PolicyStack/PolicyStack`, after `upstream`: release-please ([Releases](#releases)) |
| `binaries`, `attach` | When `release` creates a release: build the validator binaries from its tag, then upload them to the release ([Validator binaries](#validator-binaries)) |
| `pages`, `publish` | Build the versioned site with mike, then push it to `gh-pages` ([Documentation site](#documentation-site)) |

`lint`, `library`, `validator` and `binaries` run with `MISE_ENV=upstream`. Upstream's `main` ruleset requires `ci`,
`pr-title`, `upstream` and `stable`: a job can't wait on another workflow's job, and `ci.yml` can't
call `upstream.yml`, which copies lack, so the checks gate together.

### Documentation site

`zensical build --strict` fails on a relative `.md` link or anchor that doesn't resolve, or a missing
snippet file. The site is versioned, so readers see the docs of the release they run:

| Path | Built from | Updated |
| ---- | ---------- | ------- |
| `/dev/` | `main` | Every `main` push |
| `/X.Y/` | The newest `vX.Y.Z` tag of that minor | When a release is tagged |
| `/latest/` | A copy of the newest `/X.Y/` | With it. `/` redirects here |

On every `main` push, `pages` rebuilds `dev` and, if `versions.json` on `gh-pages` doesn't list the
newest `vX.Y.Z` tag as `latest`, builds it as `X.Y` and moves `latest`, so a failed deploy is
retried by the next push. Prereleases get no version. `publish` pushes `gh-pages` as a single commit
with a GitHub App. It keeps no history because Argo CD repo-servers fetch every branch. `.github/pages/404.html`
redirects an unversioned link, such as `/start/install/` in a README, to the same path under
`/latest/`. A docs fix shows on `/dev/` at once and on `/latest/` with the next release; `docs/`
changes alone don't cut one.

### Stable

A [stable element](reference/compatibility.md#element-stability) changes incompatibly only in a
major, and so does `install/`: every hub without an `installRevision` runs `install/` from `HEAD`.
The gate makes sure no PR changes either without a maintainer seeing what changed and signing off.

| Part | Does |
| ---- | ---- |
| `stable.yml` | Runs on the PR and hands its number to `stable-review.yml`. Runs no PR code |
| `stable-review.yml` `check` | Runs `.github/scripts/stable-gate.sh` from `main` with a read-only token, comparing every element that is or becomes `stable`, and every file under `install/`, between the merge base and the PR |
| `report` | Comments the findings (or deletes an earlier comment) and sets the commit status `stable` |
| `sign-off` | Waits for a reviewer of the `stable-change` environment, then sets `stable` to success. Refuses the PR author's approval |

`stable-review.yml` runs on `workflow_run`, so GitHub takes it and the gate script from `main`: a PR
can't edit the check that judges it, and fork PRs still get the comment. A PR that breaks
`stable.yml` only leaves `stable` unset, so it can't merge.

| Table | Found by | Means |
| ----- | -------- | ----- |
| Breaking | Files: the element removed or no longer `stable`; a `config` key removed or retyped; an entry removed or renamed, converter file names included; `enabled`, `remediationAction`, `complianceType` or `pruneObjectBehavior` changed on an existing entry; the library floor on a new major. Renders: an object or template gone, a render that now fails, a Policy's `disabled`, `remediationAction`, `complianceType` or `pruneObjectBehavior` changed. A dependency that stops resolving (POLICY011) | A break ([Element stability](reference/compatibility.md#element-stability)): merge with `!`. Sign off without `!` only for a false positive, or a security fix titled `fix(<element>): breaking:` |
| Output changed for unchanged values | Renders: a changed object, or a new one on by default | Breaking, unless it is a named bug fix, an operator channel or version move, or a new entry that ships off or inform-only. A maintainer decides |
| Promoted | `stable` set on an element | It follows the stable rules from the next release |
| Install chart | A file under `install/` added, changed or removed, except the release version line of `install/Chart.yaml` and changes only to comments (YAML `#` lines, Helm `{{/* */}}` blocks) or blank lines | Sign off only when every existing hub keeps its objects' names, fixed-at-create defaults and `install` keys; anything else merges with `!` |

Each element renders turned on three ways, as the `fixtures` target does: the fixture fleet,
everything on (`--all-on` with `inputs.yaml`) and each profile. Both sides use the merge base's `values/` and
`tools/validator/testdata/`, so a PR can't hide a change by editing test values. New entries, and
the PlacementBinding subjects naming them, are left out of the everything-on and profile renders:
they ship off.

The status is `pending` while findings wait, `success` without findings or once signed off, and
`failure` when the check itself fails. Each push needs its own sign-off: from the comment, open the
run, **Review deployments**, `stable-change`, **Approve and deploy**. **Prevent self-review** blocks
only the run's actor, the PR's last pusher, so `sign-off` also refuses the author itself; re-run the
job for another maintainer.

!!! warning "Not seen by the gate"
    A converter branch no fixture reaches, a key that accepts fewer values, and what a change leaves
    on live clusters (a field `musthave` keeps after the converter stops setting it) are for the
    reviewer.

??? note "Setup, once, in `PolicyStack/PolicyStack` settings"
    1. **Environments**, new `stable-change`: required reviewers `@PolicyStack/maintainers`,
       **Prevent self-review** on, deployment branches `main` only. `sign-off` fails, leaving
       `stable` pending, while either is missing.
    2. The `main` ruleset: require the status check `stable`, with GitHub Actions as its source.

### Dependencies

Renovate bumps every pin below, configured by the org preset `renovate-config.json` in
[`PolicyStack/.github`](https://github.com/PolicyStack/.github). copier doesn't copy `renovate.json`:
adopters get the pins with framework updates.

| Pinned in | What |
| --------- | ---- |
| `mise.toml` | The CLI tools adopters get, and Python, held below 3.15 while copier supports 3.14 at most (`renovate.json`). Not the Helm floor: it moves only with the supported OpenShift GitOps floor. Not the validator: release-please moves it ([Validator binaries](#validator-binaries)) |
| `mise.upstream.toml` | Go, golangci-lint, helm-unittest and the framework's linters |
| `tools/validator/go.mod` | Go libraries and `govulncheck` |
| `tools/requirements*.txt` | PyYAML, Zensical. The mike fork is bumped by hand |
| `tools/policystack/uv.lock` | The launcher's dependencies. `requires-python` is bumped by hand, within the Pythons copier supports |
| `.github/workflows/` | Actions, by commit SHA |
| `.gitlab-ci.yml` | The mise image, by tag and digest. The yq version is bumped by hand |
| `tools/validator/Makefile` | The CRD source SHAs ([Validator targets](#validator-targets)) |

Updates wait seven days after release and open weekly, except security fixes. `renovate.json` turns
on Renovate's OSV alerts, which read the same Go vulnerability database govulncheck does, so a
vulnerable Go module or Python package gets a `[SECURITY]` PR the same day, `// indirect` Go modules
included. OSV doesn't cover the Go toolchain in `mise.upstream.toml`, so Go patch releases, which
carry the standard library's fixes, skip the wait and the schedule instead.

## Releases

release-please cuts every release from one package, the whole repository, on one tag line `vX.Y.Z`
that holds the framework and every element. On each `main` push the `release` job opens or updates a
release PR; merging it tags the merge commit and creates the GitHub release with the PR's notes.
`.release-please/config.json` configures it; `.release-please/manifest.json` records the last release.

| Counts commits that change | Version written to |
|---|---|
| Anything except `.release-please/`, `docs/`, `values/`, `lib/tests/` and the validator fixtures | `CHANGELOG.md`; the `version` lines marked `x-release-please-version` in `install/Chart.yaml`, `lifecycle/Chart.yaml` and `mise.toml` (the validator binary); the first `X.Y.Z` on each line between `<!-- x-release-please-start-version -->` and `<!-- x-release-please-end -->` in `README.md`, `docs/start/install.md` and `docs/guides/disconnected.md`, prerelease or not, so keep other versions out of those blocks |

The squash commit's type sets the bump: `fix` a patch, `feat` a minor, `!` a major; `docs`, `chore`,
`ci`, `test` and `refactor` release nothing. The scope becomes the note's prefix, so scope an element
change with its name: `feat(odf): add config.flexibleScaling` lists as
`odf: add config.flexibleScaling`. Element `Chart.yaml` versions are never bumped.

!!! warning "Title upstream-only changes `docs`, `ci`, `test` or `chore`"
    `exclude-paths` matches whole directories only, so a `fix` or `feat` touching only upstream-only
    files outside them (`README.md`, `zensical.toml`, `.github/workflows/upstream.yml` and the rest
    of the list in `copier.yml`) cuts a release that changes nothing for adopters.

A release commit carries only its tag: copier records what `git describe --tags` names, so the
launcher refuses a release whose commit has a second tag. A release found broken after it shipped is
listed in `upgrades/blocked.yaml` on `main` ([Blocked releases](reference/launcher.md#blocked-releases)):
a list of entries with `to: v1.2.0`, `message: <reason>` and an optional `fixedIn: v1.2.1`, which
the picker shows as `; use v1.2.1`.
Launcher changes go in `tools/policystack` with tests; run `uv lock` after changing
`pyproject.toml`. A new element needs no release setup: `tools/create-element.sh` adds copier's
answers template.

### Validator binaries

Copies run the validator as a release binary, so every release, prereleases included, carries
`policystack-validator_<os>_<arch>` for linux and darwin on amd64 and arm64, plus `SHA256SUMS`. Once
`release` creates the release, `binaries` builds them from its tag (`CGO_ENABLED=0`) with no token,
and `attach` uploads them with a `contents: write` token, so that token never shares a runner with
the build. `mise.toml` pins the binary by a direct download URL built from its version, and the
release PR moves that version with the rest. Until `attach` finishes, a few minutes after the tag,
`mise install` at that tag fails with a 404. If `binaries` or `attach` failed, re-run the failed
jobs: the upload replaces assets of the same name. If neither ran, check out the tag, run the build
loop from `binaries` in `tools/validator`, then
`gh release upload vX.Y.Z dist/policystack-validator_* dist/SHA256SUMS --clobber`.

### Upgrade steps

An upgrade step is a file in `upgrades/` that the launcher shows, and may apply, when an adopter
updates past the release that first ships it ([Upgrade steps](reference/launcher.md#upgrade-steps)).
The launcher reads `upgrades/` from the release tags; copier never copies it. Add a step in the same
PR as the change:

| The change | The step |
|---|---|
| Renames or moves a values or fleet key | `ops` that rewrite it, plus `manual` for files the launcher can't rewrite |
| Needs something done by hand, such as a command on each hub | Only `manual`, with the exact commands |
| The next release only works once that is done | Add `stop: true`: updates must land on this release first ([Required stops](reference/launcher.md#required-stops)) |
| Nothing for adopters to act on, such as a new optional key | No step |

```yaml title="upgrades/2026-11-10-user-monitoring-retention.yaml"
summary: user-monitoring config.prometheus.retention becomes config.prometheus.retentionTime
files: ["values/**/*.yaml", "fleet/**/*.yaml"]
ops:
  - rename: stack.userMonitoring.config.prometheus.retention
    to: retentionTime
manual: |
  Rename stack.userMonitoring.config.prometheus.retention to retentionTime in the files listed.
```

| Key | Meaning |
|---|---|
| `summary` | Required. One line, shown in the plan |
| `files` | Globs from the repository root. Every match must be under `values/` or `fleet/`; directories and untracked files are skipped |
| `ops` | Applied in order to every file: `rename: <path>` with `to: <new last key>`, or `move: <path>` with `to: <full new path>`. A path is dotted, or a list for keys that contain dots. `*` matches any key and `$N` in `to` is what the Nth `*` matched: `move: stack.*.toggles.*`, `to: stack.$1.toggles.$2.enabled`. A file where no path matches is left alone |
| `stop` | `true` makes the first release that ships the step a required stop |
| `manual` | What to do by hand, printed when a file can't be rewritten. Without `ops`, the plan prints it as `by hand:`, or `before the next release:` with `stop: true` |

- Every element whose `stack.<key>` an op names must move in the same update; `stack.*` names all
  of them. Keys inherited through a YAML `<<` merge aren't matched.
- The launcher refuses the whole update, before writing anything, when a pattern is absolute or
  contains `..`, a match is a symlink or outside `values/` and `fleet/`, a file doesn't parse or
  can't be rewritten without changing other lines, or a target key is already set.
- Name it `YYYY-MM-DD-<topic>.yaml`, dated the day the PR merges. Steps run in file-name order.
- Never rename or delete a shipped step. The launcher matches steps by file name across releases: a
  renamed step runs again (and with `stop: true` makes a second stop), and a deleted one is skipped
  by anyone who updates past it.
- `test_shipped_steps` (`tools/policystack/tests/test_steps.py`) checks every step for known keys, a
  one-line `summary`, and `manual` when there are no `ops`.

## Library changes

policy-library is the Helm library chart every element renders through: `lib/policy-library`, with
helm-unittest suites in `lib/tests`. Each element, `lifecycle/` (`file://../lib/policy-library`),
`tools/sample-element/` and the validator's test chart declare it the same way:

```yaml title="stack/gitops/Chart.yaml"
dependencies:
  - name: policy-library
    alias: stack
    version: "^4.0.0"                              # floor: the lowest 4.x this chart needs
    repository: "file://../../lib/policy-library"  # relative to the chart directory
```

Argo CD's repo server and the validator package `lib/policy-library` into `charts/` (gitignored, like
`Chart.lock`) from the revision they render, so a cluster pinned to a tag renders the library of that
tag, and a library change reaches clusters in the same commit as the elements that use it. Nothing
is published. `version` is a floor: the chart always gets what `lib/` holds, and if that doesn't
satisfy the floor, Helm fails with `can't get a valid version for 1 subchart(s)`, which POLICY060
explains. `make deps` loops over `CHARTS` in `tools/validator/Makefile`: add a new chart outside
`stack/` there.

A library change is one PR:

1. Change `lib/policy-library`, and the elements, validator and docs that depend on it.
2. Bump `version` in `lib/policy-library/Chart.yaml` (`ct lint` fails without it). Patch: a fix,
   changing output only where it was a bug. Minor: a new optional key or define. Major: anything
   removed or renamed, or any other output change for unchanged values
   ([policy-library versions](reference/compatibility.md#policy-library-versions)).
3. An element that needs the new minor raises its floor to `^4.N.0`; the others keep theirs.
4. Run the suites and commit the snapshots (`lib/tests/**/__snapshot__`). A snapshot diff for values
   that don't use a new key makes it a major, unless the PR names the bug the diff fixes.

    ```sh
    helm dependency update --skip-refresh lib/tests/fixtures/policy-stack-test
    untt --strict lib/tests/fixtures/policy-stack-test  # -u rewrites snapshots
    make -C tools/validator validate test
    ```

A major (`!`) moves every floor to `^5.0.0` in the same PR, with the element and values changes it
needs, and adds `5` to the list in `install/templates/_helpers.tpl`, keeping `4`. Both
ApplicationSets pass that list to every Application as `policystack.libraryMajors`, and
policy-library fails the render of a revision whose major the hub's `install/` (at its
`installRevision`) doesn't list: a cluster moved to 5.x fails, naming the fix, on a hub whose
`installRevision` doesn't list `5`, while 4.x clusters keep rendering. `TestTemplatePatch` fails when the list lacks the
current major. To roll back, revert the PR; older fleet revisions keep the library they had.

## Adding a lifecycle engine

An engine is the tool the hub builds a cluster with: `hypershift`, `hive` or `siteconfig`
([Cluster lifecycle](concepts/lifecycle.md)). Each fleet file that sets `hub` gets an Application
`lifecycle-<cluster>` rendering `lifecycle/`, whose `templates/policy.yaml` picks the `stack.<engine>`
block (a component) of `lifecycle/values.yaml` that `install.engine` names and turns on its `present`
or `absent` Policy by `state`. That Policy's templates run in order, one converter each. An engine is
converters, one component and schema keys; the ApplicationSet and fleet keys don't change.

```text
lifecycle/
├── converters/
│   ├── guard.yaml, manifests.yaml, precheck.yaml, # shared by every engine
│   │   detach.yaml, managedcluster.yaml, destroy.yaml
│   └── _hypershift/
│       ├── root.yaml           # the HostedCluster by identity alone
│       ├── credentials.yaml    # pull secret, SSH key, etcd encryption key
│       ├── hostedcluster.yaml  # the cluster: HostedCluster and NodePools
│       ├── ready.yaml          # gate: waits for the rollout
│       └── cleanup.yaml        # deletes what credentials copied, then install.manifests and install.precheck
├── values.yaml                 # stack.hypershift: the present and absent Policies
└── values.schema.json          # install.engine enum and per-engine keys
```

For fixture `hcp-kubevirt`, Policy `present-lifecycle-hcp-kubevirt` runs `guard` (`InformOnly`),
`credentials`, `manifests`, `cluster` and `ready` (`InformOnly`), each suffixed `-hcp-kubevirt`.

1.  **Converters in `converters/_<e>/`.** Without the `_`, policy-library discovers the directory as
    a Policy `<e>` of every component, which fails other engines' renders or ships an extra enforced
    Policy ([Partials](concepts/elements.md#partials-and-reuse)). Shared converters sit directly
    in `converters/` for the same reason. An engine needs `root.yaml` (the object it creates first
    and deletes to destroy the cluster, with only `apiVersion`, `kind`, name and namespace; the
    shared `destroy`, `precheck`, `destroyed` gate and ownership check read it), `credentials.yaml`,
    the cluster converter, a ready gate (`ready.yaml`; Hive's is `installed.yaml`) and `cleanup.yaml`,
    ending with `include "lifecycle.cleanupManifests"`. Read fields that can't change after create
    back from the live object, so a later `version` bump is never rejected:

    ```yaml title="lifecycle/converters/_hive/clusterdeployment.yaml"
    {{ "{{-" }} $releaseImage := dig "spec" "provisioning" "releaseImage" {{ $image | quote }} (lookup "hive.openshift.io/v1" "ClusterDeployment" {{ $c | quote }} {{ $c | quote }}) {{ "}}" }}
    ```

2.  **Ownership** ([Ownership](concepts/lifecycle.md#ownership)). Merge `lifecycle.marker`
    (`lifecycle/templates/_helpers.tpl`) into the root object's annotations, and the ManagedCluster's
    if the engine creates it (Hive writes the marker on it, SiteConfig passes `extraAnnotations`):
    without a root object, the guard falls back to the ManagedCluster, and an unmarked one reads as
    imported, which every step refuses to touch. Start every enforced converter but `manifests` with
    `include "lifecycle.refuse"` before its first object entry. It fails the step in the same
    evaluation as the write, so a stale guard result can't let a step touch a cluster lifecycle didn't
    build, and it makes the step `object-templates-raw` (`TestEnforceIsRaw` checks). An engine that
    can adopt an existing object (SiteConfig's ClusterDeployment) adds a branch to
    `lifecycle.foreign`.

3.  **Component in `values.yaml`.** Copy a `stack.<engine>` block whole and change its `file:`
    paths. Keep `enabled: true` (without it nothing renders and nothing reports an error),
    `suffixTemplateNames: true` (every lifecycle release lands on the hub, where unsuffixed template
    names collide), `file:` on every template (there is no `converters/present/`), the template names
    (`TestOwnership` finds the guard and skips `ready` and `manifests` by name) and `orderManifests`,
    which makes each step wait for the one before,
    and `default.remediationAction: enforce` with gates named `guard`, `ready`, `detached` and
    `destroyed`, which `templates/policy.yaml` makes `InformOnly`. No `pruneObjectBehavior`: it lets a
    Policy delete a cluster.

4.  **Schema.** Add `<e>` to the `install.engine` enum in `values.schema.json` (POLICY090 fails while
    the enum and the `stack` keys differ). For engine settings, add an `install.<e>` object and an
    `allOf` entry that requires its keys when `engine` is `<e>` and sets `maxProperties: 0`
    otherwise, as `hive` and `siteconfig` do. `install` allows no other keys, so until then a fleet
    file setting `install.<e>` fails the render.

5.  **Validator.** Add a present and an absent fixture, also to `TestLoadDir_testdata`,
    `TestResolve_testdata` and the [fixture list](develop/validation.md#fixtures). For POLICY081
    `one or more API resources are not installed`, add the looked-up kind's CRD to
    `lifecycle/schemas/` ([Schemas](develop/elements.md#schemas)); a hub template that `index`es into
    a hub object also needs it in `hubObjects` (`internal/acmtemplates/acmtemplates.go`). Add a
    `TestOwnership` row and an `<e>_test.go` in `internal/acmtemplates`: profiles and element test
    cases never reach `lifecycle/`.

6.  **Engine-specific code.** `lifecycle.releaseImage` picks `-x86_64` for `siteconfig`, `-multi`
    otherwise. POLICY052 checks only that a pinned revision has `lifecycle/converters/_hypershift/`,
    so a fleet file pinned before the new engine fails to render, caught only when that file changes
    (POLICY053). POLICY051 reads only `install.siteconfig.nodes`.

7.  **Docs.** An example in [Building clusters](guides/lifecycle.md), a row in
    [Pick an engine](concepts/lifecycle.md#pick-an-engine), and its tab or column in every table of
    [Lifecycle keys](reference/lifecycle.md).

An engine that upgrades from the hub writes `version` into its objects on every evaluation, as
`hypershift` does; one that only installs reads it back after create and leaves upgrades to the
`upgrade` element ([OpenShift upgrades](guides/upgrades.md)).

## Docs layout

Write for a first-time reader: model first, every rule with its reason, worked examples, failure
modes. Explain a concept in full on one page and link it everywhere else.

| Section | Holds |
| ------- | ----- |
| Home (`index.md`) | What PolicyStack is, the diagram, where each section starts |
| Get started (`start/`) | The path from an empty hub to the first configured cluster, in order |
| Concepts (`concepts/`) | How PolicyStack works and why, in reading order. No procedures |
| Guides (`guides/`) | One operator task per page, linking Concepts and Reference |
| Elements (`elements/`) | One page per `stack/<el>` that needs more than its README. No settings tables |
| Develop (`develop/`) | Writing, previewing and validating elements |
| Reference (`reference/`) | Complete key, rule and workflow tables, each opening with what it is for. No narrative |
| Contributing (`contributing.md`) | Changing PolicyStack itself |

- Element READMEs (`stack/*/README.md`) are generated ([Hooks](reference/ci.md#hooks)) and live only
  on GitHub. An element with a page here sets `home:` in its `Chart.yaml` to the page URL.
- A new page needs a `nav` entry in `zensical.toml`, and a moved page or section a `redirect_maps`
  entry. Strict mode checks neither `nav`, absolute links nor the content of included snippets.
- `reference/rules.md` includes the rules section of `tools/validator/README.md`, where a relative
  link would break on one side: use absolute `https://policystk.io/...` URLs there.
- Preview from the repo root, where snippet paths resolve: `zensical serve` (restart it after
  editing the README rules table), or `zensical build --strict` as CI runs it.
