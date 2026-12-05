# Kueue

The [`kueue`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/kueue) element installs the Red Hat build of Kueue and manages its quotas from Git. Kueue holds a job until its queue has quota for all its pods, then admits it whole, so each team gets a fixed share of GPUs and CPUs and half-started distributed jobs can't hold idle GPUs. Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/kueue/README.md).

Kueue manages a workload only in a namespace labelled `kueue.openshift.io/managed=true`, and only when three objects line up:

| Object | Scope | Holds | Key |
|---|---|---|---|
| `ResourceFlavor` | Cluster | A kind of node, by node labels, and the tolerations admitted pods need | `resourceFlavors` |
| `ClusterQueue` | Cluster | Quota: how much CPU, memory or GPU per flavor the queue admits at once | `clusterQueues` |
| `LocalQueue` | Namespace | Which ClusterQueue the namespace uses. Workloads name it in label `kueue.x-k8s.io/queue-name` | `namespaces.<ns>.clusterQueue` |

Red Hat supports it on OpenShift 4.18 and later, hosted control planes included, not on MicroShift.

## Before you turn it on

- The [`cert-manager`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/cert-manager) element on the same cluster. Without it `config-kueue-<cluster>` waits for `install-cert-manager-<cluster>` and Kueue never starts. cert-manager also turns on its `ca` Policy (a cluster CA ClusterIssuer); set `stack.certManager.policies.ca.enabled: false` if you only need the operator.
- No other Kueue: no upstream Kueue, and no OpenShift AI 2.x with its embedded `kueue` component `Managed`. Two controllers fight over the queues, and Red Hat doesn't support it.

## Turn it on

```yaml
# values/clusters/gpu-west-1.yaml
stack:
  certManager:
    enabled: true
  kueue:
    enabled: true
```

That installs Kueue with no queues. One team on one GPU node pool:

```yaml
stack:
  kueue:
    config:
      resourceFlavors:
        default-flavor: {} # (1)!
        gpu-a100:
          nodeLabels: {nvidia.com/gpu.product: NVIDIA-A100-SXM4-80GB} # (2)!
          tolerations: [{key: nvidia.com/gpu, operator: Exists, effect: NoSchedule}]
      clusterQueues:
        team-a:
          flavors: # (3)!
            - {name: default-flavor, quota: {cpu: 32, memory: 128Gi}}
            - {name: gpu-a100, quota: {nvidia.com/gpu: 8}}
      namespaces:
        team-a: {clusterQueue: team-a} # (4)!
```

1.  `{}` matches any node: CPU and memory that can come from anywhere.
2.  Admitted pods get this node selector and toleration, so jobs land on A100 nodes without setting either.
3.  For each resource, Kueue tries flavors in list order.
4.  Labels namespace `team-a` (creating it if needed) and adds LocalQueue `default` pointing at ClusterQueue `team-a`. Kueue adds `kueue.x-k8s.io/queue-name: default` itself to jobs created without one.

Set these keys under `stack.kueue.config`, not per template. The render fails on an unknown framework, a flavor or `clusterQueue` that isn't an enabled key, and two flavors in one queue sharing some resources but not all.

The element owns the instance, flavors, queues and LocalQueues (`mustonlyhave`), reverting hand edits; on namespaces it manages only the label. Every ClusterQueue is non-preemptive (OpenShift AI workbenches can't be suspended), `BestEffortFIFO` (oldest first, and a workload that doesn't fit doesn't block smaller ones) and open to any labelled namespace.

`queues-kueue-<cluster>` renders only while a map has an entry, and waits for `ready-kueue-<cluster>` (Kueue `Available`, not `Degraded`, `CertManagerAvailable`) because Kueue's webhooks run in the instance.

## Frameworks

`frameworks` lists the workload kinds Kueue intercepts. The default is OpenShift AI's list plus `BatchJob` for plain Jobs: `BatchJob`, `Pod`, `Deployment`, `StatefulSet`, `RayJob`, `RayCluster`, `PyTorchJob`, `TrainJob`, `SparkApplication`. A kind whose CRD isn't installed is ignored until it is. The list replaces whole across layers: copy the default and add to it.

!!! warning "LeaderWorkerSet and JobSet need their operator"
    With either in the list, Kueue reports `Degraded`, reason `MissingDependencies`, until that operator's instance exists. Add `LeaderWorkerSet` only with the [`lws`](lws.md) element on the same cluster. PolicyStack has no JobSet element.

## Removing a queue

Set `enabled: false` on the flavor, queue or namespace entry, wait until `queues-kueue-<cluster>` is Compliant, then delete the entry. Deleting it outright leaves the object on the cluster, unmanaged. On a namespace entry, `enabled: false` deletes LocalQueue `default` and sets `kueue.openshift.io/managed` and the legacy `kueue-managed` label to `"false"` (OpenShift AI treats either as on); it never deletes the namespace. Kueue keeps a ClusterQueue or ResourceFlavor until workloads using it finish.

## Version

Channel `stable-v1.5` is Kueue 1.5 (upstream 0.19), with gang scheduling on: a job whose pods aren't all ready within 30 minutes returns its quota. Pin a CSV as for any operator ([Operator versions](../guides/operators.md#pinning)). Disconnected: mirror `kueue-operator` from `redhat-operator-index`; the `imageset` subcommand adds it.

!!! danger "Minor upgrades are a reinstall"
    Each minor has its own channel with no upgrade path between them. Changing `operatorPolicies.kueue.subscription.channel` alone doesn't upgrade. To move a cluster:

    1. Change the channel in that cluster's layer.
    2. On the cluster, delete the Subscription and CSV and keep the operands (console: **Uninstall Operator** without **Delete all operand instances**):
       ```sh
       oc delete subscription kueue-operator -n openshift-kueue-operator
       oc delete csv -n openshift-kueue-operator -l operators.coreos.com/kueue-operator.openshift-kueue-operator
       ```
    3. `install-kueue-<cluster>` recreates the Subscription on the new channel. The instance and queues stay throughout.

## Turning it off

Turning the element off deletes its Policies and nothing else ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)). To remove Kueue, delete the instance before the operator: its admission webhooks fail closed, and without the operator nothing answers them, so the pods they cover can't be created.

```sh
oc delete kueue cluster
oc delete subscription kueue-operator -n openshift-kueue-operator
oc delete csv -n openshift-kueue-operator -l operators.coreos.com/kueue-operator.openshift-kueue-operator
```

## References

- [Red Hat build of Kueue](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/ai_workloads/red-hat-build-of-kueue), Red Hat
- [Kueue concepts](https://kueue.sigs.k8s.io/docs/concepts/), upstream
