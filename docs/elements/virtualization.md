# OpenShift Virtualization

The [`virtualization`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/virtualization) element installs OpenShift Virtualization and creates its `HyperConverged` `kubevirt-hyperconverged` in `openshift-cnv`. The operator deploys KubeVirt, the storage importer (CDI), networking add-ons and the console plugin from it, and every key of this element sets one of its fields. Without keys it matches the CRD defaults. The element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/virtualization/README.md#settings) lists every key, its allowed values and the field it sets.

## Before you turn it on

| Need | Without it |
|---|---|
| Bare-metal workers (on-premise or a supported cloud's bare-metal instances) | VMs don't start: nodes have no `devices.kubevirt.io/kvm` |
| `ReadWriteMany` storage for VM disks | VMs can't live migrate, so a drain shuts them down or blocks ([Eviction](#eviction-and-updates)) |
| For memory overcommit: swap on the workers ([Overcommit](#overcommit)) | Nodes run out of memory |

## Turn it on

```yaml
# values/clusters/virt-east-1.yaml
stack:
  virtualization:
    enabled: true
    config: # (1)!
      liveMigration:
        parallelOutboundMigrationsPerNode: 1
        network: migration-net
      cpuAllocationRatio: 4
      infra:
        nodeSelector:
          node-role.kubernetes.io/infra: ""
```

1.  Set only what you need to change. Any key the element doesn't read, such as `liveMigration.allowAutoConverge` or `infra.affinity`, fails the render. An unknown key directly under `config` renders but fails CI with [POLICY035](../reference/rules.md#rules).

Channel `stable` keeps OpenShift Virtualization on the cluster's minor, the only combination Red Hat supports. HyperConverged is applied once the operator's CSV has succeeded.

!!! warning "Clearing a key leaves the live value"
    The template uses `musthave`, which adds but never removes. Clearing `bandwidthPerMigration`, `network` or `evictionStrategy`, or dropping a `nodeSelector` label or toleration, leaves the old value. Remove it by hand with the full resource name (on 4.22 a plain `oc edit hco` opens the `v1` API, which Red Hat says isn't production-ready):

    ```sh
    oc edit hyperconvergeds.v1beta1.hco.kubevirt.io kubevirt-hyperconverged -n openshift-cnv
    ```

## Live migration

Live migration moves a running VM to another node, which keeps VMs running through drains and updates. The `liveMigration` keys are cluster-wide and safe to change while VMs run. Size for drains first:

```
spare memory = (nodes that can drain in parallel) x (highest total VM memory requests on any one node)
```

With a MachineConfigPool `maxUnavailable` of 1 and up to 200 GiB of VM memory requests per worker, keep 200 GiB free across the other workers. A heavy workload such as a database can dirty memory faster than a migration copies it; Red Hat's settings for those:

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

1.  One VM leaves each node at a time. Keep `parallelMigrationsPerCluster` low too.
2.  Seconds per GiB before the migration is cancelled, or with post-copy, switches to it.
3.  Seconds without progress before cancelling. Raise it for VMs with large memory.
4.  Leave `bandwidthPerMigration` unset (unlimited) for these VMs. Elsewhere it caps each migration, such as `"2048Mi"` (quoted), so concurrent migrations don't take a node's network.

!!! danger "Post copy"
    The VM resumes on the target and pulls the rest of its memory over the network. If the network fails mid-copy the VM is lost. Red Hat: not "for critical data, or with unstable networks".

**Dedicated migration network.** Red Hat highly recommends one, so migrations don't saturate the pod network. `network` names a NetworkAttachmentDefinition in `openshift-cnv` that you create first. It needs a second NIC per node dedicated to migration, on one VLAN, with a Linux bridge (`stack/nmstate` can configure it). Setting it restarts `virt-handler`; VMs keep running.

**Who can migrate.** From 4.19 only users bound to cluster role `kubevirt.io:migrate` can start a migration; drains and workload updates aren't affected. Bind it per namespace, or give it back to every namespace admin:

```sh
oc label --overwrite clusterrole kubevirt.io:migrate rbac.authorization.k8s.io/aggregate-to-admin=true
```

## Overcommit

Both keys change what a VM's pod requests from the scheduler, not what the VM gets, for VMs started or migrated afterwards.

| Key | VM pod requests | Example |
|---|---|---|
| `cpuAllocationRatio` | vCPUs / ratio CPUs | Default 10: a 4-vCPU VM requests 400m. `1` requests a full CPU per vCPU. Dedicated-CPU VMs always do |
| `memoryOvercommitPercentage` | guest memory x 100 / percentage | `150`: a 16 GiB VM requests about 10.7 GiB |

Memory overcommit over 100 needs swap on the workers. Follow Red Hat's [Configuring higher VM workload density](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/postinstallation-configuration) (section 5.7) in this order:

1.  Create the `90-worker-swap` MachineConfig with swap of at least `node RAM x (percentage / 100 - 1)`: 8 GB for a 16 GB node at 150. Every worker reboots; wait for `oc wait mcp worker --for condition=Updated=True --timeout=-1s`.
2.  Set `memoryOvercommitPercentage`. HCO deploys the privileged `wasp-agent` DaemonSet, which gives swap to VM pods: `oc rollout status ds wasp-agent -n openshift-cnv`.

To stop, set it back to `100` (the same as Red Hat's removal of the field), then delete the MachineConfig.

!!! danger "Overcommit before swap"
    Without swap, VMs using their full memory push nodes into memory pressure and the kubelet evicts pods, VMs included.

!!! warning "Upgrading from 4.20 with wasp-agent"
    The 4.21 and 4.22 release notes require removing `failSwapOn: false` from the KubeletConfig at a set point during the OpenShift update: after the infra nodes for 4.21 (CNV-75837), the control-plane nodes for 4.22 (CNV-89504). Read the notes for your target first.

## Placement

`infra` and `workloads` take a `nodeSelector` and `tolerations`. Empty renders no placement and pods run on any schedulable worker. Label values are strings: quote `"true"` and `""`; an unquoted value fails the render.

| Key | Moves | Change while VMs run |
|---|---|---|
| `infra` | The control plane: `virt-api`, `virt-controller`, `virt-exportproxy`, `virt-template-validator`, CDI, `kubemacpool` and others | Yes |
| `workloads` | Per-node components such as `virt-handler`, so VMs schedule only on these nodes. A hostpath provisioner must run on the same nodes | No |

Operator pods are placed through the Subscription, which this element doesn't expose.

!!! danger "Set workloads before the first VM"
    Red Hat: "virtual machines cannot be present if you want to configure node placement rules for workloads." The operator accepts the change anyway and leaves VMs on nodes they may no longer use. Decide placement when you turn the element on; changing it later means a full VM outage.

The element enforces the rule. With `workloads` set, HyperConverged applies only on first install, when the live `spec.workloads.nodePlacement` equals Git's, or when no VirtualMachineInstance runs. Otherwise `config-hyperconverged` is NonCompliant and nothing applies, other keys included:

```
stack.virtualization.config.workloads: 3 VirtualMachineInstances run and the live workloads placement
{"nodeSelector":{"virt":"old"}} differs from {"nodeSelector":{"virt":"true"}}. Red Hat supports
changing it only while no virtual machines exist: stop them first, or set workloads to the live placement
```

Stop every VM (`virtctl stop`), let the policy apply, then start them on the new nodes. To back out, set `workloads` in Git to the live placement the message shows.

??? failure "The guard fails although Git didn't change"
    The guard compares toleration order; the policy ignores it. Reordering tolerations in Git changes nothing on the cluster, but once VMs run the guard fails: keep Git in the live order (`oc get hyperconvergeds.v1beta1.hco.kubevirt.io kubevirt-hyperconverged -n openshift-cnv -o jsonpath='{.spec.workloads.nodePlacement}'`). And since `musthave` never removes, a label or toleration dropped from Git while no VMs ran stays live, so the guard fails once VMs run. Remove it by hand with `oc edit` in the same window.

## Eviction and updates

`evictionStrategy` sets what a drain does to VMs; a VM's own `spec.template.spec.evictionStrategy` wins. Empty keeps the operator default: `LiveMigrate` on multi-node clusters, `None` on single-node OpenShift.

| Value | Drain | OpenShift updates |
|---|---|---|
| `LiveMigrate` | Migrates VMs, no interruption | A VM that can't migrate blocks the drain until you shut it down |
| `LiveMigrateIfPossible` | Migrates what it can, shuts down the rest | Not blocked |
| `None` | Shuts VMs down | Not blocked |

VMs on hostpath-provisioner storage can't migrate; Red Hat sets them to `evictionStrategy: None` with `runStrategy: Always` so they restart elsewhere.

`workloadUpdate.methods` decides how running VMs get a new `virt-launcher` image after an update. With `LiveMigrate` alone, a VM that can't migrate keeps the old image and alert `OutdatedVirtualMachineInstanceWorkloads` fires; add `Evict` to restart those in batches.

??? note "Pausing workload updates for an EUS-to-EUS update"
    Red Hat's procedure sets `workloadUpdateMethods: []`. `musthave` can't empty a list, so `methods: []` fails the render, and under `enforce` the policy re-adds methods you empty by hand. Set the cluster's layer to `stack.virtualization.policies.config.remediationAction: inform`, then:

    ```sh
    oc patch hyperconvergeds.v1beta1.hco.kubevirt.io kubevirt-hyperconverged -n openshift-cnv --type json \
      -p '[{"op":"replace","path":"/spec/workloadUpdateStrategy/workloadUpdateMethods","value":[]}]'
    ```

    After the update, remove the override; the policy restores the methods from Git.

## Turning it off

Turning the element off deletes its Policies and nothing else ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)). HyperConverged sets `uninstallStrategy: BlockUninstallIfWorkloadsExist`, so deleting it is refused while VMs exist. Follow Red Hat's [Uninstalling OpenShift Virtualization](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/installing); where its commands name Subscription `hco-operatorhub`, this element's is `kubevirt-hyperconverged`.

## References

- [Live migration](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/live-migration), Red Hat
- [Using a dedicated network for live migration](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/networking), Red Hat
- [Postinstallation configuration](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/postinstallation-configuration), Red Hat: node placement (5.2), swap (5.7)
- [Configure eviction and run strategies](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/nodes), Red Hat
- [Updating OpenShift Virtualization](https://docs.redhat.com/en/documentation/openshift_container_platform/4.21/html/virtualization/updating), Red Hat
- [OpenShift Virtualization 4.22 release notes](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/virtualization/release-notes), Red Hat
