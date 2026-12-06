# Launcher

The launcher, `tools/policystack`, creates your repository, adds elements and updates them to newer upstream releases. It runs copier once per scope (the framework, or one element) and records each copy in that scope's `.copier-answers.yml` ([Answers files](../guides/upgrading.md#answers-files)). Walkthroughs: [Installation](../start/install.md#create-your-repository), [Upgrading PolicyStack](../guides/upgrading.md).

## Requirements

| Needs | Why |
|---|---|
| [mise](https://mise.jdx.dev) | Runs uv for the first `install`. In your repository, installs uv, Python, Helm and the validator binary at the versions `mise.toml` pins and runs the tasks below |
| make | `mise run validate`, `preview` and `test`, and so `mise run update`, run the validator through `tools/validator/Makefile` |
| git 2.43 or later | `git merge-file --object-id` carries your edits into files upstream renamed. Not checked at start |
| Network access to upstream's Git and to PyPI | Upstream through `git`, so `url.insteadOf` mirrors apply. PyPI on the first run (copier 9.19.1 and the packages `tools/policystack/pyproject.toml` pins) and once in your repository (`tools/policystack/uv.lock` into `tools/policystack/.venv`). Without either: [Workstation](../guides/disconnected.md#workstation) |

Tested on Linux only.

## Tasks

| Task | Runs |
|---|---|
| `mise run ps -- <command> [args]` | The launcher. `--` stops mise from reading the launcher's flags |
| `mise run update [args]` | `ps update [args]`, then `validate` only if the update exited `0` |
| `mise run validate [--element <element>]` | `make -C tools/validator validate`, with `BASE_BRANCH` defaulting to `main` ([Running it](../develop/validation.md#running-it)) |
| `mise run preview <element> [--cluster <c>] [--objects <path>] [--layer <files>]` | `make -C tools/validator preview` ([Running it](../develop/validation.md#running-it)) |
| `mise run test [--element <element>] [--case <name>] [--print]` | `make -C tools/validator test-element` ([Tests](../develop/elements.md#tests)) |
| `mise run new-element [name] [description]` | `tools/create-element.sh` ([Writing an element](../develop/elements.md)) |
| `mise run lint` | `prek run --all-files`: the hooks `ci` runs ([Hooks](ci.md#hooks)) |

mise runs every task from the directory that holds `mise.toml`, wherever you call it.
`mise run <task> --help` lists a task's arguments.

## Commands

### install

```text
policystack install [--src URL] [--to vX.Y.Z] [--pre] [--elements a,b] [--examples values/x.yaml,...]
                    [--hub NAME] DIR
```

Runs through uvx, straight from an upstream release tag, because your repository doesn't exist yet ([Create your repository](../start/install.md#create-your-repository)).

| Flag | Default | Effect |
|---|---|---|
| `DIR` | Required | The new repository, relative to where you run it. Empty or absent, and not inside a Git work tree |
| `--src` | `https://github.com/PolicyStack/PolicyStack.git` | Upstream, recorded as `_src_path` in every answers file. For a mirror, keep the default and rewrite it with `url.insteadOf`. Must end in `.git` or start `git@`, `git://` or `git+`, or copier fails with `Local template must be a directory` |
| `--to` | A picker; without a terminal, the newest release that isn't blocked | The release to copy. May name a prerelease without `--pre` |
| `--pre` | Off | Also list prereleases, and default to the newest of them without a terminal |
| `--elements` | A picker. Required without a terminal; may be `''` | Comma-separated elements |
| `--examples` | A picker; without a terminal, none | Comma-separated files from upstream's `values/`, copied byte for byte and yours from then on. Not `values/clusters/`: a cluster file applies only to the cluster it names, so copy one by hand under your cluster's name |
| `--hub` | A prompt; without a terminal, none. `''` for none | The hub's `hubName`. Writes `fleet/hubs/<hub>.yaml` with only `revision: main`, and `values/clusters/<hub>.yaml` turning the `gitops` `instance` and `link` Policies off ([The hub's files](../start/install.md#add-the-hubs-fleet-file)) |

It copies the framework, then each element in its own scope:

- `acm`, `gitops` and `upgrade`, always, locked in the picker;
- the elements you picked;
- every element a picked example file names under `stack`, enabled or only configured, since [POLICY035](rules.md) fails a key for a missing element (`+ <element> enabled by <file>`, `+ <element> configured by <file>`);
- every hard dependency of those, transitively (`+ <element> needed by <element>`, [Dependencies](#dependencies)).

Then `git init -b main` and one commit, `chore: PolicyStack <tag>`, holding the hub's two files when `--hub` named one. Nothing is pushed.

A failure or Ctrl-C before the commit removes `DIR`. After it, the launcher prints `created DIR: one commit on main, nothing pushed.` and `Next:`, the rest of [Installation](../start/install.md#create-your-repository) as numbered steps, each linking its section in the installed release's docs (`https://policystk.io/<X.Y>/start/...`, `dev` for a prerelease). The bootstrap step is the [bootstrap command](../start/install.md#install-policystack) on one line, with `hubName` set when `--hub` was given. Without a hub name, a step to write and commit the hub's two files comes before the push, because the bootstrap reads the hub file from the default branch and creates nothing until it is there. Write them as `--hub` does:

```yaml
# fleet/hubs/<hub>.yaml
revision: main  # the hub follows every merge to main; name your default branch if it differs
```

```yaml
# values/clusters/<hub>.yaml
stack:
  gitops:
    policies:
      instance:
        enabled: false  # never reconcile the Argo CD instance that delivers PolicyStack
      link:
        enabled: false  # its console link, which waits on instance
```

`--hub` is checked before anything is fetched or written: a lowercase DNS label of at most 30 characters ([Naming limits](../concepts/elements.md#naming-limits)), and not `null`, which a fleet file reads as no value. The prompt checks as you type and strips surrounding spaces; the flag is taken as given, so `--hub ' hub-east'` is refused.

### add

```text
mise run ps -- add [element...]
```

Copies elements, plus every hard dependency not already in `stack/`, at the framework's release (`_commit` in `/.copier-answers.yml`). Without names it opens a picker of the elements you don't have; without a terminal, names are required. One commit on the current branch, `feat: add <elements> (<tag>)`.

Refuses an element already in `stack/`, an unknown name (suggesting the closest), and an element that first ships after your framework's release:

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
| `--pre` | Off | Also list prereleases. From a prerelease, later releases are listed either way |
| `element...` | A picker of the changed elements, all ticked; without a terminal, every changed element | Elements to update. The framework always moves |

An element is changed when one of its files differs upstream between its `_commit` and the target, or when the target is a new major. It is locked in when the target is a new major or a pending [upgrade step](#upgrade-steps) rewrites its keys; naming a subset that leaves it out is refused. What the picker and plan rows mean: [Taking an update](../guides/upgrading.md#taking-an-update).

Refuses, before any change:

- Any uncommitted change or untracked file, unmerged paths, or a committed conflict marker (a line starting `<<<<<<< `).
- A target that is blocked, past a [required stop](#required-stops), or not after your release.
- A release tag that moved upstream since this machine last fetched it, or a release commit with a second tag ([Releases](../contributing.md#releases)).
- Branch `policystack/update-<tag>` existing while you are not on it.
- On a major, a tracked element upstream removed. Delete it, or only its answers file to keep it as yours, commit, and rerun.
- An upgrade step that can't be applied to every file it matches.

## Dependencies

A hard dependency is an `element:` named by a policy that doesn't ship `enabled: false`: `odf`, for one, waits on Policies of `storage-nodes`. `install` and `add` copy hard dependencies transitively. One named only by a disabled policy is listed under `not added` instead: `loki`'s optional policies wait on `coo` and `logging`. Once a layer turns such a policy on, [POLICY011](rules.md) fails, naming the element; `add` it then. POLICY011 checks only the clusters in `fleet/` ([What `validate` runs](../develop/validation.md#what-validate-runs)).

`update` copies no dependencies. The plan prints `note: <element> at <tag> needs: mise run ps -- add <missing>` when an updated element needs one you don't have, and a `note:` for optional ones.

## Exit codes

| Exit | Meaning |
|---|---|
| `0` | Done, or nothing to update |
| `1` | Refused before any change, no at `Proceed?`, copier refused, or `update` paused on conflicts (scopes committed before the pause stay). Under mise, `[ps] ERROR task failed` follows |
| `2` | Bad arguments |
| `130` | Ctrl-C. The scope in progress is put back; `install` removes `DIR` |

## Branch and commits

`update` creates branch `policystack/update-<tag>` from the current branch and commits there in this order. It never pushes.

| Commit | Holds |
|---|---|
| `chore(policystack): upgrade steps for <tag>` | Files under `values/` and `fleet/` that upgrade steps rewrote |
| `chore(policystack): update framework to <tag>` | Every framework file and `/.copier-answers.yml`. Never `stack/`, `values/` or `fleet/` |
| `chore(policystack): update <element> to <tag>` | `stack/<element>/` only, one per element |

Rerun on that branch after a stop and it continues with the scopes left ([Resolving conflicts](../guides/upgrading.md#resolving-conflicts)). Refused or interrupted before its first commit, it switches back and deletes the branch.

## State

| Path | Holds |
|---|---|
| `$XDG_CACHE_HOME/policystack/<hash>.git`, default `~/.cache/policystack/` | A bare copy of upstream's tags per upstream URL, fetched without force or prune, so a tag that moved upstream stays refused. Delete it only if the moved tag is right |
| `.git/policystack-update` | Exists while a scope is applied. If the run is killed, the next run refuses and prints the `git reset` and `git clean` that undo the half-applied scope |
| `tools/policystack/.venv` | The launcher's Python environment, made by uv. Ignored by Git |

## Upgrade steps

A release that renames or moves a values key can ship a step that rewrites your `values/` and `fleet/` on the update branch, as its own commit. A release that needs something done by hand, such as a command on each hub, ships a step that only prints it (`by hand:`, or `before the next release:` when it makes the release a [required stop](#required-stops)). Steps are upstream files, `upgrades/<name>.yaml`, read from the release tags; copier never copies them. A step is pending when the target has it and your release doesn't. Pending steps run in file-name order, in memory, before anything is written; if one can't rewrite a file safely, the whole update is refused and the message says what to change by hand. Only the changed key is edited: comments, quoting and the rest of the file stay. Writing a step: [Contributing](../contributing.md#upgrade-steps).

## Blocked releases

Tags never move, so a release found broken after it shipped is listed in `upgrades/blocked.yaml` of a later release. The launcher reads that file at the newest release, shows each listed release with its reason and, if upstream named one, the release to use instead, and refuses it as a target for `install` and `update`.

## Required stops

`update` must land on each required stop before going further. Later releases show `update to <stop> first (required stop)` and can't be picked. `install` ignores stops.

- The last release of each major, so majors go one at a time ([Majors](../guides/upgrading.md#majors)).
- The first release that ships a step with `stop: true`.

A blocked release is never a stop: for a major, the stop moves to the newest release of that major that isn't blocked.

## Release candidates

A prerelease, `vX.Y.Z-rc.N`, is for trying a release before it ships; the [contract](compatibility.md#versions) doesn't cover it. Run the launcher from the candidate and name it:

```sh
mise x uv@0.13 -- uvx --python 3.14 \
  --from 'git+https://github.com/PolicyStack/PolicyStack.git@v1.0.0-rc.3#subdirectory=tools/policystack' \
  policystack install --to v1.0.0-rc.3 ~/<repo> # (1)!
```

1.  Or `--pre` instead of `--to`, to pick among candidates and releases. The candidate must ship `tools/policystack`; `v1.0.0-rc.1` and `-rc.2` predate it. Later, `mise run update` moves the repository to the release.

## Without the launcher

The launcher runs copier 9.19.1 from its own environment. To run copier by hand, from your repository's root:

```sh
copier() { mise x -- uv run --project tools/policystack copier "$@"; }
fw=$(sed -n 's/^_commit: //p' .copier-answers.yml)
copier copy --vcs-ref "$fw" -d element=odf https://github.com/PolicyStack/PolicyStack.git stack/odf # (1)!
git add stack/odf && git commit -m "feat: add odf ($fw)"
```

1.  For a new repository, define `copier() { mise x uv@0.13 -- uvx --python 3.14 copier@9.19.1 "$@"; }` and run `copier copy --defaults --vcs-ref <tag> https://github.com/PolicyStack/PolicyStack.git ~/<repo>` without `-d element`. That copies the framework only: `cd ~/<repo>`, copy `acm`, `gitops` and `upgrade` with the command above, then `git init -b main` and commit.

To update, commit each scope before the next: copier refuses a path with uncommitted changes, and for the framework that path is the whole repository.

```sh
git switch -c update/v1.1.0
copier update --defaults --vcs-ref v1.1.0 .
git add -A && git commit -m "chore(policystack): update framework to v1.1.0"
copier update --defaults --vcs-ref v1.1.0 stack/odf
git add -A && git commit -m "chore(policystack): update odf to v1.1.0"
```

`copier check-update --quiet <scope>` exits `2` when a newer release exists for that scope.

!!! warning "What you lose without the launcher"
    No required stops, blocked releases, upgrade steps, plan, dependency copies, tag checks or undo. copier also:

    - Takes the newest release without `--vcs-ref`, which can be newer than your framework; POLICY061 fails it. Delete the directory and copy again with your framework's tag.
    - Silently deletes a file you edited when upstream deleted it, keeps a file you deleted deleted even when upstream changed it, and drops your edit to a file upstream renamed. Check the diff of each scope.
    - Sometimes ends a framework update with `OSError: [Errno 39] Directory not empty: '/tmp/copier._main.new_copy...'` and exit `1`, after applying it: Git housekeeping writes into copier's temporary clone. Delete the leftover directory, or prefix the command with `GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=gc.auto GIT_CONFIG_VALUE_0=0 GIT_CONFIG_KEY_1=maintenance.auto GIT_CONFIG_VALUE_1=false`.
    - Prints `Make sure Git >= 2.24 is installed to improve updates.` on every update, whatever your Git version. Ignore it.
