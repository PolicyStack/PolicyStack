# How PolicyStack works

PolicyStack configures OpenShift clusters from a Git repository, through Red Hat Advanced Cluster Management (ACM) governance policies. Nothing in your repository is applied to a managed cluster directly. You commit three kinds of files:

- a **fleet file** per cluster, `fleet/<cluster>.yaml`, which enrolls the cluster and picks the Git revision and values layers it reads;
- **values layers** under `values/`, plain Helm values files that turn elements on and set their options;
- **elements** under `stack/`, one Helm chart per product (cert-manager, MetalLB, OpenShift GitOps…) that turns those settings into ACM Policies.

Argo CD on the ACM hub renders each element once per cluster into Policies on the hub. ACM delivers each Policy to its one cluster and reports compliance back.

```mermaid
flowchart LR
  subgraph git["Your repository"]
    fleet["fleet/#lt;cluster#gt;.yaml"]
    vals["values/ layers"]
    stack["stack/#lt;element#gt;/"]
  end
  subgraph hub["ACM hub"]
    app["Application<br>#lt;element#gt;-#lt;cluster#gt;"]
    pol["Policies + Placement<br>in pstack"]
    rep["Replicated Policies<br>in #lt;cluster#gt;"]
  end
  spoke["Managed cluster<br>governance add-on"]
  fleet -->|"ApplicationSet policystack"| app
  stack --> app
  vals --> app
  app -->|"helm template, sync"| pol
  pol -->|"ACM: one cluster"| rep
  rep -->|"pulled, enforced or checked"| spoke
  spoke -.->|"compliance"| rep
```

