# Rolling out changes

A fleet file edit, a pin move included, takes effect when it merges to the default branch. Everything else (`stack/`, `values.yaml`, `values/`) is read at the commit the file's `revision` names, so each cluster can run a different commit ([Default branch only](../concepts/overview.md#default-branch-only)). This page covers onboarding clusters in bulk, and moving, previewing and removing changes on that basis.

## Choosing a pin

| `revision` | A change reaches the cluster | Use for |
|---|---|---|
| Branch, such as `main` | Within minutes of every merge to that branch | Lab and nonprod clusters you want current |
| Tag, such as `v1.5.0` | Only when a fleet PR moves `revision` to a tag that has it | Production: each move is reviewed and gets its own [Render Diff](#reviewing-a-change) |
| Commit SHA | Same as a tag | One-off pins, such as a [dry run](#dry-run) |

A common setup: nonprod pins `main`, prod pins tags, and a fleet PR promotes prod one cluster or ring at a time ([Promoting a ring](#promoting-a-ring)).

!!! note "What a pin does not freeze"
    Operators left on `versions: []` upgrade whenever their channel ships a new CSV ([Operator versions](operators.md)). The fleet keys `version` and `channel` apply when the fleet file merges, whatever the pin ([OpenShift upgrades](upgrades.md)). `install/` is pinned by the hub file's `installRevision`, not `revision` ([Install chart](upgrading.md#install-chart)).

!!! warning "A branch pin bypasses `fleet/` review"
    Code owner review on `fleet/` ([Required checks](../reference/ci.md#required-checks)) gates only pin moves. A cluster with `revision: main` takes every merge to `stack/`, `values/` and `values.yaml` without a `fleet/` reviewer, including `install` keys that resize hub-built clusters or that the engine refuses, which then block that cluster's later changes ([Immutable fields](../concepts/lifecycle.md#immutable-fields)). Pin production to tags, or also require review on `values/` and `stack/`.

Tags are yours to create: Argo CD reads only your repository, and copier copies none of upstream's tags.

```sh
git tag v1.5.0 <sha>
git push origin v1.5.0
```

Argo CD follows a tag wherever it points, so moving or deleting one changes every cluster pinned to it, or stops generation ([When a revision breaks](../reference/fleet.md#when-a-revision-breaks)). Protect `v*` with a GitHub tag ruleset that blocks updates and deletion, or pin SHAs.

## Reviewing a change

On a PR to the default branch, [Render Diff](../reference/ci.md#render-diff) renders every fleet cluster at its `revision` before and after the merge and comments what each cluster's Policies gain, lose or change. It is the only place a PR shows its effect on real clusters. It lists only clusters whose output changes: a change to `stack/` or `values/` doesn't appear for tag-pinned clusters until the PR that moves their pin.

No comment means no fleet cluster changes only if the **Render diff** check ran and passed: a failed render job posts none either. When the job runs at all: [Render Diff](../reference/ci.md#render-diff).

## Onboarding many clusters

A batch of clusters joins in one fleet PR, one `fleet/<cluster>.yaml` each ([First cluster](../start/first-cluster.md) walks through one). Shared settings go in layers every file lists ([Layers](../concepts/values.md#layers)); a `values/clusters/<cluster>.yaml` only for a cluster that differs. The example onboards four imported single-node clusters, `edge-01` to `edge-04`, at `v1.4.0`. Their files differ only in the first line, which records the cluster's [ring](#promoting-a-ring): `# ring: canary` for `edge-01`, `# ring: ring-1` for the rest.

```yaml
# fleet/edge-01.yaml
# ring: canary
revision: v1.4.0 # (1)!
valueFiles:
  - environments/prod.yaml # (2)!
  - topologies/single-node.yaml # (3)!
```

1.  The revision the ring already runs. Every listed layer must exist at that commit.
2.  Turns elements on, and they enforce at once: read it first, or [dry run](#dry-run) the batch.
3.  Turns nothing on ([`single-node.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/values/topologies/single-node.yaml)).

Before you open the PR:

- Name each file exactly after its ManagedCluster, at most 30 characters, ending in `.yaml`. A wrong name enrolls nothing and CI doesn't flag it ([File name](../reference/fleet.md#file-name)).
- Each `values/clusters/<cluster>.yaml` must exist at the pinned revision: with a branch pin, in the same PR; with a tag pin, merged and tagged first ([Onboard the cluster](../start/first-cluster.md#onboard-the-cluster)).
- A layer that configures an element your repository lacks fails POLICY035 (`stack.<key> names no element`). Add the element first, such as `mise run ps -- add image-registry` for `topologies/single-node.yaml` if `install` didn't copy it.

Then run `mise run validate` and open the PR. CI checks each new file like any other ([What CI rejects](../reference/fleet.md#what-ci-rejects), [Validator rules](../reference/rules.md)). Render Diff adds one row per new cluster, `new at <revision>`, with totals only. Clusters with the same layers and no cluster file should show the same totals; one that differs points at its cluster file or a layer only it lists.

The clusters get their Applications within about 6 minutes of the merge ([Default branch only](../concepts/overview.md#default-branch-only)). A file for a cluster that hasn't joined yet takes effect when it joins, so you can merge before the last import finishes. One file that fails to parse, lacks `revision` or pins a missing revision stops every cluster on the hub ([One bad fleet file stops the hub](../concepts/overview.md#one-bad-fleet-file-stops-the-hub)). CI fails all three, and blocks the merge once `ci` is a [required check](../reference/ci.md#required-checks).

## Promoting and rolling back

Promote a tag- or SHA-pinned cluster with a fleet PR. CI validates the commit it pins ([POLICY053](../reference/rules.md)) and Render Diff shows that cluster's Policy changes:

```diff
 # fleet/prod-east-1.yaml
-revision: v1.4.0
+revision: v1.5.0
```

A pin move updates the cluster in place. Application names (`<element>-<cluster>`) and the Placement's `name` selector don't include the revision, so Argo CD patches the existing Policies: nothing is removed and compliance history continues. An element that exists only at the new revision gets a new Application; one missing there loses its Application and Policies ([Removing an element](#removing-an-element)).

Roll back the way you rolled forward:

| Cluster pins | Roll back by | Review |
|---|---|---|
| A tag or SHA | Setting the old `revision`, or reverting the pin commit | `fleet/` review |
| A branch | `git revert` of the commit that changed `stack/` or `values/` | Whatever protects those paths, not `fleet/` review |

!!! warning "What a rollback leaves on the cluster"
    - Templates default to `complianceType: musthave`, which only adds and patches. Fields the newer revision added stay unless the template is `mustonlyhave`; objects it added stay unless the template sets `pruneObjectBehavior` ([ConfigurationPolicy](../concepts/acm.md#configurationpolicy)).
    - A Policy that exists only in the newer revision is deleted; what it created stays unless it prunes ([What happens on the managed cluster](../concepts/removal.md#what-happens-on-the-managed-cluster)).
    - OLM cannot downgrade an operator. Putting the old CSV back in `versions` leaves the Policy NonCompliant: `ClusterServiceVersion (<csv>) is not an approved version` ([Operator versions](operators.md)).
    - Rolling back past the commit that added an element deletes its Application and Policies.

## Promoting a ring

A ring is a group of clusters that move to a new revision together, such as `canary`, `ring-1` and `ring-2`. PolicyStack has no ring object or key (an unknown fleet key fails CI): a ring is the set of fleet files that pin the same revision. Record membership in a first-line comment (`# ring: ring-1`) that `grep` can select. If the ring's owners must approve its promotion, add a CODEOWNERS line per file (`/fleet/edge-02.yaml @acme/edge`), since CODEOWNERS can't read comments.

Promote the canary first, in its own PR, and the next ring once the canary runs the new revision without problems. To move `ring-1` to `v1.5.0`:

1.  Tag the commit and push the tag before you open the PR: CI resolves the pin from fetched tags ([Choosing a pin](#choosing-a-pin)).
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

    1.  `grep -lx` lists files with that exact line. `sed` replaces only the value on the `revision:` line and quotes it, so a tag such as `1.10` stays a string ([Quote numbers and booleans](../reference/fleet.md#quote-numbers-and-booleans)). Add `fleet/hubs/*.yaml` if a hub is in the ring. On macOS, write `sed -E -i ''`.

3.  Run `mise run validate`, commit, and open the PR.

POLICY053 renders `v1.5.0` with each changed file and reports a render failure or safety rule at every file of the ring ([Validator rules](../reference/rules.md)):

```text
error POLICY053 [image-registry/edge-02] revision "v1.5.0" fails RENDER000 at stack/image-registry/values.yaml: Error: failed to parse values/topologies/single-node.yaml: ...
    at fleet/edge-02.yaml
```

Other errors at the tag are warnings, so a rule newer than the tag never blocks a rollback to it.

In Render Diff, clusters of one ring with the same layers should show the same `v1.4.0` → `v1.5.0` changes: a row that differs points at that cluster's own `values/clusters/` file, or a layer only it lists. A cluster missing from the table renders the same at both tags. `removes Policy` names each Policy the promotion deletes from the hub, renamed ones included; what it created on the cluster stays.

To roll back, revert the promotion PR with the **Revert** button, or by hand on a new branch, and merge it through the same review and checks. It leaves on the cluster what [any rollback](#promoting-and-rolling-back) leaves.

```sh
git revert -m 1 <merge sha>   # merged with a merge commit
git revert <sha>              # squash or rebase merge
```

## Trying a branch on one cluster

To try an element change on a real cluster before it merges, pin one nonprod cluster to your branch. The example tests element `demo` on `nonprod-west-1`.

1.  **Turn the element on** in the cluster's own layer on `feature/demo`, and push the branch to the repository Argo CD reads (not a fork):

    ```yaml title="values/clusters/nonprod-west-1.yaml"
    stack:
      demo:
        enabled: true
    ```

2.  **Pin the cluster** in a separate PR to the default branch that changes only the fleet file, and merge it. The same edit on `feature/demo` would only take effect when the element merges.

    ```yaml title="fleet/nonprod-west-1.yaml"
    revision: feature/demo
    ```

    The cluster now reads everything from `feature/demo`, including any other difference from its old revision (Render Diff shows it). Each push reaches it within minutes.

3.  **Read the result** on the hub. The element's Policies are `pstack.<policy>-demo-nonprod-west-1` ([Compliance states](../concepts/acm.md#compliance-states)):

    ```sh
    oc get policies.policy.open-cluster-management.io -n nonprod-west-1
    oc get application demo-nonprod-west-1 -n openshift-gitops -o jsonpath='{.status.conditions}'  # (1)!
    ```

    1.  No `demo` Policies a few minutes after the merge means the render failed; this shows the `ComparisonError`.

    A new element starts in `inform`, which changes nothing: objects that don't exist yet are NonCompliant, and templates waiting for the operator are Pending, which `ignorePending` reports as Compliant. That green means "not checked yet".

4.  **Choose the default action** once every violation is one you expect: `default.remediationAction: enforce` in the element's `values.yaml` enforces on every cluster that enables it; `inform` lets each layer opt in with `stack.demo.default.remediationAction: enforce`.

5.  **Un-pin in the element's PR.** Update `feature/demo` from the default branch and set the fleet file's `revision` back to the default branch in that PR. CI checks a base-branch pin against the merge commit, so the merge un-pins the cluster and GitHub may delete the branch.

!!! danger "Never delete a branch a fleet file pins"
    `policystack` stops generating Applications for every cluster on that hub ([When a revision breaks](../reference/fleet.md#when-a-revision-breaks)).

## Dry run

A dry run makes every Policy report what it would change instead of changing it: set `global.remediationAction: inform` in any layer ([Global keys](../concepts/values.md#global-keys)). It overrides every Policy's action, lifecycle Policies included, and ACM applies it to every template, OperatorPolicies too. Nothing is created, patched, deleted or approved.

Read the result per Policy ([Compliance states](../concepts/acm.md#compliance-states)): **Compliant** means enforcing would change nothing; **NonCompliant** means it would, and the template's status message names the objects that differ:

```sh
oc get policies.policy.open-cluster-management.io -n prod-east-1  # replicated Policies, on the hub
oc describe policies.policy.open-cluster-management.io -n prod-east-1 pstack.<policy>-<element>-prod-east-1
```

To dry-run one cluster, put the key in its cluster file, at the revision the cluster reads:

```yaml
# values/clusters/prod-east-1.yaml
global:
  remediationAction: inform # (1)!
```

1.  The schema rejects `enforce`. Remove the key to return to each Policy's own action. `InformOnly` templates stay inform either way: they are checks other templates wait on, and ACM never enforces them.

=== "Branch pin"

    Two PRs. The first adds the key with the change; check the Policies once they evaluate. The second removes the key, and enforcement starts.

=== "Tag pin"

    The cluster reads its cluster file at the tag, so a key added on the default branch never reaches it. To preview `v1.5.0` on a cluster at `v1.4.0`:

    1.  Branch from `v1.5.0`, commit the key, and push the branch.
    2.  Fleet PR: pin that commit's SHA. Check the Policies.
    3.  Fleet PR: pin `v1.5.0`. It lacks the key, so enforcement resumes.

    Keep the branch until step 3 merges: a commit no branch or tag reaches can stop being fetchable, which stops generation.

To dry-run a batch of [new clusters](#onboarding-many-clusters), commit a layer that holds only the key, `values/dry-run.yaml`, and list it last in each new fleet file. Once their Policies have evaluated, a second fleet PR deletes the `- dry-run.yaml` line from each file and enforcement starts. A tag-pinned cluster reads the layer at its tag, so commit it once and tag that commit or a later one.

!!! warning "Limits of a dry run"
    - It doesn't stop removal. A Policy the new revision drops or renames is deleted from the hub, and its copy on the cluster was last seen as `enforce`, so a template with `pruneObjectBehavior` deletes its objects ([What happens on the managed cluster](../concepts/removal.md#what-happens-on-the-managed-cluster)). Argo CD keeps pruning and self-healing as usual. Check the "removed" counts in Render Diff first.
    - It undoes nothing already applied.
    - On a new cluster it previews only the first Policy of each dependency chain ([Dependencies](../concepts/acm.md#dependencies-and-ignorepending)). Under inform the first stays NonCompliant, so the rest stay Pending without evaluating: in `metallb`, only `install` reports, while `config` and `addressing` wait.
    - An installed operator whose Subscription is `Automatic` keeps upgrading: OLM approves those InstallPlans itself ([Operator versions](operators.md)).

## Disabling an element

Set `enabled: false` in a layer listed after every layer that enables it ([Order](../concepts/values.md#order)). The cluster file is always last, so it can turn off anything for one cluster. Upstream's example `environments/prod.yaml` enables `dns`; to turn it off on `prod-east-1`:

```yaml
# values/clusters/prod-east-1.yaml
stack:
  dns:
    enabled: false
  remediations:
    policies:
      samples:
        enabled: false # (1)!
```

1.  `enabled: false` on a policy, template or operator turns off one part of an element.

The Application stays and syncs to zero objects; Argo CD prunes the element's Policies, Placement and PlacementBinding, and ACM removes the policies from the cluster. **What they created stays**, unless a template sets `pruneObjectBehavior`. If the render fails, nothing is pruned ([Removal and pruning](../concepts/removal.md#everyday-removals)).

## Removing an element

1.  Delete `stack/<element>`.
2.  In the same PR, delete every `stack.<elementKey>` block (camelCase, `cert-manager` → `certManager`) under `values/` and in `values.yaml`. CI checks every values file, listed or not, and fails a key that names no element (POLICY035).
3.  Promote as usual. When a cluster's revision no longer has the element, the ApplicationSet deletes that cluster's Application and its Policies. Clusters on older revisions keep it until their pin moves.

Disabling is per cluster and reversible with one line; deleting removes the element everywhere, cluster by cluster as pins move. Both delete the Policies and leave the objects. Other events that delete Applications: [What deletes an Application](../concepts/removal.md#what-deletes-an-application).

## Offboarding a cluster

Delete `fleet/<cluster>.yaml` in a PR, and `values/clusters/<cluster>.yaml` with it (otherwise CI warns that no fleet file reads it). The cluster's Applications and Policies are deleted; what the Policies created stays unless a template prunes. The cluster stays imported in ACM; detach it there if you want it gone.

If the file sets `hub`, the hub built the cluster, and deleting the file abandons it: it keeps running, unmanaged by lifecycle. To delete the cluster instead, set `state: absent`, wait for Policy `absent-lifecycle-<cluster>` to be Compliant, then delete the file ([Destroy](lifecycle.md#destroy), [Abandon](lifecycle.md#abandon)).

!!! warning "Don't reuse a cluster name while its fleet file exists"
    The hub finds a fleet file by ManagedCluster name only. Any cluster imported under that name immediately gets every element the file and its layers enable.

## Pausing removals

If a cluster's Secret in `openshift-gitops`, or its `clusterID` label, disappears even briefly, the ApplicationSet deletes that cluster's Applications and Policies. Pause deletions before an ACM upgrade, which can replace a Secret under a new name, or any work on those Secrets. Pause both ApplicationSets: losing `policystack-lifecycle`'s Applications abandons every cluster the hub built.

```sh
# pause deletes; creates and updates continue
for a in policystack policystack-lifecycle; do
  oc patch applicationset $a -n openshift-gitops --type merge \
    -p '{"spec":{"syncPolicy":{"applicationsSync":"create-update"}}}'
done
```

While paused, a deleted fleet file or element keeps its Applications and Policies until you resume. Resume once every ManagedCluster has a Secret with a `clusterID`:

```sh
oc get managedclusters
oc get secrets -n openshift-gitops -l argocd.argoproj.io/secret-type=cluster -L clusterID
for a in policystack policystack-lifecycle; do
  oc patch applicationset $a -n openshift-gitops --type json \
    -p '[{"op":"remove","path":"/spec/syncPolicy/applicationsSync"}]'
done
```

!!! note "Resume by hand"
    Application `policystack` doesn't remove the patch: `install/` never sets `applicationsSync`, so Argo CD's diff ignores it, while self-heal reverts any other manual edit to the ApplicationSets. The field has no effect if the ApplicationSet controller runs with an explicit `--policy`.
