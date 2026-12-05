# Cluster lifecycle

Lifecycle lets a hub build and destroy clusters from their fleet files (`fleet/<cluster>.yaml`, [Fleet files](overview.md#fleet-files)). Add `hub`, `version` and an `install` block to a fleet file and merge to the default branch, the only branch fleet files are read from. The hub named by `hub` (its `hubName`, [Words with more than one meaning](overview.md#words-with-more-than-one-meaning)) builds the cluster with ACM's own installers and imports it. From then on the cluster gets Day-2 config (the element Policies that configure a running cluster) like any imported cluster. Set `state: absent` and the hub destroys it. A fleet file without `hub` is a cluster you build and import yourself; lifecycle never touches it.

Every key is in [Fleet file keys](../reference/fleet.md#keys) and [Lifecycle keys](../reference/lifecycle.md). Three rules matter for the model:

- `install` can come from any [values layer](values.md); the fleet file's `install` wins over every layer.
- `version` and `channel` go only in the fleet file. A layer value would upgrade every cluster that reads the layer, so CI rejects it ([why](../guides/upgrades.md#how-it-works)).
- `revision` pins the `lifecycle/` chart too, so a change to that chart reaches only clusters whose revision contains it.

PolicyStack adds no controller. The `lifecycle/` chart renders one ACM Policy, a Placement and a PlacementBinding. The install is done by components that ship with ACM and its multicluster engine (MCE): HyperShift, Hive, or SiteConfig. You create the credential Secret on the hub yourself. Procedures: [Building clusters](../guides/lifecycle.md).

## Pick an engine

`install.engine` picks the ACM component that builds the cluster. Never change it on an existing cluster: the hub can build a second cluster under the same name. Destroy first ([Changing `engine`](#ownership)).

| You want | `install.engine` | `install.platform` | Upgraded by |
|---|---|---|---|
| OpenShift on AWS, GCP, Azure or vSphere | `hive` | | [`upgrade`](../guides/upgrades.md#the-upgrade-element) element on the cluster |
| OpenShift on bare metal with a BMC | `siteconfig` | | [`upgrade`](../guides/upgrades.md#the-upgrade-element) element on the cluster |
| Hosted control plane, workers as VMs on the hub | `hypershift` (default) | `KubeVirt` | `lifecycle-<cluster>` on the hub, on a `version` bump |
| Hosted control plane, bare-metal workers | `hypershift` | `Agent` | same |
| Hosted control plane, workers you boot yourself | `hypershift` | `None` | same |

- **`hypershift`** creates a HostedCluster and NodePools. The control plane runs as pods on the hub, so the hub upgrades it. `install.platform` has no default.
- **`hive`** creates a ClusterDeployment, and Hive runs the OpenShift installer against your cloud or vCenter, set in `install.hive.platform`.
- **`siteconfig`** creates a ClusterInstance. SiteConfig boots your hosts through their BMCs and installs them with the assisted installer (`ai`, default) or from a seed image (`ibi`, single node).

## How a Policy builds a cluster

```mermaid
flowchart LR
  F[fleet/ocp-aws.yaml<br>hub: acm-dc1] --> A[Application<br>lifecycle-ocp-aws]
  A --> P[Policy<br>present-lifecycle-ocp-aws]
  P --> O[ClusterDeployment<br>on the hub]
  O --> H[Hive installs<br>the cluster]
  H --> M[ManagedCluster<br>imported]
  M --> D[Day-2 Applications]
```

1. On the hub whose `hubName` matches `hub`, ApplicationSet `policystack-lifecycle` creates Application `lifecycle-<cluster>` in `openshift-gitops`. It renders `lifecycle/` at the fleet file's `revision`.
2. The render is a Placement and PlacementBinding `lifecycle-<cluster>` and one Policy in `pstack`, the hub namespace that holds every PolicyStack Policy ([Where Policies live](policies.md#where-policies-live)): `present-lifecycle-<cluster>`, or `absent-lifecycle-<cluster>` when `state: absent`. Flipping `state` makes Argo CD delete one and create the other.
3. The Placement selects the hub's own ManagedCluster (`local-cluster` by default). The governance add-on on the hub evaluates the Policy against the hub's own API. Nothing is placed on the new cluster; it does not exist yet.
4. The Policy's steps create the engine's objects on the hub, and the engine builds the cluster.
5. ACM imports the finished cluster, and the Day-2 ApplicationSet takes over ([Day-2 handoff](#day-2-handoff)).

The cluster is built when `present-lifecycle-<cluster>` is Compliant. That says nothing about its Day-2 elements, which are separate Policies.

!!! warning "The hub must manage itself"
    The lifecycle ApplicationSet runs only on a hub registered as its own ManagedCluster, `local-cluster`, which ACM does by default. Without it no `lifecycle-<cluster>` Application appears and nothing reports an error. Check with `oc get managedcluster -l local-cluster`. Exception: a hub imported into Multicluster Global Hub in default mode, where the global hub builds for it ([Global Hub](../guides/global-hub.md#lifecycle)).

### Worked example

`fleet/ocp-aws.yaml`, reading upstream's example layer `values/platforms/aws.yaml`:

```yaml
# fleet/ocp-aws.yaml
revision: main
hub: acm-dc1
version: 4.20.8
channel: stable-4.20
valueFiles:
  - platforms/aws.yaml      # engine: hive, credential hive-credentials/aws, machine sizes
install:
  baseDomain: aws.example.com
  hive:
    platform:
      aws:
        region: us-east-2
```

renders on hub `acm-dc1`:

```text
Application openshift-gitops/lifecycle-ocp-aws
├ Placement, PlacementBinding pstack/lifecycle-ocp-aws    selects local-cluster
└ Policy pstack/present-lifecycle-ocp-aws                 enforce
  ├ present-guard-ocp-aws        InformOnly  refuses a same-named cluster it did not build
  ├ present-credentials-ocp-aws  enforce     Namespace ocp-aws; Secrets ocp-aws-pull-secret,
  │                                          ocp-aws-creds, ocp-aws-install-config
  ├ present-manifests-ocp-aws    enforce     install.manifests (none here)
  ├ present-cluster-ocp-aws      enforce     ClusterDeployment ocp-aws/ocp-aws, ManagedCluster ocp-aws,
  │                                          KlusterletAddonConfig ocp-aws/ocp-aws
  └ present-ready-ocp-aws        InformOnly  ClusterDeployment spec.installed: true
```

Hive then installs the cluster, about 45 minutes on AWS.

### Why Policies

Argo CD could apply a ClusterDeployment from Git, but a Policy evaluated on the hub can also:

- **Keep secrets out of Git.** `credentials` copies your hand-made credential (and, for `siteconfig`, BMC) Secret into per-cluster Secrets with `fromSecret`, an ACM template function that reads a Secret at evaluation time, so edits reach the copies on the next evaluation.
- **Run steps in order** and wait on the engine's status between them ([The step chain](#the-step-chain)).
- **Read live fields back**, such as the Hive release image, so a later `version` bump never hits an immutable field.
- **Refuse what it did not build**, checked in the same evaluation as each write ([Ownership](#ownership)).

No lifecycle template sets `pruneObjectBehavior`, the ACM setting that deletes a Policy's objects with the Policy ([Removal and pruning](removal.md)), so deleting a lifecycle Policy deletes nothing. Only `state: absent` destroys a cluster.

## The step chain

Each step is a ConfigurationPolicy inside the Policy, named `<state>-<step>-<cluster>`, such as `present-guard-hcp-kubevirt`. The cluster suffix is there because every lifecycle Policy lands on the same hub, and ACM requires template names to be unique per cluster. Each step waits for the one before it to be Compliant; until then ACM reports it Pending ([Waiting and ordering](elements.md#waiting-and-ordering)).

```mermaid
flowchart LR
  subgraph present
    pg[guard] --> pc[credentials] --> pm[manifests] --> pp[precheck] --> pcl[cluster] --> pr[ready]
  end
  subgraph absent
    ag[guard] --> ad[detach] --> adt[detached] --> ax[destroy] --> axd[destroyed] --> acl[cleanup]
  end
```

- **present**: `guard` refuses a same-named cluster lifecycle did not build ([Ownership](#ownership)). `credentials` copies the Secrets. `manifests` applies `install.manifests`, extra hub objects such as a MetalLB pool the cluster's API needs. `precheck`, only with `install.precheck`, runs your [pre-install checks](../guides/lifecycle.md#pre-install-checks) before the first build. `cluster` creates the engine's objects. `ready` waits for the install, or a HyperShift upgrade, to finish.
- **absent**: `guard` again. `detach` deletes the ManagedCluster while the cluster still runs, so ACM's agents clean up; `siteconfig` skips it, because SiteConfig owns the ManagedCluster. `detached` waits for it to go. `destroy` deletes the engine's root object, and the engine deletes the cluster. `destroyed` waits for the root object to go. `cleanup` deletes the copied Secrets or Namespace `<cluster>`, `install.manifests` and `install.precheck`, never your credential.

`guard`, `ready`, `detached` and `destroyed` are InformOnly gates. An enforced create or delete is Compliant as soon as the API accepts it, long before the engine finishes, so every step that hands work to an engine is followed by a gate that reads the engine's status. InformOnly is a template-level action ACM never enforces, even inside an enforced Policy ([ACM policies in brief](acm.md#inform-enforce-and-informonly)). `lifecycle/templates/policy.yaml` sets it on every gate after merging values, so no values layer can clear it. Per-engine detail: [Policy chains](../reference/lifecycle.md#policy-chains).

!!! info "NonCompliant during a build is normal"
    `present-ready-<cluster>` reports `Waiting for …` until the install finishes, and on `hypershift` during every upgrade; Argo CD shows `lifecycle-<cluster>` Degraded meanwhile ([Watching a build](../guides/lifecycle.md#watching-a-build)).

## Ownership

Lifecycle acts only on clusters it built, so adding `hub` to an imported cluster's fleet file can never patch or destroy it.

The `cluster` step writes the annotation `lifecycle.policystk.io/hub: <hubName>` (the marker) on the engine's root object, the object whose deletion destroys the cluster, in the same create:

| Engine | Root object | Also marked |
|---|---|---|
| `hypershift` | HostedCluster `<install.namespace>/<cluster>` | |
| `hive` | ClusterDeployment `<cluster>/<cluster>` | ManagedCluster `<cluster>` |
| `siteconfig` | ClusterInstance `<cluster>/<cluster>` | ManagedCluster `<cluster>`, through `extraAnnotations` |

Each evaluation checks the first of these that exists: the root object, then ManagedCluster `<cluster>`, then (`siteconfig` only) ClusterDeployment `<cluster>/<cluster>`, which SiteConfig would adopt. If it lacks the marker, it is foreign. Only that one object is checked, so a `hypershift` ManagedCluster, which the hypershift-addon creates without the marker, never counts once the HostedCluster exists. A marked ManagedCluster with no root object, as after a failed ClusterDeployment create, is owned.

On a foreign object, `guard` goes NonCompliant and names it. Every enforced step except `manifests` (whose objects are not tied to the cluster name, and which runs only after `credentials` has passed the check) repeats the check in the same evaluation and fails with `<Kind> <cluster> was not built by lifecycle (no lifecycle.policystk.io/hub annotation); refusing`, so a stale guard result can never let a step write or delete.

Only the key counts; the value records the hub that last wrote it, so a root object restored onto a new hub ([Hub disaster recovery](../guides/lifecycle.md#hub-disaster-recovery)) stays owned.

??? warning "Not marked: Namespace and hypershift Secrets"
    Namespace `<cluster>` and the `hypershift` Secrets carry no marker. A same-named Namespace or Secret created after a destroy, with no root object left, is deleted by a still-present `absent` Policy, so delete the fleet file once a destroy finishes. Only `install.namespace` is checked for a HostedCluster: a same-named HostedCluster in another namespace is not seen, and lifecycle builds a second one whose ManagedCluster name collides. Keep HostedCluster names unique on the hub.

!!! warning "Changing `engine`"
    The lookup starts at the new engine's root object, so it can miss an engine switch. Switching from `hive` to `hypershift` or `siteconfig`, or from `siteconfig` to `hypershift`, finds the old engine's marked ManagedCluster: the guard passes and the hub builds a second cluster under the same name while the first keeps running. Other switches are refused, because the new root object or the ManagedCluster exists without the marker. CI warns on a PR that changes the engine, in the fleet file or a layer, or anything else that renames the root object: `install.namespace` on `hypershift`, or a `metadata.name` or `metadata.namespace` under `install.hostedCluster` or `install.hive.clusterDeployment`.

## Immutable fields

Most `install` keys are fixed at create: the engine's API rejects changes to the fields they set. Changing one never rebuilds the cluster. The `cluster` step tries the update, the API denies it, and `present-cluster-<cluster>` goes NonCompliant with the API's message while the live object stays as it was. The update is all or nothing: while the denial stands, no other change to that object goes through either, including a `version` bump on a HostedCluster and every node change on a ClusterInstance. Revert the value, or destroy and build again. Which fields apply after create: [Immutable fields](../reference/lifecycle.md#immutable-fields).

`siteconfig` is the strictest. Its ClusterInstance is [`mustonlyhave`](acm.md#configurationpolicy), so the whole rendered spec must match, and SiteConfig refuses almost every change after install. A shared layer change or a new `revision` that renders the ClusterInstance differently is denied on every evaluation. Before moving a `siteconfig` cluster to a new `revision`, render both and compare the ClusterInstance.

## Destroy and abandon

**Destroy** removes the cluster: set `state: absent`. The absent chain detaches the cluster from ACM (its Day-2 Applications and Policies go with the ManagedCluster), deletes the root object so the engine tears the cluster down, then cleans up. It finds the cluster's objects through `install.engine`, so `install` and every layer that sets it must stay. The cluster is gone when `absent-lifecycle-<cluster>` is Compliant; then delete the fleet file, or set `state: present` to build a new cluster under the same name.

**Abandon** stops lifecycle without touching the cluster: delete the fleet file, or remove `hub`, `state` and `install` together. Application `lifecycle-<cluster>` and its Policy are deleted, and since nothing prunes, the cluster keeps running as an ACM ManagedCluster. Restoring the keys with the same `install` re-adopts it through the marker. Changing `hub` abandons the cluster on the old hub, and the new hub builds a second one.

Procedures, what each engine leaves behind and what CI checks: [Destroy](../guides/lifecycle.md#destroy), [Abandon](../guides/lifecycle.md#abandon).

## Day-2 handoff

A built cluster gets Day-2 config exactly like an imported one. The ManagedCluster appears: on `hypershift` the hypershift-addon creates it and runs the cluster's klusterlet (ACM's agent) on the hub; on `hive` the `cluster` step created it and ACM imports it once Hive marks the install done; on `siteconfig` SiteConfig created it. Once the cluster has joined, the Day-2 ApplicationSet pairs it with the same fleet file and creates one `<element>-<cluster>` Application per element ([ApplicationSets](architecture.md)), so a cluster still installing gets no Day-2 Applications.

`hive` and `siteconfig` render their own KlusterletAddonConfig with every add-on on. SiteConfig's stock one turns off the application manager, which ACM needs to create the cluster's Argo CD secret.
