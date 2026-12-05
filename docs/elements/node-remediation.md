# Node Remediation

The [`node-remediation`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/node-remediation) element recovers workloads from a node that stops responding. It installs Red Hat's Workload Availability operators (this page follows 26.2) and configures them from Git: Node Health Check detects the dead node, and Self Node Remediation or Fence Agents Remediation fences it, so its pods and virtual machines start on another node. Keys and templates are in the element [README](https://github.com/PolicyStack/PolicyStack/blob/main/stack/node-remediation/README.md).

## How it works

A node that loses contact turns `Ready` `Unknown` after about 50 seconds. After five minutes its pods are marked for deletion but stay `Terminating`, since no kubelet confirms. Deployments start replacements; StatefulSet pods and VMs never restart elsewhere, and ReadWriteOnce volumes stay attached. A powered-off node looks the same as one that lost its network but still writes to its disks, so starting those workloads elsewhere could corrupt data. Remediation closes the gap:

1. **Detect.** A `NodeHealthCheck` (NHC) marks a selected node unhealthy once `Ready` has been `False` or `Unknown` for `unhealthyDuration`. It acts only while at least `minHealthy` of the selected nodes are healthy, so a network split that takes out half the cluster doesn't reboot the other half.
2. **Fence.** NHC creates a remediation object. The remediator makes sure the node is really down by rebooting or powering it off.
3. **Recover.** The remediator deletes the node's pods (with `OutOfServiceTaint`, also its volume attachments), and controllers recreate them elsewhere. VMs restart on another node only with `runStrategy: Always` or `RerunOnFailure`; `Manual` and `Halted` VMs stay down.

When the node is healthy again, NHC deletes the remediation object and the node rejoins.

| | Self Node Remediation (`SelfNode`) | Fence Agents Remediation (`FenceAgents`) |
|---|---|---|
| Fences by | A DaemonSet: a node that loses the API server and its peers reboots itself through a watchdog (hardware, or the `softdog` module) | A controller on a healthy node power-cycles the bad node through its BMC (Redfish, IPMI) or a hypervisor or cloud API |
| Needs | Nothing extra | A management endpoint per node, reachable from the other nodes, and credentials |
| Speed | Waits a minimum the operator calculates from its timeouts and cluster size | Faster, which Red Hat says improves VM high availability |
| Fails when | A hung node's watchdog doesn't fire | The BMC is unreachable or credentials are wrong |

The element ships `SelfNode`, which needs no per-site data. For VM hosts with BMCs, list both: NHC tries them in order, giving each `escalationTimeout`, so `[FenceAgents, SelfNode]` falls back to self-reboot if the BMC doesn't answer. Red Hat lists this as a high-availability option for OpenShift Virtualization, next to MachineHealthChecks, which the machine-health element configures; the two exclude each other.

## Before you turn it on

