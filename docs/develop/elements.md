# Writing an element

The procedure for adding an element. Read [How an element is built](../concepts/elements.md) first
for the model, and [ACM policies in brief](../concepts/acm.md) for ACM terms. Every key the library
reads, with its default, is in the
[policy-library reference](https://github.com/PolicyStack/PolicyStack/blob/main/lib/policy-library/README.md#reference).

## Before you start

| Need | For | Without it |
|---|---|---|
| `mise install`, then `mise activate` ([Setup](../contributing.md#setup)) | The pinned Go, Helm, uv and prek the validator, hooks and `create-element.sh` use | `make -C tools/validator` can't find `go`, or renders with another Helm than Argo CD. Without uv, `create-element.sh` stops after creating `stack/<name>/` with `README not generated: ...`: run the command it names instead of rerunning the script |
| `prek install` (optional) | Runs the repo hooks, including `element-readmes`, on each commit | A stale README fails CI instead of your commit |
| A nonprod cluster in your fleet | Step 10 | Stop after step 9 and rely on CI |

## Workflow

1.  **Scaffold.**

    ```sh
    tools/create-element.sh demo "Demo element"
    ```

    Copies the [sample element](#sample-element) to `stack/demo/`, renames `my-element` to `demo`
    and `myElement` to the camelCase values key (`cert-manager` → `certManager`), and generates the
    README. It refuses a name that isn't kebab-case, is over
    17 characters, or collides with another element ([Naming](#naming)). In your repository the element
    is yours (copier never touches it), and it starts as `preview`
    ([Versions and deprecation](#versions-and-deprecation)).

    Operator `demo` points at package `demo-operator`, which doesn't exist, and
    `converters/install/demo-instance.yaml` is a sample ConfigMap: replace or delete both in steps 2
    and 3. Leave `Chart.yaml` alone except to raise the library floor to `^4.N.0` for a feature
    added in 4.N ([Library changes](../contributing.md#library-changes)), and `templates/policy.yaml`
    alone except to add a validation include (step 5).

2.  **Write converters.** Put the manifests you want on the cluster in
    `converters/<policy>/<template>.yaml`, separated by `---` ([Converter shapes](#converter-shapes)).
    Each object becomes a `musthave` entry of ConfigurationPolicy `<policy>-<template>`: the fields you
    list must match, others are left alone. Shared named templates go in `templates/_helpers.tpl`
    (`stack/compliance` `compliance.waivedRules`); to reuse a whole converter, use `file`
    ([Partials and reuse](../concepts/elements.md#partials-and-reuse)).

    !!! warning "Pasting `oc get -o yaml` output"
        Strip `status` and every server-set metadata field: `uid`, `resourceVersion`, `generation`,
        `creationTimestamp`, `managedFields`, `ownerReferences` and the
        `kubectl.kubernetes.io/last-applied-configuration` annotation. ACM compares every field you
        list and can't set these, so a copied one keeps the template NonCompliant forever or ties it
        to one instance of the object.

3.  **Declare operators.** Operators need no converter: set `namespace`, `subscription.name`,
    `subscription.channel` and `displayName` under `operatorPolicies.<key>`
    ([The install Policy](../concepts/elements.md#the-install-policy)). Find the values on a cluster:

    ```sh
    oc get packagemanifests -n openshift-marketplace \
      -o custom-columns=NAME:.metadata.name,SOURCE:.status.catalogSource,DEFAULT:.status.defaultChannel | grep -i <product>
    # NAME is subscription.name, SOURCE subscription.source, DEFAULT the channel most clusters want
    oc get packagemanifest <package> -n openshift-marketplace \
      -o jsonpath='{range .status.channels[*]}{.name}: {.currentCSVDesc.displayName} {.currentCSVDesc.installModes[?(@.supported==true)].type}{"\n"}{end}'
    # per channel: displayName, then the supported install modes
    ```

    !!! danger "A wrong `displayName` never goes green"
        It defaults to `subscription.name`, rarely the display name. The status check then stays
        NonCompliant and every template waiting for the operator stays Pending (shown as Compliant by
        `ignorePending`). Symptom: `install-<key>-status` NonCompliant on the hub while
        `oc get csv -n <namespace>` shows the operator `Succeeded`. Copy that CSV's `spec.displayName`.

    - Without `operatorGroup.targetNamespaces` the OperatorGroup watches all namespaces. An operator
      whose install modes lack `AllNamespaces` then fails to install: set
      `targetNamespaces: [<namespace>]` (`stack/compliance`).
    - Installing into `openshift-operators`? Set `operatorGroup.name: global-operators` to reuse the
      existing one: a second OperatorGroup in a namespace breaks OLM.
    - No operator? Delete both `operatorPolicies` and the sample's `waitForOperator`. Deleting only
      `operatorPolicies` fails the render:
      `waitForOperator "demo" on policy "install" matches no enabled entry in operatorPolicies`.

4.  **Put configuration that needs the operator in its own Policy.** A CR, or anything in a
    namespace or CRD the operator creates, goes in a Policy that depends on `install`, with
    `waitForOperator` on the template that needs the CRD. `install` then means "operator installed",
    which other elements can wait on, and a layer can turn the configuration off without unmanaging
    the operator. The sample skips this only to stay one Policy. From `stack/metallb/values.yaml`:

    ```yaml
    policies:
      config:
        dependencies:
          - name: install           # Policy config-metallb-<cluster> stays Pending until install is Compliant
        templates:
          metallb-instance:
            waitForOperator: metallb  # this template waits for install-metallb-status
    ```

5.  **Move site data into `config`.** Anything that differs between clusters becomes a named key
    with a working default, and the converter builds the manifest
    ([Settings](../concepts/elements.md#settings-config-and-config)): the sample's
    `config.logLevel: info` feeds `logLevel: {{ .Config.logLevel | quote }}`, so a layer sets
    `logLevel: debug` instead of copying a CR spec. A map of name to spec is fine when the object is
    nothing but site data (`stack/metallb` `ipAddressPools`). The element's `config` is the contract:

    - Every top-level key a converter reads is declared there, under the element's `config` or the
      `config` of each template that renders the converter (`stack/compliance` declares `severity`
      only per template). An undeclared key renders as null, and POLICY022 fails the PR.
    - A layer may only set declared top-level keys (POLICY035). Deeper keys are not checked.
    - The comment above each key becomes its row in the README.
    - The schema doesn't type-check `config`; POLICY080 catches a wrong type only in a rendered
      object's field. To reject a bad setting at render time, define `<element>.validate` with `fail`
      calls in `templates/_helpers.tpl` and include it from `templates/policy.yaml` or the converter,
      as `stack/nfd` does.

6.  **Preview.**

    ```sh
    make -C tools/validator preview ELEMENT=demo CLUSTER=nonprod-west-1
    ```

    Writes `demo.yaml`, the Policies after Helm, and `demo.evaluated.yaml`, the objects ACM would
    apply on an empty cluster. `CLUSTER` names one of your fleet files. Only the element itself is
    forced on: `LAYER` adds a values file (to turn on an optional piece), `OBJECTS` adds cluster
    objects for `lookup` to find ([Preview](validation.md#preview)). A run with the result you want can
    become a [test case](#tests).

7.  **Write test cases** for anything whose result depends on values or on what is on the cluster
    ([Tests](#tests)).

8.  **Validate.**

    ```sh
    make -C tools/validator validate ELEMENT=demo
    ```

    Runs every [rule](../reference/rules.md) and the element's test cases
    ([Reading the output](validation.md#reading-the-output)).

    !!! note "Upstream only: all-on inputs"
        Upstream CI renders a new element in the all-on run, with every `enabled: false` entry on. A
        converter ranging over an empty `config` map fails POLICY082 there: add a sample entry to
        `tools/validator/testdata/inputs.yaml` ([Profiles](validation.md#profiles)).

9.  **Regenerate the README** after any change to `Chart.yaml`, `values.yaml` or `converters/`:

    ```sh
    uv run tools/doc-generator.py --element demo
    ```

    With `prek install`, the `element-readmes` hook rewrites a stale README and fails the commit:
    `git add` it and commit again. CI fails a stale README ([Element reference](#element-reference)).

10. **Turn it on** with `stack.demo.enabled: true` in a layer, such as
    `values/clusters/nonprod-west-1.yaml`. To try it on one cluster before it merges, and to choose
    between `inform` and `enforce` as the element's default, follow
    [Trying a branch on one cluster](../guides/rollout.md#trying-a-branch-on-one-cluster).

## Sample element

The tabs show the live files in `tools/sample-element/`: one operator, one converter reading
`.Config`, one optional template. `versions: []` follows the channel; pin per environment in layers
([Operator versions](../guides/operators.md)).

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

## Converter shapes

A converter sees the usual `.Values`, `.Release` and `.Files`, plus `.Config`. The library picks the
ConfigurationPolicy field from the trimmed **output**, not your source:

| Output starts with | Rendered as |
|---|---|
| `-`, `[` or `{{` (an escaped ACM template) | `object-templates-raw`, verbatim: a [raw list](#raw-lists) |
| Nothing (empty) | `object-templates-raw: []` |
| Anything else | `object-templates`, one entry per `---` document |

A Helm `range` or `if` is never a reason for a raw list: Helm consumes the action, so the output
starts with `---`. With `config.maps: {a: {k: "1"}, b: {k: "2"}}` this renders two entries:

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

- Put `---` first inside a `range` or `if`, and between objects elsewhere. Empty documents are
  dropped, so `{{- if }}` around a whole document is safe.
- The template's `complianceType`, `metadataComplianceType`, `recordDiff`, `recreateOption` and
  `objectSelector` apply to every document: set them on `policies.<p>.templates.<t>`, as
  `stack/metallb` does with `complianceType: mustonlyhave`.
- `---` separates documents only at the start of a line, alone on it. `--- # c` first in the file makes the output
  start with `-`, so it becomes raw; between objects it fails the render with a YAML parse error. Put
  the comment on its own line: full-line `#` comments don't pick the shape, and a document of only
  comments is dropped.

!!! warning "Empty output reads Compliant"
    ACM reports a ConfigurationPolicy with no objects as Compliant without checking anything, and
    POLICY082 fails a Policy whose templates are all empty. Usual cause: a converter ranging over a
    `config` map that defaults to `{}` (`stack/metallb` `ipAddressPools`). Give the map an entry
    wherever the template is enabled.

### Raw lists

`object-templates-raw` is one string ACM evaluates on the managed cluster as a whole. Use it only
when:

- the cluster decides how many objects there are (an ACM `range` over a `lookup`);
- the cluster decides whether an object exists and the condition takes more than a line. A short
  condition is `skipObject` inside one of the object's fields (`stack/acs/converters/central/console.yaml`);
- the cluster decides whether a field exists (an ACM `if` around a key,
  `stack/cim/converters/hub/cim-provisioning.yaml`);
- several ACM statements compute a number or boolean (`podsPerCore` in the kubelet converters);
- one object must not apply unless another's lookups succeed, or objects share ACM variables
  (documents resolve independently);
- objects in one template need different `complianceType` or other entry options.

Say which in the converter's header comment.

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

You write each `complianceType` yourself; the template's entry options don't apply. A raw list must be
the template's only output: next to another document or in a `file` list it fails with
`renders a raw object list next to other documents`. With `disableTemplating` it fails with
`sets disableTemplating but renders a raw object list`, since ACM would never evaluate it.

### Escaping

Every ACM `{{ }}` in a converter is escaped as `{{ "{{" }} ... {{ "}}" }}`
([why](../concepts/elements.md#helm-templates-and-acm-templates)). Leave a setting inside an ACM
expression unescaped so Helm fills it in first:
`'{{ "{{" }} lookup "v1" "ConfigMap" "{{ .Config.namespace }}" "x" {{ "}}" }}'` reaches ACM as
`{{ lookup "v1" "ConfigMap" "my-ns" "x" }}`. Escaped, ACM receives `.Config`, which it doesn't have,
and POLICY081 fails. `preview` shows both stages.

Keep ACM logic that feeds one value inside that value, so the object stays a document: one quoted
action (`stack/user-monitoring/converters/ready/statefulsets.yaml`), or for longer logic a block
scalar of `{{-` lines ending in one undashed action that prints the value
(`stack/user-monitoring/converters/config/enable.yaml`):

```yaml
data:
  config.yaml: |
    {{ "{{" }}- $cm := lookup "v1" "ConfigMap" "openshift-monitoring" "cluster-monitoring-config" {{ "}}" }}
    {{ "{{" }}- $existing := index ($cm.data | default dict) "config.yaml" | default "" | fromYaml | default dict {{ "}}" }}
    {{ "{{" }} set $existing "enableUserWorkload" true | toYaml | autoindent {{ "}}" }}
```

Each `{{-` removes the line break before it, so the value is only the last action's output, always a
string. A number or boolean needs one quoted action ending in `| toInt` or `| toBool`, which ACM
unquotes; if that doesn't fit on a line, use a raw list.

## Optional pieces

Ship a policy, template or operator `enabled: false` when only some clusters want it. A layer turns it
on by its full path, which the README lists under *Optional pieces*:

```yaml title="values/clusters/nonprod-west-1.yaml"
stack:
  demo:
    policies:
      install:
        templates:
          demo-netpol:
            enabled: true
```

Give every input it reads a working default. A `config` map with no sensible default stays `{}`: say
in its comment that the layer turning the piece on must fill it, or POLICY082 fails for that cluster.

## Secrets

Secrets stay out of Git: a converter copies them from the hub with a hub template
([Hub and managed-cluster templates](../concepts/acm.md#hub-and-managed-cluster-templates)), re-resolved
when the Secret changes, so a rotation needs no commit. `stack/acs/converters/secured/tls.yaml`:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: '{{ "{{" }}hub if eq (index .ManagedClusterLabels "local-cluster") "true" hub{{ "}}" }}{{ "{{" }} skipObject {{ "}}" }}{{ "{{" }}hub end hub{{ "}}" }}cluster-registration-secret' # (1)!
  namespace: stackrox
type: Opaque
data: '{{ "{{" }}hub copySecretData "stackrox" "cluster-registration-secret" hub{{ "}}" }}' # (2)!
```

1.  On the hub itself (label `local-cluster: "true"`) the hub template emits `{{ skipObject }}`, which
    the cluster then runs: the source Secret already lives there, and copying it onto itself would
    overwrite it.
2.  Copies every key of the hub Secret's `data`, not its type, labels or annotations.
    `fromSecret <ns> <name> <key>` returns one key's base64 value instead, so it belongs under `data`;
    a missing key returns `''`, a missing Secret is a template error.

By default hub templates may only read the policy namespace (`pstack`). `stack/acs` reads `stackrox`,
so its Policy runs them as a ServiceAccount:

```yaml
policies:
  secured:
    hubTemplateOptions:
      serviceAccountName: acs-hub-templates
```

You create that ServiceAccount in `pstack` with read access to exactly what the templates read: ACS's
`central` Policy, on only in the hub's layer, grants get/list/watch on the one Secret and Route plus
ManagedClusters (`stack/acs/converters/central/hub-access.yaml`). Without `serviceAccountName`
POLICY081 fails; without the RBAC the hub denies the lookup.

## Schemas

Needed only when a converter's ACM template calls `lookup` on a kind the validator doesn't know.
`preview` and `validate` resolve ACM templates on a pretend cluster
([ACM templates](validation.md#acm-templates)) that knows the Kubernetes and OpenShift built-in kinds
and the operator kinds upstream elements already look up. Common kinds such as MachineConfigPool can
still be missing: add one when you see this error.

```text
error POLICY081 [demo] config-pools (managed template): at <lookup "machineconfiguration.openshift.io/v1" "MachineConfigPool" "" "worker">: error calling lookup: one or more API resources are not installed on the API server: a kind an element looks up and the validator does not know goes in the element's schemas/ (https://policystk.io/develop/elements/#schemas)
    at /path/to/policystack/stack/demo/converters/config/pools.yaml:7
```

The first two `lookup` arguments name the kind; `config-pools` is the ConfigurationPolicy doing the
lookup.

### Declaring a kind

Add a CustomResourceDefinition (CRD) stub to the element's `schemas/` directory, with values from
`oc api-resources | grep -i machineconfigpool` on a cluster that has the kind:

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

1.  `<plural>.<group>`: `NAME` and the group of `APIVERSION`.
2.  `plural` is optional.
3.  `Cluster` when `NAMESPACED` is `false`, `Namespaced` when it is `true`.
4.  Every version a `lookup` uses, with `served: true`. Leave out `openAPIV3Schema`: the validator
    doesn't read it (a full CRD from `oc get crd <name> -o yaml` also works).

??? note "Rules and edge cases"
    - Only `.yaml` files are read; `.yml` is ignored silently. One CRD per file, named after its
      `metadata.name`, by convention.
    - `schemas/` covers its own element only; `lifecycle/` reads `lifecycle/schemas/` for all
      [engines](../concepts/lifecycle.md). A kind the validator already knows keeps its built-in
      definition.
    - A declared kind has no objects, so the `lookup` still finds nothing. Objects from `OBJECTS` in
      [preview](validation.md#preview) or a test case's `cluster` also make their kind known, but only
      for that run; `validate` passes none, so declare the kind anyway. A `lookup` of the CRD itself
      finds it.
    - A file that isn't a valid `apiextensions.k8s.io/v1` CRD, or a CRD declared twice, makes the
      validator ignore the whole directory with `warning POLICY081 [demo] schemas/ ignored: ...`, and
      the lookup error returns.
    - The validator's hub holds no objects of these kinds, and `OBJECTS` never reach it, so a hub
      template reading an object an operator creates on the hub fails POLICY081. Adding one means
      changing `hubObjects` in `tools/validator/internal/acmtemplates/acmtemplates.go`; open an issue
      upstream.

!!! warning "Call it `schemas/`, never `crds/`"
    Helm installs every file in a chart's `crds/`, so Argo CD would install the stubs on the hub.
    Only the validator reads `schemas/`. It is unrelated to [CRD schemas](validation.md#crd-schemas),
    which check rendered Policies against ACM's CRDs.

## Tests

A test case checks the instructions an element gives ACM, not the state the cluster ends up in. The
validator renders the element locally, resolves its ACM templates against the objects you say the
cluster holds, and gets the list of objects its ConfigurationPolicies hand ACM, each with a
`complianceType`: `musthave` (create or update), `mustonlyhave` (make it match exactly) or
`mustnothave` (delete). The case compares that list with what you wrote:

| Key | Means |
|---|---|
| `cluster` | What the element can read: objects already on the managed cluster, found by `lookup` and similar functions. Nothing changes them during the test, and an object no template reads has no effect |
| `expected` | Instructions the element must give: this object, with this `complianceType` and at least these fields |
| `absent` | Objects the element must not mention at all, not even to delete them |

So a case can't tell you whether the cluster becomes compliant, only whether the element asks for
the right things given what it found. An edit that changes those instructions fails `validate`
instead of a cluster. Cases live in `stack/<element>/tests.yaml`; `make -C tools/validator validate`
runs them, and `make -C tools/validator test-element` runs only them.

Write one when the result depends on values or cluster state and a wrong result would hurt:
deletions, removals, guards. OperatorPolicies are not expanded: a case sees `install-<operator>-ns`
and `-status`, not the Subscription.

### Example: machine-health with worker checks off

machine-health creates a MachineHealthCheck per MachineSet it finds. `config.worker.enabled: false`
turns the worker checks into `mustnothave`, so ACM deletes them. Case `worker-off` checks that on a
cluster with a worker and an infra MachineSet (the file also has a storage MachineSet and an `absent`
entry):

```yaml title="stack/machine-health/tests.yaml (excerpt)"
- name: worker-off
  values:
    stack:
      machineHealth:
        config:
          worker:
            enabled: false
  cluster:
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
  # worker off deletes the worker MachineSets' checks; infra keeps its own.
  expected:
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

```sh
make -C tools/validator test-element ELEMENT=machine-health CASE=worker-off
```

```text
ok   machine-health/worker-off
1 passed, 0 failed
```

Leave out `CASE` to run every case of the element, or both variables to run every case in `stack/`.

### Case keys

`tests.yaml` is a YAML list of cases; any key not listed is an error. A case needs `expected`,
`absent` or both.

| Key | Holds |
|---|---|
| `name` | Required. Lowercase letters, digits and `-`, unique in the file. `CASE` selects it |
| `values` | The values this case sets, written from the top like a file in `values/`: `stack.<elementKey>` (camelCase, `machine-health` is `machineHealth`), or a fleet file key such as `version` |
| `cluster` | The objects on the managed cluster that `lookup` finds: `oc get <kind> <name> -o yaml`, cut to the fields the templates read. Default: empty |
| `expected` | [Entries](#entries) the element must hand ACM |
| `absent` | [Entries](#entries) the element must not hand ACM at all |

How a case renders:

- Only this element renders, with `enabled: true` set for you; entries shipped `enabled: false` stay
  off unless `values` turns them on.
- Values are the element's `values.yaml`, then the case's `values`, never your `values/`, so a case
  gives the same result in every repository. Put every setting it depends on in `values`.
- The cluster is called `test`, with the values Argo CD injects
  ([Injected values](validation.md#injected-values)).
- ACM templates resolve as in preview: managed templates against `cluster` and the kinds in
  [`schemas/`](#schemas), hub templates on a hub that never sees `cluster`.
- YAML anchors (`&name`) and aliases (`*name`) work across cases, anchor first
  (`stack/api-hardening/tests.yaml` shares objects and values across ten cases). Values decode as
  Helm decodes them, YAML 1.1 included: quote `on`, `yes` and `y` when you mean a string.

### Entries

`expected` and `absent` hold entries written as in a ConfigurationPolicy's `object-templates`:

| Key | Holds |
|---|---|
| `objectDefinition` | Required. The object, with at least `apiVersion`, `kind` and `metadata.name` |
| `complianceType` | `expected` only. Default `musthave`; set it for an object applied as `mustonlyhave` or `mustnothave` |
| `template` | Only objects of the ConfigurationPolicy of this name count ([Matching one template](#matching-one-template)) |

An `expected` entry passes when an applied object has the same `apiVersion`, `kind`, name,
`complianceType`, namespace (any, if the entry sets none) and every field the entry lists. As with
`musthave`, unlisted fields aren't checked, so list only what the case is about:

- a map matches when every key it lists matches;
- a list matches when each of its items matches some item in the object's list, in any order;
- any other value must be equal and of the same type: `"1"` doesn't match `1`. Copy values as
  `PRINT=1` prints them.

An `absent` entry fails when any applied object has its `apiVersion`, `kind`, name and, if set,
namespace and `template`, whatever its `complianceType`.

!!! warning "`absent` doesn't mean deleted"
    A `mustnothave` object, which ACM deletes, counts as applied and fails `absent`. To check that the
    element deletes something, put a `mustnothave` entry in `expected`, as worker-off does.

??? note "What \"applied\" means"
    An object is applied when a rendered ConfigurationPolicy lists it after its ACM templates run,
    whatever its `complianceType` and `remediationAction`. Not applied: an object `skipObject` drops;
    an object whose template stops because `fromSecret`, `fromConfigMap` or `copySecretData` names
    an object `cluster` lacks (`PRINT=1` marks these `looks up an object the cluster lacks`); an
    object whose template fails (POLICY081, which fails the case anyway). A `lookup` that finds
    nothing doesn't stop a template.

### Matching one template

Without `template`, an entry matches an object from any ConfigurationPolicy. When two list the same
object, `template` (the ConfigurationPolicy name, `<policy>-<template>`, as `PRINT=1` and the README
show it) picks one; a name no rendered ConfigurationPolicy has fails the case. In api-hardening,
`kubeadmin-absent` reports Secret `kube-system/kubeadmin` with an inform-only `mustnothave`, and
`kubeadmin-removal` deletes it once its checks pass. Case `kubeadmin-no-idp` checks that without an
identity provider, removal leaves the Secret while `kubeadmin-absent` still reports it:

```yaml title="stack/api-hardening/tests.yaml, kubeadmin-no-idp with the Secret written out"
  expected:
    - template: kubeadmin-absent
      complianceType: mustnothave
      objectDefinition: {apiVersion: v1, kind: Secret, metadata: {name: kubeadmin, namespace: kube-system}}
  absent:
    - template: kubeadmin-removal
      objectDefinition: {apiVersion: v1, kind: Secret, metadata: {name: kubeadmin, namespace: kube-system}}
```

### Writing a case

1.  Add a case with its `name`, `values` and the `cluster` objects the templates read. Leave
    `expected` out for now.
2.  Print what the element applies:

    ```sh
    make -C tools/validator test-element ELEMENT=machine-health CASE=worker-off PRINT=1
    ```

    The case fails with `a case without expected or absent` and above that prints every applied
    object, each headed by its ConfigurationPolicy name and `complianceType`, such as
    `# config-checks (mustnothave)`.

3.  Copy the objects the case is about into `expected`, each under `objectDefinition` with its
    `complianceType`, keeping only the fields the case decides (worker-off keeps the infra check's
    `selector` and drops the timeouts). Objects that must not appear go in `absent`.
4.  Run it again without `PRINT=1` until it prints `ok`.

Keep cases few and small, one per situation the element treats differently: a case that copies whole
objects breaks on every unrelated change.

### When a case fails

A case fails on any finding: a mismatch (`TEST`), a chart that doesn't render (RENDER000) or a
template that fails (POLICY081, warnings included). Without its `values`, worker-off keeps the worker
checks on:

```text
FAIL machine-health/worker-off
error TEST [machine-health/worker-off] MachineHealthCheck openshift-machine-api/c1-worker-a: applied as musthave, want mustnothave
    at /path/to/policystack/stack/machine-health/tests.yaml:40

1 error(s), 0 warning(s)
0 passed, 1 failed
```

The `at` line is where the entry starts (a PR annotation in CI).

| Message | Meaning |
|---|---|
| `<kind> <ns>/<name>: applied as musthave, want mustnothave` | Applied with another `complianceType` |
| `<kind> <ns>/<name> (musthave): .spec.maxUnhealthy: got "40%", want "30%"` | The first differing field; `got` is what the element applies. `<field>: missing`: the applied object lacks it |
| `<kind> <ns>/<name> (musthave): not applied` | No applied object has that `apiVersion`, `kind`, name and namespace (and `template`) |
| `<kind> <ns>/<name>: applied as musthave, want absent` | An `absent` object is applied |
| `no template config-chekcs in the render` | No ConfigurationPolicy has that name: a typo, or the template is off. Nothing else in the case is compared |
| `a case without expected or absent` | The case checks nothing yet |
| `--objects: cluster.yaml: an object without a valid apiVersion, kind or metadata.name`, `... twice` | An object in `cluster` lacks one of those, or appears twice. The case doesn't render |
| `line 9: ... unknown field "templte"`, `case worker-off twice`, `want a YAML list of cases` | `tests.yaml` is malformed. No case in the file runs |
| `no test case nope in stack/machine-health/tests.yaml` | `ELEMENT` or `CASE` matches no case |

Changed on purpose? Update the case. Otherwise fix the converter or its default.

!!! note "Cases in upstream elements"
    Upstream elements ship their `tests.yaml`, and copier updates it with the element. If you edit an
    upstream element, update or delete the cases it breaks. Editing or deleting `tests.yaml` or
    `schemas/` doesn't make the element yours under the
    [compatibility contract](../reference/compatibility.md#tiers).

## Naming

Element, policy and template names end up in every object name, and ACM caps names at 63 characters
([Naming limits](../concepts/policies.md#naming-limits)).

| Rule | Why |
|---|---|
| Lowercase kebab-case, directory name equal to the chart `name` | The library recovers the cluster from the release name ([Anatomy](../concepts/elements.md#anatomy)). The values key is its camelCase |
| Element at most 17 characters; policy plus element at most 24, not counting hyphens (`ingress-cert` + `cert-manager`) | `pstack.<policy>-<element>-` must leave 30 characters for the cluster name (POLICY001) |
| Not `<another element>-...`, and no other element `<yours>-...` | `gitops` on cluster `dev-c` and `gitops-dev` on cluster `c` would both be release `gitops-dev-c` (POLICY091). `lifecycle` is taken: the `lifecycle/` chart's releases are `lifecycle-<cluster>` |
| Template names that name the product (`metallb-instance`, not `instance`), operator keys included | `<policy>-<template>` must be unique on a cluster across all elements (POLICY002) |
| No `openshift-` prefix or `-operator` suffix | Both spend the budget for nothing |

!!! warning "Renaming recreates Policies"
    Renaming an element or policy deletes its Policies on every cluster and creates new ones; renaming
    a template replaces its ConfigurationPolicy. Objects on the cluster stay unless the template sets
    `pruneObjectBehavior` ([Removal and pruning](../concepts/removal.md#what-happens-on-the-managed-cluster)).

## Good practices

- **One product per element.** Clusters turn an element on as a unit.
- **`categories`, `controls`, `standards` only for controls the element implements.** The library
  adds none, and the Governance dashboard reports what you claim
  ([annotations](../concepts/acm.md#how-a-policy-reaches-a-cluster)).
- **`pruneObjectBehavior` in its own commit, before any removal**: landed together, the cluster never
  sees prune and deletes nothing. Never on a template with dependencies (POLICY033,
  [why](../concepts/removal.md#setting-prune)).

## Versions and deprecation

Upstream elements have no version of their own: each release tag `vX.Y.Z` holds the framework and
every element ([Releases](../contributing.md#releases)). `Chart.yaml` `version` stays `0.1.0`; nothing
reads it. Stability, `stable` or `preview`, is the `Chart.yaml` annotation `policystk.io/stability`,
which the README shows ([Element stability](../reference/compatibility.md#element-stability)).
`create-element.sh` writes `preview`; any other value fails the README generator. An element you wrote
may keep, change or drop it.

### Deprecating a key or an element

To retire a values key, keep it working and end the comment above it with one line in exactly this
form:

```yaml title="stack/metallb/values.yaml"
    config:
      # Address pools by name.
      # Deprecated: use config.ipAddressPools; removed in 2.0.0
      pools: {}
```

The README shows it, and POLICY039 warns on every layer and fleet file that sets the key while still
accepting it. A `Deprecated:` line in another form is reported at the `values.yaml`.
Deprecate a `lifecycle/values.yaml` key the same way, at every maturity; `removed in` names a
framework major.

To retire an element, set `deprecated: true` in its `Chart.yaml` and keep it working; POLICY092 warns
on every values file that turns it on. Never rename an element directory: add the new element and
deprecate the old one. How long either must keep working, for each stability and for `lifecycle/`
keys: [Deprecation](../reference/compatibility.md#deprecation).

### Eject or contribute

An element copied from upstream is tracked by its `.copier-answers.yml`, and each update merges
upstream's changes with your edits ([Element updates](../guides/upgrading.md#element-updates)). Prefer,
in order:

1.  **Values.** Every `config` key, policy, template and operator can be set or turned off from a
    layer, and layers never conflict with updates.
2.  **Contribute** a change every adopter needs; the next element update brings it back and the element
    stays supported ([Contributing](../contributing.md)).
3.  **Eject** a copy that has diverged for good
    ([Skip, freeze, eject](../guides/upgrading.md#skip-freeze-eject-roll-back)). It is then yours, like
    an element made with `create-element.sh`, which has no answers file.

## Element reference

`stack/<element>/README.md` is generated; don't edit it.

```sh
uv run tools/doc-generator.py                   # every untracked element (no .copier-answers.yml)
uv run tools/doc-generator.py --element <name>  # one element
uv run tools/doc-generator.py --check           # report stale ones, write nothing
```

Tracked elements get their README with each release, so a newer generator doesn't make them count as
modified. If you edit one, run `--element <name>`; the README then merges with upstream's on update.

What feeds each README section:

- the lead paragraph: `Chart.yaml` `description`, plus a link from `home` (the element's docs page, if
  any) and a `Stability:` line from the `policystk.io/stability` annotation;
- *Settings*: the comment above `config:` as intro, and the comment above each key under it as that
  key's row;
- *Policies*: the `description:` of each policy, template and operator;
- *Optional pieces*: every `enabled: false` entry.

A blank line between a comment and its key keeps the comment out, for maintainer notes. When the hook
and CI run the generator: [Hooks](../reference/ci.md#hooks).
