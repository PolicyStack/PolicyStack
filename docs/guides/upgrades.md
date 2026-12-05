# OpenShift upgrades

You set the OpenShift version each cluster should run in its fleet file. PolicyStack moves the cluster there, never backwards, and reports progress as Policy compliance on the hub.

## How it works

| Fleet key | Effect |
|---|---|
| `version` | OpenShift release `x.y.z` the cluster should run. Unset, nothing upgrades the cluster. Required on a cluster a hub builds, where it first picks the install image (the lifecycle render fails with `version is required`). Bumping it never reinstalls a `hive` or `siteconfig` cluster: it is upgraded like any standalone cluster. |
| `channel` | Update channel, such as `stable-4.21`. Unset, the cluster's channel is left as it is. |

Both are keys of `fleet/<cluster>.yaml` (`fleet/hubs/<hubName>.yaml` for a hub). Like every fleet key they are read from the default branch, not at the cluster's `revision` ([Fleet files](../concepts/overview.md#fleet-files)), so a merged bump reaches the cluster within about 6 minutes even if it pins an old tag. The `revision` only decides which version of the `upgrade` element's code runs.

!!! note "Always the full `x.y.z`, and only in the fleet file"
    `version: 4.20` reads as the number `4.2` ([Quote numbers and booleans](../reference/fleet.md#quote-numbers-and-booleans)); CI rejects anything but `x.y.z` ([POLICY050](../reference/rules.md)), and if one merges anyway the guard stays NonCompliant. CI also rejects `version:` or `channel:` at the root of a values file ([POLICY034](../reference/rules.md)): fleet keys outrank every layer, so a layer's `version` would silently upgrade every other cluster reading it, with no fleet diff to review. Argo CD itself would apply it.

On a standalone cluster, `version` must be a direct update from the running version: listed under *Recommended updates* by `oc adm upgrade` (ClusterVersion `status.availableUpdates`), or a conditional update whose risks you accepted ([Conditional updates](#conditional-updates)). That list comes from the update graph for the cluster's channel, served by Red Hat or by your own [update service](#update-service). That is why a minor bump changes `channel` too.

| Cluster | Upgraded by | Writes |
|---|---|---|
| Standalone: imported, built by `hive` or `siteconfig` ([Pick an engine](../concepts/lifecycle.md#pick-an-engine)), and every hub | The [`upgrade` element](#the-upgrade-element), on the cluster | ClusterVersion `spec.channel`, `spec.upstream`, `spec.desiredUpdate` |
| Hosted control plane built by a hub (`hypershift`) | That hub's `present-lifecycle-<cluster>` Policy ([How a Policy builds a cluster](../concepts/lifecycle.md#how-a-policy-builds-a-cluster)) | HostedCluster and NodePool release ([Hosted control planes](#hosted-control-planes)) |
| Hosted control plane PolicyStack didn't build | Nobody. Upgrade its HostedCluster on the hub that hosts it | |

## Upgrade a cluster

For a `hypershift`-built cluster, do step 2 only and watch as in [Hosted control planes](#hosted-control-planes).

1.  On the cluster, run `oc adm upgrade` and pick a version under *Recommended updates*. For a minor upgrade the new minor shows only once the channel moves: merge the `channel` change alone first (it upgrades nothing), then read the list again.
2.  Edit the fleet file in a PR. [Render Diff](../reference/ci.md#render-diff) lists the cluster, because its upgrade Policy changes.

    ```diff
     # fleet/prod-east-1.yaml
     revision: v3.0.0
    -version: 4.20.8
    +version: 4.20.12
     channel: stable-4.20
    ```

3.  Merge. Within about 6 minutes the cluster's `upgrade-upgrade-<cluster>` Policy (Policy `upgrade` of element `upgrade`, [Rendered names](../concepts/elements.md#rendered-names)) turns NonCompliant and the upgrade starts ([Watch an upgrade](#watch-an-upgrade)).

Fleet files bumped in one commit upgrade at the same time: nothing staggers clusters. To stage a fleet, open one PR per group, the next once the last group is Compliant.

## The upgrade element

On by default for every cluster, it renders nothing, not even a Placement, until the fleet file sets `version` or `channel` or a layer sets `stack.upgrade.config.upstream`. For `prod-east-1` with both keys set (on a hub, `<cluster>` is `hubName`):

| Policy | Renders when | Template | Action | Does |
|---|---|---|---|---|
| `channel-upgrade-prod-east-1` | `channel` or `config.upstream` set | `channel-pin` | enforce | Sets ClusterVersion `spec.channel` and `spec.upstream`, each only when set. Not held by the guard, so a disconnected cluster reaches its update service first. |
| `upgrade-upgrade-prod-east-1` | `version` set | `upgrade-guard` | InformOnly | NonCompliant unless `version` is in `availableUpdates`, is a conditional update with every risk accepted, is already desired, or is at or below the running version. |
| | | `upgrade-signature` | InformOnly | Off by default ([Release signature check](#release-signature-check)). NonCompliant while no signature for the target is on the cluster. |
| | | `upgrade-trigger` | enforce | Waits for the guard (and the signature check when on). Sets `desiredUpdate.version` only while `version` is newer than the running version and no update is progressing. Clears `image` and `force` ([Brownfield clusters](#brownfield-clusters)), except for an accepted conditional update. |
| | | `upgrade-progress` | InformOnly | Waits for the trigger. NonCompliant until the cluster has completed `version`. |

- **InformOnly** stays inform even when the Policy enforces, so these checks never change the cluster ([inform, enforce and InformOnly](../concepts/acm.md#inform-enforce-and-informonly)). The console shows the guard and progress as `mustnothave` on ClusterVersion `version`: a deliberate way to report NonCompliant, which deletes nothing.
- **Waits for** is an ACM dependency ([Waiting and ordering](../concepts/elements.md#waiting-and-ordering)): while the guard is NonCompliant the trigger is Pending and writes nothing. `ignorePending` makes the Policy's status show the guard's reason instead of Pending.
- The NonCompliant message ends with the ClusterVersion conditions that explain it: `Progressing`, `Failing` or `Invalid` when True, `ReleaseAccepted` or `RetrievedUpdates` when False.

### Watch an upgrade

```sh
# on the hub: each template's latest message (hub: -n local-cluster pstack.upgrade-upgrade-<hubName>)
oc get policies.policy.open-cluster-management.io -n prod-east-1 pstack.upgrade-upgrade-prod-east-1 \
  -o jsonpath='{range .status.details[*]}{.templateMeta.name}{": "}{.history[0].message}{"\n"}{end}'
# on the cluster
oc adm upgrade
```

| Phase | `upgrade-guard` | `upgrade-trigger` | `upgrade-progress` |
|---|---|---|---|
| Held | NonCompliant, with `Progressing` and, if they explain it, `RetrievedUpdates` or `ReleaseAccepted` | Pending | Pending |
| Running | Compliant | Compliant | NonCompliant, `...; Progressing: Working towards 4.20.12...` |
| Done | Compliant | Compliant | Compliant |

### When it does not move

| You see | Cause | Fix |
|---|---|---|
| Guard NonCompliant, minor bump | `channel` still names the old minor, or is unset | Set `channel` to the new minor. |
| Guard NonCompliant, version is in the channel | `version` needs an intermediate hop, or `availableUpdates` is empty | Pick a version `oc adm upgrade` recommends, hopping in several bumps. Empty list: check the channel and the [update service](#update-service). |
| Guard NonCompliant, `oc adm upgrade --include-not-recommended` lists `version` as not recommended | A known risk matches the cluster, or can't be evaluated | Read each risk, then accept them or pick another version ([Conditional updates](#conditional-updates)). |
| Guard NonCompliant, `<version> is a conditional update. Risks not in stack.upgrade.config.acceptRisks: ...` | `acceptRisks` misses a risk on this update | List the named risks once you've read them. |
| Progress NonCompliant on a disconnected cluster, `ReleaseAccepted` says the update cannot be verified | No signature for the target release, so the CVO refuses it | Add it ([Release signatures](disconnected.md#release-signatures)); turn on the [signature check](#release-signature-check) to catch this earlier. |
| Signature NonCompliant, `no release signature for <version> (<image>)` | No ConfigMap in `openshift-config-managed` holds a signature for that digest | Add it ([Release signatures](disconnected.md#release-signatures)). The trigger waits until it arrives. |
| Progress NonCompliant, `ReleaseAccepted` names a failed precondition | `Upgradeable=False` blocks a minor upgrade, often an admin-ack | Fix the cause, such as the acknowledgement in ConfigMap `admin-acks` in `openshift-config`. There is no force for standalone clusters. |
| All Compliant, cluster on an older version than the fleet's | `version` was lowered or reverted: a target at or below the running version counts as reached | OpenShift doesn't downgrade. Set `version` to what the cluster runs. A bump reverted after the update started still finishes. |
| All Compliant, cluster on a newer version than the fleet's | Someone ran `oc adm upgrade --to` past `version`; the trigger only moves forward, so nothing flags it | Set `version` to what the cluster runs. |

### Release signature check

Before upgrading, the CVO verifies the target release image against a signature from the ConfigMaps in `openshift-config-managed` labelled `release.openshift.io/verification-signatures`; a connected cluster also downloads signatures from Red Hat. Without one, a disconnected cluster's CVO refuses the release with `ReleaseAccepted=False` after the trigger has written `desiredUpdate`, and it sits there until someone reads the ClusterVersion.

`upgrade-signature` checks first: it takes the target's digest from `availableUpdates` and looks for a binaryData key `sha256-<digest>-<n>` in those ConfigMaps, whoever created them. While none matches, it is NonCompliant and the trigger waits. It reports nothing when the target isn't offered (the guard reports that), once the CVO has taken the target, and once the cluster reached it. Turn it on in the disconnected site layer, next to the signatures:

```yaml
# values/datacenters/dc2.yaml
stack:
  upgrade:
    policies:
      upgrade:
        templates:
          signature:
            enabled: true
```

!!! warning "Leave it off on connected clusters"
    Their only labelled ConfigMap is the CVO's own `signatures-managed`, which never holds the next target's signature, so the check would hold every upgrade.

### Conditional updates

Red Hat publishes some update paths with known risks, each with a name, a link to the bug and a rule the CVO evaluates on the cluster. When a risk matches, or can't be evaluated, the version is left out of `availableUpdates` and listed in `status.conditionalUpdates` with `Recommended=False` (or `Unknown`), and the guard holds it. `oc adm upgrade --include-not-recommended` shows why. The risk names:

```sh
oc get clusterversion version \
  -o jsonpath='{range .status.conditionalUpdates[?(@.release.version=="4.20.12")].risks[*]}{.name}{"\t"}{.url}{"\n"}{end}'
```

To take the update, read each link, test the update on a canary, then list the risk names in a layer the cluster reads:

```yaml
# values/clusters/prod-east-1.yaml
stack:
  upgrade:
    config:
      acceptRisks:
        - AROBrokenDNSMasq
```

- The guard passes only when every risk on the target is listed, including risks that don't match this cluster. A risk Red Hat adds after your review holds the upgrade again until you list it.
- The trigger writes `desiredUpdate.version` plus the release image from `conditionalUpdates`, as `oc adm upgrade --allow-not-recommended --to <version>` does ([Updating along a conditional update path](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/updating_clusters/)). Without the image, the CVO sets `Invalid=True` for any version not in `availableUpdates`. `force` stays `false`, so signature verification and preconditions such as admin-acks still apply. The CVO records the accepted risks in `.status.history[0].acceptedRisks`.
- With the signature check on, it checks the conditional release image.
- A listed name also accepts the same risk on any later version, so remove it once the upgrade is done.
- Lists replace whole across layers ([Merge rules](../concepts/values.md#merge-rules)): a shared layer accepts the risk for every cluster reading it unless a later layer sets its own list. Accept in `values/clusters/<cluster>.yaml` for a canary first.

!!! warning "Read at the cluster's revision"
    `acceptRisks` is a values key, so a tag-pinned cluster sees it only once its `revision` includes the commit, while `version` is read at the default branch ([Holding and pausing](#holding-and-pausing)).

??? question "Why not ClusterVersion `spec.desiredUpdate.acceptRisks`?"
    OpenShift 4.22 adds that field only under the `TechPreviewNoUpgrade` feature set, which can't be turned off and blocks minor updates. Other clusters' ClusterVersion schema has no such field, so the element doesn't write it.

### Brownfield clusters

A cluster upgraded by hand before PolicyStack may have `desiredUpdate.image` set by `oc adm upgrade` or the console, and the CVO ignores `desiredUpdate.version` while it is. So the trigger writes `image: ''` (the release image for an accepted conditional update) and `force: false` next to the version, and leaves `desiredUpdate.architecture` alone. While the fleet `version` is newer than the running one, a pending hand-made request that hasn't started is replaced, and a hand-set `force` or `--to-image` doesn't survive.

## Update service

`channel-pin` sets `spec.upstream` from `stack.upgrade.config.upstream`; empty, the default, leaves the cluster's value, and a cluster with none uses Red Hat's public graph. A disconnected cluster has no reachable graph, so every bump holds at the guard until you point it at a local OpenShift Update Service ([Update Service](disconnected.md#update-service) covers running it, its CA and mirrored images):

```yaml
# values/datacenters/dc1.yaml
stack:
  upgrade:
    config:
      upstream: https://osus.example.internal/api/upgrades_info/v1/graph
```

!!! warning
    Removing the key leaves the last URL on the cluster. To go back to the public graph, set `upstream: https://api.openshift.com/api/upgrades_info/v1/graph`. `policies.channel.enabled: false` stops managing `upstream` too.

## Holding and pausing

To hold one cluster back, leave its `version` alone. To stop PolicyStack writing ClusterVersion at all, turn the policies off in a layer the cluster reads:

```yaml
# values/clusters/prod-east-1.yaml
stack:
  upgrade:
    policies:
      upgrade:
        enabled: false # (1)!
      channel:
        enabled: false # (2)!
```

1.  Deletes `upgrade-upgrade-<cluster>`. What the trigger already wrote stays, so an update it already requested still runs.
2.  Stops managing the channel and upstream; the cluster keeps the last values.

!!! warning "Pause before you bump"
    Layers are read at the cluster's `revision`, `version` at the default branch. A tag-pinned cluster sees the pause only once its pin moves to a commit with it: merge that fleet PR before the bump (as in the Tag pin tab of [Dry run](rollout.md#dry-run)). The trigger writes `desiredUpdate` on its first evaluation after the bump, so a pause merged after it is usually too late.

`global.remediationAction: inform` also stops the trigger, along with every other Policy of the clusters reading that layer ([Dry run](rollout.md#dry-run)).

## Hosted control planes

HyperShift owns a hosted control plane's ClusterVersion, so the `upgrade` element's Policies report Compliant there and change nothing. For a `hypershift`-built cluster, the hub's `present-lifecycle-<cluster>` Policy moves HostedCluster `spec.release` when `version` changes, then each NodePool once the control plane completes. Unlike standalone clusters:

- With `channel` set it waits until `version` is in the HostedCluster's `status.version.availableUpdates`; without `channel` it moves at once, unchecked.
- It never applies a `version` below the control plane's desired version.
- There is no pause switch: leave `version` where it is.
- `acceptRisks` doesn't apply. With `channel` set, a conditional update is never in `availableUpdates`, so it holds.

Watching, held downgrades and forcing a blocked minor upgrade: [Building clusters](lifecycle.md#upgrades).

??? question "Why not ClusterCurator or TALM?"
    ClusterCurator, ACM's upgrade resource, runs an upgrade with hooks as a one-shot Job: a failure isn't retried, and a Policy owning it can't tell a finished upgrade from a new one. TALM batches policy remediation with a ClusterGroupUpgrade, also one-shot, and needs its own inform policies. ClusterVersion is declarative, so a Policy can keep enforcing it.
