package acmtemplates

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/render"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

var virtualizationDir = filepath.Join(repoRoot, "stack/virtualization")

// TestVirtualizationDefaults: unchanged values render the HyperConverged the element always shipped,
// with no optional field and a plain name.
func TestVirtualizationDefaults(t *testing.T) {
	o := find(t, resolveTemplate(t, virtualizationDir, "virtualization", allOn, "config-hyperconverged"), "HyperConverged", "kubevirt-hyperconverged")
	if o.ComplianceType != "musthave" || o.ObjectDefinition.GetNamespace() != "openshift-cnv" {
		t.Errorf("%s in %q, want musthave in openshift-cnv", o.ComplianceType, o.ObjectDefinition.GetNamespace())
	}
	wantYAML(t, nested(o, "spec"), `
virtualMachineOptions: {disableFreePageReporting: false, disableSerialConsoleLog: true}
higherWorkloadDensity: {memoryOvercommitPercentage: 100}
liveMigrationConfig:
  allowAutoConverge: false
  allowPostCopy: false
  completionTimeoutPerGiB: 150
  parallelMigrationsPerCluster: 5
  parallelOutboundMigrationsPerNode: 2
  progressTimeout: 150
certConfig:
  ca: {duration: 48h0m0s, renewBefore: 24h0m0s}
  server: {duration: 24h0m0s, renewBefore: 12h0m0s}
applicationAwareConfig: {allowApplicationAwareClusterResourceQuota: false, vmiCalcConfigName: DedicatedVirtualResources}
featureGates:
  enableCommonBootImageImport: true
  downwardMetrics: false
  disableMDevConfiguration: false
  enableApplicationAwareQuota: false
  deployKubeSecondaryDNS: false
  alignCPUs: false
  deployVmConsoleProxy: false
  persistentReservation: false
  autoResourceLimits: false
workloadUpdateStrategy: {batchEvictionInterval: 1m0s, batchEvictionSize: 10, workloadUpdateMethods: [LiveMigrate]}
uninstallStrategy: BlockUninstallIfWorkloadsExist
resourceRequirements: {vmiCPUAllocationRatio: 10}`)
}

// allKeys sets every curated key away from its default.
const allKeys = `stack: {virtualization: {config: {
  liveMigration: {parallelMigrationsPerCluster: 3, parallelOutboundMigrationsPerNode: 1, completionTimeoutPerGiB: 800, progressTimeout: 300, allowPostCopy: true, bandwidthPerMigration: "2048Mi", network: "1234"},
  memoryOvercommitPercentage: 150,
  cpuAllocationRatio: 1,
  evictionStrategy: LiveMigrateIfPossible,
  workloadUpdate: {methods: [Evict, LiveMigrate], batchEvictionSize: 5, batchEvictionInterval: 30s},
  infra: {nodeSelector: {node-role.kubernetes.io/infra: ""}, tolerations: [{key: node-role.kubernetes.io/infra, operator: Exists, effect: NoSchedule}]},
  workloads: {nodeSelector: {virt: "true"}, tolerations: [{key: virt, operator: Equal, value: "true", effect: NoSchedule, tolerationSeconds: 300}]}}}}
`

// TestVirtualizationKeys: each curated key reaches its HyperConverged field with its type, and the
// fields no key covers stay as shipped.
func TestVirtualizationKeys(t *testing.T) {
	o := find(t, resolveTemplate(t, virtualizationDir, "virtualization", valuesFile(t, allKeys), "config-hyperconverged"), "HyperConverged", "kubevirt-hyperconverged")
	for _, tt := range []struct {
		path []string
		want string
	}{
		{[]string{"liveMigrationConfig"}, `{allowAutoConverge: false, allowPostCopy: true, bandwidthPerMigration: 2048Mi, completionTimeoutPerGiB: 800, network: "1234",
  parallelMigrationsPerCluster: 3, parallelOutboundMigrationsPerNode: 1, progressTimeout: 300}`},
		{[]string{"higherWorkloadDensity"}, `{memoryOvercommitPercentage: 150}`},
		{[]string{"resourceRequirements"}, `{vmiCPUAllocationRatio: 1}`},
		{[]string{"evictionStrategy"}, `LiveMigrateIfPossible`},
		{[]string{"workloadUpdateStrategy"}, `{batchEvictionInterval: 30s, batchEvictionSize: 5, workloadUpdateMethods: [Evict, LiveMigrate]}`},
		{[]string{"infra"}, `{nodePlacement: {nodeSelector: {node-role.kubernetes.io/infra: ""}, tolerations: [{key: node-role.kubernetes.io/infra, operator: Exists, effect: NoSchedule}]}}`},
		{[]string{"workloads"}, `{nodePlacement: {nodeSelector: {virt: "true"}, tolerations: [{key: virt, operator: Equal, value: "true", effect: NoSchedule, tolerationSeconds: 300}]}}`},
		{[]string{"uninstallStrategy"}, `BlockUninstallIfWorkloadsExist`},
	} {
		t.Run(strings.Join(tt.path, "."), func(t *testing.T) {
			wantYAML(t, nested(o, append([]string{"spec"}, tt.path...)...), tt.want)
		})
	}
	if got := nested(o, "spec", "liveMigrationConfig", "network"); got != "1234" {
		t.Errorf("network %#v, want the string 1234", got)
	}
}

