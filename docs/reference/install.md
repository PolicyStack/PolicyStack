# Install chart

The [install chart](https://github.com/PolicyStack/PolicyStack/tree/main/install) is the only part of PolicyStack applied by hand, once per hub, and only one file of it, `templates/install.yaml`, applied by the bootstrap command ([Install PolicyStack](../start/install.md#install-policystack)). That file is ApplicationSet `policystack-install`. It generates Application `policystack`, which syncs the rest of `install/` from your repository: the two ApplicationSets that turn fleet files into Applications, the `pstack` namespace the Policies live in, the objects that give the ApplicationSets their list of clusters, and the RBAC Argo CD needs to write ACM policy objects. It installs no elements. Everything after the command comes from Git.

```sh
oc delete applicationset policystack-install -n openshift-gitops --cascade=foreground --ignore-not-found
helm template policystack ./install --show-only templates/install.yaml \
  --set-string hubName=<hub> --set-string gitRepo=<url> | oc apply -f -
```

There is no Helm release: `helm template` only renders `policystack-install`. [ApplicationSets](../concepts/architecture.md) explains how the objects work together. [Hub sizing](sizing.md) covers the Argo CD settings a hub with many clusters needs.

!!! note "Two charts under `install/`"
    `install/operators` is a separate chart, rendered once to install ACM and OpenShift GitOps on a new hub ([Install the operators](../start/install.md#install-the-operators)). Application `policystack` doesn't sync it: `install/.helmignore` leaves it out of the chart.

## Values

| Value | Required | Set with | What it does | Changing it later |
|---|---|---|---|---|
| `gitRepo` | Yes | `--set-string` on the bootstrap command | Clone URL of your repository, such as `https://github.com/<org>/<repo>.git`. The `repoURL` of `policystack-install`, of all three ApplicationSets' git generators and of every Application. For a private repository it must equal the `url` of the Argo CD repository Secret that holds its credentials ([Private repository](../start/install.md#install-policystack)). | Create the new repository's Secret first, if it is private, then rerun the bootstrap command with the new `gitRepo`. It re-points `policystack-install` and every Application at once, so the new repository needs `fleet/hubs/<hubName>.yaml`, the commit its `installRevision` names, the same fleet files and every pinned revision. |
| `hubName` | Yes | `--set-string` on the bootstrap command | This hub's name in PolicyStack: picks `fleet/hubs/<hubName>.yaml` and `values/clusters/<hubName>.yaml`, names the hub's Applications `<element>-<hubName>`, and selects the fleet files whose `hub` key names this hub as the builder ([Fleet keys](../concepts/lifecycle.md#fleet-keys), [The hub](../concepts/architecture.md#the-hub)). Use a lowercase DNS label of at most 30 characters, because it ends up in Policy names ([Naming limits](../concepts/policies.md#naming-limits)). Unique per active hub reading the repo; a DR hub takes over the old hub's name. | Rerun the bootstrap command with the new `hubName`. It renames and recreates every hub Application and its Policies, and drops lifecycle Applications for `hub: <old>` ([Changing `hubName`](../concepts/architecture.md#several-hubs-one-repo)). |
| `policyNamespace` | Default `pstack` | `install/values.yaml` | Namespace the chart creates and binds the `global` set into. Elements read their own copy from the root `values.yaml`. | Leave at `pstack`. Changing it, even in both files, renames every Policy, so all are deleted and recreated ([Removal and pruning](../concepts/removal.md)). If `install/values.yaml` and the root `values.yaml` differ, elements render into a namespace this chart did not create or bind: their Applications fail to sync or their Placements select nothing. CI rule [POLICY071](rules.md) compares the two files. |

The chart only checks that `gitRepo` and `hubName` are set. A `hubName` with uppercase letters or `_` passes, but the hub's Applications are never created: if a hub file of that name exists, `policystack` shows an `ErrorOccurred` condition with the API server's invalid-name message. Fix it by rerunning the bootstrap command with a valid `hubName`, and name the hub's files to match.

`policystack-install` stores both values, and passes only these two to Application `policystack`: every other value, `policyNamespace` included, comes from `install/values.yaml` at the hub file's `installRevision`. Read them back with `oc get applications.argoproj.io policystack -n openshift-gitops -o jsonpath='{.spec.source.helm.valuesObject}'`.

## Objects

Three different objects are called `global`: ACM's built-in ManagedClusterSet that contains every ManagedCluster, and this chart's ManagedClusterSetBindings and Placement that use it. Application `policystack` and the first ApplicationSet share the name, as different kinds. The Application name has no dash, so it can't collide with an element Application, `<element>-<cluster>`.

| Object | Name | Namespace | Why it exists |
|---|---|---|---|
| ApplicationSet | `policystack-install` | `openshift-gitops` | Reads `fleet/hubs/<hubName>.yaml` at HEAD of the default branch and generates Application `policystack`. The bootstrap command applies it; after that, Application `policystack` manages it. Sets `preserveResourcesOnDeletion: true`, so deleting it deletes only that Application. |
| Application | `policystack` | `openshift-gitops` | Syncs `install/` at the hub file's `installRevision` (HEAD without one), with self-heal on, prune off and no resources finalizer. Client-side apply: never add `ServerSideApply=true`, whose server-side dry run sends the ManagedClusterSetBindings to ACM's bind check before the ClusterRole below exists. |
| ApplicationSet | `policystack` | `openshift-gitops` | One Application per element per cluster that has a fleet file and a `clusterID` label ([`policystack`](../concepts/architecture.md#policystack)). |
| ApplicationSet | `policystack-lifecycle` | `openshift-gitops` | One Application per cluster this hub builds, from fleet files with `hub: <hubName>` ([Lifecycle generator](../concepts/architecture.md#lifecycle-generator)). |
| Namespace | `pstack` (`policyNamespace`) | | Holds every Policy, PolicySet, Placement and PlacementBinding the Applications render. |
| ManagedClusterSetBinding | `global` | `openshift-gitops`, `pstack` | A Placement can only select clusters from sets bound into its own namespace. `openshift-gitops` is for the Placement below; `pstack` for every element Placement. |
| Placement | `global` | `openshift-gitops` | Selects every cluster for the GitOpsCluster. Tolerates `unreachable` and `unavailable`, so a cluster that loses contact keeps its Argo CD secret, and with it its Applications and Policies ([Cluster secrets](../concepts/architecture.md#cluster-secrets)). |
| GitOpsCluster | `argo-acm-importer-global` | `openshift-gitops` | Creates an Argo CD cluster secret, with the ManagedCluster's labels, for each cluster the Placement selects. The secrets are only the ApplicationSets' list of clusters: `argoServer.cluster` is `notused`, a placeholder for a required field nothing reads, and every Application deploys to the hub. |
| ClusterRole, ClusterRoleBinding | `openshift-gitops-policy-admin` | | The OpenShift GitOps application controller cannot create or change ACM policy objects. Grants it get, list, watch, create, update, patch and delete on `policies`, `configurationpolicies`, `certificatepolicies`, `operatorpolicies`, `policysets`, `placementbindings`, `placementrules`, `placements`, `placementdecisions` and the two status subresources, the role from ACM's ["Policy definitions with GitOps"](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/gitops/). It also grants the same verbs on `managedclustersetbindings`, and `create` on `managedclustersets/bind` for the set `global` only, which ACM requires before Argo CD can create the two bindings. Bound only to `openshift-gitops-argocd-application-controller`, which is why PolicyStack needs the default Argo CD instance. |

!!! warning "AppProject `default`"
    Application `policystack` and every Application the ApplicationSets generate use the `default` AppProject, which the chart does not create. OpenShift GitOps ships it unrestricted. If yours is restricted, allow your repository's URL as a source; `https://kubernetes.default.svc` with namespaces `openshift-gitops`, `open-cluster-management` and `pstack` as destinations; and the cluster-scoped kinds Namespace, ClusterRole and ClusterRoleBinding in `clusterResourceWhitelist`. Otherwise Application `policystack`, and then every other Application, shows an error saying the source repository, destination or resource is not permitted in project `default`.

!!! warning "Argo CD's own permissions"
    Application `policystack` creates Namespace `pstack` and the ClusterRole and ClusterRoleBinding above with the default cluster roles OpenShift GitOps gives the `openshift-gitops` instance. An instance with `spec.defaultClusterScopedRoleDisabled: true` has none of them ([Customizing permissions by creating user-defined cluster roles for cluster-scoped instances](https://docs.redhat.com/en/documentation/red_hat_openshift_gitops/1.20/html/declarative_cluster_configuration/customizing-permissions-by-creating-user-defined-cluster-roles-for-cluster-scoped-instances)). There, grant the application controller create, get, list, watch, update and patch on those three kinds yourself, plus `escalate` and `bind` on ClusterRoles, or the first sync fails as forbidden.

### Backup and restore

ACM's cluster backup (the hub backup and restore operator) continuously restores the active hub's objects onto a passive DR hub. The three ApplicationSets, their Applications (Application `policystack` included), the Placement and the GitOpsCluster carry `velero.io/exclude-from-backup: "true"` so the passive hub doesn't start PolicyStack while the active hub still runs: a restored `policystack-lifecycle` would build the active hub's clusters a second time. CI rule [POLICY071](rules.md) fails if the label goes missing.

The namespace, bindings and RBAC are not excluded and are harmless if restored. The repository Secret is not in the backup either. After a takeover, create the Secret and run the bootstrap command on the new hub with the `hubName` of the hub it replaces ([Hub disaster recovery](../guides/lifecycle.md#hub-disaster-recovery)).

### What Argo CD never deletes

Every object in `install/` carries `argocd.argoproj.io/sync-options: Prune=false,Delete=false`, and Application `policystack` has no resources finalizer. So deleting `policystack-install` or Application `policystack`, or an `install/` change that drops an object, deletes nothing on the hub. An object a later `install/` drops shows OutOfSync (requires pruning) on `policystack`; delete it by hand once nothing uses it.

Self-heal restores the rest. While Application `policystack` exists, it puts back an `install/` object you delete or edit by hand, the ApplicationSets included. A deleted `policystack` or `policystack-lifecycle` comes back only after its Applications and their Policies are already gone. Removing PolicyStack is a deliberate `oc delete`, `policystack-install` first ([Teardown](#teardown)).

### Recover `policystack-install`

Application `policystack` applies `policystack-install` from Git too, so a bad `install/` commit can break it: a hand-applied fix is reverted by self-heal within seconds, and a `policystack-install` whose generator no longer finds the hub file deletes Application `policystack`, leaving nothing that syncs. CI fails both cases (POLICY071), but if one reaches a hub:

1.  Fix Git: revert the commit, or set `installRevision` in `fleet/hubs/<hubName>.yaml` to a commit that worked ([Hub file](fleet.md#hub-file)).
2.  Rerun the bootstrap command from a clone at that fixed commit. Its first line removes the broken `policystack-install` and Application `policystack` before the second applies the good one.

A failed sync retries five times, about 3 minutes in all, then stops until the next commit, so a fix in Git is picked up without the bootstrap whenever `policystack-install` itself still works.

### Teardown

To remove PolicyStack from a hub, delete `policystack-install` first, or Application `policystack` recreates the other two ApplicationSets:

```sh
oc delete applicationset policystack-install -n openshift-gitops --cascade=foreground
oc delete applicationset policystack policystack-lifecycle -n openshift-gitops
```

The first command deletes only `policystack-install` and Application `policystack`: `policystack-install` preserves the Application's resources, and the Application has no finalizer. `--cascade=foreground` waits until both are gone. Without it, self-heal can recreate `policystack-install` before Argo CD removes the Application.

The second deletes every element and lifecycle Application, and each Application deletes the Policies it rendered. ACM then stops applying them, but what they created on the clusters stays, operators included ([What happens on the managed cluster](../concepts/removal.md#what-happens-on-the-managed-cluster)). Clusters this hub built keep running, unmanaged ([Abandon](../guides/lifecycle.md#abandon), [Destroy and abandon](../concepts/lifecycle.md#destroy-and-abandon)).

The rest of the chart's objects stay too, because of `Delete=false`. Once `oc get policies.policy.open-cluster-management.io -n pstack` returns nothing, remove the rest. Skip any object you created yourself before PolicyStack adopted it:

```sh
oc delete gitopscluster argo-acm-importer-global -n openshift-gitops  # (1)!
oc delete placement global -n openshift-gitops
oc delete managedclustersetbinding global -n openshift-gitops
oc delete clusterrolebinding,clusterrole openshift-gitops-policy-admin
oc delete namespace pstack
```

1.  ACM then removes the cluster secrets it created, unless another GitOpsCluster selects the same clusters.

!!! note "`--cascade=orphan` is not a way to stop"
    It deletes only the ApplicationSets. The Applications keep syncing from Git, so PolicyStack keeps managing every cluster. Once `policystack-install` is gone, use it to recreate `policystack` or `policystack-lifecycle` without touching the Policies. While `policystack-install` exists, self-heal recreates them anyway.

## Preview

```sh
helm template policystack ./install --set-string hubName=acm-dc1 --set-string gitRepo=https://github.com/<org>/<repo>.git
```

Run from the root of your repository. It renders what Application `policystack` syncs; add `--show-only templates/install.yaml` to see `policystack-install` alone. A merged change under `install/`, which only a framework update brings, reaches a hub when its hub file's `installRevision` includes it: at the merge on a hub without `installRevision`, or when you move it. It then reaches every cluster on that hub at once, because the ApplicationSets are not pinned to any fleet file's `revision`. Render Diff shows it on the PR ([Install chart](../guides/upgrading.md#install-chart), [Hub file](fleet.md#hub-file)).
