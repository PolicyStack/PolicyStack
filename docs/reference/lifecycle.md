# Lifecycle keys

Every `install` key the [`lifecycle/`](https://github.com/PolicyStack/PolicyStack/tree/main/lifecycle) chart reads, the objects and Policy steps it renders, and what to do when a build fails. Model: [Cluster lifecycle](../concepts/lifecycle.md). Examples: [Building clusters](../guides/lifecycle.md). `hub`, `state`, `version` and `channel`: [Fleet files](fleet.md#keys).

!!! warning "Preview"
    No engine or platform is stable yet: a framework minor may change their behaviour and defaults not fixed at create. `install` keys and created object names change only in a major ([Maturity](compatibility.md#maturity)). Pin clusters the hub builds to tags.

- `hypershift` keys sit directly under `install` (`install.platform`, `install.nodePools`); `hive` and `siteconfig` keys under `install.hive` and `install.siteconfig`. `install.hive.platform` is a different key from `install.platform`.
- The schema rejects unknown keys, and a non-empty `hive` or `siteconfig` block unless `engine` selects it. `hypershift` keys under another engine are ignored, not rejected.
- **Fixed at create**: the engine's API rejects later changes, and `present-cluster-<cluster>` goes NonCompliant until you revert ([Immutable fields](#immutable-fields)).
- **Fails the render**: Helm stops, Application `lifecycle-<cluster>` shows the message as a ComparisonError, and nothing on the hub changes. A step that **fails** does so later on the hub: it goes NonCompliant with the message and the steps after it stay Pending ([Troubleshooting](#troubleshooting)).

## Install keys

Defaults are in [`lifecycle/values.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/lifecycle/values.yaml).

| Key | Default | Notes |
|---|---|---|
| `engine` | `hypershift` | `hypershift`, `hive` or `siteconfig` ([Pick an engine](../concepts/lifecycle.md#pick-an-engine)). Never change it on a live cluster: the hub can build a second cluster ([Changing `engine`](../concepts/lifecycle.md#ownership)). Destroy first. |
| `credential.namespace`, `.name` | required | Opaque hub Secret you create by hand, in any namespace; an ACM console credential (Infrastructure > Credentials) of the matching type has these data keys. Creation commands: [Building clusters](../guides/lifecycle.md#examples). Keys: `pullSecret`, `ssh-publickey`, and for `hive` the cloud keys (AWS `aws_access_key_id`, `aws_secret_access_key`; GCP `osServiceAccount.json`; Azure `osServicePrincipal.json`; vSphere `username`, `password`, `cacertificate`). |
| `baseDomain` | `""` | Required except on `KubeVirt`, which uses the hub's ingress domain. Fixed at create. |
| `releaseRepository` | `quay.io/openshift-release-dev/ocp-release` | Image is `<releaseRepository>:<version>-multi`, `-x86_64` on `siteconfig`. Point at a mirror when disconnected. |
| `manifests` | `[]` | Extra hub objects with `apiVersion`, `kind`, `metadata`, applied by the `manifests` step before the cluster. Applied as `musthave` with no ownership check, so an existing object of the same name is patched. `cleanup` deletes every object listed at destroy time, one that existed before included. Removing an entry stops managing the object but never deletes it. ACM templates inside entries resolve on the hub. |
| `precheck` | `[]` | Hub objects that run checks before the first build, each with `apiVersion`, `kind`, `metadata.name` and the `status` it must reach; `cluster` waits until every one reports it. Renders nothing once the engine's root object exists. ACM templates inside entries resolve on the hub. Behaviour and examples: [Pre-install checks](../guides/lifecycle.md#pre-install-checks). |

!!! warning "Keep the credential for the cluster's life"
    The `credentials` step re-reads it on every evaluation and copies it into per-cluster Secrets, so a rotated key reaches existing clusters without a merge. If it is deleted, `credentials` fails and every later step stops, so version bumps and NodePool changes no longer apply. Lifecycle never deletes it.

=== "hypershift"

    | Key | Default | Notes |
    |---|---|---|
    | `platform` | required | `KubeVirt`, `Agent` or `None`. No default: without it the render fails with `install.platform is required`. Fixed at create. |
    | `namespace` | `clusters` | HostedCluster, NodePools and copied Secrets. The control plane runs in `<namespace>-<cluster>`. |
    | `agentNamespace` | `""` | Namespace of the InfraEnv and Agents you created. Required on `Agent`. |
    | `services` | `APIServer: LoadBalancer`, others `Route` | Service name to `servicePublishingStrategy`. `APIServer`, `OAuthServer`, `Konnectivity`, `Ignition`: HyperShift needs all four. Maps merge, so setting one keeps the defaults for the others. Fixed at create. |
    | `hostedCluster` | `{}` | `metadata` and `spec` merged over the generated HostedCluster: your values win, maps merge, lists replace. `spec.release` is ignored. Removing a field later does not remove it from the live object. `metadata.labels` are copied to the ManagedCluster once, at creation; later changes are not, so edit the ManagedCluster directly. |
    | `nodePools` | `{}` | Pool name to NodePool spec, without a `spec:` wrapper, merged over the generated spec. `release` is ignored. Named `<cluster>-<pool>`. No `replicas` means 0. `remove: true` deletes the NodePool, from any layer; deleting the entry only stops managing it ([Removing a NodePool](../guides/lifecycle.md#removing-a-nodepool)). |

    Worked example of layered `install` values: [`values/clusters/hcp-agent.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/values/clusters/hcp-agent.yaml), whose header holds its fleet file.

=== "hive"

    | Key | Default | Notes |
    |---|---|---|
    | `hive.platform` | required | Exactly one of `aws`, `gcp`, `azure`, `vsphere`, as in the installer's install-config. Needs `region`; GCP adds `projectID`, Azure `baseDomainResourceGroupName`. `region`, `baseDomainResourceGroupName` and `cloudName` go to both the install-config and the ClusterDeployment. vSphere: needs `vcenters` and `failureDomains`, refuses `user`/`password`; every `vcenters` entry gets the credential's login, in the install-config only. Fixed at create. |
    | `hive.installConfig` | `{}` | Merged under the generated install-config: the chart's `apiVersion`, `metadata.name`, `baseDomain` and `platform` win over the same keys here. `pullSecret` is left out; Hive adds it from `pullSecretRef`. `sshKey` defaults to the credential's `ssh-publickey`. Hive drops fields its installer does not know. Changes after create reach the install-config Secret, not the cluster. |
    | `hive.clusterDeployment` | `{}` | `metadata` and `spec` merged over the generated ClusterDeployment; your values win. `spec.provisioning.releaseImage` is ignored. |

=== "siteconfig"

    | Key | Default | Notes |
    |---|---|---|
    | `siteconfig.templates` | `ai` | `ai` (assisted installer) or `ibi` (image-based, single node). `ibi` needs the host preinstalled from a seed image at `version` beforehand, outside PolicyStack, and the MCE `image-based-install-operator` component enabled; no key here sets the seed ([Building clusters](../guides/lifecycle.md#examples)). Fixed at create. |
    | `siteconfig.templateNamespace` | `open-cluster-management` | Namespace of the stock `<templates>-cluster-templates-v1` and `<templates>-node-templates-v1` ConfigMaps. |
    | `siteconfig.bmcCredential.namespace`, `.name` | required | Hub Secret with `username` and `password`, copied to `<cluster>-bmc`. `credentials` fails on an empty `username` or `password`. Keep it for the cluster's life, as for `credential`. |
    | `siteconfig.machineNetwork` | | Node subnets. Required with `ai` and one master. |
    | `siteconfig.apiVIPs`, `.ingressVIPs` | | Required with more than one master, forbidden with one. Up to 2 (dual-stack), the same number in each. |
    | `siteconfig.clusterNetwork` | installer default | `{cidr, hostPrefix}` list. |
    | `siteconfig.serviceNetwork` | installer default | Subnets. |
    | `siteconfig.ntpSources` | | Extra NTP sources. |
    | `siteconfig.proxy` | | `httpProxy` and/or `httpsProxy`, `noProxy`. |
    | `siteconfig.extraManifests` | | ConfigMap names in namespace `<cluster>`, from `install.manifests`. |
    | `siteconfig.fips` | `false` | `true` installs in FIPS mode. `ai` only. |
    | `siteconfig.cpuPartitioning` | `false` | `true` installs with workload partitioning. `ai` only. Enable [`partitioning`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/partitioning) on the cluster for its PerformanceProfile. |
    | `siteconfig.nodes` | required | Host name (becomes `hostName`) to the keys below. Layers merge per host. |

    | Node key | Default | Notes |
    |---|---|---|
    | `bmcAddress` | required | `redfish-`, `idrac-` or `ilo5-virtualmedia`, with optional `+http`/`+https`; `ilo4-virtualmedia`, optional `+https`. |
    | `bootMACAddress` | required | Quote it: YAML 1.1 tools read some all-digit MACs as base-60 numbers. |
    | `role` | `master` | `master`, `worker` or `arbiter`. |
    | `rootDeviceHints` | | BareMetalHost hints. `deviceName` takes `/dev/` or `/dev/disk/by-path/` only. |
    | `network` | | Static install network: `interfaces` (NIC name to MAC) and `config` (nmstate). Install only; afterwards change node networking with the [`nmstate`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/nmstate) element on the cluster. |
    | `remove` | | `true` on a worker [scales it in](../guides/lifecycle.md#scaling-siteconfig-workers). The schema requires `role: worker` on the same node, set explicitly. Not allowed with `ibi`. |

    All of it is fixed at create; afterwards you can only add and remove workers. `ai` takes 1 or 3 masters, or 2 or more with an arbiter (4.19+). `ibi` takes one node and no VIPs, `clusterNetwork`, `serviceNetwork`, `fips` or `cpuPartitioning`: the seed image fixes them. Anything else fails the render, for example `install.siteconfig.nodes: 2 masters; need 1, 3, or 2 or more with an arbiter`.

    !!! warning "FIPS"
        The hub's nodes must run in FIPS mode: assisted-service runs the installer there, and the installer refuses FIPS on a non-FIPS host. The `ssh-publickey` must be RSA or ECDSA, as FIPS mode disables ed25519. `present-cluster-<cluster>` fails before create on either.

## Generated objects

What the `credentials` step (the Namespace and Secrets) and the `cluster` step (everything else) create. Anything not listed uses the operator's defaults; override it in `hostedCluster` or `hive.clusterDeployment` (`siteconfig` takes only the keys above). Root objects, and the ManagedCluster on `hive` and `siteconfig`, carry the [ownership marker](../concepts/lifecycle.md#ownership).

=== "hypershift"

    | Object | Content |
    |---|---|
    | Namespace `<namespace>` | Holds everything below. |
    | Secrets `<cluster>-pull-secret`, `<cluster>-ssh-key` | Copied from the credential into `namespace`. |
    | Secret `<cluster>-etcd-encryption-key` | `Agent` and `None` only; HyperShift creates its own on `KubeVirt`. |
    | HostedCluster `<namespace>/<cluster>` | Release image, `pullSecret`, `sshKey`, platform, `services`, `channel` and `dns.baseDomain` when set. `Agent` adds `agentNamespace`. `Agent` and `None` add `secretEncryption` with the etcd key. The release image follows `version` at once without `channel`, with `channel` once HyperShift lists it in `availableUpdates`, and never downgrades; otherwise the live image stays ([Upgrades](../guides/lifecycle.md#upgrades)). |
    | NodePool `<namespace>/<cluster>-<pool>` | `clusterName`, release image, platform, `management.upgradeType` (`Replace` on `KubeVirt`, else `InPlace`). |

    !!! warning "etcd encryption key"
        Generated once, while neither the key nor the HostedCluster exists. A deleted key is never regenerated: a new key cannot decrypt etcd. Restore it from backup.

=== "hive"

    | Object | Content |
    |---|---|
    | Namespace `<cluster>` | Holds everything below except the ManagedCluster. |
    | Secret `<cluster>-pull-secret` | Copied from the credential. |
    | Secret `<cluster>-creds` | Only the cloud keys Hive reads, copied from the credential. |
    | Secret `<cluster>-certs` | vSphere: `.cacert` from `cacertificate`. |
    | Secret `<cluster>-install-config` | `install-config.yaml` built from `hive.installConfig` and `hive.platform`. vSphere: the only place the vCenter login goes. |
    | ClusterDeployment `<cluster>/<cluster>` | `baseDomain`, `clusterName`, platform with `credentialsSecretRef` `<cluster>-creds`, `pullSecretRef`, `installConfigSecretRef`, release image, `installAttemptsLimit: 1` (a failed install is not retried). vSphere: `infrastructure` is `hive.platform.vsphere` with a blank login, plus `certificatesSecretRef` `<cluster>-certs`. |
    | ManagedCluster `<cluster>`, KlusterletAddonConfig | Every add-on on. |

=== "siteconfig"

    | Object | Content |
    |---|---|
    | Namespace `<cluster>`, Secrets `<cluster>-pull-secret`, `<cluster>-bmc` | Copied from the credential and `bmcCredential`. |
    | ClusterImageSet `lifecycle-<cluster>` | The release image. |
    | ClusterInstance `<cluster>/<cluster>` | The keys above, plus `clusterName`, `baseDomain`, `pullSecretRef`, `sshPublicKey`, templates, `clusterImageSetNameRef`, per node `hostName`, `bmcCredentialsName` `<cluster>-bmc` and node templates. `clusterType` follows the masters: 1 is `SNO`, an arbiter `HighlyAvailableArbiter`, else `HighlyAvailable`. `fips` becomes `installConfigOverrides: '{"fips":true}'`, `cpuPartitioning` `cpuPartitioningMode: AllNodes`. SiteConfig defaults `bootMode: UEFI`, `automatedCleaningMode: disabled`. |
    | KlusterletAddonConfig | Every add-on on ([Day-2 handoff](../concepts/lifecycle.md#day-2-handoff)). |

Three fields are read back from the live objects instead of from your values: the ClusterDeployment's `spec.provisioning.releaseImage` (`hive`), and the ClusterImageSet's `releaseImage` and the ClusterInstance's `sshPublicKey` (`siteconfig`). Hive rejects release image changes and SiteConfig most spec changes, so a `version` bump or a new `ssh-publickey` never reaches them, and a hand edit to the image set is kept. Those clusters upgrade through [`upgrade`](../guides/upgrades.md). Pull secret, cloud keys and BMC login are not read back: `credentials` re-copies them on every evaluation.

## Policy chains

The steps per engine, each named `<state>-<step>-<cluster>` and waiting for the one before it ([The step chain](../concepts/lifecycle.md#the-step-chain)).

**enforce** creates or patches (`musthave`), or deletes (`mustnothave`). **InformOnly** only reports; with `mustnothave` it is Compliant once the object is gone. The `hypershift` and `siteconfig` `ready` gates, while unsatisfied, put a `mustnothave` on the object they wait for, only to name it in the message; nothing is deleted. `hive` `ready` is a `musthave` on `spec.installed: true`.

`present-lifecycle-<cluster>`:

| Template | Mode | `hypershift` | `hive` | `siteconfig` |
|---|---|---|---|---|
| `guard` | InformOnly | NonCompliant, naming the object, while the [ownership check](#ownership-check) finds a foreign one | same | same |
| `credentials` | enforce | The Namespace and Secrets in [Generated objects](#generated-objects) | same | same. Fails on an empty BMC `username` or `password`. |
| `manifests` | enforce | `install.manifests` | same | same |
| `precheck` | enforce | Only with `install.precheck`, until the root object exists: creates its objects and waits for their `status` | same | same |
| `cluster` | enforce | Everything else in [Generated objects](#generated-objects); deletes each NodePool set `remove: true` | Everything else | same |
| `ready` | InformOnly | The HostedCluster's desired version and newest Completed version both equal `version`, every NodePool reports `version`, and every NodePool set `remove: true` is gone | `spec.installed: true` | `Provisioned` True and every host joined (Agent stage `Done`) or removed. Names the pending host's BareMetalHost while it exists, otherwise the ClusterInstance. |

`absent-lifecycle-<cluster>`:

| Template | Mode | `hypershift` | `hive` | `siteconfig` |
|---|---|---|---|---|
| `guard` | InformOnly | Same check | same | same |
| `detach` | enforce `mustnothave` | Deletes the ManagedCluster while the cluster is up, so the klusterlet cleans up | same | none: SiteConfig would re-create it |
| `detached` | InformOnly `mustnothave` | Waits for the ManagedCluster to go | same | none |
| `destroy` | enforce `mustnothave` | Deletes the HostedCluster; HyperShift deletes the NodePools and control plane | Deletes the ClusterDeployment; Hive deprovisions with `<cluster>-creds` (and `-certs` on vSphere) | Deletes the ClusterInstance; SiteConfig deletes what it rendered: BareMetalHosts, then ManagedCluster |
| `destroyed` | InformOnly `mustnothave` | Waits for the HostedCluster to go | Waits for deprovision | Waits for the ClusterInstance to go |
| `cleanup` | enforce `mustnothave` | Copied secrets, etcd key, `install.manifests`, `install.precheck` | Namespace `<cluster>`, `install.manifests`, `install.precheck` | Namespace `<cluster>`, ClusterImageSet, `install.manifests`, `install.precheck` |

Create templates are `musthave`: only the listed fields are compared, so fields HyperShift or Hive fill in never cause a fight, and nothing is removed. The ClusterInstance alone is `mustonlyhave`, because `musthave` matches list items by name, which ClusterInstance nodes lack: a changed node would be appended as a duplicate and a node could never be dropped. Its `metadataComplianceType: musthave` keeps the labels and annotations SiteConfig adds.

## Ownership check

Objects checked for the [marker](../concepts/lifecycle.md#ownership), in order. Only the first that exists counts.

| Engine | Checked | Carries no marker | Switching `engine` to it passes from |
|---|---|---|---|
| `hypershift` | HostedCluster `<install.namespace>/<cluster>` (no other namespace), ManagedCluster `<cluster>` | Copied Secrets | `hive`, `siteconfig` |
| `hive` | ClusterDeployment `<cluster>/<cluster>`, ManagedCluster `<cluster>` | Namespace `<cluster>` | none |
| `siteconfig` | ClusterInstance `<cluster>/<cluster>`, ManagedCluster `<cluster>`, ClusterDeployment `<cluster>/<cluster>` (SiteConfig would adopt it) | Namespace `<cluster>` | `hive` |

- The `hypershift` ManagedCluster, which the hypershift-addon creates without the marker, never counts once the HostedCluster exists.
- A marked ManagedCluster with no root object, as after a failed ClusterDeployment create, is owned.
- An unmarked object of the same name created after a destroy, with no root object left, is deleted by `cleanup` while the fleet file still sets `state: absent` ([Destroy](../guides/lifecycle.md#destroy), step 3).
- `manifests` skips the check: its objects are not tied to the cluster name, and it runs only after `credentials` has passed it.
- A passing `engine` switch finds the old engine's marked ManagedCluster, and the hub builds a second cluster. Other switches are refused: the new root object or the ManagedCluster exists unmarked.
- POLICY055 warns on a PR that changes `engine`, in the fleet file or a layer, or renames the root object: `install.namespace` on `hypershift`, or `metadata.name` or `metadata.namespace` under `install.hostedCluster` or `install.hive.clusterDeployment`.

## Immutable fields

Applies after create: `version` and `channel` on `hypershift`, NodePool `replicas`, new pools and `remove: true`, `siteconfig` worker add and remove, `install.manifests`, and the credential's contents. The engines reject changes to these, among others:

| Object | Immutable |
|---|---|
| HostedCluster | `services`, `platform`, `networking`, `etcd`, `issuerURL`, `controllerAvailabilityPolicy`, `fips`, `dns.baseDomain` once set. `secretEncryption` cannot be removed. |
| NodePool | `clusterName`, `platform.type`, `arch`, `management.upgradeType` |
| ClusterDeployment | Everything but `installAttemptsLimit`, `powerState`, `preserveOnDelete` and a few others. `hive.installConfig` changes reach the Secret, not the cluster. On vSphere all of `hive.platform.vsphere`. |
| ClusterInstance | Everything until the install completes. After: `extraAnnotations`, `extraLabels`, `suppressedManifests`, `pruneManifests`, `clusterImageSetNameRef`, and adding or removing workers. The chart never changes `clusterImageSetNameRef`. |

A change to any of these is denied and blocks every other change to that object until you revert it ([Immutable fields](../concepts/lifecycle.md#immutable-fields)).

- NodePool `upgradeType` or `arch`: add a new pool, remove the old one.
- Any `siteconfig` key on a live cluster, including a field of an existing worker: `unauthorized changes in immutable fields` (cluster keys) or `unauthorized change to …` (host keys). Only adding and removing workers is allowed.
- Any ClusterInstance spec edit before the install completes: `spec update not allowed during provisioning or cluster reinstalls`. After the install, SiteConfig accepts only the changes in the table, so revert, or destroy and build again. A new worker never hits this: the chart holds it back until the install completes.

!!! warning "ClusterInstance is `mustonlyhave`"
    A render change on an installed cluster is denied on every evaluation. A hand-set `spec.reinstall` keeps `present-cluster-<cluster>` NonCompliant the same way, and a SiteConfig webhook outage turns installed clusters NonCompliant until it returns ([why](../concepts/lifecycle.md#immutable-fields)).

## Troubleshooting

Check the Application for render errors first, then the first step that is not Compliant; the ones after it are Pending.

```sh
oc get applications.argoproj.io lifecycle-<cluster> -n openshift-gitops -o jsonpath='{.status.conditions}'
oc get policy present-lifecycle-<cluster> -n pstack                                  # overall Compliant/NonCompliant
oc get policy pstack.present-lifecycle-<cluster> -n local-cluster -o jsonpath='{range .status.details[*]}{.templateMeta.name}{": "}{.history[0].message}{"\n"}{end}'   # each step's message
oc get configurationpolicy -n local-cluster present-<step>-<cluster> -o yaml         # one step in full
```

Under a default-mode Global Hub, the steps run in the managed hub's namespace on that hub instead of `local-cluster` ([Global Hub](../guides/global-hub.md#lifecycle)).

| Symptom | Cause | Fix |
|---|---|---|
| No `lifecycle-<cluster>` Application after ~6 min | Fleet file not on the default branch; `hub` differs from the hub's `hubName`; hub has no `local-cluster`; ApplicationSet generation error | `oc get applicationset policystack-lifecycle -n openshift-gitops -o jsonpath='{.status.conditions}'` ([Fleet files](../concepts/overview.md#fleet-files)) |
| `guard`: `…: not built by lifecycle (no lifecycle.policystk.io/hub annotation); refusing to build it` (`refusing to detach it` or `refusing to destroy it` when absent). Other steps: `<Kind> <cluster> was not built by lifecycle …; refusing` | Imported, or built by hand or in the console; usually `hub` was added to an imported cluster's fleet file | Remove `hub`, `state` and `install`. Lifecycle never adopts a cluster it did not build ([Ownership](../concepts/lifecycle.md#ownership)). |
| `present-credentials` template error | Credential Secret missing | Create it. Without `pullSecret` the API rejects the pull secret. |
| Cluster has no SSH key, no error | `ssh-publickey` missing from the credential | Add it. |
| `hive`/`siteconfig` `present-credentials`: `because it is being terminated` | Namespace `<cluster>` from the last destroy still terminating | Wait until `oc get ns <cluster>` returns NotFound. |
| `present-precheck`: `Waiting for install.precheck to pass: …` | A check is running or failed, or no controller (OpenShift Pipelines, Resource Operator) watches that namespace | Read the object's status. A failed run stays failed ([When a check fails](../guides/lifecycle.md#when-a-check-fails)). |
| `present-cluster` API or webhook denial | A [fixed-at-create](#immutable-fields) key changed | Revert it. |
| Two clusters with the same name | `engine` changed and the [ownership check](#ownership-check) passed; or, on `hypershift`, a HostedCluster of that name in another namespace, so the ManagedCluster names collide | Destroy the new one; destroy before changing `engine` ([Changing `engine`](../concepts/lifecycle.md#ownership)). Keep HostedCluster names unique on the hub. |
| `hypershift` cluster built but no Day-2 Applications | `autoImportDisabled` in AddOnDeploymentConfig `hypershift-addon-deploy-config` | Remove it, or import by hand. |

??? failure "Hive: install failed"
    `present-ready` stays NonCompliant, ClusterDeployment shows `ProvisionStopped`. Read the installer log with `oc logs -n <cluster> -l hive.openshift.io/install=true -c installer`. Hive does not retry and provisioning fields are immutable: fix the values, [destroy](../guides/lifecycle.md#destroy) and build again. A cloud key missing from the credential is copied as an empty value and fails the install.

    `RequirementsMet` False with `InstallConfigValidationFailed`: the install-config and ClusterDeployment regions differ, through `hive.clusterDeployment` or an edit of `hive.platform` during install. Revert it.

??? failure "Hive: vSphere credentials rejected"
    ClusterDeployment `AuthenticationFailure` True: the hub could not log in to vCenter with `<cluster>-creds` and `<cluster>-certs`. Check for a wrong login, a trailing newline, a `cacertificate` that is not PEM, vCenter on a port other than 443, or no route from the hub. It can show briefly right after create while the trust bundle fills.

    `RequirementsMet` False, "install config does not contain username/password": the credential lacks `username` or `password`. `cluster` NonCompliant with `must specify vSphere vCenter`: the hub's Hive predates zonal vSphere support; upgrade MCE.

??? failure "Hive: deprovision stuck"
    `absent-destroyed` stays NonCompliant; ClusterDeployment shows `DeprovisionLaunchError`, or the ClusterDeprovision `AuthenticationFailure`. Fix the keys in `<cluster>-creds` (or `<cluster>-certs` on vSphere) directly: the absent Policy no longer copies the credential.

    `absent-destroy` NonCompliant with a webhook denial about protected delete (HiveConfig `deleteProtection: enabled`): `oc annotate clusterdeployment <cluster> -n <cluster> hive.openshift.io/protected-delete-`.

??? failure "SiteConfig: rejected, failed, never imported or paused"
    - Webhook denial on `present-cluster`, or ClusterInstance `Provisioned` False: read `oc get clusterinstance <cluster> -n <cluster> -o jsonpath='{.status.conditions}'` and the AgentClusterInstall. Destroy, fix, build again. A wrong ref, like `templateNamespace`, can be fixed by creating the missing object. For a hub-side problem, check `oc get policy -n pstack ready-cim-<hubName>` from the [`cim`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/cim) element, which reports whether the hub's provisioning services run.
    - Never imported: the hub cannot resolve `api.<cluster>.<baseDomain>`. Add the DNS record where the hub resolves it.
    - Deletion paused: the ClusterInstance has `clusterinstance.siteconfig.open-cluster-management.io/paused` because a rendered object (usually a BareMetalHost or the ManagedCluster) was not gone within 30 minutes. Fix what holds it, then remove the annotation.

??? failure "HyperShift: ManagedCluster stuck Terminating"
    `absent-detached` stays NonCompliant. A hosted cluster's klusterlet runs on the hub as Klusterlet `klusterlet-<cluster>`, and its cleanup waits for the guest to answer; ACM gives up after 5 minutes unreachable. If `oc get klusterlet klusterlet-<cluster> -o jsonpath='{.metadata.finalizers}'` shows `operator.open-cluster-management.io/klusterlet-hosted-cleanup` and the guest will not answer, remove that finalizer.

??? failure "HyperShift Agent: Machines stuck Deleting (destroy or NodePool scale-down)"
    Machines in the control-plane namespace `<namespace>-<cluster>` stay `Deleting`, and `PreTerminateDeleteHookSucceeded` reports `WaitingExternalHook`. Remove the hook:

    ```sh
    for m in $(oc get machines.cluster.x-k8s.io -n clusters-<cluster> -o name); do
      oc annotate "$m" -n clusters-<cluster> pre-terminate.delete.hook.machine.cluster.x-k8s.io/agentmachine-
    done
    ```

??? failure "Agent: stuck reclaiming"
    After destroy, Agents go to `reclaiming` while they reboot into discovery. One that cannot ends in `UnbindingPendingUserAction`: boot it from the discovery ISO by hand. Agents still holding the `agent.agent-install.openshift.io/ai-deprovision` finalizer block any new cluster that selects them.
