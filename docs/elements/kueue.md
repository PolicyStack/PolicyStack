# Kueue

The [`kueue`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/kueue) element installs the Red Hat build of Kueue and manages its quotas from Git. Kueue sits in front of the scheduler: it holds a job until its queue has quota for all of the job's pods, then admits the job as a whole. That gives each team a fixed share of the cluster's GPUs and CPUs, and stops half-started distributed jobs from holding GPUs that nobody can use.

Kueue manages a workload only when three things line up:

| Object | Scope | What it does | Key |
|---|---|---|---|
| `ResourceFlavor` | Cluster | Names a kind of node, such as A100 nodes, by node labels and the tolerations admitted pods need | `resourceFlavors` |
| `ClusterQueue` | Cluster | Holds the quota: for each flavor, how much CPU, memory or GPU the queue can admit at once | `clusterQueues` |
| `LocalQueue` | Namespace | Points a namespace at a ClusterQueue. Workloads name it in the `kueue.x-k8s.io/queue-name` label | `namespaces.<ns>.clusterQueue` |

On top of that, Kueue only acts in namespaces labelled `kueue.openshift.io/managed=true`. Workloads elsewhere schedule as if Kueue weren't installed.

!!! info "Support"
    Red Hat supports the Red Hat build of Kueue on OpenShift 4.18 and later, including hosted control planes, but not on MicroShift.

## Before you turn it on

| Need | Without it |
|---|---|
| The [`cert-manager`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/cert-manager) element on the same cluster | `config-kueue-<cluster>` waits for `install-cert-manager-<cluster>` and stays Pending, so Kueue never starts. Turning on cert-manager also turns on its `ca` Policy, a cluster CA ClusterIssuer; set `stack.certManager.policies.ca.enabled: false` if the cluster only needs the operator |
| No other Kueue on the cluster: no upstream Kueue and no OpenShift AI 2.x with its embedded `kueue` component `Managed` | Two controllers fight over the same queues. Red Hat doesn't support both |

## Turn it on

```yaml
# values/clusters/gpu-west-1.yaml
stack:
  certManager:
    enabled: true
  kueue:
    enabled: true
```

That installs Kueue with no queues: nothing is queued until a namespace is labelled and has a LocalQueue. A working setup for one team on one GPU node pool:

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

1.  `{}` matches any node. Use it for CPU and memory that can come from anywhere.
2.  Admitted pods get this node selector and toleration, so a job lands on A100 nodes without setting either itself.
3.  Order matters: for each resource, Kueue tries the flavors in list order.
4.  Labels namespace `team-a` (creating it if needed) and adds LocalQueue `default` pointing at ClusterQueue `team-a`.

A job in `team-a` then only needs `kueue.x-k8s.io/queue-name: default`. Because the LocalQueue is named `default`, Kueue adds that label itself to jobs created without one.

| Key under `stack.kueue.config` | Default | Sets |
|---|---|---|
| `frameworks` | OpenShift AI's list plus `BatchJob` | Workload kinds Kueue manages ([Frameworks](#frameworks)) |
| `resourceFlavors` | `{}` | Flavor name: `{nodeLabels, tolerations}` |
| `clusterQueues` | `{}` | Queue name: `{flavors: [{name, quota}]}` |
| `namespaces` | `{}` | Namespace name: `{clusterQueue}` |

Set these keys in `stack.kueue.config`, not per template: every template reads them, and the render fails otherwise. The render also fails on anything Kueue would reject or that names a missing object:
- a framework Kueue doesn't know;
- a queue flavor that isn't an enabled `resourceFlavors` key;
- a `clusterQueue` that isn't an enabled `clusterQueues` key;
- two flavors in one queue that share some resources but not all.

## What it creates

| Policy | Templates | Creates |
|---|---|---|
| `install-kueue-<cluster>` | `install-kueue-ns`, `install-kueue`, `install-kueue-status` | Namespace `openshift-kueue-operator` with the cluster-monitoring label, and Subscription `kueue-operator` on channel `stable-v1.5` |
| `config-kueue-<cluster>` | `config-kueue-instance` | `Kueue` `cluster`, the cluster-wide instance |
| `ready-kueue-<cluster>` | `ready-kueue` | Nothing. NonCompliant until Kueue is `Available`, not `Degraded`, and `CertManagerAvailable` |
| `queues-kueue-<cluster>` | `queues-kueue-queues` | A `ResourceFlavor` and a `ClusterQueue` per enabled entry |
| | `queues-kueue-namespaces` | The Kueue label on each `namespaces` entry |
| | `queues-kueue-local-queues` | LocalQueue `default` in each namespace entry with a `clusterQueue` |
| | `queues-kueue-removed` | Deletes the object of each `enabled: false` entry |

