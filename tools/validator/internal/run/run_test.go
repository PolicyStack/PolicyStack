package run

import (
	"cmp"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/acmtemplates"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/chart"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/checks"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/fixtures"
)

func TestBuildPairs(t *testing.T) {
	a, b := &chart.Element{ChartName: "a"}, &chart.Element{ChartName: "b"}
	lc := []*chart.Element{{ChartName: "lifecycle"}}
	spoke := &fixtures.Cluster{Name: "spoke"}
	built := &fixtures.Cluster{Name: "built", Hub: "acm-dc1"}
	retired := &fixtures.Cluster{Name: "retired", Hub: "acm-dc1", State: "absent"}
	hub := &fixtures.Cluster{Name: "acm-dc1"}
	clusters := []*fixtures.Cluster{spoke, built, retired, hub}

	tests := []struct {
		name      string
		elements  []*chart.Element
		lifecycle []*chart.Element
		clusters  []*fixtures.Cluster
		want      []string // "<element>/<cluster>", "+fleet" when the fleet file is appended
	}{
		{
			name:      "lifecycle only for clusters that set hub",
			elements:  []*chart.Element{a, b},
			lifecycle: lc,
			clusters:  clusters,
			want: []string{
				"a/spoke", "a/built", "a/retired", "a/acm-dc1",
				"b/spoke", "b/built", "b/retired", "b/acm-dc1",
				"lifecycle/built+fleet", "lifecycle/retired+fleet",
			},
		},
		{
			name:     "no lifecycle chart",
			elements: []*chart.Element{a},
			clusters: clusters,
			want:     []string{"a/spoke", "a/built", "a/retired", "a/acm-dc1"},
		},
		{
			name:      "no element",
			lifecycle: lc,
			clusters:  clusters,
			want:      []string{"lifecycle/built+fleet", "lifecycle/retired+fleet"},
		},
		{
			name:      "no cluster sets hub",
			elements:  []*chart.Element{a},
			lifecycle: lc,
			clusters:  []*fixtures.Cluster{spoke, hub},
			want:      []string{"a/spoke", "a/acm-dc1"},
		},
		{name: "no clusters", elements: []*chart.Element{a}, lifecycle: lc},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, p := range buildPairs(tt.elements, tt.lifecycle, tt.clusters) {
				s := p.el.ChartName + "/" + p.cl.Name
				if p.fleetValues {
					s += "+fleet"
				}
				got = append(got, s)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValueFiles(t *testing.T) {
	opts := Options{ExtraValues: []string{"/extra/values.yaml"}}
	cl := &fixtures.Cluster{Name: "built", Hub: "acm-dc1", SourceFile: "/fleet/built.yaml"}
	cascadeFiles := []string{"/el/values.yaml", "/repo/values.yaml", "/repo/values/clusters/built.yaml"}

	tests := []struct {
		name string
		p    pair
		want []string
	}{
		{
			name: "element ends with ExtraValues",
			p:    pair{el: &chart.Element{ChartName: "a"}, cl: cl},
			want: append(slices.Clone(cascadeFiles), "/extra/values.yaml"),
		},
		{
			name: "lifecycle ends with the fleet file, without ExtraValues",
			p:    pair{el: &chart.Element{ChartName: "lifecycle"}, cl: cl, fleetValues: true},
			want: append(slices.Clone(cascadeFiles), "/fleet/built.yaml"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := valueFiles(slices.Clone(cascadeFiles), opts, tt.p); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSelectEngine(t *testing.T) {
	hcp, hive := &chart.Element{StackKey: "hypershift"}, &chart.Element{StackKey: "hive"}
	engines := []*chart.Element{hcp, hive}
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	defaults := write("values.yaml", "install:\n  engine: hypershift\n")
	aws := write("aws.yaml", "install:\n  engine: hive\n")
	other := write("other.yaml", "install:\n  platform: KubeVirt\nstack: {}\n")
	unknown := write("unknown.yaml", "install:\n  engine: siteconfig\n")
	tests := []struct {
		name  string
		files []string
		want  *chart.Element
	}{
		{"chart default", []string{defaults, other}, hcp},
		{"layer selects", []string{defaults, aws, other}, hive},
		{"later layer wins", []string{defaults, aws, write("back.yaml", "install:\n  engine: hypershift\n")}, hcp},
		{"missing file skipped", []string{defaults, aws, filepath.Join(dir, "absent.yaml")}, hive},
		{"unknown engine falls back to the first", []string{defaults, unknown}, hcp},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := selectEngine(engines, tt.files); got != tt.want {
				t.Errorf("got %q, want %q", got.StackKey, tt.want.StackKey)
			}
		})
	}
}

func TestSetString(t *testing.T) {
	el := &chart.Element{ChartName: "upgrade"}
	tests := []struct {
		name string
		p    pair
		want []string
	}{
		{"neither set", pair{el: el, cl: &fixtures.Cluster{}}, nil},
		{"version only", pair{el: el, cl: &fixtures.Cluster{Version: "4.20.12"}}, []string{"version=4.20.12"}},
		{"channel only", pair{el: el, cl: &fixtures.Cluster{Channel: "stable-4.20"}}, []string{"channel=stable-4.20"}},
		{"both", pair{el: el, cl: &fixtures.Cluster{Version: "4.20.12", Channel: "stable-4.20"}}, []string{"version=4.20.12", "channel=stable-4.20"}},
		{
			name: "lifecycle reads the fleet file instead",
			p:    pair{el: &chart.Element{ChartName: "lifecycle"}, cl: &fixtures.Cluster{Version: "4.20.12"}, fleetValues: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := setString(tt.p); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestWriteRender(t *testing.T) {
	spoke := &fixtures.Cluster{Name: "x", SourceFile: "/fx/x.yaml"}
	hub := &fixtures.Cluster{Name: "x", SourceFile: "/fx/hubs/x.yaml"}
	el := &chart.Element{ChartName: "a"}
	type write struct {
		p      pair
		out    string
		failed *checks.Finding
	}
	tests := []struct {
		name        string
		fixturesDir string
		writes      []write
		want        map[string]string
	}{
		{
			name:   "spoke",
			writes: []write{{p: pair{el: el, cl: spoke}, out: "kind: Policy\n"}},
			want:   map[string]string{"x/a.yaml": "kind: Policy\n"},
		},
		{
			name: "hub and spoke share a name",
			writes: []write{
				{p: pair{el: el, cl: spoke}, out: "spoke\n"},
				{p: pair{el: el, cl: hub}, out: "hub\n"},
			},
			want: map[string]string{"x/a.yaml": "spoke\n", "hubs/x/a.yaml": "hub\n"},
		},
		{
			name:   "lifecycle",
			writes: []write{{p: pair{el: &chart.Element{ChartName: "lifecycle"}, cl: spoke, fleetValues: true}, out: "l\n"}},
			want:   map[string]string{"x/lifecycle.yaml": "l\n"},
		},
		{
			name: "empty render writes nothing",
			writes: []write{
				{p: pair{el: el, cl: spoke}, out: ""},
				{p: pair{el: el, cl: hub}, out: "\n \n"},
			},
			want: map[string]string{},
		},
		{
			name: "failure as comments without the tree's paths",
			writes: []write{{p: pair{el: el, cl: spoke}, out: "ignored", failed: &checks.Finding{
				Message: "boom in /repo/stack/a/values.yaml\nand /fx/x.yaml",
			}}},
			want: map[string]string{"x/a.yaml": "# RENDER000: boom in stack/a/values.yaml\n# and x.yaml\n"},
		},
		{
			name:        "relative fixtures dir with trailing slash",
			fixturesDir: "fleet/",
			writes:      []write{{p: pair{el: el, cl: &fixtures.Cluster{Name: "h", SourceFile: "fleet/hubs/h.yaml"}}, out: "h\n"}},
			want:        map[string]string{"hubs/h/a.yaml": "h\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := Options{RepoRoot: "/repo", FixturesDir: cmp.Or(tt.fixturesDir, "/fx"), RenderDir: t.TempDir()}
			for _, w := range tt.writes {
				if err := writeRender(opts, w.p, []byte(w.out), w.failed); err != nil {
					t.Fatal(err)
				}
			}
			got := map[string]string{}
			err := filepath.WalkDir(opts.RenderDir, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				b, err := os.ReadFile(path)
				rel, _ := filepath.Rel(opts.RenderDir, path)
				got[filepath.ToSlash(rel)] = string(b)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDedupe(t *testing.T) {
	layer := checks.Finding{RuleID: "POLICY080", Element: "a", File: "/v/prod.yaml", Line: 4, Message: "m"}
	perCluster := checks.Finding{RuleID: "POLICY001", Element: "a", Cluster: "x", Message: "m"}
	other := perCluster
	other.Cluster = "y"
	got := dedupe([]checks.Finding{layer, perCluster, layer, other, perCluster, layer})
	if want := []checks.Finding{layer, perCluster, other}; !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestDependencyFailure(t *testing.T) {
	const chartYAML = "apiVersion: v2\nname: a\nversion: 0.1.0\ndependencies:\n  - name: policy-library\n    version: ^4.0.0\n    repository: file://../../lib/policy-library\n"
	tests := []struct {
		name     string
		archive  string // in stack/a/charts
		only     string
		want     []string // findings, "<rule> <element> <file>"
		rendered bool     // stack/a is rendered
	}{
		{
			name:    "stale archive is not rendered",
			archive: "policy-library-3.3.0.tgz",
			only:    "RENDER000",
			want:    []string{"RENDER000 a stack/a/Chart.yaml"},
		},
		{name: "no archive", only: "RENDER000", want: []string{"RENDER000 a stack/a/Chart.yaml"}},
		{name: "RENDER000 not run", archive: "policy-library-3.3.0.tgz", only: "POLICY081"},
		// The library changes without a version change, so a matching archive is no reason to skip.
		{name: "matching archive is not trusted", archive: "policy-library-4.0.0.tgz", only: "RENDER000", want: []string{"RENDER000 a stack/a/Chart.yaml"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			log := filepath.Join(root, "helm.log")
			write := func(rel, body string, mode os.FileMode) {
				p := filepath.Join(root, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			// A helm whose dependency update fails for stack/a, as for a missing lib/policy-library.
			write("helm", "#!/bin/sh\necho \"$*\" >> "+log+"\ncase \"$1 $4\" in dependency\\ */stack/a) echo 'Error: chart not found' >&2; exit 1;; esac\nexit 0\n", 0o755)
			write("stack/a/Chart.yaml", chartYAML, 0o644)
			write("stack/a/values.yaml", "stack:\n  a:\n    enabled: true\n", 0o644)
			write("stack/b/Chart.yaml", "apiVersion: v2\nname: b\nversion: 0.1.0\n", 0o644)
			write("stack/b/values.yaml", "stack:\n  b:\n    enabled: true\n", 0o644)
			write("values.yaml", "policyNamespace: policies\n", 0o644)
			write("fleet/c.yaml", "revision: main\n", 0o644)
			if tt.archive != "" {
				write("stack/a/charts/"+tt.archive, "", 0o644)
			}
			res, err := Run(t.Context(), Options{
				RepoRoot:     root,
				StackDir:     filepath.Join(root, "stack"),
				LifecycleDir: filepath.Join(root, "lifecycle"),
				ValuesDir:    filepath.Join(root, "values"),
				FixturesDir:  filepath.Join(root, "fleet"),
				HelmBin:      filepath.Join(root, "helm"),
				RenderDir:    filepath.Join(root, "rd"),
				Only:         []string{tt.only},
				Logger:       slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatal(err)
			}
			// A failed fetch is written into the render, so a render diff shows a failure, not a deletion.
			out, _ := os.ReadFile(filepath.Join(root, "rd/c/a.yaml"))
			if failed := strings.HasPrefix(string(out), "# RENDER000: dependencies not fetched"); failed == tt.rendered {
				t.Errorf("render of a = %q, want RENDER000 comment = %v", out, !tt.rendered)
			}
			var got []string
			for _, f := range res.Findings {
				rel, _ := filepath.Rel(root, f.File)
				got = append(got, f.RuleID+" "+f.Element+" "+rel)
				if !strings.Contains(f.Message, "Error: chart not found") {
					t.Errorf("message %q does not carry helm's error", f.Message)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("findings %q, want %q", got, tt.want)
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(calls), "template b-c "+filepath.Join(root, "stack/b")) {
				t.Errorf("b not rendered:\n%s", calls)
			}
			if got := strings.Contains(string(calls), "template a-c "); got != tt.rendered {
				t.Errorf("a rendered = %v, want %v:\n%s", got, tt.rendered, calls)
			}
		})
	}
}

// TestFleetIssueReportedOnce checks that a fleet file issue is one POLICY050, not one per element
// and lifecycle pair.
func TestFleetIssueReportedOnce(t *testing.T) {
	for _, hub := range []string{"", "hub: acm-dc1\n"} {
		t.Run("hub="+strings.TrimSpace(hub), func(t *testing.T) {
			root := t.TempDir()
			write := func(rel, body string, mode os.FileMode) {
				p := filepath.Join(root, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("helm", "#!/bin/sh\nexit 0\n", 0o755)
			for _, el := range []string{"stack/a", "stack/b", "lifecycle"} {
				name := filepath.Base(el)
				write(el+"/Chart.yaml", "apiVersion: v2\nname: "+name+"\nversion: 0.1.0\n", 0o644)
				write(el+"/values.yaml", "stack:\n  "+name+":\n    enabled: true\n", 0o644)
			}
			write("values.yaml", "policyNamespace: policies\n", 0o644)
			write("fleet/c.yaml", "revision: main\n"+hub+"valueFiles: [environments/prd.yaml]\n", 0o644)
			write("fleet/hubs/acm-dc1.yaml", "revision: main\n", 0o644)
			res, err := Run(t.Context(), Options{
				RepoRoot:     root,
				StackDir:     filepath.Join(root, "stack"),
				LifecycleDir: filepath.Join(root, "lifecycle"),
				ValuesDir:    filepath.Join(root, "values"),
				FixturesDir:  filepath.Join(root, "fleet"),
				HelmBin:      filepath.Join(root, "helm"),
				Only:         []string{"POLICY050"},
				Logger:       slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatal(err)
			}
			want := []checks.Finding{{
				RuleID: "POLICY050", Severity: checks.SevError, Cluster: "c",
				Message: `invalid fleet file: valueFiles "environments/prd.yaml": not a file under values/`,
				File:    filepath.Join(root, "fleet/c.yaml"),
			}}
			if !slices.Equal(res.Findings, want) {
				t.Errorf("got %+v, want %+v", res.Findings, want)
			}
		})
	}
}

// TestPolicy051Wiring runs the check through Run: registration, the fleet files it reads, and that a
// retired or import-only cluster does not count.
func TestPolicy051Wiring(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string, mode os.FileMode) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("helm", "#!/bin/sh\nexit 0\n", 0o755)
	write("lifecycle/Chart.yaml", "apiVersion: v2\nname: lifecycle\nversion: 0.1.0\n", 0o644)
	write("lifecycle/values.yaml", "stack:\n  siteconfig:\n    enabled: true\n", 0o644)
	write("values.yaml", "policyNamespace: policies\n", 0o644)
	nodes := "install:\n  siteconfig:\n    nodes:\n      h:\n        bootMACAddress: \"00:11:22:33:44:55\"\n        bmcAddress: redfish-virtualmedia://10.0.0.1/s\n"
	write("fleet/a.yaml", "revision: main\nhub: acm-dc1\n"+nodes, 0o644)
	write("fleet/b.yaml", "revision: main\nhub: acm-dc1\n"+nodes, 0o644)
	write("fleet/c.yaml", "revision: main\nhub: acm-dc1\nstate: absent\n"+nodes, 0o644)
	write("fleet/d.yaml", "revision: main\n", 0o644)
	write("fleet/hubs/acm-dc1.yaml", "revision: main\n", 0o644)
	res, err := Run(t.Context(), Options{
		RepoRoot:     root,
		StackDir:     filepath.Join(root, "stack"),
		LifecycleDir: filepath.Join(root, "lifecycle"),
		ValuesDir:    filepath.Join(root, "values"),
		FixturesDir:  filepath.Join(root, "fleet"),
		HelmBin:      filepath.Join(root, "helm"),
		Only:         []string{"POLICY051"},
		Logger:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 2 {
		t.Fatalf("got %+v, want MAC and BMC findings on b", res.Findings)
	}
	for _, f := range res.Findings {
		if f.Cluster != "b" || f.RuleID != "POLICY051" {
			t.Errorf("finding %+v", f)
		}
	}
}

// TestV3Chart checks that a policy-library 3.x chart loads and renders beside a 4.0 chart, so Render
// Diff can load a revision pinned before 4.0. Its schema fails the render, which RENDER000 reports.
func TestV3Chart(t *testing.T) {
	root := t.TempDir()
	log := filepath.Join(root, "helm.log")
	write := func(rel, body string, mode os.FileMode) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("helm", "#!/bin/sh\necho \"$*\" >> "+log+"\nexit 0\n", 0o755)
	for _, name := range []string{"old", "new"} {
		write("stack/"+name+"/Chart.yaml", "apiVersion: v2\nname: "+name+"\nversion: 0.1.0\n", 0o644)
		write("stack/"+name+"/converters/flat.yaml", "kind: ConfigMap\n", 0o644)
	}
	write("stack/old/values.yaml", `stack:
  old:
    enabled: true
    toggles: {cm: true}
    policies:
      - name: install
    configPolicies:
      - name: cm
        policyRef: install
        remediationAction: enforce
        templateNames: [flat]
`, 0o644)
	write("stack/new/values.yaml", "stack:\n  new:\n    enabled: true\n", 0o644)
	write("values.yaml", "policyNamespace: policies\n", 0o644)
	write("values/x.yaml", "stack:\n  old:\n    toggles: {cm: false}\n", 0o644)
	write("fleet/c.yaml", "revision: main\n", 0o644)
	res, err := Run(t.Context(), Options{
		RepoRoot:     root,
		StackDir:     filepath.Join(root, "stack"),
		LifecycleDir: filepath.Join(root, "lifecycle"),
		ValuesDir:    filepath.Join(root, "values"),
		FixturesDir:  filepath.Join(root, "fleet"),
		HelmBin:      filepath.Join(root, "helm"),
		Only:         []string{"RENDER000"},
		Logger:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Findings) != 0 {
		t.Errorf("findings %+v", res.Findings)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(calls), "template old-c "+filepath.Join(root, "stack/old")) {
		t.Errorf("old not rendered:\n%s", calls)
	}
}

func TestFilterRules(t *testing.T) {
	all := checks.All()
	tests := []struct {
		name       string
		only, skip []string
		want       []string // rule IDs kept; nil with wantErr
		wantErr    string
	}{
		{name: "all", want: ruleIDs(all)},
		{name: "only", only: []string{"POLICY081", "RENDER000"}, want: []string{"POLICY081", "RENDER000"}},
		{name: "skip", skip: []string{"POLICY080"}, want: slices.DeleteFunc(ruleIDs(all), func(id string) bool { return id == "POLICY080" })},
		{name: "only wins over skip", only: []string{"POLICY060"}, skip: []string{"POLICY060"}, want: []string{"POLICY060"}},
		{name: "unknown only", only: []string{"RENDER000", "POLICY81"}, wantErr: `--only: unknown rule ID "POLICY81"`},
		{name: "unknown skip", skip: []string{"policy080"}, wantErr: `--skip: unknown rule ID "policy080"`},
		{name: "retired skip ignored", skip: []string{"POLICY070", "POLICY032", "POLICY080"}, want: slices.DeleteFunc(ruleIDs(all), func(id string) bool { return id == "POLICY080" })},
		{name: "retired only ignored", only: []string{"POLICY084", "RENDER000"}, want: []string{"RENDER000"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := filterRules(all, Options{Only: tt.only, Skip: tt.skip, Logger: slog.New(slog.DiscardHandler)})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if ids := ruleIDs(got); !slices.Equal(ids, tt.want) {
				t.Errorf("got %v, want %v", ids, tt.want)
			}
		})
	}
}

// TestLoadCRDs: missing CRDs fail the run unless POLICY080 does not run.
func TestLoadCRDs(t *testing.T) {
	empty := t.TempDir()
	tests := []struct {
		name    string
		opts    Options
		wantErr bool
	}{
		{name: "no dir", opts: Options{}},
		{name: "skipped", opts: Options{CRDsDir: empty, Skip: []string{"POLICY080"}}},
		{name: "not selected", opts: Options{CRDsDir: empty, Only: []string{"RENDER000"}}},
		{name: "missing", opts: Options{CRDsDir: empty}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			crds, err := loadCRDs(tt.opts)
			if (err != nil) != tt.wantErr || crds != nil {
				t.Errorf("got %v, %v; want error %v and no CRDs", crds, err, tt.wantErr)
			}
		})
	}
}

// TestGeneratedValues checks that --all-on, then --enable, rank below ExtraValues, that the selector
// the ApplicationSet injects ranks above them, and that the generated files are removed after the run.
func TestGeneratedValues(t *testing.T) {
	const (
		allOnProfile = "stack:\n    a:\n        enabled: true\n        policies:\n            p:\n                enabled: true\n"
		enabled      = "stack:\n    a:\n        enabled: true\n"
		selector     = "selector:\n  matchExpressions:\n    name: {key: name, operator: In, values: [\"c\"]}\n"
	)
	tests := []struct {
		name   string
		allOn  bool
		enable []string
		want   []string // the generated files' content, lowest first
	}{
		{name: "neither"},
		{name: "all-on", allOn: true, want: []string{allOnProfile}},
		{name: "enable", enable: []string{"a"}, want: []string{enabled}},
		{name: "both", allOn: true, enable: []string{"a"}, want: []string{allOnProfile, enabled}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			log := filepath.Join(root, "helm.log")
			write := func(rel, body string, mode os.FileMode) {
				p := filepath.Join(root, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			// Logs each template call's -f files, then the content of each file outside root.
			write("helm", "#!/bin/sh\n[ \"$1\" = template ] || exit 0\nshift 3\nfiles=\nwhile [ $# -gt 0 ]; do [ \"$1\" = -f ] && files=\"$files $2\"; shift; done\n"+
				"echo \"$files\" >> "+log+"\nset -- $files\nfor f; do case $f in "+root+"/*) ;; *) cat \"$f\" >> "+log+";; esac; done\n", 0o755)
			write("stack/a/Chart.yaml", "apiVersion: v2\nname: a\nversion: 0.1.0\n", 0o644)
			write("stack/a/values.yaml", "stack:\n  a:\n    enabled: false\n    policies:\n      p:\n        enabled: false\n", 0o644)
			write("values.yaml", "policyNamespace: policies\n", 0o644)
			write("extra.yaml", "stack: {}\n", 0o644)
			write("fleet/c.yaml", "revision: main\n", 0o644)
			_, err := Run(t.Context(), Options{
				RepoRoot:     root,
				StackDir:     filepath.Join(root, "stack"),
				LifecycleDir: filepath.Join(root, "lifecycle"),
				ValuesDir:    filepath.Join(root, "values"),
				FixturesDir:  filepath.Join(root, "fleet"),
				HelmBin:      filepath.Join(root, "helm"),
				ExtraValues:  []string{filepath.Join(root, "extra.yaml")},
				AllOn:        tt.allOn,
				Enable:       tt.enable,
				Only:         []string{"RENDER000"},
				Logger:       slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatal(err)
			}
			calls, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			line, contents, _ := strings.Cut(string(calls), "\n")
			files := strings.Fields(line)
			n := len(tt.want)
			want := []string{filepath.Join(root, "stack/a/values.yaml"), filepath.Join(root, "values.yaml")}
			if len(files) != n+4 || !slices.Equal(files[:2], want) || files[n+2] != filepath.Join(root, "extra.yaml") {
				t.Fatalf("value files %q: want the cascade, %d generated, extra.yaml, the selector", files, n)
			}
			if got, want := contents, strings.Join(tt.want, "")+selector; got != want {
				t.Errorf("generated files:\n%s\nwant:\n%s", got, want)
			}
			for _, f := range append(files[2:n+2], files[n+3]) {
				if _, err := os.Stat(f); !os.IsNotExist(err) {
					t.Errorf("%s not removed: %v", f, err)
				}
			}
		})
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "values.yaml"), []byte("policyNamespace: policies\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), Options{RepoRoot: root, HelmBin: "true", Enable: []string{"nope"}, Logger: slog.New(slog.DiscardHandler)}); err == nil || !strings.Contains(err.Error(), "--enable nope: no such element") {
		t.Errorf("unknown element: %v", err)
	}
	// The sample element loads without IncludeSample when Enable names it.
	sample := filepath.Join(root, "sample")
	for name, body := range map[string]string{"Chart.yaml": "apiVersion: v2\nname: s\nversion: 0.1.0\n", "values.yaml": "stack:\n  s: {}\n"} {
		if err := os.MkdirAll(sample, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sample, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Run(t.Context(), Options{RepoRoot: root, SampleDir: sample, FixturesDir: root, HelmBin: "true", Enable: []string{"s"}, Logger: slog.New(slog.DiscardHandler)}); err != nil {
		t.Errorf("sample element: %v", err)
	}
}

// policy011Helm stands in for helm template: it renders Policy p for release a-c when a values file
// turns something on, depending on hub-a-c when a values file names hub and on ready-odf-c otherwise.
const policy011Helm = `#!/bin/sh
[ "$1" = template ] || exit 0
values=$(for f; do [ -f "$f" ] && cat "$f"; done)
echo "$values" | grep -q 'enabled: true' || exit 0
dep=ready-odf-c
echo "$values" | grep -q 'name: hub' && dep=hub-a-c
printf 'kind: Policy\nmetadata:\n  name: p-a-c\nspec:\n  dependencies:\n    - {kind: Policy, name: %s}\n' "$dep"
`

// TestPolicy011Wiring runs the check through Run: a missing element: target is reported only when a
// fleet file's render, --all-on included, holds the Policy naming it with that dependency.
func TestPolicy011Wiring(t *testing.T) {
	for _, tc := range []struct {
		name, clusterFile string
		allOn, want       bool
	}{
		{name: "disabled everywhere"},
		{name: "cluster file enables it", clusterFile: "stack:\n  a:\n    enabled: true\n", want: true},
		{name: "all-on", allOn: true, want: true},
		{name: "layer replaces the dependency", clusterFile: "stack:\n  a:\n    enabled: true\n    policies:\n      p:\n        dependencies:\n          - name: hub\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			write := func(rel, body string, mode os.FileMode) {
				p := filepath.Join(root, rel)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("helm", policy011Helm, 0o755)
			write("stack/a/Chart.yaml", "apiVersion: v2\nname: a\nversion: 0.1.0\n", 0o644)
			write("stack/a/values.yaml", "stack:\n  a:\n    enabled: false\n    policies:\n      p:\n        dependencies:\n          - name: ready\n            element: odf\n", 0o644)
			write("values.yaml", "policyNamespace: policies\n", 0o644)
			write("fleet/c.yaml", "revision: main\n", 0o644)
			if tc.clusterFile != "" {
				write("values/clusters/c.yaml", tc.clusterFile, 0o644)
			}
			res, err := Run(t.Context(), Options{
				RepoRoot:     root,
				StackDir:     filepath.Join(root, "stack"),
				LifecycleDir: filepath.Join(root, "lifecycle"),
				ValuesDir:    filepath.Join(root, "values"),
				FixturesDir:  filepath.Join(root, "fleet"),
				HelmBin:      filepath.Join(root, "helm"),
				AllOn:        tc.allOn,
				Only:         []string{"POLICY011"},
				Logger:       slog.New(slog.DiscardHandler),
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := len(res.Findings) == 1 && strings.Contains(res.Findings[0].Message, `names element "odf"`); got != tc.want || len(res.Findings) > 1 {
				t.Errorf("findings %+v, want reported=%v", res.Findings, tc.want)
			}
		})
	}
}

// runPolicy011 writes files (path to body, helm as the stand-in helm) to a new repository and runs
// POLICY011 on it with element, empty for every element.
func runPolicy011(t *testing.T, files map[string]string, element string) (Result, string) {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Run(t.Context(), Options{
		RepoRoot:     root,
		StackDir:     filepath.Join(root, "stack"),
		LifecycleDir: filepath.Join(root, "lifecycle"),
		ValuesDir:    filepath.Join(root, "values"),
		FixturesDir:  filepath.Join(root, "fleet"),
		HelmBin:      filepath.Join(root, "helm"),
		Element:      element,
		Only:         []string{"POLICY011"},
		Logger:       slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	return res, root
}

// policy011Repo is element a with policy p, which depends on q, and policy q, plus fleet/c.yaml.
var policy011Repo = map[string]string{
	"stack/a/Chart.yaml":  "apiVersion: v2\nname: a\nversion: 0.1.0\n",
	"stack/a/values.yaml": "stack:\n  a:\n    enabled: true\n    policies:\n      p:\n        dependencies:\n          - name: q\n        templates:\n          t: {}\n      q:\n        templates:\n          t2: {}\n",
	"values.yaml":         "policyNamespace: policies\n",
	"fleet/c.yaml":        "revision: main\n",
}

// TestPolicy011UnrenderedWiring: a rendered dependency on a policy that no render of the fleet file
// holds is a warning at the policy's entry, skipped with --element, which renders one element only.
// The stand-in helm renders p-a-c depending on q-a-c, and q-a-c when a values file says q-on.
func TestPolicy011UnrenderedWiring(t *testing.T) {
	const helm = `#!/bin/sh
[ "$1" = template ] || exit 0
values=$(for f; do [ -f "$f" ] && cat "$f"; done)
printf 'kind: Policy\nmetadata:\n  name: p-a-c\nspec:\n  dependencies:\n    - {kind: Policy, name: q-a-c}\n'
echo "$values" | grep -q 'q-on' && printf -- '---\nkind: Policy\nmetadata:\n  name: q-a-c\n'
exit 0
`
	for _, tc := range []struct {
		name, clusterFile, element string
		want                       bool
	}{
		{name: "q off", want: true},
		{name: "q on", clusterFile: "# q-on\n"},
		{name: "one element", element: "a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := maps.Clone(policy011Repo)
			files["helm"] = helm
			if tc.clusterFile != "" {
				files["values/clusters/c.yaml"] = tc.clusterFile
			}
			res, root := runPolicy011(t, files, tc.element)
			if !tc.want {
				if len(res.Findings) != 0 {
					t.Errorf("findings %+v, want none", res.Findings)
				}
				return
			}
			if len(res.Findings) != 1 {
				t.Fatalf("findings %+v, want one", res.Findings)
			}
			f := res.Findings[0]
			if f.Severity != checks.SevWarning || f.Cluster != "c" || !strings.Contains(f.Message, `policies.p: dependency "q-a-c"`) ||
				f.File != filepath.Join(root, "stack/a/values.yaml") || f.Line != 7 {
				t.Errorf("unexpected finding %+v", f)
			}
		})
	}
}

// TestPolicy011HubAndSpokeOfOneName: fleet/hubs/c.yaml and fleet/c.yaml are separate renders, so q
// rendered for the spoke does not satisfy the hub's p. The stand-in helm renders p-a-c depending on
// q-a-c for the hub's values file, and q-a-c for the spoke's.
func TestPolicy011HubAndSpokeOfOneName(t *testing.T) {
	files := maps.Clone(policy011Repo)
	files["helm"] = `#!/bin/sh
[ "$1" = template ] || exit 0
values=$(for f; do [ -f "$f" ] && cat "$f"; done)
echo "$values" | grep -q '# hub' && printf 'kind: Policy\nmetadata:\n  name: p-a-c\nspec:\n  dependencies:\n    - {kind: Policy, name: q-a-c}\n'
echo "$values" | grep -q '# spoke' && printf 'kind: Policy\nmetadata:\n  name: q-a-c\n'
exit 0
`
	files["fleet/c.yaml"] = "revision: main\nvalueFiles: [spoke.yaml]\n"
	files["fleet/hubs/c.yaml"] = "revision: main\nvalueFiles: [hub.yaml]\n"
	files["values/spoke.yaml"] = "# spoke\n"
	files["values/hub.yaml"] = "# hub\n"
	res, root := runPolicy011(t, files, "")
	if len(res.Findings) != 1 || res.Findings[0].Severity != checks.SevWarning || !strings.Contains(res.Findings[0].Message, `"q-a-c"`) {
		t.Fatalf("findings %+v, want the hub's warning on q-a-c (%s)", res.Findings, root)
	}
}

// TestPolicy011ExtraDependencyWiring: a template's kind Policy extraDependency on an element missing
// from stack/ is reported once the render holds it, like a policy's dependency.
func TestPolicy011ExtraDependencyWiring(t *testing.T) {
	files := map[string]string{
		"helm": `#!/bin/sh
[ "$1" = template ] || exit 0
printf 'kind: Policy\nmetadata:\n  name: p-a-c\nspec:\n  policy-templates:\n    - extraDependencies:\n        - {kind: Policy, name: ready-odf-c}\n'
`,
		"stack/a/Chart.yaml":  "apiVersion: v2\nname: a\nversion: 0.1.0\n",
		"stack/a/values.yaml": "stack:\n  a:\n    enabled: true\n    policies:\n      p:\n        templates:\n          t:\n            extraDependencies:\n              - {kind: Policy, name: ready, element: odf}\n",
		"values.yaml":         "policyNamespace: policies\n",
		"fleet/c.yaml":        "revision: main\n",
	}
	res, _ := runPolicy011(t, files, "")
	if len(res.Findings) != 1 || res.Findings[0].Severity != checks.SevError || !strings.Contains(res.Findings[0].Message, `names element "odf"`) {
		t.Fatalf("findings %+v, want the missing element error", res.Findings)
	}
}

// TestWriteEvaluated covers what the evaluated file says when nothing applies.
func TestWriteEvaluated(t *testing.T) {
	for name, tt := range map[string]struct {
		ev   checks.Evaluation
		want string
	}{
		"nothing": {want: "# no objects: no ConfigurationPolicy rendered, or its object-templates-raw resolved to none\n"},
		"all skipped": {
			ev: checks.Evaluation{Objects: []acmtemplates.Object{
				{ConfigPolicy: "cp-a", ComplianceType: "musthave", Definition: []byte(`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"{{ skipObject }}a"}}`), Skipped: true},
				{ConfigPolicy: "cp-b", ComplianceType: "mustnothave", Definition: []byte(`{"apiVersion":"v1","kind":"Secret","metadata":{"name":"b"}}`), Skipped: true},
			}},
			want: "# 2 objects skipped by skipObject\n---\n# cp-a (musthave, skipped by skipObject): ConfigMap a\n---\n# cp-b (mustnothave, skipped by skipObject): Secret b\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			opts := Options{FixturesDir: "/fx", RenderDir: t.TempDir()}
			p := pair{el: &chart.Element{ChartName: "el"}, cl: &fixtures.Cluster{Name: "c", SourceFile: "/fx/c.yaml"}}
			if err := os.MkdirAll(filepath.Join(opts.RenderDir, "c"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := writeEvaluated(opts, p, &tt.ev); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(opts.RenderDir, "c/el.evaluated.yaml"))
			if err != nil || string(got) != tt.want {
				t.Fatalf("got %q (%v), want %q", got, err, tt.want)
			}
		})
	}
}