Every element ships disabled except `upgrade`, which renders nothing until a fleet file sets `version` or `channel` or a layer sets `stack.upgrade.config.upstream`; merging a new `version` starts an OpenShift upgrade ([OpenShift upgrades](../guides/upgrades.md#the-upgrade-element)). A cluster gets an element when a layer it reads sets `stack.<elementKey>.enabled: true`, where the key is the element name in camelCase (`cert-manager` reads `stack.certManager`; [Layers](values.md#layers)).

!!! warning "Listing a layer applies it"
    A layer enforces every element it turns on as soon as the PR that lists it merges. Read a layer before listing it, or start with a [dry run](../guides/rollout.md#dry-run).

## How a change reaches a cluster

1. You merge a commit. A cluster pinned to a branch (`revision: main`) takes every commit to that branch. A cluster pinned to a tag or commit SHA takes nothing until its fleet file's `revision` changes.
2. For each Application `<element>-<cluster>` whose inputs changed, Argo CD runs `helm template` on `stack/<element>` at the cluster's revision with the cluster's [values cascade](values.md#order), syncs the result into the hub namespace `pstack`, and deletes objects that left the render ([ApplicationSets](architecture.md)).
3. The element's Placement selects exactly one ManagedCluster, and ACM copies each Policy into that cluster's namespace on the hub ([Placement and naming](policies.md)).
4. The governance add-on, ACM's policy controllers on the managed cluster, pulls the copy. Under `enforce` it creates or patches objects to match; under `inform` it only reports differences ([ACM policies in brief](acm.md)).

If a change doesn't arrive, check each stage in order: [When a change doesn't arrive](architecture.md#when-an-application-fails).

=== "Branch pin"

    ```yaml title="fleet/prod-east-1.yaml"
    revision: main
    ```

    A change merged to `values/clusters/prod-east-1.yaml` on `main` reaches the cluster within about 6 minutes ([Default branch only](#default-branch-only)).

=== "Tag pin"

    ```yaml title="fleet/prod-east-1.yaml"
    revision: v1.4.0
    ```

    Merge the change to `main`, tag it `v1.5.0`, then merge a second PR that sets `revision: v1.5.0`. Until then the cluster keeps rendering `v1.4.0`, so it changes only through a reviewed edit under `fleet/` ([Promoting and rolling back](../guides/rollout.md#promoting-and-rolling-back)).

## Fleet files

A fleet file enrolls one cluster and is named exactly like its ManagedCluster. Every hub's own ManagedCluster is called `local-cluster` by default, so that name can't tell hubs apart: a hub uses `fleet/hubs/<hubName>.yaml` instead, kept in its own directory so it can't collide with a managed cluster's file. `hubName` is the name you give it at install.

```yaml title="fleet/prod-east-1.yaml"
revision: main # (1)!
valueFiles: # (2)!
  - environments/prod.yaml
  - datacenters/dc1.yaml
  - platforms/aws.yaml
```

1.  Branch, tag or commit SHA that every Application of this cluster renders `stack/` and `values/` from.
2.  Layers under `values/`, lowest precedence first. `values/clusters/prod-east-1.yaml` is always added last without being listed.

The file decides whether the cluster gets Applications at all, the revision it renders and the layers it reads. Optional keys set the OpenShift version and channel, or have a hub build the cluster ([Fleet file keys](../reference/fleet.md#keys)).

A fleet file does not import a cluster. The cluster must exist in ACM and have joined, imported by you or built by the hub named in the fleet file's `hub:` key ([Cluster lifecycle](lifecycle.md)). A fleet file written ahead of an import takes effect when the cluster joins, with no further commit.

### Default branch only

The ApplicationSets read fleet files from the latest commit of the default branch; everything else is read at the revision the file names. The revision is a key inside the file, so the file has to come from one fixed branch, and only merges to the default branch can re-pin a cluster. It follows that:

- `fleet/` on any other branch does nothing, and subdirectories other than `fleet/hubs/` are ignored (`fleet/prod/prod-east-1.yaml` enrolls nothing).
- Changing the repository's default branch re-points every cluster. A cluster with no file on the new default branch loses its Applications.
- Deleting a fleet file deletes the cluster's Applications and their Policies. What the Policies created stays on the cluster unless a template sets `pruneObjectBehavior` ([Removal and pruning](removal.md)); a hub-built cluster keeps running, unmanaged.

A fleet file change lands within about 6 minutes: the ApplicationSet re-reads Git every 3 minutes, and Argo CD caches which commit a branch points to for 3 minutes. An [ApplicationSet webhook](https://argo-cd.readthedocs.io/en/stable/operator-manual/applicationset/Generators-Git/#webhook-configuration) makes it immediate, except the fix for a failed generation, which waits for the 3-minute retry. On a large hub it has a cost ([Webhooks](../reference/sizing.md#webhooks)).

### One bad fleet file stops the hub

!!! danger "A broken fleet file freezes generation"
    If one fleet file of a cluster on this hub fails to parse, lacks `revision`, or pins a revision that doesn't exist, ApplicationSet `policystack` fails: no Application for any cluster on the hub is created, updated or deleted until it is fixed. Existing Applications and Policies stay as they are.

    `policystack-lifecycle` parses every `fleet/*.yaml` before filtering by hub, so one unparseable file stops cluster lifecycle on every hub reading the repository. A file naming this hub without `revision` stops it on this hub. A `revision` that doesn't exist breaks only that cluster's `lifecycle-<cluster>` render.

Your repository's CI rejects these before merge ([CI workflows](../reference/ci.md)). It can't catch a pinned branch deleted after merge, so pin tags, commit SHAs or protected branches.

## The repository

You create your repository from an upstream release with the launcher ([Create your repository](../start/install.md#create-your-repository)) and point the hub at it at install. Upstream ships no fleet files, so nothing is configured until you add yours. Several hubs can share one repository; each acts only on the clusters it manages or builds ([Several hubs, one repo](architecture.md#several-hubs-one-repo)).

| Path | Owner | What it is |
|---|---|---|
| `fleet/`, `values/` | You | Fleet files and values layers. Every setting goes here. |
| `stack/<element>/` with a `.copier-answers.yml` | Upstream, until you edit it | A tracked element, copied from an upstream release no newer than the framework's. |
| `stack/<element>/` without one | You | An element you wrote or stopped tracking. |
| `install/`, `lifecycle/`, `lib/`, `tools/`, `.github/workflows/`, hooks, `mise.toml`, `/.copier-answers.yml` | Framework | The hub's install chart, the cluster lifecycle chart, policy-library, the validator and launcher, CI and lint hooks (`.pre-commit-config.yaml`). `mise.toml` pins tool versions, the validator binary included, and defines the [tasks](../reference/launcher.md#tasks). Don't edit. |
| `values.yaml` | Framework | Only `policyNamespace: pstack`. Changing it deletes and recreates every Policy ([Where Policies live](policies.md#where-policies-live)). |

`mise run update` merges a newer framework release, and the element updates you pick, into a branch you review and merge like any other change ([Upgrading PolicyStack](../guides/upgrading.md)). Upstream supports the framework and unmodified elements only ([Tiers](../reference/compatibility.md#tiers)): an element you edit is yours to merge on every update, so keep settings in `values/`.

## Words with more than one meaning

| Term | Meaning |
|---|---|
| The hub | The cluster running ACM, OpenShift GitOps and PolicyStack. ACM manages it as a cluster too, named `local-cluster` by default. |
| `hubName` | The hub's name in PolicyStack, set once in the bootstrap command. Picks `fleet/hubs/<hubName>.yaml` and `values/clusters/<hubName>.yaml` and names the hub's Applications ([The hub](architecture.md#the-hub)). |
| `hub:` in a fleet file | The `hubName` of the hub that builds and destroys that cluster. Absent for imported clusters ([Cluster lifecycle](lifecycle.md)). |
| `install/` | The chart Argo CD syncs on every hub: the ApplicationSets, `pstack` and RBAC ([Install chart](../reference/install.md)). |
| `install/operators` | A separate chart that installs ACM and OpenShift GitOps on a new hub ([Installation](../start/install.md)). |
| The `install` Policy | The Policy an element gets when it manages operators, such as `install-gitops-prod-east-1` ([How an element is built](elements.md#the-install-policy)). |
| `install:` in a fleet file | What a hub builds: engine, platform, nodes ([Lifecycle keys](../reference/lifecycle.md#install-keys)). |
| Release | The Helm release Argo CD gives each element on each cluster, `<element>-<cluster>`, or a PolicyStack release (a `vX.Y.Z` tag). |
| Compliance state | ACM's status of a Policy: `Compliant`, `NonCompliant` or `Pending` ([Compliance states](acm.md#compliance-states)). |
| The `compliance` element | Runs Compliance Operator scans and reports their results as its Policies' compliance state ([Compliance](../elements/compliance.md)). |

## Glossary

| Term | Meaning |
|---|---|
| Answers file | `.copier-answers.yml`: the upstream release copier copied, at the root for the framework and in each tracked element. |
| Application | Argo CD object that renders one source with Helm and syncs it to the hub: `<element>-<cluster>` or `lifecycle-<cluster>` ([ApplicationSets](architecture.md)). |
| ApplicationSet | Argo CD object that generates Applications from cluster secrets, fleet files and `stack/*` directories. |
| Cluster secret | Argo CD Secret listing one ManagedCluster, created by GitOpsCluster `argo-acm-importer-global` ([Cluster secrets](architecture.md#cluster-secrets)). |
| ConfigurationPolicy | Template listing objects that must, or must not, exist on the cluster ([ConfigurationPolicy](acm.md#configurationpolicy)). |
| Converter | `stack/<element>/converters/<policy>/<template>.yaml`: the directory creates a Policy, the file one template in it ([How an element is built](elements.md)). |
| Day-2 | Configuring a running cluster, imported or built. What elements do. |
| Element | Helm chart `stack/<element>/` that renders one product's Policies, configured under `stack.<elementKey>`. |
| `enforce`, `inform` | A Policy's remediation action: change the cluster to match, or only report ([inform, enforce and InformOnly](acm.md#inform-enforce-and-informonly)). |
| Engine | How a hub builds a cluster: `hypershift`, `hive` or `siteconfig` ([Cluster lifecycle](lifecycle.md)). |
| Fleet file | `fleet/<cluster>.yaml` or `fleet/hubs/<hubName>.yaml` on the default branch ([Fleet files](#fleet-files)). |
| Framework | Everything from upstream except elements, versioned `vX.Y.Z` ([Tiers](../reference/compatibility.md#tiers)). |
| Governance add-on | ACM's policy controllers on each managed cluster. |
| Layer | A values file under `values/` that a cluster reads ([Values cascade](values.md)). |
| Lifecycle | A hub building and destroying clusters from fleet files with `hub:`. |
| ManagedCluster | ACM's record of a cluster. The hub has a namespace of the same name holding its replicated Policies. |
| OperatorPolicy | Template that installs and upgrades one OLM operator ([OperatorPolicy](acm.md#operatorpolicy)). |
| Placement, PlacementBinding | ACM objects that choose clusters and bind Policies to them; each PolicyStack Placement selects one cluster ([Placement and naming](policies.md)). |
| Policy | ACM's unit of compliance: templates plus a remediation action. The root Policy is the one in `pstack`. |
| policy-library | The Helm library chart in `lib/policy-library`, aliased `stack`, that renders every element. |
| `pstack` | Hub namespace holding every Policy, Placement and PlacementBinding PolicyStack renders. |
| Render | Argo CD running `helm template` for one Application. A failure shows `ComparisonError` and changes nothing. |
| Replicated Policy | ACM's copy `pstack.<policy name>` in the cluster's namespace on the hub. Read a cluster's compliance there. |
| Revision | The branch, tag or commit SHA a fleet file pins. |
| Template | One entry in a Policy: a ConfigurationPolicy or OperatorPolicy. Not a Helm template. |
| Validator | `tools/validator`, which renders and checks everything in CI ([Validation](../develop/validation.md)). |
| Values cascade | The ordered values files Helm gets for one Application; later files win ([Order](values.md#order)). |
