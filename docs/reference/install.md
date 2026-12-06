# Install chart

The [install chart](https://github.com/PolicyStack/PolicyStack/tree/main/install) is the only part of PolicyStack applied by hand, once per hub. The bootstrap command ([Install PolicyStack](../start/install.md#install-policystack)) renders one file of it, `templates/install.yaml`, and applies it: that file is ApplicationSet `policystack-install`. It generates Application `policystack`, which syncs the rest of `install/` from your repository. Everything after the command comes from Git; the chart installs no elements.

```sh
oc delete applicationset policystack-install -n openshift-gitops --cascade=foreground --ignore-not-found
helm template policystack ./install --show-only templates/install.yaml \
  --set-string hubName=<hub> --set-string gitRepo=<url> | oc apply -f -
```

There is no Helm release: `helm` only renders. How the objects work together: [ApplicationSets](../concepts/architecture.md). Large hubs: [Hub sizing](sizing.md).

!!! note "Two charts under `install/`"
    `install/operators` is a separate chart, rendered once to install ACM and OpenShift GitOps on a new hub ([Install the operators](../start/install.md#install-the-operators)). `install/.helmignore` keeps it out of what Application `policystack` syncs.

## Values

| Value | Set with | What it does | Changing it later |
|---|---|---|---|
| `gitRepo` (required) | `--set-string` on the bootstrap command | Clone URL of your repository, such as `https://github.com/<org>/<repo>.git`. The `repoURL` of `policystack-install`, of every ApplicationSet's git generator and of every Application. For a private repository it must equal the `url` of the Argo CD repository Secret. | Create its Secret first, then rerun the bootstrap command. Every Application moves at once, so the new repository needs the same hub file, fleet files and pinned revisions, and the `installRevision` commit. |
| `hubName` (required) | `--set-string` on the bootstrap command | This hub's name in PolicyStack. Picks `fleet/hubs/<hubName>.yaml` and `values/clusters/<hubName>.yaml`, names the hub's Applications `<element>-<hubName>`, and selects the fleet files whose `hub` key names this hub ([The hub](../concepts/architecture.md#the-hub)). A lowercase DNS label of at most 30 characters, because it ends up in Policy names ([Naming limits](../concepts/elements.md#naming-limits)). Unique per active hub reading the repository; a DR hub takes over the old hub's name. | Rerun the bootstrap command. Every hub Application and Policy is recreated under the new name, and lifecycle Applications for `hub: <old>` are dropped ([Several hubs, one repo](../concepts/architecture.md#several-hubs-one-repo)). |
| `policyNamespace` (default `pstack`) | `install/values.yaml` | Namespace the chart creates and binds the `global` cluster set into. Elements read their own copy from the root `values.yaml`. | Leave it. Changing it renames every Policy, so all are deleted and recreated ([Removal and pruning](../concepts/removal.md)), and its length comes out of every Policy name's budget ([Naming limits](../concepts/elements.md#naming-limits)). If the two files differ, elements render into a namespace this chart didn't create or bind: their Applications fail to sync or their Placements select nothing; [POLICY071](rules.md) compares them. |

The chart checks only that `gitRepo` and `hubName` are set. `policystack-install` stores both and passes only these two to Application `policystack`; every other value comes from `install/values.yaml` at the hub file's `installRevision`. Read them back with `oc get applications.argoproj.io policystack -n openshift-gitops -o jsonpath='{.spec.source.helm.valuesObject}'`.

## Objects

Three objects are named `global`: ACM's built-in ManagedClusterSet of every ManagedCluster, and this chart's ManagedClusterSetBindings and Placement that use it. ApplicationSet `policystack` and Application `policystack` share the name as different kinds. Application `policystack` has no dash, so it can't collide with an element Application, `<element>-<cluster>`.

| Object | Name | Namespace | Why it exists |
|---|---|---|---|
| ApplicationSet | `policystack-install` | `openshift-gitops` | Reads `fleet/hubs/<hubName>.yaml` at HEAD of the default branch and generates Application `policystack`. Applied by the bootstrap command, then managed by Application `policystack`. `preserveResourcesOnDeletion: true`, so deleting it deletes only that Application. |
| Application | `policystack` | `openshift-gitops` | Syncs `install/` at the hub file's `installRevision` (HEAD without one). Self-heal on, prune off, no resources finalizer. Client-side apply: never add `ServerSideApply=true`, whose dry run sends the ManagedClusterSetBindings to ACM's bind check before the ClusterRole below exists. |
| ApplicationSet | `policystack` | `openshift-gitops` | One Application per element per cluster with a fleet file and a `clusterID` label ([`policystack`](../concepts/architecture.md#policystack)). |
| ApplicationSet | `policystack-lifecycle` | `openshift-gitops` | One Application per cluster this hub builds, from fleet files with `hub: <hubName>` ([Lifecycle generator](../concepts/architecture.md#lifecycle-generator)). |
| Namespace | `pstack` | | Holds every Policy, PolicySet, Placement and PlacementBinding. |
| ManagedClusterSetBinding | `global` | `openshift-gitops`, `pstack` | A Placement selects only from sets bound into its own namespace: `openshift-gitops` for the Placement below, `pstack` for every element Placement. |
| Placement | `global` | `openshift-gitops` | Selects every cluster for the GitOpsCluster. Tolerates `unreachable` and `unavailable`, so a cluster that loses contact keeps its cluster secret, and with it its Applications and Policies ([Cluster secrets](../concepts/architecture.md#cluster-secrets)). |
| GitOpsCluster | `argo-acm-importer-global` | `openshift-gitops` | Creates an Argo CD cluster secret, with the ManagedCluster's labels, per selected cluster. The secrets only list clusters for the ApplicationSets: `argoServer.cluster` is `notused`, a placeholder nothing reads, and every Application deploys to the hub. |
| ClusterRole, ClusterRoleBinding | `openshift-gitops-policy-admin` | | The GitOps application controller can't write ACM policy objects. Grants all verbs on `policies`, `configurationpolicies`, `certificatepolicies`, `operatorpolicies`, `policysets`, `placementbindings`, `placementrules`, `placements`, `placementdecisions` and the two status subresources (ACM's ["Policy definitions with GitOps"](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/gitops/) role), the same on `managedclustersetbindings`, and `create` on `managedclustersets/bind` for set `global` only. Bound only to `openshift-gitops-argocd-application-controller`, which is why PolicyStack needs the default Argo CD instance. |

!!! warning "AppProject `default`"
    Every PolicyStack Application uses the `default` AppProject, which the chart doesn't create. OpenShift GitOps ships it unrestricted. If yours is restricted, allow your repository's URL as a source; `https://kubernetes.default.svc` with namespaces `openshift-gitops`, `open-cluster-management` and `pstack` as destinations; and Namespace, ClusterRole and ClusterRoleBinding in `clusterResourceWhitelist`.

!!! warning "Argo CD's own permissions"
    Application `policystack` creates Namespace `pstack`, the ClusterRole and the ClusterRoleBinding with the default cluster roles OpenShift GitOps gives instance `openshift-gitops`. An instance with `spec.defaultClusterScopedRoleDisabled: true` has none ([Customizing permissions](https://docs.redhat.com/en/documentation/red_hat_openshift_gitops/1.20/html/declarative_cluster_configuration/customizing-permissions-by-creating-user-defined-cluster-roles-for-cluster-scoped-instances)): grant the application controller create, get, list, watch, update and patch on those three kinds, plus `escalate` and `bind` on ClusterRoles.

## Existing hub

`install/operators` always renders both operators. Next to a GitOps you installed yourself it adds a second OperatorGroup, and OLM marks the running GitOps operator `Failed` with `TooManyOperatorGroups` and stops upgrading it. Pick the case that matches the hub:

=== "Runs GitOps, not ACM"

    Common on clusters that came with OpenShift GitOps, such as demo environments. Match the chart to the GitOps you have:

    1.  Run step 1 of [Existing hub: check compatibility](../guides/operators.md#existing-hub-check-compatibility) and compare with its table.
    2.  Write the fix into `values/clusters/<hub>.yaml`, merged into the `stack.gitops` map the launcher wrote. Handover reads the same file later. Most installs differ only in the OperatorGroup name:

        ```yaml
        # values/clusters/<hub>.yaml
        stack:
          gitops:
            operatorPolicies:
              gitops:
                operatorGroup:
                  name: openshift-gitops-operator-og
        ```

    3.  Run the [Install the operators](../start/install.md#install-the-operators) command. `oc apply` updates your GitOps objects in place and adds ACM.

    If GitOps runs in another namespace, its Subscription name differs from the package name, or its Subscription uses a catalog other than `redhat-operators`, render ACM only, and leave the `gitops` element off at handover:

    ```sh
    until helm template install/operators -f stack/acm/values.yaml -f stack/gitops/values.yaml \
          -f values/clusters/<hub>.yaml --set stack.gitops.operatorPolicies.gitops=null | oc apply -f -; do sleep 30; done
    ```

=== "Runs ACM and GitOps"

    Skip Install the operators: both keep running as they are. Run the [compatibility checks](../guides/operators.md#existing-hub-check-compatibility) before enabling the `acm` or `gitops` element.

=== "Runs ACM, not GitOps"

    Install GitOps from OperatorHub following the Red Hat docs (namespace `openshift-gitops-operator`, channel `latest`). Don't run `install/operators`: it would create a second Subscription for ACM.

Hubs set up with ACM's GitOps guide often already have ManagedClusterSetBinding `global` in `openshift-gitops` and ClusterRole and ClusterRoleBinding `openshift-gitops-policy-admin`. Application `policystack` adopts them: it applies the chart's fields over theirs and manages them from then on.

## Troubleshooting

No Applications about 6 minutes after the bootstrap. Read `policystack-install` first, then Application `policystack`, then ApplicationSet `policystack`:

```sh
oc get applicationset policystack-install -n openshift-gitops \
  -o jsonpath='{.status.conditions[?(@.type=="ErrorOccurred")].message}'
oc get applications.argoproj.io policystack -n openshift-gitops \
  -o jsonpath='{range .status.conditions[*]}{.type}: {.message}{"\n"}{end}'
oc get applicationset policystack -n openshift-gitops \
  -o jsonpath='{.status.conditions[?(@.type=="ErrorOccurred")].message}'
```

| Cause | Symptom |
|---|---|
| Hub file missing, not on the default branch, or named other than `hubName` | No Application `policystack` and no error. |
| Repository Secret missing, or its `url` differs from `gitRepo` | `policystack-install` reports authentication required or repository not found. |
| An Application `policystack` existed before the bootstrap | Error on `policystack-install`, or it replaced that Application's spec with its own. Rename yours and rerun the bootstrap. |
| `hubName` with uppercase letters or `_` | The chart accepts it, but `policystack` shows `ErrorOccurred` with the API server's invalid-name message and no hub Application is created. Rerun the bootstrap with a valid name and name the hub's files to match. |
| `installRevision` doesn't resolve | `ComparisonError` on Application `policystack`. Nothing on the hub changes until you fix the hub file. |
| `installRevision` on a commit from before PolicyStack 2.0 | That `install/` has no `policystack-install`, so `policystack` shows it OutOfSync (requires pruning), and self-heal removes the newer ClusterRole's ManagedClusterSetBinding rules. Move `installRevision` forward. [POLICY052](rules.md) fails both `installRevision` cases. |
| AppProject `default` is restricted | `... is not permitted in project default` on `policystack` ([Objects](#objects)). |
| Instance sets `defaultClusterScopedRoleDisabled: true` | `policystack` can't create Namespace `pstack` or the ClusterRole: forbidden ([Objects](#objects)). |
| Hub doesn't manage itself | No cluster secret for the hub ([Prerequisites](../start/install.md#prerequisites)). |

An error on ApplicationSet `policystack`, or a cluster or element with no Application once it exists, is past the install: [When a change doesn't arrive](../concepts/architecture.md#when-an-application-fails).

## What Argo CD never deletes

Every object in `install/` carries `argocd.argoproj.io/sync-options: Prune=false,Delete=false`, and Application `policystack` has no resources finalizer. Deleting `policystack-install` or Application `policystack`, or an `install/` change that drops an object, deletes nothing on the hub. A dropped object shows OutOfSync (requires pruning) on `policystack`; delete it by hand once nothing uses it.

While Application `policystack` exists, self-heal puts back any `install/` object you delete or edit by hand, the ApplicationSets included, but a deleted `policystack` or `policystack-lifecycle` comes back only after its Applications and their Policies are gone. Removing PolicyStack is a deliberate `oc delete`, `policystack-install` first ([Teardown](#teardown)).

## Backup and restore

ACM's hub backup continuously restores the active hub's objects onto a passive DR hub. The three ApplicationSets, their Applications, the Placement and the GitOpsCluster carry `velero.io/exclude-from-backup: "true"`, so the passive hub doesn't start PolicyStack while the active hub runs: a restored `policystack-lifecycle` would build the active hub's clusters a second time. [POLICY071](rules.md) fails if the label goes missing. The namespace, bindings and RBAC are restored and harmless. The repository Secret isn't backed up: after a takeover, create it and run the bootstrap command on the new hub with the old hub's `hubName` ([Hub disaster recovery](../guides/lifecycle.md#hub-disaster-recovery)).

## Recover `policystack-install`

Application `policystack` applies `policystack-install` from Git too, so a bad `install/` commit can break it: self-heal reverts a hand-applied fix within seconds, and a `policystack-install` whose generator no longer finds the hub file deletes Application `policystack`, leaving nothing that syncs. CI fails both (POLICY071). If one reaches a hub:

1.  Fix Git: revert the commit, or set the hub file's `installRevision` to a commit that worked ([Hub file](fleet.md#hub-file)).
2.  Rerun the bootstrap command from a clone at that commit. Its first line removes the broken objects before the second applies the good one.

A failed sync retries five times over about 3 minutes, then waits for the next commit, so while `policystack-install` itself still works a fix in Git is picked up without the bootstrap.

## Teardown

Delete `policystack-install` first, or Application `policystack` recreates the other two ApplicationSets:

```sh
oc delete applicationset policystack-install -n openshift-gitops --cascade=foreground # (1)!
oc delete applicationset policystack policystack-lifecycle -n openshift-gitops # (2)!
```

1.  Deletes only `policystack-install` and Application `policystack`. `--cascade=foreground` waits until both are gone; without it self-heal can recreate `policystack-install` first.
2.  Deletes every element and lifecycle Application, and each deletes the Policies it rendered. What the Policies created on the clusters stays, operators included ([What happens on the managed cluster](../concepts/removal.md#what-happens-on-the-managed-cluster)). Clusters this hub built keep running, unmanaged ([Destroy and abandon](../concepts/lifecycle.md#destroy-and-abandon)).

The chart's other objects stay (`Delete=false`). Once `oc get policies.policy.open-cluster-management.io -n pstack` returns nothing, delete them, skipping any you created before PolicyStack adopted them:

```sh
oc delete gitopscluster argo-acm-importer-global -n openshift-gitops  # (1)!
oc delete placement global -n openshift-gitops
oc delete managedclustersetbinding global -n openshift-gitops
oc delete clusterrolebinding,clusterrole openshift-gitops-policy-admin
oc delete namespace pstack
```

1.  ACM then removes the cluster secrets it created, unless another GitOpsCluster selects the same clusters.

!!! note "`--cascade=orphan` doesn't stop PolicyStack"
    It deletes only the ApplicationSets; the Applications keep syncing from Git. Once `policystack-install` is gone, use it to recreate `policystack` or `policystack-lifecycle` without touching the Policies; before that, self-heal recreates them anyway.

## Preview

```sh
helm template policystack ./install --set-string hubName=acm-dc1 --set-string gitRepo=https://github.com/<org>/<repo>.git
```

Run from the root of your repository. It renders what Application `policystack` syncs; add `--show-only templates/install.yaml` for `policystack-install` alone. When a merged `install/` change reaches each hub: [Install chart](../guides/upgrading.md#install-chart).
