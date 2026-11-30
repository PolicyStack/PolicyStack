package acmtemplates

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/render"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

var (
	kueueDir = filepath.Join(repoRoot, "stack/kueue")
	lwsDir   = filepath.Join(repoRoot, "stack/lws")
)

// noKueueQueues clears the flavors, queues and namespaces testdata/inputs.yaml sets.
const noKueueQueues = "stack: {kueue: {config: {resourceFlavors: null, clusterQueues: null, namespaces: null}}}\n"

// TestKueueInstance: the singleton cluster, owned with mustonlyhave, with the frameworks from config
// and the CRD's log level defaults.
func TestKueueInstance(t *testing.T) {
	o := find(t, resolveTemplate(t, kueueDir, "kueue-local-cluster", allOn, "config-kueue-instance"), "Kueue", "cluster")
	if o.ComplianceType != "mustonlyhave" || o.ObjectDefinition.GetNamespace() != "" {
		t.Errorf("%s in %q, want mustonlyhave and cluster-scoped", o.ComplianceType, o.ObjectDefinition.GetNamespace())
	}
	wantYAML(t, nested(o, "spec"), `
managementState: Managed
logLevel: Normal
operatorLogLevel: Normal
config:
  integrations:
    frameworks: [BatchJob, Pod, Deployment, StatefulSet, RayJob, RayCluster, PyTorchJob, TrainJob, SparkApplication]`)
}

// TestKueueReady: Available alone is replica-based, so the gate also needs Degraded False and
// CertManagerAvailable True.
func TestKueueReady(t *testing.T) {
	o := find(t, resolveTemplate(t, kueueDir, "kueue-local-cluster", allOn, "ready-kueue"), "Kueue", "cluster")
	wantYAML(t, nested(o, "status", "conditions"), `
- {type: Available, status: "True"}
- {type: Degraded, status: "False"}
- {type: CertManagerAvailable, status: "True"}`)
}

// TestKueueQueues: flavors and queues with every CRD default written, flavors that quota the same
// resources sharing a group in list order, and LocalQueue default only where clusterQueue is set.
func TestKueueQueues(t *testing.T) {
	files := valuesFile(t, `stack: {kueue: {config: {
  resourceFlavors: {spot: {}, on-demand: {}},
  clusterQueues: {mixed: {flavors: [
    {name: spot, quota: {memory: 64Gi, cpu: 16}},
    {name: gpu-a100, quota: {nvidia.com/gpu: 4}},
    {name: on-demand, quota: {cpu: 8, memory: 32Gi}}]}}}}}
`)
	objs := resolveTemplate(t, kueueDir, "kueue-local-cluster", files, "queues-kueue-queues")
	want := []string{"ClusterQueue/mixed", "ClusterQueue/team-a", "ResourceFlavor/default-flavor", "ResourceFlavor/gpu-a100", "ResourceFlavor/on-demand", "ResourceFlavor/spot"}
	if got := names(objs); !slices.Equal(got, want) {
		t.Fatalf("objects %v, want %v", got, want)
	}
	for _, o := range objs {
		if o.ComplianceType != "mustonlyhave" || o.ObjectDefinition.GetAPIVersion() != "kueue.x-k8s.io/v1beta2" {
			t.Errorf("%s: %s %s, want mustonlyhave kueue.x-k8s.io/v1beta2", o.ObjectDefinition.GetName(), o.ComplianceType, o.ObjectDefinition.GetAPIVersion())
		}
	}
	wantYAML(t, nested(find(t, objs, "ResourceFlavor", "default-flavor"), "spec"), "{}")
	wantYAML(t, nested(find(t, objs, "ResourceFlavor", "gpu-a100"), "spec"), `
nodeLabels: {nvidia.com/gpu.product: NVIDIA-A100-SXM4-80GB}
tolerations: [{key: nvidia.com/gpu, operator: Exists, effect: NoSchedule}]`)
	wantYAML(t, nested(find(t, objs, "ClusterQueue", "mixed"), "spec"), `
namespaceSelector: {matchLabels: {kueue.openshift.io/managed: "true"}}
queueingStrategy: BestEffortFIFO
stopPolicy: None
flavorFungibility: {whenCanBorrow: MayStopSearch, whenCanPreempt: TryNextFlavor}
preemption: {borrowWithinCohort: {policy: Never}, reclaimWithinCohort: Never, withinClusterQueue: Never}
resourceGroups:
- coveredResources: [cpu, memory]
  flavors:
  - {name: spot, resources: [{name: cpu, nominalQuota: 16}, {name: memory, nominalQuota: 64Gi}]}
  - {name: on-demand, resources: [{name: cpu, nominalQuota: 8}, {name: memory, nominalQuota: 32Gi}]}
- coveredResources: [nvidia.com/gpu]
  flavors:
  - {name: gpu-a100, resources: [{name: nvidia.com/gpu, nominalQuota: 4}]}`)

	lq := find(t, resolveTemplate(t, kueueDir, "kueue-local-cluster", allOn, "queues-kueue-local-queues"), "LocalQueue", "default")
	if lq.ObjectDefinition.GetNamespace() != "team-a" || lq.ComplianceType != "mustonlyhave" {
		t.Errorf("LocalQueue in %q %s, want team-a mustonlyhave", lq.ObjectDefinition.GetNamespace(), lq.ComplianceType)
	}
	wantYAML(t, nested(lq, "spec"), "{clusterQueue: team-a, stopPolicy: None}")
	if got := templateDependencies(t, helmTemplate(t, kueueDir, "kueue-local-cluster", allOn), "queues-kueue-local-queues"); !slices.Contains(got, "queues-kueue-namespaces") {
		t.Errorf("queues-kueue-local-queues depends on %v, want queues-kueue-namespaces", got)
	}
}

