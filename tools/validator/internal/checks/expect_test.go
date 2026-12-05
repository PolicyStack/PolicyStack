package checks

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/acmtemplates"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/chart"
)

func writeCases(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tests.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadTestCases(t *testing.T) {
	// Anchors share values and objects; values decode as Helm decodes them: on is true, a date a string.
	path := writeCases(t, `# A comment.
- name: first
  values: &v
    version: 4.20.8
    stack: {el: {config: {flag: on, day: 2026-01-01}}}
  cluster:
    - &cm {apiVersion: v1, kind: ConfigMap, metadata: {name: a}}
  expected:
    - template: cp-a
      complianceType: mustnothave
      objectDefinition: *cm
- name: second
  values:
    <<: *v
    channel: stable-4.20
  cluster: [*cm]
  absent:
    - objectDefinition: *cm
`)
	cases, err := LoadTestCases(path)
	if err != nil {
		t.Fatal(err)
	}
	cm := map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "a"}}
	values := map[string]any{"version": "4.20.8", "stack": map[string]any{"el": map[string]any{"config": map[string]any{"flag": true, "day": "2026-01-01"}}}}
	want := []TestCase{
		{Name: "first", File: path, Line: 2, Values: values, Cluster: []any{cm},
			Expected: []expectEntry{{line: 9, template: "cp-a", complianceType: "mustnothave", object: cm}}},
		{Name: "second", File: path, Line: 12, Values: map[string]any{"version": "4.20.8", "stack": values["stack"], "channel": "stable-4.20"}, Cluster: []any{cm},
			Absent: []expectEntry{{line: 18, complianceType: "musthave", object: cm}}},
	}
	if !reflect.DeepEqual(cases, want) {
		t.Errorf("got\n%#v\nwant\n%#v", cases, want)
	}

	// A list merged in with << has no node in the case: its entries take the case's line.
	merged, err := LoadTestCases(writeCases(t, "- name: m\n  <<: {absent: [{objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: a}}}]}\n"))
	if err != nil || len(merged) != 1 || len(merged[0].Absent) != 1 || merged[0].Absent[0].line != 1 {
		t.Errorf("merged: %v %#v", err, merged)
	}

	for name, tt := range map[string]struct{ body, want string }{
		"not a list":       {"name: a\n", "want a YAML list of cases"},
		"two documents":    {"- {name: a}\n---\n- {name: b}\n", "want one YAML document"},
		"empty":            {"", "want a YAML list of cases"},
		"unknown key":      {"- name: a\n  expect: []\n", `line 1: error unmarshaling JSON: while decoding JSON: json: unknown field "expect"`},
		"no name":          {"- values: {}\n", `line 1: name "": want lowercase letters, digits and -`},
		"bad name":         {"- name: Worker_Off\n", `line 1: name "Worker_Off": want lowercase letters, digits and -`},
		"duplicate name":   {"- name: a\n- name: a\n", "line 2: case a twice"},
		"duplicate key":    {"- name: a\n  values: {}\n  values: {}\n", `line 1: error converting YAML to JSON: yaml: unmarshal errors:` + "\n" + `  line 3: key "values" already set in map`},
		"entry key":        {"- name: a\n  expected:\n    - templte: x\n      objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: a}}\n", `line 3: json: unknown field "templte"`},
		"template type":    {"- name: a\n  expected:\n    - template: [x]\n      objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: a}}\n", "line 3: json: cannot unmarshal array into Go struct field .template of type string"},
		"no identity":      {"- name: a\n  absent:\n    - objectDefinition: {apiVersion: v1, kind: ConfigMap}\n", "line 3: an entry without objectDefinition apiVersion, kind or metadata.name"},
		"bare object":      {"- name: a\n  absent:\n    - {apiVersion: v1, kind: ConfigMap, metadata: {name: a}}\n", `line 3: json: unknown field "apiVersion"`},
		"absent type":      {"- name: a\n  absent:\n    - complianceType: musthave\n      objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: a}}\n", "line 3: an absent entry with a complianceType: absent fails on any"},
		"undefined anchor": {"- name: a\n  cluster: [*nope]\n", "yaml: unknown anchor 'nope' referenced"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadTestCases(writeCases(t, tt.body))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestCompare(t *testing.T) {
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
	// entry is an expected or absent list item; head holds template and complianceType.
	entry := func(head, kind, name, extra string) string {
		return "    - objectDefinition: {apiVersion: v1, kind: " + kind + ", metadata: {name: " + name + "}" + extra + "}\n" + head
	}
	cm := func(name, extra string) string { return entry("", "ConfigMap", name, extra) }
	tests := []struct {
		name, expected, absent string
		ev                     *Evaluation
		want                   []string // finding messages, each with its line
	}{
		{name: "match", expected: cm("a", ", data: {num: '1', d: 2026-01-01}, list: [{v: 2}]")},
		{name: "complianceType defaults to musthave", expected: cm("a", "")},
		{name: "mustnothave", expected: entry("      complianceType: mustnothave\n", "Secret", "gone, namespace: ns", "")},
		{name: "absent", absent: cm("skipped", "") + cm("missing", "")},
		{name: "wrong type", expected: cm("a", ", data: {num: 1}"), want: []string{"3: ConfigMap a (musthave): .data.num: got \"1\", want 1"}},
		{name: "missing field", expected: cm("a", ", spec: {}"), want: []string{"3: ConfigMap a (musthave): .spec: missing"}},
		{name: "list item", expected: cm("a", ", list: [{k: z}]"), want: []string{`3: ConfigMap a (musthave): .list[0]: no item matches {"k":"z"}`}},
		{name: "other namespace", expected: cm("a, namespace: other", ""), want: []string{"3: ConfigMap other/a (musthave): not applied"}},
		{name: "complianceType", expected: entry("      complianceType: musthave\n", "Secret", "gone", ""), want: []string{"3: Secret gone: applied as mustnothave, want musthave"}},
		{name: "skipped is not applied", expected: cm("skipped", ""), want: []string{"3: ConfigMap skipped (musthave): not applied"}},
		{name: "applied but absent", absent: entry("", "Secret", "gone", ""), want: []string{"3: Secret gone: applied as mustnothave, want absent"}},
		{name: "second entry", expected: cm("a", "") + cm("b", ""), want: []string{"4: ConfigMap b (musthave): not applied"}},
		{name: "neither list", want: []string{"1: a case without expected or absent"}},
		{name: "renders nothing", expected: cm("zz", ""), ev: &Evaluation{}, want: []string{"3: ConfigMap zz (musthave): not applied"}},
		{name: "template", expected: cm("a", "") + "      template: cp-a\n"},
		{name: "other template", expected: cm("a", "") + "      template: cp-b\n", want: []string{"3: ConfigMap a in cp-b (musthave): not applied"}},
		{name: "absent from a template", absent: entry("      template: cp-a\n", "Secret", "gone", "") + entry("      template: cp-empty\n", "Secret", "gone", "")},
		{name: "applied by the template", absent: entry("      template: cp-b\n", "Secret", "gone", ""), want: []string{"3: Secret gone in cp-b: applied as mustnothave, want absent"}},
		{name: "unknown template", expected: cm("a", "") + "      template: cp-c\n", absent: entry("      template: cp-d\n", "Secret", "gone", ""), want: []string{"3: no template cp-c in the render", "6: no template cp-d in the render"}},
		// A PodTemplate's own template field is the object's, not the filter.
		{name: "object field named template", absent: entry("", "PodTemplate", "pt", ", template: {spec: {}}")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := "- name: c\n"
			if tt.expected != "" {
				body += "  expected:\n" + tt.expected
			}
			if tt.absent != "" {
				body += "  absent:\n" + tt.absent
			}
			cases, err := LoadTestCases(writeCases(t, body))
			if err != nil {
				t.Fatal(err)
			}
			ev := applied
			if tt.ev != nil {
				ev = tt.ev
			}
			got := cases[0].Compare(Context{Element: &chart.Element{ChartName: "el"}, Rendered: rendered, Evaluation: ev})
			var msgs []string
			for _, f := range got {
				if f.RuleID != "TEST" || f.Severity != SevError || f.File != cases[0].File {
					t.Errorf("finding %+v: want a TEST error in the case's file", f)
				}
				msgs = append(msgs, strconv.Itoa(f.Line)+": "+f.Message)
			}
			if strings.Join(msgs, "\n") != strings.Join(tt.want, "\n") {
				t.Fatalf("got\n%s\nwant\n%s", strings.Join(msgs, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
	// A failed render has no Evaluation: RENDER000 reports it.
	tc := TestCase{Expected: []expectEntry{{}}}
	if got := tc.Compare(Context{Element: &chart.Element{}}); got != nil {
		t.Fatalf("no render: want nothing, got %+v", got)
	}
}