`queues` renders only while a map has an entry, and waits for `ready` because Kueue's webhooks run in the instance. Each `queues` template renders only when it has an object.

The element owns the instance, flavors, queues and LocalQueues (`mustonlyhave`): a field removed from Git is removed on the cluster, and a hand edit is reverted. Namespaces are shared with everything else, so only the label is managed there.

Every ClusterQueue is the same apart from its quota:
- **No preemption.** OpenShift AI workbenches can't be suspended, so Red Hat requires a non-preemptive queue for them.
- **`BestEffortFIFO`.** Within a queue, workloads are admitted oldest first, and one that doesn't fit doesn't block the smaller ones behind it.
- **Labelled namespaces only.** The queue admits from any namespace with `kueue.openshift.io/managed=true`; which queue a namespace uses is set by its LocalQueue.

## Frameworks

`frameworks` lists the workload kinds Kueue intercepts. The default is the list OpenShift AI writes when it creates the instance itself, plus `BatchJob` for plain Kubernetes Jobs:

`BatchJob`, `Pod`, `Deployment`, `StatefulSet`, `RayJob`, `RayCluster`, `PyTorchJob`, `TrainJob`, `SparkApplication`

A kind whose CRD isn't installed is ignored until it is. Two kinds are different:

!!! warning "LeaderWorkerSet and JobSet need their operator"
    With `LeaderWorkerSet` or `JobSet` in the list, Kueue checks for the Leader Worker Set or JobSet Operator's instance and reports `Degraded`, reason `MissingDependencies`, without it. Add `LeaderWorkerSet` only with the [`lws`](lws.md) element on the same cluster. PolicyStack has no JobSet element.

`frameworks` is a list, so a layer replaces it whole: copy the default and add to it.

## Removing a queue

To delete a flavor, queue or a namespace's LocalQueue, set `enabled: false` on its entry, wait until `queues-kueue-<cluster>` is Compliant, then delete the entry. Deleting the entry outright leaves the object on the cluster, unmanaged.

`enabled: false` on a namespace entry deletes its LocalQueue `default` and sets `kueue.openshift.io/managed` and the legacy `kueue-managed` label to `"false"`: OpenShift AI treats either one as on. It never deletes the namespace, and skips it if it's already gone.

Kueue keeps a ClusterQueue or ResourceFlavor that admitted workloads still use until they finish.

## Version

Channel `stable-v1.5` is Kueue 1.5, upstream Kueue 0.19. Gang scheduling is on by default from 1.5: a job is admitted only when all its pods can start, and gives its quota back if they aren't all ready within 30 minutes.

!!! danger "Minor upgrades are a reinstall"
    Each Kueue minor has its own channel with no upgrade path between them, and Red Hat upgrades a minor by uninstalling the operator and installing the new one. Changing `operatorPolicies.kueue.subscription.channel` alone does not upgrade an installed operator. To move a cluster to a new minor:

    1. Change the channel in a layer for that cluster.
    2. On the cluster, delete the Subscription and CSV but keep the operands (in the console, **Uninstall Operator** without **Delete all operand instances**):
       ```sh
       oc delete subscription kueue-operator -n openshift-kueue-operator
       oc delete csv -n openshift-kueue-operator -l operators.coreos.com/kueue-operator.openshift-kueue-operator
       ```
    3. `install-kueue-<cluster>` recreates the Subscription on the new channel. The `Kueue` instance and the queues stay throughout.

Pin a CSV per layer as for any operator ([Operator versions](../guides/operators.md#pinning)).

## Disconnected

Mirror `kueue-operator` from `redhat-operator-index`; the `imageset` subcommand adds it from the render. The operand images are in the bundle's related images.

## Turning it off

Turning off the element deletes its Policies but nothing they created ([Removal and pruning](../concepts/removal.md#what-happens-on-the-managed-cluster)). To remove Kueue, delete the `Kueue` instance first. Its admission webhooks fail closed: remove the operator first and they stay behind with nothing to answer them, and the pods they cover can't be created.

```sh
oc delete kueue cluster
oc delete subscription kueue-operator -n openshift-kueue-operator
oc delete csv -n openshift-kueue-operator -l operators.coreos.com/kueue-operator.openshift-kueue-operator
```

## References

- [Red Hat build of Kueue](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/ai_workloads/red-hat-build-of-kueue), Red Hat
- [Kueue concepts](https://kueue.sigs.k8s.io/docs/concepts/), upstream
