# Node Remediation

The [`node-remediation`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/node-remediation) element recovers workloads from a node that stops responding. It installs Red Hat's Workload Availability operators and configures them from Git: Node Health Check detects the dead node, and Self Node Remediation or Fence Agents Remediation fences it, so its pods and virtual machines can start on another node.

## How it works

When a node stops responding, its `Ready` condition becomes `Unknown` after about 50 seconds without contact (`False` comes from a kubelet that still reports but is unhealthy). After five minutes Kubernetes marks the node's pods for deletion, but with no kubelet to confirm, they stay `Terminating` on it. A Deployment starts replacements; StatefulSet pods and VMs, whatever their storage, never restart elsewhere, and ReadWriteOnce volumes stay attached to the dead node. Nothing can tell a powered-off node from one that lost its network but is still writing to its disks, so starting those workloads elsewhere straight away could corrupt data.

Remediation closes that gap in three steps:

1. **Detect.** A `NodeHealthCheck` (NHC) watches the nodes its selector matches. A node whose `Ready` condition has been `False` or `Unknown` for `unhealthyDuration` is unhealthy. NHC acts only while at least `minHealthy` of the selected nodes are healthy, so a network split that takes out half the cluster doesn't reboot the other half.
2. **Fence.** NHC creates a remediation object from a template. The remediator behind that template makes sure the node is really down: it reboots or powers it off. This is fencing, and it's what makes step 3 safe.
3. **Recover.** The remediator deletes the node's pods, and with `OutOfServiceTaint` releases its volume attachments too. Controllers recreate the pods elsewhere. VMs with `runStrategy: Always` or `RerunOnFailure` restart on another node; `Manual` and `Halted` VMs stay down.

When the node comes back healthy, NHC deletes the remediation object and the node rejoins.

Two remediators are available:

| | Self Node Remediation (`SelfNode`) | Fence Agents Remediation (`FenceAgents`) |
|---|---|---|
| How it fences | A DaemonSet on every node. A node that loses the API server and its peers reboots itself through a watchdog | A controller on a healthy node power-cycles the bad node through its BMC (Redfish, IPMI) or a hypervisor or cloud API |
| Needs | Nothing extra. A hardware watchdog is used when present, otherwise the `softdog` kernel module | A management endpoint for every node, reachable from the other nodes, and its credentials |
| Speed | Waits until it is safe to assume the node rebooted, a minimum the operator calculates from its timeouts and the cluster size | Faster. Red Hat: "Fence Agents Remediation uses supported fencing agents to reset failed nodes faster than the Self Node Remediation Operator. This improves overall virtual machine high availability." |
| When it fails | A hung node whose watchdog doesn't fire | An unreachable BMC or wrong credentials |

The element ships Self Node Remediation on both checks, because it works without per-site data. For VM hosts with BMCs, list both remediators. NHC tries them in order, giving each `escalationTimeout` to bring the node back before starting the next: `[FenceAgents, SelfNode]` fences through the BMC and falls back to self-reboot if the BMC doesn't answer.

!!! info "Support"
    Workload Availability operators are a rolling stream, updated separately from OpenShift. This page follows Workload Availability 26.2. Red Hat lists Node Health Check with Self Node Remediation or Fence Agents Remediation as one of the high-availability options for OpenShift Virtualization, available on both installer-provisioned and other clusters. Another, MachineHealthChecks, is what the machine-health element configures; this element excludes it.

## Before you turn it on

