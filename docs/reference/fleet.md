# Fleet files

A fleet file, `fleet/<cluster>.yaml`, enrolls one cluster: while it exists on the default branch, the hub creates that cluster's Applications from the `revision` and values layers it names ([model](../concepts/overview.md#fleet-files)). Your repository adds them; the validator fixtures in [`tools/validator/testdata/clusters/`](https://github.com/PolicyStack/PolicyStack/tree/main/tools/validator/testdata/clusters) are working examples. A hub uses a [hub file](#hub-file).

=== "Imported cluster"

    ```yaml
    # fleet/prod-east-1.yaml
    revision: main # (1)!
    channel: stable-4.20 # (2)!
    valueFiles: # (3)!
      - environments/prod.yaml
      - datacenters/dc1.yaml
      - platforms/aws.yaml
    ```

    1.  Branch, tag or SHA that every Application of this cluster renders `stack/`, `values.yaml` and `values/` from ([Revision](#revision)).
    2.  Enforced as ClusterVersion `spec.channel` as soon as the file merges, by the `upgrade` element ([OpenShift upgrades](../guides/upgrades.md)). Leave it out to keep the cluster's channel.
    3.  Paths under `values/`, lowest precedence first ([Order](../concepts/values.md#order)). `values/clusters/prod-east-1.yaml` is added last without being listed.

=== "Hub-built cluster"

    ```yaml
    # fleet/hcp-kubevirt.yaml
    revision: main
    hub: acm-dc1 # (1)!
    version: 4.20.8 # (2)!
    valueFiles:
      - environments/nonprod.yaml
      - platforms/kubevirt.yaml # (3)!
    ```

    1.  The `hubName` of the hub that builds this cluster ([Cluster lifecycle](../concepts/lifecycle.md)). CI requires `fleet/hubs/acm-dc1.yaml` to exist.
    2.  Required with `hub`: the release the hub installs.
    3.  Sets `install` (KubeVirt, two workers) for every cluster that lists it. The fleet file's own `install` is merged over it ([Install keys](lifecycle.md#install-keys)).

## File name

`fleet/<cluster>.yaml`, where `<cluster>` is exactly the ManagedCluster name (`oc get managedclusters`). A `.yml` file, a different case or a typo enrolls nothing, and CI doesn't flag it. Files in any other subdirectory than `fleet/hubs/`, such as `fleet/prod/edge-1.yaml`, are ignored too. Cluster names count against the [30-character budget](../concepts/elements.md#naming-limits) of Policy names.

## Keys

The `policystack` ApplicationSet reads `revision`, `valueFiles`, `version` and `channel`. `policystack-lifecycle` reads every key, only in files that set `hub`. `policystack-install` reads only a hub file's `installRevision` ([ApplicationSets](../concepts/architecture.md)).

| Key | Required | Effect |
|---|---|---|
| `revision` | Yes | Branch, tag or SHA every Application of the cluster renders from ([Revision](#revision)). |
| `valueFiles` | No | Values layers relative to `values/` (`environments/prod.yaml`, not `values/environments/prod.yaml`), lowest precedence first. Argo CD skips an entry missing at the revision silently, so CI fails it (POLICY052). |
| `hub` | No | `hubName` of the hub that builds the cluster. Without it, import the cluster yourself. Removing it with `state` and `install` abandons a built cluster ([Abandon](../guides/lifecycle.md#abandon)). |
| `state` | No | `present` (default) or `absent`, which destroys the cluster ([Destroy](../guides/lifecycle.md#destroy)). Requires `hub`. |
| `install` | No | What to build: engine, platform, nodes ([Install keys](lifecycle.md#install-keys)). Applied above every layer's `install`. Elements ignore it. Requires `hub`. |
| `version` | With `hub` | OpenShift release, `x.y.z`: the release the hub installs (missing, `lifecycle-<cluster>` fails with `version is required`). Afterwards, and on any imported cluster or hub, a newer release starts an upgrade, run by the hub for HyperShift-built clusters and by the `upgrade` element elsewhere ([OpenShift upgrades](../guides/upgrades.md)). |
| `channel` | No | Update channel: HostedCluster `spec.channel` on HyperShift-built clusters, ClusterVersion `spec.channel` (through the `upgrade` element) everywhere else. Unset, the channel is left alone. |
| `installRevision` | No, hub files only | Tag, SHA or protected branch at which this hub syncs `install/`. Absent: HEAD of the default branch ([Hub file](#hub-file)). |

`version` and `channel` are accepted only in fleet files (POLICY034 rejects them in a layer), so the clusters a merge upgrades are exactly the fleet files it changes, each listed in the PR's [Render Diff](ci.md#render-diff).

### What CI rejects

POLICY050 checks every fleet file in your CI and in `mise run validate`: YAML errors, unknown or empty keys, unquoted values Argo CD would misread ([Quote numbers and booleans](#quote-numbers-and-booleans)), bad `valueFiles` entries, a `hub` with no hub file, and every key combination the table above forbids. The full list is the POLICY050 row in [Validator rules](rules.md).

POLICY052 then checks the `revision` ([Revision](#revision)) and each `installRevision`: it fails one that doesn't resolve, or whose commit has no `install/templates/install.yaml`.

### Quote numbers and booleans

!!! warning
    Argo CD reads fleet files as YAML 1.1 into untyped values, then templates them as text. `revision: 1.10` becomes `1.1`, `revision: 20261003` becomes `2.0261003e+07`, `revision: on` becomes `true`, and `version: 4.20` becomes `4.2`. Each names a ref that doesn't exist, which stops Application generation. Write `"1.10"`, `"20261003"`, `"on"`. POLICY050 catches every case.

## Revision

`revision` is a branch (slashes work, `release/2026-11`), a tag, `HEAD` (the default branch), or a lowercase commit SHA of 40 characters or at least the first 7. Argo CD tries a full SHA, then a branch or tag of that name, then an abbreviated SHA. If a branch and a tag share a name, the pick is undefined, so never reuse a name. A branch follows every push; a tag or SHA changes only when you edit `revision` ([Choosing a pin](../guides/rollout.md#choosing-a-pin)).

POLICY052 fails a PR when the revision doesn't resolve, or its commit lacks what the file uses:

```yaml title="fleet/prod-east-1.yaml"
revision: v1.4.0  # (1)!
hub: acm-dc1      # (2)!
version: 4.20.8   # (3)!
```

1.  Must contain `stack/` and every `valueFiles` entry. A typo, or a branch such as `gh-pages`, fails.
2.  Must contain `lifecycle/` (CI looks for `lifecycle/converters/_hypershift/`, present in every revision that can build clusters, whatever the engine).
3.  Must contain `stack/upgrade`. If a layer sets `stack.upgrade.enabled: false`, `version` and `channel` do nothing except on HyperShift-built clusters, whose upgrades the hub runs.

POLICY052 also fails a `revision` on a newer framework release (from `.copier-answers.yml`) than the `install/` of the hub that renders it ([Hub and revision skew](compatibility.md#hub-and-revision-skew)): a hub file's own hub, the `hub` it names, or for an imported cluster any hub: CI can't tell which hub imports it, so one hub that renders it is enough.

??? note "Two rules that read oddly at first"
    - **A pin to the PR's base branch is checked against the merge commit.** In a PR to `main`, `revision: main` resolves to `main` after the merge, so a PR that adds a fleet file and the values it lists passes.
    - **A `values/clusters/<name>.yaml` that no fleet file reads is a warning, not an error.** A tag-pinned cluster's file is merged and tagged before the fleet PR that pins that tag, so for a while no fleet file reads it ([First cluster](../start/first-cluster.md)). Delete the ones you don't use.

### When a revision breaks

CI checks the pin only at merge. A branch deleted later, including a PR branch GitHub deletes on merge, stops Application generation for the whole hub ([One bad fleet file stops the hub](../concepts/overview.md#one-bad-fleet-file-stops-the-hub)). Pin tags, SHAs or protected branches. To see the generation error:

```sh
oc get applicationset policystack policystack-lifecycle -n openshift-gitops \
  -o jsonpath='{range .items[*]}{.metadata.name}: {.status.conditions[?(@.type=="ErrorOccurred")].message}{"\n"}{end}'
```

## Hub file

A hub reads `fleet/hubs/<hubName>.yaml`, never `fleet/<cluster>.yaml` ([The hub](../concepts/architecture.md#the-hub)). It lists shared layers only, the ones a managed cluster with the same environment, datacenter, platform and node layout would list. Everything only this hub gets goes in `values/clusters/<hubName>.yaml`, read last without being listed:

```yaml
# fleet/hubs/acm-dc1.yaml
revision: main
valueFiles:                     # lowest precedence first
  - environments/prod.yaml
  - datacenters/dc1.yaml
  - platforms/baremetal.yaml
  - topologies/single-node.yaml # (1)!
  - profiles/platform.yaml      # (2)!
# values/clusters/acm-dc1.yaml  # (3)!
```

1.  Only on a single-node hub ([`single-node.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/values/topologies/single-node.yaml)).
2.  If you copied it ([`platform.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/values/profiles/platform.yaml)).
3.  Not listed: always read last. It holds the hub's own settings:
    - `stack.gitops.policies.instance` and `link` off, so PolicyStack never reconciles the Argo CD instance that delivers it. The launcher writes this when you give it a hub name; it changes nothing until `gitops` is on.
    - From [Install the operators](../start/install.md#install-the-operators): `stack.acm.config.availabilityConfig` and fixes to match operators already running. That step renders with `-f values/clusters/<hubName>.yaml`.
    - At [handover](../guides/operators.md#hand-the-operators-to-policystack), `enabled: true` for `acm` and `gitops`.
    - Elements that run once per hub, such as ACS `central` ([ACS](../elements/acs.md)).

Every element the shared layers enable, at the action they set, runs on the hub too. A hub file may not set `hub`, `state` or `install`: a hub cannot build itself, and `policystack-lifecycle` never reads `fleet/hubs/`.

Only a hub file may set `installRevision`: a tag, SHA or protected branch of your repository at which Application `policystack` syncs `install/` (the ApplicationSets and their objects) on this hub, independently of `revision`, which pins what the hub's elements render. `policystack-install` reads it at HEAD, so a change reaches the hub within minutes of the merge. Without it, the hub takes every `install/` change on the default branch at merge.

!!! warning "Pinning `installRevision`"
    A hub that pins `installRevision` must pin the clusters it renders to tags or SHAs too, its own `revision` included. POLICY052 fails a pin newer than the hub's `installRevision`, so a cluster on the default branch would fail every framework update PR. For a canary, pin some hubs and move the pin by PR, one hub at a time ([Install chart](../guides/upgrading.md#install-chart)).

A managed hub imported into a Global Hub in default mode has no `local-cluster`; the global hub reads `fleet/hubs/<cluster>.yaml` for it, by its ManagedCluster name there ([Global Hub](../guides/global-hub.md#layout)).

## Labels

PolicyStack reads five labels and ignores all others. The ApplicationSets read them from the cluster's Argo CD Secret in `openshift-gitops`, which ACM's GitOpsCluster creates from the ManagedCluster; the Placement reads `name` from the ManagedCluster. You set only the last one.

| Label | Set by | Effect |
|---|---|---|
| `clusterID` | ACM | Set from the cluster's ClusterVersion ID when it joins. Selects the cluster's Argo CD Secret. A cluster without it gets no Applications. |
| `local-cluster` | ACM, on the hub | Switches to the hub file and to `hubName` for the Application names and the `values/clusters/` file. The Placement still selects the real ManagedCluster name. |
| `name` | ACM | The Placement selects the cluster by it ([Placement](../concepts/policies.md#placement)). |
| `apps.open-cluster-management.io/cluster-name` | ACM GitOpsCluster, on the Secret only | Matches `hub` to a managed hub imported into a Global Hub in default mode ([Global Hub](../guides/global-hub.md#lifecycle)). |
| `global-hub.open-cluster-management.io/deploy-mode` | You, when importing a managed hub into a Global Hub | `default` switches that hub to `fleet/hubs/<cluster>.yaml` ([Global Hub](../guides/global-hub.md)). |

!!! danger "Label and Secret rights decide what a cluster runs"
    PolicyStack installs no RBAC around these labels. Anyone who can label ManagedClusters or edit Secrets in `openshift-gitops` can change what a cluster runs, for example by adding `local-cluster` to a spoke so it reads the hub's file. Keep those rights to hub admins. Who may change `fleet/` is set in your repository ([Required checks](ci.md#required-checks)).
