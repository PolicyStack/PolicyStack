package acmtemplates

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/render"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

var nodeRemediationDir = filepath.Join(repoRoot, "stack/node-remediation")

// nodeRemediationFiles is the all-on profile plus testdata/profiles/variants.yaml, which turns the
// element on with an escalating FenceAgents workers check, controlPlane off, shared and per-node
// parameters and credentials, then values on top.
func nodeRemediationFiles(t *testing.T, values string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(path, []byte(values), 0o600); err != nil {
		t.Fatal(err)
	}
	return append(slices.Clone(allOn), filepath.Join(repoRoot, "tools/validator/testdata/profiles/variants.yaml"), path)
}

// nodeRemediationDefaults undoes what variants.yaml sets, leaving the shipped config.
const nodeRemediationDefaults = `stack: {nodeRemediation: {config: {
  checks: {workers: {remediation: [SelfNode]}, controlPlane: {enabled: true}},
  fenceAgents: {credentials: "", parameters: null, nodes: null}}}}
`

// nodeRemediation renders the all-on profile with values on top and returns the helm output.
func nodeRemediation(t *testing.T, values string) []byte {
	t.Helper()
	return helmTemplate(t, nodeRemediationDir, "node-remediation-local-cluster", nodeRemediationFiles(t, values))
}

// TestNodeRemediationDefaults: one SelfNode check per role, workers excluding the control plane, with
// Red Hat's conditions and minHealthy, durations as Go prints them; snr installs, far doesn't.
func TestNodeRemediationDefaults(t *testing.T) {
	files := nodeRemediationFiles(t, nodeRemediationDefaults)
	objs := resolveTemplate(t, nodeRemediationDir, "node-remediation", files, "config-node-health-checks")
	if got := names(objs); !slices.Equal(got, []string{"NodeHealthCheck/nhc-control-plane", "NodeHealthCheck/nhc-workers"}) {
		t.Fatalf("objects %v, want nhc-control-plane and nhc-workers", got)
	}
	const tail = `
minHealthy: 51%
unhealthyConditions:
- {type: Ready, status: "False", duration: 5m0s}
- {type: Ready, status: Unknown, duration: 5m0s}
remediationTemplate:
  apiVersion: self-node-remediation.medik8s.io/v1alpha1
  kind: SelfNodeRemediationTemplate
  name: self-node-remediation-automatic-strategy-template
  namespace: openshift-workload-availability`
	workers := find(t, objs, "NodeHealthCheck", "nhc-workers")
	if workers.ComplianceType != "mustonlyhave" || workers.ObjectDefinition.GetNamespace() != "" {
		t.Errorf("nhc-workers %s in %q, want mustonlyhave and cluster-scoped", workers.ComplianceType, workers.ObjectDefinition.GetNamespace())
	}
	wantYAML(t, nested(workers, "spec"), `
selector:
  matchExpressions:
  - {key: node-role.kubernetes.io/worker, operator: Exists}
  - {key: node-role.kubernetes.io/control-plane, operator: DoesNotExist}`+tail)
	wantYAML(t, nested(find(t, objs, "NodeHealthCheck", "nhc-control-plane"), "spec"), `
selector:
  matchExpressions:
  - {key: node-role.kubernetes.io/control-plane, operator: Exists}`+tail)

	out := string(helmTemplate(t, nodeRemediationDir, "node-remediation-local-cluster", files))
	for name, want := range map[string]bool{
		"install-nhc": true, "install-snr": true, "install-far": false,
		"config-node-health-checks": true, "config-node-health-checks-removed": false, "config-fence-agents": false,
		"ready-node-health-checks": true,
	} {
		if got := strings.Contains(out, "name: "+name+"\n"); got != want {
			t.Errorf("%s rendered %t, want %t", name, got, want)
		}
	}
	if got := templateDependencies(t, []byte(out), "config-node-health-checks"); !slices.Equal(got, []string{"install-nhc-status", "install-snr-status"}) {
		t.Errorf("config-node-health-checks depends on %v, want the nhc and snr status checks", got)
	}
}

