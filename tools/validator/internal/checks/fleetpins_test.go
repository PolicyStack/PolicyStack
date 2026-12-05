package checks

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/fixtures"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

func TestPolicy052_FleetPins(t *testing.T) {
	dir := t.TempDir()
	v1 := testenv.Commit(t, dir, "stack/acm/Chart.yaml", "values/environments/prod.yaml")
	testenv.Git(t, dir, "tag", "v1.0.0")
	testenv.Git(t, dir, "update-ref", "refs/remotes/origin/main", v1)
	testenv.Commit(t, dir, "stack/openshift-upgrade/templates/_helpers.tpl")
	testenv.Git(t, dir, "tag", "v1.1.0")
	head := testenv.Commit(t, dir, "values/platforms/kubevirt.yaml", "lifecycle/converters/_hypershift/root.yaml",
		"stack/upgrade/templates/_helpers.tpl", pointerFile)

	for _, tc := range []struct {
		name   string
		branch string
		cl     fixtures.Cluster
		want   []string
	}{
		{name: "tag with every file", cl: fixtures.Cluster{Revision: "v1.0.0", ValueFiles: []string{"environments/prod.yaml"}}},
		{name: "short SHA", cl: fixtures.Cluster{Revision: head[:7], ValueFiles: []string{"platforms/kubevirt.yaml"}}},
		{name: "empty revision is POLICY050's", cl: fixtures.Cluster{}},
		// regression: bf79781
		{
			name: "valueFiles entry missing at the revision",
			cl:   fixtures.Cluster{Revision: "v1.0.0", ValueFiles: []string{"environments/prod.yaml", "platforms/kubevirt.yaml", "typo.yaml"}},
			want: []string{`revision "v1.0.0" has no values/platforms/kubevirt.yaml, values/typo.yaml, which Argo CD skips`},
		},
		{
			name: "pin to a branch Argo CD does not serve",
			cl:   fixtures.Cluster{Revision: "gh-pages"},
			want: []string{`revision "gh-pages" is not a tag, branch or commit SHA of this repository`},
		},
		{
			name: "hub and version need lifecycle and an upgrade element",
			cl:   fixtures.Cluster{Revision: "v1.0.0", Hub: "acm-dc1", Version: "4.20.8"},
			want: []string{`revision "v1.0.0" has no lifecycle/converters/_hypershift/, which hub needs; an upgrade element reading version and channel`},
		},
		{name: "upgrade element under its former name", cl: fixtures.Cluster{Revision: "v1.1.0", Channel: "stable-4.20"}},
		{name: "hub at HEAD", cl: fixtures.Cluster{Revision: head, Hub: "acm-dc1", Version: "4.20.8"}},
		{
			name: "base branch outside a PR is origin's",
			cl:   fixtures.Cluster{Revision: "main", ValueFiles: []string{"platforms/kubevirt.yaml"}},
			want: []string{`revision "main" has no values/platforms/kubevirt.yaml, which Argo CD skips`},
		},
		{
			name:   "base branch in a PR is the merge commit",
			branch: "main",
			cl:     fixtures.Cluster{Revision: "main", ValueFiles: []string{"platforms/kubevirt.yaml"}},
		},
		{name: "installRevision with the pointer", cl: fixtures.Cluster{Revision: head, IsHub: true, InstallRevision: head[:7]}},
		{
			name: "installRevision does not resolve",
			cl:   fixtures.Cluster{Revision: head, IsHub: true, InstallRevision: "gh-pages"},
			want: []string{`installRevision "gh-pages" is not a tag, branch or commit SHA of this repository`},
		},
		{
			name: "installRevision before the pointer",
			cl:   fixtures.Cluster{Revision: head, IsHub: true, InstallRevision: "v1.0.0"},
			want: []string{`installRevision "v1.0.0" has no install/templates/install.yaml: it predates ApplicationSet policystack-install, ` +
				`so the hub would sync an install/ without that ApplicationSet or the RBAC it needs. Pin framework 2.0.0 or later`},
		},
		{name: "installRevision on a spoke is POLICY050's", cl: fixtures.Cluster{Revision: head, InstallRevision: "gh-pages"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.cl.Name, tc.cl.SourceFile = "prod-east-1", "fleet/prod-east-1.yaml"
			var got []string
			for _, f := range (&FleetPinCheck{Root: dir, Branch: tc.branch}).Run(Context{Clusters: []*fixtures.Cluster{&tc.cl}}) {
				if f.RuleID != "POLICY052" || f.Severity != SevError || f.Cluster != "prod-east-1" || f.File != tc.cl.SourceFile {
					t.Errorf("unexpected finding: %+v", f)
				}
				got = append(got, f.Message)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestPolicy052_ClusterFiles(t *testing.T) {
	dir := t.TempDir()
	testenv.Commit(t, dir, "stack/acm/Chart.yaml", "values/clusters/prod-east-1.yaml", "values/clusters/acm-dc1.yaml",
		"values/clusters/prod-eats-1.yaml")
	clusters := []*fixtures.Cluster{{Name: "prod-east-1"}, {Name: "acm-dc1"}}
	got := (&FleetPinCheck{Root: dir}).Run(Context{Clusters: clusters})
	if len(got) != 1 || got[0].Severity != SevWarning || got[0].File != filepath.Join(dir, "values/clusters/prod-eats-1.yaml") ||
		got[0].Message != "no fleet file reads this cluster file: fleet/prod-eats-1.yaml or fleet/hubs/prod-eats-1.yaml" {
		t.Errorf("want one warning on prod-eats-1.yaml, got %+v", got)
	}
	if got := (&FleetPinCheck{Root: dir}).Run(Context{}); len(got) != 0 {
		t.Errorf("no fleet: want no findings, got %+v", got)
	}
}

func TestPolicy052_FrameworkSkew(t *testing.T) {
	dir := t.TempDir()
	answers := func(commit string) {
		t.Helper()
		data := "_commit: " + commit + "\n_src_path: https://github.com/PolicyStack/PolicyStack\n"
		if err := os.WriteFile(filepath.Join(dir, answersFile), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testenv.Commit(t, dir, "stack/acm/Chart.yaml")
	testenv.Git(t, dir, "tag", "pre-copier")
	for _, tag := range []string{"v1.4.0", "v2.0.0", "v3.1.0", "v3.0.0-2-gabc1234", "acm-v3.0.0", "v4.0.0-rc.1"} {
		answers(tag)
		testenv.Commit(t, dir)
		testenv.Git(t, dir, "tag", "at-"+tag)
	}

	for _, tc := range []struct {
		name, head, rev string
		want            []string
	}{
		{name: "same major", head: "v3.2.0", rev: "at-v3.1.0"},
		{name: "one major behind", head: "v3.2.0", rev: "at-v2.0.0"},
		{name: "revision before the copier copy", head: "v3.2.0", rev: "pre-copier"},
		{name: "not a copier copy", rev: "at-v1.4.0"},
		{name: "unreadable framework release here is POLICY061's", head: "v3.2.0-1-g1234567", rev: "at-v1.4.0"},
		{
			name: "two majors behind", head: "v3.2.0", rev: "at-v1.4.0",
			want: []string{`revision "at-v1.4.0" is framework v1.4.0, more than one major behind v3.2.0, the install chart at HEAD: hubs render this major and the one before only. Move the revision forward`},
		},
		{
			name: "newer major", head: "v2.5.0", rev: "at-v3.1.0",
			want: []string{`revision "at-v3.1.0" is framework v3.1.0, newer than v2.5.0, the install chart at HEAD, which cannot render it: merge the framework update first`},
		},
		{
			name: "newer minor than HEAD", head: "v3.0.0", rev: "at-v3.1.0",
			want: []string{`revision "at-v3.1.0" is framework v3.1.0, newer than v3.0.0, the install chart at HEAD, which cannot render it: merge the framework update first`},
		},
		{name: "prerelease of the next major is newer", head: "v3.2.0", rev: "at-v4.0.0-rc.1", want: []string{
			`revision "at-v4.0.0-rc.1" is framework v4.0.0-rc.1, newer than v3.2.0, the install chart at HEAD, which cannot render it: merge the framework update first`,
		}},
		{
			name: "git describe output", head: "v3.2.0", rev: "at-v3.0.0-2-gabc1234",
			want: []string{`revision "at-v3.0.0-2-gabc1234" has no framework release tag in /.copier-answers.yml (_commit "v3.0.0-2-gabc1234")`},
		},
		{
			name: "prefixed tag at the root", head: "v3.2.0", rev: "at-acm-v3.0.0",
			want: []string{`revision "at-acm-v3.0.0" has no framework release tag in /.copier-answers.yml (_commit "acm-v3.0.0")`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.head == "" {
				if err := os.Remove(filepath.Join(dir, answersFile)); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			} else {
				answers(tc.head)
			}
			cl := &fixtures.Cluster{Name: "prod-east-1", SourceFile: "fleet/prod-east-1.yaml", Revision: tc.rev}
			var got []string
			for _, f := range (&FleetPinCheck{Root: dir}).Run(Context{Clusters: []*fixtures.Cluster{cl}}) {
				if f.Severity != SevError {
					t.Errorf("unexpected finding: %+v", f)
				}
				got = append(got, f.Message)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestPolicy052_InstallSkew(t *testing.T) {
	dir := t.TempDir()
	answers := func(commit string) {
		t.Helper()
		data := "_commit: " + commit + "\n_src_path: https://github.com/PolicyStack/PolicyStack\n"
		if err := os.WriteFile(filepath.Join(dir, answersFile), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testenv.Commit(t, dir, "stack/acm/Chart.yaml", "lifecycle/converters/_hypershift/root.yaml", pointerFile)
	testenv.Git(t, dir, "tag", "pre-copier")
	for _, tag := range []string{"v2.0.0", "v2.1.0", "v3.0.0", "v4.0.0"} {
		answers(tag)
		testenv.Commit(t, dir)
		testenv.Git(t, dir, "tag", "at-"+tag)
	}
	hub := func(name, rev, install string) *fixtures.Cluster {
		return &fixtures.Cluster{Name: name, SourceFile: "fleet/hubs/" + name + ".yaml", Revision: rev, IsHub: true, InstallRevision: install}
	}
	spoke := func(rev, hub string) *fixtures.Cluster {
		return &fixtures.Cluster{Name: "c1", SourceFile: "fleet/c1.yaml", Revision: rev, Hub: hub}
	}

	for _, tc := range []struct {
		name, head string
		clusters   []*fixtures.Cluster
		want       []string // cluster: message
	}{
		{
			name:     "pin at the hub release",
			head:     "v4.0.0",
			clusters: []*fixtures.Cluster{hub("acm-dc1", "at-v2.0.0", "at-v2.0.0"), spoke("at-v2.0.0", "acm-dc1")},
		},
		{
			name:     "pin newer than the hub installRevision",
			head:     "v4.0.0",
			clusters: []*fixtures.Cluster{hub("acm-dc1", "at-v2.0.0", "at-v2.0.0"), spoke("at-v2.1.0", "acm-dc1")},
			want: []string{`c1: revision "at-v2.1.0" is framework v2.1.0, newer than v2.0.0, the install chart hub acm-dc1 runs ` +
				`(installRevision "at-v2.0.0"), which cannot render it: move hub acm-dc1's installRevision forward first`},
		},
		{
			name:     "hub file revision newer than its own installRevision",
			head:     "v4.0.0",
			clusters: []*fixtures.Cluster{hub("acm-dc1", "at-v2.1.0", "at-v2.0.0")},
			want: []string{`acm-dc1: revision "at-v2.1.0" is framework v2.1.0, newer than v2.0.0, the install chart hub acm-dc1 runs ` +
				`(installRevision "at-v2.0.0"), which cannot render it: move hub acm-dc1's installRevision forward first`},
		},
		{
			name:     "hub without installRevision runs HEAD",
			head:     "v2.0.0",
			clusters: []*fixtures.Cluster{hub("acm-dc1", "at-v2.0.0", ""), spoke("at-v2.1.0", "acm-dc1")},
			want: []string{`c1: revision "at-v2.1.0" is framework v2.1.0, newer than v2.0.0, the install chart hub acm-dc1 runs (HEAD), ` +
				`which cannot render it: merge the framework update first`},
		},
		{
			name:     "import-only pin renders on a newer hub",
			head:     "v4.0.0",
			clusters: []*fixtures.Cluster{hub("acm-dc1", "at-v2.0.0", "at-v2.0.0"), hub("acm-dc2", "at-v2.0.0", "at-v2.1.0"), spoke("at-v2.1.0", "")},
		},
		{
			name:     "import-only pin newer than every hub",
			head:     "v4.0.0",
			clusters: []*fixtures.Cluster{hub("acm-dc1", "at-v2.0.0", "at-v2.0.0"), hub("acm-dc2", "at-v2.0.0", "at-v2.1.0"), spoke("at-v3.0.0", "")},
			want: []string{`c1: revision "at-v3.0.0" is framework v3.0.0, newer than v2.1.0, the install chart hub acm-dc2 runs ` +
				`(installRevision "at-v2.1.0"), which cannot render it: move hub acm-dc2's installRevision forward first`},
		},
		{
			name:     "two majors behind the hub installRevision",
			head:     "v4.0.0",
			clusters: []*fixtures.Cluster{hub("acm-dc1", "at-v4.0.0", "at-v4.0.0"), spoke("at-v2.0.0", "acm-dc1")},
			want: []string{`c1: revision "at-v2.0.0" is framework v2.0.0, more than one major behind v4.0.0, the install chart hub acm-dc1 runs ` +
				`(installRevision "at-v4.0.0"): hubs render this major and the one before only. Move the revision forward`},
		},
		{
			name:     "installRevision without answers file is not checked",
			head:     "v4.0.0",
			clusters: []*fixtures.Cluster{hub("acm-dc1", "at-v2.0.0", "pre-copier"), spoke("at-v4.0.0", "acm-dc1")},
		},
		{
			name:     "not a copier copy skips skew but still resolves installRevision",
			clusters: []*fixtures.Cluster{hub("acm-dc1", "at-v2.0.0", "gh-pages"), spoke("at-v4.0.0", "acm-dc1")},
			want:     []string{`acm-dc1: installRevision "gh-pages" is not a tag, branch or commit SHA of this repository`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.head == "" {
				if err := os.Remove(filepath.Join(dir, answersFile)); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			} else {
				answers(tc.head)
			}
			var got []string
			for _, f := range (&FleetPinCheck{Root: dir}).Run(Context{Clusters: tc.clusters}) {
				if f.Severity != SevError {
					t.Errorf("unexpected finding: %+v", f)
				}
				got = append(got, f.Cluster+": "+f.Message)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q\nwant %q", got, tc.want)
			}
		})
	}
}
