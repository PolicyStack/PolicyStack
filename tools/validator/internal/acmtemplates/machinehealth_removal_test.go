package acmtemplates

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
)

var machineHealthDir = filepath.Join(repoRoot, "stack/machine-health")

// TestMachineHealthDisabledRoles: each MachineSet of an enabled role gets musthave on its
// MachineHealthCheck, and each of worker or infra set to enabled: false mustnothave on the same
// name, so turning the role off deletes the check. Storage ships off and never gets mustnothave,
// so default values delete nothing. A MachineSet of no known role is left alone.
func TestMachineHealthDisabledRoles(t *testing.T) {
	const ms = `apiVersion: machine.openshift.io/v1beta1
kind: MachineSet
metadata: {name: %s, namespace: openshift-machine-api}
spec:
  template:
    metadata: {labels: {machine.openshift.io/cluster-api-machine-role: %s}}
    spec: {metadata: {labels: %s}}`
	live := []string{
		fmt.Sprintf(ms, "c1-worker-a", "worker", "{}"),
		fmt.Sprintf(ms, "c1-infra-a", "infra", "{}"),
		fmt.Sprintf(ms, "c1-storage-a", "worker", `{cluster.ocs.openshift.io/openshift-storage: ""}`),
		fmt.Sprintf(ms, "c1-gpu-a", "gpu", "{}"),
	}
	for _, tt := range []struct {
		name, config string
		want         []string
	}{
		{"defaults", "{}", []string{"musthave c1-infra-a", "musthave c1-worker-a"}},
		{"all on", "{storage: {enabled: true}}", []string{"musthave c1-infra-a", "musthave c1-storage-a", "musthave c1-worker-a"}},
		{"worker off", "{worker: {enabled: false}}", []string{"musthave c1-infra-a", "mustnothave c1-worker-a"}},
		{"worker off storage on", "{worker: {enabled: false}, storage: {enabled: true}}", []string{"musthave c1-infra-a", "musthave c1-storage-a", "mustnothave c1-worker-a"}},
		{"all off", "{worker: {enabled: false}, infra: {enabled: false}}", []string{"mustnothave c1-infra-a", "mustnothave c1-worker-a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			objs := resolveTemplate(t, machineHealthDir, "machine-health", valuesFile(t, "stack: {machineHealth: {config: "+tt.config+"}}\n"), "config-checks", live...)
			var got []string
			for _, o := range objs {
				if o.ObjectDefinition.GetKind() != "MachineHealthCheck" || o.ObjectDefinition.GetNamespace() != "openshift-machine-api" {
					t.Errorf("unexpected %s %s/%s", o.ObjectDefinition.GetKind(), o.ObjectDefinition.GetNamespace(), o.ObjectDefinition.GetName())
				}
				if _, hasSpec := o.ObjectDefinition.Object["spec"]; hasSpec == (o.ComplianceType == "mustnothave") {
					t.Errorf("%s %s: spec present %v", o.ComplianceType, o.ObjectDefinition.GetName(), hasSpec)
				}
				got = append(got, o.ComplianceType+" "+o.ObjectDefinition.GetName())
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
