package render

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

// helm3184 returns the helm binary, which must be the release Template and Lint reproduce.
func helm3184(t *testing.T) string {
	t.Helper()
	helm := testenv.Helm(t)
	if out, _ := exec.CommandContext(t.Context(), helm, "version", "--short").Output(); !strings.HasPrefix(string(out), "v3.18.4+") {
		testenv.Skip(t, "helm on PATH is "+strings.TrimSpace(string(out))+", not v3.18.4")
	}
	return helm
}

// writeChart writes files, path to body, under a new directory and returns it.
func writeChart(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// helmRun runs the helm binary and returns stdout, stderr and whether it failed.
func helmRun(t *testing.T, helm string, args ...string) (stdout, stderr string, failed bool) {
	t.Helper()
	var o, e bytes.Buffer
	cmd := exec.CommandContext(t.Context(), helm, args...)
	cmd.Stdout, cmd.Stderr = &o, &e
	failed = cmd.Run() != nil
	return o.String(), e.String(), failed
}

const chartYAML = "apiVersion: v2\nname: c\nversion: 0.1.0\n"

// TestTemplateMatchesHelm renders charts with Template and with the helm 3.18.4 binary, as the
// validator ran it: stdout on success, trimmed stderr on failure, must match.
func TestTemplateMatchesHelm(t *testing.T) {
	helm := helm3184(t)
	cm := func(name string) string { return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: " + name + "\n" }
	for _, tt := range []struct {
		name      string
		files     map[string]string // the chart; values/*.yaml are passed with -f, in name order
		release   string
		setString []string
	}{
		{name: "order hooks notes and empty", files: map[string]string{
			"Chart.yaml":             chartYAML,
			"templates/b.yaml":       cm("b") + "---\napiVersion: v1\nkind: Namespace\nmetadata:\n  name: ns\n",
			"templates/a.yaml":       cm("a"),
			"templates/empty.yaml":   "{{- if false }}x: y{{ end }}\n",
			"templates/hook.yaml":    "apiVersion: batch/v1\nkind: Job\nmetadata:\n  name: j\n  annotations:\n    helm.sh/hook: pre-install\n",
			"templates/NOTES.txt":    "notes",
			"templates/_helpers.tpl": `{{- define "x" }}y{{ end }}`,
		}},
		{name: "capabilities", files: map[string]string{
			"Chart.yaml":       chartYAML + "kubeVersion: \">=1.25.0-0\"\n",
			"templates/c.yaml": "# {{ .Capabilities.KubeVersion }} {{ .Capabilities.HelmVersion }} {{ .Capabilities.APIVersions }}\n" + cm("c"),
		}},
		{name: "kubeVersion incompatible", files: map[string]string{"Chart.yaml": chartYAML + "kubeVersion: \">=1.40.0\"\n", "templates/a.yaml": cm("a")}},
		{name: "release name too long", release: "virtualization-a-cluster-name-of-thirty-nine-chars-123", files: map[string]string{"Chart.yaml": chartYAML}},
		{name: "release name invalid", release: "Gitops-Prod", files: map[string]string{"Chart.yaml": chartYAML}},
		{name: "values merge and set-string", setString: []string{"a.c=3", "d=true"}, files: map[string]string{
			"Chart.yaml":       chartYAML,
			"values.yaml":      "a: {b: 0, c: 0}\nl: [1, 2]\n",
			"values/1.yaml":    "a: {b: 1}\nl: [3]\n",
			"values/2.yaml":    "a: {c: 2}\n",
			"templates/v.yaml": "# {{ toJson .Values }}\n" + cm("v"),
		}},
		{name: "coalesce warning then failure", files: map[string]string{
			"Chart.yaml":       chartYAML,
			"values.yaml":      "a: scalar\n",
			"values/1.yaml":    "a: {b: 1}\n",
			"templates/f.yaml": `{{ fail "boom" }}`,
		}},
		{name: "deprecated chart fails", files: map[string]string{"Chart.yaml": chartYAML + "deprecated: true\n", "templates/f.yaml": `{{ fail "boom" }}`}},
		{name: "schema failure", files: map[string]string{
			"Chart.yaml":         chartYAML,
			"values.yaml":        "n: x\n",
			"values.schema.json": `{"type": "object", "properties": {"n": {"type": "integer"}}}`,
		}},
		{name: "required", files: map[string]string{"Chart.yaml": chartYAML, "templates/r.yaml": `{{ required "x must be set" .Values.x }}`}},
		{name: "nil pointer", files: map[string]string{"Chart.yaml": chartYAML, "templates/n.yaml": "{{ .Values.a.b.c }}\n"}},
		{name: "invalid YAML", files: map[string]string{"Chart.yaml": chartYAML, "templates/y.yaml": "kind: [\n"}},
		{name: "missing dependency", files: map[string]string{"Chart.yaml": chartYAML + "dependencies:\n- name: lib\n  version: 1.0.0\n  repository: file://../lib\n"}},
		{name: "library chart", files: map[string]string{"Chart.yaml": chartYAML + "type: library\n"}},
		{name: "values file unparsable", files: map[string]string{"Chart.yaml": chartYAML, "values/1.yaml": "a: [\n"}},
		{name: "subchart condition and import-values", files: map[string]string{
			"Chart.yaml": chartYAML + "dependencies:\n- name: one\n  version: 0.1.0\n  condition: one.enabled\n  import-values: [{child: exported, parent: imported}]\n" +
				"- name: two\n  version: 0.1.0\n  condition: two.enabled\n",
			"values.yaml":                   "one: {enabled: true}\ntwo: {enabled: false}\n",
			"templates/p.yaml":              "# {{ toJson .Values.imported }}\n" + cm("p"),
			"charts/one/Chart.yaml":         "apiVersion: v2\nname: one\nversion: 0.1.0\n",
			"charts/one/values.yaml":        "exported: {k: v}\n",
			"charts/one/templates/one.yaml": cm("one"),
			"charts/two/Chart.yaml":         "apiVersion: v2\nname: two\nversion: 0.1.0\n",
			"charts/two/templates/two.yaml": cm("two"),
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeChart(t, tt.files)
			release := tt.release
			if release == "" {
				release = "el-c"
			}
			files, _ := filepath.Glob(filepath.Join(dir, "values/*.yaml"))
			args := []string{"template", release, dir}
			for _, f := range files {
				args = append(args, "-f", f)
			}
			for _, kv := range tt.setString {
				args = append(args, "--set-string", kv)
			}
			stdout, stderr, failed := helmRun(t, helm, args...)
			got := New("").Template(t.Context(), dir, release, files, tt.setString)
			if (got.Err != nil) != failed {
				t.Fatalf("error %v, helm failed %v: %s", got.Err, failed, stderr)
			}
			if failed {
				if want := strings.TrimSpace(stderr); got.Stderr != want {
					t.Errorf("stderr:\n%s\nhelm:\n%s", got.Stderr, want)
				}
			} else if string(got.Stdout) != stdout {
				t.Errorf("stdout:\n%s\nhelm:\n%s", got.Stdout, stdout)
			}
		})
	}
}

// TestTemplatePanic: a Helm panic outside the template engine fails the render, not the process,
// as it failed only the helm process.
func TestTemplatePanic(t *testing.T) {
	dir := writeChart(t, map[string]string{
		"Chart.yaml":            chartYAML + "dependencies:\n- name: sub\n  version: 0.1.0\n  import-values: [{child: data}]\n",
		"charts/sub/Chart.yaml": "apiVersion: v2\nname: sub\nversion: 0.1.0\n",
	})
	got := New("").Template(t.Context(), dir, "el-c", nil, nil)
	if got.Err == nil || !strings.HasPrefix(got.Stderr, "Error: panic: interface conversion") {
		t.Errorf("got %v: %q, want the panic as the error", got.Err, got.Stderr)
	}
}

// TestLintMatchesHelm lints charts with Lint and with the helm 3.18.4 binary, as the validator ran
// it: the trimmed combined output and the outcome must match.
func TestLintMatchesHelm(t *testing.T) {
	helm := helm3184(t)
	for _, tt := range []struct {
		name  string
		files map[string]string // empty: no Chart.yaml
	}{
		{name: "clean", files: map[string]string{"Chart.yaml": chartYAML, "templates/a.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: a\n"}},
		{name: "template error", files: map[string]string{"Chart.yaml": chartYAML, "templates/a.yaml": "{{ .Values.a.b.c }}\n"}},
		{name: "fail and required log", files: map[string]string{
			"Chart.yaml":       chartYAML,
			"templates/f.yaml": `{{ required "x must be set" .Values.x }}{{ fail "guard" }}`,
			"templates/y.yaml": "kind: [\n",
		}},
		{name: "deprecated API", files: map[string]string{
			"Chart.yaml":       chartYAML,
			"templates/p.yaml": "apiVersion: flowcontrol.apiserver.k8s.io/v1beta3\nkind: FlowSchema\nmetadata:\n  name: p\n",
		}},
		{name: "set-string reaches the chart", files: map[string]string{"Chart.yaml": chartYAML, "templates/r.yaml": "# {{ required \"hubName must be set\" .Values.hubName }}\nkind: x\n"}},
		{name: "no Chart.yaml", files: map[string]string{"templates/a.yaml": "kind: x\n"}},
		{name: "invalid Chart.yaml", files: map[string]string{"Chart.yaml": "apiVersion: v2\nname: c\nversion: notsemver\n"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeChart(t, tt.files)
			set := []string{"hubName=acm-dc1", "gitRepo=https://example.com/r.git"}
			var buf bytes.Buffer
			cmd := exec.CommandContext(t.Context(), helm, "lint", dir, "--set-string", set[0], "--set-string", set[1])
			cmd.Stdout, cmd.Stderr = &buf, &buf
			failed := cmd.Run() != nil
			got, err := New("").Lint(dir, set)
			if (err != nil) != failed {
				t.Errorf("error %v, helm failed %v", err, failed)
			}
			if want := strings.TrimSpace(buf.String()); got != want {
				t.Errorf("output:\n%s\nhelm:\n%s", got, want)
			}
		})
	}
}
