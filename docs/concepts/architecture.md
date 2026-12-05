# ApplicationSets

How the hub turns fleet files and `stack/` into Argo CD Applications, and how to debug an Application that is missing, misnamed or not syncing. The model is on [How PolicyStack works](overview.md). Argo CD deploys only to the hub: everything it syncs is a Policy, Placement or PlacementBinding in `pstack`, and ACM delivers those to managed clusters.

## ApplicationSets in brief

An **ApplicationSet** is an Application template plus **generators**. Each generator produces parameter sets, optionally filtered by a `selector`; the controller creates one Application per set, deletes it when its set disappears, and re-runs the generators every 3 minutes.

| Generator | One parameter set per | Parameters used |
|---|---|---|
| `clusters` | Argo CD cluster secret | `.name` (the ManagedCluster name), `.metadata.labels` |
| `git` files | Matching YAML file | Every top-level key: `.revision`, `.valueFiles`, `.hub`… |
| `git` directories | Matching directory | `.path.path` (`stack/gitops`), `.path.basenameNormalized` (`gitops`) |
| `matrix` | Combination of two child generators | Both. The second child can use the first's, which is how `stack/*` is read at each cluster's own revision. |

| ApplicationSet | Creates | Present on |
|---|---|---|
| `policystack-install` | Application `policystack`, which syncs `install/` at the hub file's `installRevision` (default branch without one) and creates the other two. | Every hub. The bootstrap command applies it once ([Install PolicyStack](../start/install.md#install-policystack)). |
| `policystack` | One Application per element per cluster. | Every hub |
| `policystack-lifecycle` | One Application per cluster this hub builds, from fleet files with `hub: <hubName>` ([Cluster lifecycle](lifecycle.md)). | Every hub; matches nothing unless a fleet file names the hub. |

## Cluster secrets

The `clusters` generator lists Argo CD cluster secrets (Secrets in `openshift-gitops` labelled `argocd.argoproj.io/secret-type: cluster`). PolicyStack uses them only as that list; Argo CD never connects to the clusters.

ACM puts every ManagedCluster, the hub included, in the built-in ManagedClusterSet `global`. The install chart binds `global` into `openshift-gitops`, where its Placement `global` selects every cluster, and GitOpsCluster `argo-acm-importer-global` creates one secret per selected cluster with the ManagedCluster's labels copied on. The generators read `clusterID`, `local-cluster` and the Global Hub `deploy-mode` label from them.

