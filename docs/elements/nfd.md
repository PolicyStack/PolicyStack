# Node Feature Discovery

The [`nfd`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/nfd) element installs Red Hat's Node Feature Discovery (NFD) Operator and its `NodeFeatureDiscovery` `nfd-instance` in `openshift-nfd`. NFD runs a worker on every node that reads the hardware (PCI devices, CPU features, kernel) and labels the node with what it finds. Device operators select nodes by those labels: the [`nvidia-gpu`](nvidia-gpu.md) element deploys its driver only to nodes labelled `feature.node.kubernetes.io/pci-10de.present=true`, `10de` being NVIDIA's PCI vendor ID. Rules add your own labels, annotations and taints on top. Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/nfd/README.md).

## Turn it on

```yaml
stack:
  nfd:
    enabled: true
```

The defaults label network controllers (PCI class `0200`), display controllers (`03`, GPUs) and processing accelerators (`12`) by vendor, as the GPU Operator needs. The rest is Red Hat's documented example.

- `pciDeviceClasses` takes class prefixes; a two-digit class covers its subclasses. Quote every class: YAML reads `0200` as octal 128. An unquoted class, or one that isn't 2 or 4 lowercase hex digits, fails the render.
- `pciLabelFields` picks the fields joined into the label, always in the order `class`, `vendor`, `device`, `subsystem_vendor`, `subsystem_device`: `[vendor]` gives `pci-10de.present`, `[class, vendor]` gives `pci-0302_10de.present`. Any other field name fails the render.

!!! warning "What the GPU Operator needs"
    It finds GPU nodes only by `pci-10de.present`, `pci-0300_10de.present` or `pci-0302_10de.present`, so `pciLabelFields` must be exactly `[vendor]` or `[class, vendor]` and `pciDeviceClasses` must cover `03`, or `0300` and `0302`. Otherwise it reports reason `NFDLabelsMissing` or `NoGPUNodes` and deploys nothing, as with Red Hat's CLI example (`deviceLabelFields: [class]`).

Red Hat's RDMA procedure (NVIDIA Network Operator) widens the classes. The list replaces whole across layers, so state all of them: `pciDeviceClasses: ["02", "03", "0200", "0207", "12"]`.

`ready-nfd-<cluster>` reports NonCompliant until `nfd-instance` is `Available` (workers ready on every node, nfd-master and nfd-gc available), so also while nodes reboot; `Progressing` or `Degraded` names the component.

```sh
oc get nodefeaturediscovery nfd-instance -n openshift-nfd -o jsonpath='{.status.conditions}'
oc get nodes -L feature.node.kubernetes.io/pci-10de.present
```

## Rules

Each `config.rules` entry becomes a NodeFeatureRule in `openshift-nfd` with one rule, both named after the key, holding the rule's fields as [NFD documents them](https://kubernetes-sigs.github.io/node-feature-discovery/stable/usage/customization-guide.html#nodefeaturerule-custom-resource). ACM templating is off, so NFD's own Go templates reach the cluster as written.

```yaml
# values/clusters/gpu-west-1.yaml
stack:
  nfd:
    config:
      enableTaints: true # (1)!
      rules:
        gpu-nodes:
          labels:
            node-role.example.com/gpu: "true" # (2)!
          taints:
            - key: nvidia.com/gpu # (3)!
              value: "true"
              effect: NoSchedule
          matchFeatures:
            - feature: pci.device
              matchExpressions:
                vendor: {op: In, value: ["10de"]} # (4)!
        old-fpga:
          enabled: false # (5)!
```

1.  Without it NFD ignores `taints` and removes taints it set earlier.
2.  An unprefixed label gets `feature.node.kubernetes.io/`. Any prefix works except `kubernetes.io` and its subdomains, apart from `feature.node.kubernetes.io` and `profile.node.kubernetes.io`. Taint keys need a prefix under the same rules.
3.  The GPU Operator's DaemonSets tolerate `nvidia.com/gpu`, so this keeps other workloads off GPU nodes without blocking the driver.
4.  Quote IDs that look like numbers, such as AMD's `"1002"`.
5.  Deletes NodeFeatureRule `old-fpga` and the labels and taints only it set.

`rules-nfd-<cluster>` renders only while `config.rules` has an entry. The element owns each rule (`mustonlyhave`): fields removed from the entry are removed on the cluster, and hand edits are reverted. Rules merge by name across layers, so a cluster layer can add a rule, change one field or disable one.

!!! warning "Deleting an entry leaves the rule"
    A removed entry is no longer managed: its NodeFeatureRule and labels stay. Set `enabled: false`, let the Policy go Compliant, then remove the entry.

??? failure "Rules that apply but do nothing"
    - The render checks only that each key is a lowercase object name and each entry a map. The API server checks the fields against the CRD, and a schema error shows as a NonCompliant `rules-nfd` naming the field.
    - nfd-master's own checks are silent. A label in a denied namespace, an unprefixed taint key, or taints without `enableTaints` leave `rules-nfd` Compliant and the node without them. Check the node after adding a rule.
    - The CRD shipped with OpenShift 4.20 to 4.22 accepts ops `In`, `NotIn`, `InRegexp`, `Exists`, `DoesNotExist`, `Gt`, `Lt`, `GtLt`, `IsTrue`, `IsFalse`. Upstream's `Ge`, `Le`, `GeLe` are rejected and `type: version` is dropped, which keeps `rules-nfd` NonCompliant.
    - Rules use `nfd.k8s-sigs.io/v1alpha1`, the API nfd-master reads. Red Hat's docs show `nfd.openshift.io/v1`, which the operator doesn't serve.

## References

- [Node Feature Discovery Operator](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/specialized_hardware_and_driver_enablement/psap-node-feature-discovery-operator), Red Hat
- [NodeFeatureRule reference](https://kubernetes-sigs.github.io/node-feature-discovery/stable/usage/customization-guide.html), upstream NFD
- [Installing NFD for the GPU Operator](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/install-nfd.html), NVIDIA