// TestNodeRemediationOperators: snr and far install only while an enabled check lists them, and a
// layer's enabled: false on an operator still wins.
func TestNodeRemediationOperators(t *testing.T) {
	for _, tt := range []struct {
		name, values string
		snr, far     bool
	}{
		{"fence agents only", `{checks: {workers: {remediation: [FenceAgents]}, controlPlane: {remediation: [FenceAgents]}}}`, false, true},
		{"disabled check ignored", `{checks: {workers: {remediation: [SelfNode]}, controlPlane: {enabled: false, remediation: [FenceAgents]}}}`, true, false},
		{"both", `{checks: {workers: {remediation: [SelfNode, FenceAgents]}}}`, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := string(nodeRemediation(t, "stack: {nodeRemediation: {config: "+tt.values+"}}\n"))
			for name, want := range map[string]bool{"install-snr": tt.snr, "install-far": tt.far, "config-fence-agents": tt.far} {
				if got := strings.Contains(out, "name: "+name+"\n"); got != want {
					t.Errorf("%s rendered %t, want %t", name, got, want)
				}
			}
		})
	}
	out := string(nodeRemediation(t, "stack: {nodeRemediation: {operatorPolicies: {snr: {enabled: false}}, config: {checks: {workers: {remediation: [FenceAgents]}}}}}\n"))
	if strings.Contains(out, "name: install-snr\n") {
		t.Error("install-snr rendered although a layer set enabled: false")
	}
}

// TestNodeRemediationEscalation: two remediations escalate in list order, each with
// escalationTimeout, and the check waits for the fence agent template.
func TestNodeRemediationEscalation(t *testing.T) {
	o := find(t, resolveTemplate(t, nodeRemediationDir, "node-remediation", nodeRemediationFiles(t, ""), "config-node-health-checks"), "NodeHealthCheck", "nhc-workers")
	if nested(o, "spec", "remediationTemplate") != nil {
		t.Error("remediationTemplate set beside escalatingRemediations, which the operator rejects")
	}
	wantYAML(t, nested(o, "spec", "escalatingRemediations"), `
- remediationTemplate:
    apiVersion: fence-agents-remediation.medik8s.io/v1alpha1
    kind: FenceAgentsRemediationTemplate
    name: node-remediation-fence-agents
    namespace: openshift-workload-availability
  order: 0
  timeout: 5m0s
- remediationTemplate:
    apiVersion: self-node-remediation.medik8s.io/v1alpha1
    kind: SelfNodeRemediationTemplate
    name: self-node-remediation-automatic-strategy-template
    namespace: openshift-workload-availability
  order: 1
  timeout: 5m0s`)
	out := nodeRemediation(t, "")
	if got := templateDependencies(t, out, "config-node-health-checks"); !slices.Equal(got, []string{"install-nhc-status", "install-snr-status", "config-fence-agents"}) {
		t.Errorf("config-node-health-checks depends on %v, want the status checks and config-fence-agents", got)
	}
}

// TestNodeRemediationDurations: durations and minHealthy as the operators store them.
func TestNodeRemediationDurations(t *testing.T) {
	files := nodeRemediationFiles(t, `stack: {nodeRemediation: {config: {checks: {
  workers: {minHealthy: 2, unhealthyDuration: 90s, remediation: [SelfNode, FenceAgents], escalationTimeout: 1h},
  controlPlane: {enabled: true, minHealthy: 100%, unhealthyDuration: 45s}}}}}
`)
	objs := resolveTemplate(t, nodeRemediationDir, "node-remediation", files, "config-node-health-checks")
	w := find(t, objs, "NodeHealthCheck", "nhc-workers")
	wantYAML(t, nested(w, "spec", "minHealthy"), "2")
	wantYAML(t, nested(w, "spec", "unhealthyConditions"), `
- {type: Ready, status: "False", duration: 1m30s}
- {type: Ready, status: Unknown, duration: 1m30s}`)
	for _, e := range nested(w, "spec", "escalatingRemediations").([]any) {
		if got := e.(map[string]any)["timeout"]; got != "1h0m0s" {
			t.Errorf("escalation timeout %v, want 1h0m0s", got)
		}
	}
	cp := find(t, objs, "NodeHealthCheck", "nhc-control-plane")
	if got := field(cp, "spec", "minHealthy"); got != "100%" {
		t.Errorf("minHealthy %q, want the string 100%%", got)
	}
	wantYAML(t, nested(cp, "spec", "unhealthyConditions"), `
- {type: Ready, status: "False", duration: 45s}
- {type: Ready, status: Unknown, duration: 45s}`)
}