!!! note
    The Placement tolerates `unreachable` and `unavailable`. Without that, a cluster that loses contact would lose its secret, then its Applications and every Policy they rendered ([What deletes an Application](removal.md#what-deletes-an-application)).

## Generators

### `policystack`

For every cluster secret, ApplicationSet `policystack`:

1. Keeps it only if it has the `clusterID` label, which ACM sets once the cluster's klusterlet (ACM's agent) has joined. Clusters still importing are skipped.
2. Reads the cluster's fleet file at `HEAD` of the default branch. No fleet file means no Applications, and no error.
3. Lists every directory under `stack/` at the fleet file's `revision`.
4. Creates one Application per directory, `<element>-<cluster>`.

The cluster secret decides which fleet file is read:

| Cluster secret | Fleet file |
|---|---|
| The hub's own (label `local-cluster`) | `fleet/hubs/<hubName>.yaml` ([The hub](#the-hub)) |
| A managed hub imported into a Global Hub in `default` mode (label `global-hub.open-cluster-management.io/deploy-mode: default`) | `fleet/hubs/<cluster>.yaml` ([Global Hub](../guides/global-hub.md#layout)) |
| Any other cluster | `fleet/<cluster>.yaml` |

Because generators read directories, not merged Helm values:

- **An element exists per revision.** An element added on a branch gets Applications only on clusters whose `revision` contains it.
- **Disabled elements still get an Application.** It renders zero objects and shows `Synced` with no resources.

The exact generators are in [`install/templates/appset.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/install/templates/appset.yaml).

### Lifecycle generator

Skip this unless the hub builds clusters.

`policystack-lifecycle` creates `lifecycle-<cluster>` for each fleet file with `hub` that this hub should build. It renders `lifecycle/` at the fleet file's `revision` into Policies placed on the **building hub**, since the new cluster doesn't exist yet ([Cluster lifecycle](lifecycle.md)).

| Fleet file has | Rendered by | Policies placed on |
|---|---|---|
| `hub: <this hub's hubName>`, and this hub manages itself (`local-cluster` exists) | This hub | `local-cluster` |
| `hub: <name>` of a managed hub this Global Hub imports in `default` mode | The Global Hub | That managed hub ([Global Hub lifecycle](../guides/global-hub.md#lifecycle)) |
| No `hub` | Nobody: the cluster is imported | |

A hub whose MultiClusterHub disables self-management has no `local-cluster` secret and builds nothing itself.

Fleet files under `fleet/hubs/` or any other subdirectory are never lifecycle fleet files. A `hub` value that is not a DNS label matches nothing instead of failing the whole ApplicationSet. The exact generators are in [`install/templates/lifecycle.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/install/templates/lifecycle.yaml).

## Applications

| Field | `policystack` | `policystack-lifecycle` |
|---|---|---|
| Name | `<element>-<cluster>`, `<element>-<hubName>` for the hub | `lifecycle-<cluster>` |
| Source | `stack/<element>` at the fleet file's `revision` | `lifecycle/` at the same |
| Values files | Element `values.yaml`, root `values.yaml`, each `valueFiles` entry, `values/clusters/<cluster>.yaml` ([Order](values.md#order)). `ignoreMissingValueFiles: true` skips a missing one silently ([Missing files](values.md#missing-files)). | Same |
| Injected values (`valuesObject`) | `selector`, which becomes the [Placement](policies.md#placement); `version`, `channel`; `policystack.libraryMajors`, the policy-library majors this hub renders (a revision on another major fails its render) | `selector` for the building hub, `hub`, `state`, `install`, `version`, `channel` |
| Destination, project | The hub (`https://kubernetes.default.svc`), `default` | Same |
| Finalizer, labels | Argo CD's resources finalizer ([Deletion](#deletion)); `velero.io/exclude-from-backup: "true"` ([Backup and restore](../reference/install.md#backup-and-restore)) | Same |
| History | Last sync only (`revisionHistoryLimit: 1`): older entries, about 700 bytes each, serve only rollback, which automated sync disables | Same |

The Application name is also the Helm release name, which every Policy, Placement and PlacementBinding name includes ([Rendered names](elements.md#rendered-names)). Renaming an element, a cluster or `hubName` therefore deletes and recreates its Policies ([Removal and pruning](removal.md#what-happens-on-the-managed-cluster)).

Sync options, all acting on the hub:

| Option | Effect |
|---|---|
| Automated | Every change at the revision syncs without anyone pressing Sync. |
| `prune` | An object that leaves the render, such as a policy set `enabled: false`, is deleted from `pstack`. |
| `selfHeal` | A hand edit to a Policy or Placement in `pstack` is reverted. |
| `ServerSideApply=true` | Tracks field ownership in `managedFields` instead of a `last-applied-configuration` annotation, halving Policy size in etcd and Argo CD's cache. |
| `ApplyOutOfSyncOnly=true` | A sync applies only objects that differ from Git. |
| `allowEmpty` | Lets a disabled element prune to zero objects, which automated sync otherwise refuses. Element Applications only: `lifecycle/` always renders a `present` or `absent` Policy, so an empty lifecycle render is an error and must not prune everything. |

The destination namespace, `open-cluster-management`, is unused: every rendered object sets `pstack` itself.

### Render cache

Nothing to configure. Each Application lists the files its render reads (the element directory, `lib/`, the root `values.yaml` and its layers) in the [`manifest-generate-paths`](https://argo-cd.readthedocs.io/en/stable/operator-manual/high_availability/#manifest-paths-annotation) annotation. Argo CD reuses the cached render for a new commit unless a changed file is on the list. A commit to `values/clusters/prod-east-1.yaml` re-renders only prod-east-1's Applications; one to `stack/compliance/` only the `compliance-*` Applications at that revision; one to the root `values.yaml` or `lib/` all of them, `lifecycle-*` included. A fleet change alters the Application spec, which always re-renders.

## When a change doesn't arrive { #when-an-application-fails }

Two steps can fail, with different blast radius:

- **Generation**: the ApplicationSet evaluates its generators. A fleet file that doesn't parse, lacks `revision` or pins a missing revision stops every Application on the hub from being created, updated or deleted ([One bad fleet file stops the hub](overview.md#one-bad-fleet-file-stops-the-hub)).
- **Render**: Argo CD runs `helm template` for one Application. A failure shows `ComparisonError` with sync status `Unknown`, and that Application neither syncs nor prunes, so the cluster keeps its last good Policies. A converter error affects one element; a schema error under `stack` in a shared layer fails every Application of every cluster reading that layer, `lifecycle-<cluster>` included ([Schema](values.md#schema)).

Check each stage in order:

| Stage | Check | Usual cause |
|---|---|---|
| Generation | `oc get applicationset policystack -n openshift-gitops -o jsonpath='{.status.conditions[?(@.type=="ErrorOccurred")].message}'` | A bad fleet file. No ApplicationSet `policystack` at all: check `policystack-install` and Application `policystack` ([Install PolicyStack](../start/install.md#install-policystack)). |
| Application exists | `oc get applications.argoproj.io -n openshift-gitops \| grep <cluster>` | No `fleet/<cluster>.yaml` named exactly like the ManagedCluster on the default branch, or the cluster secret lacks `clusterID` because the cluster hasn't joined (`oc get secret -n openshift-gitops -l argocd.argoproj.io/secret-type=cluster -L clusterID`). |
| Render | `oc get application <element>-<cluster> -n openshift-gitops -o jsonpath='{.status.conditions[*].message}'` | A key the schema rejects, a wrong type, a values entry naming no policy, or a `revision` on a policy-library major the hub doesn't support. |
| Render is empty | `oc get policies.policy.open-cluster-management.io -n pstack \| grep <element>-<cluster>` (`<element>-<hubName>` for the hub) | No layer the cluster reads enables the element, or a misspelled values file name, which Argo CD skips silently ([Missing files](values.md#missing-files)). |
| Compliance | `oc get policies.policy.open-cluster-management.io -n <cluster>` (`local-cluster` for the hub) | Under `inform`, `NonCompliant` means the cluster differs and nothing will change it. Under `enforce`, `oc describe` the replicated Policy for each template's message ([Compliance states](acm.md#compliance-states)). |

A render error carries the Helm message. With `stack.gitops.policies.bogus.enabled: true` in a layer:

```text
policy-library: policies.bogus has no templates - add converters/bogus/<template>.yaml
```

Your repository's CI renders every element for every fleet file and checks every pin, so both kinds normally fail the PR instead of the hub ([Validation](../develop/validation.md)).

## Deletion

Both ApplicationSets set `preserveResourcesOnDeletion: false`, so each Application carries Argo CD's resources finalizer and deleting it deletes its Policies, Placement and PlacementBinding. Applications are deleted when their generator stops producing them, for example when a fleet file is deleted ([What deletes an Application](removal.md#what-deletes-an-application)). Every Policy sets `copyPolicyMetadata: false`, so Argo CD never treats ACM's replicated copies as its own. No lifecycle template prunes, so deleting `lifecycle-<cluster>` leaves the cluster running, unmanaged ([Abandon](../guides/lifecycle.md#abandon)).

`policystack-install` is the opposite: it preserves resources and Application `policystack` has no finalizer, so deleting either deletes nothing else ([Teardown](../reference/install.md#teardown)).

## The hub

ACM manages the hub as ManagedCluster `local-cluster` (by default), labelled `local-cluster`. PolicyStack configures it like any cluster, but knows it by `hubName`, set in the bootstrap command ([Install chart](../reference/install.md)):

| | Managed cluster | Hub |
|---|---|---|
| Fleet file | `fleet/<cluster>.yaml` | `fleet/hubs/<hubName>.yaml` ([Hub file](../reference/fleet.md#hub-file)) |
| Cluster values file | `values/clusters/<cluster>.yaml` | `values/clusters/<hubName>.yaml` |
| Applications | `<element>-<cluster>` | `<element>-<hubName>` |
| Policies in `pstack` | `<policy>-<element>-<cluster>` | `<policy>-<element>-<hubName>` |
| Placement selector, replicated Policies namespace | `<cluster>` | The hub's ManagedCluster name, `local-cluster` by default |
| Lifecycle fleet files it builds | | Those with `hub: <hubName>` |

For the hub's compliance, run `oc get policies.policy.open-cluster-management.io -n local-cluster` (or the MultiClusterHub's `localClusterName`), not `-n <hubName>`.

PolicyStack keys the hub on `hubName`, not the ManagedCluster name (`local-cluster` on every hub by default) or `clusterID` (unique, but it changes when a hub is rebuilt, which would rename every hub Application).

### Several hubs, one repo

A hub only has cluster secrets for the ManagedClusters it imports, so `fleet/prod-east-1.yaml` renders only on the hub that manages prod-east-1, and a lifecycle fleet file only on the hub its `hub` names. Every active hub needs its own `hubName`: two with the same name both read the same hub file and both try to build every cluster that names it.

A DR hub doesn't run PolicyStack while passive. At takeover the bootstrap command runs there with the `hubName` of the hub it replaces, so it reads the same hub file and adopts the restored clusters ([Hub disaster recovery](../guides/lifecycle.md#hub-disaster-recovery)).

A managed hub imported into a Global Hub in `default` mode has no `local-cluster`. The Global Hub reads `fleet/hubs/<cluster>.yaml` for it and names its Applications `<element>-<cluster>`, so name its ManagedCluster after its `hubName` ([Global Hub](../guides/global-hub.md#import-modes)).

### Changing `hubName`

!!! warning
    The hub's Applications are renamed, so they and their Policies are deleted and recreated. Fleet files with `hub: <old>` stop matching: their `lifecycle-<cluster>` Applications are deleted and those clusters keep running, unmanaged, until the fleet files name the new hub.

Read the current value with `oc get applications.argoproj.io policystack -n openshift-gitops -o jsonpath='{.spec.source.helm.valuesObject.hubName}'`. To change it:

1. Merge copies of `fleet/hubs/<old>.yaml` and `values/clusters/<old>.yaml` under the new name, and change `hub: <old>` in lifecycle fleet files.
2. Rerun the bootstrap command with `--set-string hubName=<new>` and the same `gitRepo` ([Install PolicyStack](../start/install.md#install-policystack)).
3. Delete the old files. Deleting `fleet/hubs/<old>.yaml` before step 2 makes the old `policystack-install` delete Application `policystack`, and nothing syncs `install/` until you rerun the bootstrap.
