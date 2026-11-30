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

var rhoaiDir = filepath.Join(repoRoot, "stack/rhoai")

// noRhoaiKueue turns off the kueue integration and profiles testdata/inputs.yaml sets.
const noRhoaiKueue = "stack: {rhoai: {config: {kueue: false, defaultHardwareProfile: true, hardwareProfiles: null}}}\n"

const (
	liveDashboardConfig = "apiVersion: opendatahub.io/v1alpha\nkind: OdhDashboardConfig\nmetadata: {name: odh-dashboard-config, namespace: redhat-ods-applications}\n"
	liveDefaultProfile  = "apiVersion: infrastructure.opendatahub.io/v1\nkind: HardwareProfile\nmetadata: {name: default-profile, namespace: redhat-ods-applications}\n"
)

// TestRhoaiDataScienceCluster: listed components are Managed and every other v2 component Removed;
// kueue is Unmanaged only with config.kueue, never Managed.
func TestRhoaiDataScienceCluster(t *testing.T) {
	for _, tt := range []struct {
		name, body, kueue string
		managed           []string
	}{
		{"defaults", noRhoaiKueue, "Removed", []string{"aipipelines", "dashboard", "kserve", "ray", "workbenches"}},
		{"kueue", "", "Unmanaged", []string{"aipipelines", "dashboard", "kserve", "ray", "workbenches"}},
		{"serving only", "stack: {rhoai: {config: {kueue: false, components: [kserve, trustyai], hardwareProfiles: null}}}\n", "Removed", []string{"kserve", "trustyai"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := allOn
			if tt.body != "" {
				files = valuesFile(t, tt.body)
			}
			o := find(t, resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", files, "config-rhoai-dsc"), "DataScienceCluster", "default-dsc")
			if o.ComplianceType != "musthave" || o.ObjectDefinition.GetAPIVersion() != "datasciencecluster.opendatahub.io/v2" {
				t.Errorf("%s %s, want musthave datasciencecluster.opendatahub.io/v2", o.ComplianceType, o.ObjectDefinition.GetAPIVersion())
			}
			components := nested(o, "spec", "components").(map[string]any)
			if len(components) != 17 {
				t.Errorf("%d components, want all 17 of v2", len(components))
			}
			var managed []string
			for c, v := range components {
				state := v.(map[string]any)["managementState"]
				switch {
				case c == "kueue":
					if state != tt.kueue {
						t.Errorf("kueue %v, want %s", state, tt.kueue)
					}
				case state == "Managed":
					managed = append(managed, c)
				case state != "Removed":
					t.Errorf("%s %v, want Managed or Removed", c, state)
				}
			}
			slices.Sort(managed)
			if !slices.Equal(managed, tt.managed) {
				t.Errorf("Managed %v, want %v", managed, tt.managed)
			}
		})
	}
}

// TestRhoaiPlatform: the DSCInitialization keeps the operator's defaults but monitoring Removed, and
// Auth holds exactly the configured groups.
func TestRhoaiPlatform(t *testing.T) {
	dsci := find(t, resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", allOn, "config-rhoai-dsci"), "DSCInitialization", "default-dsci")
	wantYAML(t, nested(dsci, "spec"), `
applicationsNamespace: redhat-ods-applications
monitoring: {managementState: Removed, namespace: redhat-ods-monitoring}
trustedCABundle: {managementState: Managed}`)

	files := valuesFile(t, "stack: {rhoai: {config: {adminGroups: [ai-admins], allowedGroups: [ai-users, ai-admins]}}}\n")
	auth := find(t, resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", files, "config-rhoai-auth"), "Auth", "auth")
	if auth.ComplianceType != "mustonlyhave" {
		t.Errorf("Auth complianceType %s, want mustonlyhave", auth.ComplianceType)
	}
	wantYAML(t, nested(auth, "spec"), "{adminGroups: [ai-admins], allowedGroups: [ai-users, ai-admins]}")
}

// TestRhoaiDashboard: disableKueue follows config.kueue, the template waits for the kueue element's
// ready Policy only with kueue, it skips a missing odh-dashboard-config, and it renders only with
// the dashboard component.
func TestRhoaiDashboard(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		disable    bool
	}{
		{"kueue", "", false},
		{"no kueue", noRhoaiKueue, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := allOn
			if tt.body != "" {
				files = valuesFile(t, tt.body)
			}
			o := find(t, resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", files, "config-rhoai-dashboard", liveDashboardConfig), "OdhDashboardConfig", "odh-dashboard-config")
			if got := nested(o, "spec", "dashboardConfig", "disableKueue"); got != tt.disable {
				t.Errorf("disableKueue %v, want %v", got, tt.disable)
			}
			deps := templateDependencies(t, helmTemplate(t, rhoaiDir, "rhoai-local-cluster", files), "config-rhoai-dashboard")
			if got := slices.Contains(deps, "ready-kueue-local-cluster"); got == tt.disable {
				t.Errorf("dependencies %v: waits for ready-kueue %v, want %v", deps, got, !tt.disable)
			}
			if got := resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", files, "config-rhoai-dashboard"); len(got) != 0 {
				t.Errorf("%v before the dashboard created odh-dashboard-config", names(got))
			}
		})
	}
	out := string(helmTemplate(t, rhoaiDir, "rhoai-local-cluster", valuesFile(t, "stack: {rhoai: {config: {kueue: false, components: [kserve], hardwareProfiles: null}}}\n")))
	if strings.Contains(out, "name: config-rhoai-dashboard\n") {
		t.Error("config-rhoai-dashboard rendered without the dashboard component")
	}
}

// TestRhoaiDefaultProfile: the operator's default-profile is hidden or shown by annotation alone,
// and never created.
func TestRhoaiDefaultProfile(t *testing.T) {
	for _, tt := range []struct{ body, want string }{{"", "true"}, {noRhoaiKueue, "false"}} {
		files := allOn
		if tt.body != "" {
			files = valuesFile(t, tt.body)
		}
		o := find(t, resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", files, "config-rhoai-default-profile", liveDefaultProfile), "HardwareProfile", "default-profile")
		if got := o.ObjectDefinition.GetAnnotations()["opendatahub.io/disabled"]; got != tt.want || o.ComplianceType != "musthave" || nested(o, "spec") != nil {
			t.Errorf("disabled %q %s spec %v, want %q musthave without spec", got, o.ComplianceType, nested(o, "spec"), tt.want)
		}
	}
	if got := resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", allOn, "config-rhoai-default-profile"); len(got) != 0 {
		t.Errorf("%v before the operator created default-profile", names(got))
	}
}

// TestRhoaiProfiles: curated resources become identifiers with derived types, localQueue a Queue
// profile and nodeSelector/tolerations a Node profile; a disabled entry is deleted.
func TestRhoaiProfiles(t *testing.T) {
	objs := resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", allOn, "config-rhoai-profiles")
	if got, want := names(objs), []string{"HardwareProfile/default", "HardwareProfile/gpu-direct"}; !slices.Equal(got, want) {
		t.Fatalf("objects %v, want %v", got, want)
	}
	q := find(t, objs, "HardwareProfile", "default")
	if q.ComplianceType != "mustonlyhave" || q.ObjectDefinition.GetNamespace() != "redhat-ods-applications" {
		t.Errorf("%s in %q, want mustonlyhave in redhat-ods-applications", q.ComplianceType, q.ObjectDefinition.GetNamespace())
	}
	wantYAML(t, q.ObjectDefinition.GetAnnotations(), `{opendatahub.io/display-name: Default (queued), opendatahub.io/disabled: "false", opendatahub.io/dashboard-feature-visibility: "[]"}`)
	wantYAML(t, nested(q, "spec"), `
identifiers:
- {identifier: cpu, displayName: CPU, resourceType: CPU, minCount: 1, defaultCount: 2, maxCount: 8}
- {identifier: memory, displayName: Memory, resourceType: Memory, minCount: 2Gi, defaultCount: 8Gi, maxCount: 32Gi}
scheduling: {type: Queue, kueue: {localQueueName: default}}`)
	n := find(t, objs, "HardwareProfile", "gpu-direct")
	if got := n.ObjectDefinition.GetAnnotations()["opendatahub.io/display-name"]; got != "gpu-direct" {
		t.Errorf("display name %q, want the profile name", got)
	}
	wantYAML(t, nested(n, "spec"), `
identifiers:
- {identifier: cpu, displayName: CPU, resourceType: CPU, minCount: 1, defaultCount: 4}
- {identifier: memory, displayName: Memory, resourceType: Memory, minCount: 8Gi, defaultCount: 16Gi}
- {identifier: nvidia.com/gpu, displayName: nvidia.com/gpu, resourceType: Accelerator, minCount: 1, defaultCount: 1, maxCount: 4}
scheduling:
  type: Node
  node:
    nodeSelector: {nvidia.com/gpu.present: "true"}
    tolerations: [{key: nvidia.com/gpu, operator: Exists, effect: NoSchedule}]`)

	removed := resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", allOn, "config-rhoai-profiles-removed")
	if got := names(removed); !slices.Equal(got, []string{"HardwareProfile/retired"}) || removed[0].ComplianceType != "mustnothave" {
		t.Errorf("%v, want mustnothave HardwareProfile/retired", got)
	}
	if out := string(helmTemplate(t, rhoaiDir, "rhoai-local-cluster", valuesFile(t, noRhoaiKueue))); strings.Contains(out, "name: config-rhoai-profiles") {
		t.Error("profile templates rendered without hardwareProfiles")
	}
}

// TestRhoaiReady: DSC Ready, and the DSCI's phase, since its Ready condition is the Monitoring service's.
func TestRhoaiReady(t *testing.T) {
	objs := resolveTemplate(t, rhoaiDir, "rhoai-local-cluster", allOn, "ready-rhoai")
	wantYAML(t, nested(find(t, objs, "DataScienceCluster", "default-dsc"), "status"), `{conditions: [{type: Ready, status: "True"}]}`)
	wantYAML(t, nested(find(t, objs, "DSCInitialization", "default-dsci"), "status"), "{phase: Ready}")
}

// TestRhoaiRejected: config the OpenShift AI API rejects, or that breaks Red Hat's Kueue
// restrictions, fails the render.
func TestRhoaiRejected(t *testing.T) {
	runner := render.New(testenv.Helm(t))
	if err := runner.EnsureDeps(context.Background(), rhoaiDir); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, config, want string }{
		{"kueue component", `{components: [dashboard, kueue]}`, "set with stack.rhoai.config.kueue: true"},
		{"unknown component", `{components: [codeflare]}`, "codeflare is not one of"},
		{"component twice", `{components: [ray, ray]}`, "list each component once"},
		{"trustyai alone", `{components: [trustyai]}`, "trustyai needs kserve"},
		{"kueue string", `{kueue: "yes"}`, "must be true or false"},
		{"no admins", `{adminGroups: []}`, "list at least one group"},
		{"everyone admin", `{adminGroups: [system:authenticated]}`, "must not hold system:authenticated"},
		{"empty allowed", `{allowedGroups: [""]}`, "must not hold an empty name"},
		{"default-profile entry", `{hardwareProfiles: {default-profile: {enabled: false}}}`, "show or hide it with defaultHardwareProfile"},
		{"profile key", `{hardwareProfiles: {x: {resources: {cpu: {min: 1, default: 1}}, priorityClass: high}}}`, "only displayName, resources"},
		{"no resources", `{hardwareProfiles: {x: {localQueue: default}}}`, "map at least one resource"},
		{"no default", `{hardwareProfiles: {x: {resources: {cpu: {min: 1}}}}}`, "min and default are required"},
		{"queue and node", `{hardwareProfiles: {x: {resources: {cpu: {min: 1, default: 1}}, localQueue: q, nodeSelector: {a: b}}}}`, "are exclusive"},
		{"queue without kueue", `{kueue: false, hardwareProfiles: {default: {enabled: false}, x: {resources: {cpu: {min: 1, default: 1}}, localQueue: q}}}`, "needs stack.rhoai.config.kueue: true"},
		{"kueue without queue profile", `{hardwareProfiles: {default: {enabled: false}}}`, "must use a hardware profile with a local queue"},
		{"per template", `{}, policies: {config: {templates: {rhoai-dsc: {config: {kueue: false}}}}}`, "set it in stack.rhoai.config"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := valuesFile(t, "stack: {rhoai: {config: "+tt.config+"}}\n")
			tr := runner.Template(context.Background(), rhoaiDir, "rhoai-local-cluster", files, nil)
			if tr.Err == nil || !strings.Contains(string(tr.Stderr), tt.want) {
				t.Fatalf("want %q, got err %v: %s", tt.want, tr.Err, tr.Stderr)
			}
		})
	}
}
