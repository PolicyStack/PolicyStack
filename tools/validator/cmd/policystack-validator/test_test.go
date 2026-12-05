package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

// TestTestCases runs the test subcommand on a copy of the conformance chart: values, cluster objects
// of a kind only the element's schemas/ declares, a mismatch, the --element, --case, --print and
// --github flags, and a tests.yaml that doesn't load.
func TestTestCases(t *testing.T) {
	testenv.Helm(t)
	repo, _ := filepath.Abs("../../../..")
	root := t.TempDir()
	el := filepath.Join(repo, "tools/validator/internal/chart/testdata/element")
	if err := os.CopyFS(filepath.Join(root, "stack", "conformance"), os.DirFS(el)); err != nil {
		t.Fatal(err)
	}
	chart, err := os.ReadFile(filepath.Join(el, "Chart.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{
		"stack/conformance/Chart.yaml": strings.ReplaceAll(string(chart), "file://../../../../../../lib", "file://"+filepath.Join(repo, "lib")),
		"values.yaml":                  "policyNamespace: policy\n",
		"stack/conformance/converters/config/pool.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: pool\n  namespace: default\ndata:\n" +
			"  pools: '{{ \"{{\" }} len (lookup \"machineconfiguration.openshift.io/v1\" \"MachineConfigPool\" \"\" \"\").items {{ \"}}\" }}'\n",
		"stack/conformance/schemas/mcp.yaml": "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: machineconfigpools.machineconfiguration.openshift.io}\n" +
			"spec: {group: machineconfiguration.openshift.io, names: {kind: MachineConfigPool}, scope: Cluster, versions: [{name: v1, served: true}]}\n",
		"stack/conformance/tests.yaml": `- name: pass
  values:
    stack: {conformance: {config: {maps: {z: v}}}}
  cluster:
    - &pool {apiVersion: machineconfiguration.openshift.io/v1, kind: MachineConfigPool, metadata: {name: worker}}
  expected:
    - objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: a}}
    - objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: z}, data: {value: v}}
    - objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: pool}, data: {pools: "1"}}
- name: fail
  cluster: [*pool]
  expected:
    - objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: z}}
- name: unnamed-object
  cluster: [{apiVersion: v1, kind: ConfigMap}]
  absent:
    - objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: z}}
`,
	} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name, element, only string
		print, github       bool
		fails               bool
		want                []string
	}{
		{name: "all", fails: true, want: []string{
			"FAIL conformance/fail\nerror TEST [conformance/fail] ConfigMap z (musthave): not applied\n    at " + root + "/stack/conformance/tests.yaml:13\n",
			"ok   conformance/pass\n",
			"FAIL conformance/unnamed-object\nerror TEST [conformance/unnamed-object] --objects: cluster.yaml: an object without a valid apiVersion, kind or metadata.name\n    at " + root + "/stack/conformance/tests.yaml:14\n",
			"1 passed, 2 failed\n",
		}},
		{name: "element", element: "conformance", only: "pass", want: []string{"ok   conformance/pass\n1 passed, 0 failed\n"}},
		{name: "github", element: "conformance", only: "fail", github: true, fails: true, want: []string{
			"::error file=stack/conformance/tests.yaml,line=13,title=TEST::[conformance/fail] ConfigMap z (musthave): not applied\n",
		}},
		{name: "print", element: "conformance", only: "fail", print: true, fails: true, want: []string{
			"FAIL conformance/fail\n---\n# config-", "name: pool\n  namespace: default\n", "pools: \"1\"\n",
		}},
		{name: "no case", element: "conformance", only: "nope", fails: true, want: []string{"no test case nope in stack/conformance/tests.yaml\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			err := testCases(&out, root, tt.element, tt.only, tt.print, tt.github)
			if tt.fails != errors.Is(err, errFailed) || err != nil && !errors.Is(err, errFailed) {
				t.Errorf("err %v, want failed %v", err, tt.fails)
			}
			for _, w := range tt.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("output lacks %q:\n%s", w, out.String())
				}
			}
		})
	}

	// A tests.yaml that doesn't load fails before any render.
	broken := filepath.Join(t.TempDir(), "stack/broken/tests.yaml")
	if err := os.MkdirAll(filepath.Dir(broken), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("- name: x\n  expect: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	root = filepath.Dir(filepath.Dir(filepath.Dir(broken)))
	if err := testCases(&out, root, "", "", false, false); !errors.Is(err, errFailed) {
		t.Errorf("broken: err %v, want failed", err)
	}
	for _, w := range []string{"FAIL broken\nerror TEST [broken] line 1: ", `unknown field "expect"`, "at " + broken + "\n", "0 passed, 1 failed\n"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("broken: output lacks %q:\n%s", w, out.String())
		}
	}
}
