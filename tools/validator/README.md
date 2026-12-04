# policystack-validator

CI-friendly validator for PolicyStack ACM-policy charts.

Renders every element under `stack/` for a set of fixture fleet files, walking
the same values cascade that `install/templates/appset.yaml` applies at runtime,
and runs structural checks against the result. `lifecycle/` (override with
`--lifecycle-dir`) is checked like an element but rendered only for fleet files
that set `hub`, with the fleet file appended to the cascade the way
`install/templates/lifecycle.yaml` passes it in `valuesObject`.

## Usage

```sh
go build -o bin/policystack-validator ./cmd/policystack-validator
./bin/policystack-validator --repo-root ../..
```

In CI:

```sh
./bin/policystack-validator --repo-root . --github
```

Two words the rest of this file uses:

- **Render**: the Placements, PlacementBindings and Policies `helm template` writes for one element
  and one fleet file.
- **Evaluated objects**: the objects those Policies' ConfigurationPolicies would apply on the
  cluster, after the validator resolves their ACM templates the way ACM does (POLICY081).

Most people use the make targets, which run the binary with the right flags from the repository
root:

| Target | Use it to |
|---|---|
| `make validate [ELEMENT=<chart>] [BASE_BRANCH=<branch>]` | Run every check, as CI does ([What `validate` runs](https://policystk.io/develop/validation/#what-validate-runs)) |
| `make preview ELEMENT=<chart> [CLUSTER=<name>] [PREVIEW=<dir>] [OBJECTS=<file\|dir>] [LAYER=<file>,...]` | See the render and the evaluated objects of one element ([Preview](https://policystk.io/develop/validation/#preview)) |
| `make test-element [ELEMENT=<element>] [CASE=<case>]` | Run the element test cases ([Tests](https://policystk.io/develop/elements/#tests)) |

`preview` variables:

- `CLUSTER`: one fixture or fleet file. With it, preview prints the render and the evaluated
  objects; without it, it renders every one and prints only the paths it wrote.
- `PREVIEW`: where to write, relative to `tools/validator`. Default: a new temporary directory,
  which is not deleted.
- `OBJECTS`: objects the managed cluster holds, so a converter that uses `lookup` shows what it
  does on a real cluster. On the default empty cluster every lookup finds nothing. Pass a file or a
  directory of `.yaml` files; `oc get <kind> -o yaml` output works as is.
- `LAYER`: comma-separated values files applied after every other values file for this run, the
  last one winning. `ELEMENT=lifecycle` ignores it.
- `OBJECTS` and `LAYER` paths are relative to the repository root, not to `tools/validator`.

`test-element` runs each case under `stack/<element>/tests/<case>/` that has an `expected.yaml` or
`absent.yaml`. `ELEMENT` limits it to one element and `CASE` to one case name. It runs RENDER000,
POLICY081 and POLICY084 only, and fails on any finding of the three, warnings included. It also
fails when `ELEMENT` or `CASE` match no case. Cases under `lifecycle/` are not run.

Flags, for running the binary by hand:

| Flag | Does |
|---|---|
| `--element <chart>` | Checks and renders one chart. Rules that read every element still run, but report only this one |
| `--cluster <name>` | Renders one fleet file |
| `--render-dir <dir>` | Writes each render to `<dir>/<fleet file path without .yaml>/<chart>.yaml` |
| `--evaluate` | Needs `--render-dir`. Also writes `<chart>.evaluated.yaml` beside each render: the evaluated objects |
| `--objects <file\|dir>` | Objects the managed cluster holds while templates resolve, for POLICY081, `--evaluate` and `--expect`. A file, or a directory whose top-level `*.yaml` files are read. A `kind: List` is fine. Each object needs `apiVersion`, `kind` and `metadata.name` and may appear once. The hub never holds them, so a `lookup` in a hub template doesn't find them |
| `--expect <dir>` | Needs `--element`. Compares the evaluated objects with the test case in `<dir>` (POLICY084) |
| `--base-branch <branch>` | `make validate BASE_BRANCH=<branch>` passes it. See below |

`--base-branch`: POLICY052 resolves a `revision` naming that branch to `HEAD`, and POLICY053
compares fleet files with it unless `--default-branch` (or `DEFAULT_BRANCH`) names another. A
repository with no `origin` remote needs it, since otherwise a branch resolves only as
`origin/<branch>`.

`resolve-revision` prints the commit Argo CD renders for a fleet file's `revision`, resolved as
POLICY052 does. Exit 1 when it does not resolve. `render-diff.sh` uses it:

```sh
./bin/policystack-validator resolve-revision --branch main --at <merge commit> -- v1.4.0
```

## Rules

<!-- --8<-- [start:rules] -->

| ID         | Severity | What it catches |
|------------|----------|-----------------|
| POLICY001  | error    | A rendered Policy or PolicySet whose ACM-replicated name `<ns>.<name>-<release>` is over 63 characters, or a policy-template (ConfigurationPolicy, OperatorPolicy with its `-ns`/`-status` templates, CertificatePolicy) whose `metadata.name` is. Reads the render, so a values layer that adds an entry is caught, and points at the last cascade file setting the entry, else at its converter |
| POLICY002  | error    | Duplicate policy-template `metadata.name` WITHIN one element, such as template `b-c` of policy `a` and template `c` of policy `a-b`. A template only `converters/` declares is reported at its converter |
| POLICY003  | error    | Two different elements render a policy-template with the same name. ACM requires template names to be unique across every Policy on a cluster, so template `ns-monitoring` of policy `install` in two elements is rejected on-cluster with "Template name must be unique". Covers disabled entries and the `-ns`/`-status` templates an operatorPolicy generates |
| POLICY011  | error/warning | dependency reference that can never be satisfied: unknown `dependencies`/`extraDependencies` target, unknown `element:`, `element:` on a template kind, `waitForOperator` naming no `operatorPolicies` entry, or a target policy policy-library never emits (no template or operator). Disabled entries count, since a layer may turn them on. The exception is an `element:` naming an element missing from `stack/`: it is reported only when some fleet file's Helm render holds the Policy declaring it with that dependency, so Helm decides what `enabled` means and which layer's `dependencies` win (anchors, merge keys, `null`, YAML 1.1 `no`/`off`). A copy can leave out the elements its disabled policies name, and with no fleet files nothing renders, so nothing is reported. With `--cluster`, only that fleet file's render counts. Also a warning, from the renders: a Policy, or one of its templates, that depends on a policy of an element under `stack/` that no element renders for that fleet file, which ACM leaves Pending. Not reported with `--element`, which renders one element only, or for a fleet file with a failed render |
| POLICY021  | warning  | A converter policy-library never renders: a `.yml` file, a `.yaml` file no template renders (a top-level file no `templates.<t>.file` names, or `converters/<p>/<t>.yaml` replaced by the template's own `file`), or a partial (a path segment starting `_`) that no `file` names and no other chart file mentions by name |
| POLICY022  | error    | A converter reads a top-level config key missing from the element's `values.yaml`, which renders as null: `.Config.<key>` or `.Values.stack.<el>.config.<key>`, from `$` too, or `$v.<key>` with `$v` bound to either. `.Config` also takes the keys of `templates.<t>.config` of each template rendering the converter, or of any template in a `_` partial no template renders (pulled in with `tpl`). Only Helm actions count, not escaped ACM templates. Nested keys are not checked |
| POLICY030  | error/warning | Invalid enum: severity / remediationAction / complianceType / upgradeApproval (`None` or `Automatic`), in `default`, `policies.<p>` and `policies.<p>.templates.<t>`, whose `remediationAction` is only `InformOnly`. In `operatorPolicies` entries also: `subscription.installPlanApproval` set, a `versions` entry or `subscription.startingCSV` that is not a valid CSV name (templated entries skipped, comma-separated `versions` entries split), and a `name:` key, which is ignored (warning) |
| POLICY031  | error/warning | values keys policy-library never reads: `enable:` (element renders nothing) and `defaultPolicy:` (metadata silently dropped) are errors, `default.disabled` a warning. Also flags the policy-library 3.x shape (a `policies` list, `configPolicies` or `toggles`: run `tools/migrate-4.0.py`) and `operatorPolicies` as a list. A 3.x chart is still rendered (RENDER000) but no other rule runs on it |
| POLICY032  | error/warning | `stack.<el>.operatorPolicies` in a values layer: a key the element's `values.yaml` does not define, a list, or any POLICY030 operator problem. Reported once per layer file |
| POLICY033  | error/warning | A rendered ConfigurationPolicy's `pruneObjectBehavior` other than `None`: an invalid value, an effective `remediationAction` other than `enforce` (the Policy's overrides the template's unless it is `InformOnly`; skipped on a dry run, `global.remediationAction`), or any dependency (the template's `extraDependencies`, from `waitForOperator`, `extraDependencies` or `orderManifests`, or the Policy's `dependencies`), since ACM deletes the template whenever the dependency is unmet. `DeleteAll` is a warning |
| POLICY034  | error    | Top-level `version` or `channel` in a values layer: only the fleet file sets them. Reported once per layer file |
| POLICY035  | error    | A key in the root `values.yaml` or a file under `values/` that nothing reads: an unknown top-level or `global` key, a `stack` key that names no element, an element key policy-library's schema rejects (reported here at the layer; RENDER000 reports it once per element at its `values.yaml`), a `policies` key that names no policy of the element (a `policies` key, a `converters/` directory or `install`), a `templates` key that names no template of its policy and sets no `file`, or a top-level `config` key missing from the element's `values.yaml`. Checks every file, used by a fleet file or not |
| POLICY037  | error/warning | A rendered ConfigurationPolicy object-template that is `mustonlyhave` or `mustnothave` on an object OpenShift owns: ConfigMap `openshift-config/user-ca-bundle`, Secret `openshift-config/pull-secret`, ClusterVersion `version`, Proxy and Image `cluster` (`config.openshift.io`), or a Namespace starting `openshift-` or `kube-`. Enforced, it replaces or deletes platform state. `musthave` is not covered. Skips an `InformOnly` template, one annotated `validator.policystk.io/allow-destructive: <reason>`, and a `mustonlyhave` on a `config.openshift.io` object with `metadataComplianceType: musthave` whose whole `spec` is one `object-templates` string that starts by binding `$spec` to the same object's live spec, never reassigns it, and ends by outputting it. Keeping the other fields is up to that template. `object-templates-raw` is read with its ACM template actions removed, so every branch counts; raw that is then not YAML is a warning |
| POLICY038  | error    | An `operatorPolicies` `subscription.source` (`redhat-operators` when unset), in an element's `values.yaml` or a values layer, that is not `redhat-operators`, `certified-operators`, `community-operators`, `redhat-marketplace` or a `global.catalogSources` key in any layer. OLM finds no such CatalogSource, so the operator never installs. Templated values are skipped |
| POLICY039  | warning  | A values layer or fleet file sets a key whose description in an element's or `lifecycle/`'s `values.yaml` (the comment block directly above it, as `tools/doc-generator.py` reads it) says `Deprecated: use <key>; removed in <version>`. The finding names the replacement and the version that removes the key, which keeps working, and known to POLICY035, until then. A `Deprecated:` note in any other form is reported at the `values.yaml`. Checks every layer file, used by a fleet file or not |
| POLICY040  | error    | `policySets[].policies[]` names no policy of the element |
| POLICY041  | error    | A rendered Placement with more than one predicate, as `placement.predicates` in any values file renders. ACM ORs predicates, so the cluster's Policies reach every cluster any of them selects, clusters pinned to other revisions included |
| POLICY042  | error    | A template the element's or `lifecycle/`'s `values.yaml` sets `InformOnly` that renders with another action, as when a values layer sets its `remediationAction`, or the whole entry, to null or `""`. Under an enforce Policy a `mustnothave` gate then deletes the object it only reports on |
| POLICY050  | error    | Invalid fleet file: YAML error, unknown key, missing or empty `revision`, `revision`, `hub`, `state`, `version`, `channel` or `valueFiles` entry Argo CD reads as a number or boolean, `valueFiles` entry that is null, listed twice, or not a file under `values/`; `version` that is not `x.y.z`, `install.version`; `installRevision` outside a hub file, or read as a number or boolean; empty `hub`, `version`, `channel` or `installRevision`, `hub` with no `hubs/<hub>.yaml`, `hub` naming the cluster itself, `hub` in a hub file, `state` other than `present`/`absent`, `install` that is not a map, `state` or `install` without `hub`, or a cluster that sets `hub` whose name is not a DNS label |
| POLICY051  | error    | Two siteconfig nodes on one hub with the same `bootMACAddress` or `bmcAddress` (scheme aside), across fleet files that are not `state: absent`: two BareMetalHosts would drive one server |
| POLICY052  | error/warning | A fleet file's `revision`, resolved in git as Argo CD does (tag, `origin` branch, then a 5 to 40 character commit SHA; a PR's base branch is the merge commit), that does not resolve or whose commit lacks `stack/`, `lifecycle/converters/_hypershift/` (or the pre-4.0 `hypershift/`) when `hub` is set, an upgrade element when `version` or `channel` is set, or a `valueFiles` entry, which Argo CD skips. A hub file's `installRevision` that does not resolve, or whose commit has no `install/templates/install.yaml` (it predates the install pointer). In a copier copy (a root `.copier-answers.yml`), also a revision whose `.copier-answers.yml` records a framework release newer than the install chart of the hub that renders it, or more than one major older. A hub runs `install/` at its hub file's `installRevision`, else `HEAD`. A hub file renders on its own hub, a fleet file with `hub` on that hub, and an import-only file on any hub, so it fails only when no hub's install can render it. A revision without the file predates the copy and is not checked. A `values/clusters/<name>.yaml` no fleet file reads is a warning. Needs git history (`fetch-depth: 0`). `make validate` runs it on `fleet/` only |
| POLICY053  | error/warning | The commit a changed fleet file pins fails validation. For each fleet file that differs from the default branch (`--default-branch`, else `--base-branch`, else `HEAD`) and pins a commit other than `HEAD`, the validator renders that commit's tree with the fleet file from the working tree and runs this binary's rules on it. RENDER000, POLICY037, POLICY041 and POLICY042 there are errors, as is a commit that can't be read or loaded. Any other rule's error is a warning, so a rule newer than the commit can't block a rollback to it. Warnings there are left out, and POLICY050, POLICY051, POLICY052 and POLICY071 are covered by the run on the working tree. Needs git history. `make validate` runs it on `fleet/` only |
| POLICY054  | warning  | A key set twice in one mapping of the root `values.yaml`, a file under `values/` or a fleet file, at any depth, flow mappings and list items included. Helm reads values files and Argo CD's git files generator reads fleet files with `sigs.k8s.io/yaml`, which keeps the last occurrence and silently drops the earlier ones with everything under them: a second top-level `stack:` block discards everything the first one set, so an element only the first one turned on is off and Argo CD deletes its Policies. Reported at each later occurrence, naming the line of the first. Until they are merged, the rules that look a key up in a layer or fleet file (POLICY032, POLICY035, POLICY038, POLICY039, POLICY051, POLICY092) see the first occurrence, the one that is dropped. A fleet file's top-level keys are left to POLICY050, which reports a duplicate as an error. Checks every layer file, used by a fleet file or not |
| POLICY055  | warning  | A PR edit that abandons, duplicates or destroys what a hub built. For each fleet file that sets `hub` without `state: absent` on the default branch (`--default-branch`, else `--base-branch`, else `HEAD`), the validator compares that cluster with the working tree: the fleet file deleted or its `hub` removed (abandoned), `hub` changed (abandoned on the old hub, built again on the new one), the engine's root object renamed by `install.engine`, `install.namespace` (`hypershift`), or a `metadata.name` or `metadata.namespace` under `install.hostedCluster` or `install.hive.clusterDeployment` (built again, or refused, beside the old one; with `state: absent`, the old one is never destroyed), `state: absent` (destroyed), and for `hypershift` a `nodePools` entry dropped (orphaned), set `remove: true` (deleted, or kept by a `revision` whose `lifecycle/` predates `remove`), or its `remove: true` dropped while a layer still sets the pool (created again). A file already `state: absent` is reported only when the root object changes while it stays absent, so the absent Policy no longer finds it; deleting it is the last step of a destroy. A layer's null `install` or `nodePools` drops the pools below it, as Helm does; one in the fleet file changes nothing, as the ApplicationSet strips it. A revision naming the PR's base branch compares with that branch's tip. Each side reads `install` from the chart defaults, the root `values.yaml`, its `valueFiles` and `values/clusters/<cluster>.yaml`, at the commit its `revision` resolves to then, and its fleet file, as Argo CD merges them. The finding points at the line that sets the new value. Needs git history. `make validate` runs it on `fleet/` only |
| POLICY060  | error    | A chart's `Chart.yaml` does not take policy-library from this repo: it must have exactly one dependency, `policy-library` with `alias: stack`, `repository: file://<path to lib/policy-library>` and a caret floor (`^4.N.0`) that `lib/policy-library/Chart.yaml` `version` satisfies. Helm reports a wrong repository or floor only as `can't get a valid version`, and a wrong alias not at all; the finding says what to change |
| POLICY061  | error    | A copier answers file that records the wrong release. The root `.copier-answers.yml` `_commit` must be a release tag `vX.Y.Z`. A `stack/<element>/.copier-answers.yml` must have `element: <element>` and a `_commit` release tag no newer than the root's (semver order, prereleases included) and on the same major: update the framework first, and after a framework major update every element to it. Copied from a branch or commit instead of a tag, copier records `git describe` output such as `v1.2.0-3-gabc1234`, which POLICY052 can't read. A directory without an answers file is not checked, and without a root answers file the order is not checked |
| POLICY070  | error    | `helm lint` non-zero |
| POLICY071  | error    | `install/`, which the pointer ApplicationSet `policystack-install` renders on every hub: `helm lint` fails, an empty `hubName` or `gitRepo` does not fail the install, `policyNamespace` differs from the root `values.yaml`, an ApplicationSet (or its Application template), GitOpsCluster or Placement lacks `velero.io/exclude-from-backup: "true"`, an `install/` object lacks `argocd.argoproj.io/sync-options: Prune=false,Delete=false`, ApplicationSet `policystack-install`, `policystack` or `policystack-lifecycle` is missing, the pointer lacks `preserveResourcesOnDeletion: true` or does not read `fleet/hubs/<hubName>.yaml` at `HEAD` of `gitRepo`, or `install/operators` does not render the ACM and GitOps operators and a MultiClusterHub from the element values, with policy-library's defaults for keys they omit. The ApplicationSets are also evaluated as Argo CD does. The pointer's Application, for each hub file: a name other than `policystack`, a `targetRevision` other than `installRevision` (else `HEAD`), a path other than `install`, a `repoURL` other than `gitRepo`, a `releaseName` other than `policystack`, prune on or selfHeal off, a finalizer, `ServerSideApply=true`, no positive `retry.limit`, or a `valuesObject` other than exactly `gitRepo` and `hubName`. The `policystack` and `policystack-lifecycle` Applications, over the fleet files: a name, or an injected `version`, `channel`, `hub`, `state` or `install`, that differs from what the validator renders |
| POLICY080  | error/warning | A rendered object that fails its CRD, checked as the API server would: an unknown field, a value outside an enum such as `remediationAction: enforec`, or a wrong type. Covers Policy, Placement, PlacementBinding and PolicySet, then each `policy-templates[].objectDefinition` (ConfigurationPolicy, OperatorPolicy, CertificatePolicy) with `InformOnly` read as `inform`, as the framework addon does. Findings name the values entry, without a cluster. A kind with no CRD is one warning per element |
| POLICY081  | error/warning | An escaped ACM template ACM would fail to resolve. The validator resolves it the way ACM does: hub templates (`{{hub ... hub}}`) first, then managed-cluster templates. The managed cluster is empty, or holds the `--objects`; the hub never holds them. Errors: an undefined function in any branch, a failed call such as `index` on nil, a hub lookup outside the policy namespace without `hubTemplateOptions.serviceAccountName`, a `lookup` of a kind the validator's fake cluster doesn't know, or output with `<no value>` or an object without `apiVersion`/`kind`. The fake cluster knows the Kubernetes and OpenShift built-in kinds, the operator kinds upstream elements look up, the CRDs in the element's `schemas/` and the kinds of the `--objects`. A kind known only from `--objects` still fails `validate`, which passes none: declare it in `schemas/`. A lookup that finds no object is not a failure. Warning: a `schemas/` that doesn't load (a file that isn't a v1 CRD, a CRD without `group`, `names.kind` or a `scope` of `Namespaced` or `Cluster`, or the same CRD twice); the element is checked without it. Findings name the sub-policy without its cluster suffix and carry no cluster, so a broken template reports once |
| POLICY082  | error    | A rendered Policy whose every template is a ConfigurationPolicy with no objects (`object-templates-raw` empty or `[]`, or no `object-templates`). ACM reports it Compliant without checking anything; policy-library renders `[]` when a converter renders nothing, as when the map it ranges over is empty. A Policy with only some empty templates passes |
| POLICY084  | warning  | An element test case (`--expect`, `make test-element`) the evaluated objects don't satisfy: an `expected.yaml` entry no applied object matches, or an `absent.yaml` object that is applied with any `complianceType`. Matching: same `complianceType` (default `musthave`), `apiVersion`, `kind`, name and namespace (any namespace when the entry sets none), and the object contains every field the entry lists (extra fields and list order don't matter; `"1"` doesn't match `1`). An entry's `template` limits it to that ConfigurationPolicy's objects. An object `skipObject` drops, or one whose template looks up an object the cluster lacks, counts as not applied. Also reported: a case file that is not one YAML list, an entry without `apiVersion`, `kind` or `metadata.name`, an unknown key in an `expected.yaml` entry, and a `template` the render doesn't hold. An unknown `template` is reported alone: the other entries are compared once it is fixed. Findings point at the entry's line. A warning under `make validate`; `make test-element` exits 1 on it |
| POLICY090  | error    | `Chart.yaml` name → camelCase mismatch with single key under `stack:`. For a chart whose `values.schema.json` has an `install.engine` enum (`lifecycle/`), a `stack:` key that is not an engine or an engine with no `stack:` key. Every other check then runs on each engine's component, and each fixture renders the one its `install.engine` selects |
| POLICY091  | error    | An element name equal to another's, or starting with another's followed by `-`. Release names join element and cluster with `-`, so `a` on cluster `b-c` and `a-b` on cluster `c` would share one Application and its Policies. `lifecycle/` takes part, which reserves `lifecycle` |
| POLICY092  | warning  | `stack.<key>.enabled: true` for an element whose `Chart.yaml` sets `deprecated: true`, in the root `values.yaml`, a file under `values/`, or the element's own `values.yaml` (on for every cluster). The element still renders; a later major removes it. `helm template` prints the flag only on stderr, which Argo CD discards. Checks every layer file, used by a fleet file or not |
| RENDER000  | error    | `helm template` failed, or `helm dependency update` did. A chart whose dependencies were not fetched is not rendered, since Helm would use any `charts/` archive of the dependency, whatever its version. Reported once per chart |

<!-- --8<-- [end:rules] -->

## Fixtures

`testdata/clusters/` holds the example fleet files, laid out like `fleet/`:
`<cluster>.yaml` for spokes and `hubs/<hubName>.yaml` for hubs. The file name is
the cluster name, so a hub renders as its `hubName`. The `valueFiles` entries
drive the cascade in list order (matches `appset.yaml`).

| Fixture | Covers |
|---|---|
| `prod-east-1`, `nonprod-west-1` | Import-only spokes: a `channel` pin, and a `version` and `channel` upgrade |
| `hubs/acm-dc1` | The hub the `hcp-*` fixtures name |
| `hcp-kubevirt` | KubeVirt hosted cluster, defaults from `values/platforms/kubevirt.yaml` |
| `hcp-agent` | Agent hosted cluster with two NodePools, `channel` and `values/clusters/hcp-agent.yaml` |
| `hcp-retired` | `state: absent`, the destroy chain |
| `hive-aws` | Hive cluster on AWS, defaults from `values/platforms/aws.yaml` |
| `hive-retired` | Hive `state: absent` |
| `sno-edge` | SiteConfig single-node cluster, defaults from `values/platforms/baremetal.yaml` |
| `bm-ha` | SiteConfig three masters and a worker, VIPs, static network |
| `sno-retired` | SiteConfig `state: absent` |
| `name-budget-30-characters-long` | The 30-character cluster name every element must fit (POLICY001) |

Override with `--fixtures-dir`, for example `--fixtures-dir fleet` to check a
real fleet. Other files are ignored, `.yml` included.

### Baseline values

`policy-library` dereferences `.Values.selector.matchExpressions` without a
`hasKey` guard. In production the ApplicationSet injects `selector` in
`valuesObject`. Outside Argo CD nothing injects it, so the cascade lacks
`selector` and helm panics.

Pass `--extra-values testdata/baseline.yaml` (or your own file) to inject a
default `selector` into every cascade. The shipped baseline sets a permissive
`Exists` selector that will render but not match any real cluster. It is not
applied to `lifecycle/`, which ships its own `selector`.

The validator never injects `policystack.libraryMajors`, so policy-library's
major check does not run here. `TestTemplatePatch` checks instead that the
install chart lists the major of `lib/policy-library`.

```sh
./bin/policystack-validator --extra-values tools/validator/testdata/baseline.yaml --repo-root .
```

`--render-dir <dir>` also writes each render to `<dir>/<fleet file path without .yaml>/<chart>.yaml`,
a failed one as `# RENDER000:` comments. CI diffs two of these trees on PRs (`render-diff.yml`).

### Profiles

`--all-on` turns on every element and all its policies, templates and operators, `tools/sample-element`
included with `--include-sample-element`, so POLICY081 reaches every converter. It is built at run
time from `stack/`, so a new element needs no entry. `make validate` runs every rule on it, so an
enabled template needs its input map or POLICY082 fails: `testdata/inputs.yaml` holds those inputs
and is layered over it. Each file in `testdata/profiles/` is a further run, alone over the baseline:
`variants.yaml` holds what the all-on run cannot set at the same time. `TestProfileCoverage` fails
for a converter with ACM templates that no run renders.

## Required tools

- `helm` (required)
- `curl`, only for `make crds`, which refreshes the committed CRDs in `crds/` after a pin changes