| Need | Without it |
|---|---|
| machine-health off on the cluster, and no MachineHealthCheck it left behind | The render fails while it is on. NHC disables itself while any MachineHealthCheck other than the unmodified installer default exists ([Moving from machine-health](#moving-from-machine-health)) |
| Not ROSA, not IBM Z (s390x) | ROSA ships its own MachineHealthChecks; NHC isn't available on s390x |
| More than one node per checked role | Nowhere to restart workloads. With fewer than three control-plane nodes, `minHealthy: 51%` blocks control-plane remediation |
| For `FenceAgents`: a reachable BMC per node and a hub Secret with credentials | No check is created ([Failure cases](#failure-cases)) |

!!! warning "Hosted control planes"
    Red Hat's docs don't cover these operators on HCP. The `controlPlane` check selects no nodes there. Treat it as untested.

### Moving from machine-health

Turning machine-health off leaves the MachineHealthChecks it created, and NHC stays disabled while they exist. Two commits:

1.  Keep machine-health on and set `stack.machineHealth.config.worker.enabled: false` and `config.infra.enabled: false`; its Policy deletes those checks. Delete storage checks by hand: `oc delete machinehealthcheck -n openshift-machine-api <machineset>`.
2.  Once `oc get machinehealthcheck -n openshift-machine-api` shows only the installer's default (or nothing), set `stack.machineHealth.enabled: false` and `stack.nodeRemediation.enabled: true`.

## Turn it on

```yaml
# values/clusters/virt-west-1.yaml
stack:
  nodeRemediation:
    enabled: true
```

That installs Node Health Check and Self Node Remediation and creates `nhc-workers` (worker role, not control plane) and `nhc-control-plane`, both with `minHealthy: 51%`, `unhealthyDuration: 300s` and `[SelfNode]`; Red Hat says not to mix roles in one check. On a compact cluster only `nhc-control-plane` selects the nodes. NHC remediates one control-plane node at a time and pauses worker remediation during upgrades. Remediators install only while a check uses them.

Set every key under `stack.nodeRemediation.config`, not per template. The element owns the checks, the fence agent template and copied Secrets (`mustonlyhave`), reverting hand edits. Durations render as the operators write them back (`300s` as `5m0s`).

## Fencing through the BMC

Six bare-metal nodes with Redfish BMCs on `10.0.0.11` to `10.0.0.16`. Create the credentials on the hub in the policy namespace `pstack`, one key per agent flag:

```sh
oc -n pstack create secret generic bmc-fencing \
  --from-literal=--username=fence-admin \
  --from-literal=--password='<password>'
```

```yaml
stack:
  nodeRemediation:
    enabled: true
    config:
      checks:
        workers:
          remediation: [FenceAgents, SelfNode] # (1)!
        controlPlane:
          remediation: [FenceAgents, SelfNode]
      fenceAgents:
        agent: fence_redfish # (2)!
        credentials: bmc-fencing # (3)!
        parameters:
          --ssl: '' # (4)!
          --systems-uri: /redfish/v1/Systems/1
        nodes: # (5)!
          master-0: {parameters: {--ip: 10.0.0.11}}
          master-1: {parameters: {--ip: 10.0.0.12}}
          master-2: {parameters: {--ip: 10.0.0.13}}
          worker-0: {parameters: {--ip: 10.0.0.14}}
          worker-1: {parameters: {--ip: 10.0.0.15}}
          worker-2:
            parameters: {--ip: 10.0.0.16}
            credentials: bmc-fencing-worker-2 # (6)!
```

1.  If the node isn't back within `escalationTimeout` (default 5 minutes), Self Node Remediation takes over.
2.  A `fence_` agent [Red Hat supports](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/26.2/html/remediation_fencing_and_maintenance/fence-agents-remediation-operator-remediate-nodes). `remediationStrategy` defaults to `OutOfServiceTaint`, which releases volume attachments so RWO-backed VMs restart without waiting.
3.  Copied to Secret `node-remediation-fence-agents` in `openshift-workload-availability`. `copySecretData` copies every key, so keep only credential flags in it; a hub change reaches every cluster without a commit.
4.  A flag without a value takes `''`. Values are strings: quote anything YAML reads as a number or boolean, `'off'` included.
5.  Keyed by node name from `oc get nodes`. Each node needs a flag pointing at its own BMC (`--ip`, `--ipport`); with shared flags alone every remediation would fence the same address. A node missing here can't be fenced.
6.  Overrides the shared credentials. Copied as `node-remediation-fence-agents-worker-2`.

That renders `FenceAgentsRemediationTemplate` `node-remediation-fence-agents` and points each check's `escalatingRemediations` at it, then at Self Node Remediation.

!!! warning "Test the flags before you rely on them"
    On a host that reaches the BMC, run the agent with the same flags and `--action=status`. Fence Agents Remediation 0.6 (in 26.2) checks only the agent name when the template is written. A wrong flag, a missing Secret or a flag in both a Secret and `parameters` (`invalid multiple definition of FAR param`) shows only as a failed `FenceAgentsRemediation` on the first real node failure, while `config-fence-agents` and `ready` stay Compliant. From 0.7 the operator checks these at admission.

??? failure "Fence agent render errors"
    The render fails on:

    - a flag containing `password` or `passwd` in any `parameters` map; credentials go in the hub Secret;
    - `--action` other than `reboot` or `'off'`. Red Hat supports `off` only on cloud platforms, and a powered-off node stays off;
    - `FenceAgents` without `fenceAgents.credentials` or a `credentials` on every `nodes` entry;
    - `FenceAgents` with no `nodes.<node>.parameters` at all;
    - a duration with fractions or units below a second.

    The operator's `{{.NodeName}}` placeholder (`--plug: '{{.NodeName}}'`) isn't supported: ACM would evaluate `{{`, so per-node flags go through `nodes`. An unknown key directly under `config` renders but fails CI with [POLICY035](../reference/rules.md#rules).

!!! note "One OperatorGroup for the namespace"
    The operators share `openshift-workload-availability` with the [`node-maintenance`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/node-maintenance) element, and two OperatorGroups in a namespace break OLM. Every entry names node-maintenance's `node-maintenance-operator-group`, where Red Hat's procedures use `workload-availability-operator-group`. To adopt operators installed by hand, set `operatorGroup.name` to the existing name (`oc get operatorgroup -n openshift-workload-availability`) on all four entries, `nhc`, `snr`, `far` and node-maintenance's, in the cluster's layer before turning the element on.

## Turning a check off

Set `enabled: false` on the role. `config-node-health-checks-removed` deletes its NodeHealthCheck and the role's nodes are no longer remediated. Keep the entry: deleting it leaves the check on the cluster, unmanaged. The operator refuses to delete or change a check while it remediates a node; ACM retries and the change lands once the node recovers.

## Pausing remediation

NHC starts no new remediation while `spec.pauseRequests` lists anything. The element would remove a hand-set pause under `enforce`, so for a maintenance window set the cluster's layer to `stack.nodeRemediation.policies.config.remediationAction: inform`, then:

```sh
oc patch nodehealthcheck nhc-workers --type merge -p '{"spec":{"pauseRequests":["maintenance"]}}'
```

Afterwards remove the override; enforcing removes the pause.

## Failure cases

`ready-node-health-checks` reports NonCompliant while a check has condition `Disabled` `True`, which means it remediates nothing:

```sh
oc get nodehealthcheck -o custom-columns=NAME:.metadata.name,PHASE:.status.phase,REASON:.status.reason,HEALTHY:.status.healthyNodes,OBSERVED:.status.observedNodes
```

| Symptom | Cause | Fix |
|---|---|---|
| Reason `ConflictingMachineHealthCheckDetected`, or render fails with `turn off stack.machineHealth on this cluster` | A MachineHealthCheck other than the unmodified installer default, or machine-health on | [Moving from machine-health](#moving-from-machine-health) |
| Reason `RemediationTemplateNotFound` or `RemediationTemplateInvalid` | The template the check names is missing or rejected | `oc get selfnoderemediationtemplate,fenceagentsremediationtemplate -n openshift-workload-availability`; check `config-fence-agents` |
| `config-fence-agents` hub template error naming `copySecretData` | The `credentials` Secret isn't in `pstack` | Create it. Until then no fence agent template and no check exist |
| `config-fence-agents` admission error | An agent the operator doesn't ship, an unparsable value, or (0.7+) duplicate or missing per-node flags | Fix the key the message names |
| A node stays `NotReady` and nothing happens | Fewer than `minHealthy` healthy, a cluster upgrade (workers), another control-plane node in remediation, or the check is disabled | `status.healthyNodes` and `status.unhealthyNodes` in `oc get nodehealthcheck nhc-workers -o yaml` |
| BMC fencing never succeeds | Wrong or duplicate flags, wrong credentials, missing Secret, BMC unreachable | `oc get fenceagentsremediation -n openshift-workload-availability -o yaml` during a remediation; the operator log shows the agent output |

## Version and removal

Every operator follows channel `stable`; pin a CSV as for any operator ([Operator versions](../guides/operators.md#pinning)). Disconnected: mirror `node-healthcheck-operator`, `self-node-remediation` and `fence-agents-remediation` from `redhat-operator-index`; the `imageset` subcommand adds the ones a cluster renders.

A remediator no check uses any more stays installed and unmanaged; uninstall it by hand ([Stopping and uninstalling](../guides/operators.md#stopping-and-uninstalling)). Removing a `credentials` entry leaves its copied Secret, credentials included: `oc delete secret -n openshift-workload-availability node-remediation-fence-agents-<node>`.

Turning the element off deletes its Policies and nothing else ([Removal](../concepts/removal.md#what-happens-on-the-managed-cluster)); the checks keep remediating. To remove it, delete in this order, then uninstall each operator. Leave the namespace if node-maintenance is on.

```sh
oc delete nodehealthcheck nhc-workers nhc-control-plane
oc delete fenceagentsremediationtemplate node-remediation-fence-agents -n openshift-workload-availability
oc delete secret -n openshift-workload-availability node-remediation-fence-agents  # plus node-remediation-fence-agents-<node> per node with credentials
```

## References

- [Remediating nodes with Node Health Checks](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/26.2/html/remediation_fencing_and_maintenance/node-health-check-operator), Workload Availability 26.2
- [Using Self Node Remediation](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/26.2/html/remediation_fencing_and_maintenance/self-node-remediation-operator-remediate-nodes), Workload Availability 26.2
- [Using Fence Agents Remediation](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/26.2/html/remediation_fencing_and_maintenance/fence-agents-remediation-operator-remediate-nodes), Workload Availability 26.2
- [About node remediation, fencing, and maintenance](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/25.9/html/remediation_fencing_and_maintenance/about-node-remediation-fencing-maintenance), Workload Availability 25.9
- [Cluster high availability options](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/installing), OpenShift Virtualization 4.20
- [Nodes: run strategies and eviction](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/nodes), OpenShift Virtualization 4.20
