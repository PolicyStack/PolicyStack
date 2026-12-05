# Leader Worker Set

The [`lws`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/lws) element installs the Leader Worker Set Operator and its one instance, `LeaderWorkerSetOperator` `cluster`. It adds the `LeaderWorkerSet` API: a group of pods, one leader and its workers, that starts, scales, updates and restarts as one unit. That is how a model too large for one node is served across several, each group holding one copy. You need it for OpenShift AI's Distributed Inference with llm-d, and for your own LeaderWorkerSets queued by [Kueue](kueue.md). It has no settings ([README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/lws/README.md)).

Red Hat supports operator 1.0 on OpenShift 4.18 and later.

## Turn it on

It needs the [`cert-manager`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/cert-manager) element on the same cluster: the controller's webhooks and metrics use its certificates, so `config-lws-<cluster>` waits for `install-cert-manager-<cluster>` and stays Pending without it.

```yaml
# values/clusters/gpu-west-1.yaml
stack:
  certManager:
    enabled: true
  lws:
    enabled: true
```

The operator then deploys `lws-controller-manager` and the `LeaderWorkerSet` CRD. `ready-lws-<cluster>` is NonCompliant until that Deployment is `Available` and the operator isn't `TargetConfigControllerDegraded`, since operator 1.0 marks itself `Available` before any pod runs.

## Version

Channel `stable-v1.0` is the only one for OpenShift 4.18 to 4.22. The status check matches display name `Leader Worker Set Operator` (bundle 1.0.1). In 4.21+ catalogs bundle 1.0.0 is named `Red Hat build of Leader Worker Set`, so a `versions` pin to 1.0.0 leaves `install-lws-status` NonCompliant. With Kueue, LeaderWorkerSet rolling updates replace one pod at a time, because OpenShift leaves the `MaxUnavailable` feature gate off.

Disconnected: mirror `leader-worker-set` from `redhat-operator-index`; the `imageset` subcommand adds it.

## Turning it off

Turning the element off deletes its Policies and nothing else ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)). Delete the LeaderWorkerSets that use it, then `oc delete leaderworkersetoperator cluster`, then the operator.

## References

- [Leader Worker Set Operator](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html/ai_workloads/leader-worker-set-operator), Red Hat
- [Deploying models by using Distributed Inference with llm-d](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/deploying_models/deploying_models#deploying-models-using-distributed-inference_rhoai-user), Red Hat
