# Operator versions

Pin, upgrade, stop managing and uninstall the OLM operators elements install, and hand the hub's own ACM and GitOps operators to PolicyStack. The examples use the `metallb` element.

## How an element installs an operator

OLM installs an operator through a **Subscription** (a package and channel from a catalog), which produces an **InstallPlan** (a proposal to install or upgrade to a **CSV**, one version of the operator, such as `metallb-operator.v4.20.0-<build>`) that runs once approved. An **OperatorGroup** tells OLM which namespaces the operator watches.

An element declares each operator under `stack.<element>.operatorPolicies.<key>`, listed under **Operators** in its README ([example](https://github.com/PolicyStack/PolicyStack/blob/main/stack/metallb/README.md#operators)). Each entry renders three templates in Policy `install`: `install-<key>-ns` (the Namespace), OperatorPolicy `install-<key>` and the `install-<key>-status` check ([The install Policy](../concepts/elements.md#the-install-policy)). The OperatorPolicy owns the Subscription's approval mode:

- Enforced with `upgradeApproval: Automatic` (the default) and empty `versions` (how every element ships), it sets `installPlanApproval: Automatic`: OLM installs every new CSV the channel offers, on every cluster, whatever the cluster's fleet `revision`.
- Enforced in every other case, it sets `Manual` and approves InstallPlans itself, only for CSVs it allows.
- Under inform it leaves the approval mode as it is.

## Choosing a behavior

Set these on `stack.<element>.operatorPolicies.<key>` in a values layer:

| Goal | Set | Result when enforced |
|---|---|---|
| Follow the channel | Nothing (default) | OLM installs every upgrade the channel offers. |
| Pin | `versions` and `subscription.startingCSV` ([Pinning](#pinning)) | Approves only a CSV in `versions` or `startingCSV`. |
| Unpin | `versions: []` and `subscription.startingCSV: ""` in a later layer, or delete the pin | Follows the channel again. `versions: []` alone leaves `startingCSV`, so a new cluster installs that old CSV first. |
| Install once | `upgradeApproval: None` | Approves the first install only, never an upgrade. |
| Change channel | `subscription.channel` ([Changing channel](#changing-channel)) | The Subscription moves to the new channel. |
| Stop managing | `enabled: false` ([Stopping and uninstalling](#stopping-and-uninstalling)) | The operator stays installed, unmanaged. |
| Uninstall | `complianceType: mustnothave` ([Stopping and uninstalling](#stopping-and-uninstalling)) | Deletes the Subscription, the CSV and an unused OperatorGroup. |

- `subscription.installPlanApproval` fails the render with a schema error. `upgradeApproval: Manual` renders, but CI fails it ([POLICY080](../reference/rules.md)) and the Policy reports a validation error: a manual policy is a `versions` pin or `None`.
- `versions` holds exact CSV names, no wildcards.
- Under `inform`, including a [dry run](rollout.md#dry-run), nothing is approved or created: a new cluster gets no operator and reports NonCompliant, and a non-empty `versions` flags an installed CSV missing from it. An installed operator whose Subscription is `Automatic` keeps upgrading, because OLM approves those InstallPlans itself.

## Pinning

`operatorPolicies` is a map, so a layer sets only the fields it changes ([Merge rules](../concepts/values.md#merge-rules)):

```yaml
# values/environments/prod.yaml
stack:
  metallb:
    operatorPolicies:
      metallb: # (1)!
        versions:
          - metallb-operator.v4.20.0-<build> # (2)!
        subscription:
          startingCSV: metallb-operator.v4.20.0-<build> # (3)!
```

1.  The key the element defines. Add operators in the element, not in a layer. An unknown key, such as the typo `metalb`, fails the render with `operatorPolicies.metalb has no subscription.name - a values layer may set an operator the element does not define`. If the entry also sets `subscription.name`, it renders as a new operator instead. CI warns on both at the layer line ([POLICY035](../reference/rules.md)).
2.  The CSV the clusters run: `oc get csv -n metallb-system` on a managed cluster.
3.  A new Subscription starts at the channel head. If that isn't in `versions`, its InstallPlan is never approved and the operator never installs. `startingCSV` makes OLM install the pinned CSV instead; omit it only when the pin is the channel head.

!!! warning "A pin in a shared layer applies to every cluster reading it"
    A cluster running a CSV not in `versions` goes NonCompliant (`ClusterServiceVersion (<csv>) is not an approved version`) and its next upgrade is held. List every CSV those clusters run, or pin per cluster.

## Bumping

A pinned operator with an upgrade available stays Compliant; the held upgrade shows only in the compliance message, as `an InstallPlan to update to [<csv>] is available for approval`.

1.  Find the held CSV:

    ```sh
    # on the hub: the replicated install Policy of the element
    oc describe policies.policy.open-cluster-management.io -n prod-east-1 pstack.install-metallb-prod-east-1
    # on the managed cluster: the OperatorPolicy, in the namespace named after the cluster
    oc get operatorpolicy install-metallb -n prod-east-1 \
      -o jsonpath='{.status.conditions[?(@.type=="InstallPlanCompliant")].message}'
    ```

2.  Add that CSV, not a later one, next to the old one; leave `startingCSV` alone. Promote it ([Promoting and rolling back](rollout.md#promoting-and-rolling-back)).
3.  Once every cluster reading the layer runs the new CSV, drop the old one, set `startingCSV` to the new one, and promote again.

!!! warning "Two-step bumps only"
    Dropping the old CSV in the same change as adding the new one makes every cluster still on it NonCompliant until it upgrades, and forever if the new CSV isn't its next step. Bumps don't roll back: OLM can't downgrade, so removing the new CSV after clusters upgraded leaves them NonCompliant.

??? info "Why only the next CSV can be approved"
    OLM offers only the next step in the channel's upgrade graph from the running CSV, not the channel head; the OperatorPolicy only approves or holds it. Listing a later CSV holds the upgrade forever, and reaching a target can take several bumps. One InstallPlan can carry the CSVs of several operators in the same namespace: on a `versions` pin the message then ends with `but approval for [<csv>] is required`, listing each CSV no OperatorPolicy in that namespace allows yet.

    ```sh
    # each channel of a package and its newest CSV
    oc get packagemanifest <package> -n openshift-marketplace \
      -o jsonpath='{range .status.channels[*]}{.name}: {.currentCSV}{"\n"}{end}'
    ```

## Changing channel

Set `subscription.channel` in a layer. An unpinned operator upgrades as soon as the new channel reaches the cluster; with a pin, add the CSV it offers as in [Bumping](#bumping). Move one minor at a time: the upgrade graph links a CSV only to the versions it replaces, so skipping a channel can leave no path from the running CSV.

```yaml
stack:
  lvm:
    operatorPolicies:
      lvms:
        subscription:
          channel: stable-4.21 # was stable-4.20
```

ACM upgrades only from the previous minor. To go from `release-2.15` to `release-2.17` after [handover](#hand-the-operators-to-policystack), set `stack.acm.operatorPolicies.acm.subscription.channel: release-2.16` in the hub's own layer ([Hub file](../reference/fleet.md#hub-file)), wait until `oc get csv -n open-cluster-management` shows the 2.16 CSV `Succeeded`, then set `release-2.17` or take the `acm` update.

## Stopping and uninstalling

`enabled: false` stops managing the operator. It stays installed, and its Subscription keeps the approval mode last set: a pinned or `None` operator stays `Manual` and never upgrades unless someone approves by hand; an unpinned one stays `Automatic` and keeps upgrading unwatched. To manage it again, set `enabled: true` in a later layer or remove the `false` ([What renders](../concepts/elements.md#what-renders)).

`complianceType: mustnothave` uninstalls it through the OperatorPolicy's `removalBehavior`. The Namespace template isn't rendered, so other operators in a shared namespace are untouched, and `install-<key>-status` reads NonCompliant until the CSV is gone.

| `removalBehavior` key | Default | Other value |
|---|---|---|
| `operatorGroups` | `DeleteIfUnused` | `Keep` |
| `subscriptions` | `Delete` | `Keep` |
| `clusterServiceVersions` | `Delete` | `Keep` |
| `customResourceDefinitions` | `Keep` | `Delete`, which also deletes every resource of those CRDs cluster-wide |

!!! warning "Operands stay"
    Uninstalling leaves what the operator manages: the MetalLB instance, IPAddressPools and other custom resources stay, with no controller to clean them up. Templates that wait on the operator can't prune them: CI rejects `pruneObjectBehavior` on a template with a dependency ([POLICY033](../reference/rules.md)).

To uninstall cleanly, remove the operands while the operator still runs to process their finalizers:

1.  PR: turn off the templates that create operands, so nothing recreates them. Their objects stay.

    ```yaml
    # values/clusters/prod-east-1.yaml
    stack:
      metallb:
        policies:
          config:
            templates:
              metallb-instance:
                enabled: false # (1)!
          addressing:
            enabled: false # (2)!
    ```

    1.  The only template of Policy `config`, which waits on `metallb`. `policies.config.enabled: false` does the same.
    2.  `addressing` depends on Policy `config`. The render doesn't check Policy dependencies, so left on it would sit Pending on a Policy that no longer exists. Turn off every Policy that depends on one you remove. `addressing` ships off; this matters only where a layer turned it on.

2.  On the cluster, delete the operands: `oc delete metallb,ipaddresspools,l2advertisements,bgpadvertisements,bgppeers -n metallb-system --all`.
3.  PR: in the same layer, set `stack.metallb.operatorPolicies.metallb.complianceType: mustnothave`.

Keep both changes in one layer. The render checks each cluster's merged values and fails while an enabled template still waits on a disabled or uninstalled operator:

```text
waitForOperator "metallb" on policy "config" matches no enabled entry in operatorPolicies
waitForOperator "metallb" on policy "config" names an operator with complianceType mustnothave, which is being uninstalled
```

## Hand the operators to PolicyStack

Optional. Until handover, the hub's ACM and GitOps keep the Subscriptions [Install the operators](../start/install.md#install-the-operators) created from the elements' defaults (channels `release-2.17` and `latest`), with automatic approval and no Helm release: they upgrade on their own within their channels, and PolicyStack can't pin them. Handover enables the `acm` and `gitops` elements on the hub. Their `install` Policies then enforce the Subscriptions and OperatorGroups (channel, approved versions, upgrades), and the `acm` element's `hub` Policy enforces the MultiClusterHub. From then on, everything on this page applies to them.

Wait until the hub's other Applications have stayed Synced and Healthy through a few changes. This ACM and this Argo CD deliver PolicyStack, so a bad value in these two elements can break the path that would deliver the fix.

### Existing hub: check compatibility

The OperatorPolicy finds its Subscription by namespace and by the package's name. An element adopts an operator only when the namespace, OperatorGroup name and Subscription name match; a namespace or Subscription name mismatch makes it create a second Subscription.

1.  List the Subscriptions, OperatorGroups and MultiClusterHub:

    ```sh
    oc get subscriptions.operators.coreos.com -A \
      -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name,PACKAGE:.spec.name,CHANNEL:.spec.channel \
      | grep -E 'advanced-cluster-management|openshift-gitops-operator'
    oc get operatorgroups -n <NS>   # <NS> from the first command
    oc get mch -A
    ```

2.  Compare with what each element expects:

    | Element | Namespace | OperatorGroup | Subscription |
    |---|---|---|---|
    | `acm` | `open-cluster-management` | `open-cluster-management` | `advanced-cluster-management` |
    | `gitops` | `openshift-gitops-operator` | `openshift-gitops-operator` | `openshift-gitops-operator` |

3.  Fix each mismatch in `values/clusters/<hub>.yaml`. Short keys are under `stack.<element>.operatorPolicies.<element>`, for example `stack.acm.operatorPolicies.acm.subscription.channel`.

    | Mismatch | Fix |
    |---|---|
    | NAME differs from PACKAGE | Leave that element off: it would create a second Subscription for the package. |
    | NS differs, such as GitOps in `openshift-operators` | Set `namespace` and `operatorGroup.name` to match, or leave the element off. Otherwise the Policy creates a second Subscription and OperatorGroup, which OLM refuses, and stays NonCompliant. |
    | Console-created OperatorGroup, `<ns>-xxxxx` | Set `operatorGroup.name` to it. |
    | Older channel | Set `subscription.channel` to it, then move one minor at a time. |
    | MultiClusterHub not `multiclusterhub` in `open-cluster-management` | Leave `acm` off: the `hub` Policy manages only that name. |
    | MultiClusterHub on `Basic` | Set `stack.acm.config.availabilityConfig: Basic`, or handover switches it to `High`. |

    ```yaml
    # values/clusters/<hub>.yaml: GitOps in openshift-operators
    stack:
      gitops:
        operatorPolicies:
          gitops:
            namespace: openshift-operators
            operatorGroup:
              name: global-operators
    ```

### Enable the elements

Enable both in `values/clusters/<hub>.yaml`, the hub's own layer ([Hub file](../reference/fleet.md#hub-file)). Merge `enabled` into the existing `stack.acm` and `stack.gitops` maps, never a second `stack:`, `acm:` or `gitops:`: Helm keeps only the last of two equal keys, so the `gitops` `instance`/`link` guard and any compatibility fixes already there would be lost ([POLICY054](../reference/rules.md) warns). A single-node hub with a console-created OperatorGroup ends up with:

```yaml
# values/clusters/<hub>.yaml
stack:
  acm:
    enabled: true
    config:
      availabilityConfig: Basic
  gitops:
    enabled: true
    operatorPolicies:
      gitops:
        operatorGroup:
          name: openshift-gitops-operator-og
    policies:
      instance:
        enabled: false # (1)!
      link:
        enabled: false # (2)!
```

1.  Manages the Argo CD instance that delivers PolicyStack ([gitops README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/gitops/README.md)). Never let PolicyStack reconcile it: a bad value there breaks the path that fixes it. If the hub's file lacks this guard, add it in the same PR.
2.  The console link to that instance. It depends on `instance`, so left on it would stay Pending.

!!! warning "Don't rerun Install the operators after handover"
    `oc apply` writes the channel and automatic approval from whatever values you pass. The `install` Policy changes them back, but in between OLM can follow the wrong channel or approve an upgrade past a pin.

Verify:

```sh
oc get policies.policy.open-cluster-management.io -n local-cluster | grep -E 'acm|gitops'
# pstack.hub-acm-<hub>          enforce   Compliant
# pstack.install-acm-<hub>      enforce   Compliant
# pstack.install-gitops-<hub>   enforce   Compliant
oc get csv -n open-cluster-management   # the same CSV as before, not a reinstall
```

All three turn Compliant within a few minutes. NonCompliant on `install` means a name in the compatibility table doesn't match: read the template's message ([Check compliance](../start/first-cluster.md#check-compliance)) and fix the override.
