package acmtemplates

import (
	"bytes"
	"slices"
	"testing"
)

// TestAPIHardeningBannersRemoved: a consoleBanners entry with enabled: false needs no text, leaves
// console-banners and gets mustnothave in console-banners-removed, which renders only while an
// entry is disabled and skips hosted control plane guests.
func TestAPIHardeningBannersRemoved(t *testing.T) {
	const name = "config-console-banners-removed"
	if out := helmTemplate(t, apiHardeningDir, "api-hardening", valuesFile(t, "stack: {apiHardening: {}}\n")); bytes.Contains(out, []byte(name)) {
		t.Errorf("%s rendered with no entry disabled", name)
	}
	const body = "stack: {apiHardening: {config: {consoleBanners: {retired: {enabled: false}}}}}\n"
	objs := apiHardening(t, body, name)
	if got := names(objs); !slices.Equal(got, []string{"ConsoleNotification/retired"}) {
		t.Fatalf("objects %v, want ConsoleNotification/retired", got)
	}
	if objs[0].ComplianceType != "mustnothave" {
		t.Errorf("complianceType %q, want mustnothave", objs[0].ComplianceType)
	}
	if got := names(apiHardening(t, body, "config-console-banners")); !slices.Equal(got, []string{"ConsoleNotification/maintenance"}) {
		t.Errorf("console-banners %v, want only the enabled entry", got)
	}
	if got := apiHardening(t, body, name, hostedGuest); len(got) != 0 {
		t.Errorf("hosted guest: %+v, want nothing", got)
	}
}
