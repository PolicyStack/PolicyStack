package acmtemplates

import (
	"bytes"
	"io"
	"path/filepath"
	"slices"
	"testing"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

var lokiDir = filepath.Join(repoRoot, "stack/loki")

// TestLokiCollectorRBACRemoved: a collect-<type>-logs role that collectorRoles leaves out and
// forwardedLogTypes doesn't need gets mustnothave on its ClusterRoleBinding, by name only, after
// the ClusterLogForwarder is Compliant. The template renders only then.
func TestLokiCollectorRBACRemoved(t *testing.T) {
	const name = "forwarder-collector-rbac-removed"
	for _, tt := range []struct {
		name, config  string
		removed, kept []string
	}{
		{"defaults", "{}", nil,
			[]string{"ClusterRoleBinding/collect-application-logs", "ClusterRoleBinding/collect-audit-logs", "ClusterRoleBinding/collect-infrastructure-logs", "ClusterRoleBinding/logging-collector-logs-writer"}},
		{"unused role dropped", "{collectorRoles: [collect-application-logs, collect-infrastructure-logs]}",
			[]string{"ClusterRoleBinding/collect-audit-logs"},
			[]string{"ClusterRoleBinding/collect-application-logs", "ClusterRoleBinding/collect-infrastructure-logs", "ClusterRoleBinding/logging-collector-logs-writer"}},
		{"forwarded role dropped is kept", "{collectorRoles: [collect-infrastructure-logs]}",
			[]string{"ClusterRoleBinding/collect-audit-logs"},
			[]string{"ClusterRoleBinding/collect-infrastructure-logs", "ClusterRoleBinding/logging-collector-logs-writer"}},
		{"empty list", "{collectorRoles: [], forwardedLogTypes: [application]}",
			[]string{"ClusterRoleBinding/collect-audit-logs", "ClusterRoleBinding/collect-infrastructure-logs"},
			[]string{"ClusterRoleBinding/logging-collector-logs-writer"}},
		{"every type forwarded", "{collectorRoles: [], forwardedLogTypes: [application, infrastructure, audit]}", nil,
			[]string{"ClusterRoleBinding/logging-collector-logs-writer"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := valuesFile(t, "stack: {loki: {config: "+tt.config+"}}\n")
			out := helmTemplate(t, lokiDir, "loki-c1", files)
			if rendered := bytes.Contains(out, []byte("name: "+name)); rendered != (tt.removed != nil) {
				t.Fatalf("%s rendered %v, want %v", name, rendered, tt.removed != nil)
			}
			if got := names(resolveTemplate(t, lokiDir, "loki-c1", files, "forwarder-collector-rbac")); !slices.Equal(got, tt.kept) {
				t.Errorf("collector-rbac %v, want %v", got, tt.kept)
			}
			if tt.removed == nil {
				return
			}
			objs := resolveTemplate(t, lokiDir, "loki-c1", files, name)
			if got := names(objs); !slices.Equal(got, tt.removed) {
				t.Errorf("objects %v, want %v", got, tt.removed)
			}
			for _, o := range objs {
				if o.ComplianceType != "mustnothave" {
					t.Errorf("%s complianceType %q, want mustnothave", o.ObjectDefinition.GetName(), o.ComplianceType)
				}
				if _, ok := o.ObjectDefinition.Object["subjects"]; ok {
					t.Errorf("%s carries subjects, which a named mustnothave ignores", o.ObjectDefinition.GetName())
				}
			}
			if got := templateDependencies(t, out, name); !slices.Equal(got, []string{"forwarder-clusterlogforwarder"}) {
				t.Errorf("%s depends on %v, want [forwarder-clusterlogforwarder]", name, got)
			}
		})
	}
}

// templateDependencies returns the extraDependencies names of the policy-template named name.
func templateDependencies(t *testing.T, rendered []byte, name string) []string {
	t.Helper()
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(rendered), 4096)
	var deps []string
	for {
		var p struct {
			Spec struct {
				PolicyTemplates []struct {
					ExtraDependencies []struct{ Name string } `json:"extraDependencies"`
					ObjectDefinition  struct {
						Metadata struct{ Name string } `json:"metadata"`
					} `json:"objectDefinition"`
				} `json:"policy-templates"`
			} `json:"spec"`
		}
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		for _, pt := range p.Spec.PolicyTemplates {
			if pt.ObjectDefinition.Metadata.Name == name {
				for _, d := range pt.ExtraDependencies {
					deps = append(deps, d.Name)
				}
			}
		}
	}
	return deps
}
