# NVIDIA GPU

The [`nvidia-gpu`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/nvidia-gpu) element installs the NVIDIA GPU Operator and creates its `ClusterPolicy`. From the ClusterPolicy the operator builds and loads the NVIDIA driver on every GPU node, then runs the container toolkit, the device plugin that advertises `nvidia.com/gpu` to the scheduler, DCGM metrics and GPU feature discovery.

A GPU node without this stack is `Ready` and schedulable but has no `nvidia.com/gpu` capacity, so GPU pods stay `Pending` with no obvious cause. The element's `ready` Policy is where that shows.

!!! info "Support"
    NVIDIA supports the GPU Operator, not Red Hat. It ships in the `certified-operators` catalog.

## Before you turn it on

| Need | Without it |
|---|---|
| Nodes with NVIDIA GPUs, from MachineSets or bare-metal hosts | The operator has nothing to run on. `ready` stays NonCompliant with reason `NoGPUNodes` |
| The [`nfd`](nfd.md) element on the same cluster, with its default PCI settings | `config-nvidia-gpu-<cluster>` waits for `install-nfd-<cluster>` and stays Pending, so no ClusterPolicy is created |
| The integrated image registry, enabled and configured with storage | The driver is built in-cluster with the Driver Toolkit. NVIDIA: with the registry removed, its build secrets are never generated and the driver never starts |
| On a disconnected cluster, `certified-operator-index` mirrored and mapped ([Disconnected](#disconnected)) | The Subscription can't resolve |

## Turn it on

```yaml
# values/clusters/gpu-west-1.yaml
stack:
  nfd:
    enabled: true
  nvidiaGpu:
    enabled: true
```

That gives every GPU node the full stack with NVIDIA's defaults: one pod per GPU, MIG strategy `single`.

| Key under `stack.nvidiaGpu.config` | Default | Allowed | Sets |
|---|---|---|---|
| `migStrategy` | `single` | `single`, `mixed`, `none` | How MIG partitions are advertised. `single`: every GPU on a node uses one MIG profile and partitions appear as `nvidia.com/gpu`. `mixed`: profiles can differ per GPU and each appears as its own resource, such as `nvidia.com/mig-1g.5gb` |
| `timeSlicing` | `{}` | Profile name: replicas, 2 or more | Time-slicing profiles ([Sharing a GPU](#sharing-a-gpu)) |
| `timeSlicingDefault` | `""` | A `timeSlicing` key, or empty | The profile for GPU nodes that don't name one |
| `driverVersion` | `""` | A quoted version, such as `"595.91.07"` | The driver ([Driver version](#driver-version)) |

Anything else fails the render.

The MIG layout itself is per node: label the node `nvidia.com/mig.config=<profile>`, such as `all-1g.5gb`, and the operator's MIG manager repartitions it ([NVIDIA MIG on OpenShift](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/mig-ocp.html)). Drain GPU workloads from the node first.

## What it creates

| Policy | Templates | Creates |
|---|---|---|
| `install-nvidia-gpu-<cluster>` | `install-gpu-operator-ns`, `install-gpu-operator`, `install-gpu-operator-status` | Namespace `nvidia-gpu-operator` with the cluster-monitoring label, an OperatorGroup that targets only that namespace (the operator has no all-namespaces mode), and Subscription `gpu-operator-certified` on channel `v26.7` from `certified-operators` |
| `config-nvidia-gpu-<cluster>` | `config-nvidia-gpu` | ClusterPolicy `gpu-cluster-policy` |
| | `config-gpu-time-slicing` | ConfigMap `device-plugin-config` in `nvidia-gpu-operator`, only while `timeSlicing` has a profile |
| | `config-gpu-dashboard` | ConfigMap `nvidia-dcgm-exporter-dashboard` in `openshift-config-managed` ([Dashboard](#dashboard)) |
| `ready-nvidia-gpu-<cluster>` | `ready-nvidia-gpu` | Nothing. Reports NonCompliant until the whole stack runs ([Ready](#ready)) |

The ClusterPolicy is the operator's own example from its CSV, the starting point of NVIDIA's OpenShift procedure, which the console pre-fills. It builds the driver with the Driver Toolkit image of the node's running RHCOS (`use_ocp_driver_toolkit: true`), so after a cluster upgrade the operator rebuilds it for the new RHCOS without any change here.

NVIDIA's procedure then sets `driver.repository`, `driver.image` and `driver.version` to its recommended driver tag. The element sets them only when you set `driverVersion` ([Driver version](#driver-version)). Otherwise the operator uses the driver image digest its CSV names, which oc-mirror copies with the bundle.

The template uses `musthave`: the fields it lists are enforced, and fields it doesn't list keep the operator's and the CRD's defaults. A hand edit to a listed field is reverted; one to an unlisted field stays.

!!! warning "One ClusterPolicy per cluster"
    The operator manages only the oldest ClusterPolicy and ignores the rest. Don't create one from the console, and don't create the `GPUCluster` example the 26.7 CSV also lists: the operator refuses to run with both.

## Sharing a GPU

Time-slicing lets several pods share one GPU, taking turns on it. Unlike MIG, it gives no memory or fault isolation: one pod can exhaust the GPU's memory for all of them. Each profile is a name and the number of pods per GPU:

```yaml
stack:
  nvidiaGpu:
    config:
      timeSlicing:
        tesla-t4: 4
        a100: 2
      timeSlicingDefault: tesla-t4 # (1)!
```

1.  Nodes without a profile label use `tesla-t4`. Leave it empty and they don't share.

The element writes ConfigMap `device-plugin-config` with one key per profile and points the ClusterPolicy's device plugin at it. A node picks a profile with a label, or falls back to `timeSlicingDefault`:

```sh
oc label node <gpu-node> nvidia.com/device-plugin.config=a100 --overwrite
```

For nodes a MachineSet creates, put the label in the MachineSet's `spec.template.spec.metadata.labels`.

A node with 1 GPU and profile `tesla-t4` then advertises `nvidia.com/gpu: 4`, and its `nvidia.com/gpu.product` label gains `-SHARED`. Each profile sets `failRequestsGreaterThanOne: true`, as NVIDIA recommends: a pod requesting 2 shared GPUs fails rather than getting two slices of the same GPU.

The element owns the ConfigMap (`mustonlyhave`), so a removed profile is removed from the cluster. Emptying `timeSlicing` points the device plugin at no ConfigMap and stops managing the old one, which stays unused.

## Driver version

`driverVersion` pins the driver to a release of `nvcr.io/nvidia/driver`, NVIDIA's documented repository and image:

```yaml
stack:
  nvidiaGpu:
    config:
      driverVersion: "595.91.07" # (1)!
```

1.  Quote it. The operator appends the OS of the GPU nodes, read from one of them: `-rhel9` on OpenShift 4.20 to 4.22, `-rhel10` on 5.0, so this pulls `nvcr.io/nvidia/driver:595.91.07-rhel9`. From 26.7 the operator keeps only the RHEL major version; NVIDIA's OpenShift overview still shows `-rhel9.6`, which applies to 26.3 and older.

Set it when NVIDIA's [OpenShift install](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/install-gpu-ocp.html) or your GPUs need a specific driver branch, and on a new OpenShift 5.0 cluster ([Version](#version)). The driver DaemonSet then rolls the new driver out under the ClusterPolicy's upgrade policy: one node at a time, at most 25% unavailable. Anything other than dotted digits fails the render.

!!! warning "Clearing it leaves the pin"
    The template uses `musthave`, which can't remove fields, and the CRD rejects an empty `image`. Removing `driverVersion` stops managing the three fields but leaves them on the ClusterPolicy. To go back to the CSV's driver, remove them by hand:

    ```sh
    oc patch clusterpolicy gpu-cluster-policy --type json -p '[{"op":"remove","path":"/spec/driver/repository"},{"op":"remove","path":"/spec/driver/image"},{"op":"remove","path":"/spec/driver/version"}]'
    ```

A pinned driver is a tag, not a digest, so a disconnected mirror doesn't get it from the bundle ([Disconnected](#disconnected)).

## Dashboard

`config-gpu-dashboard` adds NVIDIA's DCGM Exporter Dashboard to the OpenShift console, under **Observe > Dashboards > NVIDIA DCGM Exporter Dashboard**: temperature, power, clocks, utilization and memory per GPU, from the DCGM metrics the operator's ServiceMonitor sends to cluster monitoring. It follows NVIDIA's [monitoring dashboard](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/enable-gpu-monitoring-dashboard.html) procedure, with the JSON vendored from dcgm-exporter 4.9.0, the exporter GPU Operator 26.7.3 ships, instead of downloaded from `main`.

The dashboard's Grafana legends contain `{{ }}`, so ACM templating is off for this template. Turn it off per layer with `policies.config.templates.gpu-dashboard.enabled: false`. That stops managing the ConfigMap; delete it with `oc delete configmap nvidia-dcgm-exporter-dashboard -n openshift-config-managed`.

## Ready

`ready-nvidia-gpu` requires the ClusterPolicy's `state: ready` and condition `Ready` with reason `Reconciled`. The operator sets that only when the driver, toolkit, device plugin, DCGM, feature discovery and validator run on every GPU node. Building the driver on a new node takes 10 to 20 minutes.

The reason matters. The operator also sets `state: ready` with reason `NFDLabelsMissing` when no node has NFD labels, and `NoGPUNodes` when none has an NVIDIA device, and deploys nothing in either case. Both stay NonCompliant here, so a cluster that has no GPU nodes, such as one whose GPU MachineSet is scaled to 0, is NonCompliant. On a failure the condition `Error` names the component:

```sh
oc get clusterpolicy gpu-cluster-policy -o jsonpath='{.status.state}{"\n"}{.status.conditions}'
oc get pods -n nvidia-gpu-operator
oc get nodes -L nvidia.com/gpu.present -o custom-columns=NAME:.metadata.name,GPUS:.status.allocatable.nvidia\\.com/gpu
```

## Version

Channel `v26.7` is GPU Operator 26.7, which NVIDIA supports on OpenShift 4.18 to 4.22 and 5.0. The channel holds the minor and only 26.7 z-streams arrive. NVIDIA supports only the latest minor in full, and upgrades only within a major or to the next one. Move `operatorPolicies.gpu-operator.subscription.channel` when NVIDIA's [platform support](https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/platform-support.html) lists a newer one for your OpenShift release. Don't use `stable`, which crosses majors on its own. Pin a CSV per layer as for any operator ([Operator versions](../guides/operators.md#pinning)).

Every field in the ClusterPolicy exists in the 26.7 and 26.3 CRDs, so channel `v26.3` works unchanged. The 25.10 CRD lacks `cdi.nriPluginEnabled`, `sandboxWorkloads.mode` and `kataSandboxDevicePlugin`, so `config-nvidia-gpu` can't apply the ClusterPolicy on 25.10 or older.

!!! danger "New OpenShift 5.0 clusters"
    The CSV's default driver image is built on RHEL 9 and is used as-is. On a newly installed OpenShift 5.0 cluster (RHCOS 10 nodes) the driver DaemonSet fails with it: set `driverVersion` there, as NVIDIA requires ([Driver version](#driver-version)).

## Disconnected

Mirror `gpu-operator-certified` from `registry.redhat.io/redhat/certified-operator-index` and `nfd` from `redhat-operator-index`. The `imageset` subcommand adds both catalogs from the render. Map the catalog in the site layer next to `redhat-operators`, with the CatalogSource oc-mirror generates ([Site layer](../guides/disconnected.md#site-layer)):

```yaml
global:
  catalogSources:
    redhat-operators: cs-redhat-operator-index-v4-20
    certified-operators: cs-certified-operator-index-v4-20
```

The driver, toolkit, device plugin and other operand images are in the bundle's related images, so oc-mirror copies them; the Driver Toolkit image comes with the OpenShift release. A `driverVersion` pin is the exception: add `nvcr.io/nvidia/driver:<version>-rhel9` (`-rhel10` for OpenShift 5.0 clusters) to the ImageSetConfiguration's `additionalImages`. oc-mirror then writes an ImageTagMirrorSet for it, since digest mirror sets don't cover tags; the [site layer](../guides/disconnected.md#site-layer) command copies it into `clusterResources` with the rest.

!!! warning "Mirroring to Quay"
    NVIDIA lists a known issue: some 26.7 related images fail to push to Quay, and oc-mirror then drops the whole bundle. The workaround blocks those images by digest in the ImageSetConfiguration ([NVIDIA known issues](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/known-issues.html)).

## Turning it off

Turning off the element deletes its Policies but nothing they created: no template sets `pruneObjectBehavior` ([Removal and pruning](../concepts/removal.md#what-happens-on-the-managed-cluster)). The operator, the ClusterPolicy and the drivers stay. To remove the stack, follow [NVIDIA's clean-up](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/clean-up.html): uninstall the operator, then `oc delete crd clusterpolicies.nvidia.com`.

## References

- [Installing the NVIDIA GPU Operator on OpenShift](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/install-gpu-ocp.html), NVIDIA
- [Time-slicing GPUs in OpenShift](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/time-slicing-gpus-in-openshift.html), NVIDIA
- [MIG support in OpenShift](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/mig-ocp.html), NVIDIA
- [NVIDIA GPU architecture](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/hardware_accelerators/nvidia-gpu-architecture), Red Hat
