package checks

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/acmtemplates"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/chart"
)

func TestExpectCheck(t *testing.T) {
	applied := &Evaluation{Objects: []acmtemplates.Object{
		{ConfigPolicy: "cp-a", ComplianceType: "musthave", Definition: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"a","namespace":"ns"},"data":{"num":"1","d":"2026-01-01"},"list":[{"k":"x","v":1},{"k":"y","v":2}]}`)},
		{ConfigPolicy: "cp-b", ComplianceType: "mustnothave", Definition: []byte(`{"apiVersion":"v1","kind":"Secret","metadata":{"name":"gone","namespace":"ns"}}`)},
		{ConfigPolicy: "cp-a", ComplianceType: "musthave", Definition: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"skipped","namespace":"ns"}}`), Skipped: true},
		{ConfigPolicy: "cp-a", ComplianceType: "musthave", Definition: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"missing","namespace":"ns"}}`), Missing: true},
	}}
	// cp-empty renders no object, as a template whose branch is off.
	rendered := []byte(`apiVersion: policy.open-cluster-management.io/v1
kind: Policy
metadata: {name: p}
spec:
  policy-templates:
    - objectDefinition: {apiVersion: policy.open-cluster-management.io/v1, kind: ConfigurationPolicy, metadata: {name: cp-a}}
    - objectDefinition: {apiVersion: policy.open-cluster-management.io/v1, kind: ConfigurationPolicy, metadata: {name: cp-b}}
    - objectDefinition: {apiVersion: policy.open-cluster-management.io/v1, kind: ConfigurationPolicy, metadata: {name: cp-empty}}
`)
	cm := func(name, extra string) string {
		return "  objectDefinition:\n    apiVersion: v1\n    kind: ConfigMap\n    metadata: {name: " + name + "}\n" + extra
	}
	tests := []struct {
		name, expected, absent string
		noRender               bool
		want                   []string // finding messages, each with its line
	}{
		{name: "match", expected: "- complianceType: musthave\n" + cm("a", "    data: {num: '1', d: 2026-01-01}\n    list: [{v: 2}]\n")},
		{name: "complianceType defaults to musthave", expected: "-\n" + cm("a", "")},
		{name: "mustnothave", expected: "- complianceType: mustnothave\n  objectDefinition: {apiVersion: v1, kind: Secret, metadata: {name: gone, namespace: ns}}\n"},
		{name: "absent", absent: "- {apiVersion: v1, kind: ConfigMap, metadata: {name: skipped}}\n- {apiVersion: v1, kind: ConfigMap, metadata: {name: missing}}\n"},
		{name: "wrong type", expected: "-\n" + cm("a", "    data: {num: 1}\n"), want: []string{"2: ConfigMap a (musthave): .data.num: got \"1\", want 1"}},
		{name: "missing field", expected: "-\n" + cm("a", "    spec: {}\n"), want: []string{"2: ConfigMap a (musthave): .spec: missing"}},
		{name: "list item", expected: "-\n" + cm("a", "    list: [{k: z}]\n"), want: []string{`2: ConfigMap a (musthave): .list[0]: no item matches {"k":"z"}`}},
		{name: "other namespace", expected: "-\n" + strings.Replace(cm("a", ""), "{name: a}", "{name: a, namespace: other}", 1), want: []string{"2: ConfigMap other/a (musthave): not applied"}},
		{name: "complianceType", expected: "- complianceType: musthave\n  objectDefinition: {apiVersion: v1, kind: Secret, metadata: {name: gone}}\n", want: []string{"1: Secret gone: applied as mustnothave, want musthave"}},
		{name: "skipped is not applied", expected: "-\n" + cm("skipped", ""), want: []string{"2: ConfigMap skipped (musthave): not applied"}},
		{name: "applied but absent", absent: "- {apiVersion: v1, kind: Secret, metadata: {name: gone}}\n", want: []string{"1: Secret gone: applied as mustnothave, want absent"}},
		{name: "second entry", expected: "-\n" + cm("a", "") + "-\n" + cm("b", ""), want: []string{"7: ConfigMap b (musthave): not applied"}},
		{name: "two documents", expected: "-\n" + cm("a", "") + "---\n-\n" + cm("zz", ""), want: []string{"0: want one YAML document"}},
		{name: "no files", want: []string{"0: test case without expected.yaml or absent.yaml"}},
		{name: "not a list", expected: "a: b\n", want: []string{"0: want a YAML list"}},
		{name: "no name", expected: "- objectDefinition: {apiVersion: v1, kind: ConfigMap}\n", want: []string{"0: line 1: an entry without apiVersion, kind or metadata.name"}},
		{name: "did not render", expected: "-\n" + cm("a", ""), noRender: true, want: []string{"0: test case did not render"}},
		{name: "template", expected: "- template: cp-a\n" + cm("a", "")},
		{name: "other template", expected: "- template: cp-b\n" + cm("a", ""), want: []string{"1: ConfigMap a in cp-b (musthave): not applied"}},
		{name: "absent from a template", absent: "- {template: cp-a, apiVersion: v1, kind: Secret, metadata: {name: gone}}\n- {template: cp-empty, apiVersion: v1, kind: Secret, metadata: {name: gone}}\n"},
		{name: "applied by the template", absent: "- {template: cp-b, apiVersion: v1, kind: Secret, metadata: {name: gone}}\n", want: []string{"1: Secret gone in cp-b: applied as mustnothave, want absent"}},
		{name: "unknown template", expected: "- template: cp-c\n" + cm("a", ""), absent: "-\n  template: cp-d\n  apiVersion: v1\n  kind: Secret\n  metadata: {name: gone}\n", want: []string{"2: no template cp-d in the render", "1: no template cp-c in the render"}},
		{name: "template not a string", expected: "- template: [cp-a]\n" + cm("a", ""), want: []string{"0: line 1: json: cannot unmarshal array into Go struct field .template of type string"}},
		{name: "misspelt key", expected: "- templte: cp-b\n" + cm("a", ""), want: []string{`0: line 1: json: unknown field "templte"`}},
		// A PodTemplate's own template field is not the filter.
		{name: "object field named template", absent: "- {apiVersion: v1, kind: PodTemplate, metadata: {name: pt}, template: {spec: {}}}\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for file, body := range map[string]string{"expected.yaml": tt.expected, "absent.yaml": tt.absent} {
				if body == "" {
					continue
				}
				if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ev := applied
			if tt.noRender {
				ev = nil
			}
			got := (&ExpectCheck{Case: dir}).Run(Context{Element: &chart.Element{ChartName: "el"}, Rendered: rendered, Evaluation: ev})
			var msgs []string
			for _, f := range got {
				if f.RuleID != "POLICY084" || f.Severity != SevWarning {
					t.Errorf("finding %+v: want a POLICY084 warning", f)
				}
				msgs = append(msgs, strconv.Itoa(f.Line)+": "+f.Message)
			}
			if strings.Join(msgs, "\n") != strings.Join(tt.want, "\n") {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(msgs, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
	if got := (&ExpectCheck{}).Run(Context{Element: &chart.Element{}, Evaluation: applied}); got != nil {
		t.Fatalf("no --expect: want nothing, got %+v", got)
	}
}
