# Values cascade

Everything a cluster runs is set in plain Helm values files under `values/`, called layers. A cluster's fleet file names the layers it reads ([Fleet files](overview.md#fleet-files)), and Argo CD renders every element ([How an element is built](elements.md)) for that cluster with that ordered list. Later files win.

## Layers

A layer is any Helm values file under `values/`. A cluster reads a layer only when its fleet file lists it in `valueFiles`, as a path relative to `values/`. Nothing is matched by name, label or directory.

```yaml
# fleet/prod-east-1.yaml
revision: main
valueFiles:              # lowest precedence first
  - environments/prod.yaml
  - datacenters/dc1.yaml
  - platforms/aws.yaml
```

- **Directories are conventions.** By habit `environments/` holds what every cluster of an environment runs, `datacenters/` site settings (mirrors, DNS, base domain), `platforms/` the platform variant of the node elements and `install` defaults, `topologies/` node-layout facts, `tenants/` team workloads and `profiles/` ready-made element sets. The tooling reads none of these names: list `values/regions/emea.yaml` and it works the same way.
- **Only `values/clusters/<cluster>.yaml` is special.** It is appended to every cluster's list, always last, without being listed, so it overrides every shared layer. `<cluster>` is the fleet file's name (a hub uses its `hubName`, see [Order](#order)). Create it only for clusters that differ.
- **One file configures many elements.** Each element gets its own Application per cluster, `<element>-<cluster>`, which receives the full list and reads only its own `stack.<elementKey>` block plus the shared top-level keys.
- **Elements are off until a layer turns them on**, except `upgrade`, which renders nothing until the fleet file sets `version` or `channel` or a layer sets `stack.upgrade.config.upstream` ([OpenShift upgrades](../guides/upgrades.md#the-upgrade-element)). Inside an enabled element every policy, template and operator is on unless the merged values set `enabled: false` ([What renders](elements.md#what-renders)).

!!! info "Layers are read at the cluster's revision"
    Fleet files are read at HEAD of the default branch; layers and element charts at the fleet file's `revision` ([Default branch only](overview.md#default-branch-only)). An edit to a layer reaches only clusters that list it **and** pin a revision containing the commit. A cluster pinned to a tag or SHA doesn't see a later edit, not even to its own cluster file, until its pin moves ([Promoting and rolling back](../guides/rollout.md#promoting-and-rolling-back)).

## What goes in a layer

| Top-level key | Read by | What it does |
|---|---|---|
| `stack` | Elements | One block per element, keyed by the chart name in camelCase (`cert-manager` is `stack.certManager`). Holds `enabled`, `config`, `policies`, `operatorPolicies` and `default` ([How an element is built](elements.md)). |
| `global` | Elements and `lifecycle/` | Fleet-wide dry run and catalog remapping ([Global keys](#global-keys)). |
| `placement` | Elements and `lifecycle/` | Merged into every Placement they render ([Overriding the Placement](policies.md#overriding-the-placement)). Never set `placement.predicates`. A `claimSelector` guard in a layer a hub-built cluster lists also narrows its lifecycle Placement, so it must match the hub too. |
| `install` | `lifecycle/` only | Defaults for clusters a hub builds ([Install keys](../reference/lifecycle.md#install-keys)). Elements ignore it, so an imported cluster can list `platforms/aws.yaml` and its `install` block goes unused. |
| `policyNamespace` | Elements | Root `values.yaml` only: `pstack`, the hub namespace for every Policy. Leave it ([Where Policies live](policies.md#where-policies-live)). |
| `version`, `channel` | `upgrade` element | Fleet file only. The validator rejects them in a layer ([why](../guides/upgrades.md#how-it-works)). |
| `selector`, `policystack` | policy-library | Injected by the ApplicationSet ([Order](#order)). The validator rejects them in a layer; a merged `selector` would narrow every Placement. |

The validator rejects any other top-level key ([Validator rules](../reference/rules.md)). Element settings sit under `stack` because each element adds policy-library, the shared chart that renders the Policies, with `alias: stack`, so Helm checks that key against the library's [schema](#schema).

```yaml
# values/clusters/nonprod-west-1.yaml
stack:
  metallb:
    enabled: true            # turns the element on
    policies:
      addressing:
        enabled: true        # turns on a policy the element ships off
  userMonitoring:
    enabled: true
    config:
      prometheus:
        retention: 72h       # a converter setting
```

## Order

The `policystack` ApplicationSet ([ApplicationSets](architecture.md)) builds each Application's `spec.source.helm` from the fleet file; you never write it. Lowest precedence first:

=== "Managed cluster"

    Application `infra-nodes-prod-east-1`, from the fleet file above plus `channel: stable-4.20`:

    ```yaml
    valueFiles:
      - values.yaml                             # (1)!
      - ../../values.yaml                       # (2)!
      - ../../values/environments/prod.yaml     # (3)!
      - ../../values/datacenters/dc1.yaml
      - ../../values/platforms/aws.yaml
      - ../../values/clusters/prod-east-1.yaml  # (4)!
    valuesObject:                               # (5)!
      channel: "stable-4.20"                    # (6)!
      policystack:
        libraryMajors: [4]                      # (7)!
      selector:                                 # (8)!
        matchExpressions:
          name: {key: name, operator: In, values: ["prod-east-1"]}
    ```

    1.  The element's defaults, `stack/infra-nodes/values.yaml`. Paths are relative to the element directory.
    2.  The repo root `values.yaml`. It holds only `policyNamespace`; put fleet-wide settings in a layer, so a cluster can leave it out.
    3.  One entry per `valueFiles` entry, in list order. Nothing sorts them.
    4.  Always appended, always last. Skipped when it doesn't exist ([Missing files](#missing-files)).
    5.  Injected values. `valuesObject` outranks every file. Nothing else is injected: an element that needs the environment reads a key `environments/<env>.yaml` sets.
    6.  `version` and `channel`, only when the fleet file sets them ([OpenShift upgrades](../guides/upgrades.md)).
    7.  The policy-library majors this hub's `install/` supports. A revision built for another major fails its render with a `ComparisonError` that names the fix ([Library changes](../contributing.md#library-changes)). A plain `helm template` checks nothing.
    8.  Becomes the selector of every Placement the element renders, so its Policies reach this one cluster ([Placement](policies.md#placement)).

=== "Hub"

    The hub's own ManagedCluster is `local-cluster` by default on every hub, so the ApplicationSet uses `hubName` instead. It reads `fleet/hubs/<hubName>.yaml`, names the Applications `<element>-<hubName>` (`nfd-acm-dc1`) and appends `values/clusters/<hubName>.yaml`, never `clusters/local-cluster.yaml`. The injected `selector` still names the ManagedCluster, `local-cluster` unless the MultiClusterHub sets `localClusterName` ([The hub](architecture.md#the-hub)). The hub file lists shared layers only ([Hub file](../reference/fleet.md#hub-file)).

=== "Lifecycle"

    Only for clusters a hub builds. A fleet file that sets `hub` also gets Application `lifecycle-<cluster>`, which builds the cluster on that hub ([Cluster lifecycle](lifecycle.md)). It reads the same layers relative to `lifecycle/`, then `values/clusters/<fleet file name>.yaml` (the `hubName` swap never applies). `valuesObject` adds the fleet file's `hub`, `state` (`present` when unset), `version`, `channel` and `install` (`{}` when unset), and a `selector` that names the building hub, not the cluster ([Placement: Lifecycle](policies.md#lifecycle)). The fleet file's `install` outranks every layer and merges into their `install` key by key: `platforms/agent.yaml` sets the platform and credential, the fleet file adds `install.nodePools`.

    `lifecycle/` reads `install` and only the `stack` block of the engine `install.engine` picks (`stack.hive`, `stack.hypershift` or `stack.siteconfig`), so one cluster file holds both halves: `install` builds the cluster, `stack` configures it once imported. The schema still checks the whole `stack` key, so a typo in an element block fails the lifecycle Application too.

### Worked example

The layers for `prod-east-1` merge into this `stack.infraNodes`, trimmed:

```yaml
enabled: true                 # clusters/prod-east-1.yaml, default false
policies:
  aws:
    enabled: true             # platforms/aws.yaml, default false
  vmware:
    enabled: false            # platforms/aws.yaml and element default
  workloads:
    enabled: false            # element default
  restore:
    enabled: false            # element default
config:
  replicas: 1                 # clusters/prod-east-1.yaml, default 3
  zones:                      # clusters/prod-east-1.yaml, replaces default [] (lists replace, see Merge rules)
    - us-east-1a
    - us-east-1b
    - us-east-1c
  instanceType: m6i.2xlarge   # clusters/prod-east-1.yaml
  maxPods: 250                # element default
```

In `pstack` on the hub this renders Placement and PlacementBinding `infra-nodes-prod-east-1` and Policies `mcp-infra-nodes-prod-east-1`, `config-infra-nodes-prod-east-1`, `aws-infra-nodes-prod-east-1` and `ready-infra-nodes-prod-east-1`. `vmware`, `workloads` and `restore` render nothing ([Rendered names](elements.md#rendered-names)).

## Missing files

Every Application sets `ignoreMissingValueFiles: true`, because `values/clusters/<cluster>.yaml` is appended for every cluster and most have none. Argo CD therefore also skips a typo, or a file the pinned revision lacks.

!!! warning "A skipped file raises no error"
    The Application stays Synced and Healthy and renders from the remaining layers:

    - If the file turned something on, it never appears.
    - If it turned something off, the shared layer wins: a skipped `values/clusters/prod-east-1.yaml` with `remediations.enabled: false` leaves remediations from `environments/prod.yaml` enforcing.
    - If it changed a setting, the lower layer's value applies.

    CI catches most causes: a typo in a `valueFiles` entry, an entry the pinned revision lacks (both errors), and a `values/clusters/` file no fleet file reads (a warning) ([Validator rules](../reference/rules.md)).

To check by hand, compare what the Application lists with what the revision has. A listed `../../values/<path>` with no `values/<path>` was skipped:

```sh
oc get applications.argoproj.io infra-nodes-prod-east-1 -n openshift-gitops \
  -o jsonpath='{.spec.source.helm.valueFiles}'
git fetch origin
git ls-tree -r --name-only origin/main -- values/   # the fleet file's revision: branch, tag or SHA
```

## Merge rules

Helm merges the files in order:

- **Scalars:** the last file that sets the key wins.
- **Maps:** merge key by key, so a layer sets only what changes.
- **Lists:** replace whole. A layer restates every item it keeps.
- **Removing:** a higher layer can't take back a key. `null` doesn't restore the default; the converter sees no value (Helm 3.17+ keeps the null under `stack`, earlier versions delete the key). To drop a `policies`, `templates` or `operatorPolicies` entry, set `enabled: false`. To drop a `config` map entry, such as a MetalLB pool, move it out of the shared layer into the cluster files that need it.

That is why collections a layer must extend are maps keyed by name: `policies`, `templates`, `operatorPolicies`, and settings such as MetalLB's `ipAddressPools`. A list is restated whole:

```yaml
# values/datacenters/dc2.yaml: adds one registry to a list
stack:
  remediations:
    config:
      allowedRegistries:
        - mirror.dc2.example.com:8443
        - quay.io                    # the defaults, restated
        - registry.redhat.io
        - image-registry.openshift-image-registry.svc:5000
```

Common changes, each settable from any layer:

| Change | Key |
|---|---|
| Element on or off | `stack.remediations.enabled`. Off unless `true` |
| Policy on or off | `stack.remediations.policies.registries.enabled`. On unless `false` |
| Template on or off | `stack.gitops.policies.link.templates.argocd-console.enabled`. On unless `false` |
| Operator on or off | `stack.metallb.operatorPolicies.metallb.enabled`. `false` stops managing it; it stays installed ([Removal and pruning](removal.md)) |
| Report instead of enforce | `stack.infraNodes.default.remediationAction: inform` for one element, `policies.mcp.remediationAction` for one policy, `global.remediationAction` for everything ([Inform or enforce](elements.md#inform-or-enforce)) |
| Converter setting | `stack.<el>.config.<key>`, or `policies.<p>.templates.<t>.config.<key>` for one template. Keys are in the element's README |
| Operator versions | `stack.metallb.operatorPolicies.metallb.versions`, a list, so it replaces ([Operator versions](../guides/operators.md)) |

Turn a piece off with `false`, never `null`: null counts as unset, which turns a policy on and an element off ([What renders](elements.md#what-renders)).

## Schema

Helm merges every layer, then validates the result once against policy-library's [values.schema.json](https://github.com/PolicyStack/PolicyStack/blob/main/lib/policy-library/values.schema.json), which covers `stack` and `global`. A misspelled or mistyped library key fails the render:

=== "Helm 3.18.4 and earlier (OpenShift GitOps 1.18, CI)"

    ```text
    Error: values don't meet the specifications of the schema(s) in the following chart(s):
    stack:
    - certManager: Additional property enabeld is not allowed
    ```

=== "Helm 3.18.5 and later"

    ```text
    Error: values don't meet the specifications of the schema(s) in the following chart(s):
    stack:
    - at '/certManager': additional properties 'enabeld' not allowed
    ```

Argo CD shows `ComparisonError` and neither syncs nor prunes, so the hub keeps its Policies ([When an Application fails](architecture.md#when-an-application-fails)). Every element and `lifecycle/` validates the whole `stack` key, so one typo in a shared layer fails every Application that reads it. CI renders the same way, so it fails the pull request first.

!!! warning "Never set `skipSchemaValidation` on the ApplicationSet"
    Without the schema, `enabeld: false` merges silently and the policy you meant to turn off keeps enforcing. A `ComparisonError` that changes nothing on the hub is the safer failure.

The schema checks library keys only. The validator also checks every `.yaml` file under `values/` and the root `values.yaml`, listed by a fleet file or not. Name layers `.yaml`: Argo CD reads a listed `.yml`, but the validator skips it.

| Mistake | Caught by |
|---|---|
| Unknown key in an element (`stack.certManager.enabeld`) | Schema, validator |
| Wrong type for a library key (`enabled: "yes"`), or `global.remediationAction: enforce` | Schema |
| Unknown top-level or `global` key, unknown element (`stack.certManagr`), `global` nested under `stack` | Validator |
| `policies`, `templates` or `operatorPolicies` key that names nothing in the element (a `templates` key may instead set `file`) | Render, validator. The error names the fix ([Names that don't exist](elements.md#names-that-dont-exist)) |
| Top-level `config` key absent from the element's `values.yaml` | Validator |
| Deeper `config` keys, and the type of any `config` value | Nothing: `replicas: three` renders and fails later, in the converter or when ACM applies the object |

## Global keys

`global` is read by policy-library for every element and for `lifecycle/`, so one setting changes every Policy on the clusters that read the layer. Under `stack` it is ignored.

| Key | Effect |
|---|---|
| `remediationAction` | `inform` makes every Policy report instead of enforce, lifecycle Policies included, overriding element and policy settings ([Dry run](../guides/rollout.md#dry-run)). The schema rejects `enforce`, which would also enforce report-only checks such as readiness templates. To undo a shared layer's `inform` for one cluster, set `remediationAction: ""` in its cluster file. |
| `catalogSources` | Maps a CatalogSource name to its replacement, for every operator of every element ([Disconnected clusters](../guides/disconnected.md)) |

```yaml
global:
  remediationAction: inform
  catalogSources:
    redhat-operators: cs-redhat-operator-index-v4-20
```

## Example files

Upstream's [values/](https://github.com/PolicyStack/PolicyStack/tree/main/values) holds the example layers the docs and the validator's test fleet files use. Your `values/` starts with the files you picked at [install](../reference/launcher.md#install), which offers every file except those under `clusters/`, and they are yours: updates never merge into them, except an [upgrade step](../reference/launcher.md#upgrade-steps) that renames a key. Each file's header says what it sets and why; read it before you list or copy it.

!!! warning "The examples enforce"
    Listing a layer applies it on the next sync, and the elements it turns on enforce. Start a new cluster with an empty `valueFiles`, or set `global.remediationAction: inform` in its cluster file first.

??? info "What each example file holds"
    | File | Holds |
    |---|---|
    | `environments/prod.yaml` | Prod baseline: cert-manager, External Secrets, Compliance Operator, remediations (samples on, registry allowlist off), DNS |
    | `environments/nonprod.yaml` | Nothing |
    | `environments/hardened.yaml` | Compliance: STIG and NIST moderate, nearly every remediation applied. Listed after an environment. Reboots every node, more than once |
    | `datacenters/dc1.yaml` | `install.baseDomain` only, so nothing for an imported cluster |
    | `datacenters/dc2.yaml` | Registry allowlist through the dc2 mirror, where a cluster enables `remediations` |
    | `platforms/aws.yaml`, `vmware.yaml`, `baremetal.yaml` | The platform's node policies (clone MachineSets, or label nodes on bare metal) and `install` for Hive (AWS, vSphere) or SiteConfig |
    | `platforms/kubevirt.yaml`, `agent.yaml` | `install` only: `KubeVirt` with a 2-node `workers` pool, or `Agent` with no default NodePool |
    | `tenants/payments.yaml` | GitOps operator plus a payments team Argo CD |
    | `profiles/platform.yaml` | Six operators at their defaults ([Platform profile](#platform-profile)) |
    | `topologies/single-node.yaml` | Single-node settings for ACM and the image registry. Turns nothing on ([Topology layers](#topology-layers)) |
    | `clusters/acm-dc1.yaml` | The hub's own layer ([Hub file](../reference/fleet.md#hub-file)), with comments on handover and on which hub elements stay off and why |
    | `clusters/prod-east-1.yaml` | Infra nodes, machine health, user monitoring |
    | `clusters/hcp-agent.yaml` | `install`: hosted control plane service publishing. `stack`: guest MetalLB pool |
    | `clusters/nonprod-west-1.yaml` | Registry enforcement, MetalLB pool, user monitoring |
    | `clusters/aws-prod.yaml` | ODF to Loki chain. Rename to the real ManagedCluster name first |

    `tenants/payments.yaml`, `environments/hardened.yaml` and `clusters/aws-prod.yaml` are only key-checked until a fleet file lists them; render errors in them show up on that pull request.

### Topology layers

`topologies/single-node.yaml` turns no element on. It sets what an element needs on one node once another layer enables it: ACM `availabilityConfig: Basic`, and the image registry on one `ReadWriteOnce` `lvms-vg1` volume with one replica and the `Recreate` rollout, as Red Hat requires. Where those elements are already on, listing it changes them: an enabled registry moves from S3, its default, to a PVC on `lvms-vg1`, and a hub after handover switches its MultiClusterHub to `Basic`. Check the PR's [Render Diff](../reference/ci.md#render-diff). Compact and standard clusters need no topology layer: element defaults assume three control-plane nodes, and the node and storage element READMEs say how each behaves on a compact cluster.

!!! note
    The file configures `image-registry`, so your repository needs that element: `install` copies it with the file, otherwise the validator fails `stack.imageRegistry names no element`. On a new single-node hub, also pass the file to [Install the operators](../start/install.md#install-the-operators) so the MultiClusterHub starts on `Basic`.

### Platform profile

`profiles/platform.yaml` turns on six [preview elements](../reference/compatibility.md#element-stability) that need no Secret, disk, StorageClass or platform choice, at their defaults: `cert-manager`, `eso`, `nfd`, `node-maintenance`, `coo` and `logging`. Its header says what each does and what it leaves out. List it after the layers that describe the cluster or hub. To drop one for one cluster, set it off in the cluster file; its operator stays installed, unmanaged ([Removal and pruning](removal.md)).

??? warning "Failure cases"
    - It enforces on the next sync. Set `global.remediationAction: inform` in the cluster file first to preview ([Dry run](../guides/rollout.md#dry-run)). Under inform on a new cluster the six `install-<element>-<cluster>` Policies report NonCompliant, because nothing is installed. `ca-cert-manager-<cluster>` and `config-eso-<cluster>` depend on their install Policy and `ready-eso-<cluster>` on `config-eso-<cluster>`, so all three stay Pending.
    - On a disconnected cluster, mirror the six operators first: add the file to the fleet file in your working tree, without merging, and run `imageset` ([What to mirror](../guides/disconnected.md#what-to-mirror)). Otherwise each `install-<element>-<cluster>` stays NonCompliant.
