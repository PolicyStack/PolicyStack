# Compliance

The [`compliance`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/compliance) element installs the Compliance Operator, scans each cluster against a benchmark (DISA STIG by default) and reports failed checks in Governance through Policy `findings-compliance-<cluster>`, one template per severity. Optionally it applies the operator's fixes. Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/compliance/README.md).

!!! note "Two meanings of compliance"
    Every ACM Policy has a compliance state ([ACM policies in brief](../concepts/acm.md)). This element turns benchmark scan results into such states.

## Turn it on

```yaml
# values/environments/prod.yaml
stack:
  compliance:
    enabled: true
```

That scans profiles `ocp4-stig`, `ocp4-stig-node` and `rhcos4-stig` under ScanSettingBinding `stig`, daily on master and worker nodes (the operator's `default` ScanSetting schedule), and applies nothing. Raw results go to a PVC on the default StorageClass: without one, set `rawResultStorage.storageClass` or `rawResultStorage.enabled: false`, or the PVC stays Pending and scans never finish.

The example layer [`values/environments/hardened.yaml`](https://github.com/PolicyStack/PolicyStack/blob/main/values/environments/hardened.yaml) scans STIG and NIST SP 800-53 moderate side by side and applies every remediation of both, except the cluster-breaking ones its header lists. Read its header and [Apply all](#apply-all) before you list it: every node reboots, more than once.

`findings` is Pending until the binding is written, then `findings-scan-state` is NonCompliant until the first scan finishes.

!!! warning "Hosted control planes"
    Red Hat ships the operator on HCP as Technology Preview, with `PLATFORM=HyperShift` in the Subscription `config` and a worker `nodeSelector`. This element sets neither, so an HCP guest can't scan. Leave the element off there.

## How a scan works

A Profile is a benchmark in the operator's content. Platform profiles (`ocp4-stig`) check API objects; node profiles (`ocp4-stig-node`, `rhcos4-stig`) check each node. The element writes a ScanSettingBinding (`ssb`) that binds profiles to ScanSetting `default`; creating it starts the first scan. The operator then runs one ComplianceScan per profile, and per node role for node profiles (`ocp4-stig`, `rhcos4-stig-worker`), and writes:

- a ComplianceCheckResult (`ccr`) per rule per scan, named `<scan>-<rule>`: `PASS`, `FAIL`, `ERROR`, `MANUAL`, `INCONSISTENT` and others;
- a ComplianceRemediation, named like the result, for each failed result that has a fix.

So rule `sysctl-kernel-dmesg-restrict` (annotation `compliance.openshift.io/rule`) has results and remediations `rhcos4-stig-master-sysctl-kernel-dmesg-restrict` and `rhcos4-stig-worker-...`. [Waivers](#waivers) and [reviews](#manual-checks) take the rule name, [remediations](#remediations) the remediation name; Governance shows result names.

## Reading Governance

| Template | NonCompliant means |
|---|---|
| `findings-scan-state` | No suite or results yet, a configured Profile doesn't exist, or a scan ended `ERROR`, `NOT-AVAILABLE` or `NOT-APPLICABLE` or hasn't started in 48 hours (often a cordoned node). `oc get compliancescan -n openshift-compliance` shows which |
| `findings-high`, `-medium`, `-low` | Findings of that severity. `-low` takes every other severity, unset included |
| `findings-drift` | A remediation is applied but neither declared `true` in `config.remediations` nor set by [`applyAll`](#apply-all) |
| `findings-waived` | Never. Lists each result of a waived rule with its current status |
| `findings-manual` | Off by default. A `MANUAL` result without a current review ([Manual checks](#manual-checks)) |
| `remediate-remediation-state` | A declared remediation hasn't reached its state, or one `applyAll` sets isn't `Applied`: `<name>=<applicationState>`, or `missing` |

A finding is a `FAIL` that isn't waived; an `ERROR`, even when waived, because the check didn't run; or an `INCONSISTENT` (nodes of one role disagreed) where a node failed unwaived or errored. `MANUAL` is never a finding. The message is the count, then result names: `2 findings: ocp4-stig-api-server-audit-log-maxsize, rhcos4-stig-worker-sysctl-kernel-dmesg-restrict`.

Raw results, waived and harmless `INCONSISTENT` ones included:

```sh
oc get ccr -n openshift-compliance -l 'compliance.openshift.io/check-status in (FAIL,ERROR,INCONSISTENT)'
```

??? note "Messages, truncation and timing"
    - ACM 2.15+ truncates messages at 4096 bytes; `rhcos4-*` names go first and the count stays right. View details > Related resources lists all.
    - `findings-scan-state` shows ACM's own message: `compliancescans [<scan>] found but not as specified` is a bad scan (the diff's `phase: Healthy` is asserted only to flag it), `compliancecheckresults not found` means no results yet.
    - A rescan keeps the last results. After a failed scan they are stale until a good one.
    - Findings update as soon as results change. `findings-scan-state` polls hourly (every 10 minutes while NonCompliant) and `findings-manual` hourly, so a stale scan or expired review takes up to an hour to show. A change to `config.reviews` shows at once, since it changes the Policy.

To scan now, use Red Hat's rescan annotation:

```sh
oc -n openshift-compliance annotate compliancescans/<scan> compliance.openshift.io/rescan=
```

## Benchmarks

Scan more benchmarks in one binding or side by side. Every check reads every binding; schedule and storage always come from ScanSetting `default`.

=== "One binding"

    `config.profiles` takes any mix under one binding, schedule and suite. Result names carry the scan, so they don't collide.

    ```yaml
    stack:
      compliance:
        config:
          profiles: [ocp4-cis, ocp4-cis-node, ocp4-stig, ocp4-stig-node, rhcos4-stig] # (1)!
    ```

    1.  A list replaces the default whole ([Merge rules](../concepts/values.md#merge-rules)): `[ocp4-cis]` alone drops STIG. A misspelt profile makes `findings-scan-state` NonCompliant.

=== "Side by side"

    Each `config.bindings` entry adds a ScanSettingBinding with its own profiles and its own [apply settings](#apply-all). The default binding keeps scanning `config.profiles`.

    ```yaml
    stack:
      compliance:
        config:
          bindings:
            nist-moderate: # (1)!
              profiles: [ocp4-moderate, ocp4-moderate-node, rhcos4-moderate] # (2)!
    ```

    1.  Also the name of its ComplianceSuite and the `compliance.openshift.io/suite` label on its scans, results and remediations.
    2.  Red Hat requires a node profile to be scanned with its platform profile.

    A rule's results from both benchmarks are separate findings (`ocp4-stig-<rule>`, `ocp4-moderate-<rule>`); one waiver covers both.

!!! warning "Dropping a profile or renaming a binding"
    Dropping a profile deletes its scan, results, remediations and raw-results PVC, but applied MachineConfigs, KubeletConfig settings and created objects stay. Set its remediations to `false` and roll out first ([Reverting](#reverting)). Leave `config.binding` alone: a new name writes a second binding, the old one keeps scanning unread until you `oc delete ssb <old> -n openshift-compliance`.

??? failure "Binding errors"
    | You set | Result |
    |---|---|
    | A profile in two bindings, `config.profiles` included | Render fails: `... <profile> is already in binding <name>`. Scans are named after their profile, so two suites would fight over one scan |
    | `profiles` on the entry named after `config.binding` | Render fails: that binding scans `config.profiles` |
    | An entry without `profiles` | Render fails: `stack.compliance.config.bindings.<name>.profiles is empty` |
    | `null` in a later layer | Removes the binding from every check, but its ScanSettingBinding keeps scanning until `oc delete ssb <name> -n openshift-compliance`, which also deletes its results |

## Pinning

Keep floating profile names (`ocp4-stig`, not `ocp4-stig-v2r3`): Red Hat [supports only the latest](https://docs.redhat.com/en/documentation/openshift_container_platform/latest/html/security_and_compliance/compliance-operator#compliance-supported-profiles_compliance-operator-supported-profiles) CIS and STIG, and a versioned name doesn't freeze its rules. The operator version freezes the content, so pin its CSV per cluster to roll a content bump out one cluster at a time ([Operator versions](../guides/operators.md#pinning)):

```yaml
# values/clusters/prod-east-1.yaml
stack:
  compliance:
    operatorPolicies:
      compliance:
        versions: [<installed CSV>] # (1)!
        subscription:
          startingCSV: <installed CSV>
```

1.  `oc get csv -n openshift-compliance`.

A content bump can change results:

- A dropped rule loses its result and remediation, but an applied MachineConfig stays. Find leftovers with `oc get mc | grep ^75-`.
- A remediation whose fix changed turns `Outdated`, keeps its old payload and shows in `remediate-remediation-state`. To take the new payload, [remove the old one](https://docs.redhat.com/en/documentation/openshift_container_platform/latest/html/security_and_compliance/compliance-operator#compliance-updating_compliance-remediation) (it may roll nodes): `oc -n openshift-compliance patch complianceremediations <name> --type json -p '[{"op":"remove","path":"/spec/outdated"}]'`.

Don't use Red Hat's `compliance.openshift.io/apply-remediations` annotation: it applies every remediation in the suite, bypassing `config.remediations`.

## Waivers

A waiver accepts a failed rule. It is still scanned, so the `FAIL` stays in the raw results as evidence; it just stops counting as a finding, and `git log` records who approved it.

```yaml
stack:
  compliance:
    config:
      waivers:
        api-server-audit-log-maxsize: "Logs ship off-cluster. SEC-1234" # (1)!
```

1.  The rule name, not the result name: `oc get ccr -n openshift-compliance <result> -o jsonpath='{.metadata.annotations.compliance\.openshift\.io/rule}'`.

A waiver covers every result of the rule, in every role and profile, from the next evaluation without a rescan. Put it in the layer of the clusters it covers; `null` in a later layer lifts it.

??? failure "Waiver errors and limits"
    | You set | Result |
    |---|---|
    | A result name (starts `ocp4-` or `rhcos4-`) | Render fails: `... waivers.<name> is a result name: use its compliance.openshift.io/rule annotation` |
    | An empty reason | Render fails: `... waivers.<rule> needs a reason` |
    | A misspelt rule name | Waives nothing. Check that `findings-waived` lists it |

    - The reason stays in Git; Governance doesn't show it.
    - `oc get compliancesuite` still says `NON-COMPLIANT`; the operator doesn't know about waivers.
    - Waivers don't expire. A waived rule that passed and fails again raises nothing; its `findings-waived` entry just changes, e.g. `ocp4-stig-api-server-audit-log-maxsize=FAIL`.
    - To stop scanning a rule, Red Hat documents [TailoredProfile](https://docs.redhat.com/en/documentation/openshift_container_platform/latest/html/security_and_compliance/compliance-operator#compliance-tailored-profiles_compliance-tailor) `disableRules`. It removes the evidence and isn't part of this element.

## Manual checks

Rules without an automated check report `MANUAL`, with steps in the result's `instructions` field; a STIG scan has about 14 (RBAC, SCC and alerting rules, and `partition-for-var-log-audit` per node role). They aren't findings, so by default nothing tracks them. `findings-manual` reports each until someone records a review:

```yaml
stack:
  compliance:
    policies:
      findings:
        templates:
          manual:
            enabled: true
    config:
      reviews:
        rbac-least-privilege: # (1)!
          by: "J. Doe, ISSO" # (2)!
          expires: 2027-06-01 # (3)!
          reason: "Quarterly RBAC export reviewed, no excess cluster-admin. SEC-1234"
```

1.  The rule name, as for waivers.
2.  Who signed off. The commit author is only whoever typed it.
3.  The review counts until 00:00 UTC on this date, then the rule is reported again. No maximum; one year is common.

Read each listed result's steps (`oc get ccr -n openshift-compliance <result> -o jsonpath='{.instructions}'`), do the check, and add the review in the layer for the clusters it covers. Reviewed results stay listed as compliant rows, and each review's `by`, `expires` and `reason` are printed as comments in the Policy YAML.

A review clears only `MANUAL` (including `INCONSISTENT` where a node reported `MANUAL`); a `FAIL` needs a waiver, which has no owner or expiry. `FAIL`s with no automated fix also need a person: `oc get ccr -n openshift-compliance -l 'compliance.openshift.io/check-status=FAIL,!compliance.openshift.io/automated-remediation'`.

??? failure "Review errors"
    | You set | Result |
    |---|---|
    | A result name | Render fails: `... reviews.<name> is a result name: ...` |
    | Missing or blank `by` or `reason` | Render fails: `... reviews.<rule>.by is required` |
    | `expires` missing or not a real `YYYY-MM-DD` | Render fails: `... reviews.<rule>.expires must be a date, YYYY-MM-DD` |
    | A key other than `by`, `expires`, `reason` | Render fails: `... reviews.<rule>.<key> is unknown` |
    | `{{`, `}}` or a line break in `by` or `reason` | Render fails; they are printed into an ACM template |
    | `expires` in the past | Renders; the rule shows NonCompliant |
    | A misspelt rule, or a review of a `PASS` rule | Does nothing |
    | A waiver but no review on a `MANUAL` rule | Still NonCompliant |
    | `null` in a later layer | Removes the review for the clusters reading that layer |
    | `reviews` with the template off | Still checked at render; nothing reads it |

## Remediations

For each failed rule with an automated fix the operator creates a ComplianceRemediation (`oc get complianceremediations -n openshift-compliance`). Nothing is applied until you turn on Policy `remediate` and declare each one:

```yaml
stack:
  compliance:
    policies:
      remediate:
        enabled: true
    config:
      remediations:
        ocp4-stig-api-server-encryption-provider-cipher: true # (1)!
        rhcos4-stig-worker-sysctl-kernel-dmesg-restrict: false # (2)!
```

1.  Applies it. A fix needing several objects comes as `<name>`, `<name>-1`, `<name>-2`; list the base name and the operator matches the rest. Two of a family with different values fail the render, as does a value other than `true` or `false`.
2.  Reverts it ([Reverting](#reverting)).

`true` sets `spec.apply`, and the operator applies the payload: a MachineConfig (the pool reboots), a KubeletConfig, or an object it creates or patches. The result turns `PASS` after the next scan. Both remediate templates wait while scans run, since the operator rewrites remediations mid-scan. A missing `true` name shows as `missing` (unless its result passes); a missing `false` one isn't reported. Turning `remediate` off leaves applied fixes in place.

### Apply all

`applyAll` applies every remediation of one binding, minus listed rules:

```yaml
stack:
  compliance:
    policies:
      remediate:
        enabled: true # (1)!
    config:
      bindings:
        stig: # (2)!
          applyAll: true
          exclude: # (3)!
            - project-config-and-template-network-policy
```

1.  `applyAll` writes through Policy `remediate`.
2.  The default binding (`config.binding`) takes only `applyAll` and `exclude` here. Other bindings set them in their own entry.
3.  Rule names, as in waivers. One entry covers every role and every `-1`, `-2` object of the fix.

It sets `spec.apply: true` on every remediation of the binding except excluded and waived rules and names in `config.remediations` (an explicit `false` there wins). It waits until every scan of every binding is `DONE`, so one binding's reboots stay out of another's node scans. Each scan resets `spec.apply` on remediations that aren't `Applied` or `Outdated`; the template sets it again afterwards.

| State in `remediate-remediation-state` | Means | Do |
|---|---|---|
| `Pending` | Not yet processed | Wait |
| `NeedsReview` | The fix needs a variable the profile doesn't set (annotation `compliance.openshift.io/unset-value`). Nothing applied | Exclude the rule from every binding that scans it, or set the variable in a TailoredProfile `setValues`, which this element doesn't manage |
| `MissingDependencies` | Needs another rule to pass first (annotation `compliance.openshift.io/depends-on`) | Nothing: it applies after a later scan. [Rescan](#reading-governance) to go faster. Exclude it if no binding scans the dependency |
| `Error` | The operator couldn't apply it, often a MachineConfig for a role with no MachineConfigPool | `oc describe complianceremediation <name> -n openshift-compliance` |
| `Outdated` | Content changed the fix; the old one stays | [Pinning](#pinning) |

Nothing pauses the MachineConfigPools and a round can bring more fixes, so plan for several rounds of reboots. Removing `applyAll` or adding an exclusion reverts nothing; applied fixes show in `findings-drift`. Don't also set the ScanSetting's `autoApplyRemediations`: it applies everything, excluded rules included.

!!! warning "Give a rule one decision in every binding that scans it"
    A remediation set to `false` deletes the object its fix creates, whichever binding created it. If two bindings scan a rule and only one applies it, the other's scans delete what the first created. Exclude the rule from all `applyAll` bindings or none, or give each binding's remediation of it the same value. MachineConfigs are safe.

### Reverting

Removing an entry reverts nothing: it stays applied and shows in `findings-drift`. Set it `false`, then remove the entry once its state is `NotApplied`. Deleting a ComplianceRemediation doesn't revert it either. Rescan afterwards.

| Remediation | `false` does |
|---|---|
| MachineConfig | Deletes it and reboots the pool |
| Object the operator created | Deletes it |
| KubeletConfig | Nothing; the setting stays and `remediate-remediation-state` stays NonCompliant until you follow [Red Hat's manual removal](https://docs.redhat.com/en/documentation/openshift_container_platform/latest/html/security_and_compliance/compliance-operator#compliance-removing-kubeletconfig_compliance-remediation) (nodes reboot) and drop the entry |
| Object the operator patched | Nothing, and nothing here detects it |

## Turning it off

`enabled: false` deletes the Policies and nothing else ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)): the operator stays, the binding keeps scanning daily and applied remediations stay. To stop scanning and keep results:

```sh
oc patch scansetting default -n openshift-compliance --type merge -p '{"suspend":true}'
```

Deleting the binding (`oc delete ssb stig -n openshift-compliance`, or your `config.binding`) also deletes the results and raw-results PVCs.
