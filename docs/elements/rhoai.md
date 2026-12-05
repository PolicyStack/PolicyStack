# OpenShift AI

The [`rhoai`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/rhoai) element installs Red Hat OpenShift AI and sets up its platform: which components run, who may use the dashboard, and the hardware profiles data scientists pick from. With `kueue: true` it connects OpenShift AI to the [Kueue](kueue.md) element, so notebooks, training jobs and model servers queue for GPU quota. Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/rhoai/README.md).

The operator acts on three cluster-wide objects:

| Object | Holds | Element |
|---|---|---|
| `DSCInitialization` `default-dsci` | Platform settings: namespaces, monitoring, CA bundle | Patches the operator's object (`musthave`) |
| `DataScienceCluster` `default-dsc` | One `managementState` per component: `Managed` runs it, `Removed` removes it | Creates it (`musthave`) |
| `Auth` `auth` | The groups that administer and use OpenShift AI | Owns it (`mustonlyhave`) |

Red Hat supports OpenShift AI 3.5 on OpenShift 4.19.9 to 4.22 ([Supported configurations](https://access.redhat.com/articles/rhoai-supported-configs-3.x), newer than the install guide's 4.19 to 4.20).

## Before you turn it on

| Need | Without it |
|---|---|
| The [`cert-manager`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/cert-manager) element | `config-rhoai-<cluster>` waits for `install-cert-manager-<cluster>`. KServe and Kueue need it; a cluster running neither can drop the wait with `policies.config.dependencies: [{name: install}]` |
| 2 workers with 8 CPUs and 32 GiB each, or one node with 32 CPUs and 128 GiB | Components stay unready |
| A default StorageClass with dynamic provisioning | Workbenches and pipelines get no volumes |
| An identity provider and the `adminGroups` groups ([`oauth`](oauth.md)) | Nobody logs in or administers |
| No Open Data Hub and no OpenShift AI 2.x | Unsupported. 2.25 to 3.x is a support-guided migration ([Version](#version)) |
| For GPUs, [`nfd`](nfd.md) and [`nvidia-gpu`](nvidia-gpu.md) | No `nvidia.com/gpu` for hardware profiles to request |

## Turn it on

```yaml
# values/clusters/ai-west-1.yaml
stack:
  certManager:
    enabled: true
  rhoai:
    enabled: true
```

That runs the dashboard, workbenches, AI pipelines, KServe and Ray, with group `rhods-admins` as administrators (`adminGroups`, never empty or `system:authenticated`) and every authenticated user allowed in (`allowedGroups`). Group changes made in the dashboard are reverted. Set `components`, `kueue` and `hardwareProfiles` under `stack.rhoai.config`, not per template, so all objects agree; the render fails on values the API rejects and on unsupported Kueue setups.

`ready-rhoai-<cluster>` is NonCompliant until the DataScienceCluster's `Ready` condition (every `Managed` component ready) and the DSCInitialization's `status.phase: Ready`. A component that isn't ready names itself:

```sh
oc get datasciencecluster default-dsc -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.message}{"\n"}{end}'
```

Monitoring is `Removed`: the operator's default turns it on, which errors until the Cluster Observability, OpenTelemetry and Tempo operators are installed. `applicationsNamespace` can't change after creation.

## Components

Each name in `components` is `Managed` and every other component `Removed`, so taking a name out removes it from the cluster. Sub-settings keep Red Hat's defaults.

| Name | Component | Also needs |
|---|---|---|
| `dashboard` | OpenShift AI dashboard | |
| `workbenches` | Jupyter and code-server workbenches | |
| `aipipelines` | AI pipelines (Kubeflow Pipelines) | S3-compatible storage per pipeline server |
| `kserve` | Model serving, RawDeployment mode | S3-compatible storage or an OCI registry for models |
| `ray` | KubeRay | |
| `trustyai` | Model evaluation and guardrails | `kserve`, or the render fails |
| `modelregistry` | Model registry operator, registries in `rhoai-model-registries` | External MySQL 5.x+ (8.x recommended) and S3-compatible storage per registry |
| `feastoperator`, `mlflowoperator`, `sparkoperator` | Feature Store, MLflow, Kubeflow Spark operator | |

??? note "Always `Removed`"
    | Component | Why |
    |---|---|
    | `kueue` | Set by `config.kueue` (`Unmanaged` or `Removed`). `Managed` is the deprecated embedded Kueue, which 3.x rejects |
    | `trainer` | Kubeflow Trainer v2 needs the JobSet Operator, which has no element |
    | `trainingoperator` | Training Operator v1: deprecated, outside 3.5 EUS |
    | `llamastackoperator` | Deprecated; replaced by `ogx` |
    | `aigateway` | Models-as-a-Service needs Red Hat Connectivity Link, which has no element |
    | `ogx` | Needs the OGX Operator and PostgreSQL; supported only during 3.5 full support |
    | `mcplifecycleoperator` | Not in Red Hat's 3.5 supported configurations |

## Hardware profiles

A hardware profile is what a data scientist picks when creating a workbench or model server: the CPU, memory and accelerators the workload gets, and where it runs.

```yaml
stack:
  rhoai:
    config:
      hardwareProfiles:
        a100:
          displayName: NVIDIA A100
          resources: # (1)!
            cpu: {min: 2, default: 8, max: 16}
            memory: {min: 8Gi, default: 32Gi, max: 128Gi}
            nvidia.com/gpu: {min: 1, default: 1, max: 4}
          nodeSelector: {nvidia.com/gpu.product: NVIDIA-A100-SXM4-80GB}
          tolerations: [{key: nvidia.com/gpu, operator: Exists, effect: NoSchedule}] # (2)!
```

1.  `max` is optional. `cpu` and `memory` become types `CPU` and `Memory`; anything else is an `Accelerator`.
2.  Must match the GPU nodes' taint, or workloads never schedule.

Profiles live in `redhat-ods-applications`, listed for every project, and are owned (`mustonlyhave`); `enabled: false` deletes one. A profile has `localQueue` ([Kueue](#kueue)) or `nodeSelector` and `tolerations`, never both. The operator recreates its `default-profile` (2 CPUs, 4 GiB) if deleted; `defaultHardwareProfile: false` hides it.

## Kueue

With `kueue: true`, following Red Hat's procedure for queues managed outside the operator:

- The DataScienceCluster sets `kueue` to `Unmanaged` without `autoCreateQueues`, so the `kueue` element owns every queue.
- Once `ready-kueue-<cluster>` is Compliant, the dashboard turns Kueue on (`disableKueue: false`) and labels new projects `kueue.openshift.io/managed=true`.
- In a labelled project, OpenShift AI rejects a Notebook, InferenceService, PyTorchJob, RayCluster or RayJob without label `kueue.x-k8s.io/queue-name`, which a profile with `localQueue` adds.

Red Hat requires dashboard workloads in Kueue projects to use a `localQueue` profile (the render fails without one), and workbenches a non-preemptive ClusterQueue, which the `kueue` element creates. One team with A100 nodes: add to the values of the [Kueue example](kueue.md#turn-it-on) (cert-manager, flavor `gpu-a100`, ClusterQueue and namespace `team-a`):

```yaml
stack:
  nfd:
    enabled: true
  nvidiaGpu:
    enabled: true
  rhoai:
    enabled: true
    config:
      kueue: true
      defaultHardwareProfile: false # (1)!
      hardwareProfiles:
        small:
          displayName: Small (queued)
          resources: {cpu: {min: 1, default: 2, max: 4}, memory: {min: 2Gi, default: 8Gi, max: 16Gi}}
          localQueue: default # (2)!
        a100:
          displayName: NVIDIA A100 (queued)
          resources:
            cpu: {min: 2, default: 8, max: 16}
            memory: {min: 8Gi, default: 32Gi, max: 128Gi}
            nvidia.com/gpu: {min: 1, default: 1, max: 4}
          localQueue: default
```

1.  `default-profile` has no local queue, so it can't be used in Kueue projects.
2.  The LocalQueue name, the same in every project; each project's LocalQueue decides whose quota is used. A workbench using `a100` in `team-a` waits for one of the team's GPUs, then lands on an A100 node through the `gpu-a100` flavor.

!!! warning "Every Kueue project needs a LocalQueue"
    A labelled project without LocalQueue `default` accepts workloads but never admits them. Add every Kueue project, dashboard-created ones included, to `kueue.config.namespaces` with a `clusterQueue`.

Turning `kueue` off sets the component `Removed` and `disableKueue` back to `true`. Projects keep their label until you remove their namespace entries ([Removing a queue](kueue.md#removing-a-queue)).

## Version

Channel `stable-3.x` carries every 3.x release and upgrades automatically. 3.6 introduces DataScienceCluster v3, which renames components (`modelregistry` to `aiHub`, `feastoperator` to `data`); this element writes v2. Hold clusters on 3.5 until the element supports 3.6 ([Operator versions](../guides/operators.md#pinning)):

```yaml
# values/environments/prod.yaml
stack:
  rhoai:
    operatorPolicies:
      rhoai:
        versions: [rhods-operator.3.5.4]
```

For 18 months on one minor use channel `eus-3.5` (7 months full support, 11 of Extended Update Support). The element doesn't install or migrate 2.x. Red Hat's 2.25 to 3.5 migration runs an `rhai-cli` assessment, then channel `support-required-upgrade-3.5`; set it in the cluster's layer only while migrating.

Disconnected: mirror `rhods-operator` from `redhat-operator-index` (the `imageset` subcommand adds it), plus the additional images Red Hat's [disconnected install](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/installing_and_uninstalling_openshift_ai_self-managed_in_a_disconnected_environment/index) lists per version in `additionalImages`.

## Turning it off

Turning the element off deletes its Policies and nothing else ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)). To uninstall, turn the element off first, since `install-rhoai-<cluster>` would recreate Subscription `rhods-operator`, then follow Red Hat's [CLI uninstall](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/installing_and_uninstalling_openshift_ai_self-managed/uninstalling-openshift-ai-self-managed_uninstalling-openshift-ai-self-managed). User projects and resources stay.

```sh
oc create configmap delete-self-managed-odh -n redhat-ods-operator
oc label configmap/delete-self-managed-odh api.openshift.com/addon-managed-odh-delete=true -n redhat-ods-operator
# wait until redhat-ods-applications is gone, then
oc delete namespace redhat-ods-operator
```

## References

- [Installing and uninstalling OpenShift AI Self-Managed 3.5](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/installing_and_uninstalling_openshift_ai_self-managed/index), Red Hat
- [Manage workloads with Kueue](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/managing_openshift_ai/managing-workloads-with-kueue), Red Hat
- [Red Hat OpenShift AI Self-Managed life cycle](https://access.redhat.com/support/policy/updates/rhoai-sm/lifecycle), Red Hat
