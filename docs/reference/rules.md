# Validator rules

Every rule the validator (`tools/validator`) runs, by ID. You land here from a finding such as
`error POLICY033 [metallb] ...`, in your terminal or as an annotation on a PR line. What the
validator does, how to run it and how to read a finding: [Validation](../develop/validation.md).

`POLICYnnn` rules check element sources, values layers, fleet files and the render.
`RENDER000` means `helm template` itself failed, so no rule that reads the render ran for that
element and cluster: fix it first. `TEST` is not a rule: it marks an element test case whose result
doesn't match ([When a case fails](../develop/elements.md#when-a-case-fails)).

An `error` fails the run (exit 1) and with it the `ci` check, which blocks the merge
once your repository requires it ([Required checks](ci.md#required-checks)). A `warning` is reported
but passes. Rows marked `error/warning` say which case is which.

A finding points at the file and line to change. A rule that reads the render points at
the values layer that set the field, so a mistake in `values/` is reported there, not in the
element ([Reading the output](../develop/validation.md#reading-the-output)).

CI runs `make -C tools/validator validate`, whose flags are fixed in the
Makefile, so a PR can't skip a rule. `--skip`/`--only` work only when you run the binary by hand. The
one opt-out in the repo is POLICY037's: make the template `InformOnly`
([Destructive templates](../develop/validation.md#destructive-templates)).

??? info "Terms the table uses"
    | Term | Meaning |
    |---|---|
    | Element | A chart under `stack/` ([How an element is built](../concepts/elements.md)) |
    | Entry | A key under `policies`, `policies.<p>.templates` or `operatorPolicies` in an element's values |
    | Policy-template, sub-policy | A ConfigurationPolicy, OperatorPolicy or CertificatePolicy inside a Policy's `spec.policy-templates` ([ACM policies in brief](../concepts/acm.md)) |
    | Converter | A file under an element's `converters/`, rendered into a template |
    | Partial | A converter whose file or directory name starts with `_`: never a template on its own, only rendered when a template's `file` names it or another chart file reads it |
    | Values layer | A values file under `values/` that a cluster reads: listed in its fleet file's `valueFiles`, or its own `values/clusters/<cluster>.yaml` ([Values cascade](../concepts/values.md)) |
    | Cascade | The element's `values.yaml`, then the root `values.yaml`, then the cluster's layers in order; later files win ([Order](../concepts/values.md#order)) |
    | Fleet file | `fleet/<cluster>.yaml` or `fleet/hubs/<hub>.yaml` ([Fleet files](fleet.md)) |
    | Replicated name | `<namespace>.<Policy name>`, the name ACM gives the copy of a Policy in the cluster's namespace on the hub |
    | `InformOnly`, gate | A template `remediationAction` ACM never enforces. A gate is an `InformOnly` template other steps wait on |
    | Release | `<element>-<cluster>` (`<element>-<hubName>` on the hub): the Application and Helm release name. Policy and Placement names end with it |
    | PolicySet | An ACM object grouping Policies for reporting |
    | `object-templates-raw` | A ConfigurationPolicy's objects as one templated string, used when a converter's output starts with an ACM template or a list ([Converter shapes](../develop/elements.md#converter-shapes)) |
    | Fixture | A made-up fleet file in `tools/validator/testdata/clusters` the validator renders ([Fixtures](../develop/validation.md#fixtures)) |
    | Dry run | `global.remediationAction: inform` in a layer: every Policy reports instead of changing ([Dry run](../guides/rollout.md#dry-run)) |
    | Discovery | The API kinds the validator's fake cluster serves: Kubernetes and OpenShift built-ins, the operator kinds upstream elements look up, and the CRDs in the element's `schemas/` ([ACM templates](../develop/validation.md#acm-templates), [Schemas](../develop/elements.md#schemas)) |
    | Framework add-on | The part of ACM's governance add-on on the managed cluster that reads each Policy's templates ([ACM policies in brief](../concepts/acm.md)) |
    | Engine, component | A lifecycle builder (`hypershift`, `hive`, `siteconfig`), one `stack.<engine>` block in `lifecycle/values.yaml` ([Cluster lifecycle](../concepts/lifecycle.md)) |

## Rules

--8<-- "tools/validator/README.md:rules"

### Retired rules

A rule ID is never reused. These no longer run; a finding with one comes from an older validator. `--skip` and `--only` ignore them with a warning.

| ID | Checked | Now |
|---|---|---|
| POLICY003 | A policy-template name two elements share | POLICY002 |
| POLICY010 | A 3.x `policyRef` naming a missing or disabled Policy | policy-library 4 has no `policyRef` |
| POLICY020 | A 3.x `templateNames` entry without a converter | policy-library 4 has no `templateNames` |
| POLICY031 | `enable:`, `defaultPolicy:`, `default.disabled`, an `operatorPolicies` list and the policy-library 3.x shape | The chart's schema rejects each, so the render fails (RENDER000) |
| POLICY036 | A Policy whose `remediationAction` differs from one of its templates' | A template's own action is `InformOnly` or unset, which the chart's schema enforces |
| POLICY070 | `helm lint` on each element | RENDER000 renders every element. POLICY071 still lints `install/` |
| POLICY084 | An element test case that doesn't match | `validate` runs the cases and fails on any that doesn't match ([Tests](../develop/elements.md#tests)) |

## Fixing common findings

| Rule | Usual cause | Fix |
|---|---|---|
| RENDER000 | `helm template` failed | Read the Helm error under the finding. A `hint:` line names the usual cause: a values key the chart reads that no file sets. `dependencies not fetched` means `helm dependency update` could not package `lib/policy-library`: POLICY060 names the `Chart.yaml` fix |
| POLICY001 | A policy or template name too long for a 30-character cluster name | Shorten it ([Naming limits](../concepts/policies.md#naming-limits)) |
| POLICY002 | Two names collide on one cluster: two templates of one element, a template name two elements ship, or a Policy name two elements render. Element `b` with policy `x-a` and element `a-b` with policy `x` both render Policy `x-a-b-<cluster>`, which POLICY091 doesn't catch | Rename one policy or template. Give templates an element-specific name: ACM requires template names unique across every Policy on a cluster |
| POLICY011 | A typo in a dependency name, or a policy a fleet file turns on that depends on an element this repository doesn't have, such as `acm`'s `observability` on `odf` | Fix the name. For a missing element, add it ([Add elements](../start/install.md#add-elements)) or leave the policy off on every cluster |
| POLICY011 (warning) | A rendered Policy depends on a Policy no element renders for that cluster, such as `acm` `observability` on `odf` `ready` on a cluster with `odf` off, which includes an external-S3 hub that kept the default dependencies. ACM leaves it Pending | Turn the target policy on for that cluster, or replace `policies.<p>.dependencies` in a layer (for `acm` S3: `[{name: hub}]`) |
| POLICY021 | A file directly under `converters/`, or an unused partial | Move it to `converters/<policy>/<template>.yaml`, name it in a template's `file`, or delete it. A `_` partial must be named by a `file` or read by another chart file |
| POLICY022 | A converter reads `.Config.<key>` the element's `values.yaml` doesn't define | Add the key under `config:` with a default and a comment |
| POLICY030 | A `versions` entry or `startingCSV` that is a package name, has a capital letter or a typo | Write the full CSV name, such as `metallb-operator.v4.20.0-202511040000` ([Operator versions](../guides/operators.md)) |
| POLICY033 | `pruneObjectBehavior` on a template that isn't enforced or has a dependency | Remove `pruneObjectBehavior` or the dependency ([Removal and pruning](../concepts/removal.md)) |
| POLICY034 | `version` or `channel` in a values layer | Move it to the cluster's fleet file |
| POLICY035 | A typo in `values/`: a key nothing reads | Fix the key the message names |
| POLICY037 | `mustonlyhave` or `mustnothave` on an object OpenShift owns | `musthave`, or `InformOnly` ([Destructive templates](../develop/validation.md#destructive-templates)) |
| POLICY038 | A `subscription.source` that is not a default catalog | Fix the name, or declare it under `global.catalogSources` ([Disconnected clusters](../guides/disconnected.md)) |
| POLICY039 | A layer or fleet file still sets a key an element deprecated | Set the replacement the message names instead, before the version it names. A finding at an element's `values.yaml` is a malformed note: write it as `Deprecated: use <key>; removed in <version>` ([Deprecating a key](../develop/elements.md#deprecating-a-key-or-an-element)) |
| POLICY041 | `placement.predicates` in a values file | Remove it. To narrow, use `placement.claimSelector` or `celSelector`; to reach another cluster, list the layer in that cluster's fleet file ([Overriding the Placement](../concepts/policies.md#overriding-the-placement)) |
| POLICY042 | A values layer set a gate's `remediationAction`, or the whole entry, to null or `""` | Remove the override. To drop the gate, set `enabled: false` on it |
| POLICY050 | A broken fleet file | Fix the key the message names. `install.version` is an error whatever its value: use the top-level `version`. Set `installRevision` only in `fleet/hubs/`, as a quoted string |
| POLICY052 | A `revision` that doesn't resolve, a commit missing what the fleet file uses, one on a framework major the hubs don't render, or one newer than the `installRevision` of a hub that renders it. Or a hub's `installRevision` that doesn't resolve or predates `policystack-install` | Push the branch or tag first. The "upgrade element" is `stack/upgrade`: a fleet file setting `version` or `channel` needs a `revision` that has it. Locally, `main` means `origin/main` ([flags](../develop/validation.md#reading-the-output)). A newer release than a hub's install: move that hub's `installRevision` first, or merge the framework update for hubs without one ([Install chart](../guides/upgrading.md#install-chart)). An `installRevision` without `install/templates/install.yaml`: move it to a commit from PolicyStack 2.0 or later. Two or more majors older: move the `revision` forward ([Majors](../guides/upgrading.md#majors)) |
| POLICY053 | A fleet PR pins a commit that can't be loaded, doesn't render or fails a safety rule | Fix it on a branch, tag the fixed commit and pin that. The message names the rule and the file at the pinned commit |
| POLICY054 | A block added to the end of a file that already has that key, such as a second `stack:` to turn on one more element | Move the later block's keys under the first occurrence and delete the later key. Helm uses only the last `stack:`, so what the first one sets is ignored until you do |
| POLICY055 | A fleet PR that abandons, duplicates or destroys a cluster a hub built | Check the message is what you mean. To destroy a cluster, set `state: absent` alone and delete the fleet file once `absent-lifecycle-<cluster>` is Compliant ([Destroy](../guides/lifecycle.md#destroy)). To change `hub`, `install.engine` or `install.namespace`, destroy first. To delete a NodePool, keep its entry with `remove: true` ([Removing a NodePool](../guides/lifecycle.md#removing-a-nodepool)). Abandoning is deliberate: see [Abandon](../guides/lifecycle.md#abandon). Hub DR takeover changes no fleet file and does not trigger this rule |
| POLICY060 | A `Chart.yaml` copied from outside `stack/`, written by hand, or with a floor above `lib/policy-library` | Set what the message names. A floor above the library means the library change this chart needs is missing, or `lib/policy-library/Chart.yaml` `version` was not bumped with it ([Library changes](../contributing.md#library-changes)) |
| POLICY061 | A hand-run `copier copy` or `copier update` from a branch or commit instead of a release tag, into the wrong directory, or past the framework; or an element left on an older major than the framework | Delete the element and `mise run ps -- add` it again, or `mise run update`, which takes elements at the framework's tag and moves every element on a major. Never edit an answers file by hand ([Answers files](../guides/upgrading.md#answers-files)) |
| POLICY080 | A misspelled field or enum value in a rendered object | Fix the field the message names |
| POLICY081 | An ACM template that fails on an empty cluster, or a `lookup` of a kind the validator doesn't know (`one or more API resources are not installed`) | For an unknown kind, add its CRD to the element's `schemas/` ([Schemas](../develop/elements.md#schemas)). Otherwise see [ACM templates](../develop/validation.md#acm-templates) |
| POLICY082 | An optional piece turned on with an empty input map, so its Policy checks nothing | Give it its `config` input ([Profiles](../develop/validation.md#profiles)) |
| POLICY090 | `values.yaml` has no single `stack.<key>` matching the chart name in camelCase (`user-monitoring` → `userMonitoring`), so policy-library reads a different key and renders nothing | Rename the key. The engine part applies only to `lifecycle/` |
| POLICY092 | A layer turns on an element marked `deprecated: true` | Move to the element that replaces it, then remove `enabled: true` from the file the finding names |
