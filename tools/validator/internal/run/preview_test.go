package run

import (
	"cmp"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/checks"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

// TestPreview runs one element for one fleet file with --evaluate, as make preview does, on a copy of
// the conformance fixture.
func TestPreview(t *testing.T) {
	helm := testenv.Helm(t)
	repo, _ := filepath.Abs("../../../..")
	root := t.TempDir()
	for _, name := range []string{"conformance", "other"} {
		dir := filepath.Join(root, "stack", name)
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(repo, "tools/validator/internal/chart/testdata/element"))); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Chart.yaml"), []byte(fixtureChart(t, name)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for rel, body := range map[string]string{"values.yaml": "policyNamespace: policy\n", "fleet/c.yaml": "revision: main\n", "fleet/d.yaml": "revision: main\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opts := Options{
		RepoRoot:     root,
		StackDir:     filepath.Join(root, "stack"),
		LifecycleDir: filepath.Join(root, "lifecycle"),
		ValuesDir:    filepath.Join(root, "values"),
		FixturesDir:  filepath.Join(root, "fleet"),
		HelmBin:      helm,
		Only:         []string{"RENDER000", "POLICY081"},
		Logger:       slog.New(slog.DiscardHandler),
		RenderDir:    filepath.Join(root, "out"),
		Element:      "conformance",
		Cluster:      "c",
		Evaluate:     true,
	}
	res, err := Run(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 0 {
		t.Errorf("findings %+v", res.Findings)
	}
	var files []string
	_ = filepath.WalkDir(opts.RenderDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(opts.RenderDir, path)
			files = append(files, rel)
		}
		return err
	})
	if want := []string{"c/conformance.evaluated.yaml", "c/conformance.yaml"}; !slices.Equal(files, want) {
		t.Fatalf("wrote %v, want %v", files, want)
	}
	evaluated, _ := os.ReadFile(filepath.Join(opts.RenderDir, "c/conformance.evaluated.yaml"))
	for _, want := range []string{
		"---\n# config-rawlist (musthave)\napiVersion: v1\ndata:\n  value: x\nkind: ConfigMap\n", // raw, resolved by Helm
		"# gates-version (mustnothave)\napiVersion: config.openshift.io/v1\n",                    // no ACM template
		"# install-my-operator-ns (musthave)\n",                                                  // the operator's namespace
		"# config-pair (musthave, looks up an object the cluster lacks: as rendered)\n",          // fromConfigMap of a missing ConfigMap
	} {
		if !strings.Contains(string(evaluated), want) {
			t.Errorf("evaluated objects lack %q:\n%s", want, evaluated)
		}
	}

	for _, bad := range []Options{{Element: "nope"}, {Cluster: "nope"}} {
		o := opts
		o.Element, o.Cluster, o.RenderDir = cmp.Or(bad.Element, opts.Element), cmp.Or(bad.Cluster, opts.Cluster), ""
		if _, err := Run(t.Context(), o); err == nil || !strings.Contains(err.Error(), "nope") {
			t.Errorf("%+v: err %v, want an unknown name error", bad, err)
		}
	}
}

