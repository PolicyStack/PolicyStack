# OpenShift AI

The [`rhoai`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/rhoai) element installs Red Hat OpenShift AI and sets up its platform: which components run, who may use the dashboard, and the hardware profiles data scientists pick from. With `kueue: true` it connects OpenShift AI to the [Kueue](kueue.md) element, so notebooks, training jobs and model servers queue for GPU quota.

The operator does nothing on its own. It reads three cluster-wide objects:

| Object | What it holds | Who creates it |
|---|---|---|
| `DSCInitialization` `default-dsci` | Platform settings: namespaces, monitoring, CA bundle | The operator on install; the element patches it |
| `DataScienceCluster` `default-dsc` | One `managementState` per component: `Managed` runs it, `Removed` removes it | The element |
| `Auth` `auth` | The groups that administer and use OpenShift AI | The operator on install; the element owns it |

!!! info "Support"
    Red Hat supports OpenShift AI 3.5 on OpenShift 4.19.9 to 4.22 ([Supported configurations](https://access.redhat.com/articles/rhoai-supported-configs-3.x)). The 3.5 install guide still lists 4.19 to 4.20; the Knowledgebase article is the newer statement.

## Before you turn it on

| Need | Without it |
|---|---|
| The [`cert-manager`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/cert-manager) element on the same cluster | `config-rhoai-<cluster>` waits for `install-cert-manager-<cluster>` and stays Pending. KServe and Kueue need cert-manager. A cluster that runs neither can drop the wait with `policies.config.dependencies: [{name: install}]` in a layer |
| At least 2 worker nodes with 8 CPUs and 32 GiB each, or a single node with 32 CPUs and 128 GiB | The operator installs, but components stay unready |
| A default StorageClass with dynamic provisioning | Workbenches and pipelines can't get volumes |
| An identity provider, and the groups in `adminGroups` | Nobody can log in to the dashboard, or nobody is an OpenShift AI administrator. The [`oauth`](oauth.md) element configures both |
| No Open Data Hub and no OpenShift AI 2.x on the cluster | Red Hat doesn't support Open Data Hub next to OpenShift AI. Moving from 2.25 to 3.x is a support-guided migration ([Version](#version)) |
| For GPUs, the [`nfd`](nfd.md) and [`nvidia-gpu`](nvidia-gpu.md) elements | No `nvidia.com/gpu` capacity for hardware profiles to request |

## Turn it on

```yaml
# values/clusters/ai-west-1.yaml
stack:
  certManager:
    enabled: true
  rhoai:
    enabled: true
```

That runs the dashboard, workbenches, AI pipelines, KServe model serving and Ray, with `rhods-admins` as administrators and every authenticated user allowed in.

| Key under `stack.rhoai.config` | Default | Sets |
|---|---|---|
| `components` | `[dashboard, workbenches, aipipelines, kserve, ray]` | Which components run ([Components](#components)) |
| `kueue` | `false` | Queueing through the [`kueue`](kueue.md) element ([Kueue](#kueue)) |
| `adminGroups` | `[rhods-admins]` | `Auth` `spec.adminGroups`: OpenShift AI administrators. Not empty, never `system:authenticated` |
| `allowedGroups` | `[system:authenticated]` | `Auth` `spec.allowedGroups`: who may use the dashboard and create projects |
| `defaultHardwareProfile` | `true` | Whether the operator's `default-profile` shows in the dashboard |
| `hardwareProfiles` | `{}` | Profile name: `{displayName, resources, localQueue, nodeSelector, tolerations}` ([Hardware profiles](#hardware-profiles)) |

Set `components`, `kueue` and `hardwareProfiles` in `stack.rhoai.config`, not per template: the DataScienceCluster, the dashboard and the profiles must agree. The render fails on values the OpenShift AI API rejects, and on a Kueue setup Red Hat doesn't support.

## What it creates

| Policy | Templates | Creates |
|---|---|---|
| `install-rhoai-<cluster>` | `install-rhoai-ns`, `install-rhoai`, `install-rhoai-status` | Namespace `redhat-ods-operator` and Subscription `rhods-operator` on channel `stable-3.x` |
| `config-rhoai-<cluster>` | `config-rhoai-dsci` | `DSCInitialization` `default-dsci` with monitoring `Removed` ([Monitoring](#monitoring)) |
| | `config-rhoai-auth` | `Auth` `auth` with exactly `adminGroups` and `allowedGroups` |
| | `config-rhoai-dsc` | `DataScienceCluster` `default-dsc` |
| | `config-rhoai-dashboard` | `disableKueue` in `OdhDashboardConfig` `odh-dashboard-config`, only with the `dashboard` component |
| | `config-rhoai-default-profile` | The `opendatahub.io/disabled` annotation on HardwareProfile `default-profile` |
| | `config-rhoai-profiles` | A HardwareProfile per enabled `hardwareProfiles` entry |
| | `config-rhoai-profiles-removed` | Deletes the HardwareProfile of each `enabled: false` entry |
| `ready-rhoai-<cluster>` | `ready-rhoai` | Nothing. NonCompliant until the DataScienceCluster is `Ready` and the DSCInitialization's phase is `Ready` |

`Auth` and the hardware profiles are owned (`mustonlyhave`): a group or profile field removed from Git is removed on the cluster, and changes made in the dashboard's settings pages are reverted. The other objects are patched (`musthave`): only the fields listed are enforced, and the operator and the dashboard keep the rest.

`odh-dashboard-config` and `default-profile` are created by OpenShift AI itself. Their templates skip the object until it exists, so the element never creates a bare one.

## Components

Each name in `components` is set `Managed`. Every other component is `Removed`, so taking a name out removes that component from the cluster.

| Name | Component | Also needs |
|---|---|---|
| `dashboard` | The OpenShift AI dashboard | |
| `workbenches` | Jupyter and code-server workbenches | |
| `aipipelines` | AI pipelines (Kubeflow Pipelines) | S3-compatible storage for each pipeline server |
| `kserve` | Model serving with KServe, in RawDeployment mode | S3-compatible storage or an OCI registry for models |
| `ray` | KubeRay, for distributed training and Ray jobs | |
| `trustyai` | TrustyAI model evaluation and guardrails | `kserve`; the render fails without it |
| `modelregistry` | The model registry operator | An external MySQL 5.x or later (8.x recommended) and S3-compatible storage for each registry |
| `feastoperator` | Feature Store | |
| `mlflowoperator` | MLflow | |
| `sparkoperator` | The Kubeflow Spark operator | |

These are always `Removed`:

| Component | Why |
|---|---|
| `kueue` | Set by `config.kueue`: `Unmanaged` or `Removed`. `Managed` is the deprecated embedded Kueue, which 3.x rejects |
| `trainer` | Kubeflow Trainer v2 needs the JobSet Operator, which has no element |
| `trainingoperator` | Training Operator v1, deprecated and outside 3.5 EUS |
| `llamastackoperator` | Deprecated; replaced by `ogx` |
| `aigateway` | Models-as-a-Service needs Red Hat Connectivity Link, which has no element |
| `ogx` | Needs the OGX Operator and PostgreSQL; supported only during 3.5 full support |
| `mcplifecycleoperator` | Not in Red Hat's supported configurations for 3.5 |

Sub-settings keep Red Hat's defaults: KServe with headless services and NVIDIA NIM `Managed`, model registries in namespace `rhoai-model-registries`.

## Hardware profiles

A hardware profile is what a data scientist picks when creating a workbench or model server: the CPU, memory and accelerators the workload gets, and where it runs. Each `resources` key becomes one identifier with a `min`, a `default` and an optional `max`:

```yaml
stack:
  rhoai:
    config:
      hardwareProfiles:
        a100:
          displayName: NVIDIA A100
          resources:
            cpu: {min: 2, default: 8, max: 16}
            memory: {min: 8Gi, default: 32Gi, max: 128Gi}
            nvidia.com/gpu: {min: 1, default: 1, max: 4} # (1)!
          nodeSelector: {nvidia.com/gpu.product: NVIDIA-A100-SXM4-80GB}
          tolerations: [{key: nvidia.com/gpu, operator: Exists, effect: NoSchedule}] # (2)!
```

1.  `cpu` and `memory` get resource types `CPU` and `Memory`; anything else is an `Accelerator`.
2.  Must match the taint on the GPU nodes, or workloads using the profile never schedule.

The profiles live in `redhat-ods-applications`, where the dashboard lists them for every project. A profile has either `localQueue` ([Kueue](#kueue)) or `nodeSelector` and `tolerations`, never both; with neither, workloads go wherever the scheduler puts them.

The operator's own `default-profile` (2 CPUs, 4 GiB) can't be deleted: the operator recreates it. `defaultHardwareProfile: false` hides it instead.

## Kueue

With `kueue: true`, OpenShift AI hands queueing to the Red Hat build of Kueue, following Red Hat's procedure for queues managed outside the operator:
- The DataScienceCluster sets `kueue` to `Unmanaged`, without `autoCreateQueues`. OpenShift AI creates no queues; the `kueue` element owns all of them.
- Once `ready-kueue-<cluster>` is Compliant, `disableKueue: false` turns Kueue on in the dashboard. New projects created there get the `kueue.openshift.io/managed=true` label.
- In a labelled project, OpenShift AI rejects any Notebook, InferenceService, PyTorchJob, RayCluster or RayJob without the `kueue.x-k8s.io/queue-name` label. A hardware profile with `localQueue` adds that label.

Red Hat's restrictions apply: dashboard workloads in Kueue projects must use a profile with a local queue, profiles can't also place nodes (the queue's ResourceFlavor does that), and workbenches need a non-preemptive ClusterQueue, which is what the `kueue` element creates. The render fails with `kueue` and the `dashboard` component but no `localQueue` profile.

A complete setup for one team with A100 nodes:

```yaml
stack:
  certManager:
    enabled: true
  nfd:
    enabled: true
  nvidiaGpu:
    enabled: true
  kueue:
    enabled: true
    config:
      resourceFlavors:
        default-flavor: {}
        gpu-a100:
          nodeLabels: {nvidia.com/gpu.product: NVIDIA-A100-SXM4-80GB}
          tolerations: [{key: nvidia.com/gpu, operator: Exists, effect: NoSchedule}]
      clusterQueues:
        team-a:
          flavors:
            - {name: default-flavor, quota: {cpu: 64, memory: 256Gi}}
            - {name: gpu-a100, quota: {nvidia.com/gpu: 8}}
      namespaces:
        team-a: {clusterQueue: team-a} # (1)!
  rhoai:
    enabled: true
    config:
      kueue: true
      defaultHardwareProfile: false # (2)!
      hardwareProfiles:
        small:
          displayName: Small (queued)
          resources: {cpu: {min: 1, default: 2, max: 4}, memory: {min: 2Gi, default: 8Gi, max: 16Gi}}
          localQueue: default # (3)!
        a100:
          displayName: NVIDIA A100 (queued)
          resources:
            cpu: {min: 2, default: 8, max: 16}
            memory: {min: 8Gi, default: 32Gi, max: 128Gi}
            nvidia.com/gpu: {min: 1, default: 1, max: 4}
          localQueue: default
```

1.  The project `team-a`, labelled for Kueue, with LocalQueue `default` pointing at ClusterQueue `team-a`.
2.  `default-profile` has no local queue, so it can't be used in Kueue projects.
3.  The LocalQueue name, the same in every project. Each project's LocalQueue decides which ClusterQueue, and so whose quota, the workload uses.

A workbench using `a100` in `team-a` waits in the queue until 1 of the team's 8 GPUs is free, then Kueue places it on an A100 node through the `gpu-a100` flavor.

!!! warning "Every Kueue project needs a LocalQueue"
    A labelled project without LocalQueue `default` accepts the workload but never admits it, so it stays pending. Add every project that uses Kueue, including those created from the dashboard, to `kueue.config.namespaces` with a `clusterQueue`.

Turning `kueue` off sets the component to `Removed` and `disableKueue` back to `true`. Projects keep their label until you remove their `kueue.config.namespaces` entries ([Removing a queue](kueue.md#removing-a-queue)).

## Monitoring

`config-rhoai-dsci` sets `spec.monitoring.managementState: Removed`. The operator's own default turns platform monitoring on. That stops with an error until the Cluster Observability, Red Hat build of OpenTelemetry and Tempo operators are installed, and Red Hat documents the observability stack as something an administrator turns on. Its other fields are the operator's defaults; `applicationsNamespace` and the monitoring namespace can't change after creation.

## Ready

`ready-rhoai` requires the DataScienceCluster's `Ready` condition, which needs every `Managed` component ready, and the DSCInitialization's `status.phase: Ready`. The DSCInitialization's own `Ready` condition is copied from the monitoring service, so it isn't used. A component that isn't ready names itself in the DataScienceCluster's conditions:

```sh
oc get datasciencecluster default-dsc -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.message}{"\n"}{end}'
```

## Version

Channel `stable-3.x` carries every 3.x stable release: 3.5 today, then 3.6 and later as Red Hat publishes them, each upgraded to automatically. 3.6 introduces DataScienceCluster v3, which renames components (`modelregistry` becomes `aiHub`, `feastoperator` becomes `data`). This element writes v2. Hold clusters on 3.5 until the element supports 3.6 by pinning the CSV ([Operator versions](../guides/operators.md#pinning)):

```yaml
# values/environments/prod.yaml
stack:
  rhoai:
    operatorPolicies:
      rhoai:
        versions:
          - rhods-operator.3.5.4
```

For 18 months of updates on one minor, use `eus-3.5` instead: 7 months of full support followed by 11 months of Extended Update Support. Training Operator v1 and OGX are outside 3.5 EUS, and the element keeps both `Removed`.

The element doesn't install or migrate OpenShift AI 2.x. Red Hat's migration from 2.25 to 3.5 runs an `rhai-cli` assessment, then the `support-required-upgrade-3.5` channel; set that channel in the cluster's layer only while migrating.

## Disconnected

Mirror `rhods-operator` from `redhat-operator-index`; the `imageset` subcommand adds it from the render. oc-mirror copies the images in the bundle's related images. Red Hat's [disconnected install](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/installing_and_uninstalling_openshift_ai_self-managed_in_a_disconnected_environment/index) lists the additional images to mirror for each version; add them to the ImageSetConfiguration's `additionalImages`.

## Turning it off

Turning off the element deletes its Policies but nothing they created ([Removal and pruning](../concepts/removal.md#what-happens-on-the-managed-cluster)). To uninstall OpenShift AI, turn the element off first: Red Hat's uninstall deletes Subscription `rhods-operator`, which `install-rhoai-<cluster>` would recreate. Then follow Red Hat's [CLI uninstall](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/installing_and_uninstalling_openshift_ai_self-managed/uninstalling-openshift-ai-self-managed_uninstalling-openshift-ai-self-managed):

```sh
oc create configmap delete-self-managed-odh -n redhat-ods-operator
oc label configmap/delete-self-managed-odh api.openshift.com/addon-managed-odh-delete=true -n redhat-ods-operator
# wait until redhat-ods-applications is gone, then
oc delete namespace redhat-ods-operator
```

Projects and resources users created stay.

## References

- [Installing and uninstalling OpenShift AI Self-Managed 3.5](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/installing_and_uninstalling_openshift_ai_self-managed/index), Red Hat
- [Manage workloads with Kueue](https://docs.redhat.com/en/documentation/red_hat_openshift_ai_self-managed/3.5/html/managing_openshift_ai/managing-workloads-with-kueue), Red Hat
- [Red Hat OpenShift AI Self-Managed life cycle](https://access.redhat.com/support/policy/updates/rhoai-sm/lifecycle), Red Hat
