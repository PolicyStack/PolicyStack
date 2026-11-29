package acmtemplates

import (
	"slices"
	"testing"
)

// TestOAuthAdminsAbsent: empty clusterAdmins deletes Group and ClusterRoleBinding
// oauth-cluster-admins by name, set clusterAdmins leaves them to the oauth template, and a hosted
// guest gets nothing.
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
	for _, tt := range []struct {
		name, config string
		live         []string
	}{
		{"clusterAdmins set", `{clusterAdmins: [alice]}`, nil},
		{"hosted guest", `{clusterAdmins: []}`, []string{hostedGuest}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := oauth(t, tt.config, "config-oauth-admins-absent", tt.live...); len(got) != 0 {
				t.Errorf("%v, want nothing", names(got))
			}
		})
	}
}