// TestElementSchemas runs POLICY081 on an element whose converter looks up a kind the validator does
// not know: it fails until the element's schemas/ declares the kind, and a malformed schemas/ is a
// warning.
func TestElementSchemas(t *testing.T) {
	helm := testenv.Helm(t)
	repo, _ := filepath.Abs("../../../..")
	root := t.TempDir()
	dir := filepath.Join(root, "stack", "conformance")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(repo, "tools/validator/internal/chart/testdata/element"))); err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("stack/conformance/Chart.yaml", fixtureChart(t, "conformance"))
	write("values.yaml", "policyNamespace: policy\n")
	write("fleet/c.yaml", "revision: main\n")
	write("stack/conformance/converters/config/pool.yaml", `apiVersion: v1
kind: ConfigMap
metadata:
  name: pool
  namespace: default
data:
  pools: '{{ "{{" }} len (lookup "machineconfiguration.openshift.io/v1" "MachineConfigPool" "" "").items {{ "}}" }}'
`)
	opts := Options{
		RepoRoot:     root,
		StackDir:     filepath.Join(root, "stack"),
		LifecycleDir: filepath.Join(root, "lifecycle"),
		ValuesDir:    filepath.Join(root, "values"),
		FixturesDir:  filepath.Join(root, "fleet"),
		HelmBin:      helm,
		Only:         []string{"POLICY081"},
		Logger:       slog.New(slog.DiscardHandler),
	}
	res, err := Run(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 1 || !strings.Contains(res.Findings[0].Message, "schemas/") {
		t.Fatalf("undeclared kind: want one POLICY081 pointing at schemas/, got %+v", res.Findings)
	}

	write("stack/conformance/schemas/machineconfigpools.machineconfiguration.openshift.io.yaml", `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: machineconfigpools.machineconfiguration.openshift.io
spec:
  group: machineconfiguration.openshift.io
  names: {kind: MachineConfigPool, plural: machineconfigpools}
  scope: Cluster
  versions: [{name: v1, served: true, storage: true}]
`)
	if res, err = Run(t.Context(), opts); err != nil || len(res.Findings) != 0 {
		t.Fatalf("declared kind: want no findings, got %+v %v", res.Findings, err)
	}

	// A schemas/ that does not load is a warning, and the element resolves without it.
	for _, bad := range []string{"kind: ConfigMap\n", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: x}\n"} {
		write("stack/conformance/schemas/bad.yaml", bad)
		res, err = Run(t.Context(), opts)
		if err != nil {
			t.Fatal(err)
		}
		var warned bool
		for _, f := range res.Findings {
			warned = warned || f.Severity == checks.SevWarning && strings.Contains(f.Message, "schemas/ ignored")
		}
		if !warned || len(res.Findings) != 2 {
			t.Fatalf("%q: want the schemas/ warning and the lookup failure, got %+v", bad, res.Findings)
		}
	}
	opts.Only = []string{"RENDER000"}
	if res, err = Run(t.Context(), opts); err != nil || len(res.Findings) != 0 {
		t.Fatalf("POLICY081 skipped: want nothing about schemas/, got %+v %v", res.Findings, err)
	}
}