// TestVirtualizationPlacementPartial: one field of a placement renders alone, and an empty placement
// renders no block.
func TestVirtualizationPlacementPartial(t *testing.T) {
	files := valuesFile(t, `stack: {virtualization: {config: {infra: {nodeSelector: {infra: "yes"}}, workloads: {nodeSelector: {}, tolerations: []}}}}`+"\n")
	o := find(t, resolveTemplate(t, virtualizationDir, "virtualization", files, "config-hyperconverged"), "HyperConverged", "kubevirt-hyperconverged")
	wantYAML(t, nested(o, "spec", "infra"), `{nodePlacement: {nodeSelector: {infra: "yes"}}}`)
	if got := nested(o, "spec", "workloads"); got != nil {
		t.Errorf("workloads %v, want none", got)
	}
}

// hyperConverged is the live HyperConverged, with placement as its spec.workloads.nodePlacement
// (none when empty).
func hyperConverged(placement string) string {
	spec := "{}"
	if placement != "" {
		spec = "{workloads: {nodePlacement: " + placement + "}}"
	}
	return "{apiVersion: hco.kubevirt.io/v1beta1, kind: HyperConverged, metadata: {name: kubevirt-hyperconverged, namespace: openshift-cnv}, spec: " + spec + "}"
}

// vmi is a running VirtualMachineInstance.
func vmi(name string) string {
	return fmt.Sprintf("{apiVersion: kubevirt.io/v1, kind: VirtualMachineInstance, metadata: {name: %s, namespace: vms}}", name)
}

// TestVirtualizationWorkloadsGuard: with config.workloads set, the template applies unless a
// VirtualMachineInstance runs and the live placement differs from Git; then it fails and applies
// nothing.
func TestVirtualizationWorkloadsGuard(t *testing.T) {
	const git = `{nodeSelector: {virt: "true"}, tolerations: [{key: virt, operator: Equal, value: "true", effect: NoSchedule, tolerationSeconds: 300}]}`
	// The same placement as the API server returns it: other key order, integer seconds.
	const same = `{tolerations: [{tolerationSeconds: 300, effect: NoSchedule, value: "true", operator: Equal, key: virt}], nodeSelector: {virt: "true"}}`
	rendered := helmTemplate(t, virtualizationDir, "virtualization", valuesFile(t, "stack: {virtualization: {config: {workloads: "+git+"}}}\n"))
	for _, tt := range []struct {
		name    string
		live    []string
		wantErr string // empty: applies
	}{
		{"first apply", []string{vmi("a")}, ""},
		{"no VMIs, new placement", []string{hyperConverged("")}, ""},
		{"no VMIs, other placement", []string{hyperConverged(`{nodeSelector: {virt: "old"}}`)}, ""},
		{"VMIs, same placement", []string{hyperConverged(same), vmi("a")}, ""},
		{"VMIs, new placement", []string{hyperConverged(""), vmi("a"), vmi("b")}, "2 VirtualMachineInstances run and the live workloads placement null differs"},
		{"VMIs, other placement", []string{hyperConverged(`{nodeSelector: {virt: "true"}}`), vmi("a")}, `1 VirtualMachineInstances run and the live workloads placement {"nodeSelector":{"virt":"true"}} differs`},
		{"VMIs, extra live toleration", []string{hyperConverged(`{nodeSelector: {virt: "true"}, tolerations: [{key: virt, operator: Equal, value: "true", effect: NoSchedule, tolerationSeconds: 300}, {key: gpu, operator: Exists}]}`), vmi("a")}, "Red Hat supports changing it only while no virtual machines exist"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			objs, failures, err := Resolve(rendered, "local-cluster", liveObjects(t, tt.live...)...)
			if err != nil {
				t.Fatal(err)
			}
			var got string
			for _, f := range failures {
				if f.ConfigPolicy == "config-hyperconverged" {
					got = f.Err
				}
			}
			var applied []Object
			for _, o := range objs {
				if o.ConfigPolicy == "config-hyperconverged" {
					applied = append(applied, o)
				}
			}
			if tt.wantErr != "" {
				if !strings.Contains(got, tt.wantErr) || len(applied) != 0 {
					t.Fatalf("error %q and %d objects applied, want an error containing %q and nothing applied", got, len(applied), tt.wantErr)
				}
				return
			}
			if got != "" || len(applied) != 1 || applied[0].Missing {
				t.Fatalf("error %q and objects %+v, want one HyperConverged applied", got, applied)
			}
			var hco struct {
				Metadata struct{ Name string }
				Spec     struct{ Workloads json.RawMessage }
			}
			if err := json.Unmarshal(applied[0].Definition, &hco); err != nil {
				t.Fatal(err)
			}
			if hco.Metadata.Name != "kubevirt-hyperconverged" {
				t.Errorf("name %q, want kubevirt-hyperconverged", hco.Metadata.Name)
			}
			wantYAML(t, yamlOf(t, string(hco.Spec.Workloads)), "{nodePlacement: "+git+"}")
		})
	}
}

