# Removal and pruning

"Prune" means two different things:

| | Argo CD prune | ACM `pruneObjectBehavior` |
|---|---|---|
| Acts on | The hub | The managed cluster |
| Deletes | Policies, Placement, PlacementBinding that left the render | Objects a ConfigurationPolicy manages: Namespaces, Deployments, CRs |
| Set by | The ApplicationSet, on every Application. Always on. | You, per template. Off by default, and no shipped element or lifecycle engine sets it. |

!!! note "By default, removal leaves everything on the cluster"
    Removing a policy, a template, an element or a cluster's fleet file removes the Policies, but every object they created stays on the managed cluster, unmanaged. The procedures are in [Rolling out changes](../guides/rollout.md).

## The deletion chain

Each step runs in a different controller ([How a Policy reaches a cluster](acm.md#how-a-policy-reaches-a-cluster) shows how to look at each copy):

1. **Argo CD** deletes the root Policy from `pstack`, or updates it when only a template was removed.
2. **ACM on the hub** deletes or updates the replicated copy in the cluster's namespace. Argo CD never touches these copies ([Deletion](architecture.md#deletion)).
3. **The governance add-on** on the managed cluster deletes its copy and the ConfigurationPolicies and OperatorPolicies in it, or only the removed template.
4. **The config-policy controller** deletes the objects those ConfigurationPolicies managed, only if [`pruneObjectBehavior`](#what-happens-on-the-managed-cluster) allows. Otherwise they stay, unmanaged.

## Everyday removals

Most removals change what one Application renders: the Application stays and Argo CD prunes what left.

| Change | Hub | Managed cluster |
|---|---|---|
| Element `enabled: false` | All its Policies, Placement and PlacementBinding pruned. The Application stays, empty. | All its Policies removed. |
| Policy `enabled: false`, or `converters/<policy>/` deleted together with its `policies.<policy>` entries | That Policy pruned. | That Policy and its templates removed. |
| Template `enabled: false`, or its converter file deleted together with its `templates.<template>` entries | Policy updated, or pruned if it was its last enabled template. | That ConfigurationPolicy removed. |
| An object drops out of a template's output: a `config` map entry removed, an `{{- if }}` that stops emitting it, a renamed `metadata.name` | Policy updated. | The object is no longer managed; with prune set, it is deleted. Some elements delete it themselves ([Deleting one entry](#deleting-one-entry)). |
| Policy renamed | Old Policy pruned, new one created. | Old ConfigurationPolicy removed, new one created. With prune set, the objects are deleted and recreated. |
| Template renamed | Policy updated. | Same as above. |

ACM prune fires when a change stops managing an object, not only when the Policy is deleted.

A file deleted while values still name it fails the render (`has no file`). A failed render removes nothing: the Application shows `ComparisonError` and the cluster keeps its last Policies ([When a change doesn't arrive](architecture.md#when-an-application-fails)).

## What deletes an Application

ApplicationSet `policystack` deletes an Application it no longer generates, and the Application's finalizer deletes its Policies, Placement and PlacementBinding first ([Deletion](architecture.md#deletion)). Any of these does it:

| Trigger | See |
|---|---|
| The cluster's revision no longer has `stack/<element>`. Clusters pinned to older revisions keep it until their pin moves. | [Removing an element](../guides/rollout.md#removing-an-element) |
| Fleet file deleted or renamed (its name must equal the ManagedCluster's). | [Offboarding a cluster](../guides/rollout.md#offboarding-a-cluster) |
| `stack/<element>` renamed or `hubName` changed: the Application name changes, so the old one is replaced. | [The hub](architecture.md#the-hub) |
| Global Hub only: a managed hub loses its `deploy-mode` label. Its Day-2 Applications go unless `fleet/<hub>.yaml` exists, and every `lifecycle-<cluster>` with `hub: <hub>` goes, abandoning those clusters. | [Global Hub](../guides/global-hub.md) |
| Cluster detached: the GitOpsCluster deletes its cluster secret. | [Cluster secrets](architecture.md#cluster-secrets) |
| The cluster secret or its `clusterID` label disappears, for example during an ACM upgrade. | [Pausing removals](../guides/rollout.md#pausing-removals) |
| ApplicationSet `policystack` or `policystack-lifecycle` deleted. Application `policystack` recreates it, but only after its Applications and Policies are gone. | [Teardown](../reference/install.md#teardown) |

`applicationsSync: create-update` on the ApplicationSet pauses every trigger except deleting the ApplicationSet; creates and updates continue ([Pausing removals](../guides/rollout.md#pausing-removals)). Don't rename an element or `hubName` while paused: the old Policies stay beside the new ones and their template names collide.

A broken fleet file deletes nothing; it stops all generation on the hub ([One bad fleet file stops the hub](overview.md#one-bad-fleet-file-stops-the-hub)).

## What happens on the managed cluster

When the cluster deletes a ConfigurationPolicy (step 3), the controller deletes its objects only if `pruneObjectBehavior` is not `None`, the Policy enforces, and the template isn't `InformOnly` ([inform, enforce and InformOnly](acm.md#inform-enforce-and-informonly)). It acts on the last version it received.

| Case | Effect |
|---|---|
| `None` (default), or the Policy is `inform` | Everything stays. Fields that `musthave` or `mustonlyhave` changed on pre-existing objects keep their last enforced values. |
| `DeleteIfCreated` | Deletes the objects this ConfigurationPolicy created, as recorded in its status. One recreated while its objects still exist (cluster re-imported, or renamed while prune was off) records them as pre-existing and later deletes nothing. |
| `DeleteAll` | Deletes every object the template manages, including pre-existing ones such as a shared namespace, with every workload and PVC in it. |
| OperatorPolicy | `pruneObjectBehavior` doesn't apply: operator, CSV, CRDs and CRs stay. With `versions` pinned or `upgradeApproval: None` the Subscription was left on manual approval, so upgrades stop; unpinned, OLM keeps upgrading along the channel. To uninstall: [Stopping and uninstalling](../guides/operators.md#stopping-and-uninstalling). |
| Cluster detached, or governance add-on removed | Nothing is deleted: the controller that would prune is gone. |
| Cluster disconnected when the Policy is removed | Prunes when it reconnects. |

Gatekeeper constraints in a converter follow these rows: they are wrapped in a ConfigurationPolicy, so ACM's Gatekeeper-specific removal rule doesn't apply.

### Setting prune

Set it per template in a values layer, whatever the converter's shape ([Converter shapes](../develop/elements.md#converter-shapes)):

```yaml
stack:
  <element>:
    policies:
      <policy>:
        templates:
          <template>:
            pruneObjectBehavior: DeleteIfCreated
```

!!! danger "Prune deletes live objects"
    - **Set it in its own commit**, and remove the policy only after that commit reached the cluster: in its pinned revision, synced and replicated. Check on the hub with `oc get policies.policy.open-cluster-management.io pstack.<policy>-<element>-<cluster> -n <cluster> -o yaml | grep pruneObjectBehavior`. If prune and the removal land together, the cluster never sees prune and deletes nothing.
    - **Renames delete and recreate.** Renaming an element, policy, template or `hubName`, or changing `policyNamespace`, deletes the objects and recreates them empty. Data in a deleted PVC, namespace or CR is gone.
    - **Keep the Placement's default [tolerations](policies.md#tolerations).** Without them a network blip prunes on reconnect: an outage.

CI fails prune that can't work or would fire by accident ([Validator rules](../reference/rules.md)):

- **Any dependency.** ACM deletes a waiting template whenever its dependency is unmet ([Dependencies and ignorePending](acm.md#dependencies-and-ignorepending)), so prune would delete its objects during every operator upgrade. That rules out metallb, for example: every template waits on something.
- **Not enforced.** ACM prunes only under `enforce`. Not flagged while a [dry run](../guides/rollout.md#dry-run) forces `inform`.
- **`DeleteAll`** is only a warning: prefer `DeleteIfCreated`.

Never add prune to `stack/cim` or `lifecycle/`: deleting the AgentServiceConfig deletes the assisted-service volumes, and deleting a lifecycle Policy must never delete a cluster.

### Deleting objects without prune

Turn the template into a deletion, then remove it:

1. Set `complianceType: mustnothave` on the template, under an enforced Policy:

    ```yaml
    # values/clusters/prod-east-1.yaml
    stack:
      metallb:
        policies:
          config:
            templates:
              metallb-instance:
                complianceType: mustnothave
    ```

2. Wait until `pstack.config-metallb-prod-east-1` is Compliant in namespace `prod-east-1` on the hub, on every cluster at its own pin.
3. Disable or delete the template.

!!! warning
    If the template includes the Namespace, `mustnothave` deletes it and everything in it.

This works only for converters that emit plain documents. If the converter emits `- complianceType:` entries, it is a raw list and the key is ignored without an error (acs `central` `hub-access` is one). Disable those templates and `oc delete` the objects. For operators, use the OperatorPolicy's own `mustnothave` ([Stopping and uninstalling](../guides/operators.md#stopping-and-uninstalling)).

### Deleting one entry

Some elements render one object per `config` map entry and accept `enabled: false` on the entry. The disabled entry moves to a sibling `*-removed` template as `mustnothave`, which deletes the object under `enforce` and reports it NonCompliant under `inform`. logging's `*-removed` template always renders; the others render only while an entry is disabled, so values without one render as before.

1. Set `enabled: false` on the entry. Its other keys can stay.
2. Wait until the Policy is Compliant in namespace `<cluster>` on the hub, on every cluster at its own pin.
3. Delete the entry.

| Element | Change | Deletes | Template |
|---|---|---|---|
| logging | `config.forwarders.<name>` disabled | The forwarder, its ServiceAccount, Secret and ClusterRoleBindings ([Logging](../elements/logging.md)) | `forwarders-removed` |
| metallb | `config.ipAddressPools`, `l2Advertisements`, `bgpAdvertisements` or `bgpPeers` `.<name>` disabled | That object in `metallb-system`. Disable advertisements referencing a pool or peer in the same change. | `addressing-metallb-removed` |
| api-hardening | `config.consoleBanners.<name>` disabled | `ConsoleNotification <name>` ([Console banners](../elements/api-hardening.md#console-banners)) | `config-console-banners-removed` |
| team-gitops | `config.teams.<team>` disabled | ArgoCD `<argoName>` in `<namespacePrefix>-<team>`; the Namespace stays. Its Applications stop syncing; what they deployed stays. | `teams-instances-removed` |

Three elements delete on a setting change instead of an entry key. Default values render nothing new.

| Element | Change | Deletes | Template |
|---|---|---|---|
| loki | A `collect-<type>-logs` role removed from `config.collectorRoles`, for a type `config.forwardedLogTypes` doesn't list | ClusterRoleBinding `<role>`. A forwarded type keeps its binding: the logging operator rejects a forwarder whose service account lacks it. | `forwarder-collector-rbac-removed` |
| machine-health | `config.worker.enabled` or `config.infra.enabled` set `false` | MachineHealthCheck `<machineset>` per MachineSet of that role. Storage checks are never deleted (`storage` ships off): use `oc delete machinehealthcheck -n openshift-machine-api <machineset>`. | `config-checks` |
| node-remediation | `config.checks.workers.enabled` or `config.checks.controlPlane.enabled` set `false` | NodeHealthCheck `nhc-workers` or `nhc-control-plane` ([Node Remediation](../elements/node-remediation.md#turning-a-check-off)) | `config-node-health-checks-removed` |

!!! warning "Matched by name"
    `mustnothave` on a named object checks only that the name exists. An object with that name is deleted even if you created it by hand.
