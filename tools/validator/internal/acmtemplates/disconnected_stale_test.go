package acmtemplates

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

// remediationActions returns the spec.remediationAction of every ConfigurationPolicy in rendered,
// by name.
func remediationActions(t *testing.T, rendered []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(rendered), 4096)
	for {
		var p policy
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatal(err)
		}
		for _, pt := range p.Spec.PolicyTemplates {
			var cp struct {
				Kind     string `json:"kind"`
				Metadata struct {
					Name string `json:"name"`
				} `json:"metadata"`
				Spec struct {
					RemediationAction string `json:"remediationAction"`
				} `json:"spec"`
			}
			if json.Unmarshal(pt.ObjectDefinition, &cp) == nil && cp.Kind == "ConfigurationPolicy" {
				out[cp.Metadata.Name] = cp.Spec.RemediationAction
			}
		}
	}
}

// TestDisconnectedStale: with config.registryCAs or config.trustedCA empty, its policy reports, never
// enforces, that the ConfigMap an earlier value left is gone; with the input set, or the policy off,
// the check is not rendered.
func TestDisconnectedStale(t *testing.T) {
	dir := filepath.Join(repoRoot, "stack/disconnected")
	for _, tt := range []struct {
		check, configMap, set string
	}{
		{"registry-ca-stale", "registry-cas", "{registryCAs: {mirror.example.com..8443: PEM}}"},
		{"trusted-ca-stale", "trusted-cas", "{trustedCA: PEM}"},
	} {
		t.Run(tt.check, func(t *testing.T) {
			files := disconnectedFile(t, "{registryCAs: {}, trustedCA: ''}")
			if got := remediationActions(t, helmTemplate(t, dir, "disconnected", files))[tt.check]; got != "InformOnly" {
				t.Errorf("remediationAction %q, want InformOnly", got)
			}
			objs := resolveTemplate(t, dir, "disconnected", files, tt.check)
			if len(objs) != 1 || objs[0].ComplianceType != "mustnothave" {
				t.Fatalf("resolved %+v, want one mustnothave ConfigMap", objs)
			}
			if got := field(find(t, objs, "ConfigMap", tt.configMap), "metadata", "namespace"); got != "openshift-config" {
				t.Errorf("namespace %q, want openshift-config", got)
			}

			off := filepath.Join(t.TempDir(), "off.yaml")
			if err := os.WriteFile(off, []byte("stack: {disconnected: {policies: {"+strings.TrimSuffix(tt.check, "-stale")+": {enabled: false}}}}"), 0o600); err != nil {
				t.Fatal(err)
			}
			for name, f := range map[string][]string{
				"input set":  disconnectedFile(t, tt.set),
				"policy off": append(slices.Clip(files), off),
			} {
				if _, ok := remediationActions(t, helmTemplate(t, dir, "disconnected", f))[tt.check]; ok {
					t.Errorf("%s: %s rendered", name, tt.check)
				}
			}
		})
	}
}
