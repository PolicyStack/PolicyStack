package acmtemplates

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"testing"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

// selectedNS is the namespace Resolve gives an object a namespaceSelector places (objectContext).
const selectedNS = "selected"

var policyAddons = []string{"config-policy-controller", "governance-policy-framework"}

// managedClusterAddOn is a live ManagedClusterAddOn name in the selected cluster namespace.
func managedClusterAddOn(name string) string {
	return `{apiVersion: addon.open-cluster-management.io/v1alpha1, kind: ManagedClusterAddOn, metadata: {name: ` + name + `, namespace: ` + selectedNS + `}}`
}

// TestACMAddonTuningSelector: the template reaches every managed cluster's namespace on the hub,
// and no other.
func TestACMAddonTuningSelector(t *testing.T) {
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(helmTemplate(t, acmDir, acmRelease, allOn)), 4096)
	for {
		var p policy
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		for _, pt := range p.Spec.PolicyTemplates {
			var cp configPolicy
			if json.Unmarshal(pt.ObjectDefinition, &cp) == nil && cp.Metadata.Name == "addons-addon-tuning" {
				wantYAML(t, cp.Spec.NamespaceSelector, `
matchExpressions: [{key: open-cluster-management.io/cluster-name, operator: Exists}]
terminatingInclusion: Never`)
				return
			}
		}
	}
	t.Fatal("no ConfigurationPolicy addons-addon-tuning")
}

// shipped is the annotations the shipped defaults render.
const shipped = `{policy-evaluation-concurrency: "5", client-qps: "75", client-burst: "100"}`

// TestACMAddonTuning: each existing ManagedClusterAddOn gets the documented annotations and the
// AddOnDeploymentConfig reference; a missing one is skipped, never created.
func TestACMAddonTuning(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		live         []string
		want         map[string]string // annotations of each ManagedClusterAddOn kept, by name
	}{
		{"both present", "{}", []string{managedClusterAddOn(policyAddons[0]), managedClusterAddOn(policyAddons[1])},
			map[string]string{policyAddons[0]: shipped, policyAddons[1]: shipped}},
		{"none present", "{}", nil, nil},
		{"one present", "{}", []string{managedClusterAddOn(policyAddons[1])}, map[string]string{policyAddons[1]: shipped}},
		{"other namespace", "{}", []string{`{apiVersion: addon.open-cluster-management.io/v1alpha1, kind: ManagedClusterAddOn, metadata: {name: config-policy-controller, namespace: spoke2}}`}, nil},
		{"override", `{addons: {config-policy-controller: {evaluationConcurrency: 10, clientQPS: 200, clientBurst: 255}}}`,
			[]string{managedClusterAddOn(policyAddons[0])},
			map[string]string{policyAddons[0]: `{policy-evaluation-concurrency: "10", client-qps: "200", client-burst: "255"}`}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			objs := resolveTemplate(t, acmDir, acmRelease, valuesFile(t, "stack: {acm: {config: "+tt.config+"}}\n"), "addons-addon-tuning", tt.live...)
			var kept []string
			for _, o := range objs {
				if o.ObjectDefinition.GetKind() == "ManagedClusterAddOn" {
					kept = append(kept, o.ObjectDefinition.GetName())
				}
			}
			if want := slices.Sorted(maps.Keys(tt.want)); !slices.Equal(kept, want) {
				t.Fatalf("ManagedClusterAddOns %v, want %v", kept, want)
			}
			for _, name := range policyAddons {
				wantYAML(t, nested(find(t, objs, "AddOnDeploymentConfig", name), "metadata", "namespace"), "open-cluster-management")
			}
			for name, annotations := range tt.want {
				o := find(t, objs, "ManagedClusterAddOn", name)
				if o.ComplianceType != "musthave" || o.ObjectDefinition.GetNamespace() != "" {
					t.Errorf("%s: complianceType %q namespace %q, want musthave and none", name, o.ComplianceType, o.ObjectDefinition.GetNamespace())
				}
				wantYAML(t, o.ObjectDefinition.GetAnnotations(), annotations)
				wantYAML(t, nested(o, "spec"), `
configs:
- {group: addon.open-cluster-management.io, resource: addondeploymentconfigs, name: `+name+`, namespace: open-cluster-management}`)
			}
		})
	}
}
