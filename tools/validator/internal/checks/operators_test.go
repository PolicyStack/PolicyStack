package checks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/cascade"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/chart"
)

func TestOperatorPolicies_Decode(t *testing.T) {
	cases := []struct{ name, body string }{
		{"map takes name from key", "      op:\n        subscription: {name: op}\n"},
		{"stray name keeps key", "      op:\n        name: other\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			el := loadElement(t, "stack:\n  myElement:\n    operatorPolicies:\n"+tc.body, "", nil)
			comp := el.Values.Component
			op, ok := comp.OperatorPolicies["op"]
			if !ok || op.Name != "op" {
				t.Fatalf("got %+v", comp.OperatorPolicies)
			}
		})
	}
}

func TestOperatorPolicies_DuplicateKey(t *testing.T) {
	var ops chart.OperatorPolicies
	err := yaml.Unmarshal([]byte("op:\n  policyRef: p\nop:\n  policyRef: q\n"), &ops)
	if err == nil || !strings.Contains(err.Error(), `line 3: operatorPolicies key "op" already defined`) {
		t.Fatalf("err = %v", err)
	}
}

func TestPolicy030_CSVNames(t *testing.T) {
	const values = `stack:
  myElement:
    enabled: true
    operatorPolicies:
      op:
        subscription:
          name: op
          startingCSV: op.v1.2.3
        versions:
          - op.v1.2.3
`
	op := func(name, spec string) string {
		return policyDoc("install", "", template("OperatorPolicy", name, "", spec))
	}
	versions := func(v ...string) string { return "          versions: ['" + strings.Join(v, "', '") + "']\n" }
	starting := func(v string) string { return "          subscription: {name: op, startingCSV: " + v + "}\n" }
	const msg = `operatorPolicies.op: `
	cases := []struct {
		name, rendered string
		layers         []string
		want           []want
	}{
		{"pinned", op("install-op", versions("op.v1.2.3")+starting("op.v1.2.3")), nil, nil},
		{"unpinned", op("install-op", ""), nil, nil},
		{"comma-separated and templated", op("install-op", versions("op.v1.2.3, op.v1.2.4", `{{ fromConfigMap "x" "y" "csv" }}`)), nil, nil},
		{"startingCSV YAML reads as a number", op("install-op", starting("1.0")), nil, nil},
		{"not an OperatorPolicy", policyDoc("install", "", template("ConfigurationPolicy", "install-op-ns", "", versions("Op_v1"))), nil, nil},
		{"bad version", op("install-op", versions("Op_v1")), nil,
			[]want{{SevError, msg + `versions[0] "Op_v1" is not a valid CSV name (DNS-1123 subdomain)`, inValues, 10}}},
		{"bad comma entry", op("install-op", versions("op.v1, op v2")), nil,
			[]want{{SevError, msg + `versions[0] "op v2" is not a valid CSV name`, inValues, 10}}},
		{"comma in startingCSV", op("install-op", starting("'op.v1,op.v2'")), nil,
			[]want{{SevError, msg + `subscription.startingCSV "op.v1,op.v2" is not a valid CSV name`, inValues, 8}}},
		{"bad startingCSV, suffixed name", op("install-op-spoke", starting("op.v1.")), nil,
			[]want{{SevError, msg + `subscription.startingCSV "op.v1." is not a valid CSV name`, inValues, 8}}},
		{"too long", op("install-op", versions(strings.Repeat("a", 254))), nil,
			[]want{{SevError, msg + `versions[0] "` + strings.Repeat("a", 254) + `" is not a valid CSV name`, inValues, 10}}},
		// Helm replaces lists: the layer's versions is the one rendered.
		{"layer sets versions", op("install-op", versions("op.v1.2.3", "OP")),
			[]string{"stack:\n  myElement:\n    operatorPolicies:\n      op:\n        versions:\n          - op.v1.2.3\n          - OP\n"},
			[]want{{SevError, msg + `versions[1] "OP" is not a valid CSV name`, inLayer, 7}}},
		// Helm merges maps: the layer sets one field of the entry.
		{"layer sets startingCSV", op("install-op", versions("op.v1.2.3")+starting("Op.v1")),
			[]string{"stack:\n  myElement:\n    operatorPolicies:\n      op:\n        subscription:\n          startingCSV: Op.v1\n"},
			[]want{{SevError, msg + `subscription.startingCSV "Op.v1" is not a valid CSV name`, inLayer, 6}}},
		// A later file that touches another field of the entry doesn't take the finding.
		{"later layer sets another field", op("install-op", versions("Op_v1")),
			[]string{"stack:\n  myElement:\n    operatorPolicies:\n      op:\n        severity: high\n"},
			[]want{{SevError, msg + `versions[0] "Op_v1" is not a valid CSV name`, inValues, 10}}},
		{"field in an earlier layer", op("install-op", versions("op.v1.2.3")+starting("Op.v1")),
			[]string{
				"stack:\n  myElement:\n    operatorPolicies:\n      op:\n        subscription:\n          startingCSV: Op.v1\n",
				"stack:\n  myElement:\n    operatorPolicies:\n      op:\n        severity: high\n",
			},
			[]want{{SevError, msg + `subscription.startingCSV "Op.v1" is not a valid CSV name`, inLayer, 6}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := renderCtx(t, loadElement(t, values, "", nil), tc.rendered, tc.layers...)
			assertFindings(t, "POLICY030", ctx, (&CSVNameCheck{}).Run(ctx), tc.want)
		})
	}
}

func TestPolicy034_FleetKeysInLayers(t *testing.T) {
	cases := []struct {
		name, layer string
		lines       []int // one finding per line, version before channel
	}{
		{"neither", "stack: {}\n", nil},
		{"version", "stack: {}\nversion: 4.20.8\n", []int{2}},
		{"channel", "channel: stable-4.20\n", []int{1}},
		{"both", "channel: stable-4.20\nversion: 4.20.8\n", []int{2, 1}},
		{"nested keys are not top-level", "install:\n  version: 4.20.8\nstack:\n  x:\n    channel: a\n", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The element's own defaults may declare both keys.
			el := loadElement(t, "version: \"\"\nchannel: \"\"\nstack:\n  myElement: {}\n", "", nil)
			layer := filepath.Join(t.TempDir(), "prod.yaml")
			if err := os.WriteFile(layer, []byte(tc.layer), 0o644); err != nil {
				t.Fatal(err)
			}
			cl := &cascade.Resolved{ClusterName: "x", ValueFiles: []string{el.ValuesFile, layer}}
			got := (&LayerFleetKeyCheck{}).Run(Context{Element: el, Cluster: cl})
			if len(got) != len(tc.lines) {
				t.Fatalf("got %d findings, want %d: %+v", len(got), len(tc.lines), got)
			}
			for i, f := range got {
				if f.RuleID != "POLICY034" || f.File != layer || f.Line != tc.lines[i] || f.Cluster != "" || f.Element != "" {
					t.Errorf("unexpected finding: %+v", f)
				}
			}
			// The lifecycle chart's cascade ends with the fleet file, which sets both by design.
			el.Engines = []string{"hypershift"}
			if got := (&LayerFleetKeyCheck{}).Run(Context{Element: el, Cluster: cl}); len(got) != 0 {
				t.Errorf("lifecycle pair: got %+v, want none", got)
			}
		})
	}
}
