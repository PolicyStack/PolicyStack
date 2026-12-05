# Fleet recipes

Onboarding a batch of clusters and promoting a ring each edit many fleet files in one ordinary fleet PR, and CI and Render Diff check every file in it. For one cluster, see [First cluster](../start/first-cluster.md); for pins, [Rolling out changes](rollout.md).

The examples use four imported single-node clusters, `edge-01` to `edge-04`, onboarded at tag `v1.4.0` and later promoted to `v1.5.0`.

## Onboard many clusters in one PR

Each cluster gets its own `fleet/<cluster>.yaml`. What they share goes in layers every file lists ([Layers](../concepts/values.md#layers)); a `values/clusters/<cluster>.yaml` only for a cluster that differs.

Four fleet files, identical except for the first line, a comment that records the cluster's [ring](#promote-a-ring-in-one-pr): `# ring: canary` for `edge-01`, `# ring: ring-1` for the rest. PolicyStack has no ring key, and an unknown key fails CI, so the ring lives in a comment.

```yaml
# fleet/edge-01.yaml
# ring: canary
revision: v1.4.0 # (1)!
valueFiles:
  - environments/prod.yaml # (2)!
  - topologies/single-node.yaml # (3)!
```

1.  The revision the ring already runs. Every listed layer must exist at that commit.
2.  Turns elements on, and they enforce at once: read it first, or [dry run](#dry-run-the-first-merge) the batch.
3.  Turns nothing on ([Topology layers](../concepts/values.md#topology-layers)).

Before you open the PR:

- Name each file exactly after its ManagedCluster, at most 30 characters, ending in `.yaml`. A wrong name enrolls nothing and CI doesn't flag it ([File name](../reference/fleet.md#file-name)).
- Each `values/clusters/<cluster>.yaml` must exist at the pinned revision. With a branch pin, put it in the same PR; with a tag pin, merge and tag it first ([Onboard the cluster](../start/first-cluster.md#onboard-the-cluster)).
- A layer that configures an element your repository lacks fails POLICY035 (`stack.<key> names no element`). Add it first, such as `mise run ps -- add image-registry` for `topologies/single-node.yaml` if `install` didn't copy it.

Then run `mise run validate` and open the PR.

### What CI checks

For each new file CI checks the keys and quoting (POLICY050, [What CI rejects](../reference/fleet.md#what-ci-rejects)), that the `revision` resolves and has every listed layer (POLICY052), every values key (POLICY035), every element's render for the cluster (RENDER000, and at a pinned tag or SHA, POLICY053), and that every Policy name fits ACM's limit with this cluster name (POLICY001).

[Render Diff](../reference/ci.md#render-diff) adds one row per new cluster, `new at <revision>`, with totals of the elements and objects it adds, no per-element diff. Four clusters with the same layers and no cluster files should show the same totals.

### What happens on merge

Within about 6 minutes ([Default branch only](../concepts/overview.md#default-branch-only)) each imported cluster with a `clusterID` label gets its Applications and Policies. A file for a cluster that hasn't joined yet takes effect when it joins, so you can merge before the last import finishes. One fleet file that fails to parse, lacks `revision` or pins a missing revision stops the whole hub ([One bad fleet file stops the hub](../concepts/overview.md#one-bad-fleet-file-stops-the-hub)); CI fails all three; it blocks the merge once `ci` is a [required check](../reference/ci.md#required-checks).

### Dry run the first merge

Keep a layer that holds only the dry-run key, and list it last in each new fleet file:

```yaml
# values/dry-run.yaml
global:
  remediationAction: inform
```

Every Policy of those clusters then reports and changes nothing. Once they have evaluated, a second fleet PR deletes the `- dry-run.yaml` line from each file and enforcement starts. A tag-pinned cluster reads the layer at its tag, so commit `values/dry-run.yaml` once and tag that commit or a later one. What a dry run can't show: [Dry run](rollout.md#dry-run).

## Promote a ring in one PR

A ring is a group of clusters that move to a new revision together, such as `canary`, `ring-1` and `ring-2`. PolicyStack has no ring object: a ring is the set of fleet files that pin the same revision. Track membership with a first-line comment (`# ring: ring-1`), which `grep` can select, and, if the ring's owners must approve its promotion, CODEOWNERS lines per file (`/fleet/edge-02.yaml @acme/edge`), since CODEOWNERS can't read comments.

Promote the canary first, in its own PR, and the next ring once the canary has run the new revision without problems.

### Steps

1.  Tag the commit and push the tag before you open the PR; CI resolves the pin from fetched tags. Protect `v*` tags ([Choosing a pin](rollout.md#choosing-a-pin)).

    ```sh
    git tag v1.5.0 <sha>
    git push origin v1.5.0
    ```

2.  On a branch, change `revision` in every file of the ring, and only there:

    ```sh
    git switch -c promote-ring-1-v1.5.0
    grep -lx '# ring: ring-1' fleet/*.yaml \
      | xargs sed -E -i 's/^revision:[[:space:]]*[^#[:space:]]+/revision: "v1.5.0"/' # (1)!
    git diff --stat
    #  fleet/edge-02.yaml | 2 +-
    #  fleet/edge-03.yaml | 2 +-
    #  fleet/edge-04.yaml | 2 +-
    ```

    1.  `grep -lx` lists files with that exact line. `sed` replaces only the value on the `revision:` line, leaving comments and other keys alone, and quotes it so a tag such as `1.10` stays a string ([Quote numbers and booleans](../reference/fleet.md#quote-numbers-and-booleans)). Add `fleet/hubs/*.yaml` if a hub is in the ring. On macOS, write `sed -E -i ''`.

3.  Run `mise run validate`, commit, and open the PR.

### What CI checks

POLICY052 checks that `v1.5.0` resolves and has `stack/` and every listed layer. POLICY053 renders `v1.5.0` once with each changed file ([Validator rules](../reference/rules.md)). A render failure or a safety rule (POLICY037, POLICY041, POLICY042) at the tag blocks the PR and is reported at each file of the ring:

```text
error POLICY053 [image-registry/edge-02] revision "v1.5.0" fails RENDER000 at stack/image-registry/values.yaml: Error: failed to parse values/topologies/single-node.yaml: ...
    at fleet/edge-02.yaml
```

Other errors at the tag are warnings, so a rule newer than the tag never blocks a rollback to it.

### Reading Render Diff

Each cluster whose Policies change gets a row reading `v1.4.0` → `v1.5.0`, with the changes per element. Clusters of one ring with the same layers should show the same changes:

- A row that differs points at that cluster's own `values/clusters/` file, or a layer only it lists.
- A cluster missing from the table renders the same at both tags.
- `removes Policy` names each Policy the promotion deletes from the hub, renamed ones included. What it created on the cluster stays.

After the merge the ring moves within about 6 minutes, in place ([Promoting and rolling back](rollout.md#promoting-and-rolling-back)).

### Roll back

Revert the promotion PR in a new PR (the **Revert** button on the merged PR), or by hand on a new branch:

```sh
git revert -m 1 <merge sha>   # merged with a merge commit
git revert <sha>              # squash or rebase merge
```

The revert goes through the same review and checks. It doesn't undo everything: [What a rollback leaves on the cluster](rollout.md#promoting-and-rolling-back).