| Need | Without it |
|---|---|
| `stack.machineHealth.enabled` not `true` on the cluster, and no MachineHealthCheck it left behind. machine-health is off by default; a cluster or platform layer turns it on | The render fails while it is on: NHC disables itself while any MachineHealthCheck other than the unmodified installer default exists. Switch as [Moving from machine-health](#moving-from-machine-health) describes |
| A platform where NHC runs: not ROSA, not IBM Z (s390x) | ROSA ships its own MachineHealthChecks, so NHC stays disabled. NHC isn't available on s390x |
| More than one node in each checked role | A single-node cluster has nowhere to restart workloads. With fewer than three control-plane nodes, `minHealthy: 51%` blocks control-plane remediation when one fails |
| For `FenceAgents`: a BMC per node, reachable from the cluster nodes, and a hub Secret with its credentials | `config-fence-agents` stays NonCompliant and the checks are never created ([Failure cases](#failure-cases)) |
| VMs with `runStrategy: Always` or `RerunOnFailure` | Their node is fenced, but the VM doesn't restart anywhere |

!!! warning "Hosted control planes"
    Red Hat's documentation doesn't cover these operators on hosted control plane clusters. The `controlPlane` check selects no nodes there, because the control plane runs on the management cluster. The upstream operator accepts the topology; treat it as untested.

### Moving from machine-health

Turning machine-health off deletes its Policies but leaves the MachineHealthChecks it created, and NHC stays disabled while they exist. Remove them first, in two commits:

1.  Keep machine-health on and set `stack.machineHealth.config.worker.enabled: false` and `config.infra.enabled: false`. Its `config` Policy deletes the checks it created for those roles. If storage checks were on, delete them by hand: `oc delete machinehealthcheck -n openshift-machine-api <machineset>`.
2.  Once `oc get machinehealthcheck -n openshift-machine-api` shows only the installer's default (or nothing), set `stack.machineHealth.enabled: false` and `stack.nodeRemediation.enabled: true`.

## Turn it on

```yaml
# values/clusters/virt-west-1.yaml
stack:
  nodeRemediation:
    enabled: true
```

That installs Node Health Check and Self Node Remediation and creates two checks:

| NodeHealthCheck | Selects | Remediation |
|---|---|---|
| `nhc-workers` | Nodes with the `worker` role and without the `control-plane` role | Self Node Remediation |
| `nhc-control-plane` | Nodes with the `control-plane` role | Self Node Remediation |

Red Hat says not to select control-plane and worker nodes in one check, so there's one per role. On a compact cluster, where the three nodes carry both roles, only `nhc-control-plane` selects them. NHC remediates at most one control-plane node at a time, and pauses worker remediation while the cluster upgrades.

| Key under `stack.nodeRemediation.config` | Default | Allowed | Sets |
|---|---|---|---|
| `checks.<role>.enabled` | `true` | `true`, `false` | `false` deletes the check ([Turning a check off](#turning-a-check-off)). `<role>` is `workers` or `controlPlane` |
| `checks.<role>.minHealthy` | `51%` | A count, or `0%` to `100%` | `spec.minHealthy`: remediate only while this many selected nodes are healthy |
| `checks.<role>.unhealthyDuration` | `300s` | Whole seconds, minutes or hours: `90s`, `5m`, `1h30m` | How long `Ready` may be `False` or `Unknown` before NHC acts |
| `checks.<role>.remediation` | `[SelfNode]` | `SelfNode`, `FenceAgents`, or both in the order to try | `spec.remediationTemplate` for one, `spec.escalatingRemediations` for two |
| `checks.<role>.escalationTimeout` | `300s` | A duration of at least `60s` | How long each remediation gets before the next starts. Read only with two remediations |
| `fenceAgents.agent` | `fence_redfish` | A `fence_` agent [Red Hat supports](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/26.2/html/remediation_fencing_and_maintenance/fence-agents-remediation-operator-remediate-nodes) | The agent the operator runs |
| `fenceAgents.remediationStrategy` | `OutOfServiceTaint` | `OutOfServiceTaint`, `ResourceDeletion` | `OutOfServiceTaint` also releases the node's volume attachments, so RWO-backed VMs restart without waiting |
| `fenceAgents.parameters` | `{}` | Agent flag to value | Flags for every node, such as `--ip` or `--action` |
| `fenceAgents.nodes` | `{}` | Node name to `{parameters, credentials}` | Flags and a credentials Secret for one node |
| `fenceAgents.credentials` | `''` | A Secret name | Hub Secret holding the credential flags for every node |
| `fenceAgents.retryCount`, `retryInterval`, `timeout` | `5`, `5s`, `60s` | A whole number of at least 1, durations | Tries per remediation, the wait between them, and the limit on each run |

`fenceAgents` is read only while an enabled check lists `FenceAgents`. Set every key in `stack.nodeRemediation.config`, not per template. An unknown key directly under `config` renders but fails CI with POLICY035. Anything else fails the render, including:

- a flag containing `password` or `passwd` in any `parameters` map. Credentials go in the hub Secret;
- `--action` other than `reboot` or `'off'`. Red Hat supports `off` only on cloud platforms, and a node powered off stays off until someone starts it;
- `FenceAgents` with neither `fenceAgents.credentials` nor `fenceAgents.nodes.<node>.credentials` on every entry;
- `FenceAgents` with no `fenceAgents.nodes.<node>.parameters` at all ([Fencing through the BMC](#fencing-through-the-bmc));
- a duration with fractions or units below a second.

!!! note "Durations are stored as Go prints them"
    `300s` renders as `5m0s` and `60s` as `1m0s`, the form the operators write back. Both mean the same, and writing it this way keeps the templates from fighting the operators.

## Fencing through the BMC

A worked example: six bare-metal nodes with Redfish BMCs on `10.0.0.11` to `10.0.0.16`, one account for all of them. Workers try the BMC first and fall back to self-reboot; the control plane does the same.

Create the credentials on the hub first, in the policy namespace `pstack`. Each key is an agent flag:

```sh
oc -n pstack create secret generic bmc-fencing \
  --from-literal=--username=fence-admin \
  --from-literal=--password='<password>'
```

Then the layer:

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
        agent: fence_redfish
        credentials: bmc-fencing # (2)!
        parameters:
          --ssl: '' # (3)!
          --systems-uri: /redfish/v1/Systems/1
        nodes: # (4)!
          master-0: {parameters: {--ip: 10.0.0.11}}
          master-1: {parameters: {--ip: 10.0.0.12}}
          master-2: {parameters: {--ip: 10.0.0.13}}
          worker-0: {parameters: {--ip: 10.0.0.14}}
          worker-1: {parameters: {--ip: 10.0.0.15}}
          worker-2:
            parameters: {--ip: 10.0.0.16}
            credentials: bmc-fencing-worker-2 # (5)!
```

1.  Fence Agents Remediation first. If the node isn't back within `escalationTimeout` (5 minutes), Self Node Remediation takes over.
2.  Copied to Secret `node-remediation-fence-agents` in `openshift-workload-availability`.
3.  A flag without a value takes `''`. Values are passed as strings: quote anything YAML would read as a number or boolean, `'off'` included.
4.  Keyed by the node name `oc get nodes` shows. At least one entry needs `parameters`, or the render fails: each node needs a flag that points the agent at its own BMC, such as `--ip` or `--ipport`. With shared flags alone, every remediation would fence the same address. A node missing here gets only the shared flags, so it can't be fenced.
5.  Overrides the shared credentials for this node. Copied as `node-remediation-fence-agents-worker-2`.

That renders this template on the cluster, next to the copied Secrets:

```yaml
apiVersion: fence-agents-remediation.medik8s.io/v1alpha1
kind: FenceAgentsRemediationTemplate
metadata:
  name: node-remediation-fence-agents
  namespace: openshift-workload-availability
spec:
  template:
    spec:
      agent: fence_redfish
      remediationStrategy: OutOfServiceTaint
      retrycount: 5
      retryinterval: 5s
      timeout: 1m0s
      sharedparameters:
        --ssl: ""
        --systems-uri: /redfish/v1/Systems/1
      nodeparameters: # turned around: keyed by flag, then node
        --ip:
          master-0: 10.0.0.11
          # ... one entry per node
          worker-2: 10.0.0.16
      sharedSecretName: node-remediation-fence-agents
      nodeSecretNames:
        worker-2: node-remediation-fence-agents-worker-2
```

and `nhc-workers` escalates:

```yaml
  escalatingRemediations:
    - remediationTemplate: {kind: FenceAgentsRemediationTemplate, name: node-remediation-fence-agents, ...}
      order: 0
      timeout: 5m0s
    - remediationTemplate: {kind: SelfNodeRemediationTemplate, name: self-node-remediation-automatic-strategy-template, ...}
      order: 1
      timeout: 5m0s
```

Test the flags and credentials before you rely on them: on a host that has the agent and reaches the BMC, run it with the same flags and `--action=status`. When the template is written, Fence Agents Remediation 0.6 (the version Workload Availability 26.2 ships) checks only that it ships the agent. Everything else, including the Secrets, is read when a remediation runs: a wrong flag, a missing Secret or a flag set twice shows up only as a failed `FenceAgentsRemediation` on the first real node failure, while `config-fence-agents` and `ready` stay Compliant. From 0.7 the operator also checks these at admission.

A change to the hub Secret reaches every cluster without a commit. `copySecretData` copies every key, so keep only credential flags in it. A flag set in both a Secret and `parameters` fails each remediation with `invalid multiple definition of FAR param`.

!!! note "Per-node flags only through `nodes`"
    The operator also accepts a shared value with a `{{.NodeName}}` placeholder, such as `--plug: '{{.NodeName}}'`, instead of per-node flags. The element doesn't: ACM would evaluate `{{` in `parameters`, and the render requires `nodes.<node>.parameters`.

## What it creates

| Policy | Templates | Creates |
|---|---|---|
| `install-node-remediation-<cluster>` | `install-nhc`, `install-nhc-ns`, `install-nhc-status` | Namespace `openshift-workload-availability` with the cluster-monitoring label, and Subscription `node-healthcheck-operator` on channel `stable` |
| | `install-snr`, `install-snr-ns`, `install-snr-status` | Subscription `self-node-remediation`. Only while an enabled check lists `SelfNode` |
| | `install-far`, `install-far-ns`, `install-far-status` | Subscription `fence-agents-remediation`. Only while an enabled check lists `FenceAgents` |
| `config-node-remediation-<cluster>` | `config-fence-agents` | The copied credential Secrets and `FenceAgentsRemediationTemplate` `node-remediation-fence-agents`. Only while a check lists `FenceAgents` |
| | `config-node-health-checks` | `NodeHealthCheck` `nhc-workers` and `nhc-control-plane`, for each enabled check. Waits for the remediators it uses |
| | `config-node-health-checks-removed` | Deletes the check of each `enabled: false` role. Only while one is off |
| `ready-node-remediation-<cluster>` | `ready-node-health-checks` | Nothing. NonCompliant while an enabled check reports condition `Disabled` `True` |

The element owns the checks, the fence agent template and the copied Secrets (`mustonlyhave`): a setting removed from Git is removed on the cluster, and a hand edit is reverted.

!!! note "One OperatorGroup for the namespace"
    The three operators share `openshift-workload-availability` with the [`node-maintenance`](https://github.com/PolicyStack/PolicyStack/tree/main/stack/node-maintenance) element, and a namespace with two OperatorGroups breaks OLM. Every entry therefore names the OperatorGroup node-maintenance already creates, `node-maintenance-operator-group`, where Red Hat's procedures name it `workload-availability-operator-group`. Where the operators were installed by hand, `oc get operatorgroup -n openshift-workload-availability` likely shows Red Hat's name, which doesn't match. To adopt them, set `operatorGroup.name` to the existing name on all four entries, `nhc`, `snr` and `far` here and `node-maintenance` in that element, in the cluster's layer before turning the element on.

## Ready

`ready-node-health-checks` reports NonCompliant while a check has condition `Disabled` `True`. A disabled check remediates nothing. The reason says why:

```sh
oc get nodehealthcheck -o custom-columns=NAME:.metadata.name,PHASE:.status.phase,REASON:.status.reason,HEALTHY:.status.healthyNodes,OBSERVED:.status.observedNodes
```

| Reason | Cause | Fix |
|---|---|---|
| `ConflictingMachineHealthCheckDetected` | A MachineHealthCheck other than the installer's unmodified default exists | Delete it, or restore the default. machine-health enabled, checks it left after being turned off ([Moving from machine-health](#moving-from-machine-health)), or a hand-made check all cause it |
| `RemediationTemplateNotFound` | The template the check names doesn't exist | `oc get selfnoderemediationtemplate,fenceagentsremediationtemplate -n openshift-workload-availability`. Self Node Remediation creates its template when it installs |
| `RemediationTemplateInvalid` | The template is rejected | Check `config-fence-agents` on the hub |

## Turning a check off

Set `enabled: false` on the role. `config-node-health-checks-removed` deletes its NodeHealthCheck, and the role's nodes are no longer remediated. Keep the entry: deleting it outright leaves the check on the cluster, unmanaged. Both checks ship on, so values without `enabled: false` never render a delete.

The operator refuses to delete or change the remediators of a check while it is remediating a node. ACM retries, and the change lands once the node recovers.

## Pausing remediation

NHC stops starting new remediations while its `spec.pauseRequests` lists anything, for example during planned maintenance. The element owns the checks (`mustonlyhave`), so under `enforce` it removes a `pauseRequests` set by hand on the next evaluation. For the window, set the cluster's layer to `stack.nodeRemediation.policies.config.remediationAction: inform`, then pause:

```sh
oc patch nodehealthcheck nhc-workers --type merge -p '{"spec":{"pauseRequests":["maintenance"]}}'
```

Afterwards, remove the override. The policy enforces again and removes the pause.

## Failure cases

| Symptom | Cause | Fix |
|---|---|---|
| The Application fails to render with `turn off stack.machineHealth on this cluster`. Existing Policies stay as last synced | machine-health is on in a layer of this cluster | [Moving from machine-health](#moving-from-machine-health) |
| `config-fence-agents` NonCompliant with a hub template error naming `copySecretData` | The hub Secret named by `credentials` doesn't exist in `pstack` | Create it. Until then no fence agent template is written, and `config-node-health-checks` waits for it, so no check is created at all |
| `config-fence-agents` NonCompliant with an admission error | The operator rejected the template: an agent it doesn't ship, or an unparsable value. From 0.7 also a flag in both a Secret and `parameters`, or missing per-node flags | Fix the key the message names |
| A node stays `NotReady` and nothing happens | Fewer than `minHealthy` nodes are healthy, the cluster is upgrading (workers), another control-plane node is already being remediated, or the check is disabled | `oc get nodehealthcheck nhc-workers -o yaml`: `status.healthyNodes` and `status.unhealthyNodes` |
| The node was fenced but a VM didn't restart | Its `runStrategy` is `Manual` or `Halted` | Set `Always` or `RerunOnFailure` |
| Fencing through the BMC never succeeds: Self Node Remediation takes over each time, or with `[FenceAgents]` alone the node is never fenced | Wrong or duplicate flags, wrong credentials, a missing Secret, or the BMC isn't reachable from the nodes | `oc get fenceagentsremediation -n openshift-workload-availability -o yaml` while a remediation runs; the operator's log shows the agent's output |

Removing `credentials` or a node's `credentials` stops managing its copied Secret, but the Secret stays on the cluster with the credentials in it. Delete it by hand:
`oc delete secret -n openshift-workload-availability node-remediation-fence-agents-<node>`.

## Version

Every operator follows channel `stable`. Pin a CSV per layer as for any operator ([Operator versions](../guides/operators.md#pinning)).

Self Node Remediation and Fence Agents Remediation install only while a check uses them. Once no check does, they stay installed and unmanaged; uninstall them by hand ([Stopping and uninstalling](../guides/operators.md#stopping-and-uninstalling)).

## Disconnected

Mirror `node-healthcheck-operator`, `self-node-remediation` and `fence-agents-remediation` from `redhat-operator-index`; the `imageset` subcommand adds the ones a cluster renders.

## Turning it off

Turning off the element deletes its Policies but nothing they created ([Removal and pruning](../concepts/removal.md#what-happens-on-the-managed-cluster)): the checks keep remediating. To remove it, delete the checks first, then the fence agent template and its Secrets, then the operators:

```sh
oc delete nodehealthcheck nhc-workers nhc-control-plane
oc delete fenceagentsremediationtemplate node-remediation-fence-agents -n openshift-workload-availability
oc delete secret -n openshift-workload-availability node-remediation-fence-agents  # and node-remediation-fence-agents-<node> for each node with credentials
```

Then uninstall each operator ([Stopping and uninstalling](../guides/operators.md#stopping-and-uninstalling)). Leave the namespace if node-maintenance is on.

## References

- [Remediating nodes with Node Health Checks](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/26.2/html/remediation_fencing_and_maintenance/node-health-check-operator), Workload Availability 26.2
- [Using Self Node Remediation](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/26.2/html/remediation_fencing_and_maintenance/self-node-remediation-operator-remediate-nodes), Workload Availability 26.2
- [Using Fence Agents Remediation](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/26.2/html/remediation_fencing_and_maintenance/fence-agents-remediation-operator-remediate-nodes), Workload Availability 26.2
- [About node remediation, fencing, and maintenance](https://docs.redhat.com/en/documentation/workload_availability_for_red_hat_openshift/25.9/html/remediation_fencing_and_maintenance/about-node-remediation-fencing-maintenance), Workload Availability 25.9
- [Cluster high availability options](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/installing), OpenShift Virtualization 4.20
- [Nodes: run strategies and eviction](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/virtualization/nodes), OpenShift Virtualization 4.20
