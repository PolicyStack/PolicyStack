# Validation

`tools/validator` is a Go program that renders every element (a Helm chart under `stack/`,
[How an element is built](../concepts/elements.md)) the way Argo CD will, then checks the sources
and the result against the [validator rules](../reference/rules.md). CI runs it on every PR
([Policy Validate](../reference/ci.md#policy-validate)). This page is for element authors and for
anyone fixing a finding.

The validator exists because most PolicyStack mistakes are silent or show up late, on a managed cluster:

- Argo CD skips a values file that doesn't exist, so a typo in a
  [fleet file](../reference/fleet.md)'s `valueFiles` (the list of values files a cluster reads)
  silently drops that layer (POLICY050, POLICY052).
- A key written twice in one file is not an error: Helm keeps the last one. A second `stack:` block
  added to the end of a values layer discards everything the first one set, so the elements it
  turned on are off (POLICY054).
- A converter (a template file under an element's `converters/`) that reads a `config` key nobody
  set renders `null`, not an error (POLICY022).
- The hub accepts any typo inside a Policy's `policy-templates`, such as
  `remediationAction: enforec`; it only fails on the managed cluster (POLICY080,
  [CRD schemas](#crd-schemas)).
- ACM templates (the escaped `{{ "{{" }} ... {{ "}}" }}` parts of a converter) are resolved by ACM
  after Helm, so `helm template` never runs them (POLICY081).
- ACM rejects a Policy whose hub copy, `pstack.<policy>-<element>-<cluster>`, is over 63 characters. The name
  grows with the cluster name, so it only fails for long cluster names (POLICY001,
  [Naming limits](../concepts/policies.md#naming-limits)).

## What it checks

The validator never connects to a cluster. It stands in for the fleet with **fixtures**: made-up fleet
files in `tools/validator/testdata/clusters` (see [Fixtures](#fixtures)). For each element and each
fixture it builds the same values cascade the ApplicationSet builds
([Order](../concepts/values.md#order)) and runs `helm template` with it. It also renders
`lifecycle/`, the chart a hub uses to build and destroy clusters, for fixtures that set `hub:` (the
hub that builds them), as release `lifecycle-<cluster>`
([Cluster lifecycle](../concepts/lifecycle.md)). To check an element against a real cluster's
objects, export them with `oc` and pass the file to
[preview](#cluster-objects-and-extra-values) or a [test case](elements.md#tests).

Every rule runs in one of three phases:

| Phase | Runs | Reads | Rules |
|---|---|---|---|
| Chart | Once per element | The element's own `Chart.yaml`, `values.yaml` and `converters/` | POLICY021, 022, 030, 031, 040, 070, 090 |
| Cluster | Once per element and fixture | The `helm template` output for that cascade | POLICY001, 002, 032, 033, 034, 037, 041, 042, 050, 080, 081, 082, 084 (test cases only), RENDER000 |
| Repo | Once | Every element, every file under `values/`, every fleet file, `install/`, the copier answers files, the commits changed fleet files pin | POLICY003, 011, 035, 038, 039, 051, 052, 053, 054, 060, 061, 071, 091, 092 |

Cluster-phase rules see the whole cascade, so a values layer that turns a template on or changes its
action is checked the same as the element's own `values.yaml`.

## Running it

You need the tools from `mise.toml` on your `PATH` ([Setup](../contributing.md#setup)), plus `make`
and `git`. The first run builds the validator, which downloads its Go modules (or reads them from
`GOPROXY`); after that it runs offline: the CRDs are committed in `tools/validator/crds/`
([CRD schemas](#crd-schemas)), and policy-library, the Helm library chart every element depends on,
comes from `lib/policy-library` in the same checkout
([Library changes](../contributing.md#library-changes)).

While writing an element ([Workflow](elements.md#workflow)):

```sh
make -C tools/validator preview ELEMENT=metallb CLUSTER=nonprod-west-1 # (1)!
make -C tools/validator validate ELEMENT=metallb # (2)!
```

1.  Renders one element for one fixture and prints it. `ELEMENT` is the chart name (`stack/<name>`).
    `CLUSTER` is the fixture's file name without directory or `.yaml`: `CLUSTER=acm-dc1` for
    `hubs/acm-dc1.yaml`.
2.  Every rule, for one element. Repo-phase rules still load everything but report only this
    element's findings, so findings that belong to no element (POLICY052, POLICY071) don't show.

Before opening a PR, run `validate`, which is what `ci` runs in your repository. In your
repository, `mise run validate` runs it with `BASE_BRANCH=main`, so a fleet file pinned to `main`
resolves to your working branch, and `mise run update` runs it after every update
([Taking an update](../guides/upgrading.md#taking-an-update)). If your default branch has another
name, set it: `BASE_BRANCH=prod mise run validate`. For a PR to upstream PolicyStack, run its
validator CI instead (every CI job: [Setup](../contributing.md#setup)):

```sh
make -C tools/validator ci # (1)!
```

1.  `lint`, `validate`, `test`, then `test-element`. Upstream only: `test` reads upstream's test
    data, which copier leaves out of your repository.

### Preview

`preview` shows what one element would do to one cluster, without connecting to it. Use it while you write
or change an element, before `validate` checks it against every rule. It answers two questions:

- Which Policies does the hub receive?
- Which objects would each policy create, change or delete on the managed cluster, once ACM fills
  in the element's ACM templates?

```sh
make -C tools/validator preview ELEMENT=metallb CLUSTER=nonprod-west-1
```

!!! note "What `CLUSTER` names"
    Upstream, `CLUSTER` names a [fixture](#fixtures). copier leaves the fixtures out of your
    repository, so there `preview` renders your fleet files instead and `CLUSTER` names one of them:
    `CLUSTER=prod-east-1` for `fleet/prod-east-1.yaml`, `CLUSTER=<hubName>` for
    `fleet/hubs/<hubName>.yaml`. The examples on this page use upstream's fixtures.

**What it renders.** Preview builds the cluster's values cascade
([Order](../concepts/values.md#order)) and adds two files on top: [`baseline.yaml`](#baseline) and a
temporary file that sets `stack.<key>.enabled: true` (`<key>` is `ELEMENT` in camelCase:
`user-monitoring` → `userMonitoring`). The element therefore renders even when the cluster's layers
leave it off. Only the element switch is forced: a policy, template or operator that ships
`enabled: false` stays off unless a layer turns it on. To see one, turn it on in a values file and
pass that file with [`LAYER`](#cluster-objects-and-extra-values):

```yaml title="/tmp/quota-on.yaml"
stack:
  metallb:
    policies:
      quota:          # ships enabled: false
        enabled: true
```

```sh
make -C tools/validator preview ELEMENT=metallb CLUSTER=nonprod-west-1 LAYER=/tmp/quota-on.yaml
```

**What it checks.** Only that the element renders (RENDER000) and that its ACM templates resolve
(POLICY081). It skips every other rule, so it still prints output for an element that `validate`
would fail. Run `validate` for the rest.

**Where the output goes.** Preview writes two files per cluster into a new temporary directory,
which is kept after the run, or into `PREVIEW=<dir>` (relative to `tools/validator`):

| File | Holds |
|---|---|
| `<cluster>/<element>.yaml` | The Placement, PlacementBinding and Policies Helm renders: what Argo CD applies to the hub. The Placement selects every cluster (`name Exists`, from the baseline), not the one cluster Argo CD would target ([Placement](../concepts/policies.md#placement)) |
| `<cluster>/<element>.evaluated.yaml` | The objects each ConfigurationPolicy would apply on the managed cluster, ACM templates filled in ([The evaluated file](#the-evaluated-file)) |

For a hub, `<cluster>` is `hubs/<hub>`. With `CLUSTER`, preview also prints both files, the evaluated file first, each under a
`==> <path> <==` line. The Policies print last and are long, so on a terminal open the evaluated
file from the path in its `==>` line. Without `CLUSTER`, preview renders every fixture (in your
repository, every fleet file) and prints only the paths it wrote. Give `PREVIEW` an empty directory:
preview prints every `.yaml` file under it, including those an earlier run left there.

`ELEMENT=my-element` previews the [sample element](elements.md#sample-element).

#### The evaluated file

Some converters hold ACM templates, which ACM fills in on the managed cluster, often by looking up
objects already there ([ACM templates](#acm-templates)). Preview fills them in against a fake
cluster inside the validator. That cluster starts empty, so every lookup finds nothing, unless you
load objects into it with [`OBJECTS`](#cluster-objects-and-extra-values).

Each object is headed by a comment naming the ConfigurationPolicy that applies it and its
`complianceType` (`musthave`, `mustonlyhave` or `mustnothave`,
[ConfigurationPolicy](../concepts/acm.md#configurationpolicy)). The name is `<policy>-<template>`
from the element's values: `policies.addressing.templates.pools` is `addressing-pools`. A
[test case](elements.md#tests) uses the same name in its `template:` key.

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
  autoAssign: true
---
# install-metallb-ns (musthave)
apiVersion: v1
kind: Namespace
metadata:
  name: metallb-system
```

Other lines you may see, and what to do about them:

| Line | Means | What to do |
|---|---|---|
| `# POLICY081 <name>: <error>`, at the top | A template fails. ACM would fail it on the cluster too | Fix the converter ([What fails](#what-fails)) |
| `# <name> (<complianceType>, looks up an object the cluster lacks: as rendered)` | The template reads an object the fake cluster doesn't hold. The object below the line is shown as Helm rendered it, templates not filled in. Normal on an empty cluster | Pass `OBJECTS` holding that object to see the real result |
| `# <name>: object-templates-raw looks up an object the cluster lacks: see the rendered Policy` | The same, for a converter that builds its whole object list on the cluster (`object-templates-raw`). Its objects aren't known until the lookup succeeds, so none are shown | Read the template in `<element>.yaml`, or pass `OBJECTS` |
| `# config-rhoai-dashboard (musthave, skipped by skipObject): OdhDashboardConfig odh-dashboard-config` | The template called `skipObject`, which tells ACM not to apply the object on this cluster, usually until something it needs exists. The first line of the file counts these: `# 2 objects skipped by skipObject` | Nothing, if you expect the skip. Pass `OBJECTS` holding what it waits for to see the object |
| `# no objects: no ConfigurationPolicy rendered, or its object-templates-raw resolved to none` | Nothing to apply. Either the element renders no ConfigurationPolicy, or its converter makes one object per item it finds on the cluster (one per MachineSet, say) and found none | Check `<element>.yaml` for what you expected to be on. For a converter that loops over a lookup, pass `OBJECTS` |

Operator installs are not expanded. ACM's OperatorPolicy builds the Subscription on the managed
cluster, so the OperatorPolicy itself is only in `<element>.yaml`. The evaluated file shows the two
ConfigurationPolicies that come with it (`<k>` is the operator's key under `operatorPolicies`):
`install-<k>-ns`, the operator's Namespace, and `install-<k>-status`, the install check ([The install Policy](../concepts/elements.md#the-install-policy)).

#### Cluster objects and extra values

Two variables change what one run sees, without touching tracked files:

- `OBJECTS` loads objects into the fake managed cluster. Use it to see what an element does on a
  cluster that already holds certain objects, such as MachineSets, Routes or Secrets.
- `LAYER` adds values files on top of the cascade. Use it to try a values change before you write it
  to `values/` or a fleet file.

**Worked example.** machine-health makes one MachineHealthCheck per MachineSet it finds on the
cluster: `musthave` for a role that is on, `mustnothave` (ACM deletes it under `enforce`) for
`worker` or `infra` turned off. Its converter loops over a `lookup` of MachineSets, so on the empty
fake cluster it makes nothing:

```text title="prod-east-1/machine-health.evaluated.yaml, without OBJECTS"
# no objects: no ConfigurationPolicy rendered, or its object-templates-raw resolved to none
```

The machine-health test case `worker-off` holds a cluster with a worker, an infra and a storage
MachineSet (`cluster.yaml`) and a values change that turns worker checks off (`values.yaml`). Pass
them as `OBJECTS` and `LAYER`:

```sh
make -C tools/validator preview ELEMENT=machine-health CLUSTER=prod-east-1 \
  OBJECTS=stack/machine-health/tests/worker-off/cluster.yaml \
  LAYER=stack/machine-health/tests/worker-off/values.yaml
```

```yaml title="prod-east-1/machine-health.evaluated.yaml"
---
# config-checks (musthave)
apiVersion: machine.openshift.io/v1beta1
kind: MachineHealthCheck
metadata:
  name: c1-infra-a
  namespace: openshift-machine-api
spec:
  maxUnhealthy: 40%
  nodeStartupTimeout: 10m
  selector:
    matchLabels:
      machine.openshift.io/cluster-api-machineset: c1-infra-a
  unhealthyConditions:
  - status: "False"
    timeout: 300s
    type: Ready
  - status: Unknown
    timeout: 300s
    type: Ready
---
# config-checks (mustnothave)
apiVersion: machine.openshift.io/v1beta1
kind: MachineHealthCheck
metadata:
  name: c1-worker-a
  namespace: openshift-machine-api
```

The infra MachineSet keeps its check and the worker MachineSet's check is deleted. The storage
MachineSet gets neither, because storage checks ship off. To ask the same of a real cluster:

1.  Log `oc` in to the managed cluster, not the hub, and export its MachineSets:

    ```sh
    oc get machinesets -n openshift-machine-api -o yaml > /tmp/ms.yaml
    ```

2.  Write the values change:

    ```yaml title="/tmp/worker-off.yaml"
    stack:
      machineHealth:
        config:
          worker:
            enabled: false
    ```

3.  Preview with both. `CLUSTER` only picks which values files are layered, so it doesn't have to be
    the cluster the objects came from.

    ```sh
    make -C tools/validator preview ELEMENT=machine-health CLUSTER=prod-east-1 \
      OBJECTS=/tmp/ms.yaml LAYER=/tmp/worker-off.yaml
    ```

The validator still never connects to a cluster: it reads the file `oc` wrote.

**`OBJECTS=<file or dir>`**

- A file may hold one object, several separated by `---`, or the `kind: List` that
  `oc get <kind> -o yaml` prints. A file you commit, such as a test case's `cluster.yaml`, must use
  `kind: List`: the repository's pre-commit YAML check rejects `---`. Objects are loaded whole,
  `status` included, so templates that read `status` see it.
- In a directory, only the `*.yaml` files directly inside it are read. `.yml` files and
  subdirectories are ignored without a message, so a directory of `.yml` files loads nothing.
- Each object needs `apiVersion`, `kind` and `metadata.name`, and may appear only once (same kind,
  namespace and name) across all files. Exporting the same kind twice into one directory breaks
  this. A bad file stops the run before it renders anything, with one of these, and make exits 2:

    ```text
    error: --objects: /path/to/objects/b.yaml: MachineSet machine.openshift.io/v1beta1 openshift-machine-api/c1-worker-a twice
    error: --objects: /path/to/objects/bad.yaml: an object without a valid apiVersion, kind or metadata.name
    error: --objects: stat /path/to/nope.yaml: no such file or directory
    ```

- A kind the validator doesn't know needs no [`schemas/`](elements.md#schemas) entry for this run:
  the fake cluster learns it from the object (namespaced when the object has a namespace). To make
  a kind known without exporting any of its objects, include its CRD (`oc get crd <name> -o yaml`).
  If the same CRD is also in the element's `schemas/`, the `OBJECTS` copy is used. This holds for
  preview only: `validate` and CI run without `OBJECTS`, so a lookup of an unknown kind still fails
  there until the kind is in `schemas/`.
- `OBJECTS` fills only the managed cluster. Hub templates (`{{hub ... hub}}`) still see an empty hub
  ([ACM templates](#acm-templates)).

!!! warning
    `oc get secret -o yaml` writes real credentials to disk. Keep such exports outside the
    repository and delete them when you are done.

**`LAYER=<file>[,<file>...]`**

- The files rank above every file of the cascade, the cluster's own
  `values/clusters/<cluster>.yaml` included, and above the baseline and the element switch. Among
  themselves, the last one wins.
- So a group-level file alone would also override what the cluster file sets. To try a group
  default together with a cluster override, pass both, the override last:
  `LAYER=group.yaml,override.yaml`.
- `ELEMENT=lifecycle` ignores `LAYER` without a message, because lifecycle takes its values from the
  fleet file. To try a change there, edit the fleet file (upstream: the fixture under
  `tools/validator/testdata/clusters`) and revert it afterwards.

`OBJECTS` and `LAYER` paths are relative to the repository root, unlike `PREVIEW`, which is relative
to `tools/validator`. Absolute paths work for all three.

!!! tip "Keep the result as a test case"
    Once preview shows the result you want, keep it as a [test case](elements.md#tests): the
    `OBJECTS` file becomes `cluster.yaml`, the `LAYER` file becomes `values.yaml`, and the objects
    you care about go in `expected.yaml` or `absent.yaml`. A case reads nothing from `values/`: only
    the element's own `values.yaml` and the case's `values.yaml` apply, so the case's file must set
    every other value the result depends on.

### What `validate` runs

`validate` builds the binary, then runs the validator in four passes. All four run even when one
fails. An error in pass 1, 2 or 4 fails the target; pass 3 only warns. Passes 1 and 2 render the
fixtures, so they run only where `tools/validator/testdata/clusters` exists: upstream has it, an
adopter's copy doesn't.

1.  **Fixtures.** Every element plus `tools/sample-element/`, which `tools/create-element.sh` copies
    for every new element and so must stay valid. Skips POLICY052, POLICY053 and POLICY055, because
    fixture revisions are not real pins, and POLICY081, which pass 2 covers. It runs POLICY071, the
    [install chart](../reference/install.md) check, which also evaluates the pointer and both
    ApplicationSets over the fixture fleet files, the way Argo CD fills their templates.
2.  **Profiles.** The all-on run, then one run per file in `tools/validator/testdata/profiles/`.
    Together they turn every element and optional piece on, so POLICY081 and POLICY001 see every
    converter ([Profiles](#profiles)).
3.  **Element tests.** Every [test case](elements.md#tests) under `stack/*/tests/`, in your
    repository too. It prints each case's directory, then its findings. A mismatch is a POLICY084
    warning, so it doesn't fail `validate` or your PR's CI. This pass runs POLICY084 only, so it
    can't show why a case broke: a broken template reads as `<object> (musthave): not applied`, a
    failed render as `test case did not render`, and a case that can't run at all (an invalid
    `cluster.yaml`, say) as `warning: stack/<element>/tests/<case>/: the test case did not run (make -C tools/validator test-element shows why)`.
    For the cause, run `make -C tools/validator test-element ELEMENT=<element> CASE=<case>`, which
    also runs RENDER000 and POLICY081. Then fix the converter, or, if you changed the behaviour on
    purpose, update or delete the case.
4.  **Your fleet.** Only when `fleet/*.yaml` or `fleet/hubs/*.yaml` exists, which upstream never
    has. It renders the real fleet files and is the only pass that runs POLICY052, POLICY053 and
    POLICY055 against real `revision` pins. POLICY053 renders each commit a changed fleet file pins, about
    30 seconds per distinct commit. POLICY055 compares each cluster a hub builds with the default
    branch and warns on an edit that abandons, duplicates or destroys it. Without fixtures, it also runs POLICY071 over your fleet files, so an adopter's copy checks
    `install/` once it has a fleet file.

Upstream, a clean run prints `ok: no findings` three times (fixtures, all-on, `variants`), then once
per test case, under the case's directory:

```text
stack/machine-health/tests/worker-off/
ok: no findings
```

An adopter's copy prints it once per test case of the elements it has, then once for `fleet/`. A
copy with no fleet file yet renders nothing, so nothing is checked, and prints this instead; it
still exits 0:

```text
nothing rendered: fleet/ has no fleet file (fleet/<cluster>.yaml or fleet/hubs/<hub>.yaml), see https://policystk.io/develop/validation/#what-validate-runs
```

Write the hub's fleet file ([Add the hub's fleet file](../start/install.md#add-the-hubs-fleet-file))
and run it again.

| Target | Runs |
| ------ | ---- |
| `validate [ELEMENT=<chart>] [BASE_BRANCH=<branch>]` | The four passes above. `BASE_BRANCH` passes `--base-branch` (see the flags below) |
| `test-element [ELEMENT=<chart>] [CASE=<case>]` | Every [test case](elements.md#tests), or only one chart's. `CASE` is a directory name under `stack/<chart>/tests/`; without `ELEMENT` it matches that name in every chart. Fails on any RENDER000, POLICY081 or POLICY084 finding, warnings included. A filter that matches no case fails with `no test case under stack/<chart>/tests/<case>/`. A directory without `expected.yaml` or `absent.yaml` is not a case and is skipped |
| `preview ELEMENT=<chart> [CLUSTER=<name>] [PREVIEW=<dir>] [OBJECTS=<file\|dir>] [LAYER=<file>,...]` | [Preview](#preview) |
| `crds` | Refetches the committed [CRD schemas](#crd-schemas) in `tools/validator/crds/` from the pinned SHAs. Run it by hand after a pin changes, then commit the result |
| `test` | Upstream only. `go test -race ./...`. Tests that need Helm skip without it. A rule ID missing from the rules table in `tools/validator/README.md` (which [Validator rules](../reference/rules.md) includes) fails |
| `lint` | golangci-lint (`.golangci.yml`, gofmt and goimports included; `make fmt` fixes formatting), `go mod tidy -diff`, `go tool govulncheck` |
| `ci` | Upstream only. `lint`, `validate`, `test`, `test-element` |
| `deps` | `helm dependency update` for every chart that uses policy-library. Optional: `validate` runs it for any chart whose `charts/` archive is older than `lib/` |

`CI` is the environment variable GitHub Actions sets. Leave it unset locally. When it is set, findings
print as GitHub annotations (`--github`), missing CRDs fail the run instead of skipping POLICY080, and
tests that would skip fail instead. `test` and `lint` check the validator itself, so only upstream's
CI runs them, and `test` fails in a copy, which lacks upstream's test data ([Upstream](../reference/ci.md#upstream)).

!!! note
    Every run starts with `helm dependency update` on each chart, once per run, with
    `--skip-refresh` when every dependency is `file://`. That update also ignores your Helm
    repositories (`HELM_REPOSITORY_CONFIG=/dev/null`): helm would otherwise open the cached index of
    every repository you added with `helm repo add`, and one never fetched would fail every
    element. The update packages `lib/policy-library` into the chart's `charts/`, so the render always uses the library
    in your checkout, even when its version has not changed. When `lib/policy-library` does not
    satisfy the chart's `version` floor, the update fails, RENDER000 reports the element
    unrendered, and POLICY060 says what to change.

### Baseline

In production the ApplicationSet adds `selector`, the label selector that makes the element's
Placement pick its one cluster ([Placement](../concepts/policies.md#placement)), to every element's
values. Outside Argo CD
nothing does, and policy-library reads it unconditionally, so an enabled element fails:

```text
error RENDER000 [metallb/nonprod-west-1] hint: cascade did not provide `selector`. ...
... at <$root.Values.selector.matchExpressions>: nil pointer evaluating interface {}.matchExpressions
```

`validate` and `preview` pass `--extra-values tools/validator/testdata/baseline.yaml`, which supplies
a selector matching every cluster. A disabled element renders nothing, so it never hits this.

```yaml title="tools/validator/testdata/baseline.yaml"
selector:
  matchExpressions:
    - key: name
      operator: Exists
```

`--extra-values` files are appended after `values/clusters/<cluster>.yaml`, so they win over every
cascade file. They are never applied to `lifecycle/`, which ships its own `selector`. Argo CD
passes the whole fleet file to `lifecycle/` as values, so the validator appends the fixture there
instead. For elements, the validator passes the fixture's `version` and `channel` as the
ApplicationSet does.

## Reading the output

Each finding is `<severity> <rule> [<element>[/<cluster>]] <message>`, then `at <file>:<line>:<col>`:

```text
error POLICY022 [metallb] reads config key pools, which is not in stack.metallb.config of the element's values.yaml or the config of a template rendering it
    at /path/to/policystack/stack/metallb/converters/addressing/pools.yaml:7:19
error POLICY033 [metallb] policies.addressing.templates.l2: pruneObjectBehavior with a dependency (the Policy's dependencies): ACM deletes this template whenever the dependency is unmet, and prune deletes its objects
    at /path/to/policystack/values/clusters/nonprod-west-1.yaml:28:34
warning POLICY021 [metallb] converters/metallb-cr.yaml is never rendered: it is not converters/<policy>/<template>.yaml of a template and no templates.<t>.file names it
    at /path/to/policystack/stack/metallb/converters/metallb-cr.yaml:1

2 error(s), 1 warning(s)
```

Each points at the file to change: POLICY022 at the converter that reads the missing key, POLICY033
at the layer that set `pruneObjectBehavior`, POLICY021 at the stray file. Fixes for these and other
common findings: [Fixing common findings](../reference/rules.md#fixing-common-findings).

Only findings about one fixture name it: POLICY001, POLICY002, POLICY050, POLICY051, POLICY053,
POLICY055, POLICY082 and RENDER000. POLICY033, POLICY037, POLICY042, POLICY080 and POLICY081 leave it out on
purpose, so one mistake is reported once rather than once per fixture. POLICY041 also leaves out
the element when a layer sets the predicates.

A finding on rendered output points at the last cascade file that sets the field on the entry (a
`policies.<p>`, `policies.<p>.templates.<t>` or `operatorPolicies.<k>` key), else the file that
defines the entry, else the template's converter. That is how the POLICY033 above lands on the
cluster's values file, not the element. If no entry renders the object, it points at the fleet
file; POLICY080 points at the element's `values.yaml` instead.

| Exit | Meaning |
| ---- | ------- |
| `0` | No errors. Warnings alone pass |
| `1` | Errors, or warnings with `--severity warning` |
| `2` | The validator failed, e.g. Helm not on `PATH` or an unknown `--only`/`--skip` rule ID |

??? info "Flags, for running the binary by hand"
    `make` fixes the flags it passes, so these only matter when you run
    `tools/validator/bin/policystack-validator --repo-root .` yourself. `--help` lists the rest.

    | Flag | Effect |
    | ---- | ------ |
    | `--element` | Check and render one chart, by chart name |
    | `--cluster` | Render one fleet file, by cluster name |
    | `--evaluate` | With `--render-dir`, also write `<chart>.evaluated.yaml` |
    | `--objects` | A `.yaml` file or directory of objects the fake managed cluster starts with, for POLICY081 and `--evaluate` ([Cluster objects and extra values](#cluster-objects-and-extra-values)) |
    | `--expect` | A [test case](elements.md#tests) directory. Needs `--element`. Only its `expected.yaml` and `absent.yaml` are read, for POLICY084: pass its `values.yaml` with `--extra-values` and its `cluster.yaml` with `--objects`, as `make test-element` does |
    | `--only` / `--skip` | Comma-separated rule IDs to run / skip |
    | `--severity warning` | Fail on warnings too |
    | `--github` | GitHub Actions annotations |
    | `--fixtures-dir` | Fleet files to render, hubs in its `hubs/`. Default `tools/validator/testdata/clusters`; pass 4 passes `fleet` |
    | `--extra-values` | Comma-separated values files appended to every cascade but `lifecycle/`'s ([Baseline](#baseline)) |
    | `--all-on` | Turns on every element and every policy, template and operator in it, ranked below `--extra-values` ([Profiles](#profiles)) |
    | `--lifecycle-dir` | Lifecycle chart, default `<repo>/lifecycle` |
    | `--default-branch` | The branch Argo CD reads fleet files from, default `$DEFAULT_BRANCH`, else `--base-branch`. POLICY053 validates the pins that differ from it, and POLICY055 compares hub-built clusters with it |
    | `--base-branch` | The branch a PR merges into, default `$GITHUB_BASE_REF`. POLICY052 resolves a `revision` naming it to `HEAD`, the PR's merge commit, and POLICY053 compares fleet files with it |
    | `--render-dir` | Writes `<dir>/<fleet file path without .yaml>/<element>.yaml`, a failed render as `# RENDER000:` lines. [Render Diff](../reference/ci.md#render-diff) diffs two of these |

    Locally `$GITHUB_BASE_REF` is empty, so a fleet file with `revision: main` resolves to
    `origin/main` as of your last `git fetch`, not your working tree, and a branch you haven't pushed
    fails POLICY052. Pass `--base-branch main` (`BASE_BRANCH=main` with `make`) to make `main` mean
    `HEAD`; a repository with no `origin` remote needs it. POLICY052 also needs full history: tags
    and `origin/*` branches.

    `tools/validator/bin/policystack-validator resolve-revision [--branch <b> --at <commit>] -- <revision>`
    prints the commit POLICY052 resolves a `revision` to, exit 1 when it does not resolve.

## Fixtures

`tools/validator/testdata/clusters` holds example [fleet files](../reference/fleet.md) for fake
clusters that exist only for CI. Nothing is deployed. They list real files under `values/`, so a
change to a shared layer such as `values/environments/prod.yaml` changes what every fixture listing
it renders.

!!! note "Upstream only"
    copier leaves `tools/validator/testdata/clusters` and upstream's `values/` out of your
    repository, so the fixture and profile passes don't run there, and nothing in your `values/` is
    read by a fixture.

The file name is the cluster name: `hubs/acm-dc1.yaml` renders as `acm-dc1` and reads
`values/clusters/acm-dc1.yaml`. A fixture that sets `hub` names the hub that builds it with
`lifecycle/` ([Cluster lifecycle](../concepts/lifecycle.md)), so the validator also renders
`lifecycle/` for it.

Upstream contributors add a fixture for a new fleet shape, such as a new lifecycle engine. In your
repository, pass 4 checks your `fleet/` files; you don't add fixtures for them. `TestLoadDir_testdata`
(`internal/fixtures`) and `TestResolve_testdata` (`internal/cascade`) pin the exact list, so add the
new file to both.

??? info "Fixture list"
    | Fixture | Covers |
    | ------- | ------ |
    | `prod-east-1`, `nonprod-west-1` | Imported managed clusters, `version` and `channel` |
    | `hubs/acm-dc1` | The hub the lifecycle fixtures name |
    | `hcp-kubevirt`, `hcp-agent` | HyperShift |
    | `hive-aws` | Hive on AWS |
    | `hive-vsphere` | Hive on vSphere, one failure domain, DHCP |
    | `sno-edge` | SiteConfig single-node |
    | `bm-ha` | SiteConfig three masters and a worker |
    | `hcp-retired`, `hive-retired`, `sno-retired` | `state: absent` |
    | `name-budget-30-characters-long` | The 30-character name every element must fit ([Naming limits](../concepts/policies.md#naming-limits)) |
    | `topo-compact`, `topo-standard` | `values/topologies/compact.yaml` and `standard.yaml` ([Topology layers](../concepts/values.md#topology-layers)) |
    | `profile-platform` | `values/profiles/platform.yaml` ([Platform profile](../concepts/values.md#platform-profile)) |
    | `hubs/hub-sno` | A single-node hub: `topologies/single-node.yaml` then `topologies/hub.yaml` |

## ACM templates

A converter's escaped `{{ "{{" }} ... {{ "}}" }}` parts are ACM templates. Helm prints them as text,
and ACM fills them in later: hub templates (`{{hub ... hub}}`) on the hub, the rest on the managed
cluster ([Helm templates and ACM templates](../concepts/elements.md#helm-templates-and-acm-templates),
[ACM policies in brief](../concepts/acm.md#hub-and-managed-cluster-templates)). `helm template`
never runs them, so without POLICY081 a mistake in one shows only on a cluster.

POLICY081 fills them in the way ACM does, with go-template-utils, the template library ACM itself
uses. It runs them against a **fake cluster**: a stand-in API server inside the validator that
answers `lookup` and the other functions like a real cluster, but holds only what you give it. It
works in ACM's two stages:

1.  **Hub templates**, as ACM fills them on the hub (its policy propagator). Lookups are limited to
    the Policy's namespace and the cluster's own ManagedCluster, unless the Policy sets
    `hubTemplateOptions.serviceAccountName`.
2.  **Managed templates**, as ACM fills them on the managed cluster (its config-policy-controller).
    `object-templates-raw` is filled in as a whole. Each `object-templates` entry is filled in on
    its own, so `skipObject` in one entry drops only that entry's object. `skipObject` works only in
    `object-templates` entries.

**What the fake clusters hold.**

| | Fake managed cluster | Fake hub |
|---|---|---|
| Objects | The CRDs in the element's [`schemas/`](elements.md#schemas). In [preview](#cluster-objects-and-extra-values), also `OBJECTS`; in a [test case](elements.md#tests), also its `cluster.yaml` | The CRDs in the element's `schemas/`, and Route `stackrox/central` (below). Nothing else, in every run |
| Kinds a lookup may name | The built-in list, the kinds `schemas/` declares, and the kinds of the objects loaded | The built-in list and the kinds `schemas/` declares |

The built-in list holds every Kubernetes 1.33 kind, the OpenShift kinds served without a CRD (Route,
Project, User, Group, BuildConfig, ImageStream and others), and the OpenShift and operator CRD kinds
upstream elements look up (ClusterVersion, Infrastructure, MachineSet, HostedCluster and others). It
is `kinds` in `tools/validator/internal/acmtemplates/acmtemplates.go`. Any other kind, OpenShift's
own CRDs such as config.openshift.io Proxy or MachineConfigPool included, fails POLICY081 until you
declare it in the element's `schemas/` ([Schemas](elements.md#schemas)).

You can't load objects into the fake hub, so a hub template's lookup always finds nothing. The one
exception is Route `stackrox/central`, which `stack/acs/converters/secured/agents.yaml` reads with
`index` on the hub (the `hubObjects` list in `acmtemplates.go`). Write hub templates that still work
when the object is missing ([Missing objects](#missing-objects)).

### What fails

A POLICY081 finding names the ConfigurationPolicy, the stage and the error:

```text
error POLICY081 [acs] central-console (managed template): resolves to <no value>: a field the template reads is missing
    at /path/to/policystack/stack/acs/converters/central/console.yaml:10
```

| Error contains | Cause | Fix |
|---|---|---|
| `function "<name>" not defined` | A misspelled function, or one ACM doesn't have. Caught even in an `if` branch that wouldn't run | Fix the name |
| `index of nil pointer` or `index of untyped nil` | `index` into the result of a lookup that found nothing | Read the field with `dig`, or skip the object ([Missing objects](#missing-objects)) |
| `resolves to <no value>` | The output holds a field that doesn't exist, often of a lookup that found nothing | As above |
| `one or more API resources are not installed on the API server` | A misspelled kind or apiVersion, or a kind the validator doesn't know | Fix the spelling, or declare the kind in `schemas/` ([Schemas](elements.md#schemas)) |
| `the namespace argument is restricted to <namespace>` | A hub template looks up an object outside the Policy's namespace | Keep the object in the Policy's namespace, or set `hubTemplateOptions.serviceAccountName` ([Hub and managed-cluster templates](../concepts/acm.md#hub-and-managed-cluster-templates)) |
| `resolves to an object without apiVersion or kind` | The filled-in object has no `apiVersion` or `kind` | Fix the template that writes them |

### Missing objects

Outside a test case, `validate`'s fake managed cluster holds no objects, so every lookup misses. A real cluster
misses the same way until another policy or operator creates the object. What happens next depends
on the function:

- `fromSecret`, `fromConfigMap` and `copySecretData` of a missing object stop the template there.
  That is not a finding, because on a real cluster the object usually comes later. The validator
  then can't check the rest of that template, apart from misspelled function names. To check it in a
  managed template, put the Secret or ConfigMap in `OBJECTS` or in a test case's `cluster.yaml`. A
  hub template can't be checked past that point, because the fake hub holds no Secrets or
  ConfigMaps.
- `lookup` of a missing object returns an empty result and the template carries on, so what you do
  with the result decides. Here is how each way of reading a field behaves while the Route is
  missing, on a real cluster and in the validator alike:

    | Template | Result |
    |---|---|
    | `$host := (lookup ... "central").spec.host` then `https://$host` | POLICY081: `resolves to <no value>` |
    | `$host := index (lookup ... "central") "spec" "host"` | POLICY081: `index of nil pointer` |
    | `$host := dig "spec" "host" "" (lookup ... "central")` | Passes, `$host` is `""` |
    | `.spec.host` as above, then `skipObject (not $host)` before printing it | Passes, the object is skipped until the Route exists |

`dig` reads a nested field and returns its default, here `""`, when any part of the path is
missing. Use `dig` when an empty value is acceptable. Use `skipObject` when the object is useless
without the value. ACS uses `skipObject`, because a ConsoleLink with an empty `href` is worse than
none:

```yaml title="stack/acs/converters/central/console.yaml"
href: '{{ "{{" }} $host := (lookup "route.openshift.io/v1" "Route" "stackrox" "central").spec.host {{ "}}" }}{{ "{{" }} skipObject (not $host) {{ "}}" }}https://{{ "{{" }} $host {{ "}}" }}'
```

!!! tip "Looking up a new kind, or reading a new hub object"
    - **A kind the validator doesn't know**: declare it in the element's `schemas/`
      ([Schemas](elements.md#schemas)). That covers hub and managed templates. A kind that preview
      learned from `OBJECTS` still needs it, because `validate` and CI run without `OBJECTS`.
    - **A hub template that `index`es into an operator-owned hub object** fails POLICY081, because
      the fake hub holds no such object. Adding it to `hubObjects` is a Go change to the validator:
      upstream, open an issue naming the object. In your own element, read the field with `dig` and
      a default instead, so the template passes when the object is missing.

## Profiles

Fixtures leave most elements off, and every optional piece (a policy, template or operator shipped
`enabled: false`, [Optional pieces](elements.md#optional-pieces)) stays off, so most
converters never render under the fixtures. Pass 2 of `validate` turns everything on so POLICY081
and POLICY001 reach every converter:

- **All-on run.** `--all-on` turns on every element under `stack/` (and `tools/sample-element` with
  `--include-sample-element`) and every policy, template and operator in it, over any layer that
  turns one off. The validator builds this from the elements at run time, so a new element or
  `enabled: false` entry needs nothing added. `tools/validator/testdata/inputs.yaml` is layered on
  top: the inputs below, and the few choices all-on can't make, such as infra-nodes `restore`.
- **One run per file in `tools/validator/testdata/profiles/`**, each layered alone over the baseline,
  without `--all-on`. `variants.yaml` holds settings that can't be on together with the all-on run.
  Example: infra-nodes `workloads` and `restore` exclude each other, so `variants.yaml` turns
  `workloads` off and `restore` on.

Every rule but POLICY052, POLICY053, POLICY055 and POLICY071 runs on these, so an optional piece also needs its input. A
converter that loops over a `config` map renders nothing when the map is empty
([Converter shapes](elements.md#converter-shapes)): metallb's `addressing/pools.yaml` ranges over
`config.ipAddressPools`. With the map empty it renders `object-templates-raw: []`, and a Policy
whose templates are all empty is reported Compliant by ACM while checking nothing, which POLICY082
fails. `inputs.yaml` therefore sets `metallb.config.ipAddressPools` and the other maps:

```yaml title="tools/validator/testdata/inputs.yaml"
stack:
  metallb:
    config:
      ipAddressPools: {internal: {addresses: [192.168.100.1-192.168.100.20]}}
```

A Policy with only some empty templates passes.

`TestProfileCoverage`, run by `make test`, fails for a converter under `stack/` with ACM templates
that neither the all-on run nor a profile renders. Profiles never reach `lifecycle/` (extra values are not applied there), so a
change to a lifecycle converter's ACM template needs a Go test in
`tools/validator/internal/acmtemplates` (`hypershift_test.go`, `hive_test.go`,
`siteconfig_test.go`, ...), which resolves it against fake hub objects so the branches for an
existing cluster run too.

## CRD schemas

The hub's API server validates a Policy, Placement and PlacementBinding at sync, but not the
ConfigurationPolicy, OperatorPolicy or CertificatePolicy inside `policy-templates`: the Policy CRD
declares `objectDefinition` with `x-kubernetes-preserve-unknown-fields`. A bad field there passes
the hub and only fails on the managed cluster. POLICY080 runs the CRD validation for those embedded
objects at PR time.

It checks rendered objects against the CRDs ACM 2.16 serves, the oldest release PolicyStack
supports. The checks run in-process (`k8s.io/apiextensions-apiserver`) the way the API server's do:
prune unknown fields, apply defaults, validate. `InformOnly` is read as `inform`, because the
ConfigurationPolicy CRD's enum lacks it and ACM's framework add-on translates it. The CRDs are
committed in `tools/validator/crds/` (7 files, about 130 KB), fetched by `make crds` at the SHAs
pinned in `tools/validator/Makefile`:

| Repo | Branch | CRDs |
|---|---|---|
| `stolostron/governance-policy-propagator` | `release-2.16` | Policy, PlacementBinding, PolicySet |
| `stolostron/config-policy-controller` | `release-2.16` | ConfigurationPolicy, OperatorPolicy |
| `stolostron/cert-policy-controller` | `release-2.16` | CertificatePolicy |
| `open-cluster-management-io/api` | `release-1.2` (v1.2.0, what the propagator requires) | Placement |

Committed, they need no network at validation time, which keeps disconnected sites working.
`--crds-dir` overrides the directory. Without CRDs, POLICY080 is skipped with a warning, or fails the
run when `CI` is set. The run logs how many objects were validated.

??? note "Bumping and adding"
    Upstream, Renovate moves each `*_SHA` to its branch head. Moving to a new ACM floor means
    changing the `branch=` comments and SHAs by hand. To add a CRD, add its raw URL to `CRD_URLS`, plus a
    `# renovate:` comment and `*_SHA` line for a new repo. After any of these, run `make crds` and
    commit `tools/validator/crds/`: upstream CI refetches the pinned files and fails while they
    differ, so a Renovate SHA bump stays red until someone does. Resolve the SHA with
    `git ls-remote https://github.com/<repo> refs/heads/<branch>`.

## Destructive templates

POLICY037 fails a template that is `mustonlyhave` or `mustnothave`
([ConfigurationPolicy](../concepts/acm.md#configurationpolicy)) on an object OpenShift owns (list in
the [POLICY037](../reference/rules.md#rules) row): enforced, it wipes what the installer and
operators wrote. Use `musthave`.

A template that must stay `mustonlyhave` or `mustnothave` can only be `InformOnly` (reported, never
enforced); an element has no way to enforce it. The validator also honours
`validator.policystk.io/allow-destructive: "<reason>"` on a ConfigurationPolicy, but policy-library
can't set it today.
