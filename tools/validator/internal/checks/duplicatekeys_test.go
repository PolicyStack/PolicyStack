package checks

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/fixtures"
)

func TestPolicy054_DuplicateKeys(t *testing.T) {
	const helm = ": Helm keeps only the last occurrence and drops the others with everything under them; merge them into one"
	const argo = ": Argo CD keeps only the last occurrence and drops the others with everything under them; merge them into one"
	tests := []struct {
		name, layer, fleet string
		want               []string // messages, in file order: layer, then fleet file
		lines              []int
	}{
		{
			name:  "no duplicates",
			layer: "stack:\n  gitops: {enabled: true}\n  acm: {enabled: true}\n",
			fleet: "revision: main\nhub: acm-dc1\ninstall:\n  engine: hive\n",
		},
		{
			name:  "second top-level stack block",
			layer: "stack:\n  infraNodes:\n    enabled: true\n  machineHealth:\n    enabled: true\nstack:\n  gitops:\n    enabled: true\n",
			want:  []string{"stack is already set at line 1" + helm},
			lines: []int{6},
		},
		{
			name:  "every later occurrence names the first",
			layer: "policyNamespace: a\npolicyNamespace: b\npolicyNamespace: c\n",
			want:  []string{"policyNamespace is already set at line 1" + helm, "policyNamespace is already set at line 1" + helm},
			lines: []int{2, 3},
		},
		{
			name: "nested and in sequences",
			layer: `stack:
  logging:
    enabled: true
    config:
      forwarders:
        - name: a
          url: x
          url: y
    enabled: false
`,
			want:  []string{"stack.logging.config.forwarders[0].url is already set at line 7" + helm, "stack.logging.enabled is already set at line 3" + helm},
			lines: []int{8, 9},
		},
		{
			name:  "same key in sibling mappings is fine",
			layer: "stack:\n  a: {enabled: true}\n  b: {enabled: true}\n",
		},
		{
			name:  "flow mapping",
			layer: "stack: {gitops: {enabled: true, enabled: false}}\n",
			want:  []string{"stack.gitops.enabled is already set at line 1" + helm},
			lines: []int{1},
		},
		{
			name:  "anchor reported once, merge key override is fine",
			layer: "base: &b {enabled: true, enabled: false}\nstack:\n  a: *b\n  c:\n    <<: *b\n    enabled: true\n",
			want:  []string{"base.enabled is already set at line 1" + helm},
			lines: []int{1},
		},
		{
			name:  "repeated merge keys all apply",
			layer: "a: &a {enabled: true}\nb: &b {config: {}}\nstack:\n  gitops:\n    <<: *a\n    <<: *b\n",
		},
		{
			name:  "fleet file nested key",
			fleet: "revision: main\nhub: acm-dc1\ninstall:\n  engine: hive\n  engine: hypershift\n",
			want:  []string{"install.engine is already set at line 4" + argo},
			lines: []int{5},
		},
		{
			name:  "fleet file top level is left to POLICY050",
			fleet: "revision: main\nvalueFiles: [a.yaml]\nrevision: v1.0.0\n",
		},
		{
			name:  "invalid YAML is left to the render",
			layer: "stack: [\n",
			fleet: "revision: [\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			layer, fleet := filepath.Join(dir, "layer.yaml"), filepath.Join(dir, "fleet.yaml")
			for p, data := range map[string]string{layer: tt.layer, fleet: tt.fleet} {
				if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got := (&DuplicateKeyCheck{}).Run(Context{Layers: []string{layer}, Clusters: []*fixtures.Cluster{{SourceFile: fleet}}})
			var msgs []string
			var lines []int
			for _, f := range got {
				if f.Severity != SevWarning || f.RuleID != "POLICY054" {
					t.Errorf("finding %+v: want a POLICY054 warning", f)
				}
				msgs, lines = append(msgs, f.Message), append(lines, f.Line)
			}
			if !slices.Equal(msgs, tt.want) || !slices.Equal(lines, tt.lines) {
				t.Errorf("got %q at lines %v\nwant %q at lines %v", msgs, lines, tt.want, tt.lines)
			}
		})
	}
}

// TestPolicy054_MissingFile: a layer or fleet file that can't be read is left to the render.
func TestPolicy054_MissingFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	if got := (&DuplicateKeyCheck{}).Run(Context{Layers: []string{missing}, Clusters: []*fixtures.Cluster{{SourceFile: missing}}}); len(got) != 0 {
		t.Errorf("got %+v, want no findings", got)
	}
}
