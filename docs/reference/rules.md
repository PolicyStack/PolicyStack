# Validator rules

Every rule the validator (`tools/validator`) runs, by ID, with its fix. You land here from a finding
such as `error POLICY033 [metallb] ...` in your terminal or on a PR line. How to run the validator
and read a finding: [Validation](../develop/validation.md).

- `POLICYnnn` rules check element sources, values layers, fleet files and the render.
- `RENDER000` means `helm template` failed, so no rule that reads the render ran for that element and
  cluster. Fix it first.
- `TEST` is not a rule: it marks an element test case whose result doesn't match
  ([When a case fails](../develop/elements.md#when-a-case-fails)).

An `error` fails the run (exit 1) and the `ci` check, which blocks the merge once your repository
requires it ([Required checks](ci.md#required-checks)). A `warning` is reported and passes. A rule
that reads the render points at the values layer that set the field, not the element
([Reading the output](../develop/validation.md#reading-the-output)).

!!! note "No opt-out in a PR"
    CI runs `make -C tools/validator validate`, which `mise run validate` also runs. Its flags are
    fixed in the Makefile, so a PR can't skip a rule. `--skip`/`--only` work only when you run the binary by hand.

??? info "Terms the table uses"
    | Term | Meaning |
    |---|---|
    | Element | A chart under `stack/` ([How an element is built](../concepts/elements.md)) |
    | Entry | A key under `policies`, `policies.<p>.templates` or `operatorPolicies` in an element's values |
    | Policy-template, sub-policy | A ConfigurationPolicy, OperatorPolicy or CertificatePolicy inside a Policy's `spec.policy-templates` ([ACM policies in brief](../concepts/acm.md)) |
    | Converter | A file under an element's `converters/`, rendered into a template |
    | Partial | A converter whose file or directory name starts with `_`: rendered only when a template's `file` names it or another chart file reads it |
    | Values layer | A file under `values/` a cluster reads: listed in its fleet file's `valueFiles`, or its own `values/clusters/<cluster>.yaml` ([Values cascade](../concepts/values.md)) |
    | Fleet file | `fleet/<cluster>.yaml` or `fleet/hubs/<hub>.yaml` ([Fleet files](fleet.md)) |
    | Replicated name | `<namespace>.<Policy name>`, the name of ACM's copy of a Policy in the cluster's namespace on the hub |
    | `InformOnly`, gate | A template `remediationAction` ACM never enforces. A gate is an `InformOnly` template other steps wait on |
    | Release | `<element>-<cluster>` (`<element>-<hubName>` on the hub): the Application and Helm release name. Policy and Placement names end with it |
    | PolicySet | An ACM object grouping Policies for reporting |
    | `object-templates-raw` | A ConfigurationPolicy's objects as one templated string ([Converter shapes](../develop/elements.md#converter-shapes)) |
    | Dry run | `global.remediationAction: inform` in a layer: every Policy reports instead of changing ([Dry run](../guides/rollout.md#dry-run)) |
    | Fake cluster | The stand-in API server ACM templates resolve against ([ACM templates](../develop/validation.md#acm-templates)) |
    | Engine | A lifecycle builder (`hypershift`, `hive`, `siteconfig`), one `stack.<engine>` block in `lifecycle/values.yaml` ([Cluster lifecycle](../concepts/lifecycle.md)) |

## Rules

--8<-- "tools/validator/README.md:rules"

### Retired rules

A rule ID is never reused. These no longer run: a finding with one comes from an older validator.
`--skip` and `--only` ignore them with a warning.

| ID | Checked | Now |
|---|---|---|
| POLICY003 | A policy-template name two elements share | POLICY002 |
| POLICY010 | A 3.x `policyRef` naming a missing or disabled Policy | policy-library 4 has no `policyRef` |
| POLICY020 | A 3.x `templateNames` entry without a converter | policy-library 4 has no `templateNames` |
| POLICY031 | `enable:`, `defaultPolicy:`, `default.disabled`, an `operatorPolicies` list and the policy-library 3.x shape | The chart's schema rejects each (RENDER000) |
| POLICY032 | `stack.<el>.operatorPolicies` in a values layer: an unknown key, a list, an invalid `severity`, `complianceType` or `upgradeApproval`, `subscription.installPlanApproval`, a `name:` key, a CSV name | POLICY035 (an unknown key, a warning), POLICY030 (CSV names), POLICY080 (the enums), the chart's schema (RENDER000, the rest) |
| POLICY036 | A Policy whose `remediationAction` differs from one of its templates' | A template's own action is `InformOnly` or unset, which the chart's schema enforces |
| POLICY070 | `helm lint` on each element | RENDER000 renders every element. POLICY071 still lints `install/` |
| POLICY084 | An element test case that doesn't match | `validate` runs the cases and fails on any that doesn't match ([Tests](../develop/elements.md#tests)) |
