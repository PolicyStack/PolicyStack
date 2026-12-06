# How an element is built

An element is one product's configuration, packaged as a Helm chart under `stack/<element>/`:
`gitops` installs OpenShift GitOps and its Argo CD instance, `metallb` installs MetalLB and its
address pools. Argo CD on the hub renders each enabled element once per cluster, as an Application
named `<element>-<cluster>`, into ACM Policies in the hub's `pstack` namespace. ACM then delivers and
enforces them ([ACM policies in brief](acm.md)); nothing in an element touches a cluster directly.

This page follows [`stack/gitops`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/gitops)
from its files to its Policies. The procedure for writing one is [Writing an element](../develop/elements.md).

## Anatomy

```yaml
stack/gitops/
├── Chart.yaml                   # (1)!
├── values.yaml                  # (2)!
├── templates/policy.yaml        # (3)!
├── converters/                  # (4)!
│   ├── instance/
│   │   ├── argocd.yaml
│   │   └── ca-bundle.yaml
│   └── link/
│       └── argocd-console.yaml
└── README.md                    # (5)!
```

1.  `name: gitops`, equal to the directory name, and one dependency: the
    [policy-library](https://github.com/PolicyStack/PolicyStack/blob/main/lib/policy-library/README.md)
    chart from `file://../../lib/policy-library`, at the same Git revision, with `alias: stack` and a
    floor such as `version: "^4.0.0"`. The library does all the rendering. The alias makes Helm check
    everything under `stack:` against the library's schema, so a typo such as `enabeld` fails the render.
2.  The element's defaults, all under `stack.gitops`. The key is the chart name in camelCase,
    because Go templates can't read a key containing `-` with dot syntax: chart `user-monitoring` reads
    `stack.userMonitoring`. Below, `<el>` stands for this key. A key that doesn't match the chart
    name renders nothing, and CI fails it.
3.  `{{- include "policy-library.render" . -}}`, the line that renders everything. Some elements validate
    settings or switch templates on from `config` before it (`compliance`, `metallb`, `upgrade`).
4.  The manifests. A **converter** is one file here: a Kubernetes manifest with Helm templating that
    turns the element's settings into the objects ACM enforces.
5.  Generated from the other files ([Reading an element's README](#reading-an-elements-readme)).

!!! warning "Keep the directory name equal to the chart `name`"
    The ApplicationSet names the release `<directory>-<cluster>`, and the library recovers the
    cluster by stripping `<chart name>-`. With a mismatch, any `element:` dependency or
    `suffixTemplateNames` fails the render: `requires Release.Name (...) to start with the chart name`.

## Files create, values configure

The library scans `converters/<policy>/<template>.yaml`. Each folder becomes a Policy, each file
(minus `.yaml`) a **template**, and the file's contents the objects that template enforces. A
template is one entry in the Policy's `policy-templates`, a ConfigurationPolicy named
`<policy>-<template>`; it is not a Helm template. Rendering gitops for cluster `c1` gives:

```text
Placement         gitops-c1
PlacementBinding  gitops-c1                    # binds the three Policies to the Placement
Policy            install-gitops-c1            # from operatorPolicies.gitops
  ConfigurationPolicy   install-gitops-ns
  ConfigurationPolicy   install-gitops-status
  OperatorPolicy        install-gitops
Policy            instance-gitops-c1           # from converters/instance/
  ConfigurationPolicy   instance-argocd        #   argocd.yaml
  ConfigurationPolicy   instance-ca-bundle     #   ca-bundle.yaml
Policy            link-gitops-c1               # from converters/link/
  ConfigurationPolicy   link-argocd-console    #   argocd-console.yaml
```

gitops' `values.yaml` has entries for `instance`, `link` and their templates, but deleting them all
would render the same three Policies. Those entries only set options: descriptions, dependencies,
severity, per-template `config`. Only three things create something:

| You add | You get |
|---|---|
| `converters/<p>/<t>.yaml` | Template `<p>-<t>` in Policy `<p>-<element>-<cluster>`. The first file in a new folder creates the Policy |
| `operatorPolicies.<k>` with `subscription.name` | Three templates in Policy `install-<element>-<cluster>` ([The install Policy](#the-install-policy)) |
| `policies.<p>.templates.<t>.file` | Template `<p>-<t>` rendered from the named file(s), and Policy `<p>` if it is new ([Partials and reuse](#partials-and-reuse)) |

New operators and new policies belong in the element's `values.yaml`. A values layer may configure
existing entries and add a `file` template to an existing policy; CI fails a new operator or policy in
a layer.

### Names that don't exist

A values layer (a file under `values/` that the cluster reads, [Values cascade](values.md)) can't
create a policy or template by naming it. The library fails the render rather than ignore a typo, and
it checks before applying `enabled`, so `enabled: false` on a misspelled template fails too. Errors
from rendering gitops:

| In a values layer | Result |
|---|---|
| `policies.ghost.enabled: true` | `policies.ghost has no templates - add converters/ghost/<template>.yaml` |
| `policies.instance.templates.typo.enabled: false` | `policies.instance.templates.typo has no file - add converters/instance/typo.yaml or set file` |
| `policies.extra.templates.cm.file: instance/nope` | `converters/instance/nope.yaml, a file of extra-cm, is missing or empty` |
| `operatorPolicies.typo.namespace: x` | `operatorPolicies.typo has no subscription.name - ...` |
| `stack.gitops.enabeld: true` | Schema error: `gitops: Additional property enabeld is not allowed` |
| `stack.gitOps.enabled: true` (wrong element key) | **Renders nothing, no error.** Only CI catches it |
| `stack.gitops.config.bogus: 1` | Renders; no converter reads it. CI catches unknown top-level `config` keys, nothing checks deeper ones |

A render error stops the whole Application with a `ComparisonError`: nothing for that element on that
cluster syncs or prunes until the layer is fixed
([When an Application fails](architecture.md#when-an-application-fails)). A typo stops the element on
every cluster reading the layer; a schema error under `stack` stops every element there
([Schema](values.md#schema)). CI runs the same render on every pull request, so these normally fail
there first.

## The install Policy

Policy `install` exists when `operatorPolicies` is non-empty. Each entry `<k>` becomes three templates:

| Template | Kind | Does |
|---|---|---|
| `install-<k>-ns` | ConfigurationPolicy | Creates the operator's Namespace. Left out when `operatorPolicies.<k>.complianceType: mustnothave` (uninstall) |
| `install-<k>` | OperatorPolicy | Manages the Subscription, OperatorGroup and InstallPlan approval ([Operator versions](../guides/operators.md)) |
| `install-<k>-status` | ConfigurationPolicy | Reports only: it names no CSV, so ACM evaluates it as inform even under enforce ([ConfigurationPolicy](acm.md#configurationpolicy)). Checks that a CSV whose `spec.displayName` equals `operatorPolicies.<k>.displayName` (default `subscription.name`) reached `Succeeded` |

Templates with `waitForOperator: <k>` wait on `install-<k>-status`. If `displayName` doesn't match the
CSV exactly (`oc get csv -n <namespace>`), the check never passes and they never run.

Files in `converters/install/` join the same Policy, rendered before the operators. Turning off
`policies.install` therefore turns off every operator of the element. Not to be confused with the
`install/` chart or a fleet file's `install:` key
([Words with more than one meaning](overview.md#words-with-more-than-one-meaning)).

## Partials and reuse

Discovery skips files that render only when a `templates.<t>.file` names them:

- **Partials**: a file or folder whose name starts with `_`, such as `findings/_findings.yaml` or
  `_shared/`. Prefix a file meant only for `file` with `_`, or discovery also renders it as a
  template of its own.
- Files directly under `converters/`, such as `converters/guard.yaml` of the
  [lifecycle](lifecycle.md) chart.
- `.yml` files, which never render: `file` always appends `.yaml`. Rename them.

CI warns about a converter nothing renders.

`templates.<t>.file` replaces the file discovery would use with a path under `converters/` without
`.yaml`, or a list of paths whose objects are concatenated into one ConfigurationPolicy. If you are
about to copy a converter, use `file`; otherwise add a file.

[`stack/compliance`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/compliance) reports
findings per severity. `high`, `medium` and `low` have no file of their own: all three render one
partial, each with its own `config`:

```yaml title="stack/compliance/values.yaml (excerpt)"
policies:
  findings:
    templates:
      high:
        file: findings/_findings
        config:
          severity: "compliance.openshift.io/check-severity=high"   # (1)!
      medium:
        file: findings/_findings
        severity: medium                                            # (2)!
        config:
          severity: "compliance.openshift.io/check-severity=medium"
```

1.  Read by the partial as `.Config.severity`, a label selector.
2.  The ACM severity of ConfigurationPolicy `findings-medium`. Unrelated to `config.severity`.

A list puts shared objects in front of a template's own file: `stack/acs` sets
`file: [_shared/acs-namespace, central/central]` and `file: [_shared/acs-namespace, secured/tls]`,
because either Policy can be on a cluster without the other and both need the namespace.

## Settings: config and .Config

`stack.<el>.config` holds the element's settings, the curated, typed values an admin is meant to
change, such as gitops `ha.enabled`. Converters read it as `.Config` and build the manifests from it;
values never carry a raw CR spec, so layers stay small and a CR API change is fixed once, in the converter.

For each template, `.Config` is the element `config` deep-merged with that template's
`templates.<t>.config`, the template winning:

```yaml title="stack/gitops/values.yaml (excerpt)"
stack:
  gitops:
    policies:
      link:
        templates:
          argocd-console:
            config:
              consoleText: Red Hat OpenShift GitOps   # .Config.consoleText in argocd-console.yaml only
```

Layers change `config` like any other values: maps merge key by key, lists are replaced whole
([Merge rules](values.md#merge-rules)). The library schema doesn't validate `config`. CI fails a
converter that reads a top-level key missing from the element's `values.yaml`, and a layer that sets one.

## What renders

- **The element is off** until a values layer sets `stack.<el>.enabled: true`. The one exception,
  `upgrade`, ships enabled but renders nothing until a fleet file sets `version` or `channel`, or a
  layer sets `stack.upgrade.config.upstream` ([OpenShift upgrades](../guides/upgrades.md)).
- **Everything inside it is on.** Every policy, template and operator renders unless it sets
  `enabled: false`. Elements ship a piece off when it needs per-cluster input, is one of several
  alternatives, or is risky by default; the README lists those under *Optional pieces*.
- **`null` means unset.** `enabled: null` in a later layer undoes an earlier `enabled: false`.
- **A Policy with nothing enabled renders nothing**, and its dependents are not adjusted. Disable
  both `instance` templates and Policy `instance-gitops-<cluster>` disappears, but
  `link-gitops-<cluster>` still waits for it and stays Pending: turn it off in the same layer.
- **`operatorPolicies.<k>.enabled: false` stops managing the operator; it doesn't uninstall it**
  ([Stopping and uninstalling](../guides/operators.md#stopping-and-uninstalling)). A template still
  waiting on it fails the render, so turn those off in the same layer.

A converter that outputs nothing still renders a template, with `object-templates-raw: []` ([Converter shapes](../develop/elements.md#converter-shapes)), and ACM
reports it Compliant without checking anything. CI fails a Policy whose templates are all empty.

Every other key a layer leaves out has a default, listed per key in the
[policy-library reference](https://github.com/PolicyStack/PolicyStack/blob/main/lib/policy-library/README.md#reference).

### Inform or enforce

Each Policy's `remediationAction` is the first one set of `policies.<p>.remediationAction`,
`default.remediationAction` (`stack.<el>.default`, the element-wide defaults) and `inform`. gitops
sets `default.remediationAction: enforce`, so enabling it changes the cluster at once. `severity`
resolves the same way, starting at the template or operator, and falls back to `low`.

- `global.remediationAction: inform` in any layer a cluster reads makes every Policy of every element
  inform ([Dry run](../guides/rollout.md#dry-run)).
- A template takes its Policy's action. Its own `remediationAction` accepts only `InformOnly`, which
  keeps it reporting inside an `enforce` Policy; any other value fails the schema. Elements set it on
  readiness checks and `mustnothave` signals
  ([inform, enforce and InformOnly](acm.md#inform-enforce-and-informonly)).

!!! danger "Clearing `InformOnly` enforces the template"
    A layer that sets a shipped `InformOnly` to null or `""` makes the template take its Policy's
    action, so an inform-only `mustnothave` check starts deleting. CI fails it.

## Waiting and ordering

ACM evaluates Policies and templates independently unless something says to wait. Until a dependency
is met, ACM doesn't create the waiting template and reports it **Pending**; it deletes it again if the
dependency stops being met ([Dependencies and ignorePending](acm.md#dependencies-and-ignorepending)).

| Key | Waits for |
|---|---|
| `policies.<p>.dependencies: [{name: install}]` | Policy `install-<element>-<cluster>` of the same element to be Compliant |
| `dependencies: [{name: ready, element: odf}]` | Policy `ready-odf-<cluster>` of another element on the same cluster. If odf isn't enabled there, the wait never ends |
| `templates.<t>.extraDependencies: [{name: central-ready}]` | Template `central-ready` of the same Policy (rendered `<p>-central-ready`) |
| `templates.<t>.waitForOperator: <k>` | `install-<k>-status`, the operator's CSV reaching `Succeeded`. Also sets `ignorePending: true` unless the template sets it |
| `templates.<t>.ignorePending: true` | Adds no wait. While the template is Pending, the Policy's compliance ignores it, so the Policy can read Compliant |
| `policies.<p>.orderManifests: [a, b, c]` | Chains every template of Policy `p`: `a`, `b`, `c` first, then the unlisted templates in name order, then its operators, each waiting for the one before. [Lifecycle](lifecycle.md) uses it for build steps |

Under `orderManifests` each operator chains `-ns` → OperatorPolicy → `-status`, so the next entry waits
for the CSV. An operator that waits on another needs a key that sorts after it, or the chain deadlocks.

gitops chains its Policies: `instance` depends on `install`, `link` on `instance`, and
`instance-argocd` waits for the operator, because the ArgoCD CR can't be created before its CRD
exists:

```yaml title="Policy instance-gitops-c1 (excerpt)"
spec:
  dependencies:
    - kind: Policy
      name: install-gitops-c1      # policies.instance.dependencies: [{name: install}]
      namespace: pstack
      compliance: Compliant
  policy-templates:
    - extraDependencies:           # waitForOperator: gitops
        - kind: ConfigurationPolicy
          name: install-gitops-status
          compliance: Compliant
      ignorePending: true
      objectDefinition:
        kind: ConfigurationPolicy
        metadata:
          name: instance-argocd
```

On a new cluster this reads: install the operator, wait for its CSV, create the ArgoCD instance, then
the console link. Dependency entry fields (`kind`, `compliance`, `release`, `raw`):
[library reference](https://github.com/PolicyStack/PolicyStack/blob/main/lib/policy-library/README.md#dependency-entries).

## Helm templates and ACM templates

Here "template" means a Go template expression `{{ }}`. A converter holds two kinds: Helm templates,
which read values and `.Config` when Argo CD renders on the hub, and ACM templates, which ACM resolves
later, on the hub (`{{hub ... hub}}`, hub objects and cluster labels) or on the managed cluster
(`lookup` and friends) ([Hub and managed-cluster templates](acm.md#hub-and-managed-cluster-templates)).
Helm runs first and would evaluate ACM's braces too, so they are escaped: Helm prints `{{ "{{" }}` as
`{{`. Anything known from values belongs to Helm. The gitops console link uses both:

=== "Converter"

    ```yaml title="converters/link/argocd-console.yaml (excerpt)"
    text: {{ .Config.consoleText | quote }}
    href: '{{ "{{" }} $host := (lookup "route.openshift.io/v1" "Route" "{{ .Config.namespace }}" "openshift-gitops-server").spec.host {{ "}}" }}{{ "{{" }} skipObject (not $host) {{ "}}" }}https://{{ "{{" }} $host {{ "}}" }}'
    ```

=== "After Helm (in the Policy)"

    ```yaml
    text: "Red Hat OpenShift GitOps"
    href: '{{ $host := (lookup "route.openshift.io/v1" "Route" "openshift-gitops" "openshift-gitops-server").spec.host }}{{ skipObject (not $host) }}https://{{ $host }}'
    ```

    Helm filled in the text and the namespace. The rest is now an ACM template.

=== "On the managed cluster"

    ACM looks up the cluster's own Route and writes `href: https://<route host>`. Until the Route
    exists, `skipObject` leaves the ConsoleLink out instead of creating a broken link.

??? failure "Forgetting to escape"
    Usually fails at render: Helm's `lookup` returns an empty map, so reading a field fails
    (`nil pointer evaluating interface {}.<field>`), and Helm doesn't know ACM-only functions
    (`function "fromSecret" not defined`). Some mistakes render silently: an unescaped
    `.ManagedClusterName` becomes an empty string. Check the rendered Policy
    ([Validation](../develop/validation.md)).

Helm evaluates only converter files, so ACM templates inside values, such as
`templates.<t>.customMessage.noncompliant`, are written unescaped: `"{{ .DefaultMessage }}: ..."`.
Reading hub secrets: [Secrets](../develop/elements.md#secrets).

## Rendered names

Names end with the Application (and Helm release) name, `<element>-<cluster>`. On the hub itself,
`hubName` from the bootstrap command stands in for the cluster name, since ACM calls the hub
`local-cluster` ([The hub](architecture.md#the-hub)).

| Object | Name |
|---|---|
| Policy | `<policy>-<element>-<cluster>` |
| ConfigurationPolicy | `<policy>-<template>` |
| OperatorPolicy | `install-<k>` |
| Placement, PlacementBinding | `<element>-<cluster>` |

Everything lives in `pstack` on the hub, with ConfigurationPolicies and OperatorPolicies inside the
Policy YAML ([The objects](acm.md#the-objects)). Where each copy lives and how to look at it:
[How a Policy reaches a cluster](acm.md#how-a-policy-reaches-a-cluster).

!!! warning "Renaming deletes and recreates Policies"
    Element, policy and template names are part of every object name. Renaming one deletes its
    Policies and creates new ones on every cluster that has the element
    ([Removal and pruning](removal.md)).

### Naming limits

ACM names the replicated copy `<policyNamespace>.<policy>-<element>-<cluster>`. Its admission
webhook rejects a root Policy whose namespace and name exceed 62 characters together, so the sync
fails with `the combined length of the policy namespace and name cannot exceed 62 characters` and
the Policy is never created. A ManagedCluster can't be renamed: a cluster name that is too long
means re-importing it.

```text
pstack.addressing-metallb-nonprod-west-1     (40 characters)
│      │          │       └ cluster: you choose it
│      │          └ element: fixed by the element
│      └ policy: fixed by the element
└ policyNamespace (7 with the dot, leaves 56)
```

!!! warning "Keep cluster names and `hubName` to 30 characters"
    You control only the last part. `hubName` counts because it takes the cluster's place on the
    hub. The longest shipped policy and element pair, `pstack.ingress-cert-cert-manager-`, is 33
    characters, which leaves 30. Element authors keep to that budget: element name at most 17
    characters, policy plus element at most 24 ([Naming](../develop/elements.md#naming)).

CI checks every element against a 30-character cluster name, and each fleet file against the
elements it enables ([Fixtures](../develop/validation.md#fixtures)). Nothing rejects a long cluster
name on its own, so a 35-character cluster passes until a PR enables a longer-named element.

### Template and lifecycle names

ConfigurationPolicy and OperatorPolicy names carry no cluster name, so cluster length doesn't
affect them, but they are capped at 63 characters and must be unique across every Policy on a
cluster. Policy names such as `config`, `install` and `ready` are shared by many elements, so
authors pick distinctive template names (`metallb-instance`, not `instance`), and CI fails a clash
between elements ([Template names are per cluster](acm.md#how-a-policy-reaches-a-cluster)).

`lifecycle/` is the exception: every built cluster's release lands on the hub, so it appends the
cluster to template names (`present-credentials-<cluster>`). Its longest names fit a 38-character
cluster, but a built cluster also gets element Applications once imported, so keep it to 30.

## Reading an element's README

Each generated `stack/<element>/README.md`
([browse](https://github.com/PolicyStack/PolicyStack/tree/main/stack)) lists what a values layer can set.

| Section | Shows | You set |
|---|---|---|
| Title and first paragraph | What the element does | `stack.<el>.enabled: true` |
| *Optional pieces* | Entries shipped `enabled: false` | The `Turn on with` key, under `stack.<el>` |
| *Settings* | Every `config` key with its default | `stack.<el>.config.<setting>` |
| *Operators* | Each operator's package, channel, source, namespace and pinned versions | `stack.<el>.operatorPolicies.<k>...`, where `<k>` is the Operator policy name minus `install-` ([Operator versions](../guides/operators.md)) |
| *Policies* | Each Policy's hub name, its dependencies, and every template with its action, severity, waits and source file | `stack.<el>.policies.<p>...` |

In the *Policies* tables, `inform (always)` marks an `InformOnly` template, `(off)` an optional one,
and "compliant while pending" a template with `ignorePending`.
