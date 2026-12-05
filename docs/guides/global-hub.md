# Global Hub

Read this only if your ACM hubs are, or will be, imported into a [Multicluster Global Hub](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.17/html/multicluster_global_hub/index). PolicyStack does not need one: several hubs can share one repository, each installed with its own `hubName`.

!!! tip "Use hosted mode"
    Import each managed hub in **hosted mode** (a Global Hub import mode, unrelated to hosted control planes) unless you want the global hub to configure and build clusters for it. In hosted mode every hub keeps running PolicyStack for itself and nothing in the repository changes. Default mode removes the managed hub's `local-cluster`, rules out `hypershift` on it and makes its hub templates resolve on the global hub ([Import modes](#import-modes)).

## What Global Hub does

Global Hub is an operator on one ACM hub, the **global hub**, installed by the [`global-hub` element](../elements/global-hub.md). The ACM hubs it imports are **managed hubs**. An agent on each managed hub streams its Policies, compliance, events and ManagedClusters through Kafka into PostgreSQL, where Grafana reads them. It can also move clusters between managed hubs (`ManagedClusterMigration`, Technology Preview). It does not push configuration: global policy distribution was removed in 1.7, so each hub's PolicyStack and ACM still deliver everything.

!!! warning "Minimum version"
    Use Global Hub 1.8.2 ([RHSA-2026:68515](https://access.redhat.com/errata/RHSA-2026:68515)) or 1.7.3 ([RHSA-2026:67842](https://access.redhat.com/errata/RHSA-2026:67842)) or later. Earlier releases let a compromised managed hub falsify or delete other hubs' compliance, inventory and health data ([CVE-2026-71576](https://access.redhat.com/security/cve/CVE-2026-71576)). The element installs 1.8, supported on ACM 2.15 to 2.17; 1.7 supports 2.14 to 2.16 ([Version](../elements/global-hub.md#version)).

A hub's ApplicationSets see only the ManagedClusters that hub manages: its GitOpsCluster turns each into an Argo CD cluster secret, and the ApplicationSets pair those secrets with fleet files ([ApplicationSets](../concepts/architecture.md)). Global Hub only mirrors status, so a cluster under a managed hub always gets its Day-2 config (element Policies) from that managed hub. The import mode decides two other things: which hub renders the managed hub's own Day-2 config, and which hub builds clusters whose fleet `hub` names the managed hub ([Cluster lifecycle](../concepts/lifecycle.md)).

## Import modes

You import a managed hub into the global hub's ACM following [Red Hat's Global Hub import procedure](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.17/html/multicluster_global_hub/index); PolicyStack does not do it. A label on its ManagedCluster on the global hub picks the mode. Without the label, the hub gets no Global Hub agent.

```yaml
apiVersion: cluster.open-cluster-management.io/v1
kind: ManagedCluster
metadata:
  name: hub-a # (1)!
  labels:
    global-hub.open-cluster-management.io/deploy-mode: default # (2)!
```

1.  Use the managed hub's `hubName`. In default mode the global hub knows the hub only by this name: it reads `fleet/hubs/<name>.yaml` and `values/clusters/<name>.yaml`, and fleet `hub:` keys must use it. Give hub-a's own PolicyStack install the same `hubName`, so the files work in both modes and Global Hub's dashboards match.
2.  `default` or `hosted`.

| | `default` | `hosted` |
|---|---|---|
| Managed hub's klusterlet (ACM's agent) runs on | The managed hub | The global hub |
| Managed hub has `local-cluster` (the ManagedCluster a hub creates for itself) | No. ACM requires `disableHubSelfManagement: true` on its MultiClusterHub | Yes |
| Global hub's Policies reach the managed hub | Yes | No. Global Hub's admission webhook turns off the policy and application add-ons for that hub |
| Renders the managed hub's Day-2, from `fleet/hubs/<managed-hub>.yaml` | Global hub | Managed hub |
| Builds clusters whose `hub` is the managed hub | Global hub, Policies placed on the managed hub ([Lifecycle](#lifecycle)) | Managed hub |
| `hypershift` engine on the managed hub | No | Yes |
| When to set the label | Any time | Before import. An already-imported cluster is ignored |

??? info "Hosted mode requirements"
    - The global hub has its own `local-cluster` (the ACM default).
    - The kubeconfig you give at import stays valid: use a token that doesn't expire, such as a service-account token, not an `oc login` token. When it expires the global hub loses the managed hub until you regenerate `auto-import-secret` in the managed hub's namespace on the global hub.
    - The global hub reaches each managed hub's API.
    - Red Hat does not support backup and restore of a hosted-mode managed hub, which [Hub disaster recovery](lifecycle.md#hub-disaster-recovery) relies on.

## Layout

Install PolicyStack on the global hub and on every managed hub, all with the same `gitRepo` and each with its own `hubName` ([Install PolicyStack](../start/install.md#install-policystack)). All hubs read the same `fleet/`. Enable the `global-hub` element only in the global hub's own layer, `values/clusters/<hubName>.yaml` ([Hub file](../reference/fleet.md#hub-file)).

```text
fleet/
  hubs/gh.yaml      # the global hub; Day-2 rendered by gh
  hubs/hub-a.yaml   # default-mode managed hub; Day-2 rendered by gh
  hubs/hub-b.yaml   # hosted-mode managed hub; Day-2 rendered by hub-b
  edge-1.yaml       # hub: hub-a; Day-2 rendered by hub-a, built by gh on hub-a
  edge-2.yaml       # hub: hub-b; Day-2 rendered and built by hub-b
```

## Import a managed hub

=== "Hosted mode"

    Set the label on the ManagedCluster before importing. Nothing else changes: the managed hub keeps `local-cluster`, reads its own `fleet/hubs/hub-b.yaml` and builds its own clusters.

    !!! warning "No `fleet/hub-b.yaml`"
        The global hub has a cluster secret for hub-b with neither `local-cluster` nor the `default` label, so its Day-2 ApplicationSet looks for `fleet/hub-b.yaml`. If that file exists, the global hub creates `<element>-hub-b` Applications whose Policies never reach hub-b and never report compliance. A hub the global hub builds is imported as soon as it is built, before you could set the `hosted` label, so it must use default mode.

=== "Default mode"

    For hub-a:

    1. Install PolicyStack on hub-a and commit `fleet/hubs/hub-a.yaml`, as for any hub. hub-a's PolicyStack applies step 2 and keeps rendering Day-2 for hub-a's managed clusters.
    2. Turn off self-management in `values/clusters/hub-a.yaml`. The `acm` element must be on, which means [handing the operators to PolicyStack](operators.md#hand-the-operators-to-policystack) first:

        ```yaml
        # values/clusters/hub-a.yaml
        stack:
          acm:
            enabled: true
            config:
              selfManaged: false
        ```

        Merge. hub-a's PolicyStack sets `disableHubSelfManagement: true` and ACM removes `local-cluster` (`oc get managedcluster local-cluster` returns `NotFound`). With it go hub-a's Applications for itself (the Policies are deleted, what they created stays) and its `lifecycle-<cluster>` Applications: clusters with `hub: hub-a` are abandoned, not destroyed, until step 4. Until then nothing enforces hub-a's own Policies or runs its builds, so do steps 3 and 4 together.

    3. Import hub-a into the global hub ([Red Hat's procedure](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.17/html/multicluster_global_hub/index)).
    4. Label it on the global hub:

        ```sh
        oc label managedcluster hub-a global-hub.open-cluster-management.io/deploy-mode=default
        ```

        The global hub reads `fleet/hubs/hub-a.yaml`, creates `<element>-hub-a` Applications, and takes over building the clusters with `hub: hub-a`, re-adopting them by their [ownership marker](../concepts/lifecycle.md#ownership).

    A hub the global hub builds with `hive` or `siteconfig` has two fleet files: `fleet/hub-a.yaml` with its lifecycle keys, and `fleet/hubs/hub-a.yaml`. The global hub renders hub-a's Day-2, including [upgrades](upgrades.md) from `version`, from `fleet/hub-a.yaml` until the label is set and from `fleet/hubs/hub-a.yaml` after. Keep both `version` keys equal, and label hub-a as soon as it is imported.

    !!! danger "The label picks the fleet file"
        Removing the label deletes hub-a's Day-2 Policies and the `lifecycle-<cluster>` Applications for every cluster with `hub: hub-a`, which abandons those clusters ([What deletes an Application](../concepts/removal.md#what-deletes-an-application)). Restoring the label re-adopts them.

    !!! warning "Hub templates resolve on the global hub"
        An ACM hub template (`{{hub ... hub}}`) resolves on the hub that delivers the Policy. hub-a's own Day-2 Policies now come from the global hub, so the `acs` element on hub-a registers hub-a with the global hub's Central, and fails if the global hub runs none. Run Central on the global hub, or keep `stack.acs.enabled: false` in hub-a's layer. hub-a's managed clusters still use hub-a's Central. `acs` is the only element that uses hub templates.

## Lifecycle

`policystack-lifecycle` has two generators, each producing one Application per match ([Lifecycle generator](../concepts/architecture.md#lifecycle-generator)). "Placed on" means the lifecycle Placement selects that ManagedCluster, so ACM runs the build steps there.

| Generator | Matches fleet files whose `hub` is | Places the Policy on |
|---|---|---|
| 1 | This hub's `hubName`, if this hub has `local-cluster` | `local-cluster` |
| 2 | A ManagedCluster of this hub labeled `deploy-mode=default` | That managed hub |

The global hub and hosted-mode hubs build their own clusters with generator 1. A default-mode hub renders nothing, and the global hub builds for it with generator 2. Lifecycle uses no hub templates: its `lookup` and `fromSecret` calls run on the cluster the Policy lands on, so the credential and BMC Secrets live on the managed hub in both modes. For example, `fleet/edge-1.yaml` with `hub: hub-a` and `credential: {namespace: hive-credentials, name: aws}` renders on the global hub and needs Secret `hive-credentials/aws` on hub-a.

```sh
oc get policies.policy.open-cluster-management.io present-lifecycle-edge-1 -n pstack  # on the global hub
oc get configurationpolicy -n hub-a                # on hub-a: each step and its message
```

!!! note "No `hypershift` on a default-mode hub"
    ACM installs the HyperShift operator through the hypershift-addon on a hub's own `local-cluster`, which a default-mode hub does not have, so `present-lifecycle-<cluster>` stays NonCompliant. Use `hive`, `siteconfig`, or hosted mode.

## Changing a managed hub's mode

Fleet files stay where they are. Detaching means deleting hub-a's ManagedCluster on the global hub (`oc delete managedcluster hub-a`).

`hive` and `siteconfig` clusters survive the change: losing the hub that builds them deletes their `lifecycle-<cluster>` Applications but nothing on hub-a, and the hub that takes over adopts them by their marker because `hub` is unchanged ([Abandon](lifecycle.md#abandon)). A hosted-mode hub with `hypershift` clusters must stay in hosted mode, since a default-mode hub can't run `hypershift`: destroy them before switching.

!!! warning "Detaching a hosted-mode hub"
    Red Hat known issue [ACM-15014](https://issues.redhat.com/browse/ACM-15014): detaching a hosted-mode managed hub deletes and recreates its `open-cluster-management-agent-addon` namespace and every add-on in it. There is no workaround.

=== "Hosted to default"

    1. Detach hub-a from the global hub.
    2. Run steps 2 to 4 of [Default mode](#import-a-managed-hub). hub-a's own PolicyStack still runs, so it applies `selfManaged: false`.

=== "Default to hosted"

    After detaching, nothing delivers hub-a's Policies, and `selfManaged: true` renders no `disableHubSelfManagement` field that could undo the old setting. Flip it by hand:

    1. Detach hub-a. Its Applications on the global hub are deleted; its clusters are abandoned, not destroyed.
    2. Set `selfManaged: true`, or remove the key, in hub-a's layer and merge. Otherwise step 3 brings back hub-a's PolicyStack, which removes `local-cluster` again.
    3. On hub-a, run the command below. `local-cluster` returns, and hub-a's PolicyStack reads `fleet/hubs/hub-a.yaml` again and adopts its clusters.

        ```sh
        oc patch multiclusterhub multiclusterhub -n open-cluster-management --type merge \
          -p '{"spec":{"disableHubSelfManagement":false}}'
        ```

    4. Re-import hub-a with the `hosted` label set before import.

## Do not

- Label a PolicyStack hub `global-hub.open-cluster-management.io/hub-role`. That turns on Hub HA, which copies the ApplicationSets, Applications, Policies and `ArgoCD` CR to a standby, where they enforce the same Policies and build the same clusters. Recover with ACM backup and the bootstrap command instead ([Hub disaster recovery](lifecycle.md#hub-disaster-recovery)).
- Enable the ACM gitops-addon or Argo CD Agent on a managed hub. They replace `openshift-gitops`, which runs that hub's PolicyStack.
- In default mode, name a managed cluster after the hub that manages it. ACM puts a cluster's Policies in a namespace named after that cluster, so the global hub's Policies for hub-a (namespace `hub-a` on hub-a) would share it with a managed cluster `hub-a`.
- Reuse a cluster name across hubs. `fleet/` is shared, and migration needs unique names.
- Migrate a lifecycle-built cluster with `ManagedClusterMigration`. It moves the ManagedCluster, not its Policies or Applications, and `hypershift` clusters cannot migrate. Imported clusters migrate cleanly: the source hub deletes their Argo CD secret and with it their Applications and Policies, pruning nothing on the cluster ([What happens on the managed cluster](../concepts/removal.md#what-happens-on-the-managed-cluster)), and the target hub recreates them from the same `fleet/<cluster>.yaml`. With `acs`, run steps 2-3 of [Re-register a cluster](../elements/acs.md#re-register-a-cluster).
