package acmtemplates

import (
	"slices"
	"testing"
)

// TestOAuthAdminsAbsent: empty clusterAdmins deletes Group and ClusterRoleBinding
// oauth-cluster-admins by name, and set clusterAdmins leaves them to the oauth template.
// stack/oauth/tests.yaml covers hosted guests.
func TestOAuthAdminsAbsent(t *testing.T) {
	objs := oauth(t, `{clusterAdmins: []}`, "config-oauth-admins-absent")
	if got, want := names(objs), []string{"ClusterRoleBinding/oauth-cluster-admins", "Group/oauth-cluster-admins"}; !slices.Equal(got, want) {
		t.Fatalf("objects %v, want %v", got, want)
	}
	for _, o := range objs {
		if o.ComplianceType != "mustnothave" {
			t.Errorf("%s/%s complianceType %q, want mustnothave", o.ObjectDefinition.GetKind(), o.ObjectDefinition.GetName(), o.ComplianceType)
		}
	}
	if g := find(t, objs, "Group", "oauth-cluster-admins"); g.ObjectDefinition.GetAPIVersion() != "user.openshift.io/v1" {
		t.Errorf("Group apiVersion %q, want user.openshift.io/v1", g.ObjectDefinition.GetAPIVersion())
	}
	if got := oauth(t, `{clusterAdmins: [alice]}`, "config-oauth-admins-absent"); len(got) != 0 {
		t.Errorf("clusterAdmins set: %v, want nothing", names(got))
	}
}