// TestKueueNamespaces: enabled entries label (and create) the namespace; a disabled entry labels
// both keys false on a live namespace and is skipped once the namespace is gone.
func TestKueueNamespaces(t *testing.T) {
	const legacy = "apiVersion: v1\nkind: Namespace\nmetadata: {name: legacy}\n"
	objs := resolveTemplate(t, kueueDir, "kueue-local-cluster", allOn, "queues-kueue-namespaces", legacy)
	if got, want := names(objs), []string{"Namespace/legacy", "Namespace/notebooks", "Namespace/team-a"}; !slices.Equal(got, want) {
		t.Fatalf("objects %v, want %v", got, want)
	}
	for _, o := range objs {
		if o.ComplianceType != "musthave" {
			t.Errorf("%s complianceType %s, want musthave", o.ObjectDefinition.GetName(), o.ComplianceType)
		}
	}
	wantYAML(t, nested(find(t, objs, "Namespace", "team-a"), "metadata", "labels"), `{kueue.openshift.io/managed: "true"}`)
	wantYAML(t, nested(find(t, objs, "Namespace", "legacy"), "metadata", "labels"), `{kueue.openshift.io/managed: "false", kueue-managed: "false"}`)

	if got := names(resolveTemplate(t, kueueDir, "kueue-local-cluster", allOn, "queues-kueue-namespaces")); slices.Contains(got, "Namespace/legacy") {
		t.Errorf("%v: a disabled entry recreated its deleted namespace", got)
	}
}

// TestKueueRemoved: each enabled: false entry deletes its own object, LocalQueue default for a namespace.
func TestKueueRemoved(t *testing.T) {
	objs := resolveTemplate(t, kueueDir, "kueue-local-cluster", allOn, "queues-kueue-removed")
	if got, want := names(objs), []string{"ClusterQueue/old", "LocalQueue/default", "ResourceFlavor/retired"}; !slices.Equal(got, want) {
		t.Fatalf("objects %v, want %v", got, want)
	}
	if lq := find(t, objs, "LocalQueue", "default"); lq.ObjectDefinition.GetNamespace() != "legacy" || lq.ComplianceType != "mustnothave" {
		t.Errorf("LocalQueue in %q %s, want legacy mustnothave", lq.ObjectDefinition.GetNamespace(), lq.ComplianceType)
	}
}

// TestKueueQueuesOff: without flavors, queues or namespaces Policy queues doesn't render, and each
// template renders only when it has an object.
func TestKueueQueuesOff(t *testing.T) {
	if out := string(helmTemplate(t, kueueDir, "kueue-local-cluster", valuesFile(t, noKueueQueues))); strings.Contains(out, "name: queues-kueue-local-cluster") {
		t.Error("Policy queues rendered with empty maps")
	}
	files := append(valuesFile(t, noKueueQueues), valuesFile(t, "stack: {kueue: {config: {namespaces: {ml: {}}}}}\n")[len(allOn)])
	out := string(helmTemplate(t, kueueDir, "kueue-local-cluster", files))
	for name, want := range map[string]bool{"queues-kueue-namespaces": true, "queues-kueue-queues": false, "queues-kueue-local-queues": false, "queues-kueue-removed": false} {
		if got := strings.Contains(out, "name: "+name+"\n"); got != want {
			t.Errorf("%s rendered %v, want %v", name, got, want)
		}
	}
}

