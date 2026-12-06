# First cluster

Onboard an imported cluster and turn on one element. PolicyStack must be [installed](install.md) on the hub, with the hub's fleet file in place. The examples use `prod-east-1`; use your cluster's name.

You import the cluster into ACM and merge its fleet file. The hub's Argo CD then renders each element's Policies for the cluster, and ACM's governance add-on on the cluster applies them and reports compliance ([How a change reaches a cluster](../concepts/overview.md#how-a-change-reaches-a-cluster)).

## Onboard the cluster

1.  Import the cluster into ACM ([Importing a cluster](https://docs.redhat.com/en/documentation/red_hat_advanced_cluster_management_for_kubernetes/2.16/html/clusters/cluster_mce_overview#importing-a-target-managed-cluster-to-the-hub-cluster)). Give it a name of at most 30 characters: a ManagedCluster can't be renamed, and a longer name pushes some Policy names past what ACM accepts ([Naming limits](../concepts/elements.md#naming-limits)).

    Once the import finishes (AVAILABLE `True`), ACM sets the `clusterID` label and the cluster gets its Argo CD secret. Without the label the cluster gets no Applications and no error; check the conditions in `oc get managedcluster prod-east-1 -o yaml`.

    ```sh
    oc get managedcluster prod-east-1 -L clusterID
    # NAME          HUB ACCEPTED   ...   AVAILABLE   AGE   CLUSTERID
    # prod-east-1   true           ...   True        5m    1b2c3d4e-...
    oc get secrets -n openshift-gitops -l argocd.argoproj.io/secret-type=cluster,name=prod-east-1
    # one secret
    ```

2.  PR the fleet file to the default branch, named exactly like the ManagedCluster: a misnamed fleet file matches nothing and reports no error. List no layers yet. Merge once CI passes; Render Diff comments the Policies the merge adds ([CI workflows](../reference/ci.md)).

    ```yaml
    # fleet/prod-east-1.yaml
    revision: main  # (1)!
    ```

    1.  Where `stack/` and `values/` are read. A branch makes the cluster follow every merge to it; a tag or SHA holds it there until you change this line, which is how you promote changes cluster by cluster ([Rolling out changes](../guides/rollout.md#promoting-and-rolling-back)). The fleet file itself is always read from the default branch ([Fleet files](../concepts/overview.md#fleet-files)).

    ??? example "Adding shared layers"
        List layers under `valueFiles`, lowest precedence first. Later files win, and `values/clusters/prod-east-1.yaml` is read last ([Values cascade](../concepts/values.md#order)).

        ```yaml
        # fleet/prod-east-1.yaml
        revision: main
        valueFiles:
          - environments/prod.yaml  # (1)!
          - platforms/aws.yaml      # (2)!
        ```

        1.  A layer you wrote or copied from upstream's examples. Upstream's `environments/prod.yaml` turns elements on and enforces them: read a layer before you list it.
        2.  Picks the AWS variant of the node elements.

        Every listed layer must exist at the revision: Argo CD silently skips a missing file, and CI fails the PR. With a branch pin, commit the layer in the same PR as the entry that lists it; with a tag or SHA, merge and tag it first, as in the warning below.

        !!! warning "Land the cluster file before the fleet file"
            If `values/clusters/prod-east-1.yaml` turns off something a listed layer turns on, it must already be at the revision when the fleet file merges. Otherwise the first render enforces the element, and turning it off afterwards deletes the Policy but not what it changed ([What happens on the managed cluster](../concepts/removal.md#what-happens-on-the-managed-cluster)). With a branch pin, put both files in one PR. With a tag or SHA, merge the cluster file to `main`, tag, then PR the fleet file pinning the new tag.

## Check the Applications

Within about 6 minutes each directory under `stack/` has an Application named `<element>-<cluster>`. The ApplicationSet can't read values, so an element no layer turns on still gets one; it renders nothing and shows Synced and Healthy.

```sh
oc get applications.argoproj.io -n openshift-gitops | grep prod-east-1  # (1)!
# acm-prod-east-1           Synced        Healthy
# cert-manager-prod-east-1  Synced        Healthy
```

1.  ACM installs a second `applications` kind, so use the full name.

??? failure "No Applications"
    Check in order:

    1. The ManagedCluster has the `clusterID` label and a cluster secret exists (step 1).
    2. `fleet/prod-east-1.yaml` is on the default branch, named exactly like the ManagedCluster.
    3. The ApplicationSet's error. A YAML error, a missing `revision` or a revision that doesn't exist stops Application changes for every cluster on the hub ([One bad fleet file stops the hub](../concepts/overview.md#one-bad-fleet-file-stops-the-hub)):

        ```sh
        oc get applicationset policystack -n openshift-gitops \
          -o jsonpath='{.status.conditions[?(@.type=="ErrorOccurred")].message}'
        ```

## Enable an element

On `prod-east-1`, the `gitops` element installs the OpenShift GitOps operator, configures that cluster's own Argo CD instance for its workloads, and adds a console link. The hub's Argo CD still runs PolicyStack. Its keys and Policies: [`stack/gitops/README.md`](https://github.com/PolicyStack/PolicyStack/blob/main/stack/gitops/README.md).

Turn it on in the cluster's own file, which the cluster reads last without listing it. The name must match the ManagedCluster exactly, or the file is skipped silently. The key is the element name in camelCase (`userMonitoring` for `user-monitoring`), because Go templates can't read a key containing `-` with dot syntax ([Anatomy](../concepts/elements.md#anatomy)). The element must be in `stack/`: `gitops` always is, any other you didn't pick at install needs `mise run ps -- add <element>` first, or CI fails the key.

```yaml
# values/clusters/prod-east-1.yaml
stack:
  gitops:
    enabled: true
```

!!! warning "One `stack:` per file"
    If the file exists, add `gitops` under its `stack:` key. A second top-level `stack:` is a duplicate key: Helm keeps only the last and drops the first with everything under it. The validator warns about it.

    ```yaml
    stack:
      userMonitoring:
        enabled: true
      gitops:          # added under the existing stack:
        enabled: true
    ```

!!! warning "Enabling enforces at once"
    Shipped elements default to `enforce`, so the operator installs as soon as the change syncs. To see what it would do first, add a dry run as a second top-level key in the same file; every Policy for this cluster then only reports until you remove it ([Dry run](../guides/rollout.md#dry-run)):

    ```yaml
    global:
      remediationAction: inform
    ```

    Expect `install` NonCompliant (operator not installed), `instance` and `link` Pending, and the Application Degraded.

Commit where the cluster reads it: with a branch pin, PR to that branch; with a tag or SHA, merge to `main`, tag, and move `revision`. This file reaches only `prod-east-1`; a shared layer reaches every cluster that lists it. Turning the element off later deletes its Policies but leaves the operator on the cluster ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)).

!!! note "On the hub"
    The same steps turn an element on for the hub, with its own files: layers in `fleet/hubs/<hub>.yaml`, hub-only settings in `values/clusters/<hub>.yaml`. Its compliance shows in the namespace of its ManagedCluster, `local-cluster` by default, not `<hub>`. Turning `acm` or `gitops` on there hands the hub's own operators to PolicyStack: do it only by following [Hand the operators to PolicyStack](../guides/operators.md#hand-the-operators-to-policystack).

### What you created

Application `gitops-prod-east-1` renders into `pstack` three Policies, named `<policy>-<element>-<cluster>` ([Rendered names](../concepts/elements.md#rendered-names)), and a Placement and PlacementBinding `gitops-prod-east-1` that select only `prod-east-1`:

| Policy | Manages | From |
|---|---|---|
| `install-gitops-prod-east-1` | The operator | `operatorPolicies.gitops` in the element's values |
| `instance-gitops-prod-east-1` | The Argo CD instance and its CA bundle. Waits for `install`. | `converters/instance/` |
| `link-gitops-prod-east-1` | The console link. Waits for `instance`. | `converters/link/` |

ACM copies each into the hub namespace named after the cluster as `pstack.<name>`; the cluster applies that copy and reports compliance on it ([How a Policy reaches a cluster](../concepts/acm.md#how-a-policy-reaches-a-cluster)).

## Check compliance

```sh
oc get applications.argoproj.io gitops-prod-east-1 -n openshift-gitops
# NAME                 SYNC STATUS   HEALTH STATUS
# gitops-prod-east-1   Synced        Healthy
oc get policies.policy.open-cluster-management.io -n prod-east-1
# NAME                                 REMEDIATION ACTION   COMPLIANCE STATE   AGE
# pstack.install-gitops-prod-east-1    enforce              Compliant          3m
# pstack.instance-gitops-prod-east-1   enforce              Compliant          3m
# pstack.link-gitops-prod-east-1       enforce              Compliant          3m
oc --context prod-east-1 get csv -n openshift-gitops-operator   # on the cluster: PHASE Succeeded
```

Synced means the Policies on the hub match Git. Health summarizes their compliance: Healthy when every Policy is Compliant, Degraded when one is NonCompliant or Pending, Progressing until ACM reports. The ACM console shows the same under **Governance** ([Compliance states](../concepts/acm.md#compliance-states)).

??? note "Pending"
    A Policy waiting on another is Pending: `instance` until `install` is Compliant, `link` until `instance` is. Expect a few minutes. Pending past about 10 minutes means `install` is not Compliant; read its message as below.

??? failure "NonCompliant"
    Read each template's last message on the cluster's copy:

    ```sh
    oc get policies.policy.open-cluster-management.io pstack.instance-gitops-prod-east-1 -n prod-east-1 \
      -o jsonpath='{range .status.details[*]}{.templateMeta.name}{": "}{.history[0].message}{"\n"}{end}'
    ```

??? failure "Application shows ComparisonError"
    The render failed, so Argo CD syncs and prunes nothing for that Application ([When an Application fails](../concepts/architecture.md#when-an-application-fails)). A misspelled key fails the element's schema:

    ```sh
    oc get applications.argoproj.io gitops-prod-east-1 -n openshift-gitops -o jsonpath='{.status.conditions[*].message}'
    # ... values don't meet the specifications of the schema(s) in the following chart(s):
    # stack:
    # - gitops: Additional property enabeld is not allowed
    ```

## Next steps

- [Protect the repository](../reference/ci.md#required-checks): require PR review and the CI checks before anything merges to `main`.
- [How PolicyStack works](../concepts/overview.md): the whole model, now that you have seen it run.
- [How an element is built](../concepts/elements.md): where Policies and their names come from.
- [Rolling out changes](../guides/rollout.md): promote, roll back, remove an element.
- [Onboarding many clusters](../guides/rollout.md#onboarding-many-clusters): a batch of clusters in one PR, then promoting them by ring.
- [Building clusters](../guides/lifecycle.md): let the hub build the cluster instead of importing it.
