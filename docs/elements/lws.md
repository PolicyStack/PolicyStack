# Leader Worker Set

The [`lws`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/lws) element installs the Leader Worker Set Operator. It adds the `LeaderWorkerSet` API: a group of pods, one leader and its workers, that starts, scales, updates and restarts as one unit. That is how a model too large for one node is served across several, with each group holding one copy of the model.

You need it for:
- OpenShift AI's Distributed Inference with llm-d, which Red Hat lists as requiring it;
- your own LeaderWorkerSets, queued by [Kueue](kueue.md) when its `frameworks` list `LeaderWorkerSet`.

There are no settings: the element installs the operator and creates its one instance.

!!! info "Support"
    Red Hat supports the Leader Worker Set Operator 1.0 on OpenShift 4.18 and later.

## Before you turn it on

| Need | Without it |
|---|---|
| The [`cert-manager`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/cert-manager) element on the same cluster | `config-lws-<cluster>` waits for `install-cert-manager-<cluster>` and stays Pending. Red Hat requires cert-manager first: the controller's webhooks and metrics use its certificates |

## Turn it on

```yaml
# values/clusters/gpu-west-1.yaml
stack:
  certManager:
    enabled: true
  lws:
    enabled: true
```

## What it creates

| Policy | Templates | Creates |
|---|---|---|
| `install-lws-<cluster>` | `install-lws-ns`, `install-lws`, `install-lws-status` | Namespace `openshift-lws-operator`, an OperatorGroup that targets only that namespace (the operator has no all-namespaces mode), and Subscription `leader-worker-set` on channel `stable-v1.0` |
| `config-lws-<cluster>` | `config-lws-instance` | `LeaderWorkerSetOperator` `cluster`, the instance Red Hat's procedure creates from the console. The operator then deploys `lws-controller-manager` and the `LeaderWorkerSet` CRD |
| `ready-lws-<cluster>` | `ready-lws` | Nothing. NonCompliant until Deployment `lws-controller-manager` is `Available` and the operator isn't `TargetConfigControllerDegraded` |

Operator 1.0 marks its instance `Available` as soon as it creates the Deployment, before any pod runs, so `ready` checks the Deployment itself.

## Version

Channel `stable-v1.0` is the only one in the catalog for OpenShift 4.18 to 4.22. The status check matches display name `Leader Worker Set Operator`, which bundle 1.0.1 carries. In the 4.21 and later catalogs, bundle 1.0.0 is named `Red Hat build of Leader Worker Set`, so a `versions` pin to 1.0.0 leaves `install-lws-status` NonCompliant.

Red Hat notes that with Kueue, LeaderWorkerSet rolling updates replace one pod at a time, because OpenShift leaves the `MaxUnavailable` feature gate off.

## Disconnected

Mirror `leader-worker-set` from `redhat-operator-index`; the `imageset` subcommand adds it from the render.

## Turning it off

Turning off the element deletes its Policies but nothing they created ([Removal and pruning](../concepts/removal.md#what-happens-on-the-managed-cluster)). Delete the LeaderWorkerSets that use it, then `oc delete leaderworkersetoperator cluster`, then the operator.

## References

- [Leader Worker Set Operator](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/ai_workloads/leader-worker-set-operator), Red Hat
- [Deploying models by using Distributed Inference with llm-d](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/deploying_models/deploying_models#deploying-models-using-distributed-inference_rhoai-user), Red Hat
