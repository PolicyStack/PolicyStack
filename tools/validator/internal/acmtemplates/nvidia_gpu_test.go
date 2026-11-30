package acmtemplates

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/render"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
	"sigs.k8s.io/yaml"
)

var nvidiaGpuDir = filepath.Join(repoRoot, "stack/nvidia-gpu")

// noTimeSlicing clears the profile testdata/inputs.yaml sets.
const noTimeSlicing = "stack: {nvidiaGpu: {config: {timeSlicing: null, timeSlicingDefault: \"\"}}}\n"

// TestNvidiaGpuClusterPolicy: the curated keys set the MIG strategy and the device plugin config,
// and without time-slicing the device plugin reads no ConfigMap.
func TestNvidiaGpuClusterPolicy(t *testing.T) {
	for _, tt := range []struct{ name, body, wantMig, wantPlugin string }{
		{"defaults", noTimeSlicing, "single", `{name: "", default: ""}`},
		{"inputs", "", "single", `{name: device-plugin-config, default: shared}`},
		{"mixed without default", "stack: {nvidiaGpu: {config: {migStrategy: mixed, timeSlicingDefault: \"\"}}}\n", "mixed", `{name: device-plugin-config, default: ""}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := allOn
			if tt.body != "" {
				files = valuesFile(t, tt.body)
			}
			o := find(t, resolveTemplate(t, nvidiaGpuDir, "nvidia-gpu-local-cluster", files, "config-nvidia-gpu"), "ClusterPolicy", "gpu-cluster-policy")
			if o.ComplianceType != "musthave" {
				t.Errorf("complianceType %s, want musthave", o.ComplianceType)
			}
			if got := field(o, "spec", "mig", "strategy"); got != tt.wantMig {
				t.Errorf("mig.strategy %q, want %q", got, tt.wantMig)
			}
			wantYAML(t, nested(o, "spec", "devicePlugin", "config"), tt.wantPlugin)
			if got := nested(o, "spec", "operator", "use_ocp_driver_toolkit"); got != true {
				t.Errorf("use_ocp_driver_toolkit %v, want true", got)
			}
			if got := nested(o, "spec", "driver", "image"); got != nil {
				t.Errorf("driver.image %v, want the operator's digest", got)
			}
		})
	}
}

// TestNvidiaGpuDriverVersion: driverVersion sets all three driver image fields, as the operator
// requires, with NVIDIA's repository and image.
func TestNvidiaGpuDriverVersion(t *testing.T) {
	files := valuesFile(t, "stack: {nvidiaGpu: {config: {driverVersion: \"595.91.07\"}}}\n")
	o := find(t, resolveTemplate(t, nvidiaGpuDir, "nvidia-gpu-local-cluster", files, "config-nvidia-gpu"), "ClusterPolicy", "gpu-cluster-policy")
	for k, want := range map[string]string{"repository": "nvcr.io/nvidia", "image": "driver", "version": "595.91.07"} {
		if got := field(o, "spec", "driver", k); got != want {
			t.Errorf("driver.%s %q, want %q", k, got, want)
		}
	}
}

// TestNvidiaGpuDashboard: the vendored dashboard reaches the console ConfigMap byte for byte, its
// Grafana {{ }} legends untouched by ACM.
func TestNvidiaGpuDashboard(t *testing.T) {
	want, err := os.ReadFile(filepath.Join(nvidiaGpuDir, "files/dcgm-exporter-dashboard.json"))
	if err != nil {
		t.Fatal(err)
	}
	o := find(t, resolveTemplate(t, nvidiaGpuDir, "nvidia-gpu-local-cluster", allOn, "config-gpu-dashboard"), "ConfigMap", "nvidia-dcgm-exporter-dashboard")
	if o.ObjectDefinition.GetNamespace() != "openshift-config-managed" || o.ObjectDefinition.GetLabels()["console.openshift.io/dashboard"] != "true" {
		t.Errorf("namespace %q labels %v, want openshift-config-managed with console.openshift.io/dashboard", o.ObjectDefinition.GetNamespace(), o.ObjectDefinition.GetLabels())
	}
	if got := field(o, "data", "dcgm-exporter-dashboard.json"); got != string(want) || !strings.Contains(got, "{{gpu}}") {
		t.Errorf("dashboard differs from files/dcgm-exporter-dashboard.json (%d bytes, want %d)", len(got), len(want))
	}
}

// TestNvidiaGpuTimeSlicing: one ConfigMap key per profile, owned with mustonlyhave, and no template
// without a profile.
func TestNvidiaGpuTimeSlicing(t *testing.T) {
	files := valuesFile(t, "stack: {nvidiaGpu: {config: {timeSlicing: {tesla-t4: 4, A100.40gb: 2}}}}\n")
	o := find(t, resolveTemplate(t, nvidiaGpuDir, "nvidia-gpu-local-cluster", files, "config-gpu-time-slicing"), "ConfigMap", "device-plugin-config")
	if o.ComplianceType != "mustonlyhave" || o.ObjectDefinition.GetNamespace() != "nvidia-gpu-operator" {
		t.Errorf("%s in %q, want mustonlyhave in nvidia-gpu-operator", o.ComplianceType, o.ObjectDefinition.GetNamespace())
	}
	data := nested(o, "data").(map[string]any)
	if len(data) != 3 {
		t.Errorf("profiles %v, want shared, tesla-t4 and A100.40gb", data)
	}
	wantYAML(t, yamlOf(t, data["tesla-t4"].(string)), `
version: v1
sharing:
  timeSlicing:
    renameByDefault: false
    failRequestsGreaterThanOne: true
    resources: [{name: nvidia.com/gpu, replicas: 4}]`)

	if out := string(helmTemplate(t, nvidiaGpuDir, "nvidia-gpu-local-cluster", valuesFile(t, noTimeSlicing))); strings.Contains(out, "name: config-gpu-time-slicing") {
		t.Error("config-gpu-time-slicing rendered without a profile")
	}
}

// TestNvidiaGpuReady: the gate requires reason Reconciled, which NFDLabelsMissing and NoGPUNodes
// never reach although they set state ready.
func TestNvidiaGpuReady(t *testing.T) {
	o := find(t, resolveTemplate(t, nvidiaGpuDir, "nvidia-gpu-local-cluster", allOn, "ready-nvidia-gpu"), "ClusterPolicy", "gpu-cluster-policy")
	wantYAML(t, nested(o, "status"), `{state: ready, conditions: [{type: Ready, status: "True", reason: Reconciled}]}`)
}

// TestNvidiaGpuRejected: values the operator or device plugin would misread fail the render.
func TestNvidiaGpuRejected(t *testing.T) {
	runner := render.New(testenv.Helm(t))
	if err := runner.EnsureDeps(context.Background(), nvidiaGpuDir); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, config, want string }{
		{"mig strategy", `{migStrategy: Mixed}`, "must be single, mixed or none"},
		{"one replica", `{timeSlicing: {t4: 1}}`, "must be a whole number of 2 or more"},
		{"fraction", `{timeSlicing: {t4: 2.5}}`, "must be a whole number of 2 or more"},
		{"string replicas", `{timeSlicing: {t4: "4"}}`, "must be a whole number of 2 or more"},
		{"profile name", `{timeSlicing: {"tesla t4": 4}}`, "must be letters, digits"},
		{"unknown default", `{timeSlicingDefault: a100}`, "is not a timeSlicing profile"},
		{"driver tag", `{driverVersion: latest}`, "must be a quoted driver version"},
		{"per template", `{}, policies: {config: {templates: {nvidia-gpu: {config: {timeSlicing: {a: 4}}}}}}`, "set it in stack.nvidiaGpu.config"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := valuesFile(t, "stack: {nvidiaGpu: {config: "+tt.config+"}}\n")
			tr := runner.Template(context.Background(), nvidiaGpuDir, "nvidia-gpu-local-cluster", files, nil)
			if tr.Err == nil || !strings.Contains(string(tr.Stderr), tt.want) {
				t.Fatalf("want %q, got err %v: %s", tt.want, tr.Err, tr.Stderr)
			}
		})
	}
}

// yamlOf parses s, failing the test on invalid YAML.
func yamlOf(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := yaml.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}
