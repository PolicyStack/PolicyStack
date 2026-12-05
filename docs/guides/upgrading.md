# Upgrading PolicyStack

Upgrading means running `mise run update`: it merges a newer upstream release into a branch of your repository, the framework first and then each element you pick, one commit each, and validates the result. You open a PR and roll it out like any other change. Nothing is pushed for you, no hosted service is involved, and Argo CD never reads upstream.

## How releases are versioned

Upstream has one tag line, `vX.Y.Z`, semver; each tag holds the framework and every element. Your repository records which release each part came from in its own [answers file](#answers-files):

| Part | Recorded in | Covers | Reaches clusters |
|---|---|---|---|
| Framework | `/.copier-answers.yml` | `install/`, `lifecycle/`, policy-library in `lib/`, `tools/`, CI workflows and hooks | `lib/` and `lifecycle/` at each fleet file's `revision`; `install/` at each hub file's `installRevision` ([Install chart](#install-chart)); the validator on the update PR itself |
| Element | `stack/<element>/.copier-answers.yml` | That element only | At each fleet file's `revision`: within minutes of the merge on the default branch, or when you [move the pin](#roll-it-out) |

So parts update at different times: the framework to `v1.3.0` this week, `odf` next month, `acm` never. An element is never on a newer release than the framework, so the framework goes first; an older element keeps working within the same major ([Versions](../reference/compatibility.md#versions)). Majors break things and their notes say what to change. A preview element may also break in a minor ([Element stability](../reference/compatibility.md#element-stability)). So may every lifecycle engine, all preview ([Maturity](../reference/compatibility.md#maturity)).

## Taking an update

Nothing checks for releases on its own: run this when you plan updates, or watch upstream's [releases](https://github.com/PolicyStack/PolicyStack/releases). Start from an up-to-date default branch with nothing uncommitted or untracked; the launcher refuses otherwise.

```sh
git switch main && git pull
mise run update # (1)!
```

1.  `mise run ps -- update`, then `mise run validate` if that exits `0` ([Running it](../develop/validation.md#running-it)). Without a terminal, pass the release: `mise run update --to v1.1.0`. Ctrl-C at any prompt, or no at `Proceed?`, changes nothing.

The samples come from a test upstream with releases `v1.0.0` to `v2.0.0`.

**1. Pick the release.** Newest first; your current release is last, for elements still behind the framework:

```text
current: v1.0.0
? Release (Use arrow keys)
   - v2.0.0 (update to v1.1.0 first (required stop))
   - v1.2.1  required stop: last v1 release before v2 (update to v1.1.0 first (required stop))
   - v1.2.0 (update to v1.1.0 first (required stop); blocked: odf on v1.2.0 waits on newel forever; use v1.2.1)
 » v1.1.0  required stop: lifecycle hub objects carry lifecycle.policystk.io/hub
   v1.0.0  current: elements behind it only
```

Rows marked `-` can't be picked:

- A **required stop** must be landed on before going further: the last release of each major, and any release whose upgrade step must finish first ([Required stops](../reference/launcher.md#required-stops)). Take it, merge, roll it out as its step says, then update again.
- A **blocked** release was found broken after it shipped; its reason names the release to use instead ([Blocked releases](../reference/launcher.md#blocked-releases)).

**2. Pick the elements.** Only elements upstream changed since their release are listed, all ticked, such as `user-monitoring (locked)  2 files changed, BREAKING`. A row can say:

| Row text | Means |
|---|---|
| `N files changed` | Files upstream added, changed, renamed or deleted in that element between your release and the target |
| `you modified M` | Its files you edited or deleted since they were copied |
| `K overlap -> may conflict` | Files in both counts ([Resolving conflicts](#resolving-conflicts)) |
| `BREAKING` | A commit to it is marked `!` or `breaking:`. Read its release notes |
| `(locked)` | Must move with this release: the target is a new major, or an upgrade step rewrites its keys |

Untick an element to leave it on its release; the framework always moves.

**3. Read the plan,** then answer `Proceed?`:

```text
PolicyStack v1.0.0 -> v1.1.0
  framework: 2 files changed, BREAKING
  upgrade step 2026-11-10-user-monitoring-retention.yaml: user-monitoring config.prometheus.retention becomes config.prometheus.retentionTime
  upgrade step 2026-11-11-hub-annotation.yaml: lifecycle hub objects carry lifecycle.policystk.io/hub
    before the next release: Move every fleet file with hub: to this release and wait for lifecycle-<cluster> to be
      Compliant before taking a newer release.
  upgrade steps rewrite: values/clusters/prod-east-1.yaml
  [x] odf                  1 file changed
  [x] storage-nodes        1 file changed
  [x] user-monitoring      2 files changed, BREAKING
  unchanged: acm, gitops, infra-nodes, machine-health, upgrade
  new upstream (mise run ps -- add): newel
? Proceed? (y/N)
```

| Line | Means | You |
|---|---|---|
| `upgrade step <file>: ...` | The release renames or moves a values key, or needs a step by hand ([Upgrade steps](#upgrade-steps)) | Do any `by hand:` or `before the next release:` instruction |
| `upgrade steps rewrite: ...` | Your files the steps edit, in their own commit | Review that commit |
| `new upstream` | Elements this release adds | `mise run ps -- add <element>` after the merge, if you want one |
| `removed upstream (yours to delete)` | Elements this release no longer ships | Delete it, or keep it as yours ([Element updates](#element-updates)) |
| `note: <element> at <tag> needs: ...` | An updated element needs an element you don't have | Add it |
| `major release: ...` | A new major | [Majors](#majors) |

**4. Proceed.** The launcher creates branch `policystack/update-<tag>` and commits upgrade steps, then the framework, then each element ([Branch and commits](../reference/launcher.md#branch-and-commits)). A framework update takes about 15 seconds, an element a few. If it stops on a conflict, see [Resolving conflicts](#resolving-conflicts). Then `validate` runs: fix what it reports on the branch ([Framework updates](#framework-updates), step 2).

**5. Open the PR.** Review each commit, push the branch and open a PR with a Conventional Commit title, such as `chore(policystack): update to v1.1.0`. `ci` and [Render Diff](#reading-render-diff) run on it like on any PR.

!!! tip "Give the framework its own PR"
    It has steps before the merge ([Framework updates](#framework-updates)). Untick every element, merge the framework, then run `mise run update` again and pick your current release for the elements. One PR per element keeps each Render Diff to that element.

### Upgrade steps

A release that renames or moves a values key, which only a major does for a stable element, ships an upgrade step that the launcher applies to your `values/` and `fleet/` as the first commit on the branch. It edits only the key and touches no untracked file, so nothing reaches clusters until you merge. A release that needs a manual action ships a step that only prints it. Behaviour: [Upgrade steps](../reference/launcher.md#upgrade-steps).

```diff
   userMonitoring:
     config:
       prometheus:
-        retention: 15d # keep two weeks
+        retentionTime: 15d # keep two weeks
```

## Framework updates

The framework update applies upstream's changes between your `_commit` and the target to every framework file, deletes files upstream deleted, and moves `_commit`. It never touches `stack/`; only upgrade steps write `values/` and `fleet/`. After opening the PR:

1.  **Read the release notes** of every release between your `_commit` and the target. Notes about hubs, the install chart or lifecycle apply to steps 4 and 6.
2.  **Fix what `validate` and CI report** in the same PR, such as [POLICY035](../reference/rules.md) for a key an element dropped. Warnings such as POLICY039 (a deprecated key) can wait until the version they name. A conflict means you edited a framework file ([Resolving conflicts](#resolving-conflicts)).
3.  **Read the [Render Diff](#reading-render-diff).**
4.  **Check hubs that pin `installRevision`.** Hubs without it take the new `install/` at the merge. For a pinned hub, POLICY052 fails the PR for every fleet file that hub renders at the default branch, its own included: pin those to tags before the update ([Install chart](#install-chart)).
5.  **Merge.**
6.  **Move tag-pinned clusters** to a revision that has the update ([Roll it out](#roll-it-out)).

!!! warning "Hubs before pins"
    A hub renders revisions up to the framework release at its `installRevision`, or at the default branch without one. Move a hub's `installRevision` before any pin it renders moves to a newer framework; POLICY052 fails a PR that gets the order wrong ([Hub and revision skew](../reference/compatibility.md#hub-and-revision-skew)).

### Majors

A hub on major N is only guaranteed to render revisions on N and on the last N-1 release ([Hub and revision skew](../reference/compatibility.md#hub-and-revision-skew)), so take majors one at a time:

1.  Take the last release of your current major for the framework and every element, and move every fleet pin to a revision that has it. The launcher makes that release a required stop.
2.  Take the next major for the framework and every element in one PR (the launcher locks every element in; POLICY061 fails while one is on the older major), follow the major's upgrade step if the plan lists one, and merge. Then move each pinned hub's `installRevision` to a commit on the new major before any pin it renders moves there.
3.  Move pins to the new major, cluster by cluster.

POLICY052 fails a fleet file whose `revision` is more than one major behind, or newer than the `installRevision` of a hub that renders it. It can't tell whether an N-1 pin is the *last* N-1 release: that part of step 1 is yours to check.

## Element updates

An element update merges upstream's changes to `stack/<element>/` since its `_commit` with yours and moves `_commit` to the framework's release. Nothing outside the element changes.

- Read its release-note entries, prefixed with its name (`odf:`), and the Render Diff. For a preview element any minor may rename keys or Policies: look for `breaking:`.
- An element upstream removed (POLICY092 warned while it was deprecated) shows as `removed upstream` and keeps working on the same major. An update to a new major is refused until you delete it (`git rm -r stack/<element>`) or eject it.
- An element you leave out stays on its release and is offered again next time.

## Skip, freeze, eject, roll back

| To | Do |
|---|---|
| Skip a release | Pick a later one. A required stop can't be skipped. |
| Freeze an element | Untick it, or name only the others: `mise run update --to v1.3.0 odf`. It keeps working within the major; a framework major locks it in. |
| Eject an element | `git rm stack/odf/.copier-answers.yml`. The launcher lists it as `untracked (yours)` and stops offering it, the validator stops checking its answers file, and it is yours ([Tiers](../reference/compatibility.md#tiers)). To track it again, delete the directory and `add` it. |
| Remove an element | `git rm -r stack/odf`. Its Applications and Policies are deleted ([Removing an element](rollout.md#removing-an-element)). |
| Roll back | `git revert` the update's merge commit. The answers files revert with it, so the next update offers the release again. Tag-pinned clusters never had it. |

## Answers files

`.copier-answers.yml` at the root and in each tracked element records `_commit` (the release tag), `_src_path` (the upstream URL) and `element` (empty for the framework). copier rebuilds the old release from `_commit` to work out what you changed, the launcher finds newer releases from it, and the validator checks skew and order from it (POLICY052, POLICY061).

!!! danger "Never edit an answers file by hand"
    A `_commit` that doesn't match the files makes the next update merge against the wrong base: your changes show as conflicts, or upstream changes are skipped. Change it only with `mise run update` or `git revert`. POLICY061 fails a `_commit` that isn't a release tag, an `element` that isn't its directory, and an element newer than the framework.

## Resolving conflicts

An update merges three versions of each file: the old release, the new release and yours. Where you and upstream changed the same lines it keeps both, between conflict markers, and pauses:

```text
updating storage-nodes (3/4)

Update paused: you and upstream both changed these files in storage-nodes:
  stack/storage-nodes/README.md
Nothing is lost. A file both sides edited now holds both versions: yours under
"<<<<<<< before updating", upstream's above ">>>>>>> after updating".

To finish:
  1. Edit each file to what you want and delete the marker lines.
     A file one side deleted: keep it, or git rm it.
     Guide: https://policystk.io/guides/upgrading/#resolving-conflicts
  2. Commit it:
     git add -A -- stack/storage-nodes && git commit -m 'chore(policystack): update storage-nodes to v1.1.0'
  3. Run the rest of the update:
     mise run update --to v1.1.0

mise reports "task failed" next. Expected: the update is paused, not broken.
[update] ERROR task failed
```

Scopes before the stop are committed; nothing after it has started. The last line is mise's: a paused update exits non-zero on purpose, so scripts and CI see it didn't finish.

1.  `git status` lists each conflicted file under `Unmerged paths`. Edit each to what you want and delete the markers. In a framework file, keeping your side is fine, but upstream supports only the framework as released and the same lines can conflict again. Don't touch the answers file. If `mise.toml` is listed, fix it first: mise can't read it with markers.
2.  Run the two printed commands: the `git add ... && git commit` for that scope, then `mise run update --to <tag>`, which continues with the scopes left.

The launcher refuses to commit a file with a conflict marker and to start while any committed file has one; the `ci` check's `check-merge-conflict` hook fails one too.

Deletes and renames need a decision. The printed `git add -A` stages whatever you leave:

| You | Upstream | `git status` shows | Keep yours | Take upstream's |
|---|---|---|---|---|
| Edited a file | Deleted it | `deleted by them`, your copy in place | Leave the file | `git rm` it |
| Deleted a file | Changed or renamed it | `deleted by us`, upstream's copy in place | `git rm` it | Leave the file |
| Edited a file, and have your own file at its new name | Renamed it | Old name `deleted by them`, new name `both modified` | Resolve the new name with what you need from the old, then `git rm` the old | Take `after updating` at the new name, `git rm` the old |

Otherwise your edit to a file upstream renamed is merged into the new name, and a file you deleted that upstream didn't change stays deleted.

!!! tip "Change settings in layers, not in elements"
    Every setting an element exposes can be set from `values/`, where updates never merge. Editing an element's `values.yaml` or converters makes it yours to merge on every update; if conflicts keep coming back, move the setting to a layer or [eject](#skip-freeze-eject-roll-back) the element.

## When an update stops

| What happened | The launcher | You |
|---|---|---|
| Ctrl-C, or an error mid-scope | Puts the scope back; committed scopes stay | Rerun |
| The process was killed mid-scope | The next run refuses and prints `git reset -q --hard <sha> && git clean -fdq -- <paths>` | Run that line, then rerun |
| Branch `policystack/update-<tag>` exists and you aren't on it | Refuses | `git switch` to it and rerun, or `git branch -D` it to start over |
| A release tag moved upstream | Refuses | Ask upstream. Delete the cache directory it names only if the moved tag is right |
| A release commit carries a second tag | Refuses: copier would record the other tag | Ask upstream |

Exit codes and state: [Launcher](../reference/launcher.md#exit-codes). Updating with copier alone: [Without the launcher](../reference/launcher.md#without-the-launcher).

## Reading Render Diff

[Render Diff](../reference/ci.md#render-diff) shows what the merge changes for every cluster on the default branch; tag-pinned clusters show theirs on the PR that [moves their pin](#roll-it-out).

- `removes Policy` names a Policy the update deletes. A rename shows as a removal plus an addition: the Policy is recreated and its compliance history starts over ([Policy names](../reference/compatibility.md#policy-names)).
- **render failed** means the update breaks that cluster. The error is in its block; fix it in the PR.
- A hub row shows `install/:` and the objects that change, rendered at the hub's `installRevision` (default branch without one), and `installRevision` when the PR moves it ([Install chart](#install-chart)).

## Roll it out

Clusters on the default branch already run the update. For the rest, tag the merge commit in your repository and move pins cluster by cluster ([Promoting and rolling back](rollout.md#promoting-and-rolling-back)):

```sh
git switch main && git pull
git tag v1.5.0 && git push origin v1.5.0
```

These are your repository's tags, unrelated to upstream's: POLICY052 reads the framework release from each pinned commit's answers file, not from the tag name.

## ACM and GitOps

Before [handover](operators.md#hand-the-operators-to-policystack), the hub's ACM and GitOps Subscriptions follow the channel `install/operators` set, and an element update that changes the channel doesn't reach them. Hand the operators over, or rerun [Install the operators](../start/install.md#install-the-operators) with the new values. After handover they follow the hub's fleet `revision` like any element. ACM upgrades only from the previous minor, so step through minors: [Changing channel](operators.md#changing-channel).

## Install chart

Application `policystack` syncs `install/` ([Install chart](../reference/install.md)) at the hub file's `installRevision`, or the default branch without one. So an `install/` change reaches every hub without `installRevision` within minutes of the merge, and every cluster on that hub at once, whatever `revision` it pins. Nothing is run by hand.

To roll `install/` out hub by hub, pin it in each hub file to a tag or SHA of your repository:

```yaml
# fleet/hubs/acm-prod.yaml
revision: hubs-2026-12
installRevision: hubs-2026-12  # (1)!
```

1.  Your repository's tag, not upstream's. The commit must have `install/templates/install.yaml`, or POLICY052 fails the PR.

A hub that pins `installRevision` must pin the clusters it renders too, its own `revision` included, or every framework update PR fails POLICY052. A canary: the lab hub and its clusters follow the default branch, the production hub and its clusters are pinned. Once an update merges and the lab hub runs it:

1.  Tag the merge commit and move the production hub's `installRevision` to it in one PR.
2.  Check that `oc get applications.argoproj.io policystack -n openshift-gitops` on that hub shows Synced and Healthy, and its element Applications still render.
3.  Move its clusters' pins ([Roll it out](#roll-it-out)).

Roll back by moving `installRevision` back, or reverting. Objects a newer `install/` added stay, OutOfSync (requires pruning), until you delete them ([What Argo CD never deletes](../reference/install.md#what-argo-cd-never-deletes)).

Older revisions keep rendering within a major, with two exceptions: a fleet `install` key newer than the cluster's `revision` fails that revision's lifecycle schema ([Lifecycle](../reference/compatibility.md#lifecycle)), and a revision on a policy-library major the hub's chart doesn't list in `policystack.libraryMajors` fails with a ComparisonError saying to move the pin or the hub's `installRevision`.
