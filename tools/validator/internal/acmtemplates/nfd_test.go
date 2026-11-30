package acmtemplates

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/render"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
	"sigs.k8s.io/yaml"
)

var nfdDir = filepath.Join(repoRoot, "stack/nfd")

// TestNFDWorkerConfig: the curated keys reach nfd-worker's PCI source and the instance.
func TestNFDWorkerConfig(t *testing.T) {
	files := valuesFile(t, `stack: {nfd: {config: {enableTaints: true, pciDeviceClasses: ["02", "03", "0200", "0207", "12"], pciLabelFields: [class, vendor]}}}`+"\n")
	o := find(t, resolveTemplate(t, nfdDir, "nfd", files, "install-nfd-instance"), "NodeFeatureDiscovery", "nfd-instance")
	if got := nested(o, "spec", "enableTaints"); got != true {
		t.Errorf("enableTaints %v, want true", got)
	}
	var config struct {
		Sources struct {
			PCI struct {
				DeviceClassWhitelist []string `json:"deviceClassWhitelist"`
				DeviceLabelFields    []string `json:"deviceLabelFields"`
			} `json:"pci"`
		} `json:"sources"`
	}
	if err := yaml.Unmarshal([]byte(field(o, "spec", "workerConfig", "configData")), &config); err != nil {
		t.Fatal(err)
	}
	if pci := config.Sources.PCI; !slices.Equal(pci.DeviceClassWhitelist, []string{"02", "03", "0200", "0207", "12"}) ||
		!slices.Equal(pci.DeviceLabelFields, []string{"class", "vendor"}) {
		t.Errorf("pci %+v, want the configured classes and fields", pci)
	}
}

// TestNFDRules: each enabled entry is one NodeFeatureRule holding one rule named after it, owned with
// mustonlyhave; each enabled: false entry is deleted.
func TestNFDRules(t *testing.T) {
	// testdata/inputs.yaml sets gpu-nodes and a disabled retired.
	rules := resolveTemplate(t, nfdDir, "nfd", allOn, "rules-nfd")
	if len(rules) != 1 {
		t.Fatalf("%d NodeFeatureRules, want 1: %+v", len(rules), rules)
	}
	o := find(t, rules, "NodeFeatureRule", "gpu-nodes")
	if o.ComplianceType != "mustonlyhave" || o.ObjectDefinition.GetAPIVersion() != "nfd.k8s-sigs.io/v1alpha1" || o.ObjectDefinition.GetNamespace() != "openshift-nfd" {
		t.Errorf("%s %s in %q, want mustonlyhave nfd.k8s-sigs.io/v1alpha1 in openshift-nfd", o.ComplianceType, o.ObjectDefinition.GetAPIVersion(), o.ObjectDefinition.GetNamespace())
	}
	wantYAML(t, nested(o, "spec", "rules"), `
- name: gpu-nodes
  labels: {gpu.example.com/nvidia: "true"}
  matchFeatures:
    - feature: pci.device
      matchExpressions: {vendor: {op: In, value: ["10de"]}}`)

	removed := resolveTemplate(t, nfdDir, "nfd", allOn, "rules-nfd-removed")
	if len(removed) != 1 || removed[0].ComplianceType != "mustnothave" || removed[0].ObjectDefinition.GetName() != "retired" {
		t.Errorf("removed %+v, want mustnothave retired", removed)
	}
}

// TestNFDRulesNotTemplated: labelsTemplate is NFD's Go template, reaching the NodeFeatureRule as
// written rather than evaluated by ACM.
func TestNFDRulesNotTemplated(t *testing.T) {
	const tmpl = "{{ range .pci.device }}vendor-{{ .vendor }}=present\n{{ end }}"
	files := valuesFile(t, "stack: {nfd: {config: {rules: {by-vendor: {labelsTemplate: \""+strings.ReplaceAll(tmpl, "\n", `\n`)+"\", matchFeatures: [{feature: pci.device}]}}}}}\n")
	o := find(t, resolveTemplate(t, nfdDir, "nfd", files, "rules-nfd"), "NodeFeatureRule", "by-vendor")
	if got := nested(o, "spec", "rules").([]any)[0].(map[string]any)["labelsTemplate"]; got != tmpl {
		t.Errorf("labelsTemplate %q, want %q", got, tmpl)
	}
}

// TestNFDRulesGated: Policy rules and each of its templates render only when they have an object.
func TestNFDRulesGated(t *testing.T) {
	for _, tt := range []struct {
		name, nfd string
		want      []string
	}{
		{"none", "{config: {rules: null}}", nil},
		{"enabled only", "{config: {rules: {retired: {enabled: true, labels: {a: b}}}}}", []string{"rules-nfd"}},
		{"disabled only", "{config: {rules: {gpu-nodes: {enabled: false}}}}", []string{"rules-nfd-removed"}},
		{"both", "{}", []string{"rules-nfd", "rules-nfd-removed"}},
		// The gate reads the config the converter reads, a template's own included.
		{"template config", "{config: {rules: null}, policies: {rules: {templates: {nfd: {config: {rules: {t: {labels: {a: b}}}}}}}}}", []string{"rules-nfd"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := string(helmTemplate(t, nfdDir, "nfd-local-cluster", valuesFile(t, "stack: {nfd: "+tt.nfd+"}\n")))
			if got := strings.Contains(out, "name: rules-nfd-local-cluster\n"); got != (tt.want != nil) {
				t.Errorf("Policy rules rendered %v, want %v", got, tt.want != nil)
			}
			for _, name := range []string{"rules-nfd", "rules-nfd-removed"} {
				if got := strings.Contains(out, "name: "+name+"\n"); got != slices.Contains(tt.want, name) {
					t.Errorf("%s rendered %v, want %v", name, got, !got)
				}
			}
		})
	}
}

// TestNFDReady: the gate is the instance's Available condition, observed only.
func TestNFDReady(t *testing.T) {
	o := find(t, resolveTemplate(t, nfdDir, "nfd", allOn, "ready-nfd"), "NodeFeatureDiscovery", "nfd-instance")
	wantYAML(t, nested(o, "status"), `{conditions: [{type: Available, status: "True"}]}`)
}

// TestNFDRejected: values nfd-worker or the API server would misread fail the render.
func TestNFDRejected(t *testing.T) {
	runner := render.New(testenv.Helm(t))
	if err := runner.EnsureDeps(context.Background(), nfdDir); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, config, want string }{
		{"class unquoted", `{pciDeviceClasses: [0200]}`, "must be a quoted class"},
		{"class three digits", `{pciDeviceClasses: ["030"]}`, "must be a quoted class"},
		{"class uppercase", `{pciDeviceClasses: ["0B40"]}`, "must be a quoted class"},
		{"label field", `{pciLabelFields: [vendor, model]}`, "must be class, vendor, device"},
		{"rule name", `{rules: {GPU_nodes: {labels: {a: "b"}}}}`, "must be a lowercase Kubernetes object name"},
		{"rule list", `{rules: {gpu: [{labels: {a: "b"}}]}}`, "must be a map of rule fields"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := valuesFile(t, "stack: {nfd: {config: "+tt.config+"}}\n")
			tr := runner.Template(context.Background(), nfdDir, "nfd", files, nil)
			if tr.Err == nil || !strings.Contains(string(tr.Stderr), tt.want) {
				t.Fatalf("want %q, got err %v: %s", tt.want, tr.Err, tr.Stderr)
			}
		})
	}
}