// TestVirtualizationRejected: values the HyperConverged CRD or webhook would reject, or that
// musthave could not apply, fail the render.
func TestVirtualizationRejected(t *testing.T) {
	runner := render.New(testenv.Helm(t))
	if err := runner.EnsureDeps(context.Background(), virtualizationDir); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, config, want string }{
		{"parallel zero", `{liveMigration: {parallelMigrationsPerCluster: 0}}`, "config.liveMigration.parallelMigrationsPerCluster: 0 must be a whole number of 1 or more"},
		{"per node fraction", `{liveMigration: {parallelOutboundMigrationsPerNode: 1.5}}`, "parallelOutboundMigrationsPerNode: 1.5 must be a whole number"},
		{"timeout string", `{liveMigration: {completionTimeoutPerGiB: "800"}}`, "completionTimeoutPerGiB: 800 must be a whole number"},
		{"progress null", `{liveMigration: {progressTimeout: null}}`, "progressTimeout: <nil> must be a whole number"},
		{"post-copy string", `{liveMigration: {allowPostCopy: "true"}}`, "allowPostCopy: true must be true or false"},
		{"bandwidth number", `{liveMigration: {bandwidthPerMigration: 2048}}`, "bandwidthPerMigration: 2048 must be a quoted quantity"},
		{"bandwidth unit", `{liveMigration: {bandwidthPerMigration: "2 GB"}}`, "must be a quoted quantity"},
		{"network name", `{liveMigration: {network: "openshift-cnv/migration"}}`, "must be the name of a NetworkAttachmentDefinition in openshift-cnv"},
		{"auto-converge", `{liveMigration: {allowAutoConverge: true}}`, "config.liveMigration.allowAutoConverge: only parallelMigrationsPerCluster"},
		{"undercommit floor", `{memoryOvercommitPercentage: 5}`, "memoryOvercommitPercentage: 5 must be a whole number of 10 or more"},
		{"ratio zero", `{cpuAllocationRatio: 0}`, "cpuAllocationRatio: 0 must be a whole number of 1 or more"},
		{"eviction External", `{evictionStrategy: External}`, "evictionStrategy: External must be None, LiveMigrate or LiveMigrateIfPossible"},
		{"eviction case", `{evictionStrategy: livemigrate}`, "must be None, LiveMigrate or LiveMigrateIfPossible"},
		{"methods empty", `{workloadUpdate: {methods: []}}`, "workloadUpdate.methods: [] must list LiveMigrate, Evict or both"},
		{"methods string", `{workloadUpdate: {methods: Evict}}`, "must list LiveMigrate, Evict or both"},
		{"method unknown", `{workloadUpdate: {methods: [Restart]}}`, "methods: Restart must be LiveMigrate or Evict"},
		{"method repeated", `{workloadUpdate: {methods: [Evict, Evict]}}`, "must not repeat a method"},
		{"batch zero", `{workloadUpdate: {batchEvictionSize: 0}}`, "batchEvictionSize: 0 must be a whole number of 1 or more"},
		{"interval number", `{workloadUpdate: {batchEvictionInterval: 60}}`, "batchEvictionInterval: 60 must be a duration"},
		{"interval unit", `{workloadUpdate: {batchEvictionInterval: 1min}}`, "must be a duration"},
		{"update key", `{workloadUpdate: {workloadUpdateMethods: [Evict]}}`, "config.workloadUpdate.workloadUpdateMethods: only methods"},
		{"infra affinity", `{infra: {affinity: {}}}`, "config.infra.affinity: only nodeSelector, tolerations are read"},
		{"selector bool", `{workloads: {nodeSelector: {virt: true}}}`, "config.workloads.nodeSelector.virt: true must be a quoted string"},
		{"selector list", `{infra: {nodeSelector: [a]}}`, "config.infra.nodeSelector: must be a map of node labels"},
		{"tolerations map", `{workloads: {tolerations: {key: virt}}}`, "config.workloads.tolerations: must be a list of tolerations"},
		{"toleration string", `{infra: {tolerations: [virt]}}`, "config.infra.tolerations: virt must be a toleration map"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := valuesFile(t, "stack: {virtualization: {config: "+tt.config+"}}\n")
			tr := runner.Template(context.Background(), virtualizationDir, "virtualization", files, nil)
			if tr.Err == nil || !strings.Contains(string(tr.Stderr), tt.want) {
				t.Fatalf("want %q, got err %v: %s", tt.want, tr.Err, tr.Stderr)
			}
		})
	}
}
