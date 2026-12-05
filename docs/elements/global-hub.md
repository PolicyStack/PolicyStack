# Global Hub

The [`global-hub`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/global-hub) element installs Red Hat's Multicluster Global Hub operator on one ACM hub, the **global hub**, and creates its `MulticlusterGlobalHub` `multiclusterglobalhub`. From it the operator deploys the Global Hub manager, Grafana, and its own Kafka (AMQ Streams) and PostgreSQL. The element doesn't import managed hubs: what Global Hub does and how importing changes which hub renders what is in the [Global Hub guide](../guides/global-hub.md). Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/global-hub/README.md).

## Before you turn it on

| Need | Without it |
|---|---|
| ACM running on the hub | Nothing to attach to |
| A default StorageClass, or `config.storageClass` | Kafka and PostgreSQL volumes stay `Pending` |
| ACM observability (`stack.acm.policies.observability`) Compliant first, if you want it | Red Hat: a `MultiClusterObservability` enabled after Global Hub ignores later changes |

!!! warning "FIPS hubs"
    Known issue [ACM-12592](https://issues.redhat.com/browse/ACM-12592): on FIPS the AMQ Streams operator restarts out of memory. Red Hat's workaround raises its memory limit, but the Global Hub operator rewrites the AMQ Streams Subscription on every reconcile, so the limit doesn't hold. Check the Global Hub release notes before enabling it on a FIPS hub.

## Turn it on

In the global hub's own layer only ([Hub file](../reference/fleet.md#hub-file)):

```yaml
# values/clusters/gh.yaml
stack:
  globalHub:
    enabled: true
    config:
      availabilityConfig: Basic # (1)!
      retention: 18m # (2)!
      storageClass: "" # (3)!
```

1.  `High` (default) runs two manager and Grafana replicas and three Kafka brokers; `Basic` one of each, for labs. Kafka keeps the broker count it was created with, so choose before the first enable. Anything else, `basic` included, fails the render: the CRD accepts any string, but the operator matches case-sensitively and `basic` would mix the two modes.
2.  PostgreSQL history in years then months (`6m`, `1y6m`); `m` is months. Red Hat recommends at least one month. Any other form fails the render; the operator would reject it only at runtime.
3.  Empty uses the cluster default. Set it before the first enable and never change it: volume templates are immutable, so the PostgreSQL update is rejected and `ready` stays NonCompliant until you set the old value back.

The template uses `musthave`: unlisted fields keep CRD defaults (`enableMetrics` and `installAgentOnLocal` are `true`), and clearing `storageClass` leaves the old value.

!!! warning "One instance per cluster"
    With a second `MulticlusterGlobalHub`, from the console say, the operator stops managing both and logs that only at debug level.

## Version

Channel `release-1.8` (Global Hub 1.8) supports global and managed hubs on ACM 2.15 to 2.17, covering PolicyStack's ACM 2.16 floor and the `acm` element's `release-2.17`; 1.7 supports 2.14 to 2.16. Approval is `Automatic`, so the hub follows 1.8 z-streams past the 1.8.2 security minimum ([Global Hub](../guides/global-hub.md#what-global-hub-does)). Before moving ACM past 2.17, check Red Hat's docs and set `operatorPolicies.global-hub.subscription.channel` in the same layer.

!!! danger "Don't pin this operator"
    Leave `versions` empty and `upgradeApproval` at `Automatic`. Either one sets the Subscription to manual approval ([Pinning](../guides/operators.md#pinning)), and OLM then makes every InstallPlan in `multicluster-global-hub` manual, including the one for the AMQ Streams Subscription the operator creates, which nothing approves. Kafka never installs on a new hub, and on a running hub any InstallPlan carrying an AMQ Streams CSV is held.

!!! warning "After a Global Hub upgrade"
    - Red Hat says to re-add `global-hub.open-cluster-management.io/deploy-mode=default` to every default-mode managed hub. That label decides which fleet file the global hub renders the managed hub from ([The label picks the fleet file](../guides/global-hub.md#import-a-managed-hub)). Check with `oc get managedcluster -L global-hub.open-cluster-management.io/deploy-mode`.
    - Before changing the channel, `oc delete mcm -A --all`, or the upgrade can fail CRD validation with `[].spec.from: Required value`.

## Ready

`ready-global-hub` matches `status.phase: Running`, set once the manager, PostgreSQL and Kafka are available, and Grafana once ACM is ready. A component that never becomes available leaves the phase at `Progressing`, never `Error`, so this check is where a broken install shows:

```sh
oc get mgh multiclusterglobalhub -n multicluster-global-hub -o jsonpath='{.status.components}' # (1)!
oc get pods,pvc -n multicluster-global-hub
oc get route multicluster-global-hub-grafana -n multicluster-global-hub # (2)!
```

1.  One entry per component, each with a `reason` and `message`.
2.  The Grafana dashboards, once `ready` is Compliant.

## Disconnected

The operator installs AMQ Streams through a Subscription it creates and overwrites (package `amq-streams`, channel `amq-streams-3.1.x`). When `global.catalogSources` maps `redhat-operators` ([Site layer](../guides/disconnected.md#site-layer)), the element points that Subscription at the same catalog. The `imageset` subcommand sees only the Global Hub operator, so add `--package amq-streams:amq-streams-3.1.x` to the run covering every cluster the mirror serves ([What to mirror](../guides/disconnected.md#what-to-mirror)).

## Turning it off

Turning the element off deletes its Policies and nothing else ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)). Red Hat documents no uninstall. Deleting the `MulticlusterGlobalHub` removes Kafka, its volumes and the AMQ Streams operator; uninstall the Global Hub operator only after the object is gone. The PostgreSQL volume with the history stays until you delete it.