// TestPreviewObjects runs make preview's --objects: a skipObject guard on an empty cluster, then on
// one holding the object it waits for, given as a kind: List, and a lookup of a kind only an
// --objects object declares.
func TestPreviewObjects(t *testing.T) {
	helm := testenv.Helm(t)
	repo, _ := filepath.Abs("../../../..")
	root := t.TempDir()
	if err := os.CopyFS(filepath.Join(root, "stack", "conformance"), os.DirFS(filepath.Join(repo, "tools/validator/internal/chart/testdata/element"))); err != nil {
		t.Fatal(err)
	}
	for rel, body := range map[string]string{
		"stack/conformance/Chart.yaml": fixtureChart(t, "conformance"),
		"values.yaml":                  "policyNamespace: policy\n",
		"fleet/c.yaml":                 "revision: main\n",
		"stack/conformance/converters/config/guarded.yaml": `apiVersion: v1
kind: ConfigMap
metadata:
  name: guarded
  namespace: default
data:
  v: '{{ "{{" }} skipObject (not (lookup "v1" "ConfigMap" "default" "src")) {{ "}}" }}{{ "{{" }} len (lookup "machineconfiguration.openshift.io/v1" "MachineConfigPool" "" "").items {{ "}}" }}'
`,
		"objects.yaml": `apiVersion: v1
kind: List
items:
  - {apiVersion: v1, kind: ConfigMap, metadata: {name: src, namespace: default}}
  - {apiVersion: machineconfiguration.openshift.io/v1, kind: MachineConfigPool, metadata: {name: worker}}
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
	opts := Options{
		RepoRoot:     root,
		StackDir:     filepath.Join(root, "stack"),
		LifecycleDir: filepath.Join(root, "lifecycle"),
		ValuesDir:    filepath.Join(root, "values"),
		FixturesDir:  filepath.Join(root, "fleet"),
		HelmBin:      helm,
		Only:         []string{"RENDER000", "POLICY081"},
		Logger:       slog.New(slog.DiscardHandler),
		RenderDir:    filepath.Join(root, "out"),
		Evaluate:     true,
	}
	evaluated := func() string {
		t.Helper()
		res, err := Run(t.Context(), opts)
		if err != nil || len(res.Findings) != 0 {
			t.Fatalf("findings %+v, err %v", res.Findings, err)
		}
		data, err := os.ReadFile(filepath.Join(opts.RenderDir, "c/conformance.evaluated.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// Skipped before the MachineConfigPool lookup runs, so its unknown kind never fails.
	empty := evaluated()
	for _, want := range []string{"# 1 object skipped by skipObject\n", "# config-guarded (musthave, skipped by skipObject): ConfigMap guarded\n"} {
		if !strings.Contains(empty, want) {
			t.Errorf("empty cluster: lacks %q:\n%s", want, empty)
		}
	}
	opts.Objects = filepath.Join(root, "objects.yaml")
	held := evaluated()
	if strings.Contains(held, "skipped") || !strings.Contains(held, "# config-guarded (musthave)\napiVersion: v1\ndata:\n  v: \"1\"\n") {
		t.Errorf("with --objects: want guarded resolved with one MachineConfigPool:\n%s", held)
	}
	opts.Objects = filepath.Join(root, "absent.yaml")
	if _, err := Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "--objects") {
		t.Errorf("missing --objects: want an error, got %v", err)
	}
}

// TestExpect runs a test case as make test-element and the validate pass do: --expect, alone
// (--only POLICY084) or with POLICY081, both on the element's schemas/.
func TestExpect(t *testing.T) {
	helm := testenv.Helm(t)
	repo, _ := filepath.Abs("../../../..")
	root := t.TempDir()
	if err := os.CopyFS(filepath.Join(root, "stack", "conformance"), os.DirFS(filepath.Join(repo, "tools/validator/internal/chart/testdata/element"))); err != nil {
		t.Fatal(err)
	}
	cases := filepath.Join(root, "stack/conformance/tests")
	for rel, body := range map[string]string{
		"stack/conformance/Chart.yaml": fixtureChart(t, "conformance"),
		"values.yaml":                  "policyNamespace: policy\n",
		"fleet/test.yaml":              "revision: main\n",
		"stack/conformance/tests/pass/expected.yaml": "- objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: a}}\n" +
			"- objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: pool}, data: {pools: '0'}}\n",
		// A kind only the element's schemas/ declares, which every mode resolves with.
		"stack/conformance/converters/config/pool.yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: pool\n  namespace: default\ndata:\n  pools: '{{ \"{{\" }} len (lookup \"machineconfiguration.openshift.io/v1\" \"MachineConfigPool\" \"\" \"\").items {{ \"}}\" }}'\n",
		"stack/conformance/schemas/mcp.yaml":            "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: machineconfigpools.machineconfiguration.openshift.io}\nspec: {group: machineconfiguration.openshift.io, names: {kind: MachineConfigPool}, scope: Cluster, versions: [{name: v1, served: true}]}\n",
		"stack/conformance/tests/fail/expected.yaml":    "- objectDefinition: {apiVersion: v1, kind: ConfigMap, metadata: {name: zz}}\n",
	} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, only := range [][]string{{"POLICY084"}, {"RENDER000", "POLICY081", "POLICY084"}} {
		for name, want := range map[string]int{"pass": 0, "fail": 1} {
			res, err := Run(t.Context(), Options{
				RepoRoot:     root,
				StackDir:     filepath.Join(root, "stack"),
				LifecycleDir: filepath.Join(root, "lifecycle"),
				ValuesDir:    filepath.Join(root, "values"),
				FixturesDir:  filepath.Join(root, "fleet"),
				HelmBin:      helm,
				Element:      "conformance",
				Only:         only,
				Expect:       filepath.Join(cases, name),
				Logger:       slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Findings) != want || want == 1 && res.Findings[0].Message != "ConfigMap zz (musthave): not applied" {
				t.Errorf("%v %s: want %d POLICY084, got %+v", only, name, want, res.Findings)
			}
		}
	}
}
