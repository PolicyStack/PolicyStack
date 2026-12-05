# NVIDIA GPU

The [`nvidia-gpu`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/nvidia-gpu) element installs the NVIDIA GPU Operator and its `ClusterPolicy` `gpu-cluster-policy`. From it the operator builds and loads the NVIDIA driver on every GPU node, then runs the container toolkit, the device plugin that advertises `nvidia.com/gpu`, DCGM metrics and GPU feature discovery. Without this stack a GPU node is `Ready` but has no `nvidia.com/gpu` capacity, so GPU pods stay `Pending` with no obvious cause; the element's `ready` Policy shows it. Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/nvidia-gpu/README.md).

NVIDIA supports the GPU Operator, not Red Hat. It ships in the `certified-operators` catalog.

## Before you turn it on

| Need | Without it |
|---|---|
| Nodes with NVIDIA GPUs, from MachineSets or bare-metal hosts | `ready` stays NonCompliant with reason `NoGPUNodes` |
| The [`nfd`](nfd.md) element with its default PCI settings | `config-nvidia-gpu-<cluster>` waits for `install-nfd-<cluster>`; no ClusterPolicy |
| The integrated image registry, enabled with storage | The driver is built in-cluster with the Driver Toolkit. Without the registry its build secrets are never generated and the driver never starts |
| Disconnected: `certified-operator-index` mirrored and mapped ([Disconnected](#disconnected)) | The Subscription can't resolve |

## Turn it on

```yaml
# values/clusters/gpu-west-1.yaml
stack:
  nfd:
    enabled: true
  nvidiaGpu:
    enabled: true
```

Every GPU node gets the full stack with NVIDIA's defaults: one pod per GPU, MIG strategy `single`. The ClusterPolicy is the operator's CSV example, the start of NVIDIA's OpenShift procedure, enforced with `musthave`. It builds the driver with the Driver Toolkit image of the node's running RHCOS, so cluster upgrades rebuild it with no change here.

`migStrategy` (`single`, `mixed`, `none`) sets how MIG partitions are advertised: `single` (one profile per node) advertises them as `nvidia.com/gpu`; `mixed` (profiles differ per GPU) advertises each as its own resource, such as `nvidia.com/mig-1g.5gb`. The layout is per node: drain GPU workloads, then label the node `nvidia.com/mig.config=<profile>` (such as `all-1g.5gb`) ([NVIDIA MIG on OpenShift](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/mig-ocp.html)).

!!! warning "One ClusterPolicy per cluster"
    The operator manages only the oldest ClusterPolicy. Don't create one from the console, or the `GPUCluster` example the 26.7 CSV also lists: the operator refuses to run with both.

## Sharing a GPU

Time-slicing lets several pods take turns on one GPU. Unlike MIG it gives no memory or fault isolation: one pod can exhaust the GPU's memory for all. Each profile is a name and the pods per GPU:

```yaml
stack:
  nvidiaGpu:
    config:
      timeSlicing:
        tesla-t4: 4
        a100: 2
      timeSlicingDefault: tesla-t4 # (1)!
```

1.  For nodes without a profile label. Empty means they don't share.

A node picks a profile with a label (for MachineSet nodes, put it in `spec.template.spec.metadata.labels`):

```sh
oc label node <gpu-node> nvidia.com/device-plugin.config=a100 --overwrite
```

A node with 1 GPU on `tesla-t4` then advertises `nvidia.com/gpu: 4`, and its `nvidia.com/gpu.product` label gains `-SHARED`. With `failRequestsGreaterThanOne: true`, as NVIDIA recommends, a pod requesting 2 shared GPUs fails instead of getting two slices of one. The element owns ConfigMap `device-plugin-config`; emptying `timeSlicing` leaves it unused and unmanaged.

## Driver version

Without `driverVersion` the operator uses the driver image digest its CSV names, which oc-mirror copies with the bundle. Pin a release of `nvcr.io/nvidia/driver` when NVIDIA's [OpenShift install](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/install-gpu-ocp.html) or your GPUs need a specific branch, and on new OpenShift 5.0 clusters:

```yaml
stack:
  nvidiaGpu:
    config:
      driverVersion: "595.91.07" # (1)!
```

1.  Quoted dotted digits, or the render fails. The operator appends the GPU nodes' OS: `-rhel9` on OpenShift 4.20 to 4.22, `-rhel10` on 5.0. From 26.7 it keeps only the RHEL major; NVIDIA's overview still shows `-rhel9.6`, which applies to 26.3 and older.

The driver DaemonSet rolls the new driver out one node at a time, at most 25% unavailable.

!!! danger "New OpenShift 5.0 clusters"
    The CSV's default driver image is built on RHEL 9. On a new OpenShift 5.0 cluster (RHCOS 10 nodes) the driver DaemonSet fails with it: set `driverVersion`, as NVIDIA requires.

!!! warning "Clearing it leaves the pin"
    `musthave` can't remove fields and the CRD rejects an empty `image`, so removing `driverVersion` leaves `driver.repository`, `image` and `version` on the ClusterPolicy. Remove them by hand:

    ```sh
    oc patch clusterpolicy gpu-cluster-policy --type json -p '[{"op":"remove","path":"/spec/driver/repository"},{"op":"remove","path":"/spec/driver/image"},{"op":"remove","path":"/spec/driver/version"}]'
    ```

## Dashboard

`config-gpu-dashboard` adds NVIDIA's DCGM Exporter Dashboard under **Observe > Dashboards**: temperature, power, clocks, utilization and memory per GPU. It follows NVIDIA's [monitoring dashboard](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/enable-gpu-monitoring-dashboard.html) procedure, with the JSON vendored from dcgm-exporter 4.9.0 (shipped with GPU Operator 26.7.3) instead of downloaded from `main`. Its Grafana legends contain `{{ }}`, so ACM templating is off for this template. `policies.config.templates.gpu-dashboard.enabled: false` stops managing it; then `oc delete configmap nvidia-dcgm-exporter-dashboard -n openshift-config-managed`.

## Ready

`ready-nvidia-gpu` requires ClusterPolicy `state: ready` with condition `Ready` reason `Reconciled`, set only when the driver, toolkit, device plugin, DCGM, feature discovery and validator run on every GPU node. Building the driver on a new node takes 10 to 20 minutes. The operator also sets `state: ready` with reason `NFDLabelsMissing` or `NoGPUNodes` and deploys nothing; both stay NonCompliant here, so a cluster whose GPU MachineSet is scaled to 0 is NonCompliant. On a failure, condition `Error` names the component:

```sh
oc get clusterpolicy gpu-cluster-policy -o jsonpath='{.status.state}{"\n"}{.status.conditions}'
oc get pods -n nvidia-gpu-operator
oc get nodes -L nvidia.com/gpu.present -o custom-columns=NAME:.metadata.name,GPUS:.status.allocatable.nvidia\\.com/gpu
```

## Version

Channel `v26.7` is GPU Operator 26.7, supported on OpenShift 4.18 to 4.22 and 5.0; only 26.7 z-streams arrive. NVIDIA fully supports only the latest minor and upgrades only within a major or to the next. Move `operatorPolicies.gpu-operator.subscription.channel` when NVIDIA's [platform support](https://docs.nvidia.com/datacenter/cloud-native/gpu-operator/latest/platform-support.html) lists a newer one; never use `stable`, which crosses majors. `v26.3` works unchanged. The 25.10 CRD lacks `cdi.nriPluginEnabled`, `sandboxWorkloads.mode` and `kataSandboxDevicePlugin`, so the ClusterPolicy can't apply on 25.10 or older. Pin a CSV as for any operator ([Operator versions](../guides/operators.md#pinning)).

## Disconnected

Mirror `gpu-operator-certified` from `registry.redhat.io/redhat/certified-operator-index` and `nfd` from `redhat-operator-index`; the `imageset` subcommand adds both. Map the catalog in the [site layer](../guides/disconnected.md#site-layer) with the CatalogSource oc-mirror generates:

```yaml
global:
  catalogSources:
    redhat-operators: cs-redhat-operator-index-v4-20
    certified-operators: cs-certified-operator-index-v4-20
```

Operand images come with the bundle. A `driverVersion` pin is a tag, not a digest: add `nvcr.io/nvidia/driver:<version>-rhel9` (`-rhel10` on 5.0) to `additionalImages`. oc-mirror writes an ImageTagMirrorSet for it, which the site layer command copies into `clusterResources`.

!!! warning "Mirroring to Quay"
    Known issue: some 26.7 related images fail to push to Quay and oc-mirror drops the whole bundle. The workaround blocks those images by digest in the ImageSetConfiguration ([NVIDIA known issues](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/known-issues.html)).

## Turning it off

Turning the element off deletes its Policies and nothing else ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)). To remove the stack, follow [NVIDIA's clean-up](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/clean-up.html): uninstall the operator, then `oc delete crd clusterpolicies.nvidia.com`.

## References

- [Installing the NVIDIA GPU Operator on OpenShift](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/install-gpu-ocp.html), NVIDIA
- [Time-slicing GPUs in OpenShift](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/time-slicing-gpus-in-openshift.html), NVIDIA
- [MIG support in OpenShift](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/mig-ocp.html), NVIDIA
- [NVIDIA GPU architecture](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/hardware_accelerators/nvidia-gpu-architecture), Red Hat
