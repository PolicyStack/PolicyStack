package checks

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/chart"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/fixtures"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/render"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

// TestPolicy071_Install runs the check on a copy of install/, the values it reads and a fleet, each
// case breaking the copy as a past commit did or as an invariant forbids.
func TestPolicy071_Install(t *testing.T) {
	runner := render.New(testenv.Helm(t))
	const repo = "../../../.."
	// replace rewrites old to new in the files under root matching glob, failing when none has old.
	replace := func(t *testing.T, root, glob, old, new string) {
		t.Helper()
		files, _ := filepath.Glob(filepath.Join(root, glob))
		n := 0
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			n += strings.Count(string(data), old)
			write(t, f, strings.ReplaceAll(string(data), old, new))
		}
		if n == 0 {
			t.Fatalf("%s: no %q", glob, old)
		}
	}

	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, root string)
		want   []string // message prefixes, in order
	}{
		{name: "upstream install"},
		// The pointer is evaluated for a stand-in hub file.
		{name: "upstream install without a fleet", mutate: func(t *testing.T, root string) { removeAll(t, filepath.Join(root, "fleet")) }},
		{
			name: "pointer ignores installRevision without a fleet",
			mutate: func(t *testing.T, root string) {
				removeAll(t, filepath.Join(root, "fleet"))
				replace(t, root, "install/templates/install.yaml", `dig "installRevision" "HEAD" .`, `"main"`)
			},
			want: []string{`Application policystack from ApplicationSet policystack-install for a hub file without keys: spec.source.targetRevision is "main", want "HEAD"`},
		},
		// regression: 772c88b
		{
			name: "policyNamespace differs from the root values.yaml",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/values.yaml", "policyNamespace: pstack", "policyNamespace: policy")
			},
			want: []string{`policyNamespace "policy" must equal "pstack" in values.yaml`},
		},
		// regression: 44afbe1
		{
			name: "ApplicationSet without the backup-exclude label",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/appset.yaml", backupLabel, "example.com/other")
			},
			want: []string{
				`ApplicationSet policystack has no velero.io/exclude-from-backup: "true" label`,
				`ApplicationSet policystack template has no velero.io/exclude-from-backup: "true" label`,
			},
		},
		// regression: 44afbe1
		{
			name: "GitOpsCluster and Placement without the backup-exclude label",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/gitopscluster.yaml", `exclude-from-backup: "true"`, `exclude-from-backup: "false"`)
			},
			want: []string{
				`GitOpsCluster argo-acm-importer-global has no velero.io/exclude-from-backup: "true" label`,
				`Placement global has no velero.io/exclude-from-backup: "true" label`,
			},
		},
		{
			name: "hubName not required",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/*.yaml", `required "hubName must be set (--set-string hubName=<name>)" .Values.hubName`, ".Values.hubName")
			},
			want: []string{"hubName is not required"},
		},
		{
			name: "operators take policy-library's defaults",
			mutate: func(t *testing.T, root string) {
				write(t, filepath.Join(root, "stack/gitops/values.yaml"),
					"stack:\n  gitops:\n    operatorPolicies:\n      gitops:\n        namespace: openshift-gitops-operator\n        subscription: {name: openshift-gitops-operator, channel: latest}\n")
			},
		},
		{
			name: "operators render without the gitops values",
			mutate: func(t *testing.T, root string) {
				write(t, filepath.Join(root, "stack/gitops/values.yaml"), "stack: {}\n")
			},
			want: []string{`renders "`},
		},
		{
			name:   "no pointer ApplicationSet",
			mutate: func(t *testing.T, root string) { remove(t, filepath.Join(root, "install/templates/install.yaml")) },
			want:   []string{"renders no ApplicationSet policystack-install"},
		},
		{
			name: "pointer without the backup-exclude label",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", backupLabel, "example.com/other")
			},
			want: []string{
				`ApplicationSet policystack-install has no velero.io/exclude-from-backup: "true" label`,
				`ApplicationSet policystack-install template has no velero.io/exclude-from-backup: "true" label`,
			},
		},
		{
			name: "object without sync-options",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/rbac.yaml", "argocd.argoproj.io/sync-options: Prune=false,Delete=false", "example.com/other: x")
			},
			want: []string{
				"ClusterRole openshift-gitops-policy-admin has no argocd.argoproj.io/sync-options: Prune=false,Delete=false annotation",
				"ClusterRoleBinding openshift-gitops-policy-admin has no argocd.argoproj.io/sync-options",
			},
		},
		{
			name: "pointer does not preserve resources on deletion",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "preserveResourcesOnDeletion: true", "preserveResourcesOnDeletion: false")
			},
			want: []string{"ApplicationSet policystack-install must set syncPolicy.preserveResourcesOnDeletion: true"},
		},
		{
			name: "pointer generator reads another file",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "path: 'fleet/hubs/{{ .Values.hubName }}.yaml'", "path: 'fleet/{{ .Values.hubName }}.yaml'")
			},
			want: []string{"ApplicationSet policystack-install must have one git files generator reading fleet/hubs/acm-dc1.yaml at revision HEAD of gitRepo"},
		},
		{
			name: "pointer ignores installRevision",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", `dig "installRevision" "HEAD" .`, `"HEAD"`)
			},
			want: []string{`Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: spec.source.targetRevision is "HEAD", want "v2.0.0"`},
		},
		{
			name: "pointer prunes",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "prune: false", "prune: true")
			},
			want: []string{`Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: spec.syncPolicy.automated is {"prune":true,"selfHeal":true}, want {"prune":false,"selfHeal":true}`},
		},
		{
			name: "pointer has a finalizer",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "      name: policystack\n", "      name: policystack\n      finalizers: [resources-finalizer.argocd.argoproj.io]\n")
			},
			want: []string{`Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: metadata.finalizers is ["resources-finalizer.argocd.argoproj.io"], want null`},
		},
		{
			name: "pointer uses server-side apply",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "        retry:\n", "        syncOptions:\n        - ServerSideApply=true\n        retry:\n")
			},
			want: []string{"Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: ServerSideApply=true in spec.syncPolicy.syncOptions is true, want false"},
		},
		{
			name: "pointer retries forever",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "limit: 5", "limit: -1")
			},
			want: []string{"Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: a positive spec.syncPolicy.retry.limit is false, want true"},
		},
		{
			name: "pointer passes every install value",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", `pick .Values "gitRepo" "hubName" | toJson`, ".Values | toJson")
			},
			want: []string{"Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: spec.source.helm.valuesObject is "},
		},
		{
			name: "hub Application name drops the hubName override",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/appset.yaml", `{{ "{{" }}- $name = {{ $hub | quote }} {{ "}}" }}`, "")
			},
			want: []string{`Application acm-local-cluster from ApplicationSet policystack for fleet/hubs/acm-dc1.yaml: metadata.name is "acm-local-cluster", want "acm-acm-dc1"`},
		},
		{
			name: "Day-2 drops version",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/appset.yaml", `list "version" "channel"`, `list "channel"`)
			},
			want: []string{`Application acm-hcp-a from ApplicationSet policystack for fleet/hcp-a.yaml: valuesObject.version is null, want "4.20.8"`},
		},
		{
			name: "lifecycle injects the wrong state default",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/lifecycle.yaml", `dig "state" "present" .`, `dig "state" "absent" .`)
			},
			want: []string{`Application lifecycle-hcp-a from ApplicationSet policystack-lifecycle for fleet/hcp-a.yaml: valuesObject.state is "absent", want "present"`},
		},
		{
			name: "policystack ApplicationSet renamed",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/appset.yaml", "  name: policystack\n", "  name: policystack-day2\n")
			},
			want: []string{"renders no ApplicationSet policystack: its name never changes"},
		},
		{
			name: "lifecycle ApplicationSet renamed",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/lifecycle.yaml", "name: policystack-lifecycle", "name: policystack-lifecycles")
			},
			want: []string{"renders no ApplicationSet policystack-lifecycle: its name never changes"},
		},
		{
			name: "pointer generator reads another revision",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "revision: HEAD", "revision: main")
			},
			want: []string{"ApplicationSet policystack-install must have one git files generator reading fleet/hubs/acm-dc1.yaml at revision HEAD of gitRepo"},
		},
		{
			name: "pointer generator reads another repository",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "repoURL: '{{ .Values.gitRepo }}'\n        revision:", "repoURL: https://example.invalid/other.git\n        revision:")
			},
			want: []string{"ApplicationSet policystack-install must have one git files generator reading fleet/hubs/acm-dc1.yaml at revision HEAD of gitRepo"},
		},
		{
			name: "pointer Application renamed",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "      name: policystack\n", "      name: policystack-hub\n")
			},
			want: []string{`Application policystack-hub from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: metadata.name is "policystack-hub", want "policystack"`},
		},
		{
			name: "pointer syncs another path",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "path: install\n", "path: install/operators\n")
			},
			want: []string{`Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: spec.source.path is "install/operators", want "install"`},
		},
		{
			name: "pointer syncs another repository",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "repoURL: '{{ .Values.gitRepo }}'\n        targetRevision:", "repoURL: https://example.invalid/other.git\n        targetRevision:")
			},
			want: []string{`Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: spec.source.repoURL is "https://example.invalid/other.git", want "https://example.invalid/r.git"`},
		},
		{
			name: "pointer renames the release",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "releaseName: policystack", "releaseName: install")
			},
			want: []string{`Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: spec.source.helm.releaseName is "install", want "policystack"`},
		},
		{
			name: "pointer does not self-heal",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/install.yaml", "selfHeal: true", "selfHeal: false")
			},
			want: []string{`Application policystack from ApplicationSet policystack-install for fleet/hubs/acm-dc1.yaml: spec.syncPolicy.automated is {"prune":false,"selfHeal":false}, want {"prune":false,"selfHeal":true}`},
		},
		{
			name: "Day-2 drops channel",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/appset.yaml", `list "version" "channel"`, `list "version"`)
			},
			want: []string{`Application acm-imported from ApplicationSet policystack for fleet/imported.yaml: valuesObject.channel is null, want "stable-4.20"`},
		},
		{
			name: "lifecycle Application renamed",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/lifecycle.yaml", "name: 'lifecycle-{{", "name: 'lc-{{")
			},
			want: []string{`Application lc-hcp-a from ApplicationSet policystack-lifecycle for fleet/hcp-a.yaml: metadata.name is "lc-hcp-a", want "lifecycle-hcp-a"`},
		},
		{
			name: "lifecycle injects the wrong hub",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/lifecycle.yaml", `hub: {{ "{{" }} .hub | quote {{ "}}" }}`, `hub: other`)
			},
			want: []string{`Application lifecycle-hcp-a from ApplicationSet policystack-lifecycle for fleet/hcp-a.yaml: valuesObject.hub is "other", want "acm-dc1"`},
		},
		{
			name: "lifecycle drops install",
			mutate: func(t *testing.T, root string) {
				replace(t, root, "install/templates/lifecycle.yaml", `dig "install" dict . | toJson`, `dict | toJson`)
			},
			want: []string{`Application lifecycle-hcp-a from ApplicationSet policystack-lifecycle for fleet/hcp-a.yaml: valuesObject.install is {}, want {"platform":"KubeVirt"}`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.CopyFS(filepath.Join(root, "install"), os.DirFS(filepath.Join(repo, "install"))); err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"values.yaml", "stack/acm/values.yaml", "stack/gitops/values.yaml"} {
				data, err := os.ReadFile(filepath.Join(repo, f))
				if err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(root, f), string(data))
			}
			for f, body := range map[string]string{
				"fleet/hubs/acm-dc1.yaml": "revision: main\ninstallRevision: v2.0.0\n",
				"fleet/hubs/acm-dc2.yaml": "revision: main\n",
				"fleet/hcp-a.yaml":        "revision: main\nhub: acm-dc1\nversion: \"4.20.8\"\ninstall:\n  platform: KubeVirt\n",
				"fleet/imported.yaml":     "revision: main\nchannel: stable-4.20\n",
			} {
				write(t, filepath.Join(root, f), body)
			}
			if tc.mutate != nil {
				tc.mutate(t, root)
			}
			clusters, err := fixtures.LoadDir(filepath.Join(root, "fleet"))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			elements := []*chart.Element{
				{ChartName: "acm", Dir: filepath.Join(root, "stack/acm")},
				// The policystack ApplicationSet reads stack/* only.
				{ChartName: "other-name", Dir: filepath.Join(root, "tools/sample-element")},
			}

			got := (&InstallCheck{Runner: runner, Root: root}).Run(Context{Clusters: clusters, AllElements: elements})
			if len(got) != len(tc.want) {
				t.Fatalf("got %d findings, want %d: %+v", len(got), len(tc.want), got)
			}
			for i, f := range got {
				if f.RuleID != "POLICY071" || f.Severity != SevError || !strings.HasPrefix(f.Message, tc.want[i]) {
					t.Errorf("finding %d: got %+v, want message prefix %q", i, f, tc.want[i])
				}
			}
		})
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func removeAll(t *testing.T, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
}
