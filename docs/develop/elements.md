# Writing an element

Read [How an element is built](../concepts/elements.md) first: folders under `converters/` create
Policies and templates, and `values.yaml` only configures them. ACM terms (Policy, ConfigurationPolicy, OperatorPolicy,
`musthave`, inform/enforce) are explained in [ACM policies in brief](../concepts/acm.md).

Every key the library reads is in the
[policy-library README](https://github.com/PolicyStack/PolicyStack/blob/main/lib/policy-library/README.md#reference).

## Before you start

| Need | For | Without it |
|---|---|---|
| `pip install -r tools/requirements.txt` (PyYAML) | `create-element.sh` and `tools/doc-generator.py` | The script creates `stack/<name>/`, then stops with `README not generated: ...`. Run the generator it names; don't rerun the script, which refuses an existing directory |
| `mise install`, then `mise activate` ([Setup](../contributing.md#setup)) | The Go, Helm and prek versions pinned in `mise.toml`. The validator and hooks need them | `make -C tools/validator` can't find `go`, or renders with a different Helm than Argo CD |
| `prek install` (optional) | Runs the repo hooks, including `element-readmes`, on each commit | A stale README fails CI instead of your commit |
| A nonprod cluster in your fleet. Its fleet file, `fleet/<cluster>.yaml`, says which Git revision and values layers it gets ([Fleet files](../concepts/overview.md#fleet-files)) | Steps 10-12 | You can't try the element on a cluster. Stop after step 9 and rely on CI |

policy-library lives in this repo, in `lib/policy-library`. Your `Chart.yaml` declares it with
`repository: file://../../lib/policy-library` and a floor such as `version: "^4.0.0"`, which
`create-element.sh` copies from the sample. Helm packages it into `stack/<name>/charts/`
(gitignored) on every `preview` and `validate`, and Argo CD does the same when it renders. If your
element needs a library feature added in 4.N, raise the floor to `^4.N.0`
([Library changes](../contributing.md#library-changes)).

## Workflow

1.  **Scaffold.**

    ```sh
    tools/create-element.sh demo "Demo element"
    ```

    Copies the [sample element](#sample-element) to `stack/demo/`, renames `my-element` to `demo`
    and `myElement` to its camelCase values key, and generates the README. It refuses a name that
    isn't kebab-case, is over 17 characters or collides with another element (POLICY091); see
    [Naming](#naming) for why.

    In upstream PolicyStack (where `.release-please/` exists) it also adds copier's answers
    template, so adopters can copy the element from the next release
    ([Releases](../contributing.md#releases)). In your own repository it doesn't: the element is
    local, and copier never touches it. Either way the element starts as
    `policystk.io/stability: preview` ([Versions and deprecation](#versions-and-deprecation)).

    The copy is a working example: operator `demo` points at package `demo-operator`,
    which doesn't exist, and `converters/install/demo-instance.yaml` is a sample ConfigMap. Replace
    or delete both in steps 2 and 3.

2.  **Write converters.** A converter is one file, `converters/<policy>/<template>.yaml`. Each
    directory becomes a Policy, each file in it a ConfigurationPolicy named `<policy>-<template>`
    ([rendered names](../concepts/elements.md#rendered-names)). Put the manifests you want on the
    cluster in it, several separated by `---` if needed ([Converter shapes](#converter-shapes)).
    `converters/install/demo-instance.yaml` renders as:

    ```yaml title="Policy install-demo-<cluster> (excerpt)"
    kind: Policy
    metadata:
      name: install-demo-<cluster>          # Policy install of release demo-<cluster>
    spec:
      policy-templates:
        - objectDefinition:
            kind: ConfigurationPolicy
            metadata:
              name: install-demo-instance
            spec:
              object-templates:
                - complianceType: musthave      # the fields you list must match; others are left alone
                  objectDefinition:
                    apiVersion: v1
                    kind: ConfigMap
                    ...                         # your file, as written
    ```

    !!! warning "Pasting `oc get -o yaml` output"
        Strip `status` and every server-set metadata field: `uid`, `resourceVersion`, `generation`,
        `creationTimestamp`, `managedFields`, `ownerReferences` and the
        `kubectl.kubernetes.io/last-applied-configuration` annotation. ACM compares every field you
        list, and it can't set `status` or server-set fields, so a copied one keeps the template
        NonCompliant forever or ties it to one instance of the object.

    `.yml` files, files directly under `converters/` and names starting with `_` are not discovered
    ([partials](#partials-and-file-reuse)). POLICY021 warns when nothing renders one.

3.  **Declare operators.** Operators need no converter. Set `namespace`, `subscription.name`,
    `subscription.channel` and `displayName` under `operatorPolicies.<key>`. The library adds three templates to Policy
    `install`: `install-<key>-ns` (the Namespace), `install-<key>` (the OperatorPolicy, which
    creates the OperatorGroup and Subscription) and `install-<key>-status` (an inform check for a
    CSV with that `displayName` in phase `Succeeded`). Find the values on a cluster:

    ```sh
    oc get packagemanifests -n openshift-marketplace \
      -o custom-columns=NAME:.metadata.name,SOURCE:.status.catalogSource,DEFAULT:.status.defaultChannel | grep -i <product>
    # NAME is subscription.name, SOURCE subscription.source, DEFAULT the channel most clusters want
    oc get packagemanifest <package> -n openshift-marketplace \
      -o jsonpath='{range .status.channels[*]}{.name}: {.currentCSVDesc.displayName} {.currentCSVDesc.installModes[?(@.supported==true)].type}{"\n"}{end}'
    # per channel: displayName, then the supported install modes
    ```

    !!! danger "A wrong `displayName` never goes green"
        It defaults to `subscription.name`, which is rarely the display name. The status check then
        never matches: it stays NonCompliant, and every template that waits for the operator stays
        Pending, which `ignorePending` shows as Compliant. You see `install-<key>-status`
        NonCompliant on the hub while `oc get csv -n <namespace>` on the cluster shows the operator
        `Succeeded`. Compare that CSV's `spec.displayName` with yours.

    Without `operatorGroup.targetNamespaces` the OperatorGroup watches all namespaces. An operator
    whose install modes lack `AllNamespaces` fails to install that way: set
    `targetNamespaces: [<namespace>]` (`stack/compliance`). Installing into `openshift-operators`?
    Set `operatorGroup.name: global-operators` to reuse the existing one, because a second
    OperatorGroup in a namespace breaks OLM.

    No operator? Delete both `operatorPolicies` and the sample's `waitForOperator`. Deleting only
    `operatorPolicies` fails the render:
    `waitForOperator "demo" on policy "install" matches no enabled entry in operatorPolicies`.

4.  **Put configuration that needs the operator in its own Policy.** A CR, or anything in a
    namespace or CRD the operator creates, goes in its own Policy that depends on `install`, with
    `waitForOperator` on the template that needs the CRD
    ([waiting and ordering](../concepts/elements.md#waiting-and-ordering)).
    Policy `install` then means "operator installed", which other elements can wait on, and a layer
    can turn the configuration off without unmanaging the operator. The sample keeps its ConfigMap
    in `install` with `waitForOperator` only to stay one Policy; that works too. From
    `stack/metallb/values.yaml`:

    ```yaml
    policies:
      config:
        dependencies:
          - name: install           # Policy config-metallb-<cluster> stays Pending until install is Compliant
        templates:
          metallb-instance:
            waitForOperator: metallb  # this template waits for install-metallb-status
    ```

5.  **Move site data into `config`.** Site data is anything that differs between clusters or
    environments. Converters read it as `.Config`
    ([merge rules](../concepts/elements.md#settings-config-and-config)). Expose curated settings, a
    named key with a working default, and build the manifest in the converter. The sample does this
    with `logLevel`: `config.logLevel: info` in `values.yaml`, `logLevel: {{ .Config.logLevel | quote }}`
    in the converter. A layer then sets `logLevel: debug` instead of copying a CR spec. Nothing
    checks a setting's type. A map of name to spec is fine when the object is nothing but site data
    (`stack/metallb` `ipAddressPools`).

    `config` in the element's `values.yaml` is the contract:

    - Every top-level key a converter reads must be declared there, under the element's `config` or
      the `config` of each template that renders the converter (`stack/compliance` declares
      `severity` only per template). An undeclared key renders as null, and POLICY022 fails the PR.
    - A layer may only set declared top-level keys of the element's `config`. POLICY035 fails a typo
      that would otherwise do nothing. Keys below the top level are not checked.
    - The comment above each key becomes its row in the README.

6.  **Preview.**

    ```sh
    make -C tools/validator preview ELEMENT=demo CLUSTER=nonprod-west-1
    ```

    Turns the element on and prints `demo.yaml`, the Policies after Helm, and
    `demo.evaluated.yaml`, the objects ACM would apply after resolving ACM templates on an empty
    cluster.

    - `CLUSTER` names a fixture, a made-up fleet file in `tools/validator/testdata/clusters/`. In
      your repository, which has no fixtures, it names one of your fleet files instead. Without `CLUSTER`
      every fixture renders and only the file paths print. Output goes to a new temporary
      directory, which is left in place; `PREVIEW=<dir>` (relative to `tools/validator`) writes it
      there instead.
    - Only `stack.demo.enabled: true` is forced, so pieces shipped `enabled: false` stay off. To see
      one, write a values file that turns it on and pass it with `LAYER`:

        ```yaml title="/tmp/on.yaml"
        stack:
          demo:
            policies:
              install:
                templates:
                  demo-netpol:
                    enabled: true
        ```

        `make -C tools/validator preview ELEMENT=demo CLUSTER=nonprod-west-1 LAYER=/tmp/on.yaml`

    - Preview pretends the cluster is empty. A template that reads the cluster with `lookup` finds
      nothing, and an object it hides with `skipObject` until something exists stays hidden
      ([Helm templates and ACM templates](../concepts/elements.md#helm-templates-and-acm-templates)).
      To see what it does on a real cluster, save the objects it reads and pass them with
      `OBJECTS`. machine-health, for example, reads the MachineSets:

        ```sh
        oc get machinesets -n openshift-machine-api -o yaml > /tmp/ms.yaml
        make -C tools/validator preview ELEMENT=machine-health CLUSTER=nonprod-west-1 OBJECTS=/tmp/ms.yaml
        ```

    - Relative `LAYER` and `OBJECTS` paths start at the repository root, unlike `PREVIEW`.
    - Once a run shows the result you want, you can keep it as a [test case](#tests): the `LAYER`
      file becomes its `values.yaml` and the `OBJECTS` file its `cluster.yaml`.

    What the two files show and their limits: [Preview](validation.md#preview).

    !!! note "Step 7 is upstream only"
        copier leaves the fixtures and `tools/validator/testdata/inputs.yaml` out of your
        repository, so there `preview` renders your fleet files and there is no all-on run. Go
        from step 6 to step 8.

7.  **Give the all-on run its inputs.** Fixtures leave a new element off, so CI renders it only in
    the all-on run, which turns it and every entry it ships `enabled: false` on by itself
    ([Profiles](validation.md#profiles)). If one of those entries ranges over a `config` map, add a
    sample entry for it to `tools/validator/testdata/inputs.yaml` under the element's values key:
    an empty map fails POLICY082 ([Converter shapes](#converter-shapes)). Settings that conflict
    with the all-on run go in `tools/validator/testdata/profiles/variants.yaml`.

    ```yaml title="tools/validator/testdata/inputs.yaml"
    stack:
      demo:               # the values key: cert-manager would be certManager
        config:
          hosts: {example: {address: 10.0.0.1}}
    ```

8.  **Validate.**

    ```sh
    make -C tools/validator validate ELEMENT=demo
    ```

    Runs every [rule](../reference/rules.md) on this element. Repo-wide rules such as POLICY091
    still read every element. Each finding names the rule, element and source line;
    [Reading the output](validation.md#reading-the-output) explains them.

9.  **Regenerate the README** after any change to `Chart.yaml`, `values.yaml` or `converters/`:

    ```sh
    python tools/doc-generator.py --element demo
    ```

    With `prek install`, the `element-readmes` hook rewrites a stale README and fails the commit;
    `git add` it and commit again. CI fails on a stale README ([Element reference](#element-reference)).

10. **Pin a cluster to your branch.** On `feature/demo`, turn the element on in the cluster's own
    layer:

    ```yaml title="values/clusters/nonprod-west-1.yaml"
    stack:
      demo:
        enabled: true
    ```

    Push `feature/demo` to the repository Argo CD reads; a branch in a personal fork doesn't
    resolve. Then, from a separate branch, open a PR to the default branch that changes only the
    cluster's fleet file, and merge it:

    ```yaml title="fleet/nonprod-west-1.yaml"
    revision: feature/demo
    ```

    Fleet files are read only from the default branch, so an open PR changes nothing, and the same
    change on `feature/demo` would merge the element with it. Everything else, `stack/` and
    `values/` included, now comes from `feature/demo` for this cluster: the element and any other
    difference between its old revision and your branch. The PR's Render Diff comment shows exactly
    that ([Promoting and rolling back](../guides/rollout.md#promoting-and-rolling-back)). Each push to
    the branch reaches the cluster within minutes.

11. **Read the result** on the hub with
    `oc get policies.policy.open-cluster-management.io -n nonprod-west-1`; the element's Policies
    are `pstack.<policy>-demo-nonprod-west-1` ([Compliance states](../concepts/acm.md#compliance-states)).
    No `demo` Policies a few minutes after the merge means the render failed:
    `oc get application demo-nonprod-west-1 -n openshift-gitops -o jsonpath='{.status.conditions}'`
    shows the `ComparisonError`.

    The element starts in `inform`, which changes nothing on the cluster, so new config never reads
    Compliant there:

    - Objects that don't exist yet are NonCompliant. Inform creates nothing and approves no
      operator install.
    - Templates that wait for the operator are Pending, and `ignorePending` reports them as
      Compliant. That green means "not checked yet".

12. **Choose the default action and un-pin.** Check that every violation is one you expect, then
    pick how the element ships.
    `default.remediationAction: enforce` in its `values.yaml` changes every cluster that enables it
    at once; `inform` leaves each layer to opt in with
    `stack.demo.default.remediationAction: enforce`.

    Once everything is Compliant, update `feature/demo` from the default branch and, in the
    element's PR, set `revision` in `fleet/nonprod-west-1.yaml` back to the default branch. The
    merge then un-pins the cluster in the same commit (POLICY052 checks a pin to the base branch
    against the merge commit), so it doesn't matter if GitHub deletes the branch on merge. Never
    delete a branch while a fleet file pins it: `policystack` stops generating for every cluster on
    that hub ([When a revision breaks](../reference/fleet.md#when-a-revision-breaks)).

## Sample element

The tabs show the live files in `tools/sample-element/`, so they always match the repo: one
operator, one converter reading `.Config`, one optional template. `create-element.sh` renames
`my-element` to your name and `myElement` to your values key. `README.md` is
[generated](#element-reference).

=== "values.yaml"

    ```yaml
    --8<-- "tools/sample-element/values.yaml"
    ```

=== "converters/install/my-element-instance.yaml"

    ```yaml
    --8<-- "tools/sample-element/converters/install/my-element-instance.yaml"
    ```

=== "converters/install/my-element-netpol.yaml"

    ```yaml
    --8<-- "tools/sample-element/converters/install/my-element-netpol.yaml"
    ```

=== "Chart.yaml"

    ```yaml
    --8<-- "tools/sample-element/Chart.yaml"
    ```

- `Chart.yaml` and `templates/policy.yaml`: leave them as they are
  ([Anatomy](../concepts/elements.md#anatomy)). Named templates several converters share go in
  `templates/_helpers.tpl`; converters can `include` them (`stack/compliance`
  `compliance.waivedRules`).
- `versions: []` follows the channel. Pin per environment in layers
  ([Operator versions](../guides/operators.md)).

## What you leave out

Write a key only when its default is wrong for your element. An arrow means "the first one set
wins, left to right". Template means `policies.<p>.templates.<t>`, operator means
`operatorPolicies.<k>`.

| Key | Resolves to |
|---|---|
| `enabled` on the element | **off** unless `true`. Elements ship `false`; a layer turns them on |
| `enabled` on a policy, template or operator | on |
| `policies` | one Policy per `converters/` directory, plus `install` when there are operators |
| `policies.<p>.templates` | one template per `converters/<p>/*.yaml` |
| `remediationAction` | `policies.<p>` → `default` → `inform`. `global.remediationAction: inform` overrides it ([Dry run](../guides/rollout.md#dry-run)) |
| `severity` | template or operator → `policies.<p>` → `default` → `low` |
| `categories`, `controls`, `standards` | `policies.<p>` → `default` → none |
| template `complianceType` | `musthave` (fields you list must match; [all three](../concepts/acm.md#configurationpolicy)). `mustonlyhave` also removes fields you don't list; `mustnothave` deletes the object under enforce |
| template or operator `ignorePending` | `false`; `true` when `waitForOperator` is set, so a template waiting on the operator counts as Compliant |
| operator `subscription.source`, `subscription.sourceNamespace` | `redhat-operators`, `openshift-marketplace` |
| operator `upgradeApproval` | `Automatic` |
| operator `operatorGroup.name` | `subscription.name`, watching all namespaces |
| operator `displayName` | `subscription.name` |

!!! danger "Clearing `InformOnly` enforces the template"
    A template without it takes its Policy's action, so a `mustnothave` check starts deleting. The
    validator fails a layer that clears one an element ships (POLICY042).

!!! warning "Template `remediationAction` accepts only `InformOnly`"
    It keeps one template reporting inside an `enforce` Policy
    ([inform, enforce and InformOnly](../concepts/acm.md#inform-enforce-and-informonly)). Set it on
    every template that only reports: readiness checks and `mustnothave` signals. Any other value
    fails the render: `remediationAction must be one of the following: "InformOnly", "", null`.

## Converter shapes

The library runs each converter through Helm with the usual `.Values`, `.Release` and `.Files`,
plus `.Config`. It then looks at the trimmed **output**, not your source, to pick the
ConfigurationPolicy field:

=== "One object"

    ```yaml
    apiVersion: v1
    kind: ConfigMap
    metadata:
      name: my-element
      namespace: my-element
    data:
      logLevel: {{ .Config.logLevel | quote }}
    ```

    Renders one `object-templates` entry: `complianceType: musthave` and this ConfigMap as its
    `objectDefinition`.

=== "Documents"

    One `object-templates` entry per `---` document. Empty documents are dropped. With
    `config.maps: {a: {k: "1"}, b: {k: "2"}}` this renders two entries, ConfigMaps `a` and `b`:

    ```yaml
    {{- range $name, $data := .Config.maps }}
    ---
    apiVersion: v1
    kind: ConfigMap
    metadata:
      name: {{ $name }}
      namespace: my-element
    data: {{- toYaml $data | nindent 2 }}
    {{- end }}
    ```

    Helm consumes the `{{- range` action, so the output starts with `---`, not `-`, and this is
    not raw. Put `---` first inside a `range` or `if`, and between objects elsewhere. The
    template's `complianceType`, `metadataComplianceType`, `recordDiff`, `recreateOption` and
    `objectSelector` apply to every document: set them on `policies.<p>.templates.<t>`, as
    `stack/metallb` does with `complianceType: mustonlyhave`. A Helm `range` or `if` is never a
    reason for a raw list.

    !!! note
        A `---` must start the line and stand alone to separate documents. A leading `---` and
        full-line `#` comments are fine. `--- # c` is not a separator: at the top of the file it
        makes the output start with `-`, so it is treated as raw; between objects it stays inside
        the previous document and the render fails with a YAML parse error. Put the comment on its
        own line.

=== "Raw list"

    Output starting with `-`, `[` or `{{` goes verbatim into `object-templates-raw`, a string ACM
    evaluates on the managed cluster as a whole. Use it only when:

    - the cluster decides how many objects there are (an ACM `range` over a `lookup`),
    - the cluster decides whether an object exists and the condition takes more than a line.
      A short condition is `skipObject` inside one of the object's fields
      (`stack/acs/converters/central/console.yaml`),
    - the cluster decides whether a field exists (an ACM `if` around a key,
      `stack/cim/converters/hub/cim-provisioning.yaml`),
    - several ACM statements compute a number or boolean (`podsPerCore` in the kubelet
      converters). A block scalar always yields a string, so the logic can't move into the field,
    - one object must not apply unless another's lookups succeed, or ACM variables are shared
      between objects. With documents, ACM resolves each object on its own and a failed object
      doesn't stop the others,
    - objects in one template need different `complianceType` or other entry options.

    Say which in the converter's header comment. In practice a leading `{{` after Helm comes from
    an escaped ACM template
    ([Helm templates and ACM templates](../concepts/elements.md#helm-templates-and-acm-templates)):

    ```yaml
    {{ "{{-" }} range (lookup "v1" "Namespace" "" "" "team=a").items {{ "}}" }}
    - complianceType: musthave
      objectDefinition:
        apiVersion: v1
        kind: ConfigMap
        metadata:
          name: my-element
          namespace: {{ "{{" }} .metadata.name {{ "}}" }}
    {{ "{{-" }} end {{ "}}" }}
    ```

    Renders `object-templates-raw: |` followed by this block with the escapes removed
    (`{{- range (lookup ...` on the first line). You write each `complianceType` yourself, so the
    template's `complianceType`, `metadataComplianceType`, `recordDiff`, `recreateOption` and
    `objectSelector` don't apply. A raw list must be the template's only output; next to another
    document, or in a `file` list, it fails with
    `renders a raw object list next to other documents`. `disableTemplating` on a raw list fails
    with `sets disableTemplating but renders a raw object list`: ACM never parses
    `object-templates-raw` with templates disabled, so the template would apply nothing.

Output that is empty renders `object-templates-raw` as the string `[]` (an empty raw list). ACM
reports a ConfigurationPolicy with no objects as Compliant without checking anything, so a Policy
whose templates are all empty fails POLICY082. The usual cause is a converter ranging over a
`config` map whose default is `{}` (`stack/metallb` `ipAddressPools`): give the map an entry
wherever the template is enabled, and in the test profile (step 7).

### Escaping

Every ACM `{{ }}` in a converter is escaped from Helm as `{{ "{{" }} ... {{ "}}" }}`; why, and the
errors an unescaped one gives, are in
[Helm templates and ACM templates](../concepts/elements.md#helm-templates-and-acm-templates). To
use a setting inside an ACM expression, leave that part unescaped so Helm fills it in first:
`'{{ "{{" }} lookup "v1" "ConfigMap" "{{ .Config.namespace }}" "x" {{ "}}" }}'` reaches ACM as
`{{ lookup "v1" "ConfigMap" "my-ns" "x" }}`. Escaped, ACM receives `.Config`, which it doesn't
have, and POLICY081 fails. `make preview` shows both stages: `<element>.yaml` after Helm,
`.evaluated.yaml` after ACM.

ACM logic that feeds one value goes inside that value, so the object stays a document. A short
expression is one quoted action, as in `stack/user-monitoring/converters/ready/statefulsets.yaml`.
Longer logic goes in a block scalar as `{{-` lines, ending with one action without the dash that
prints the value (`stack/user-monitoring/converters/config/enable.yaml`):

```yaml
data:
  config.yaml: |
    {{ "{{" }}- $cm := lookup "v1" "ConfigMap" "openshift-monitoring" "cluster-monitoring-config" {{ "}}" }}
    {{ "{{" }}- $existing := index ($cm.data | default dict) "config.yaml" | default "" | fromYaml | default dict {{ "}}" }}
    {{ "{{" }} set $existing "enableUserWorkload" true | toYaml | autoindent {{ "}}" }}
```

Each `{{-` removes the line break before it, so the value holds only the last action's output.
The result is always a string. A number or boolean needs one quoted action ending in `| toInt` or
`| toBool`, which ACM unquotes; if that doesn't fit on a line, keep the raw list.

## Partials and file reuse

When and why to share a converter is in
[Partials and reuse](../concepts/elements.md#partials-and-reuse). To do it:

1.  Name the shared file or its directory with a leading `_` (`converters/findings/_findings.yaml`,
    `converters/_shared/`), so discovery doesn't turn it into a template or Policy of its own.
2.  Point each template at it with `templates.<t>.file`: the path under `converters/` without
    `.yaml` (`file: findings/_findings`), or a list whose objects are concatenated
    (`file: [_shared/acs-namespace, secured/tls]`). Give each template its own `config` if the
    partial should render differently.
3.  Preview. A path that doesn't exist fails with
    `converters/<path>.yaml, a file of <p>-<t>, is missing or empty`. A raw converter can't be in
    a list ([Converter shapes](#converter-shapes)).

`file` also replaces a discovered `converters/<p>/<t>.yaml`; POLICY021 then warns that the file is
unused.

## Optional pieces

Ship a policy, template or operator with `enabled: false` for things only some clusters want. A
layer turns it on with its full path:

```yaml title="values/clusters/nonprod-west-1.yaml"
stack:
  demo:
    policies:
      install:
        templates:
          demo-netpol:
            enabled: true
```

The README lists it under *Optional pieces* with that path. Give every input it reads a working
default in `config`. A `config` map with no sensible default stays `{}`: say in its comment that
the layer turning the piece on must fill it, or CI fails POLICY082 for that cluster
([Converter shapes](#converter-shapes)).

## Secrets

Values live in Git, so secrets don't. A converter reads them on the hub at runtime with a hub
template, `{{hub ... hub}}`
([Hub and managed-cluster templates](../concepts/acm.md#hub-and-managed-cluster-templates)). The
propagator re-resolves it when the Secret changes, so a rotation reaches clusters without a
commit. `stack/acs/converters/secured/tls.yaml`:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: '{{ "{{" }}hub if eq (index .ManagedClusterLabels "local-cluster") "true" hub{{ "}}" }}{{ "{{" }} skipObject {{ "}}" }}{{ "{{" }}hub end hub{{ "}}" }}cluster-registration-secret'
  namespace: stackrox
type: Opaque
data: '{{ "{{" }}hub copySecretData "stackrox" "cluster-registration-secret" hub{{ "}}" }}'
```

The `name` line skips the object on the hub itself (label `local-cluster: "true"`): there the hub
template emits `{{ skipObject }}`, which the cluster then runs, because the source Secret already
lives on the hub and copying it onto itself would overwrite it.

- `copySecretData` copies every key of the hub Secret's `data`, not its type, labels or
  annotations.
- `fromSecret <ns> <name> <key>` returns one key's base64 value, so it belongs under `data`. A
  missing key returns `''`; a missing Secret is a template error.
- By default hub templates may only read the policy namespace (`pstack`). `stack/acs` reads
  `stackrox`, so its Policy runs them as a ServiceAccount:

    ```yaml
    policies:
      secured:
        hubTemplateOptions:
          serviceAccountName: acs-hub-templates
    ```

    You create that ServiceAccount in `pstack` and give it read access to exactly what the
    templates read. ACS does it in its `central` Policy, which ships `enabled: false` and is turned
    on only in the hub's layer (`values/acm/<hub>.yaml`), so it runs on the hub where `pstack` is.
    Its `hub-access` template (`stack/acs/converters/central/hub-access.yaml`) grants get/list/watch
    on the one Secret and Route, plus ManagedClusters for `.ManagedClusterLabels`. Without
    `serviceAccountName` the propagator refuses the lookup and POLICY081 fails; without the RBAC
    the hub denies it.

## Schemas

You need this only when an ACM template in one of your converters calls `lookup` on a kind the
validator doesn't know. Most elements never do.

`preview` and `validate` run your ACM templates on a pretend cluster inside the validator, so a
broken template fails on your machine instead of on a real cluster (POLICY081,
[ACM templates](validation.md#acm-templates)). The pretend cluster only knows these kinds:

- every plain Kubernetes kind;
- the kinds OpenShift's own API server provides, such as Route, Project and BuildConfig;
- every OpenShift or operator kind an upstream element already looks up, such as ClusterVersion and
  MachineSet.

Many kinds that every OpenShift cluster has are not on that list. MachineConfigPool is one, because
no upstream element looks it up. Don't try to predict it. Run `preview` or `validate`, and add the kind
when you see this error. Here `stack/demo/converters/config/pools.yaml` reads the worker pool:

```yaml title="stack/demo/converters/config/pools.yaml (line 7)"
  paused: '{{ "{{" }} (lookup "machineconfiguration.openshift.io/v1" "MachineConfigPool" "" "worker").spec.paused | toString {{ "}}" }}'
```

```text
error POLICY081 [demo] config-pools (managed template): at <lookup "machineconfiguration.openshift.io/v1" "MachineConfigPool" "" "worker">: error calling lookup: one or more API resources are not installed on the API server: a kind an element looks up and the validator does not know goes in the element's schemas/ (https://policystk.io/develop/elements/#schemas)
    at /path/to/policystack/stack/demo/converters/config/pools.yaml:7
```

The first two arguments of the `lookup` in the message name the kind to declare: apiVersion
`machineconfiguration.openshift.io/v1` and kind `MachineConfigPool`. `config-pools` is the
ConfigurationPolicy whose template does the lookup.

### Declaring a kind

Declare the kind with a CustomResourceDefinition (CRD) in the element's `schemas/` directory. A
stub with five fields is enough. Get the values from a cluster that has the kind:
`oc api-resources | grep -i machineconfigpool` prints the plural (`NAME`), the group and version
(`APIVERSION`) and whether it is namespaced (`NAMESPACED`).

```yaml title="stack/demo/schemas/machineconfigpools.machineconfiguration.openshift.io.yaml"
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: machineconfigpools.machineconfiguration.openshift.io # (1)!
spec:
  group: machineconfiguration.openshift.io
  names: {kind: MachineConfigPool, plural: machineconfigpools} # (2)!
  scope: Cluster # (3)!
  versions: [{name: v1, served: true, storage: true}] # (4)!
```

1.  `<plural>.<group>`, the CRD's name on the cluster.
2.  `plural` is optional.
3.  `Cluster` when `NAMESPACED` is `false`, `Namespaced` when it is `true`.
4.  Every version a `lookup` uses, with `served: true`.

Run `preview` again and the error is gone. A real CRD also carries an `openAPIV3Schema`, the
definition of every field. The validator doesn't read it, so leave it out. A full CRD from
`oc get crd <name> -o yaml` works too, but runs to thousands of lines.

- Only files ending in `.yaml` are read. A `.yml` file is ignored without a warning, and the
  error stays.
- One CRD per file, named after its `metadata.name`, is the convention. The validator doesn't
  check file names.
- `schemas/` covers its own element only. Two elements that look up the same kind each declare it.
- A kind the validator already knows keeps its built-in definition. Declaring it again does
  nothing and doesn't warn.
- Declaring a kind creates no objects of it: the `lookup` above still finds nothing. To see what
  the template does when a MachineConfigPool exists, pass one with `OBJECTS` in
  [preview](validation.md#preview) or put it in a test case's `cluster.yaml` ([Tests](#tests)).
- An object in `OBJECTS` or `cluster.yaml` also makes its kind known, but only for that run.
  `validate` runs without objects, so declare the kind in `schemas/` anyway.
- A `lookup` of the CRD itself, for example to check that an operator is installed, finds it, as
  on a real cluster.
- The lifecycle chart reads `lifecycle/schemas/`, one directory for all
  [engines](../concepts/lifecycle.md).

If a file in `schemas/` is broken, the validator ignores the whole directory and warns, so the
lookup error comes back too. Fix the warning first:

```text
warning POLICY081 [demo] schemas/ ignored: CustomResourceDefinition machineconfigpools.machineconfiguration.openshift.io: needs spec.group, spec.names.kind and spec.scope Namespaced or Cluster
    at /path/to/policystack/stack/demo/schemas
```

The same warning covers a file that isn't an `apiextensions.k8s.io/v1` CRD and a CRD declared twice.

!!! warning "Call it `schemas/`, never `crds/`"
    Helm installs every file in a chart's `crds/` directory, so Argo CD would install these stubs
    on the hub. Nothing in `schemas/` becomes a Kubernetes object: only the validator reads it.
    It is also unrelated to [CRD schemas](validation.md#crd-schemas) (POLICY080), which check the
    rendered Policies against ACM's own CRDs.

!!! note "Hub templates"
    Hub templates (`{{hub ... hub}}`) know the kinds in `schemas/` too, but the validator's hub
    holds no objects of them, and `OBJECTS` and `cluster.yaml` never reach the hub. A hub template
    that reads a field of an object an operator creates on the hub fails POLICY081, the way a
    missing object does ([ACM templates](validation.md#acm-templates)). Giving the hub such an
    object is a change to the validator's Go code (`hubObjects` in
    `tools/validator/internal/acmtemplates/acmtemplates.go`, which holds the ACS central Route
    today). Open an issue upstream if you need one.

## Tests

A test case records one expected result of an element: with these values, on a cluster holding
these objects, the element must create or delete these objects and must not touch those.
`make -C tools/validator test-element` renders the element on your machine, with no cluster, and
compares. If a later edit changes the result, you find out there instead of on a cluster.

A case is a saved [preview](validation.md#preview) run. Its `values.yaml` is the `LAYER` file, its
`cluster.yaml` is the `OBJECTS` file, and `expected.yaml` and `absent.yaml` write down what the
evaluated file must and must not hold.

Tests are optional. Write one when what an element creates depends on values or on what is already
on the cluster, and a wrong result would hurt: deletions, removals, guards that wait for something.
A converter that always creates the same object doesn't need one.

Tests don't compute compliance. `cluster.yaml` only feeds the templates' lookups; it is never
compared with `expected.yaml`. OperatorPolicies are not expanded, as in preview: a case sees their
`install-<operator>-ns` and `-status` ConfigurationPolicies, not the Subscription they create.

### Example: machine-health with worker checks off

machine-health creates a MachineHealthCheck for each MachineSet it finds, named after the
MachineSet. Setting `config.worker.enabled: false` turns the worker checks into `mustnothave`, so
ACM deletes them. Case `stack/machine-health/tests/worker-off/` checks that, on a cluster with a
worker, an infra and a storage MachineSet:

=== "values.yaml"

    ```yaml title="stack/machine-health/tests/worker-off/values.yaml"
    stack:
      machineHealth:
        config:
          worker:
            enabled: false
    ```

=== "cluster.yaml"

    ```yaml title="stack/machine-health/tests/worker-off/cluster.yaml"
    apiVersion: v1
    kind: List
    items:
      - apiVersion: machine.openshift.io/v1beta1
        kind: MachineSet
        metadata:
          name: c1-worker-a
          namespace: openshift-machine-api
        spec:
          template:
            metadata:
              labels:
                machine.openshift.io/cluster-api-machine-role: worker
      - apiVersion: machine.openshift.io/v1beta1
        kind: MachineSet
        metadata:
          name: c1-infra-a
          namespace: openshift-machine-api
        spec:
          template:
            metadata:
              labels:
                machine.openshift.io/cluster-api-machine-role: infra
      # Storage nodes: worker role, but storage is off by default, so no check either way.
      - apiVersion: machine.openshift.io/v1beta1
        kind: MachineSet
        metadata:
          name: c1-storage-a
          namespace: openshift-machine-api
        spec:
          template:
            metadata:
              labels:
                machine.openshift.io/cluster-api-machine-role: worker
            spec:
              metadata:
                labels:
                  cluster.ocs.openshift.io/openshift-storage: ""
    ```

=== "expected.yaml"

    ```yaml title="stack/machine-health/tests/worker-off/expected.yaml"
    # worker off deletes the worker MachineSets' checks; infra keeps its own.
    - complianceType: mustnothave
      objectDefinition:
        apiVersion: machine.openshift.io/v1beta1
        kind: MachineHealthCheck
        metadata:
          name: c1-worker-a
          namespace: openshift-machine-api
    - complianceType: musthave
      objectDefinition:
        apiVersion: machine.openshift.io/v1beta1
        kind: MachineHealthCheck
        metadata:
          name: c1-infra-a
          namespace: openshift-machine-api
        spec:
          selector:
            matchLabels:
              machine.openshift.io/cluster-api-machineset: c1-infra-a
    ```

=== "absent.yaml"

    ```yaml title="stack/machine-health/tests/worker-off/absent.yaml"
    - apiVersion: machine.openshift.io/v1beta1
      kind: MachineHealthCheck
      metadata:
        name: c1-storage-a
        namespace: openshift-machine-api
    ```

The worker MachineSet's check must be `mustnothave`, the infra one keeps its `musthave` check, and
the storage MachineSet gets no check at all. Run it:

```sh
make -C tools/validator test-element ELEMENT=machine-health CASE=worker-off
```

```text
stack/machine-health/tests/worker-off/
ok: no findings
```

`test-element` prints each case directory it runs, then its result. Leave out `CASE` to run every
case of the element, or both variables to run every case in `stack/`.

### The files in a case

| File | Holds |
|---|---|
| `values.yaml` | Optional. The values this case sets, written from `stack:` down like a file in `values/`. The key under `stack` is the element name in camelCase: `machine-health` is `machineHealth` |
| `cluster.yaml` | Optional. The objects on the managed cluster, which `lookup` finds. One object, or several in a `kind: List`, which is what `oc get <kind> -o yaml` prints. Not a bare YAML list, and not documents separated by `---`, which the repository's pre-commit YAML check rejects. Without it the cluster is empty |
| `expected.yaml` | A YAML list of objects the element must apply ([expected.yaml](#expected-yaml)) |
| `absent.yaml` | A YAML list of objects the element must not touch ([absent.yaml](#absent-yaml)) |

A case needs `expected.yaml`, `absent.yaml` or both. A directory with neither is skipped without a
message, so a misspelt name such as `expected.yml` means the case never runs: check that
`test-element` prints its directory.

Each case renders like this:

- Only this element is rendered, and its `enabled: true` is set for you. Policies,
  templates and operators the element ships `enabled: false` stay off unless `values.yaml` turns
  them on: api-hardening's cases set `policies.kubeadmin.enabled: true`.
- The values are the element's own `values.yaml`, then the case's `values.yaml`. Nothing from your
  repository's `values/` is read, so a case gives the same result in every repository. Put every
  setting the case depends on in its `values.yaml`.
- The cluster is called `test`.
- The validator adds the few values every render needs ([baseline](validation.md#baseline)). You
  can ignore them.
- ACM templates run as in preview: managed templates on a pretend cluster holding `cluster.yaml`
  and the CRDs in [`schemas/`](#schemas), hub templates on a hub that never sees `cluster.yaml`.

!!! note "What "applied" means in a test"
    An object is applied when a rendered ConfigurationPolicy lists it after its ACM templates run,
    whatever its `complianceType` (`mustnothave` included) and whatever the `remediationAction`.
    These are not applied:

    - an object `skipObject` drops;
    - an object whose template stops because `fromSecret`, `fromConfigMap` or `copySecretData`
      names an object `cluster.yaml` lacks (preview prints these marked
      `looks up an object the cluster lacks`);
    - an object whose template fails (POLICY081).

    A `lookup` that finds nothing doesn't stop a template: what the template does with the empty
    result decides.

### expected.yaml {#expected-yaml}

Each entry is written as in a ConfigurationPolicy's `object-templates`: a `complianceType` and an
`objectDefinition`. An entry passes when the element applies an object with:

- the same `apiVersion`, `kind` and name;
- the same namespace, or any namespace if the entry sets none;
- the same `complianceType`. An entry without one means `musthave`, so write it for an object the
  converter applies as `mustonlyhave` or `mustnothave`;
- every field the entry lists. As with ACM's `musthave`, fields the entry leaves out are not
  checked, so list only the fields this case is about.

Fields compare like this:

- A map matches when every key it lists matches. `data: {a: "1"}` matches
  `data: {a: "1", b: "2"}`.
- A list matches when each of its items matches some item in the object's list, in any order.
  Extra items in the object's list are ignored.
- Any other value must be equal and of the same type: `"1"` doesn't match `1`. Copy values as
  preview prints them.

### absent.yaml {#absent-yaml}

Entries are plain objects, not wrapped in `objectDefinition`. Only `apiVersion`, `kind`,
`metadata.name` and, if set, `metadata.namespace` and [`template`](#matching-one-template) are
compared; other fields are ignored. An entry
fails when the element applies an object with the same values, whatever its `complianceType`.

!!! warning "absent.yaml doesn't mean deleted"
    An `absent.yaml` entry means no ConfigurationPolicy lists the object at all. A `mustnothave`
    entry, which deletes the object, counts as applied and fails it. To check that the element
    deletes something, put a `mustnothave` entry in `expected.yaml`, as worker-off does for
    `c1-worker-a`.

### Matching one template

Two ConfigurationPolicies can list the same object. In api-hardening, `kubeadmin-absent` reports
Secret `kube-system/kubeadmin` with an inform-only `mustnothave`, and `kubeadmin-removal` deletes
it once its checks pass. Without a filter, an `expected.yaml` entry passes if any ConfigurationPolicy
lists a matching object, and an `absent.yaml` entry fails if any lists it.

To check one ConfigurationPolicy only, add `template` to the entry, at the top level in both files.
Its value is the ConfigurationPolicy name, `<policy>-<template>`: policy `kubeadmin`, template
`removal` is `kubeadmin-removal`. Preview prints it above each object
(`# kubeadmin-removal (mustnothave)`), and the element's README lists it under Template. Case
`kubeadmin-no-idp` checks that, on a cluster without an identity provider, removal leaves the
Secret while `kubeadmin-absent` still reports it:

=== "expected.yaml"

    ```yaml title="stack/api-hardening/tests/kubeadmin-no-idp/expected.yaml"
    # kubeadmin-absent reports the Secret on every cluster that is not a hosted control plane guest.
    - template: kubeadmin-absent
      complianceType: mustnothave
      objectDefinition:
        apiVersion: v1
        kind: Secret
        metadata:
          name: kubeadmin
          namespace: kube-system
    ```

=== "absent.yaml"

    ```yaml title="stack/api-hardening/tests/kubeadmin-no-idp/absent.yaml"
    # No identity provider: removal leaves the Secret, while kubeadmin-absent still reports it.
    - template: kubeadmin-removal
      apiVersion: v1
      kind: Secret
      metadata:
        name: kubeadmin
        namespace: kube-system
    ```

### Writing a case

1.  Create `stack/<element>/tests/<case>/`. Write `values.yaml` with the settings the case is
    about, and `cluster.yaml` with the objects the element's templates read. Save those with
    `oc get <kind> -o yaml` and cut them down to the fields the templates use.
2.  Preview with both files:

    ```sh
    make -C tools/validator preview ELEMENT=machine-health CLUSTER=prod-east-1 \
      OBJECTS=stack/machine-health/tests/worker-off/cluster.yaml \
      LAYER=stack/machine-health/tests/worker-off/values.yaml
    ```

    `CLUSTER` names a fixture upstream, or one of your fleet files in your repository. Preview also
    reads that fleet file's `values/` layers, which a case doesn't, so a layer that sets the same
    keys can change the result.

3.  Copy the objects the case is about from the evaluated file into `expected.yaml`. Each object
    is headed by its ConfigurationPolicy name and `complianceType`:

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

    Keep only the fields the case decides. worker-off keeps the infra check's `selector` and drops
    the timeouts, which other settings decide. Objects that must not appear go in `absent.yaml`.

4.  Run `make -C tools/validator test-element ELEMENT=<element> CASE=<case>` until it prints
    `ok: no findings`.

Keep cases few and small: one per situation the element treats differently, such as an operator
installed or not, or a setting on or off. A case that copies whole objects breaks on every unrelated
change. `stack/machine-health/tests/` and `stack/rhoai/tests/` are short examples;
`stack/api-hardening/tests/` has ten cases for one element.

### When a case fails

`test-element` fails on any finding: a mismatch (POLICY084), a template that fails (POLICY081) or a
chart that doesn't render (RENDER000). Without `values.yaml`, worker-off keeps the worker checks on,
and the case fails:

```text
stack/machine-health/tests/worker-off/
warning POLICY084 [machine-health] MachineHealthCheck openshift-machine-api/c1-worker-a: applied as musthave, want mustnothave
    at /path/to/policystack/stack/machine-health/tests/worker-off/expected.yaml:2

0 error(s), 1 warning(s)
```

The `at` line points to where the entry starts in the case file. The messages:

| Message | Meaning |
|---|---|
| `<kind> <namespace>/<name>: applied as musthave, want mustnothave` | The object is applied with another `complianceType` |
| `<kind> <namespace>/<name> (musthave): .spec.maxUnhealthy: got "40%", want 40` | The first field that differs. `got` is what the element applies, `want` what the entry lists. `<field>: missing` means the applied object lacks the field |
| `<kind> <namespace>/<name> (musthave): not applied` | No applied object has that `apiVersion`, `kind`, name and namespace (and `template`, if set) |
| `<kind> <namespace>/<name>: applied as musthave, want absent` | An `absent.yaml` object is applied |
| `no template config-chekcs in the render` | No ConfigurationPolicy has that name: a typo, or the template is off. Nothing else in the case is compared until you fix it |
| `line 9: json: unknown field "templte"` | A misspelt key in an `expected.yaml` entry. Nothing in the case is compared until you fix it |
| `want a YAML list`, `an entry without apiVersion, kind or metadata.name` | The case file itself is malformed |
| `no test case under stack/machine-health/tests/nope/` | `ELEMENT` or `CASE` matches no case |

If the element changed on purpose, update the case. If not, fix the converter or its default.
[A failing test case](../reference/rules.md#a-failing-test-case) walks through one.

### test-element and validate

| Command | Runs cases | A mismatch |
|---|---|---|
| `make -C tools/validator test-element` | With POLICY084, POLICY081 and RENDER000 | Fails. Run it while you work. Upstream CI runs it, so upstream a mismatch fails the PR |
| `make -C tools/validator validate` | With POLICY084 only ([What `validate` runs](validation.md#what-validate-runs)) | Warns. Your repository's CI runs `validate`, so an upstream case that no longer fits an element you edited doesn't block your PR |

Because `validate` reports only POLICY084, a template error in a case shows there only as
`not applied`. A case that can't run at all, for example because `cluster.yaml` is malformed,
prints `warning: <case directory>: the test case did not run (make -C tools/validator test-element shows why)`.
For either, run `test-element` on that case to see the cause.

!!! note "Cases in upstream elements"
    Upstream elements ship their cases, and copier updates them with the element. If you edit an
    upstream element, its cases may start warning in `validate`: update or delete them. Editing or
    deleting `tests/` or `schemas/` doesn't make the element yours under the
    [compatibility contract](../reference/compatibility.md#tiers), so upstream still supports it.

## Naming

Element, policy and template names end up in every object name, and ACM caps names at 63
characters ([Naming limits](../concepts/policies.md#naming-limits)).

- **Lowercase kebab-case, directory name equal to the chart `name`**
  ([why](../concepts/elements.md#anatomy)). The values key is its camelCase
  (`cert-manager` → `certManager`).
- **At most 17 characters.** `pstack.install-<element>-<cluster>` must fit 63 with a 30-character
  cluster name. Policy name and element name together are at most 24 characters, not counting the
  hyphens (`ingress-cert` + `cert-manager` = 24), so `pstack.<policy>-<element>-` leaves 30 for the
  cluster.
- **Not `<another element>-...`, and no other element `<yours>-...`.** `gitops` on cluster `dev-c`
  and `gitops-dev` on cluster `c` would both be release `gitops-dev-c` (POLICY091). `lifecycle` is
  taken: the `lifecycle/` chart's releases are `lifecycle-<cluster>`.
- **Distinctive template names.** `<policy>-<template>` must be unique on a cluster across all
  elements ([why](../concepts/elements.md#rendered-names)). In shared Policy names (`config`,
  `ready`, `install`) name templates after the product (`metallb-instance`, not `instance`).
  Operator keys count: they render `install-<key>`.
- **No `openshift-` prefix or `-operator` suffix.** An element names the product, and both spend
  the 17-character budget for nothing.

!!! warning "Renaming recreates Policies"
    Renaming an element or policy deletes its Policies on every cluster and creates new ones;
    renaming a template replaces its ConfigurationPolicy inside the same Policy. Either way, objects
    on the cluster stay unless the template sets `pruneObjectBehavior`
    ([Removal and pruning](../concepts/removal.md#what-happens-on-the-managed-cluster)).

## Good practices

- **One product per element.** Clusters turn an element on as a unit.
- **`categories`, `controls`, `standards` only for controls the element implements.** The library
  adds none, and the Governance dashboard reports what you claim
  ([annotations](../concepts/acm.md#severity-and-compliance-annotations)).
- **`pruneObjectBehavior` in its own commit, before any removal**, because landed together the
  cluster never sees prune and deletes nothing. Never on a template with dependencies (POLICY033,
  [why](../concepts/removal.md#setting-prune)).

## Versions and deprecation

Upstream elements have no version of their own. Each release tag `vX.Y.Z` holds the framework and
every element, and an adopter's answers file records the tag an element was copied from
([Releases](../contributing.md#releases)). `Chart.yaml` `version` stays `0.1.0`: Argo CD renders
elements from a Git path and never packages them, and nothing reads an element's own version
(policy-library reads only its own).

How far an element can be relied on is its stability, `stable` or `preview`, a `Chart.yaml`
annotation that the generated README shows. What each value promises and which elements are stable:
[Element stability](../reference/compatibility.md#element-stability).

```yaml title="stack/odf/Chart.yaml"
annotations:
  policystk.io/stability: preview
```

`create-element.sh` writes `preview`. Any other value fails the README generator. In your
repository, an element you wrote may keep the annotation, change it or drop it.

### Deprecating a key or an element

To retire a values key, keep it in the element's `values.yaml`, still working, and end the comment
above it with one line in exactly this form:

```yaml title="stack/metallb/values.yaml"
    config:
      # Address pools by name.
      # Deprecated: use config.ipAddressPools; removed in 2.0.0
      pools: {}
```

The comment is the key's description, so the element README shows it. The validator warns
(POLICY039) on every values layer and fleet file that sets the key, naming the replacement and the
version, and keeps accepting the key (POLICY035) until it is gone. A `Deprecated:` line in any other
form is reported at the `values.yaml`. In a stable element, remove the key no earlier than that
major, and at least one minor and 90 days after the release that deprecated it. A preview element
may name the next minor instead, or rename the key without deprecating it
([Deprecation](../reference/compatibility.md#deprecation)). `lifecycle/values.yaml` keys are
deprecated the same way, with a framework version, but at every maturity: `removed in` names a
major, and the key keeps working until then ([Lifecycle](../reference/compatibility.md#lifecycle)).

To retire an element, set `deprecated: true` in its `Chart.yaml` and keep it working until a later
release removes it: any later minor for a preview element, a major for a stable one. The validator
warns (POLICY092) on every values file that turns it on. Never rename an element directory: a
rename deletes and recreates every Policy it renders. Add the new element and deprecate the old one.

### Eject or contribute

An element copied from upstream is tracked: its `.copier-answers.yml` names the release, and
`mise run update` merges each upstream release you take with your edits
([Element updates](../guides/upgrading.md#element-updates)).

- **Change it through values** when you can. Every `config` key, policy, template and operator can be
  set or turned off from a layer, and layers never conflict with updates.
- **Contribute** a change every adopter needs: a fix, a missing `config` key, a new converter. Once
  it is released, the element update brings it back to you, and the element stays supported
  ([Contributing](../contributing.md)).
- **Eject** when your copy has diverged for good: `git rm stack/<element>/.copier-answers.yml`. The
  element is then yours like one you wrote; no updates arrive, and upstream no longer supports it
  ([Tiers](../reference/compatibility.md#tiers)).

An element you write with `create-element.sh` has no answers file, so updates never touch it.

## Element reference

`stack/<element>/README.md` is generated from `Chart.yaml`, `values.yaml` and `converters/`. Don't
edit it.

```sh
pip install -r tools/requirements.txt
python tools/doc-generator.py                   # every element without a .copier-answers.yml
python tools/doc-generator.py --element <name>  # one element
python tools/doc-generator.py --check           # report stale ones, write nothing
```

Without `--element`, the generator skips elements copied from upstream (those with a
`.copier-answers.yml`). Their README comes with each release, so a framework update with a newer
generator doesn't rewrite them and make them count as modified. If you edit a tracked element's
`Chart.yaml`, `values.yaml` or converters, run `--element <name>` yourself; its README then merges
with upstream's on each update like any other edited file. After you
[eject](#eject-or-contribute) an element, the next run regenerates its README.

| Source | Shown as |
|---|---|
| `Chart.yaml` `description` | Lead paragraph |
| `Chart.yaml` `home` | Link at the top of the README. Set it to the element's page on the docs site if it has one; leave it out otherwise |
| `Chart.yaml` annotation `policystk.io/stability` | `Stability:` line under the lead paragraph, linking [Element stability](../reference/compatibility.md#element-stability). Left out when the annotation is absent |
| Comment above `config:` | Settings intro |
| Comment above a key under `config` | That row's description |
| `description:` of a policy, template or operator | Policy line or template row |
| `enabled: false` entries | *Optional pieces* table |

A blank line between a comment and its key keeps the comment out, for maintainer notes. When the
hook and CI run the generator: [Hooks](../reference/ci.md#hooks).
