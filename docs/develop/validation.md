# Validation

The validator, `policystack-validator`, renders every element (a Helm chart under `stack/`,
[How an element is built](../concepts/elements.md)) the way Argo CD will, then checks the sources
and the result against the [validator rules](../reference/rules.md). CI runs it on every PR
(the `validate` job of [CI](../reference/ci.md#policy-validate)). It is a Go program built from
`tools/validator` upstream; your repository gets no Go source, only the release binary `mise.toml`
pins. It exists because most PolicyStack mistakes are silent, or show up late on a managed cluster:

| Mistake | Without the validator | Rule |
|---|---|---|
| A typo in a [fleet file](../reference/fleet.md)'s `valueFiles` | Argo CD skips the missing file: the layer silently drops | POLICY050, POLICY052 |
| A second `stack:` block at the end of a values layer | Helm keeps the last one: what the first turned on is off | POLICY054 |
| A converter reads a `config` key nobody set | It renders `null`, not an error | POLICY022 |
| `remediationAction: enforec` inside `policy-templates` | The hub accepts it; the managed cluster fails it | POLICY080 |
| A broken ACM template (the escaped `{{ "{{" }} ... {{ "}}" }}` parts of a converter) | `helm template` never runs it; ACM fails it later | POLICY081 |
| A Policy name too long | ACM rejects a hub copy over 63 characters, so it fails only for long cluster names ([Naming limits](../concepts/elements.md#naming-limits)) | POLICY001 |

## What it checks

The validator never connects to a cluster. Upstream it renders **fixtures**, made-up fleet files
([Fixtures](#fixtures)); in your repository it renders your fleet files. For each element and fleet
file it builds the values cascade the ApplicationSet builds ([Order](../concepts/values.md#order))
and runs `helm template`, with the Helm 3.18.4 the hub's Argo CD runs built into the validator. For a fleet file that sets `hub` it also renders `lifecycle/`, the chart a
hub builds clusters with, as release `lifecycle-<cluster>` ([Cluster lifecycle](../concepts/lifecycle.md)).

| Phase | Runs | Reads | Rules |
|---|---|---|---|
| Chart | Once per element | The element's own `Chart.yaml`, `values.yaml` and `converters/` | POLICY021, 022, 040, 090 |
| Cluster | Once per element and fleet file | The render of that cascade, so a layer that turns a template on is checked like the element's own `values.yaml` | POLICY001, 030, 033, 034, 037, 041, 042, 050, 080, 081, 082, RENDER000 |
| Repo | Once | Every element, file under `values/` and fleet file, `install/`, the copier answers files, the commits changed fleet files pin | POLICY002, 011, 035, 038, 039, 051, 052, 053, 054, 060, 061, 071, 091, 092 |

A file under `values/` that no fleet file lists is only key-checked: the Repo rules that read the
file itself (POLICY035, 038, 039, 054, 092) run on it, but nothing renders it. Its render errors and
Cluster rules show up on the pull request that first lists it. Upstream, the fixtures are the fleet
files, so `tenants/payments.yaml`, `environments/hardened.yaml` and `clusters/aws-prod.yaml` are only
key-checked.

!!! note "Where the render can differ from the hub's"
    The validator also embeds the ACM template engine, and Go links one version of each library, so
    Helm's `int`, `int64` and `semverCompare` use newer libraries than the Helm 3.18.4 binary on the
    hub. Two inputs give a different result: a decimal string, where `int64 "1.5"` is `1` in the
    validator and `0` on the hub, and `!=` against a prerelease, where
    `semverCompare "!=1.2.3" "1.2.4-beta"` is `false` in the validator and `true` on the hub. The
    elements PolicyStack ships use neither.

## Running it

You need `make`, `git` and the tools `mise install` puts on your `PATH`: Helm and
`policystack-validator` ([Your workstation](../start/install.md#your-workstation)). There is no Go and
no build step. The validator runs offline: the [CRD schemas](#crd-schemas) are committed, and
policy-library comes from `lib/policy-library` in the same checkout.

```sh
mise run preview metallb --cluster nonprod-west-1 # (1)!
mise run validate --element metallb # (2)!
mise run validate # (3)!
```

1.  One element for one fleet file, printed ([Preview](#preview)). The element is the chart name
    (`stack/<name>`). `--cluster` is the fleet file's name without directory or `.yaml`:
    `--cluster acm-dc1` for `hubs/acm-dc1.yaml`.
2.  Every rule, for one element. Findings that belong to no element (POLICY052, POLICY071) don't
    show. Repo-wide rules such as POLICY091 still read every element.
3.  Every rule, as CI runs it. Run it before you open a PR, and after every update (`mise run update`
    does). It passes `BASE_BRANCH=main` so a fleet file pinned to `main` resolves to your working
    branch; with another default branch, `BASE_BRANCH=prod mise run validate`.

| Task | Runs |
| ---- | ---- |
| `validate [--element <chart>]` | [Test cases, then your fleet](#what-validate-runs) |
| `test [--element <chart>] [--case <case>] [--print]` | Only the [test cases](elements.md#tests): all, one chart's, or those whose `name` is `<case>`. `--print` prints each case's evaluated objects. A filter that matches no case fails |
| `preview <chart> [--cluster <name>] [--objects <file\|dir>] [--layer <file>,...]` | [Preview](#preview) |

`mise run <task> --help` lists the flags. The tasks run the `validate`, `test-element` and `preview`
targets of `make -C tools/validator <target>`, with the same settings as variables (`ELEMENT`,
`CLUSTER`, `OBJECTS`, `LAYER`, `CASE`, `PRINT=1`); `deps` runs `helm dependency update` for every
chart that uses policy-library, which `validate` does anyway. `build`, `fixtures`, `test`, `lint`,
`fmt`, `tidy`, `ci` and `crds` maintain the validator itself and run upstream only
([Validator targets](../contributing.md#validator-targets)). Findings print as GitHub annotations
only when `GITHUB_ACTIONS` is set, as GitHub Actions sets it; everywhere else as text.

!!! note "Every run packages your `lib/policy-library`"
    Each run starts with `helm dependency update` on each chart, ignoring the repositories you added
    with `helm repo add`. It packages `lib/policy-library` into the chart's `charts/`, so the render
    uses the library in your checkout even when its version hasn't changed. When the library doesn't
    satisfy the chart's `version` floor, RENDER000 reports the element unrendered and POLICY060 says
    what to change.

### Preview

`preview` shows what one element would do to one cluster: which Policies the hub receives, and which
objects each Policy creates, changes or deletes on the managed cluster once ACM fills in its ACM
templates. Use it while you write an element, before `validate`.

```sh
mise run preview metallb --cluster nonprod-west-1
```

In your repository `--cluster` names one of your fleet files: `prod-east-1` for
`fleet/prod-east-1.yaml`, `<hubName>` for `fleet/hubs/<hubName>.yaml`. Upstream, where this page's
examples come from, it names a [fixture](#fixtures).

| | |
|---|---|
| **Renders** | The cluster's cascade and [injected values](#injected-values), with the element switched on (`stack.<key>.enabled: true`, `<key>` being the element's name in camelCase). Only that switch is forced: a policy, template or operator that ships `enabled: false` stays off unless a layer, such as a [`--layer`](#cluster-objects-and-extra-values) file, turns it on |
| **Checks** | Only RENDER000 and POLICY081, so it prints output for an element `validate` would fail |
| **Writes** | Into a new temporary directory, kept after the run, or an empty `<dir>` set as `PREVIEW=<dir> mise run preview ...` (relative to `tools/validator`; preview prints every `.yaml` under it, leftovers included): `<cluster>/<element>.yaml`, the Placement, PlacementBinding and Policies Argo CD applies to the hub, and `<cluster>/<element>.evaluated.yaml`, the [evaluated objects](#the-evaluated-file). A hub's `<cluster>` is `hubs/<hub>` |
| **Prints** | With `--cluster`, both files, the evaluated one first. Without it, it renders every fleet file and prints only the paths |

`mise run preview my-element` previews the [sample element](elements.md#sample-element).

#### The evaluated file

Preview fills in ACM templates against a **fake cluster** ([ACM templates](#acm-templates)), which
starts empty: every lookup finds nothing until you load objects with
[`--objects`](#cluster-objects-and-extra-values). Each object is headed by the ConfigurationPolicy that
applies it, `<policy>-<template>` (the name a [test case](elements.md#tests)'s `template:` key uses),
and its `complianceType` ([ConfigurationPolicy](../concepts/acm.md#configurationpolicy)):

```yaml title="nonprod-west-1/metallb.evaluated.yaml (excerpt)"
---
# addressing-pools (mustonlyhave)
apiVersion: metallb.io/v1beta1
kind: IPAddressPool
metadata:
  name: services
  namespace: metallb-system
spec:
  addresses:
  - 10.20.30.100-10.20.30.120
```

| Line | Means | Do |
|---|---|---|
| `# POLICY081 <name>: <error>`, at the top | A template fails, as it would on the cluster | Fix it ([What fails](#what-fails)) |
| `# <name> (<complianceType>, looks up an object the cluster lacks: as rendered)` | The object is shown as Helm rendered it, templates not filled in. Normal on an empty cluster | Pass `--objects` holding the looked-up object |
| `# <name>: object-templates-raw looks up an object the cluster lacks: see the rendered Policy` | The same, for a converter that builds its whole object list on the cluster | Read `<element>.yaml`, or pass `--objects` |
| `# <name> (<complianceType>, skipped by skipObject): <kind> <name>` | The template tells ACM not to apply the object yet, usually until something it needs exists. The file's first line counts these | Nothing, if expected. Pass `--objects` holding what it waits for |
| `# no objects: ...` | No ConfigurationPolicy, or one that makes an object per item it finds (per MachineSet, say) found none | Check `<element>.yaml`, or pass `--objects` |

An OperatorPolicy is not expanded (ACM builds its Subscription on the cluster): the evaluated file
shows only its `install-<k>-ns` and `install-<k>-status` ConfigurationPolicies (`<k>` is the operator's key under `operatorPolicies`)
([The install Policy](../concepts/elements.md#the-install-policy)).

#### Cluster objects and extra values

`--objects` loads objects, such as MachineSets, Routes or Secrets, into the fake managed cluster.
`--layer` adds values files on top of the cascade, to try a change before you commit it.

**Worked example.** machine-health makes one MachineHealthCheck per MachineSet it finds: `musthave`
for a role that is on, `mustnothave` (deleted under `enforce`) for `worker` or `infra` turned off. On
the empty fake cluster it makes nothing. To see it on a real cluster's MachineSets with worker checks
off:

```sh
oc get machinesets -n openshift-machine-api -o yaml > /tmp/ms.yaml # (1)!
cat > /tmp/worker-off.yaml <<'EOF'
stack:
  machineHealth:
    config:
      worker:
        enabled: false
EOF
mise run preview machine-health --cluster prod-east-1 \
  --objects /tmp/ms.yaml --layer /tmp/worker-off.yaml # (2)!
```

1.  Logged in to the managed cluster, not the hub. The validator only reads this file.
2.  `--cluster` only picks the values layers; it needn't be the cluster the objects came from.

With a worker, an infra and a storage MachineSet, the infra check stays, the worker check is
deleted, and storage gets neither, because storage checks ship off:

```yaml title="prod-east-1/machine-health.evaluated.yaml (excerpt)"
# config-checks (musthave)
kind: MachineHealthCheck
metadata:
  name: c1-infra-a
---
# config-checks (mustnothave)
kind: MachineHealthCheck
metadata:
  name: c1-worker-a
```

!!! tip "Keep the result as a test case"
    The `--objects` become the case's `cluster`, the `--layer` file its `values`, and the objects you care
    about go in `expected` or `absent` ([Tests](elements.md#tests)). A case reads nothing from
    `values/`, so it must set every other value the result depends on.

!!! warning
    `oc get secret -o yaml` writes real credentials to disk. Keep exports outside the repository and
    delete them when done.

??? info "`--objects <file or dir>` rules"
    - A file holds one object, several separated by `---`, or the `kind: List` that
      `oc get <kind> -o yaml` prints. A file you commit must use `kind: List`: the pre-commit YAML
      check rejects `---`. Objects load whole, `status` included.
    - A directory loads only the `*.yaml` files directly inside it, silently skipping `.yml` and
      subdirectories.
    - Each object needs `apiVersion`, `kind` and `metadata.name`, and may appear once across all
      files. A bad file stops the run before it renders, and the validator exits 2:
      `error: --objects: <file>: MachineSet machine.openshift.io/v1beta1 openshift-machine-api/c1-worker-a twice`.
    - An unknown kind is learned from its objects, or from a CRD you include
      (`oc get crd <name> -o yaml`). Preview only: `validate` and CI run without `--objects`, so the kind
      still needs a [`schemas/`](elements.md#schemas) entry.
    - Hub templates (`{{hub ... hub}}`) still see an empty hub.

??? info "`--layer <file>[,<file>...]` rules"
    - The files rank above every cascade file, `values/clusters/<cluster>.yaml` included; only the
      [injected values](#injected-values) rank higher. The last file wins. To try a group default with
      a cluster override, pass both, the override last: `--layer group.yaml,override.yaml`.
    - `mise run preview lifecycle` ignores `--layer`: lifecycle takes its values from the fleet file, so edit
      that (upstream: the fixture) and revert it afterwards.

`--objects` and `--layer` paths are relative to the repository root, `PREVIEW` to `tools/validator`.

### What `validate` runs

Two passes. Both run even when one fails, and an error in either fails it.

1.  **Element tests.** Every [test case](elements.md#tests) in `stack/*/tests.yaml`
    ([When a case fails](elements.md#when-a-case-fails)).
2.  **Your fleet.** Only when `fleet/` has a fleet file, which upstream never has. It renders your
    fleet files from the PR's tree, not from each file's `revision` (what a pinned cluster gets is in
    [Render Diff](../reference/ci.md#render-diff)), and runs every rule. It is the only pass that
    checks the pins: POLICY052, POLICY053 (about 30 seconds per distinct pinned commit) and
    POLICY055.

Upstream, `validate` first runs the upstream-only `fixtures` target, which renders the
[fixtures](#fixtures) in two passes of its own:

1.  **Fixtures.** Every element plus `tools/sample-element/`, which every new element starts from.
    Skips POLICY052, 053 and 055 (fixture revisions are not real pins) and POLICY081 (pass 2). Runs
    POLICY071, the [install chart](../reference/install.md) check.
2.  **Profiles.** The all-on run and each profile, so POLICY081 and POLICY001 see every converter
    ([Profiles](#profiles)).

=== "Upstream"

    `ok: no findings` three times (fixtures, all-on, `variants`), then one line per test case:

    ```text
    ok   machine-health/worker-off
    ...
    33 passed, 0 failed
    ```

=== "Your repository"

    The test cases of your elements, then `ok: no findings` for `fleet/`. With no fleet file yet,
    nothing is checked, and it prints this and exits 0:

    ```text
    nothing rendered: fleet/ has no fleet file (fleet/<cluster>.yaml or fleet/hubs/<hub>.yaml), see https://policystk.io/develop/validation/#what-validate-runs
    ```

    Write the hub's fleet file ([Add the hub's fleet file](../start/install.md#add-the-hubs-fleet-file)).

### Injected values

The ApplicationSet passes every element values in `valuesObject` that rank above every values file.
The validator passes all of them but `policystack.libraryMajors`:

| Value | Validator passes |
|---|---|
| `selector` | `name In [<cluster>]`, `local-cluster` for a hub file: what makes the Placement pick its one cluster ([Placement](../concepts/policies.md#placement)) |
| `version`, `channel` | The fleet file's, when set |
| `policystack.libraryMajors` | Nothing: policy-library checks the library major only on the hub |

`--layer` files rank below these. `lifecycle/` gets neither: Argo CD passes it the whole fleet file as
values, so the validator appends the fleet file there.

## Reading the output

Each finding is `<severity> <rule> [<element>[/<cluster>]] <message>`, then `at <file>:<line>:<col>`:

```text
error POLICY022 [metallb] reads config key pools, which is not in stack.metallb.config of the element's values.yaml or the config of a template rendering it
    at /path/to/policystack/stack/metallb/converters/addressing/pools.yaml:7:19
error POLICY033 [metallb] policies.addressing.templates.l2: pruneObjectBehavior with a dependency (the Policy's dependencies): ACM deletes this template whenever the dependency is unmet, and prune deletes its objects
    at /path/to/policystack/values/clusters/nonprod-west-1.yaml:28:34

2 error(s), 0 warning(s)
```

A finding on the render points at the last cascade file that sets the field on the entry, else the
file that defines the entry, else the converter, else the fleet file: the POLICY033 above lands on
the cluster's values file. Only POLICY001, 050, 051, 053, 055, 082 and RENDER000 name the cluster;
the rest report a mistake once, not per cluster. Fixes: [Validator rules](../reference/rules.md).

| Exit | Meaning |
| ---- | ------- |
| `0` | No errors. Warnings alone pass |
| `1` | Errors |
| `2` | The validator failed, such as Helm not on `PATH` or an unknown `--only`/`--skip` rule ID |

!!! warning "`main` locally is `origin/main`"
    Outside CI, a fleet file with `revision: main` resolves to `origin/main` as of your last
    `git fetch`, so a branch you haven't pushed fails POLICY052. `mise run validate` passes
    `BASE_BRANCH=main`, which makes `main` mean `HEAD`; by hand, pass `--base-branch main`. A repository
    without an `origin` remote needs it. POLICY052 also needs tags and `origin/*` branches.

??? info "Flags, for running `policystack-validator --repo-root .` by hand"
    The mise tasks fix the flags they pass. `policystack-validator --help` lists all of them; without
    mise activated in your shell, run it as `mise x -- policystack-validator`. Upstream the binary is
    `tools/validator/bin/policystack-validator`, which the `build` target writes.

    | Flag | Effect |
    | ---- | ------ |
    | `--element`, `--cluster` | One chart, one fleet file |
    | `--objects`, `--extra-values`, `--enable` | Preview's `--objects` and `--layer`, and the element it turns on (ranked below `--extra-values`) |
    | `--render-dir`, `--evaluate` | Write `<dir>/<fleet file path without .yaml>/<element>.yaml` (a failed render as `# RENDER000:` lines), and with `--evaluate` the `.evaluated.yaml` beside it. [Render Diff](../reference/ci.md#render-diff) diffs two of these |
    | `--only` / `--skip` | Comma-separated rule IDs to run / skip |
    | `--github` | GitHub Actions annotations |
    | `--fixtures-dir` | Fleet files to render, hubs in its `hubs/`. Default `tools/validator/testdata/clusters`, which also loads `tools/sample-element`; the fleet pass passes `fleet`. Only `*.yaml` files are read |
    | `--all-on` | Every element, policy, template and operator on, ranked below `--enable` ([Profiles](#profiles)) |
    | `--base-branch` | The branch a PR merges into, default `$GITHUB_BASE_REF`. POLICY052 resolves a `revision` naming it to `HEAD`. POLICY053 and POLICY055 compare with it, unless `$DEFAULT_BRANCH` names the branch Argo CD reads fleet files from |

    `test --repo-root . [--element <e>] [--case <c>] [--print] [--github]` is `mise run test`.
    `resolve-revision [--branch <b> --at <commit>] -- <revision>` prints the commit POLICY052
    resolves a `revision` to, exit 1 when it doesn't resolve.

## Fixtures

`tools/validator/testdata/clusters` holds fleet files for clusters that exist only for CI. The file
name is the cluster name: `hubs/acm-dc1.yaml` renders as `acm-dc1` and reads
`values/clusters/acm-dc1.yaml`. They list real files under upstream's `values/`, so a change to a
shared layer such as `values/environments/prod.yaml` changes every fixture listing it.

!!! note "Upstream only"
    The `fixtures` target, the fixtures, the profiles and upstream's `values/` stay upstream: copier
    leaves them out of your repository. There, `validate`'s fleet pass checks your own fleet files, including POLICY001 against your real cluster names.

Add a fixture for a new fleet shape, such as a new lifecycle engine, and add it to the want lists of
`TestLoadDir_testdata` (`internal/fixtures`) and `TestResolve_testdata` (`internal/cascade`).

??? info "Fixture list"
    | Fixture | Covers |
    | ------- | ------ |
    | `prod-east-1`, `nonprod-west-1` | Imported clusters: a `channel` pin, a `version` and `channel` upgrade |
    | `hubs/acm-dc1` | The hub the lifecycle fixtures name |
    | `hcp-kubevirt`, `hcp-agent` | HyperShift KubeVirt (`values/platforms/kubevirt.yaml`); Agent with two NodePools |
    | `hive-aws`, `hive-vsphere` | Hive on AWS (`values/platforms/aws.yaml`); vSphere, one failure domain, DHCP |
    | `sno-edge`, `bm-ha` | SiteConfig single-node (`values/platforms/baremetal.yaml`); three masters and a worker, VIPs, static network |
    | `hcp-retired`, `hive-retired`, `sno-retired` | `state: absent`, the destroy chain |
    | `name-budget-30-characters-long` | The 30-character name every element must fit ([Naming limits](../concepts/elements.md#naming-limits)) |
    | `profile-platform` | [`values/profiles/platform.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/values/profiles/platform.yaml) |
    | `hubs/hub-sno` | A single-node hub listing `topologies/single-node.yaml` ([Hub file](../reference/fleet.md#hub-file)) |

## ACM templates

Helm prints a converter's ACM templates as text; ACM fills them in later, hub templates
(`{{hub ... hub}}`) on the hub and the rest on the managed cluster
([Helm templates and ACM templates](../concepts/elements.md#helm-templates-and-acm-templates)).
POLICY081 fills them in with go-template-utils, the library ACM uses, against a **fake cluster**: a
stand-in API server inside the validator that answers `lookup` like a real cluster but holds only
what you give it. It works in ACM's two stages:

1.  **Hub templates**, as on the hub. Lookups are limited to the Policy's namespace and the
    cluster's own ManagedCluster, unless the Policy sets `hubTemplateOptions.serviceAccountName`.
2.  **Managed templates**, as on the managed cluster. `object-templates-raw` is filled in whole; each
    `object-templates` entry on its own, so `skipObject`, which works only there, drops only that
    entry's object.

| | Fake managed cluster | Fake hub |
|---|---|---|
| Objects | The CRDs in the element's [`schemas/`](elements.md#schemas); in preview also `--objects`, in a test case also its `cluster` | The CRDs in `schemas/` and Route `stackrox/central`. Nothing else, ever |
| Kinds a lookup may name | The built-in list, the kinds `schemas/` declares, the kinds of loaded objects | The built-in list and `schemas/` |

The built-in list (`kinds` in `tools/validator/internal/acmtemplates/acmtemplates.go`) holds every
Kubernetes 1.33 kind, the OpenShift kinds served without a CRD (Route, Project, BuildConfig,
ImageStream and others), and the CRD kinds upstream elements look up (ClusterVersion, Infrastructure,
MachineSet, HostedCluster and others). Any other kind, OpenShift's own CRDs such as Proxy or
MachineConfigPool included, fails POLICY081 until the element's `schemas/` declares it.

A hub lookup always finds nothing, except Route `stackrox/central`, which ACS reads with `index` on
the hub (`hubObjects` in `acmtemplates.go`). Write hub templates that work when the object is missing
([Missing objects](#missing-objects)). Adding to `hubObjects` is a Go change: upstream, open an issue.

### What fails

```text
error POLICY081 [acs] central-console (managed template): resolves to <no value>: a field the template reads is missing
    at /path/to/policystack/stack/acs/converters/central/console.yaml:10
```

| Error contains | Cause | Fix |
|---|---|---|
| `function "<name>" not defined` | A misspelled function, or one ACM lacks. Caught in any branch | Fix the name |
| `index of nil pointer`, `index of untyped nil` | `index` into a lookup that found nothing | `dig`, or skip the object ([Missing objects](#missing-objects)) |
| `resolves to <no value>` | The output holds a missing field, often of a lookup that found nothing | As above |
| `one or more API resources are not installed on the API server` | A misspelled kind or apiVersion, or a kind the validator doesn't know | Fix it, or declare the kind in `schemas/` |
| `the namespace argument is restricted to <namespace>` | A hub lookup outside the Policy's namespace | Move the object, or set `hubTemplateOptions.serviceAccountName` ([Hub and managed-cluster templates](../concepts/acm.md#hub-and-managed-cluster-templates)) |
| `resolves to an object without apiVersion or kind` | The filled-in object lacks them | Fix the template |

### Missing objects

Outside a test case every lookup misses, as on a real cluster until something creates the object.

- `fromSecret`, `fromConfigMap` and `copySecretData` of a missing object stop the template there,
  without a finding, and the rest goes unchecked apart from function names. To check it, put the
  object in `--objects` or a case's `cluster`. A hub template can't be checked past that point.
- `lookup` of a missing object returns an empty result and the template carries on, so how you read
  it decides. With the Route missing, on a real cluster and in the validator alike:

    | Template | Result |
    |---|---|
    | `$host := (lookup ... "central").spec.host` then `https://$host` | POLICY081: `resolves to <no value>` |
    | `$host := index (lookup ... "central") "spec" "host"` | POLICY081: `index of nil pointer` |
    | `$host := dig "spec" "host" "" (lookup ... "central")` | Passes, `$host` is `""` |
    | `.spec.host` as above, then `skipObject (not $host)` before printing it | Passes; the object waits for the Route |

Use `dig` (the default when any part of the path is missing) when an empty value is acceptable, and
`skipObject` when the object is useless without it. A ConsoleLink with an empty `href` is worse than
none, so ACS skips:

```yaml title="stack/acs/converters/central/console.yaml"
href: '{{ "{{" }} $host := (lookup "route.openshift.io/v1" "Route" "stackrox" "central").spec.host {{ "}}" }}{{ "{{" }} skipObject (not $host) {{ "}}" }}https://{{ "{{" }} $host {{ "}}" }}'
```

## Profiles

Fixtures leave most elements and [optional pieces](elements.md#optional-pieces) off. Pass 2 of the
upstream-only `fixtures` target turns everything on:

- **All-on.** `--all-on` turns on every element under `stack/` and `tools/sample-element`, and every
  policy, template and operator in them. It is built at run time, so new entries need nothing added.
  `tools/validator/testdata/inputs.yaml` is layered on top.
- **Each file in `tools/validator/testdata/profiles/`**, alone, without `--all-on`. `variants.yaml`
  holds what can't be on with all-on: infra-nodes `workloads` and `restore` exclude each other, so it
  turns `restore` on and `workloads` off.

Every rule but POLICY052, 053, 055 and 071 runs on these, so an optional piece needs its input. A
converter that ranges over an empty `config` map renders `object-templates-raw: []`
([Converter shapes](elements.md#converter-shapes)), and a Policy whose templates are all empty fails
POLICY082. `inputs.yaml` sets those maps:

```yaml title="tools/validator/testdata/inputs.yaml"
stack:
  metallb:
    config:
      ipAddressPools: {internal: {addresses: [192.168.100.1-192.168.100.20]}}
```

`TestProfileCoverage` fails for a converter under `stack/` with ACM templates no run renders.
Profiles never reach `lifecycle/`, so its ACM templates need Go tests in
`tools/validator/internal/acmtemplates` (`hypershift_test.go`, ...), which resolve them against fake
hub objects.

## CRD schemas

The hub's API server validates a Policy, Placement and PlacementBinding, but not the
ConfigurationPolicy, OperatorPolicy or CertificatePolicy inside `policy-templates`, which the Policy
CRD stores as `x-kubernetes-preserve-unknown-fields`. A bad field there passes the hub and fails on
the managed cluster. POLICY080 validates them at PR time, in-process the way the API server does
(prune unknown fields, apply defaults, validate), against the CRDs of ACM 2.16, the oldest release
PolicyStack supports. `InformOnly` is read as `inform`, as ACM's framework add-on translates it.

The CRDs are committed in `tools/validator/crds/`, so validation works disconnected; a run with
POLICY080 fails without them. Upstream refetches them at pinned SHAs
([Validator targets](../contributing.md#validator-targets)):

| Repo | Branch | CRDs |
|---|---|---|
| `stolostron/governance-policy-propagator` | `release-2.16` | Policy, PlacementBinding, PolicySet |
| `stolostron/config-policy-controller` | `release-2.16` | ConfigurationPolicy, OperatorPolicy |
| `stolostron/cert-policy-controller` | `release-2.16` | CertificatePolicy |
| `open-cluster-management-io/api` | `release-1.2` (v1.2.0, what the propagator requires) | Placement |

## Destructive templates

POLICY037 fails a `mustonlyhave` or `mustnothave` template
([ConfigurationPolicy](../concepts/acm.md#configurationpolicy)) on an object OpenShift owns (list in
the [rule](../reference/rules.md#rules)): enforced, it wipes what the installer and operators wrote.
Use `musthave`. A template that must stay `mustonlyhave` or `mustnothave` can only be `InformOnly`.
The validator also honours `validator.policystk.io/allow-destructive: "<reason>"` on a
ConfigurationPolicy, but policy-library can't set it today.