// TestKueueRejected: config Kueue would reject, or that names a missing flavor or queue, fails the render.
func TestKueueRejected(t *testing.T) {
	runner := render.New(testenv.Helm(t))
	if err := runner.EnsureDeps(context.Background(), kueueDir); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, config, want string }{
		{"no frameworks", `{frameworks: []}`, "list at least one workload kind"},
		{"unknown framework", `{frameworks: [Job]}`, "Job is not one of"},
		{"framework twice", `{frameworks: [Pod, Pod]}`, "list each kind once"},
		{"flavor key", `{resourceFlavors: {x: {nodeTaints: []}}}`, "only nodeLabels, tolerations and enabled"},
		{"queue name", `{clusterQueues: {Team: {flavors: [{name: default-flavor, quota: {cpu: 1}}]}}}`, "must be a lowercase Kubernetes object name"},
		{"no flavors", `{clusterQueues: {q: {}}}`, "list at least one {name, quota}"},
		{"unknown flavor", `{clusterQueues: {q: {flavors: [{name: nope, quota: {cpu: 1}}]}}}`, "nope is not an enabled resourceFlavors key"},
		{"disabled flavor", `{clusterQueues: {q: {flavors: [{name: retired, quota: {cpu: 1}}]}}}`, "retired is not an enabled resourceFlavors key"},
		{"flavor twice", `{clusterQueues: {q: {flavors: [{name: default-flavor, quota: {cpu: 1}}, {name: default-flavor, quota: {cpu: 2}}]}}}`, "listed twice"},
		{"no quota", `{clusterQueues: {q: {flavors: [{name: default-flavor}]}}}`, "needs a quota"},
		{"overlapping groups", `{clusterQueues: {q: {flavors: [{name: default-flavor, quota: {cpu: 1}}, {name: gpu-a100, quota: {cpu: 1, nvidia.com/gpu: 1}}]}}}`, "Kueue needs flavors that share a resource to quota the same resources"},
		{"unknown queue", `{namespaces: {ml: {clusterQueue: nope}}}`, "nope is not an enabled clusterQueues key"},
		{"namespace key", `{namespaces: {ml: {localQueue: x}}}`, "only clusterQueue and enabled"},
		{"per template", `{}, policies: {queues: {templates: {kueue-queues: {config: {clusterQueues: {}}}}}}`, "set it in stack.kueue.config"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := valuesFile(t, "stack: {kueue: {config: "+tt.config+"}}\n")
			tr := runner.Template(context.Background(), kueueDir, "kueue-local-cluster", files, nil)
			if tr.Err == nil || !strings.Contains(string(tr.Stderr), tt.want) {
				t.Fatalf("want %q, got err %v: %s", tt.want, tr.Err, tr.Stderr)
			}
		})
	}
}

// TestLWS: the console's default LeaderWorkerSetOperator, and a ready gate on the controller
// Deployment, since operator 1.0 sets Available before the Deployment has replicas.
func TestLWS(t *testing.T) {
	o := find(t, resolveTemplate(t, lwsDir, "lws-local-cluster", allOn, "config-lws-instance"), "LeaderWorkerSetOperator", "cluster")
	if o.ComplianceType != "musthave" {
		t.Errorf("complianceType %s, want musthave", o.ComplianceType)
	}
	wantYAML(t, nested(o, "spec"), "{managementState: Managed, logLevel: Normal, operatorLogLevel: Normal}")

	ready := resolveTemplate(t, lwsDir, "lws-local-cluster", allOn, "ready-lws")
	d := find(t, ready, "Deployment", "lws-controller-manager")
	if d.ObjectDefinition.GetNamespace() != "openshift-lws-operator" {
		t.Errorf("Deployment in %q, want openshift-lws-operator", d.ObjectDefinition.GetNamespace())
	}
	wantYAML(t, nested(d, "status", "conditions"), `[{type: Available, status: "True"}]`)
	wantYAML(t, nested(find(t, ready, "LeaderWorkerSetOperator", "cluster"), "status", "conditions"), `[{type: TargetConfigControllerDegraded, status: "False"}]`)
}
