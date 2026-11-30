package checks

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

// TestPolicy055 commits a base on main, edits the working tree as a PR would, and checks what the
// rule reports: file:line, then the start of the message.
func TestPolicy055(t *testing.T) {
	base := map[string]string{
		"lifecycle/values.yaml":        "install:\n  engine: hypershift\n  namespace: clusters\n  nodePools: {}\n",
		"lifecycle/values.schema.json": `{"properties": {"install": {"properties": {"nodePools": {"additionalProperties": {"properties": {"remove": {"type": "boolean"}}}}}}}}`,
		"values/platforms/kv.yaml":     "install:\n  platform: KubeVirt\n  nodePools:\n    workers:\n      replicas: 2\n",
		"values/platforms/aws.yaml":    "install:\n  engine: hive\n",
		"fleet/hubs/h1.yaml":           "revision: main\n",
		"fleet/hubs/h2.yaml":           "revision: main\n",
		"fleet/hcp.yaml":               "revision: main\nhub: h1\nvalueFiles:\n  - platforms/kv.yaml\ninstall:\n  nodePools:\n    infra:\n      replicas: 1\n",
		"fleet/hive.yaml":              "revision: main\nhub: h1\nvalueFiles:\n  - platforms/aws.yaml\n",
		"fleet/gone.yaml":              "revision: main\nhub: h1\nstate: absent\nvalueFiles:\n  - platforms/aws.yaml\n",
		"fleet/imported.yaml":          "revision: main\n",
		"fleet/pinned.yaml":            "revision: v1\nhub: h1\nvalueFiles:\n  - platforms/kv.yaml\n",
	}
	for _, tc := range []struct {
		name  string
		base  map[string]string // committed over the base, on main only
		edits map[string]string // "" deletes the file
		want  []string
	}{
		{name: "no change"},
		{name: "unrelated edit", edits: map[string]string{"fleet/hcp.yaml": base["fleet/hcp.yaml"] + "version: 4.20.9\n"}},
		{name: "import-only and destroyed clusters are not built", edits: map[string]string{"fleet/imported.yaml": "", "fleet/gone.yaml": ""}},
		{
			name: "fleet file deleted", edits: map[string]string{"fleet/hive.yaml": ""},
			want: []string{"fleet/hive.yaml:0 deleting the fleet file abandons cluster hive"},
		},
		{
			name: "hub removed", edits: map[string]string{"fleet/hive.yaml": "revision: main\n"},
			want: []string{"fleet/hive.yaml:0 removing hub abandons cluster hive"},
		},
		{
			name: "hub changed", edits: map[string]string{"fleet/hive.yaml": "revision: main\nhub: h2\nvalueFiles:\n  - platforms/aws.yaml\n"},
			want: []string{"fleet/hive.yaml:2 changing hub from h1 to h2 abandons cluster hive on h1"},
		},
		{
			name: "engine changed in the fleet file", edits: map[string]string{"fleet/hive.yaml": base["fleet/hive.yaml"] + "install:\n  engine: siteconfig\n"},
			want: []string{"fleet/hive.yaml:6 hub h1 built cluster hive as ClusterDeployment hive/hive; it now builds ClusterInstance hive/hive"},
		},
		{
			name: "engine changed by a valueFiles swap", edits: map[string]string{"fleet/hive.yaml": "revision: main\nhub: h1\nvalueFiles:\n  - platforms/kv.yaml\n"},
			want: []string{"fleet/hive.yaml:0 hub h1 built cluster hive as ClusterDeployment hive/hive; it now builds HostedCluster clusters/hive"},
		},
		{
			name: "engine falls back to the chart default", edits: map[string]string{"fleet/hive.yaml": "revision: main\nhub: h1\n"},
			want: []string{"fleet/hive.yaml:0 hub h1 built cluster hive as ClusterDeployment hive/hive; it now builds HostedCluster clusters/hive"},
		},
		{
			name: "engine changed in a shared layer, which a pinned cluster does not read", edits: map[string]string{"values/platforms/kv.yaml": "install:\n  engine: hive\n  nodePools:\n    workers: {}\n"},
			want: []string{"values/platforms/kv.yaml:2 hub h1 built cluster hcp as HostedCluster clusters/hcp; it now builds ClusterDeployment hcp/hcp"},
		},
		{
			name: "HostedCluster namespace changed", edits: map[string]string{"fleet/hcp.yaml": base["fleet/hcp.yaml"] + "  namespace: hosted\n"},
			want: []string{"fleet/hcp.yaml:9 hub h1 built cluster hcp as HostedCluster clusters/hcp; it now builds HostedCluster hosted/hcp"},
		},
		{
			name: "HostedCluster renamed by an override", edits: map[string]string{"fleet/hcp.yaml": base["fleet/hcp.yaml"] + "  hostedCluster:\n    metadata:\n      name: hcp2\n"},
			want: []string{"fleet/hcp.yaml:11 hub h1 built cluster hcp as HostedCluster clusters/hcp; it now builds HostedCluster clusters/hcp2"},
		},
		{
			name: "ClusterDeployment moved by an override", edits: map[string]string{"fleet/hive.yaml": base["fleet/hive.yaml"] + "install:\n  hive:\n    clusterDeployment:\n      metadata:\n        namespace: other\n"},
			want: []string{"fleet/hive.yaml:9 hub h1 built cluster hive as ClusterDeployment hive/hive; it now builds ClusterDeployment other/hive"},
		},
		{
			name: "state absent", edits: map[string]string{"fleet/hive.yaml": "revision: main\nhub: h1\nstate: absent\nvalueFiles:\n  - platforms/aws.yaml\n"},
			want: []string{"fleet/hive.yaml:3 state: absent destroys cluster hive: hub h1 deletes its ClusterDeployment hive/hive"},
		},
		{
			name:  "state absent with the install it was not built with",
			edits: map[string]string{"fleet/hive.yaml": "revision: main\nhub: h1\nstate: absent\n"},
			want: []string{
				"fleet/hive.yaml:3 state: absent destroys cluster hive",
				"fleet/hive.yaml:0 the absent Policy looks for HostedCluster clusters/hive, but hub h1 built ClusterDeployment hive/hive",
			},
		},
		{
			name: "NodePool entry dropped", edits: map[string]string{"fleet/hcp.yaml": "revision: main\nhub: h1\nvalueFiles:\n  - platforms/kv.yaml\n"},
			want: []string{"fleet/hcp.yaml:0 NodePool hcp-infra is no longer in install.nodePools"},
		},
		{
			name: "NodePool renamed", edits: map[string]string{"fleet/hcp.yaml": strings.Replace(base["fleet/hcp.yaml"], "infra:", "infra2:", 1)},
			want: []string{"fleet/hcp.yaml:0 NodePool hcp-infra is no longer in install.nodePools"},
		},
		{
			name: "NodePool removed", edits: map[string]string{"fleet/hcp.yaml": base["fleet/hcp.yaml"] + "      remove: true\n"},
			want: []string{"fleet/hcp.yaml:9 remove: true deletes NodePool hcp-infra and, except on platform None, its nodes"},
		},
		{
			name:  "NodePool removed from a higher layer than the one that adds it",
			edits: map[string]string{"fleet/hcp.yaml": base["fleet/hcp.yaml"] + "    workers:\n      remove: true\n"},
			want:  []string{"fleet/hcp.yaml:10 remove: true deletes NodePool hcp-workers and, except on platform None, its nodes"},
		},
		{
			name:  "remove on a revision whose lifecycle predates it",
			edits: map[string]string{"fleet/hcp.yaml": base["fleet/hcp.yaml"] + "      remove: true\n", "lifecycle/values.schema.json": "{}"},
			want:  []string{`fleet/hcp.yaml:9 revision "main" predates nodePools.<pool>.remove: it keeps NodePool hcp-infra`},
		},
		{
			name:  "a null nodePools in a layer drops the lower layers' pools",
			edits: map[string]string{"values/clusters/hcp.yaml": "install:\n  nodePools:\n"},
			want:  []string{"fleet/hcp.yaml:0 NodePool hcp-workers is no longer in install.nodePools"},
		},
		{
			name:  "a null nodePools in the fleet file is stripped by the ApplicationSet",
			edits: map[string]string{"fleet/hcp.yaml": "revision: main\nhub: h1\nvalueFiles:\n  - platforms/kv.yaml\ninstall:\n  nodePools:\n"},
			want:  []string{"fleet/hcp.yaml:0 NodePool hcp-infra is no longer in install.nodePools"},
		},
		{
			name:  "deleting the entry of a removed pool a layer still sets",
			base:  map[string]string{"fleet/hcp.yaml": base["fleet/hcp.yaml"] + "    workers:\n      remove: true\n"},
			edits: map[string]string{"fleet/hcp.yaml": base["fleet/hcp.yaml"]},
			want:  []string{"values/platforms/kv.yaml:4 NodePool hcp-workers was removed with remove: true; without it hub h1 creates it again"},
		},
		{
			name:  "deleting a destroyed cluster's file",
			base:  map[string]string{"fleet/hive.yaml": "revision: main\nhub: h1\nstate: absent\nvalueFiles:\n  - platforms/aws.yaml\n"},
			edits: map[string]string{"fleet/hive.yaml": ""},
		},
		{
			name:  "stripping install while the cluster is destroyed",
			base:  map[string]string{"fleet/hive.yaml": "revision: main\nhub: h1\nstate: absent\nvalueFiles:\n  - platforms/aws.yaml\n"},
			edits: map[string]string{"fleet/hive.yaml": "revision: main\nhub: h1\nstate: absent\n"},
			want:  []string{"fleet/hive.yaml:0 the absent Policy looks for HostedCluster clusters/hive, but hub h1 built ClusterDeployment hive/hive: it no longer destroys cluster hive"},
		},
		{
			name:  "a revision that does not resolve still reports hub",
			edits: map[string]string{"fleet/hive.yaml": "revision: nowhere\nhub: h2\n"},
			want:  []string{"fleet/hive.yaml:2 changing hub from h1 to h2"},
		},
		{
			name:  "a pinned cluster does not read the working tree's layers",
			edits: map[string]string{"values/platforms/kv.yaml": "install:\n  platform: KubeVirt\n"},
			want:  []string{"fleet/hcp.yaml:0 NodePool hcp-workers is no longer in install.nodePools"},
		},
		{
			name: "moving a pin reads the layers at the new commit", edits: map[string]string{"fleet/pinned.yaml": strings.Replace(base["fleet/pinned.yaml"], "v1", "v2", 1)},
			want: []string{"fleet/pinned.yaml:0 NodePool pinned-workers is no longer in install.nodePools"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(files map[string]string) {
				for rel, body := range files {
					p := filepath.Join(dir, rel)
					if body == "" {
						_ = os.Remove(p)
						continue
					}
					if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			write(base)
			testenv.Commit(t, dir)
			testenv.Git(t, dir, "tag", "v1")
			// v2 drops the workers pool from the layer: only a pin moving to it, or main once merged, sees it.
			write(map[string]string{"values/platforms/kv.yaml": "install:\n  platform: KubeVirt\n"})
			testenv.Commit(t, dir)
			testenv.Git(t, dir, "tag", "v2")
			testenv.Git(t, dir, "checkout", "-q", "v1")
			testenv.Git(t, dir, "checkout", "-q", "-B", "main")
			write(tc.base)
			testenv.Git(t, dir, "add", "-A")
			testenv.Git(t, dir, "commit", "-q", "--allow-empty", "-m", "main moves past v1")
			write(tc.edits)

			c := &LifecycleChangeCheck{Root: dir, Branch: "main", Fleet: filepath.Join(dir, "fleet"),
				Lifecycle: filepath.Join(dir, "lifecycle"), Values: filepath.Join(dir, "values")}
			var got []string
			for _, f := range c.Run(Context{}) {
				if f.RuleID != "POLICY055" || f.Severity != SevWarning || f.Element != "lifecycle" {
					t.Errorf("finding %+v: want a POLICY055 lifecycle warning", f)
				}
				rel, _ := filepath.Rel(dir, f.File)
				got = append(got, filepath.ToSlash(rel)+":"+strconv.Itoa(f.Line)+" "+f.Message)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d findings, want %d:\n%s", len(got), len(tc.want), strings.Join(got, "\n"))
			}
			for _, w := range tc.want {
				if !slices.ContainsFunc(got, func(g string) bool { return strings.HasPrefix(g, w) }) {
					t.Errorf("no finding %q in\n%s", w, strings.Join(got, "\n"))
				}
			}
		})
	}
}

// TestPolicy055_StackedBranch: on a PR into lab, a cluster pinned to lab compares with lab's tip,
// which Argo CD renders today, not with the commit lab forked from the default branch.
func TestPolicy055_StackedBranch(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("lifecycle/values.yaml", "install:\n  engine: hypershift\n  namespace: clusters\n")
	write("values/platforms/kv.yaml", "install:\n  nodePools:\n    workers: {}\n")
	write("fleet/hcp.yaml", "revision: lab\nhub: h1\nvalueFiles:\n  - platforms/kv.yaml\n")
	testenv.Commit(t, dir)
	testenv.Git(t, dir, "branch", "-M", "main")
	testenv.Git(t, dir, "checkout", "-q", "-b", "lab")
	write("values/platforms/kv.yaml", "install:\n  nodePools:\n    gpu: {}\n") // merged into lab earlier
	testenv.Commit(t, dir)
	testenv.Git(t, dir, "checkout", "-q", "-b", "pr")

	c := &LifecycleChangeCheck{Root: dir, Branch: "lab", DefaultBranch: "main", Fleet: filepath.Join(dir, "fleet"),
		Lifecycle: filepath.Join(dir, "lifecycle"), Values: filepath.Join(dir, "values")}
	if got := c.Run(Context{}); len(got) != 0 {
		t.Errorf("an unrelated PR into lab: got %+v, want nothing", got)
	}
	write("values/platforms/kv.yaml", "install:\n  nodePools: {}\n")
	if got := c.Run(Context{}); len(got) != 1 || !strings.Contains(got[0].Message, "NodePool hcp-gpu is no longer") {
		t.Errorf("dropping lab's pool: got %+v, want the hcp-gpu warning", got)
	}
}
