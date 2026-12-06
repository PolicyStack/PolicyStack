# ACM policies in brief

PolicyStack renders Red Hat Advanced Cluster Management (ACM) governance objects into `pstack` on the hub. ACM copies each Policy to the cluster it targets, applies or checks it there, and reports compliance back. How an element's files become these objects is on [How an element is built](elements.md).

## The objects

| Object | Lives in | What it does |
|---|---|---|
| `Policy` | `pstack` on the hub | A wrapper holding policy templates, a `remediationAction`, optional `dependencies` and annotations. ACM delivers it; only its templates act. |
| Policy template | `spec.policy-templates` of a Policy | One unit of work: a ConfigurationPolicy or an OperatorPolicy. Not a separate object on the hub: read it in the Policy's YAML. |
| `ConfigurationPolicy` | Created on the managed cluster | Lists Kubernetes objects and how each must compare with the cluster ([ConfigurationPolicy](#configurationpolicy)). |
| `OperatorPolicy` | Created on the managed cluster | Installs and maintains one OLM operator ([OperatorPolicy](#operatorpolicy)). |
| `Placement` | `pstack` on the hub | Selects managed clusters from the ManagedClusterSets bound into its namespace ([Cluster sets](policies.md#cluster-sets)). PolicyStack renders one per element per cluster, selecting only that cluster. |
| `PlacementBinding` | `pstack` on the hub | Links Policies to a Placement. A Policy with no binding goes nowhere. |

## How a Policy reaches a cluster

1. Argo CD syncs the **root** Policy (the one from Git), its Placement and PlacementBinding into `pstack`, the `policyNamespace` the install chart creates ([Values](../reference/install.md#values)). The root Policy sums up compliance across its clusters.
2. For each cluster the Placement selects, ACM's propagator copies the Policy into the hub namespace named after the cluster (`local-cluster` for the hub) as `<namespace>.<name>`: `pstack.config-metallb-c1` in `c1` for the example below. This **replicated** Policy is where per-cluster compliance is read. [Hub templates](#hub-and-managed-cluster-templates) are resolved here, and the name is capped at 63 characters ([Naming limits](elements.md#naming-limits)).
3. On the managed cluster, `governance-policy-framework` copies the replicated Policy into the cluster-named namespace and creates each policy template there as a real object.
4. `config-policy-controller` compares each template with the live cluster, changes it under `enforce`, and writes compliance into the template's status. The framework sends that back to the replicated Policy, and the propagator rolls it up into the root.

| Copy | Cluster | Namespace | Name | Look with |
|---|---|---|---|---|
| Root Policy, from Git | Hub | `pstack` | `<policy>-<element>-<cluster>` | `oc get policies.policy.open-cluster-management.io -n pstack` |
| Replicated Policy | Hub | `<cluster>`, `local-cluster` for the hub | `pstack.<policy>-<element>-<cluster>` | `oc get policies.policy.open-cluster-management.io -n <cluster>` |
| Policy and its templates | Managed cluster | `<cluster>`, `local-cluster` on the hub | ConfigurationPolicy `<policy>-<template>`, OperatorPolicy `install-<key>` | `oc get configurationpolicies,operatorpolicies -n <cluster>` |

Use the full resource name `policies.policy.open-cluster-management.io`, because `policies` can resolve to another policy engine's kind. Template names carry no cluster ([Rendered names](elements.md#rendered-names)).

!!! warning "Template names are per cluster, not per Policy"
    Every template of every Policy on a cluster lands in the same namespace there, so two Policies can't ship a template with the same name. The second reports `Template name must be unique. Policy template with kind: ConfigurationPolicy name: <name> already exists in policy <policy>`. CI catches this before merge, within and across elements ([Validator rules](../reference/rules.md)).

The `config` Policy of the metallb element, as Argo CD syncs it for cluster `c1`:

```yaml title="Policy pstack/config-metallb-c1"
apiVersion: policy.open-cluster-management.io/v1
kind: Policy
metadata:
  name: config-metallb-c1
  namespace: pstack
  annotations: # (1)!
    policy.open-cluster-management.io/categories: "SC System and Communications Protection"
    policy.open-cluster-management.io/controls: "SC-7 Boundary Protection"
    policy.open-cluster-management.io/standards: "NIST SP 800-53"
spec:
  remediationAction: enforce # (2)!
  disabled: false # (3)!
  copyPolicyMetadata: false # (4)!
  dependencies: # (5)!
    - apiVersion: policy.open-cluster-management.io/v1
      kind: Policy
      name: install-metallb-c1
      namespace: pstack
      compliance: Compliant
  policy-templates:
    - extraDependencies: # (6)!
        - apiVersion: policy.open-cluster-management.io/v1
          kind: ConfigurationPolicy
          name: install-metallb-status
          compliance: Compliant
      ignorePending: true
      objectDefinition:
        apiVersion: policy.open-cluster-management.io/v1
        kind: ConfigurationPolicy
        metadata:
          name: config-metallb-instance
        spec:
          remediationAction: enforce
          severity: medium # (7)!
          object-templates:
            - complianceType: musthave # (8)!
              objectDefinition:
                apiVersion: metallb.io/v1beta1
                kind: MetalLB
                metadata:
                  name: metallb
                  namespace: metallb-system
```

1. Metadata only. The Governance dashboard groups Policies by `categories`, `controls` and `standards`, so claiming a control the Policy doesn't implement misreports compliance.
2. Overrides every template's action below ([inform, enforce and InformOnly](#inform-enforce-and-informonly)).
3. `true` stops delivery while the Policy stays on the hub. To remove a Policy, see [Removal and pruning](removal.md).
4. Keeps Argo CD's tracking labels off the replicated copies, so Argo CD never prunes them.
5. The whole Policy waits until `install-metallb-c1` is Compliant on this cluster ([Dependencies and ignorePending](#dependencies-and-ignorepending)).
6. This template also waits for the operator's install check.
7. `low`, `medium`, `high` or `critical`. Shown in the console next to violations; changes no behavior.
8. The MetalLB object must exist with these fields ([ConfigurationPolicy](#configurationpolicy)).

## ConfigurationPolicy

A ConfigurationPolicy lists objects under `object-templates`, each an `objectDefinition` written like a manifest plus a `complianceType`. Only listed fields are compared, except under `mustonlyhave`.

| `complianceType` | Compliant when | Under `enforce` |
|---|---|---|
| `musthave` (PolicyStack's default) | The object exists and every listed field matches. A listed list must contain the listed items and may hold more. | Creates the object or patches the listed fields. Everything else stays. |
| `mustonlyhave` | The object matches exactly: listed maps and lists hold nothing else, and it has no unlisted top-level field (`metadata` and `status` aside). | Creates the object, or replaces those fields and removes extras, including what another controller added, on every evaluation. |
| `mustnothave` | No object with that name exists. | Deletes it. |

For a live ConfigMap with `data: {a: "1", b: "2"}` and a template listing `data: {a: "1"}`: `musthave` is Compliant; `mustonlyhave` is NonCompliant and enforce removes `b`; `mustnothave` is NonCompliant and enforce deletes the ConfigMap.

Two shapes are checks only, whatever the action:

- **No `metadata.name` and no `objectSelector`**: matches any object of that kind (in that namespace) with the listed fields. `musthave` is Compliant if one matches, `mustnothave` if none do. ACM can't create or delete by an unknown name, so it evaluates these as `inform`. With `objectSelector`, each selected object is handled by name and `enforce` acts.
- **Fields under `status`** are compared but never written.

PolicyStack uses the first shape for each operator's `install-<key>-status` check, which other templates wait on ([The install Policy](elements.md#the-install-policy)).

`object-templates-raw` is the same list written as one string, so [managed-cluster templates](#hub-and-managed-cluster-templates) can decide how many objects there are; PolicyStack picks it from a converter's output shape ([Converter shapes](../develop/elements.md#converter-shapes)). What happens to objects when a ConfigurationPolicy goes away is on [Removal and pruning](removal.md#what-happens-on-the-managed-cluster).

## OperatorPolicy

An OperatorPolicy manages one OLM operator: it maintains the Subscription and OperatorGroup and approves the InstallPlans OLM proposes (an InstallPlan is OLM's proposal to install or upgrade to a ClusterServiceVersion, one operator version).

| Field | Effect |
|---|---|
| `complianceType` | `musthave` keeps the operator installed. `mustnothave` uninstalls it under enforce, per `removalBehavior`: by default the Subscription and CSV go, the OperatorGroup goes if nothing else uses it, CRDs stay. |
| `upgradeApproval` (required) | `None` approves the first install only; `Automatic` also approves upgrades. |
| `versions` | CSV names it may approve, for install and upgrades. Empty allows any. |

The OperatorPolicy owns approval: ACM rejects one whose `subscription` sets `installPlanApproval`, and the chart schema fails the render before that. Under `inform` it approves nothing, so a fresh cluster gets no operator and the Policy reports NonCompliant. Pinning, upgrades and uninstalling: [Operator versions](../guides/operators.md).

## inform, enforce and InformOnly

| Action | Set on | Effect |
|---|---|---|
| `inform` | Policy | Compares and reports. Never changes the cluster or approves an InstallPlan. On new config, every NonCompliant object is what `enforce` would change. |
| `enforce` | Policy | Creates, patches or deletes objects until they match, and approves InstallPlans. |
| `InformOnly` | One template | Keeps that template `inform` even when its Policy enforces. |

The Policy's `remediationAction` overrides every template inside it, except one set to `InformOnly`. Use `InformOnly` for checks that must never act: a readiness check, or a `mustnothave` that should report an object rather than delete it (the compliance element's findings templates; enforced, ACM would delete the scan results). CI fails a layer that clears a shipped `InformOnly` (sets it to null or `""`). Which action each Policy gets, and the fleet-wide dry run, is on [Inform or enforce](elements.md#inform-or-enforce).

!!! warning "Enforced means applied, not ready"
    An enforced ConfigurationPolicy turns Compliant once the API server accepts the create or patch, not when the operator behind the object has finished. An OperatorPolicy stays NonCompliant until the CSV reaches `Succeeded` and its deployments are available. To wait for readiness, use a separate inform check, as [Cluster lifecycle](lifecycle.md) does after each step.

## Compliance states

| State | Template | Policy |
|---|---|---|
| `Compliant` | The cluster matches. | Every template is Compliant. |
| `NonCompliant` | The cluster differs, a check failed, or the template couldn't be processed (message starts `template-error;`). | At least one template is NonCompliant. Wins over Pending. |
| `Pending` | A dependency is unmet, so the template isn't evaluated. | None NonCompliant, at least one Pending. |

An empty state means nothing has reported, for example because the cluster is unreachable. If the replicated Policy doesn't exist at all, the Placement selected no cluster: check `oc get placementdecisions -n pstack` and [Cluster sets](policies.md#cluster-sets).

Read the reason on the hub, from the replicated Policy:

```sh
oc get policies.policy.open-cluster-management.io -n c1  # (1)!
oc get policies.policy.open-cluster-management.io pstack.config-metallb-c1 -n c1 \
  -o jsonpath='{range .status.details[*]}{.templateMeta.name}{"\t"}{.compliant}{"\t"}{.history[0].message}{"\n"}{end}'  # (2)!
```

1.  One line per Policy on `c1`, with its action and state.
2.  One line per template: name, state, latest message.

On the managed cluster, `oc describe configurationpolicies,operatorpolicies -n c1` shows each template's related objects. The console shows the same under **Governance**.

??? note "Common messages"

    | Message | Means |
    |---|---|
    | `NonCompliant; violation - metallbs [metallb] not found in namespace metallb-system` | `musthave` under inform, object missing. |
    | `NonCompliant; violation - metallbs [metallb] in namespace metallb-system is missing, and cannot be created, reason: ...` | Enforce tried to create it and the API refused. |
    | `NonCompliant; violation - metallbs [metallb] found but not as specified in namespace metallb-system` | Exists, a listed field differs. |
    | `Pending; Dependencies were not satisfied: 1 is still pending (Policy pstack.install-metallb-c1)` | Waiting on a dependency ([Dependencies and ignorePending](#dependencies-and-ignorepending)). |
    | `Compliant; Dependencies were not satisfied: 2 are still pending (...) but ignorePending is true` | Waiting, reported Compliant because of `ignorePending`. |
    | `NonCompliant; template-error; ...` | The template couldn't be processed, for example a failed hub template. |

## Dependencies and ignorePending

A dependency makes something wait until another policy object on the same cluster reaches a compliance state (`Compliant` unless the values entry sets `compliance`). `spec.dependencies` on a Policy holds back every template in it; `extraDependencies` on one template holds back that template. Either may name a Policy, ConfigurationPolicy or OperatorPolicy.

While a dependency is unmet, the template is `Pending` and **does not exist** on the managed cluster: the add-on doesn't create it, or deletes it if it was there. A dependency that goes NonCompliant later, for example while an operator upgrades and its CSV leaves `Succeeded`, removes the dependent templates until it recovers. With `pruneObjectBehavior` that would delete their objects on every operator upgrade, which is why PolicyStack rejects prune on any template with a dependency ([Setting prune](removal.md#setting-prune)).

`ignorePending: true` reports a Pending template as Compliant. In the metallb example, `config` waits for Policy `install`, and `config-metallb-instance` also waits for `install-metallb-status`, because the MetalLB CRD exists only once the operator is installed. Until then the template isn't created, yet `config` reads Compliant. Check `install-metallb-c1` before trusting a green `config`.

The values keys that render these are on [Waiting and ordering](elements.md#waiting-and-ordering).

## Hub and managed-cluster templates

ACM resolves Go templates inside policy templates in two places:

| Syntax | Resolved by | When | Can read |
|---|---|---|---|
| `{{hub ... hub}}` | The propagator, on the hub | When it replicates the Policy, and when a hub object it reads changes | Hub objects in `pstack` and the target ManagedCluster (`.ManagedClusterName`, `.ManagedClusterLabels`). Other namespaces need `hubTemplateOptions.serviceAccountName` on the Policy, naming a ServiceAccount in `pstack` with read access. |
| `{{ ... }}` | `config-policy-controller`, on the managed cluster | Every evaluation | Objects on that cluster (`lookup`, `fromSecret`, `fromConfigMap`, `fromClusterClaim`). |

Hub templates bring a hub secret to a cluster without storing it in Git ([Secrets](../develop/elements.md#secrets)); a failed one shows as a `template-error`. Inside a converter, which is itself a Helm template, ACM templates are escaped ([Helm templates and ACM templates](elements.md#helm-templates-and-acm-templates)).

## Further reading

- [ACM Governance](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/governance/): the policy framework, ConfigurationPolicy, OperatorPolicy, templates and dependencies.
- [ACM Clusters](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/clusters/): ManagedClusterSets and Placements.
