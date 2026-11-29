package acmtemplates

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"
)

var teamGitopsDir = filepath.Join(repoRoot, "stack/team-gitops")

// TestTeamGitopsRemoved: a team with enabled: false leaves instances and gets mustnothave on its
// ArgoCD only, never its Namespace; instances-removed renders only while a team is disabled.
func TestTeamGitopsRemoved(t *testing.T) {
	const name = "teams-instances-removed"
	if out := helmTemplate(t, teamGitopsDir, "team-gitops-c1", valuesFile(t, "stack: {teamGitops: {}}\n")); bytes.Contains(out, []byte(name)) {
		t.Errorf("%s rendered with no team disabled", name)
	}
	body := valuesFile(t, "stack: {teamGitops: {config: {teams: {qa: {enabled: false, ha: true}}}}}\n")
	objs := resolveTemplate(t, teamGitopsDir, "team-gitops-c1", body, name)
	if len(objs) != 1 {
		t.Fatalf("objects %v, want one ArgoCD", names(objs))
	}
	o := objs[0]
	if got := o.ObjectDefinition.GetKind() + " " + o.ObjectDefinition.GetNamespace() + "/" + o.ObjectDefinition.GetName(); got != "ArgoCD openshift-gitops-qa/argocd-dev" || o.ComplianceType != "mustnothave" {
		t.Errorf("got %s %s, want mustnothave ArgoCD openshift-gitops-qa/argocd-dev", o.ComplianceType, got)
	}
	if got := names(resolveTemplate(t, teamGitopsDir, "team-gitops-c1", body, "teams-instances")); !slices.Equal(got, []string{"ArgoCD/argocd-dev", "Namespace/openshift-gitops-dev"}) {
		t.Errorf("instances %v, want only team dev", got)
	}
}
