package acmtemplates

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"
)

var metallbDir = filepath.Join(repoRoot, "stack/metallb")

// TestMetalLBRemoved: an entry with enabled: false leaves its own template and gets mustnothave
// in metallb-removed, advertisements before peers and pools; enabled never reaches a spec, and
// metallb-removed renders only while an entry is disabled.
func TestMetalLBRemoved(t *testing.T) {
	const name = "addressing-metallb-removed"
	if out := helmTemplate(t, metallbDir, "metallb", valuesFile(t, "stack: {metallb: {}}\n")); bytes.Contains(out, []byte(name)) {
		t.Errorf("%s rendered with no entry disabled", name)
	}
	body := valuesFile(t, `stack:
  metallb:
    config:
      ipAddressPools: {dmz: {enabled: false, addresses: [10.0.0.0/24]}, internal: {enabled: true}}
      l2Advertisements: {dmz: {enabled: false}}
      bgpAdvertisements: {dmz: {enabled: false}}
      bgpPeers: {rack2: {enabled: false}}
`)
	objs := resolveTemplate(t, metallbDir, "metallb", body, name)
	var got []string
	for _, o := range objs {
		got = append(got, o.ObjectDefinition.GetKind()+"/"+o.ObjectDefinition.GetName())
		if o.ComplianceType != "mustnothave" || o.ObjectDefinition.GetNamespace() != "metallb-system" {
			t.Errorf("%s: complianceType %q in %q, want mustnothave in metallb-system", got[len(got)-1], o.ComplianceType, o.ObjectDefinition.GetNamespace())
		}
		if _, ok := o.ObjectDefinition.Object["spec"]; ok {
			t.Errorf("%s carries a spec, which a named mustnothave ignores", got[len(got)-1])
		}
	}
	if want := []string{"L2Advertisement/dmz", "BGPAdvertisement/dmz", "BGPPeer/rack2", "IPAddressPool/dmz"}; !slices.Equal(got, want) {
		t.Errorf("objects %v, want %v", got, want)
	}
	for cp, want := range map[string][]string{
		"addressing-pools": {"IPAddressPool/internal"},
		"addressing-l2":    {"L2Advertisement/internal"},
		"addressing-bgp":   {"BGPAdvertisement/internal"},
		"addressing-peers": {"BGPPeer/rack1"},
	} {
		objs := resolveTemplate(t, metallbDir, "metallb", body, cp)
		if got := names(objs); !slices.Equal(got, want) {
			t.Errorf("%s objects %v, want %v", cp, got, want)
		}
		for _, o := range objs {
			if _, ok := nested(o, "spec").(map[string]any)["enabled"]; ok {
				t.Errorf("%s %s: enabled reached the spec", cp, o.ObjectDefinition.GetName())
			}
		}
	}
}
