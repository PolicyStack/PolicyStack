# File Integrity

The [`file-integrity`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/file-integrity) element installs the File Integrity Operator, which runs AIDE (Advanced Intrusion Detection Environment) on every Linux node. AIDE records checksums, permissions and SELinux labels of files under `/boot`, `/root`, `/usr` and `/etc`, rescans every `gracePeriod` (900 seconds) and reports any file that changed. Nodes with changes turn `findings-file-integrity-<cluster>` NonCompliant. Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/file-integrity/README.md).

## Turn it on

```yaml
# values/environments/prod.yaml
stack:
  fileIntegrity:
    enabled: true
```

One FileIntegrity, `file-integrity`, covers every node (per-role instances would scan schedulable control plane nodes twice), tolerating every taint. Windows nodes are skipped. Red Hat supports RHCOS nodes only, all on one RHCOS version.

!!! warning "Hosted control planes"
    Red Hat doesn't document the operator on hosted clusters and it is untested there. Leave the element off on HCP guests.

## How AIDE is configured

A custom AIDE configuration replaces the operator's default whole, so, following Red Hat's procedure, ConfigMap `file-integrity-aide` holds the operator 1.5.0 default plus one `!<path>` rule per `aideExclusions` entry. The operator rewrites the database paths, prefixes `/hostroot` to each path and stores the result in ConfigMap `file-integrity`, which the AIDE pods read. Edit neither on the cluster: ACM restores the first and the operator overwrites the second.

!!! warning "A configuration change re-initializes"
    Any change to the ConfigMap, from `aideExclusions` or an element release, makes the operator rebuild the database on every node from the files as they are at that moment. A change made before the rebuild is never reported.

??? note "Operator upgrades"
    Clusters keep the 1.5.0 copy until an element release updates it (Red Hat changed the default once between 1.3.4 and 1.5.0). If every node goes `Errored` right after an operator upgrade, the new AIDE rejects the copy: [pin the operator](../guides/operators.md#pinning) to the previous version until an element release refreshes it.

### Exclusions

The default exclusion is `/etc/machine-config-daemon/previous-logs`: the machine config daemon copies its log there on every restart, and the operator's default doesn't exclude it, so every restart would fail the node. Add your own with a reason:

```yaml
stack:
  fileIntegrity:
    config:
      aideExclusions:
        /etc/myapp/cache: "Rewritten by myapp on start. OPS-123" # (1)!
```

1.  The host path without `/hostroot`, starting with `/` and without spaces, or the render fails. It is an AIDE regular expression matched from the start: `/etc/myapp` also excludes `/etc/myapp2` and everything below both. End it with `$` to match one file.

Layers merge the map; `null` in a later layer removes an entry, the default included.

## Reading Governance

| Template | NonCompliant means |
|---|---|
| `findings-file-integrity-active` | The FileIntegrity isn't `Active`: `Pending` (no daemon set yet), `Initializing` (database being rebuilt) or `Error` (AIDE couldn't run on a node) |
| `findings-file-integrity-nodes` | A node's latest scan is `Failed` (files changed) or `Errored` (AIDE couldn't run). The message names the FileIntegrityNodeStatus objects, `file-integrity-<node>` |

`Initializing` is expected for a few minutes after install, after a configuration change, and on each node after a Machine Config Operator update; scans pause during MCO updates, so a MachineConfig rollout raises no `Failed` nodes. Failures also fire alert `NodeHasIntegrityFailure`.

## After a failure

1.  Read what changed:

    ```sh
    oc get fileintegritynodestatus file-integrity-<node> -n openshift-file-integrity \
      -o jsonpath='{.lastResult.resultConfigMapName}'
    oc get cm <failure-cm> -n openshift-file-integrity -o jsonpath='{.data.integritylog}'
    ```

    Logs over 1 MB are a base64 gzip archive, annotated `file-integrity.openshift.io/compressed`: pipe `.data.integritylog` through `base64 -d | gunzip`.

2.  Treat an unexpected change as an incident; a path that changes routinely belongs in [Exclusions](#exclusions). To accept a one-off change, re-initialize the failed nodes (`re-init=` does all); the finding clears after the next scan:

    ```sh
    oc annotate fileintegrities/file-integrity -n openshift-file-integrity file-integrity.openshift.io/re-init-on-failed=
    ```

3.  Delete the failure ConfigMap once handled: `oc delete cm <failure-cm> -n openshift-file-integrity`. The operator keeps them as a record.

!!! danger "Never manage the re-init annotations from a policy"
    The operator removes them when the re-init starts. An enforced policy would add them back on every evaluation and rebuild the database in a loop, so no change would ever be reported.