// TestNodeRemediationFenceAgents: shared and per-node flags, nodes turned around into nodeparameters
// keyed by flag, every value a string, and the Secrets copied from the hub ahead of the template.
func TestNodeRemediationFenceAgents(t *testing.T) {
	files := nodeRemediationFiles(t, `policyNamespace: pstack
stack: {nodeRemediation: {config: {fenceAgents: {
  remediationStrategy: ResourceDeletion, retryCount: 3, retryInterval: 10s, timeout: 2m,
  nodes: {worker-1: {parameters: {--ip: 10.0.0.12}}, master-0: {parameters: {--ip: 10.0.0.10}, credentials: bmc-master-0}}}}}}
`)
	objs := resolveTemplate(t, nodeRemediationDir, "node-remediation", files, "config-fence-agents")
	want := []string{"Secret/node-remediation-fence-agents", "Secret/node-remediation-fence-agents-master-0", "Secret/node-remediation-fence-agents-worker-0", "FenceAgentsRemediationTemplate/node-remediation-fence-agents"}
	var got []string
	for _, o := range objs {
		got = append(got, o.ObjectDefinition.GetKind()+"/"+o.ObjectDefinition.GetName())
		if o.ComplianceType != "mustonlyhave" || o.ObjectDefinition.GetNamespace() != "openshift-workload-availability" {
			t.Errorf("%s/%s: %s in %q, want mustonlyhave in openshift-workload-availability", o.ObjectDefinition.GetKind(), o.ObjectDefinition.GetName(), o.ComplianceType, o.ObjectDefinition.GetNamespace())
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("objects in order %v, want %v: the Secrets apply before the template that names them", got, want)
	}
	// The hub Secrets don't exist in the fake hub, so the copy is checked as rendered.
	out := string(helmTemplate(t, nodeRemediationDir, "node-remediation", files))
	for name, hub := range map[string]string{
		"node-remediation-fence-agents":          "bmc-shared",
		"node-remediation-fence-agents-master-0": "bmc-master-0",
		"node-remediation-fence-agents-worker-0": "bmc-worker-0",
	} {
		if field(find(t, objs, "Secret", name), "type") != "Opaque" {
			t.Errorf("Secret %s is not Opaque", name)
		}
		want := "name: " + name + "\n                  namespace: openshift-workload-availability\n                type: Opaque\n                data: '{{hub copySecretData \"pstack\" \"" + hub + "\" hub}}'"
		if !strings.Contains(out, want) {
			t.Errorf("Secret %s not copied from hub Secret pstack/%s", name, hub)
		}
	}
	wantYAML(t, nested(find(t, objs, "FenceAgentsRemediationTemplate", "node-remediation-fence-agents"), "spec"), `
template:
  spec:
    agent: fence_redfish
    remediationStrategy: ResourceDeletion
    retrycount: 3
    retryinterval: 10s
    timeout: 2m0s
    sharedparameters: {--action: reboot, --ip: 10.0.0.1, --lanplus: ""}
    nodeparameters:
      --ip: {master-0: 10.0.0.10, worker-1: 10.0.0.12}
      --ipport: {worker-0: "6233", worker-1: "6234"}
    sharedSecretName: node-remediation-fence-agents
    nodeSecretNames:
      master-0: node-remediation-fence-agents-master-0
      worker-0: node-remediation-fence-agents-worker-0`)
}

// TestNodeRemediationNodeCredentialsOnly: without shared credentials, no shared Secret and no
// sharedSecretName, so the template names only Secrets it copies.
func TestNodeRemediationNodeCredentialsOnly(t *testing.T) {
	files := nodeRemediationFiles(t, `policyNamespace: pstack
stack: {nodeRemediation: {config: {fenceAgents: {credentials: "", parameters: null, nodes: {worker-1: {credentials: bmc-worker-1}}}}}}
`)
	objs := resolveTemplate(t, nodeRemediationDir, "node-remediation", files, "config-fence-agents")
	if got := names(objs); !slices.Equal(got, []string{"FenceAgentsRemediationTemplate/node-remediation-fence-agents", "Secret/node-remediation-fence-agents-worker-0", "Secret/node-remediation-fence-agents-worker-1"}) {
		t.Fatalf("objects %v, want the template and a Secret per node", got)
	}
	tpl := find(t, objs, "FenceAgentsRemediationTemplate", "node-remediation-fence-agents")
	for _, k := range []string{"sharedSecretName", "sharedparameters"} {
		if v := nested(tpl, "spec", "template", "spec", k); v != nil {
			t.Errorf("%s = %v, want it absent", k, v)
		}
	}
}

// TestNodeRemediationRemoved: a check set to enabled: false deletes its NodeHealthCheck by name and
// drops out of the ready gate.
func TestNodeRemediationRemoved(t *testing.T) {
	objs := resolveTemplate(t, nodeRemediationDir, "node-remediation", nodeRemediationFiles(t, ""), "config-node-health-checks-removed")
	if len(objs) != 1 {
		t.Fatalf("objects %v, want nhc-control-plane alone", names(objs))
	}
	o := find(t, objs, "NodeHealthCheck", "nhc-control-plane")
	if o.ComplianceType != "mustnothave" || nested(o, "spec") != nil {
		t.Errorf("%s with spec %v, want mustnothave by name", o.ComplianceType, nested(o, "spec"))
	}
	ready := resolveTemplate(t, nodeRemediationDir, "node-remediation", nodeRemediationFiles(t, ""), "ready-node-health-checks")
	if got := names(ready); !slices.Equal(got, []string{"NodeHealthCheck/nhc-workers"}) {
		t.Errorf("ready checks %v, want nhc-workers alone", got)
	}
}

// TestNodeRemediationReady: each enabled check must report Disabled False, which the operator
// flips while a custom MachineHealthCheck exists or the template is missing.
func TestNodeRemediationReady(t *testing.T) {
	objs := resolveTemplate(t, nodeRemediationDir, "node-remediation", nodeRemediationFiles(t, nodeRemediationDefaults), "ready-node-health-checks")
	if got := names(objs); !slices.Equal(got, []string{"NodeHealthCheck/nhc-control-plane", "NodeHealthCheck/nhc-workers"}) {
		t.Fatalf("objects %v, want both checks", got)
	}
	for _, o := range objs {
		wantYAML(t, nested(o, "status"), `conditions: [{type: Disabled, status: "False"}]`)
	}
	out := string(nodeRemediation(t, "stack: {nodeRemediation: {config: {checks: {workers: {enabled: false}, controlPlane: {enabled: false}}}}}\n"))
	for name, want := range map[string]bool{"ready-node-health-checks": false, "config-node-health-checks": false, "config-node-health-checks-removed": true} {
		if got := strings.Contains(out, "name: "+name+"\n"); got != want {
			t.Errorf("both checks off: %s rendered %t, want %t", name, got, want)
		}
	}
}

// TestNodeRemediationRejected: config the operators would reject, that puts a credential in Git, or
// that runs beside machine-health fails the render.
func TestNodeRemediationRejected(t *testing.T) {
	runner := render.New(testenv.Helm(t))
	if err := runner.EnsureDeps(t.Context(), nodeRemediationDir); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, values, want string }{
		{"machine-health on", `{machineHealth: {enabled: true}}`, "turn off stack.machineHealth"},
		{"unknown check", `{nodeRemediation: {config: {checks: {infra: {enabled: true}}}}}`, "checks.infra: only workers and controlPlane"},
		{"unknown check key", `{nodeRemediation: {config: {checks: {workers: {maxUnhealthy: 1}}}}}`, "checks.workers.maxUnhealthy: only enabled"},
		{"bad remediation", `{nodeRemediation: {config: {checks: {workers: {remediation: [MachineDeletion]}}}}}`, "MachineDeletion must be SelfNode or FenceAgents"},
		{"repeated remediation", `{nodeRemediation: {config: {checks: {workers: {remediation: [SelfNode, SelfNode]}}}}}`, "list each remediation once"},
		{"no remediation", `{nodeRemediation: {config: {checks: {workers: {remediation: []}}}}}`, "checks.workers.remediation: list SelfNode"},
		{"short escalation", `{nodeRemediation: {config: {checks: {workers: {escalationTimeout: 30s}}}}}`, "under the 60s Node Health Check minimum"},
		{"bad minHealthy", `{nodeRemediation: {config: {checks: {workers: {minHealthy: 101%}}}}}`, "minHealthy: 101% must be a node count or a percentage"},
		{"bad duration", `{nodeRemediation: {config: {checks: {workers: {unhealthyDuration: 300}}}}}`, "unhealthyDuration: 300 must be a duration"},
		{"password parameter", `{nodeRemediation: {config: {fenceAgents: {parameters: {--Password: x}}}}}`, "parameters.--Password: credentials never go in Git"},
		{"node password parameter", `{nodeRemediation: {config: {fenceAgents: {nodes: {worker-0: {parameters: {--passwd: x}}}}}}}`, "nodes.worker-0.parameters.--passwd: credentials never go in Git"},
		{"bad action", `{nodeRemediation: {config: {fenceAgents: {parameters: {--action: cycle}}}}}`, "--action: cycle must be reboot or 'off'"},
		{"bare off", `{nodeRemediation: {config: {fenceAgents: {parameters: {--action: off}}}}}`, "--action: false must be reboot or 'off', quoted"},
		{"not a flag", `{nodeRemediation: {config: {fenceAgents: {parameters: {ip: 10.0.0.1}}}}}`, `"ip" must be an agent flag`},
		{"missing credentials", `{nodeRemediation: {config: {fenceAgents: {credentials: "", nodes: null}}}}`, "fenceAgents.credentials: a check lists FenceAgents"},
		{"node without credentials", `{nodeRemediation: {config: {fenceAgents: {credentials: ""}}}}`, "nodes.worker-1.credentials: set it"},
		{"shared flags only", `{nodeRemediation: {config: {fenceAgents: {nodes: null}}}}`, "fenceAgents.nodes: Fence Agents Remediation requires per-node flags"},
		{"nodes without flags", `{nodeRemediation: {config: {fenceAgents: {nodes: {worker-0: {parameters: null}, worker-1: {parameters: null}}}}}}`, "fenceAgents.nodes: Fence Agents Remediation requires per-node flags"},
		{"bad agent", `{nodeRemediation: {config: {fenceAgents: {agent: ipmilan}}}}`, "agent: ipmilan must name a fence agent"},
		{"bad strategy", `{nodeRemediation: {config: {fenceAgents: {remediationStrategy: Automatic}}}}`, "Automatic must be OutOfServiceTaint or ResourceDeletion"},
		{"bad retry count", `{nodeRemediation: {config: {fenceAgents: {retryCount: "5"}}}}`, "retryCount: 5 must be a whole number"},
		{"unknown fence key", `{nodeRemediation: {config: {fenceAgents: {password: x}}}}`, "fenceAgents.password: only agent"},
		{"per-template config", `{nodeRemediation: {policies: {config: {templates: {fence-agents: {config: {fenceAgents: {agent: fence_ipmilan}}}}}}}}`, "set it in stack.nodeRemediation.config"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr := runner.Template(t.Context(), nodeRemediationDir, "node-remediation", nodeRemediationFiles(t, "stack: "+tt.values+"\n"), nil)
			if tr.Err == nil || !strings.Contains(string(tr.Stderr), tt.want) {
				t.Fatalf("err %v, stderr %s, want %q", tr.Err, tr.Stderr, tt.want)
			}
		})
	}
}
