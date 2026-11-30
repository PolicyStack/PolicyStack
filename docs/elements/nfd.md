# Node Feature Discovery

The [`nfd`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/nfd) element installs Red Hat's Node Feature Discovery (NFD) Operator and creates its `NodeFeatureDiscovery` instance. NFD runs a worker on every node that reads the hardware (PCI devices, CPU features, kernel) and labels the node with what it finds. Device operators then select nodes by those labels: the NVIDIA GPU Operator ([`nvidia-gpu`](nvidia-gpu.md)) deploys its driver only to nodes labelled `feature.node.kubernetes.io/pci-10de.present=true`, `10de` being NVIDIA's PCI vendor ID.

Rules add your own labels, annotations and taints on top: "every node with this PCI device gets this label".

## Turn it on

```yaml
stack:
  nfd:
    enabled: true
```

Policy `install-nfd-<cluster>` installs the operator into `openshift-nfd` and creates `NodeFeatureDiscovery` `nfd-instance`. The defaults label network controllers (class `0200`), display controllers (`03`, GPUs) and processing accelerators (`12`) by vendor, which is what the GPU Operator needs.

| Key under `stack.nfd.config` | Default | Sets |
|---|---|---|
| `pciDeviceClasses` | `["0200", "03", "0302", "12"]` | PCI class prefixes the worker labels. A two-digit class covers its subclasses, so `03` already includes `0302` |
| `pciLabelFields` | `[vendor]` | Fields joined into one label per device, always in the order `class`, `vendor`, `device`, `subsystem_vendor`, `subsystem_device`. `[vendor]` gives `pci-10de.present`; `[class, vendor]` gives `pci-0302_10de.present`; `[vendor, device]` gives `pci-10de_20b5.present` |
| `enableTaints` | `false` | Whether rules may taint nodes |
| `rules` | `{}` | NodeFeatureRules ([Rules](#rules)) |

Quote every class: YAML reads an unquoted `0200` as the octal number 128. An unquoted class, or one that isn't 2 or 4 lowercase hex digits, fails the render, as does an unknown label field.

!!! warning "What the GPU Operator needs"
    The NVIDIA GPU Operator finds GPU nodes only by `pci-10de.present`, `pci-0300_10de.present` or `pci-0302_10de.present`. So `pciLabelFields` must be exactly `[vendor]` or `[class, vendor]`: any other list changes the label name, even one that includes `vendor`. And `pciDeviceClasses` must cover the GPU's class, `03` or both `0300` (VGA) and `0302` (3D controller, most data-centre GPUs). Otherwise the operator reports Ready with reason `NFDLabelsMissing` or `NoGPUNodes` and deploys nothing. Red Hat's own CLI example uses `deviceLabelFields: [class]` and has this problem.

Red Hat's RDMA procedure (NVIDIA Network Operator) widens the classes; lists replace whole across layers, so state all of them:

```yaml
stack:
  nfd:
    config:
      pciDeviceClasses: ["02", "03", "0200", "0207", "12"]
```

The rest of the worker configuration is Red Hat's documented example and isn't configurable.

## Rules

Each entry under `config.rules` becomes one NodeFeatureRule in `openshift-nfd`, named after the key, with one rule of the same name. The entry holds the rule's fields as [NFD documents them](https://kubernetes-sigs.github.io/node-feature-discovery/stable/usage/customization-guide.html#nodefeaturerule-custom-resource): `labels`, `labelsTemplate`, `annotations`, `taints`, `extendedResources`, `vars`, `varsTemplate`, `matchFeatures` and `matchAny`. A node gets the rule's labels when its features match. `labelsTemplate` and `varsTemplate` are NFD's own Go templates and reach the cluster as written; ACM templating is off for this template.

!!! note "OpenShift's CRD is older than upstream's docs"
    The NodeFeatureRule CRD shipped with OpenShift 4.20 to 4.22 accepts the ops `In`, `NotIn`, `InRegexp`, `Exists`, `DoesNotExist`, `Gt`, `Lt`, `GtLt`, `IsTrue` and `IsFalse`. Upstream also documents `Ge`, `Le`, `GeLe` and `type: version`: the API server rejects those ops and drops `type`, and a dropped field keeps `rules-nfd` NonCompliant.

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

1.  Without it NFD ignores `taints`, and removes the taints it set earlier.
2.  A label without a prefix gets `feature.node.kubernetes.io/`. Any prefix works except `kubernetes.io` and its subdomains, apart from `feature.node.kubernetes.io` and `profile.node.kubernetes.io` and their subdomains. A taint key needs a prefix under the same rules.
3.  The GPU Operator's DaemonSets already tolerate `nvidia.com/gpu`, so this taint keeps other workloads off GPU nodes without blocking the driver.
4.  Quote IDs that look like numbers, such as AMD's `"1002"`: the API server rejects a number where NFD expects a string.
5.  Deletes NodeFeatureRule `old-fpga`, and with it the labels and taints only it set.

Policy `rules-nfd-<cluster>` renders only while `config.rules` has an entry, and waits for `install`. Its templates:

| Template | complianceType | Does |
|---|---|---|
| `rules-nfd` | `mustonlyhave` | Creates each enabled rule. The element owns it: a field you remove from the entry is removed from the cluster, and a hand edit is reverted |
| `rules-nfd-removed` | `mustnothave` | Deletes the rule of each `enabled: false` entry |

Rules merge by name across layers, so a cluster layer can add a rule, change one field of a clusterset's rule, or turn one off with `enabled: false`.

!!! warning "Deleting an entry leaves the rule"
    An entry removed from `config.rules` is no longer managed: its NodeFeatureRule and labels stay on the cluster. Set `enabled: false`, let the Policy go Compliant, then remove the entry.

A key must be a lowercase Kubernetes object name, and each entry a map; anything else fails the render. The rule's own fields are not checked by the render. The API server checks them against the CRD when ACM applies the rule, and a schema error shows as a NonCompliant `rules-nfd` naming the field. nfd-master's own checks are silent: a label in a denied namespace, an unprefixed taint key, or taints without `enableTaints` leave `rules-nfd` Compliant and the node without the label or taint. Check the node after adding a rule.

The rules use `nfd.k8s-sigs.io/v1alpha1`, the API nfd-master reads, as in the operator's own example. Red Hat's documentation shows `nfd.openshift.io/v1`, which the operator does not serve.

## Ready

`ready-nfd-<cluster>` reports NonCompliant until `nfd-instance` has condition `Available`. The operator sets it when the worker DaemonSet is ready on every node it schedules to, and nfd-master and nfd-gc each have an available replica. Otherwise `Progressing` or `Degraded` names the component. Nodes rebooting, as in a cluster upgrade, make it NonCompliant until their workers are back. The Policy only observes: it never changes the cluster.

```sh
oc get nodefeaturediscovery nfd-instance -n openshift-nfd -o jsonpath='{.status.conditions}'
oc get nodes -L feature.node.kubernetes.io/pci-10de.present
oc get nodefeaturerules -n openshift-nfd
```

## References

- [Node Feature Discovery Operator](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/specialized_hardware_and_driver_enablement/psap-node-feature-discovery-operator), Red Hat
- [NodeFeatureRule reference](https://kubernetes-sigs.github.io/node-feature-discovery/stable/usage/customization-guide.html), upstream NFD
- [Installing NFD for the GPU Operator](https://docs.nvidia.com/datacenter/cloud-native/openshift/latest/install-nfd.html), NVIDIA
