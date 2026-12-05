# CI workflows

The GitHub Actions workflows in `.github/workflows/` that check your fleet repository. copier copies
them with the framework and framework updates change them, so don't edit them
([Tiers](compatibility.md#tiers)). The checks that cover real clusters are the `fleet/` pass of
[`validate`](#policy-validate) and [Render Diff](#render-diff); the rest guard the framework. A
repository on GitLab runs the same checks from `.gitlab-ci.yml` ([GitLab CI](#gitlab-ci)).

| Workflow | Trigger | Fails when |
| -------- | ------- | ---------- |
| [CI](#ci) (`ci.yml`) | Every PR and `main` push | A hook or the [secret scan](#secret-scan) fails, or [`validate`](#policy-validate): a validator error, a failing element test case, a bad fleet pin, a broken install chart |
| [PR Title](#pr-title) (`pr-title.yml`) | Every PR, title edits included | The title is not a Conventional Commit |
| [Render Diff](#render-diff) (`render-diff.yml`) | PRs into the default branch changing `stack/`, `lifecycle/`, `lib/`, `install/`, `values/`, `values.yaml`, `fleet/`, `tools/validator/`, `mise.toml` or Render Diff itself | Never: it only comments, and only when `fleet/` has files |

A new push to a PR cancels its running CI and Render Diff. CI can also be started from the Actions
tab. Upstream PolicyStack runs two more workflows that copier leaves out
([Upstream CI](../contributing.md#upstream)).

## Required checks

A required check is one GitHub won't let a PR merge without. Rulesets live in the repository
settings, not in the files copier copies, so your repository has none until you add one: until then
a red PR still merges, and anyone with write access can change what every cluster runs. Set this up
once your first cluster works ([First cluster](../start/first-cluster.md)):

1.  Protect `fleet/` with your own `CODEOWNERS`. A fleet file decides which revision and layers a
    cluster reads, and one with `hub:` and `state: absent` makes the hub delete that cluster
    ([Cluster lifecycle](../concepts/lifecycle.md)). Clusters pinned to a branch also take every
    merge to `values/` and `stack/` on it, so if production follows `main`, own those paths too, or
    pin production to tags ([Choosing a pin](../guides/rollout.md#choosing-a-pin)).

    ```text title=".github/CODEOWNERS"
    /fleet/ @<org>/<team>
    ```

    The team needs write access. To protect only production, own `/fleet/prod-*.yaml` and
    `/fleet/hubs/` instead.

2.  Add a branch ruleset on the default branch (**Settings > Rules > Rulesets**):

    - Require a pull request with code owner review.
    - Require the status checks `ci` and `pr-title`. Type each name into **Add checks**: the list
      suggests only checks that have already run.
    - Block force pushes and deletion.

`ci` is the last job in `ci.yml`. It always runs and fails if any job it needs failed, was cancelled
or was skipped ([alls-green](https://github.com/re-actors/alls-green)). A new job goes in its
`needs`, not in the ruleset.

!!! warning
    The ruleset matches checks by job name, so renaming `ci` or `pr-title` leaves PRs waiting on a
    check that never reports. The same happens to a required check whose workflow `on.paths` skips,
    which is why no gating workflow has a `paths` filter.

Label and `openshift-gitops` Secret rights also change what a cluster runs ([Labels](fleet.md#labels)).

## CI (`ci.yml`) { #ci }

| Job | Runs |
| --- | ---- |
| `lint` | `prek run --all-files --show-diff-on-failure`: the [hooks](#hooks), with only their tools installed from `mise.toml`. On a PR, then the [secret scan](#secret-scan) of the PR's commits |
| `validate` | The [validator](#policy-validate), once per Helm version |
| `ci` | The required check over `lint` and `validate` |

Tool versions, the validator's included, come from `mise.toml`.

### Hooks

prek is a pre-commit-compatible hook runner, installed by `mise install`. It reads
`.pre-commit-config.yaml`; you don't need pre-commit itself.

| Hook | Checks |
| ---- | ------ |
| `check-yaml`, `trailing-whitespace`, `end-of-file-fixer`, `check-merge-conflict`, `check-added-large-files` | prek builtins. `check-merge-conflict` runs with `--assume-in-merge`, so it also fails conflict markers committed after an update |
| `gitleaks` | Staged changes, for secrets ([Secret scan](#secret-scan)). Never the whole tree, even under `--all-files` |
| `element-readmes` | Regenerates `stack/*/README.md` with `tools/doc-generator.py` (`uv run`), except for elements with a `.copier-answers.yml`, whose README is upstream's ([Element reference](../develop/elements.md#element-reference)) |

Every builtin but `check-merge-conflict` skips `templates/`, `converters/` and `__snapshot__/`, which are
YAML only once rendered. Every hook skips `tools/validator/crds/`.

Upstream also lints its own workflows, scripts and Python (actionlint, zizmor, shellcheck, ruff) from
`.pre-commit-config.upstream.yaml`, which copier leaves out. Those files are framework, so your
repository doesn't lint them, and a workflow or script you add yourself isn't linted either.

A hook that rewrites a file (`trailing-whitespace`, `end-of-file-fixer`, `element-readmes`) fails. Commit what it wrote:

```sh
mise run lint          # prek run --all-files, as CI runs it; rewrites what it can
git add -u             # stage the rewritten files; add a new element's README by path
prek install           # optional: run the hooks on every commit
```

### Secret scan

[gitleaks](https://github.com/gitleaks/gitleaks) looks for credentials: API keys, tokens, private
keys and base64 `data` in Secret manifests. A plaintext `stringData` value is caught only when it
looks like a key. Rules are gitleaks' defaults plus the allowlist in `.gitleaks.toml`; there are no
PII, IP address or email rules, because values hold them.

| Where | Scans |
| ----- | ----- |
| `lint` job, PRs only | Every commit between the PR's base and head, merges diffed against their first parent, so a conflict resolution counts |
| `gitleaks` hook | Staged changes, at commit time after `prek install` or under `prek run`. CI stages nothing, so there it scans nothing |

A secret one commit adds and a later one removes still fails the PR: it stays in the branch history.
Rotate it, then rewrite the branch. Pushes to the default branch aren't scanned, so without the
[ruleset](#required-checks) a direct push is never scanned. Locally:

```sh
gitleaks git --log-opts="--diff-merges=first-parent origin/main..HEAD" --redact
```

!!! warning "Redaction"
    `--redact` hides the secret in the log, but a match that spans lines, such as a Secret manifest
    from `kind: Secret` to `data:`, prints its other lines as they are, `stringData` values included.

??? note "False positives"
    `.gitleaks.toml` is framework, so don't edit it. End the line with a `# gitleaks:allow` comment.
    Inside a block scalar (`|` or `>`), where a comment would become part of the value, add the
    finding's `<file>:<rule>:<line>` from the scan output to `.gitleaksignore` at the repository
    root, one per line, such as `values/clusters/prod.yaml:generic-api-key:12`. It stops matching
    when the line moves.

### Validate { #policy-validate }

The `validate` job runs the [validator](../develop/validation.md): `make -C tools/validator validate`,
every pass ([What `validate` runs](../develop/validation.md#what-validate-runs)). Findings are
annotated on the PR at the file and line to fix, a failing element
[test case](../develop/elements.md#tests) at its entry in `tests.yaml`. Errors fail the job, warnings
only annotate. mise downloads Helm and the `policystack-validator` binary from the release
`mise.toml` pins; beyond that the job needs no network: the
[CRDs](../develop/validation.md#crd-schemas) are committed. Upstream, which has the validator's
source, builds it with Go instead.

In your repository the `fleet/` pass adds three checks, each defined in
[Validator rules](rules.md#rules):

| Rule | Fails the PR when |
|---|---|
| POLICY052 | A fleet file's `revision` or a hub file's `installRevision` doesn't resolve, lacks what the file uses, or is on a framework release its hub can't render. The pass renders the PR's tree, not each pin, so what a pinned cluster gets is in [Render Diff](#render-diff) |
| POLICY053 | A changed fleet file pins a commit that fails to render or fails a safety rule |
| POLICY071 | `install/`, which every hub syncs, is broken. Checked once `fleet/` has a file |

The job runs twice, as two checks:

| Check | Helm | Fails `ci` |
|---|---|---|
| `validate (helm floor)` | 3.18.4 from `mise.toml`, what OpenShift GitOps 1.18, the oldest PolicyStack supports, bundles: a pass means the hub renders it too | Yes |
| `validate (helm 4.2.1)` | 4.2.1, the next GitOps Helm | No (`continue-on-error`) until Argo CD 3.5 ships in OpenShift GitOps or Helm 3 reaches end of life on 2027-02-10, whichever comes first |

## PR Title

Squash merges make the PR title the commit subject, so it must match:

```text
<type>(<scope>)!: <subject>
```

`type` is one of `feat fix docs chore ci refactor test perf build revert`. `(<scope>)` (lowercase,
digits, `-`) and `!` (breaking) are optional.

```text
feat(validator): real POLICY080       # ok
fix!: rename hubName                  # ok
feat(odf): breaking: rename config.pools  # ok: preview break, a minor
Revert "feat: add metallb"            # fails: retitle to revert: feat: add metallb
```

Editing the title re-runs the check. Upstream, the titles drive releases
([Releases](../contributing.md#releases)); in your repository they only keep history readable. If
you don't want the check, drop `pr-title` from your ruleset.

## Render Diff

Comments on the PR with what the merge changes in each `fleet/` cluster's rendered Policies, and in
each hub's `install/`. Upstream ships no fleet files, so it acts only in your repository. It never
blocks a merge and runs no rules: findings come from [`validate`](#policy-validate).

```markdown
### Fleet render: 4 cluster(s) change

> [!WARNING]
> `edge-3` pins `v1.4`, which is not a tag, branch or commit. Merging stops Argo CD from generating Applications for every cluster until it is fixed.

| Cluster | Revision | Changes |
|---|---|---|
| `prod-east-1` | `main` | user-monitoring: 1 Policy changed<br>metallb: 1 Policy added, 1 Policy removed<br>metallb: removes Policy `config-metallb-prod-east-1` |
| `nonprod-west-1` | `v1.0.0` → `main` | metallb: **render failed** |
| `edge-2` | new at `main` | 6 elements, 21 objects added |
| `acm-dc1` (hub) | `hubs-2026-11` → `hubs-2026-12` | installRevision `hubs-2026-11` → `hubs-2026-12`<br>install/: 1 ClusterRole changed |
```

### What it renders

`.github/scripts/render-diff.sh` renders each fleet file at its own `revision`, resolved as POLICY052
does, before and after the merge, with the [injected values](../develop/validation.md#injected-values),
and `lifecycle/` for fleet files that set `hub`. A cluster is rendered only when its resolved commit
or its fleet file changes: one pinned to `main` or `HEAD` shows the PR's changes, one pinned to a tag
only the PR's edits to its fleet file. Each hub file also renders `install/` at its
`installRevision` (`HEAD` without one), listed as `install/: ...` in the hub's row when the resolved
`install/` differs ([Install chart](../guides/upgrading.md#install-chart)).

!!! note "Removed is not deleted"
    An object `install/` stops rendering lists as removed but stays on the hub: every install object
    carries `Prune=false,Delete=false`. Delete it by hand once nothing uses it.

### Reading the comment

Below the table, each cluster gets a collapsed block with a diff per changed element, or the Helm
error. An element that fails the same way on both sides is not listed; an added or removed cluster
shows totals only.

| Text | Means |
|---|---|
| `render fixed` | The element failed at the cluster's revision before the merge and renders now |
| `removes Policy` | A Policy the merge deletes from the hub. A rename counts: ACM names can't change, so a renamed Policy is recreated and starts its compliance history over |
| Warning: a `revision` doesn't resolve or the fleet file doesn't load | Merged, the ApplicationSet can't build its Application list: it deletes nothing, but no change reaches any cluster until the file is fixed ([Generators](../concepts/architecture.md#generators)) |
| Warning: an `installRevision` is not a commit with `install/` | The hub's `policystack` Application can't sync, so no `install/` change reaches that hub |

No fleet files, or no changed render, means no comment. The comment is sticky: a later push that
changes nothing deletes it. Comments stop near 60,000 characters; the full patch is the run's
`render-diff.patch` artifact. A PR from a fork gets a read-only token, so the result goes to the job
summary. Rendering takes about 30 seconds per distinct commit.

## GitLab CI

copier copies `.gitlab-ci.yml` into every repository next to `.github/`; each platform ignores the
other's files. It is framework, so don't edit it. It runs the checks above with the same commands
and `mise.toml` versions, Helm and the validator binary included, in `ghcr.io/jdx/mise` pinned by
tag and digest, plus `make`, `jq` and `openssl` from the image's Debian release and a pinned yq.
GitLab caches the tools in `.mise/` per job, keyed on `mise.toml`.

| Job | Pipelines | Same as | Fails the pipeline |
| --- | --------- | ------- | ------------------ |
| `validate` | Every MR, every push to the default branch, **Build > Pipelines > New pipeline** | [`validate (helm floor)`](#policy-validate), Helm 3.18.4 | Yes |
| `validate (helm 4.2.1)` | The same | `validate (helm 4.2.1)`, the advisory check | No (`allow_failure`) |
| `gitleaks` | Every MR | The [secret scan](#secret-scan) of every commit in the MR | Yes |
| `render-diff` | MRs into the default branch that change the paths in [Render Diff](#render-diff) but `tools/validator/`, `.gitlab-ci.yml` included | [Render Diff](#render-diff), as an MR note | No (`allow_failure`) |

The [hooks](#hooks) and [PR Title](#pr-title) don't run on GitLab; run the hooks locally with
`mise run lint`, or on every commit after `prek install`. The pipeline's own status is the gate, with no `ci` job. **Settings > CI/CD >
General pipelines > Auto-cancel redundant pipelines** cancels an MR's running pipeline on a new push.

??? note "Differences from GitHub"
    - Validator findings print in the job log, not as inline annotations.
    - The runner fetches only the pipeline's commit and branch, so `validate` and `render-diff` first
      fetch every branch and tag, which fleet pins resolve against.
    - GitLab Free runs an MR pipeline on the MR's last commit, not merged with its target, so
      `validate` and `render-diff` merge the MR into the target's tip themselves. On a conflict,
      `validate` fails and `render-diff` warns: resolve it and push.
    - A fork's MR pipeline runs in the fork: `validate` resolves pins against the fork's branches and
      tags, and `render-diff` doesn't run. Change `fleet/` from a branch in your project.
    - The full patch is the job's `render-diff.patch` artifact, behind the note's **Full patch** link.
      The note says "PR": it comes from the GitHub comment's script.

### Merge gate

GitLab has no named required checks. Set up once, on any tier:

1. **Settings > Merge requests > Merge checks**: turn on **Pipelines must succeed**. A pipeline that
   passed with warnings counts, so the advisory jobs don't block.
2. **Settings > Repository > Protected branches**: on the default branch, **Allowed to push and
   merge** **No one**, **Allowed to merge** **Maintainers**. Every change then arrives through an MR,
   so `gitleaks` scans every commit.

!!! warning "GitLab Free can't require review"
    Required approvals and code owners need GitLab Premium or Ultimate, and GitLab reads
    `CODEOWNERS` from the root, `docs/` or `.gitlab/`, never `.github/`. On Free, anyone allowed to merge can merge an MR nobody else has read,
    `fleet/` changes included: review comes down to your Maintainers' discipline.

### Render Diff token

GitLab's job token can't write MR notes, so without a token of its own the result is only in the job
log.

1. Create a token with the `api` scope and the **Reporter** role on the project: a project access
   token (**Settings > Access tokens**) on Self-Managed, Dedicated or GitLab.com Premium; on
   GitLab.com Free, a personal access token of a service account (GitLab 18.11 or later) added to
   the project as **Reporter**.
2. **Settings > CI/CD > Variables**: add it as `RENDER_DIFF_TOKEN`, **Masked**, not **Protected**:
   MR pipelines from unprotected branches never get protected variables.

The note is sticky: later pushes update it, and a run that finds no change deletes it. The job runs
only while the MR changes a path it watches, so if a later push reverts every such change, delete the
note by hand.

!!! danger "Who can read the token"
    The MR's own `.gitlab-ci.yml` decides what its jobs run, and every job gets the variable, so
    anyone who can push a branch can read the token. The Reporter role keeps it from doing more than
    such a member can, but a copied token outlives their membership: give it an expiry date and
    rotate it when someone loses push access. A member who runs a fork's pipeline in your project
    hands the fork's `.gitlab-ci.yml` your variables, the token included.

## Dependencies

Your repository runs no dependency bot. Tool, validator, Python package and Action pins reach you
with framework updates ([Upgrading PolicyStack](../guides/upgrading.md)); upstream bumps them
([Dependencies](../contributing.md#dependencies)).
