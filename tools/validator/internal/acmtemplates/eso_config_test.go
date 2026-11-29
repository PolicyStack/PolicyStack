package acmtemplates

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"testing"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

var esoDir = filepath.Join(repoRoot, "stack/eso")

func esoFiles(t *testing.T) []string { return valuesFile(t, "policyNamespace: pstack\n") }

func eso(t *testing.T, name string) []object {
	t.Helper()
	return resolveTemplate(t, esoDir, "eso", esoFiles(t), name)
}

// TestESOConfig: one mustonlyhave ExternalSecretsConfig cluster whose spec is only Red Hat's
// allow-all egress entry. The entry's name and componentName can never change on a live cluster
// (CEL), and any other field would be defaulted or drift under mustonlyhave.
func TestESOConfig(t *testing.T) {
	objs := eso(t, "config-external-secrets")
	if got := names(objs); !slices.Equal(got, []string{"ExternalSecretsConfig/cluster"}) {
		t.Fatalf("objects %v, want ExternalSecretsConfig/cluster", got)
	}
	o := objs[0]
	if o.ComplianceType != "mustonlyhave" {
		t.Errorf("complianceType %q, want mustonlyhave", o.ComplianceType)
	}
	if got := o.ObjectDefinition.GetAPIVersion(); got != "operator.openshift.io/v1alpha1" {
		t.Errorf("apiVersion %q, want operator.openshift.io/v1alpha1", got)
	}
	if got := o.ObjectDefinition.GetNamespace(); got != "" {
		t.Errorf("namespace %q, want none: ExternalSecretsConfig is cluster-scoped", got)
	}
	wantYAML(t, nested(o, "spec"), `controllerConfig:
  networkPolicies:
  - name: allow-external-secrets-egress
    componentName: ExternalSecretsCoreController
    egress:
    - {}
`)
}

// TestESOReady: inform-only checks of Red Hat's operand verification, the ExternalSecretsConfig
// Ready condition and the three Deployments in external-secrets Available.
func TestESOReady(t *testing.T) {
	objs := eso(t, "ready-external-secrets")
	want := []string{
		"Deployment/external-secrets", "Deployment/external-secrets-cert-controller",
		"Deployment/external-secrets-webhook", "ExternalSecretsConfig/cluster",
	}
	if got := names(objs); !slices.Equal(got, want) {
		t.Fatalf("objects %v, want %v", got, want)
	}
	for _, o := range objs {
		if o.ComplianceType != "musthave" {
			t.Errorf("%s complianceType %q, want musthave", o.ObjectDefinition.GetName(), o.ComplianceType)
		}
		cond, ns := "Available", "external-secrets"
		if o.ObjectDefinition.GetKind() == "ExternalSecretsConfig" {
			cond, ns = "Ready", ""
		}
		if got := o.ObjectDefinition.GetNamespace(); got != ns {
			t.Errorf("%s namespace %q, want %q", o.ObjectDefinition.GetName(), got, ns)
		}
		wantYAML(t, nested(o, "status"), "conditions:\n- type: "+cond+"\n  status: \"True\"\n")
	}
}

// TestESOWiring: config-external-secrets waits for the operator's CSV and is not reported while it
// waits, so it never applies before the CRD exists; ready-eso and its template only report.
func TestESOWiring(t *testing.T) {
	out := helmTemplate(t, esoDir, "eso", esoFiles(t))
	if got := remediationActions(t, out)["ready-external-secrets"]; got != "InformOnly" {
		t.Errorf("ready-external-secrets remediationAction %q, want InformOnly", got)
	}
	type dep struct{ Kind, Name, Compliance string }
	var ready string
	var deps []dep
	var pending bool
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(out), 4096)
	for {
		var p struct {
			Kind     string
			Metadata struct{ Name string }
			Spec     struct {
				RemediationAction string `json:"remediationAction"`
				PolicyTemplates   []struct {
					ExtraDependencies []dep `json:"extraDependencies"`
					IgnorePending     bool  `json:"ignorePending"`
					ObjectDefinition  struct {
						Metadata struct{ Name string }
					} `json:"objectDefinition"`
				} `json:"policy-templates"`
			}
		}
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if p.Kind != "Policy" {
			continue
		}
		if p.Metadata.Name == "ready-eso" {
			ready = p.Spec.RemediationAction
		}
		for _, pt := range p.Spec.PolicyTemplates {
			if pt.ObjectDefinition.Metadata.Name == "config-external-secrets" {
				deps, pending = pt.ExtraDependencies, pt.IgnorePending
			}
		}
	}
	if ready != "inform" {
		t.Errorf("ready-eso remediationAction %q, want inform", ready)
	}
	if want := []dep{{"ConfigurationPolicy", "install-external-secrets-status", "Compliant"}}; !slices.Equal(deps, want) || !pending {
		t.Errorf("config-external-secrets extraDependencies %v ignorePending %v, want %v true", deps, pending, want)
	}
}
