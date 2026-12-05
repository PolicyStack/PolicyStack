# policy-library

Helm library chart that renders the ACM Policies, Placements and PolicySets of a PolicyStack
element. This README is the key reference. How an element uses it (discovery of
`converters/<policy>/<template>.yaml`, `.Config`, the install Policy, waiting and ordering) is in
[How an element is built](https://policystk.io/concepts/elements/); converter output shapes are in
[Writing an element](https://policystk.io/develop/elements/#converter-shapes).

## Usage

```yaml
# Chart.yaml
dependencies:
  - name: policy-library
    alias: stack
    version: "^4.0.0"                            # floor: the lowest 4.x the element needs
    repository: "file://../../lib/policy-library"  # relative to the element directory
```

```yaml
# templates/policy.yaml
{{- include "policy-library.render" . -}}
```

`alias: stack` makes Helm validate `.Values.stack` against `values.schema.json`; without it nothing is
validated. Unknown keys and wrong types fail the render:

```
stack:
- at '/myElement': additional properties 'enabeld' not allowed
```

Values live under `stack.<chartName>`, with the chart name camelCased (`node-feature-discovery` →
`nodeFeatureDiscovery`). Helm adds `stack.global`, so don't `range` over `.Values.stack`.

## Reference

Every key accepts `null`, which means unset. An arrow means "the first one set wins".

### Root

Set by PolicyStack's ApplicationSet and values cascade, outside `stack`.

| Key | Default | Description |
|---|---|---|
| `policyNamespace` | required | Namespace for every object |
| `selector.matchExpressions.<key>` | | Label expression (`key`, `operator`, `values`) for the Placement. A map, so layers merge |
| `placement` | | Extra `Placement.spec` ([Placement](#placement)) |
| `global.remediationAction` | | `inform` makes every Policy inform, overriding each template: a dry run for any layer. `enforce` fails the schema |
| `global.catalogSources` | | Map of `subscription.source` (defaulted or explicit) to the CatalogSource to use, e.g. `redhat-operators: cs-redhat-operator-index-v4-20` for an oc-mirror catalog |

### `stack.<element>`

| Key | Default | Description |
|---|---|---|
| `enabled` | `false` | Must be `true` for anything to render |
| `config` | | Element settings, read by converters as `.Config`. Not validated |
| `default.remediationAction` | `inform` | Fallback for `policies.<p>.remediationAction` |
| `default.severity` | `low` | Fallback for policy, template and operator `severity` |
| `default.categories`, `.controls`, `.standards` | none | Fallback compliance annotations. The library adds none of its own |
| `policies.<p>` | one per `converters/<p>/`, plus `install` with operators | [Policy options](#policiesp) |
| `operatorPolicies.<k>` | | [Operator options](#operatorpoliciesk). A map, so a layer can set one field of one operator |
| `policySets[]` | | `name`, `enabled`, `description`, `policies` (policy names) |
| `usePolicySetsPlacements` | `false` | Bind the PolicySets instead of the Policies |
| `disablePlacements` | `false` | Render no Placement or PlacementBinding |
| `suffixTemplateNames` | `false` | Append `-<cluster>` to every template name, for releases that all land on one cluster (the hub) |

### `policies.<p>`

| Key | Default | Description |
|---|---|---|
| `enabled` | `true` | `false` drops the Policy. A Policy with nothing enabled renders no Policy and no PlacementBinding subject |
| `description` | | `description` annotation |
| `remediationAction` | `default.remediationAction` → `inform` | `inform` or `enforce` |
| `severity` | `default.severity` → `low` | |
| `categories`, `controls`, `standards` | `default` → none | Compliance annotations |
| `disabled` | `false` | ACM-side `spec.disabled` |
| `dependencies` | | [Dependency entries](#dependency-entries), rendered into `Policy.spec.dependencies` |
| `orderManifests` | | Template names that render first, in this order; every template after them, then the operators, waits on the one before it. Each entry must be a template, listed once. Under `policies.install`, an `install` template with `waitForOperator` would deadlock and fails the render |
| `hubTemplateOptions.serviceAccountName` | | ServiceAccount that resolves `{{hub ... hub}}` lookups outside the policy namespace |
| `templates.<t>` | one per `converters/<p>/*.yaml` | [Template options](#policiesptemplatest) |

### `policies.<p>.templates.<t>`

| Key | Default | Description |
|---|---|---|
| `enabled` | `true` | `false` drops the template |
| `file` | `<p>/<t>` | Path under `converters/` without `.yaml`, or a list whose objects are concatenated |
| `config` | | Merged over the element `config` for this template's `.Config` |
| `description` | | `description` annotation |
| `remediationAction` | the Policy's | `InformOnly` only |
| `severity` | `policies.<p>` → `default` → `low` | |
| `complianceType` | `musthave` | `musthave`, `mustonlyhave`, `mustnothave`. Applies to every document of the template |
| `metadataComplianceType`, `recordDiff`, `recreateOption`, `objectSelector` | | Passed through to every document's `object-templates` entry |
| `namespaceSelector` | | For namespaced objects without a namespace |
| `pruneObjectBehavior` | | `None`, `DeleteIfCreated`, `DeleteAll` |
| `customMessage.compliant`, `.noncompliant` | | Quote them when they hold templates |
| `evaluationInterval.compliant`, `.noncompliant` | | Polling intervals |
| `disableTemplating` | `false` | Sets `policy.open-cluster-management.io/disable-templates`, for manifests whose `{{ }}` belongs to another engine. Documents only: on a raw list it fails the render |
| `waitForOperator` | | Operator key, or list. Waits on `install-<key>-status`. Fails the render if it names no enabled operator, or `policies.install` is disabled |
| `ignorePending` | `true` with `waitForOperator`, else `false` | Compliant while waiting on dependencies |
| `extraDependencies` | | [Dependency entries](#dependency-entries), rendered into the template's `extraDependencies` |

### `operatorPolicies.<k>`

Renders three templates into Policy `install`, after the install templates: `install-<k>-ns`,
OperatorPolicy `install-<k>` and `install-<k>-status`. They take the Policy's action and severity,
except the status check, which names no CSV and so only reports.

| Key | Default | Description |
|---|---|---|
| `enabled` | `true` | `false` stops managing the operator. It doesn't uninstall it |
| `namespace` | | Install namespace |
| `subscription.name` | required | Package |
| `subscription.channel` | | Channel |
| `subscription.source`, `.sourceNamespace` | `redhat-operators`, `openshift-marketplace` | Catalog |
| `subscription.startingCSV` | | First CSV to install. Set it when a pin isn't the channel head |
| `subscription.config` | | Subscription config (tolerations, env, ...) |
| `operatorGroup.name` | `subscription.name` | Set it to reuse an existing OperatorGroup (`global-operators` in `openshift-operators`): a second one in a namespace breaks OLM |
| `operatorGroup.targetNamespaces` | all namespaces | |
| `versions` | `[]`, follows the channel | Allowed CSV names, exact (`oadp-operator.v1.4.2`) |
| `upgradeApproval` | `Automatic` | `Automatic` or `None` (initial install only, never approves an upgrade). `subscription.installPlanApproval` fails the schema |
| `complianceType` | `musthave` | `mustnothave` uninstalls through `removalBehavior` and renders no `-ns` template |
| `removalBehavior` | ACM's | `operatorGroups`, `subscriptions`, `clusterServiceVersions`, `customResourceDefinitions` |
| `clusterMonitoring` | `false` | Labels the Namespace `openshift.io/cluster-monitoring: "true"` |
| `displayName` | `subscription.name` | CSV `spec.displayName` the status check matches |
| `description`, `severity` | | As for templates |
| `waitForOperator`, `ignorePending`, `extraDependencies` | | As for templates |

Pinning, bumping and uninstalling: [Operator versions](https://policystk.io/guides/operators/).

### Dependency entries

| Field | Default | Meaning |
|---|---|---|
| `name` | required | Name as written in values; the chart applies its naming rules |
| `kind` | `Policy` in `dependencies`, `ConfigurationPolicy` in `extraDependencies` | `Policy`, `ConfigurationPolicy`, `OperatorPolicy`, or any kind with `apiVersion` |
| `compliance` | `Compliant` | `Compliant`, `NonCompliant`, `Pending` |
| `policyRef` | the declaring policy | Policy owning a template-kind target |
| `element` | | Policy of another element on the same cluster: `<name>-<element>-<cluster>` |
| `release` | `.Release.Name` | Policy of an exact release: `<name>-<release>` |
| `raw` | `false` | Use `name` verbatim |
| `namespace` | `policyNamespace` for `Policy`, otherwise none | |
| `apiVersion` | from `kind` | |

For `kind: Policy`, `raw` wins over `release`, `release` over `element`. `element` takes the cluster
from `Release.Name` minus `<chart>-`, which is how PolicyStack's ApplicationSet names releases, and
fails the render otherwise. It is valid only for `kind: Policy`: template kinds live in each cluster's
namespace and carry no release suffix.

## Placement

Each release renders one Placement and, when something is bound, one PlacementBinding, both named
after the release in `policyNamespace`. A Placement only selects clusters from ManagedClusterSets bound
to `policyNamespace`. Every Policy sets `copyPolicyMetadata: false`, so ACM doesn't copy Argo CD
tracking metadata onto replicas.

| Key | Effect |
|---|---|
| `selector.matchExpressions.<key>` | The generated predicate's label selector |
| `placement.claimSelector`, `placement.celSelector` | ANDed with `selector`, e.g. `celSelector.celExpressions: ['managedCluster.metadata.labels["vendor"] == "OpenShift"']` |
| `placement.predicates` | ORed with the generated predicate. PolicyStack's validator fails any entry (POLICY041) |
| `placement.tolerations` | Default: tolerate `cluster.open-cluster-management.io/unreachable` and `unavailable`, so Policies stay bound while a cluster is disconnected. `[]` drops disconnected clusters |
| Any other `placement` key, such as `clusterSets` | Passed through to `Placement.spec` |

## Public API

Within a major, changes only by addition, and a patch may change output only to fix a bug. The full
rules are in [Compatibility](https://policystk.io/reference/compatibility/#policy-library-versions).
`lib/tests/` pins the output.

| Surface | Contract |
|---|---|
| Defines | `policy-library.render` (with the `.component` override), `policy-library.clusterSuffix` and `policy-library.enabled` (takes the entry, returns `"true"` or `""`). Every other `policy-library.*` define is internal and may change in any release. |
| Values | Every key in `values.schema.json`. A new key is a minor. |
| Converters | Discovery, `.Config` and the shape rules ([Converter shapes](https://policystk.io/develop/elements/#converter-shapes)). |
| Output | What existing values render. A new key may change output only when it is set, and a fix only where the output was a bug. |

## Compatibility

Floors match PolicyStack's: ACM 2.16 and Helm 3.18.4 (OpenShift GitOps 1.18). The chart lives in the
PolicyStack repo and ships with it: a change bumps `version` in `Chart.yaml` in the same PR, and an
element that needs the change raises its `^4.N.0` floor.

| Version | Change |
|---|---|
| 4.0.0 | Converter discovery, maps, defaults chain, shape detection |
| 4.1.0 | Fails the render when `policystack.libraryMajors`, which PolicyStack's install chart injects, is set and lacks the library's major |
| 4.1.1 | Public API wording matches PolicyStack's compatibility rules. No output change |
| 4.1.2 | Fails the render when `disableTemplating` is set on a raw list, which ACM would never evaluate |
| 4.1.3 | The `libraryMajors` failure message points at `installRevision` instead of `helm upgrade`. No output change |
| 4.1.4 | README becomes a key reference: drops the 3.x upgrade notes and the tutorial sections that restate the docs site, and marks `placement.predicates` as rejected by PolicyStack. No output change |
