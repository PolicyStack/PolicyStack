# OpenShift Virtualization

The [`virtualization`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/virtualization) element installs OpenShift Virtualization and creates its `HyperConverged` resource, `kubevirt-hyperconverged` in `openshift-cnv`. HyperConverged is the one object you configure: the operator reads it and deploys KubeVirt, the storage importer (CDI), networking add-ons and the console plugin from it. Every key on this page sets a field of it.

Without any keys the element applies a fixed HyperConverged that matches the CRD defaults: no overcommit beyond the default CPU ratio, no node placement, 5 migrations at a time.

## Before you turn it on

| Need | Without it |
|---|---|
| Bare-metal workers: on-premise servers or a supported cloud's bare-metal instances | VMs don't start. The operator installs, but nodes have no `devices.kubevirt.io/kvm` |
| Storage with `ReadWriteMany` access mode for VM disks | VMs run but can't live migrate, so a node drain shuts them down or blocks (see [Eviction](#eviction-and-updates)) |
| OpenShift Virtualization's minor equal to OpenShift's minor | Channel `stable` follows the cluster. Red Hat supports only matching minors |
| For `memoryOvercommitPercentage` over 100: swap on the workers ([Overcommit](#overcommit)) | VM pods request less memory than the VMs use, and nodes run out of memory |

## Turn it on

```yaml
# values/clusters/virt-east-1.yaml
stack:
  virtualization:
    enabled: true
```

Then set only what you need to change:

```yaml
stack:
  virtualization:
    config:
      liveMigration:
        parallelOutboundMigrationsPerNode: 1
        network: migration-net
      cpuAllocationRatio: 4
      infra:
        nodeSelector:
          node-role.kubernetes.io/infra: ""
```

| Key under `stack.virtualization.config` | Default | Allowed | Sets |
|---|---|---|---|
| `liveMigration.parallelMigrationsPerCluster` | `5` | Whole number, 1 or more | Migrations at once in the cluster |
| `liveMigration.parallelOutboundMigrationsPerNode` | `2` | Whole number, 1 or more | Migrations leaving one node at once |
| `liveMigration.completionTimeoutPerGiB` | `150` | Whole number, 1 or more | Seconds per GiB of VM memory before a migration is cancelled, or switches to post-copy |
| `liveMigration.progressTimeout` | `150` | Whole number, 1 or more | Seconds without progress before a migration is cancelled |
| `liveMigration.allowPostCopy` | `false` | `true`, `false` | Post-copy for migrations that run out of time |
| `liveMigration.bandwidthPerMigration` | `""` | A quoted quantity, such as `"2048Mi"` | Bytes per second per migration. Empty is unlimited |
| `liveMigration.network` | `""` | A NetworkAttachmentDefinition name in `openshift-cnv` | The dedicated migration network ([Live migration](#live-migration)) |
| `memoryOvercommitPercentage` | `100` | Whole number, 10 or more | Memory overcommit ([Overcommit](#overcommit)) |
| `cpuAllocationRatio` | `10` | Whole number, 1 or more | vCPUs per requested CPU ([Overcommit](#overcommit)) |
| `evictionStrategy` | `""` | `LiveMigrate`, `LiveMigrateIfPossible`, `None` | What a node drain does to VMs ([Eviction](#eviction-and-updates)) |
| `workloadUpdate.methods` | `[LiveMigrate]` | `LiveMigrate`, `Evict` or both | How VMs move to new images after an operator update |
| `workloadUpdate.batchEvictionSize` | `10` | Whole number, 1 or more | VMs evicted per batch (`Evict` only) |
| `workloadUpdate.batchEvictionInterval` | `1m0s` | A duration, such as `30s` | Time between eviction batches (`Evict` only) |
| `infra.nodeSelector`, `infra.tolerations` | empty | Label map; list of tolerations | Where the control-plane pods run ([Placement](#placement)) |
| `workloads.nodeSelector`, `workloads.tolerations` | empty | Label map; list of tolerations | Where VMs run ([Placement](#placement)) |

Anything else fails the render, including keys this element doesn't read, such as `liveMigration.allowAutoConverge` or `infra.affinity`. An unknown key directly under `config` renders but fails CI with POLICY035. The [element README](https://github.com/PolicyStack/PolicyStack/tree/main/stack/virtualization#settings) lists the HyperConverged field each key sets.

!!! warning "Clearing a key leaves the live value"
    The HyperConverged template uses `musthave`: the fields it lists are enforced, and the operator keeps the rest. `musthave` adds but never removes. Clearing `bandwidthPerMigration`, `network` or `evictionStrategy`, dropping a label from a `nodeSelector` or removing a toleration leaves the old value on the cluster. Remove it by hand:

    ```sh
    oc edit hyperconvergeds.v1beta1.hco.kubevirt.io kubevirt-hyperconverged -n openshift-cnv
    ```

    Use the full resource name. On OpenShift Virtualization 4.22 a plain `oc edit hco` opens the `v1` API, which Red Hat says is not ready for production use.

## What it creates

| Policy | Templates | Creates |
|---|---|---|
| `install-virtualization-<cluster>` | `install-virt-ns`, `install-virt`, `install-virt-status` | Namespace `openshift-cnv` with the cluster-monitoring label, OperatorGroup `kubevirt-hyperconverged-group` targeting that namespace, and Subscription `kubevirt-hyperconverged` on channel `stable` |
| `config-virtualization-<cluster>` | `config-hyperconverged` | HyperConverged `kubevirt-hyperconverged`, once the operator's CSV has succeeded |

## Live migration

Live migration moves a running VM to another node, which is how a node drain or an OpenShift update keeps VMs running. The `liveMigration` keys are cluster-wide limits, and all of them are safe to change while VMs run.

Size the cluster for drains first. Red Hat gives the spare memory request capacity a drain needs as:

```
spare memory = (nodes that can drain in parallel) x (highest total VM memory requests on any one node)
```

With a MachineConfigPool `maxUnavailable` of 1 and workers holding up to 200 GiB of VM memory requests each, keep 200 GiB of requests free across the other workers.

A VM running a heavy workload, such as a database, can dirty memory faster than a migration copies it, so the migration never finishes. Red Hat's settings for heavy workloads:

```yaml
stack:
  virtualization:
    config:
      liveMigration:
        parallelOutboundMigrationsPerNode: 1 # (1)!
        completionTimeoutPerGiB: 150 # (2)!
        progressTimeout: 150 # (3)!
        allowPostCopy: true # (4)!
```

1.  One VM leaves each node at a time. Red Hat also keeps `parallelMigrationsPerCluster` low.
2.  With post copy on, this is when post copy starts: lower starts it earlier, higher later.
3.  Raise it for VMs with large memory.
4.  Read the post-copy risk below first. `bandwidthPerMigration` stays empty, which is unlimited: a busy VM needs the bandwidth.

`bandwidthPerMigration` caps each migration, for example `"2048Mi"` (quote it), so several VMs migrating at once don't take a node's whole network. Don't cap it for heavy workloads.

`allowPostCopy: true` lets a migration that runs out of `completionTimeoutPerGiB` finish in post-copy mode: the VM resumes on the target and pulls the remaining memory over the network. Red Hat: post copy "should not be used for critical data, or with unstable networks". If the network fails mid-copy, the VM is lost.

### Dedicated migration network

Red Hat highly recommends a dedicated Multus network for migrations, so migration traffic doesn't saturate the pod network. `network` names a NetworkAttachmentDefinition in `openshift-cnv`; this element doesn't create it. Red Hat's prerequisites: at least two NICs per node, one dedicated to migration, on the same VLAN, with a Linux bridge configured on that NIC (`stack/nmstate` can configure the bridge).

```yaml
stack:
  virtualization:
    config:
      liveMigration:
        network: migration-net # (1)!
```

1.  Create the NetworkAttachmentDefinition first. Setting the network restarts the `virt-handler` pods; running VMs keep running.

### Who can migrate

From OpenShift Virtualization 4.19, only users bound to the `kubevirt.io:migrate` cluster role can start a migration. Namespace admins no longer can. Node drains and workload updates are not affected; they run as the operator. Grant it per namespace or cluster with `oc create rolebinding ... --clusterrole=kubevirt.io:migrate`, or give it back to every namespace admin:

```sh
oc label --overwrite clusterrole kubevirt.io:migrate rbac.authorization.k8s.io/aggregate-to-admin=true
```

## Overcommit

The two overcommit keys change what a VM's pod requests from the scheduler, not what the VM gets.

| Key | VM pod requests | Example |
|---|---|---|
| `cpuAllocationRatio` | vCPUs / ratio CPUs | Default 10: a 4-vCPU VM requests 400m. `1` requests a full CPU per vCPU. VMs with dedicated CPUs always request full CPUs |
| `memoryOvercommitPercentage` | guest memory x 100 / percentage | `150`: a 16 GiB VM requests about 10.7 GiB |

Both apply to VMs started after the change. Running VMs keep their requests until they restart or migrate.

Memory overcommit over 100 is safe only with swap on the workers, which Red Hat provisions with a MachineConfig, not with HyperConverged. Follow Red Hat's [Configuring higher VM workload density](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/postinstallation-configuration) (section 5.7) in this order:

1.  Create the `90-worker-swap` MachineConfig from the procedure, with swap of at least `node RAM x (percentage / 100 - 1)`: 8 GB for a 16 GB node at 150. It reboots every worker. Wait for `oc wait mcp worker --for condition=Updated=True --timeout=-1s`.
2.  Set `memoryOvercommitPercentage`. HCO deploys the privileged `wasp-agent` DaemonSet in `openshift-cnv`, which gives the swap to VM pods. Check it with `oc rollout status ds wasp-agent -n openshift-cnv`.

To stop overcommitting, set `memoryOvercommitPercentage: 100` back, then delete the MachineConfig. Red Hat's removal procedure deletes `spec.higherWorkloadDensity`; the element would re-add it as 100, which is the default and means the same.

!!! danger "Overcommit before swap"
    Without swap, VMs that use their full memory push nodes into memory pressure, and the kubelet evicts pods, VMs included. Roll the MachineConfig out before raising the percentage.

!!! warning "Upgrading from 4.20 with wasp-agent"
    The 4.21 and 4.22 release notes list a manual step for clusters that use wasp-agent: during the OpenShift update, remove `failSwapOn: false` from the KubeletConfig at a set point. The pool to wait for differs: infra nodes for 4.21 (CNV-75837), control-plane nodes for 4.22 (CNV-89504). Read the release notes for your target before updating.

## Placement

`infra` and `workloads` choose nodes with a `nodeSelector` (labels the node must have) and `tolerations` (taints the pods accept). Both empty, which is the default, renders no placement, and the pods run on any schedulable worker.

| Key | Moves | Change while VMs run |
|---|---|---|
| `infra` | The OpenShift Virtualization control plane: `virt-api`, `virt-controller`, `virt-exportproxy`, `virt-template-validator`, the CDI pods, `kubemacpool` and others | Yes |
| `workloads` | Where VMs can run: the per-node components VMs need, such as `virt-handler`, so VMs schedule only on these nodes | No |

```yaml
stack:
  virtualization:
    config:
      workloads:
        nodeSelector:
          node-role.kubernetes.io/virt: "" # (1)!
        tolerations:
          - key: virt
            operator: Equal
            value: "true"
            effect: NoSchedule
```

1.  Label values are strings: quote `"true"` or `""`. An unquoted value fails the render.

The operator pods themselves are placed through the Subscription, which this element doesn't expose. If you use the hostpath provisioner, it must run on the same nodes as `workloads`.

### The workloads guard

Red Hat: "virtual machines cannot be present if you want to configure node placement rules for workloads." Neither the operator nor KubeVirt enforces this; they accept the change and leave VMs on nodes they may no longer be allowed on. The element enforces it. With `workloads` set, before applying HyperConverged on the managed cluster, the template:

1.  Looks up the live HyperConverged. If there is none, this is the first apply: it applies.
2.  Compares the live `spec.workloads.nodePlacement` with the one from Git, both as JSON. If they match, nothing changes: it applies.
3.  Counts VirtualMachineInstances (running VMs) in all namespaces. If there are none, it applies the new placement.
4.  Otherwise it fails. `config-hyperconverged` is NonCompliant with a template error, and nothing in HyperConverged is applied, other keys included, until the placements match or the VMs are gone:

```
stack.virtualization.config.workloads: 3 VirtualMachineInstances run and the live workloads placement
{"nodeSelector":{"virt":"old"}} differs from {"nodeSelector":{"virt":"true"}}. Red Hat supports
changing it only while no virtual machines exist: stop them first, or set workloads to the live placement
```

To change it on a cluster with VMs: stop every VM (`virtctl stop`, or migrate them to another cluster), let the policy apply, then start them again. To back out instead, set `workloads` in Git to the live placement the message shows.

!!! danger "Set workloads before the first VM"
    Decide VM node placement when you turn the element on. Later it means a full VM outage. Stopped VMs (a VirtualMachine with no VirtualMachineInstance) don't block the guard; they start on the new nodes.

!!! warning "Exact match"
    The guard compares the whole placement, toleration order included, while the policy itself ignores list order. Reordering tolerations in Git changes nothing on the cluster, but once VMs run the guard fails: keep the Git order equal to the live order, which `oc get hyperconvergeds.v1beta1.hco.kubevirt.io kubevirt-hyperconverged -n openshift-cnv -o jsonpath='{.spec.workloads.nodePlacement}'` shows. Because `musthave` never removes anything, a label or toleration you drop from Git while no VMs run stays on the cluster, and once VMs run the live placement no longer matches Git, so the guard fails although Git didn't change. Remove the dropped field by hand with `oc edit` (see [Turn it on](#turn-it-on)) in the same window.

## Eviction and updates

`evictionStrategy` sets what a node drain does to a VM. A VM's own `spec.template.spec.evictionStrategy` overrides it.

| Value | Drain | Workload | OpenShift updates |
|---|---|---|---|
| `LiveMigrate` | Migrates VMs off the node | Not interrupted | A VM that can't migrate blocks the drain until you shut it down |
| `LiveMigrateIfPossible` | Migrates VMs that can, shuts down the rest | Interrupted when it can't migrate | Not blocked |
| `None` | Shuts VMs down | Interrupted | Not blocked |

Empty leaves the operator's default: `LiveMigrate` on multi-node clusters, `None` on single-node OpenShift. VMs on hostpath-provisioner storage can't migrate; Red Hat sets those VMs to `evictionStrategy: None` with `runStrategy: Always` so they restart elsewhere instead of blocking updates.

`workloadUpdate` decides how running VMs get the new `virt-launcher` image after an OpenShift Virtualization update. With `LiveMigrate` alone, a VM that can't migrate keeps the old image and the `OutdatedVirtualMachineInstanceWorkloads` alert fires. Add `Evict` to restart those VMs, `batchEvictionSize` at a time every `batchEvictionInterval`.

!!! note "Pausing workload updates"
    Red Hat's EUS-to-EUS update sets `workloadUpdateMethods: []` for the duration of the update. `musthave` can't empty a list, so `methods: []` fails the render, and under `enforce` the policy re-adds the methods to a list you empty by hand. For the update, set the cluster's layer to `stack.virtualization.policies.config.remediationAction: inform`, then patch:

    ```sh
    oc patch hyperconvergeds.v1beta1.hco.kubevirt.io kubevirt-hyperconverged -n openshift-cnv --type json \
      -p '[{"op":"replace","path":"/spec/workloadUpdateStrategy/workloadUpdateMethods","value":[]}]'
    ```

    After the update, remove the override. The policy enforces again and restores the methods from Git.

## Turning it off

Turning off the element deletes its Policies but nothing they created: no template sets `pruneObjectBehavior` ([Removal and pruning](../concepts/removal.md#what-happens-on-the-managed-cluster)). The operator, HyperConverged and the VMs stay. HyperConverged sets `uninstallStrategy: BlockUninstallIfWorkloadsExist`, so deleting it is refused while VMs and other virtualization workloads exist. To remove OpenShift Virtualization, follow Red Hat's [Uninstalling OpenShift Virtualization](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/installing). Its commands name the Subscription `hco-operatorhub`; this element's is `kubevirt-hyperconverged`.

## References

- [Live migration](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/live-migration), Red Hat: requirements, the spare-memory formula, `kubevirt.io:migrate`, tuning and post copy
- [Using a dedicated network for live migration](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/networking), Red Hat
- [Postinstallation configuration](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/postinstallation-configuration), Red Hat: node placement (5.2) and higher VM workload density with swap (5.7)
- [Configure eviction and run strategies](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/nodes), Red Hat
- [Updating OpenShift Virtualization](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/updating), Red Hat: workload update methods and EUS-to-EUS updates
- [OpenShift Virtualization 4.22 release notes](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/virtualization/release-notes), Red Hat: the `v1` HyperConverged API and the wasp-agent upgrade step
