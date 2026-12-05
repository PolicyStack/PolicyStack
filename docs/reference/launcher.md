# Launcher

The launcher, `tools/policystack`, creates your repository, adds elements to it and updates it to
newer upstream releases. It runs copier in process, one copy per scope (the framework, or one
element), and records each in that scope's `.copier-answers.yml`
([Answers files](../guides/upgrading.md#answers-files)). This page lists its commands, flags, exit
codes, the state it keeps, the `upgrades/` formats upstream writes for it, release candidates,
and copier without the launcher. Walkthroughs:
[Installation](../start/install.md#create-your-repository) and
[Upgrading PolicyStack](../guides/upgrading.md).

## Requirements

| Needs | Why |
|---|---|
| [mise](https://mise.jdx.dev) | Runs uv for the first run, `install` ([Create your repository](../start/install.md#create-your-repository)). In your repository, installs uv and Python at the versions `mise.toml` pins (`mise install`), and runs the tasks below |
| make | `mise run validate`, and so `mise run update`, run the validator through `tools/validator/Makefile` |
| git 2.43 or later | `git merge-file --object-id`, used to carry your edits into files upstream renamed. Not checked at start |
| Network access to upstream's Git and to PyPI | Upstream through `git`, so `url.insteadOf` mirrors apply. PyPI on the first run, where uvx installs copier 9.19.1 and the other packages `tools/policystack/pyproject.toml` pins into uv's cache, and once in your repository, where uv installs what `tools/policystack/uv.lock` pins into `tools/policystack/.venv`. Without either: [Workstation](../guides/disconnected.md#workstation) |

Tested on Linux only.

## Tasks

| Task | Runs |
|---|---|
| `mise run ps -- <command> [args]` | The launcher. The `--` stops mise from reading the launcher's flags |
| `mise run update [args]` | `ps update [args]`, then `validate` only if the update exited `0`. Non-zero if either fails |
| `mise run validate` | `make -C tools/validator validate BASE_BRANCH="${BASE_BRANCH:-main}"` ([Running it](../develop/validation.md#running-it)) |

mise runs every task from the directory that holds `mise.toml`, wherever you call it.

## Commands

### install

```text
policystack install [--src URL] [--to vX.Y.Z] [--pre] [--elements a,b] [--examples values/x.yaml,...]
                    [--hub NAME] DIR
```

Your repository doesn't exist yet, so `install` runs through uvx, straight from an upstream release
tag ([Create your repository](../start/install.md#create-your-repository)). `DIR` is relative to
the directory you run it from.

| Flag | Default | Effect |
|---|---|---|
| `DIR` | Required | The new repository. Must be empty or absent, and not inside a Git work tree |
| `--src` | `https://github.com/PolicyStack/PolicyStack.git` | Upstream. Recorded as `_src_path` in every answers file. To use a mirror, keep this default and rewrite it with `url.insteadOf`. copier reads a URL as git only if it ends in `.git` (or starts `git@`, `git://` or `git+`), so another URL fails with `Local template must be a directory` |
| `--to` | A picker; without a terminal, the newest release that isn't blocked | The release to copy. May name a prerelease, `vX.Y.Z-rc.N`, without `--pre` |
| `--pre` | Off | Also list prereleases in the picker, and take the newest of them as the default without a terminal |
| `--elements` | A picker. Required without a terminal; may be `''` | Comma-separated elements |
| `--examples` | A picker; without a terminal, none | Comma-separated files from upstream's `values/` |
| `--hub` | A prompt; without a terminal, none. May be `''` for none | The hub's `hubName`. Writes `fleet/hubs/<hub>.yaml` containing only `revision: main`, and `values/clusters/<hub>.yaml` turning the `gitops` `instance` and `link` Policies off ([Add the hub's fleet file](../start/install.md#add-the-hubs-fleet-file)) |

It copies the framework, then each element in its own scope: `acm`, `gitops` and `upgrade`
(always, locked in the picker), the ones you picked, every element a picked example file names
under `stack`, turned on (`stack.<key>.enabled: true`) or only configured, since POLICY035 fails a
key that names a missing element, and every hard dependency of those, transitively
([Dependencies](#dependencies)). The summary prints a `+ <element> enabled by <file>`,
`+ <element> configured by <file>` or `+ <element> needed by <element>` line for each element you
didn't pick; `acm`, `gitops` and `upgrade` get none. The picked example files are copied byte for
byte and are yours from then on. Then `git init -b main` and one commit,
`chore: PolicyStack <tag>`, which also holds the hub's two files when `--hub` named one: its fleet
file, which lists no layers, and its own layer `values/clusters/<hub>.yaml`, unless you picked that
path as an example file, which is then yours as copied
([Hub file](fleet.md#hub-file)). The summary prints `hub fleet file: fleet/hubs/<hub>.yaml
(revision: main)` and `hub values file: values/clusters/<hub>.yaml (gitops instance and link off)`
for them. Nothing is pushed.

A cluster reads `values/clusters/<name>.yaml` last without listing it, so each picked cluster file
gets a `note:` line in the summary:

| Note | When |
|---|---|
| `note: the hub applies values/clusters/<name>.yaml at bootstrap, no PR` | `<name>` is the `--hub` name |
| `note: values/clusters/<name>.yaml applies to <name> once fleet/<name>.yaml exists` | Any other `<name>`. With `--hub`, it adds `; POLICY052 warns until then`: `validate` runs once `fleet/` has a file |

A failure or Ctrl-C before the commit removes `DIR`. After the commit it prints
`created DIR: one commit on main, nothing pushed.` and `Next:`, the rest of
[Installation](../start/install.md#create-your-repository) as numbered steps:

| Step | Text |
|---|---|
| 1 | `cd DIR && mise trust && mise install` |
| 2 | Without a hub name only: `write fleet/hubs/<hub>.yaml and values/clusters/<hub>.yaml, and commit them:` and the URL of [Add the hub's fleet file](../start/install.md#add-the-hubs-fleet-file) |
| 3 | `git remote add origin <your repository URL> && git push -u origin main` |
| 4 | `protect the repository:` and its URL |
| 5 | `unless the hub already runs ACM, install the operators:` and its URL |
| 6 | `private repository only, give Argo CD its secret:` and the URL of [Install PolicyStack](../start/install.md#install-policystack) |
| 7 | The two lines of the [bootstrap command](../start/install.md#install-policystack) joined into one with `&&`, as shown below |
| Last | `enroll a cluster:` and the URL of [First cluster](../start/first-cluster.md) |

The bootstrap step, with `<hub>` the `--hub` name if one was given:

```text
oc delete applicationset policystack-install -n openshift-gitops --cascade=foreground --ignore-not-found && helm template policystack ./install --show-only templates/install.yaml --set-string hubName=<hub> --set-string gitRepo=<your repository URL> | oc apply -f -
```

With a hub name, the hub's files are already in the first commit: step 2 is left out and the steps
after it move up by one. The files come before the push because the bootstrap reads the fleet file
from the default branch and creates nothing until it is there.

Each URL opens that section in the docs of the installed release,
`https://policystk.io/<X.Y>/start/...`, with `<X.Y>` the release's major and minor; a prerelease
links `dev`.

`--hub` is checked first, before anything is fetched or written. It must be a lowercase DNS label
of at most 30 characters, the [naming budget](../concepts/policies.md#naming-limits), and not
`null`, which a fleet file reads as no value (`hubName: null`):

```text
policystack: hub 'Hub-East': hubName is a lowercase DNS label of at most 30 characters (a-z, 0-9 and '-', starting and ending with a letter or digit)
policystack: hub null: `hubName: null` in a fleet file reads as no value; pick another name
```

The prompt applies the same check as you type and strips spaces around the answer. `--hub` is
taken as given, so `--hub ' hub-east'` is refused.

### add

```text
mise run ps -- add [element...]
```

Copies elements, plus every hard dependency not already in `stack/`, at the framework's release,
the `_commit` in `/.copier-answers.yml`. Without names it opens a picker of the elements you don't
have; without a terminal, names are required. One commit on the branch you are on,
`feat: add <elements> (<tag>)`. To copy an element without the launcher:
[Without the launcher](#without-the-launcher).

Refuses: an element already in `stack/`, an unknown name (with the closest match), and an element
that first ships after your framework's release, naming that release:

```text
policystack: newel first ships in v1.1.0; update the framework first: mise run update --to v1.1.0
```

### update

```text
mise run ps -- update [--to vX.Y.Z] [--pre] [element...]
```

| Argument | Default | Effect |
|---|---|---|
| `--to` | A picker. Required without a terminal | The release to move to. Your current release updates only elements behind the framework. May name a prerelease without `--pre` |
| `--pre` | Off | Also list prereleases in the picker. From a prerelease, the releases after it are listed either way |
| `element...` | A picker of the changed elements, all ticked; without a terminal, every changed element | Elements to update. The framework always moves |

An element is changed when a file of it differs upstream between its `_commit` and the target, or
when the target is a new major. Each plan row:

| Text | Means |
|---|---|
| `N files changed` | Files upstream added, changed, renamed or deleted in that scope between your release and the target |
| `you modified M` | Files copied at your release that you have edited or deleted since |
| `K overlap -> may conflict` | Files in both counts |
| `BREAKING` | A commit touching the scope has `!` or a `breaking:` subject ([Versions](compatibility.md#versions)) |

An element must move, and is locked in the picker, when the target is a new major or when a pending
upgrade step rewrites its keys. Naming a subset that leaves one out is refused.

The plan also lists pending [upgrade steps](#upgrade-steps) and the files they rewrite, unchanged
elements, elements removed or added upstream, elements you wrote, missing hard dependencies, and
this note:

| Note | When |
|---|---|
| `major release: follow docs/guides/upgrading.md#majors` | The target is a new major ([Majors](../guides/upgrading.md#majors)) |

Refuses, before any change:

- Any uncommitted change or untracked file in the repository, unmerged paths, or a conflict marker
  (a line starting `<<<<<<< `) committed in any file.
- A target that is blocked, past a required stop, or not a release or prerelease after yours.
- A release tag that moved upstream since this machine last fetched it, or a release commit that
  carries a second tag ([Releases](../contributing.md#releases)).
- Branch `policystack/update-<tag>` existing while you are not on it.
- On a major, a tracked element upstream removed. Delete it, or only its answers file to keep it as
  yours, commit, and rerun.
- An upgrade step that can't be applied to every file it matches.

## Dependencies

Some elements depend on another: `odf`, for one, waits on Policies of `storage-nodes`. A hard
dependency is an `element:` named by a policy that doesn't ship `enabled: false`. `install` and
`add` copy every hard dependency with the element that needs it, transitively
(`+ storage-nodes needed by odf`).

A dependency named only by a policy that ships disabled is not copied: `loki`'s optional policies
wait on `coo` and `logging`, and the summary lists them under `not added`. Once a layer a fleet
file lists turns such a policy on without its element, CI fails it with
[POLICY011](rules.md), naming the element; add it then with `add`. POLICY011 runs only for the
clusters in `fleet/` ([What `validate` runs](../develop/validation.md#what-validate-runs)).

`update` copies no dependencies. For each element it updates, the plan prints
`note: <element> at <tag> needs: mise run ps -- add <missing>` when the new release needs one you
don't have, and a `note:` for the optional ones.

## Exit codes

| Exit | Meaning |
|---|---|
| `0` | Done, or nothing to update |
| `1` | Refused before any change; you answered no at `Proceed?`; copier refused; or `update` paused on conflicts. Scopes committed before the pause stay on the branch. Under mise, `[ps] ERROR task failed` follows |
| `2` | Bad arguments |
| `130` | Ctrl-C. The scope in progress is put back; `install` removes `DIR` |

## Branch and commits

`update` creates branch `policystack/update-<tag>` from the branch you are on and commits there, in
this order. It never pushes.

| Commit | Holds |
|---|---|
| `chore(policystack): upgrade steps for <tag>` | Files under `values/` and `fleet/` that upgrade steps rewrote |
| `chore(policystack): update framework to <tag>` | Every framework file and `/.copier-answers.yml`. Never `stack/`, `values/` or `fleet/` |
| `chore(policystack): update <element> to <tag>` | `stack/<element>/` only. One per element |

Rerun on that branch after a stop, and it continues with the scopes left
([Resolving conflicts](../guides/upgrading.md#resolving-conflicts)). If the update is refused or
interrupted before its first commit, the launcher switches back to the branch you were on and
deletes the new one.

## State

| Path | Holds |
|---|---|
| `$XDG_CACHE_HOME/policystack/<hash>.git`, default `~/.cache/policystack/` | A bare copy of upstream's tags, one per upstream URL. Fetched without force or prune, so a release tag that moved upstream is refused for as long as it lives. Delete it only if the moved tag is right |
| `.git/policystack-update` | Written while a scope is applied and removed after. If the run is killed, the next run refuses and prints the `git reset` and `git clean` that undo the half-applied scope |
| `tools/policystack/.venv` | The launcher's Python environment, made by uv. Ignored by Git |

## Upgrade steps

A release that renames or moves a values key can ship a step that rewrites your `values/` and
`fleet/` on the update branch, as its own commit for you to review. A release that needs something
done by hand, such as a command on each hub, ships a step with only `manual`, which the plan prints.
Steps are upstream files, `upgrades/<name>.yaml`, read from the release tags; copier doesn't copy
them into your repository. A step is pending when the target has it and your current release
doesn't. Pending steps run in file-name order, all in memory, before anything is written. A release
without `upgrades/` has no steps. When to write one: [Contributing](../contributing.md#upgrade-steps).

```yaml title="upgrades/2026-11-10-user-monitoring-retention.yaml"
summary: user-monitoring config.prometheus.retention becomes config.prometheus.retentionTime
files: ["values/**/*.yaml", "fleet/**/*.yaml"]
ops:
  - rename: stack.userMonitoring.config.prometheus.retention
    to: retentionTime
manual: |
  Rename stack.userMonitoring.config.prometheus.retention to retentionTime in the files listed.
```

A step with only `manual` changes no file. With `stop: true` the plan prints it as
`before the next release:`, and the release that first ships it becomes a required stop:

```yaml title="upgrades/2026-12-01-install-pointer.yaml"
summary: hubs replace the Helm release policystack with the install pointer, ApplicationSet policystack-install
stop: true
manual: |
  Ignore any "hub chart changed" helm upgrade note. After merging this update, on every hub:
  ...
```

| Key | Meaning |
|---|---|
| `summary` | Required. One line, shown in the plan |
| `files` | Globs from the repository root, such as `values/**/*.yaml`. Every match must be under `values/` or `fleet/`. Directories and untracked files are skipped |
| `ops` | Applied in order to every file. `rename: <path>` with `to: <new last key>`, or `move: <path>` with `to: <full new path>`. A path is dotted, or a list for keys that contain dots. `*` matches any key; `$N` in `to` is what the Nth `*` matched: `move: stack.*.toggles.*`, `to: stack.$1.toggles.$2.enabled`. A file where no path matches is left as it is |
| `stop` | `true` makes the first release that ships this step a [required stop](#required-stops) |
| `manual` | What to do by hand. Printed when a file can't be rewritten. A step without `ops` changes nothing, and the plan prints `manual` as the instruction: `by hand:`, or `before the next release:` with `stop: true` |

Only the changed key is edited: comments, quoting, blank lines and the rest of the file stay as they
were. Every element whose `stack.<key>` an op names must move in the same update (`stack.*` names all
of them). Keys inherited through a YAML `<<` merge are not matched.

The whole update is refused, before anything is written, when a pattern is absolute or contains
`..`, a match is a symlink or outside `values/` and `fleet/`, a file doesn't parse or can't be
rewritten without changing other lines, or a target key is already set.

## Blocked releases

A release found broken after it shipped can't be fixed in place, because tags never move. Upstream
lists it in `upgrades/blocked.yaml` of a later release instead. The launcher reads the file at the
newest release, shows each listed release with its reason, and refuses it as a target for `install`
and `update`.

```yaml title="upgrades/blocked.yaml"
- to: v1.2.0
  message: odf on v1.2.0 waits on newel forever
  fixedIn: v1.2.1 # optional; shown as "; use v1.2.1"
```

## Required stops

`update` must land on each required stop before going further. Later releases show
`update to <stop> first (required stop)` and can't be picked. `install` ignores stops.

- The last release of each major: majors are taken one at a time
  ([Majors](../guides/upgrading.md#majors)).
- The first release that ships a step with `stop: true`.

A blocked release is never a stop. For a major, the stop moves to the newest release of that major
that isn't blocked.

## Release candidates

A prerelease, `vX.Y.Z-rc.N`, is for trying a release before it ships; the [contract](compatibility.md#versions) doesn't cover it. Run the launcher from the candidate, and name it:

```sh
mise x uv@0.13 -- uvx --python 3.14 \
  --from 'git+https://github.com/PolicyStack/PolicyStack.git@v1.0.0-rc.3#subdirectory=tools/policystack' \
  policystack install --to v1.0.0-rc.3 ~/<repo> # (1)!
```

1.  Or `--pre` in place of `--to v1.0.0-rc.3`, to pick among candidates and releases. A candidate must ship `tools/policystack`; `v1.0.0-rc.1` and `v1.0.0-rc.2` predate the launcher. Later, `mise run update` moves the repository from the candidate to the release.

## Without the launcher

The launcher runs copier 9.19.1 from its own environment, so copier needs no install of its own. To run copier by hand, from your repository's root:

```sh
copier() { mise x -- uv run --project tools/policystack copier "$@"; }
fw=$(sed -n 's/^_commit: //p' .copier-answers.yml)
copier copy --vcs-ref "$fw" -d element=odf https://github.com/PolicyStack/PolicyStack.git stack/odf # (1)!
git add stack/odf && git commit -m "feat: add odf ($fw)"
```

1.  For a new repository, define the function as `copier() { mise x uv@0.13 -- uvx --python 3.14 copier@9.19.1 "$@"; }` and run `copier copy --defaults --vcs-ref <tag> https://github.com/PolicyStack/PolicyStack.git ~/<repo>` without `-d element`. That copies the framework only: `cd ~/<repo>`, copy `acm`, `gitops` and `upgrade` with the command above, then `git init -b main` and commit.

!!! warning "Pass `--vcs-ref` with your framework's tag"
    Without it copier copies the newest release, which can be newer than your framework, and POLICY061 fails it. Delete the directory and copy it again with your framework's tag. copier also copies no dependencies and checks no tags.
