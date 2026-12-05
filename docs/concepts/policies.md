# Placement and naming

For each cluster, every enabled element renders its Policies, one Placement and one PlacementBinding into `pstack` on the hub. The Placement and PlacementBinding are named `<element>-<cluster>`, like the Application. A Placement picks clusters and a PlacementBinding attaches Policies to it ([ACM policies in brief](acm.md)). Here every Placement picks exactly one cluster.

## Placement

The `policystack` ApplicationSet knows each Application's cluster, so it injects a `selector` into the Application's `valuesObject` (inline Helm values that outrank every values file). policy-library turns it into the Placement predicate `name In (<cluster>)`; ACM sets the `name` label on every ManagedCluster to its own name.

=== "Injected"

    ```yaml
    # Application metallb-nonprod-west-1, spec.source.helm
    valuesObject:
      selector:
        matchExpressions:
          name: {key: name, operator: In, values: ["nonprod-west-1"]}
    ```

=== "Rendered"

    ```yaml
    apiVersion: cluster.open-cluster-management.io/v1beta1
    kind: Placement
    metadata:
      name: metallb-nonprod-west-1
      namespace: pstack
    spec:
      predicates:
      - requiredClusterSelector:
          labelSelector:
            matchExpressions:
            - key: name
              operator: In
              values:
              - nonprod-west-1
      tolerations: # (1)!
      - key: cluster.open-cluster-management.io/unreachable
        operator: Exists
      - key: cluster.open-cluster-management.io/unavailable
        operator: Exists
    ---
    apiVersion: policy.open-cluster-management.io/v1
    kind: PlacementBinding
    metadata:
      name: metallb-nonprod-west-1
      namespace: pstack
    placementRef:
      name: metallb-nonprod-west-1
      kind: Placement
      apiGroup: cluster.open-cluster-management.io
    subjects: # (2)!
    - apiGroup: policy.open-cluster-management.io
      kind: Policy
      name: config-metallb-nonprod-west-1
    # ...one entry per Policy: addressing-, install-metallb-nonprod-west-1
    ```

    1.  Added unless a layer sets `placement.tolerations` ([Tolerations](#tolerations)).
    2.  Every Policy this Application renders. An element that renders no Policy gets no PlacementBinding.

Each Application renders from one cluster's values at that cluster's revision, so its Policies carry that cluster's settings and must reach no other cluster. Group clusters with [values layers](values.md), never with Placement labels.

On the hub, the selector holds the hub's ManagedCluster name, usually `local-cluster`, while the names use `hubName`: Placement `metallb-acm-dc1` selects `name In (local-cluster)` ([The hub](architecture.md#the-hub)). `selector` belongs to the ApplicationSet; CI rejects a values file that sets it.

??? example "Render one cluster's Placement by hand"

    Check out the revision the cluster's fleet file pins, then pass its layers in fleet-file order. Without the three `--set` lines the render fails with `nil pointer evaluating interface {}.matchExpressions`, because only the ApplicationSet supplies `selector`.

    ```sh
    helm dependency update stack/metallb # (1)!
    helm template metallb-nonprod-west-1 stack/metallb \
      -f values.yaml \
      -f values/environments/nonprod.yaml \
      -f values/datacenters/dc2.yaml \
      -f values/clusters/nonprod-west-1.yaml \
      --set selector.matchExpressions.name.key=name \
      --set selector.matchExpressions.name.operator=In \
      --set 'selector.matchExpressions.name.values={nonprod-west-1}'
    ```

    1.  Packages `lib/policy-library` into the gitignored `charts/`. Re-run it after a change to `lib/`.

    The validator's [preview](../develop/validation.md#preview) supplies `operator: Exists` instead, so its Placement selects every cluster on purpose.

### Tolerations

The default tolerations keep a cluster's Policies bound while ACM taints it `unreachable` (stopped reporting) or `unavailable`, so an outage changes nothing. Without them the Placement drops the cluster, ACM removes its Policies, and on reconnect the cluster deletes them locally before they come back. Templates with `pruneObjectBehavior` then delete their objects and recreate them ([Removal and pruning](removal.md#what-happens-on-the-managed-cluster)); without prune, the cluster only drops out of the compliance view while offline.

!!! warning
    `placement.tolerations: []` in any layer removes them, and nothing validates it. Keep them.

### Cluster sets

A Placement only selects clusters from ManagedClusterSets bound to its namespace. The [install chart](../reference/install.md) creates ManagedClusterSetBinding `global` in `pstack`, binding ACM's built-in set of every ManagedCluster, and Argo CD never deletes it (`Delete=false`).

!!! danger "Without the binding, nothing reaches any cluster"
    Every Placement selects nothing while Argo CD still shows every Application Synced. Each Placement's `PlacementSatisfied` condition is False with reason `NoManagedClusterSetBindings`. Check with `oc get managedclustersetbinding global -n pstack`; Application `policystack` recreates it (self-heal).

### Overriding the Placement

A top-level `placement:` key in a layer merges into the generated spec of every element's Placement for every cluster reading that layer ([policy-library Placement](https://github.com/PolicyStack/PolicyStack/blob/main/lib/policy-library/README.md#placement)). CI checks the result against the Placement CRD, but not what it selects, so a wrong selector shows up only on the hub.

| Key | Effect |
|---|---|
| `claimSelector`, `celSelector` | ANDed into the generated predicate, so they can only narrow it to this cluster or to nothing: a guard such as "only on AWS clusters". |
| `predicates` | Extra predicates that ACM ORs with the generated one. CI fails it (below). |
| `tolerations` | Replaces the defaults. |
| Any other `Placement.spec` field | Passed through. `numberOfClusters` or `spreadPolicy` change nothing with one cluster. |

```yaml
# values/platforms/aws.yaml: place Policies only on clusters that really are AWS
placement:
  claimSelector:
    matchExpressions:
    - {key: platform.open-cluster-management.io, operator: In, values: [AWS]}
```

A guard that excludes the cluster stops its Policies reaching it, which is a [removal](removal.md).

!!! danger "`placement.predicates` sends one cluster's Policies to other clusters"
    `predicates: [{requiredClusterSelector: {labelSelector: {matchLabels: {environment: prod}}}}]` in `environments/prod.yaml` gives every Placement `name In (<its cluster>)` OR `environment=prod`. Each prod cluster then receives every other prod cluster's Policies, built from their values. Same-named templates are rejected (`Template name must be unique`); the rest apply, so an unreviewed change on one cluster's branch can reach a cluster pinned to a tag. CI fails the key on the branch and at the commit a promotion pins ([Validator rules](../reference/rules.md)), but policy-library still renders it, so only branches whose PRs require `ci` are protected.

### Lifecycle

`lifecycle-<cluster>` Policies build a cluster by creating objects on the hub, so their Placement selects the hub named by the fleet file's `hub:`, not the cluster being built. `policystack-lifecycle` injects that selector ([Cluster lifecycle](lifecycle.md)).

## Where Policies live

Every Policy, Placement and PlacementBinding is created in `pstack`, the `policyNamespace` in the root [`values.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/values.yaml). The install chart creates the namespace and never deletes it. ACM copies each Policy to the cluster its Placement selects:

| Copy | Cluster | Namespace | Name | Look with |
|---|---|---|---|---|
| Root Policy, from Git | Hub | `pstack` | `<policy>-<element>-<cluster>` | `oc get policies.policy.open-cluster-management.io -n pstack` |
| Replicated Policy | Hub | `<cluster>`, `local-cluster` for the hub | `pstack.<policy>-<element>-<cluster>` | `oc get policies.policy.open-cluster-management.io -n <cluster>` |
| Policy and its templates | Managed cluster | `<cluster>`, `local-cluster` on the hub | ConfigurationPolicy `<policy>-<template>`, OperatorPolicy `install-<key>` | `oc get configurationpolicies,operatorpolicies -n <cluster>` |

Leave `policyNamespace` at `pstack`. Changing it renames every Policy, which deletes and recreates all of them, and shifts the name budget below. `install/values.yaml` must hold the same value, because the install chart creates and binds that namespace; CI fails when the two differ.

## Naming limits

ACM names the replicated copy `<policyNamespace>.<policy>-<element>-<cluster>`. Its admission webhook rejects a root Policy whose namespace and name exceed 62 characters together, so the sync fails with `the combined length of the policy namespace and name cannot exceed 62 characters` and the Policy is never created. A ManagedCluster can't be renamed: a cluster name that is too long means re-importing it.

```text
pstack.addressing-metallb-nonprod-west-1     (40 characters)
│      │          │       └ cluster: you choose it
│      │          └ element: fixed by the element
│      └ policy: fixed by the element
└ policyNamespace (7 with the dot, leaves 56)
```

!!! warning "Keep cluster names and `hubName` to 30 characters"
    You control only the last part. `hubName` counts because it takes the cluster's place on the hub. The longest shipped policy and element pair, `pstack.ingress-cert-cert-manager-`, is 33 characters, which leaves 30. Element authors keep to that budget: element name at most 17 characters, policy plus element at most 24 ([Naming](../develop/elements.md#naming)).

CI checks every element against a 30-character cluster name, and each fleet file against the elements it enables ([Fixtures](../develop/validation.md#fixtures)). Nothing rejects a long cluster name on its own, so a 35-character cluster passes until a PR enables a longer-named element.

### Template and lifecycle names

ConfigurationPolicy and OperatorPolicy names carry no cluster name, so cluster length doesn't affect them, but they are capped at 63 characters and must be unique across every Policy on a cluster. Policy names such as `config`, `install` and `ready` are shared by many elements, so authors pick distinctive template names (`metallb-instance`, not `instance`), and CI fails a clash between elements ([Rendered names](elements.md#rendered-names)).

`lifecycle/` is the exception: every built cluster's release lands on the hub, so it appends the cluster to template names (`present-credentials-<cluster>`). Its longest names fit a 38-character cluster, but a built cluster also gets element Applications once imported, so keep it to 30.
