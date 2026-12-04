package acmtemplates

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
)

// mcpStub declares MachineConfigPool the way an element's schemas/ does: a CRD without a schema.
const mcpStub = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: machineconfigpools.machineconfiguration.openshift.io
spec:
  group: machineconfiguration.openshift.io
  names: {kind: MachineConfigPool, plural: machineconfigpools}
  scope: Cluster
  versions: [{name: v1, served: true, storage: true}]
`

const workerPool = `apiVersion: machineconfiguration.openshift.io/v1
kind: MachineConfigPool
metadata:
  name: worker
spec:
  maxUnavailable: 2
`

// widgetStub declares a namespaced kind kinds lacks; widget is an object of it in the policy namespace.
const (
	widgetStub = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: widgets.example.com
spec:
  group: example.com
  names: {kind: Widget, plural: widgets}
  scope: Namespaced
  versions: [{name: v1, served: true, storage: true}]
`
	widget = "apiVersion: example.com/v1\nkind: Widget\nmetadata: {name: w, namespace: policy}\n"
)

// TestSchemasServeKinds covers a lookup of a kind kinds lacks, declared in an element's schemas/.
func TestSchemasServeKinds(t *testing.T) {
	lookup := policyYAML("", configMap(`{{ (lookup "machineconfiguration.openshift.io/v1" "MachineConfigPool" "" "worker").spec.maxUnavailable }}`))
	hubLookup := policyYAML("", configMap(`{{hub len (lookup "example.com/v1" "Widget" "policy" "").items hub}}`))
	tests := []struct {
		name    string
		policy  string
		schemas []string
		want    string // failure substring, "" for none
		value   string // the resolved ConfigMap value when there is no failure
		skipped bool
	}{
		{name: "undeclared kind", policy: lookup, want: "goes in the element's schemas/"},
		// An object of the kind declares it too, with the scope its namespace implies.
		{name: "object only", policy: lookup, schemas: []string{workerPool}, value: "2"},
		{
			name:    "declared, no object",
			policy:  policyYAML("", configMap(`{{ len (lookup "machineconfiguration.openshift.io/v1" "MachineConfigPool" "" "").items }}`)),
			schemas: []string{mcpStub},
			value:   "0",
		},
		{name: "declared with an object", policy: lookup, schemas: []string{mcpStub, workerPool}, value: "2"},
		{name: "hub: undeclared kind", policy: hubLookup, want: "goes in the element's schemas/"},
		// The CRD declares the kind on the hub too; the managed cluster's objects stay off the hub.
		{name: "hub: declared", policy: hubLookup, schemas: []string{widgetStub, widget}, value: "0"},
		// An object declares its kind on the managed cluster only.
		{name: "hub: object only", policy: hubLookup, schemas: []string{widget}, want: "goes in the element's schemas/"},
		{
			name:    "namespace argument on a cluster-scoped kind",
			policy:  policyYAML("", configMap(`{{ (lookup "machineconfiguration.openshift.io/v1" "MachineConfigPool" "openshift" "worker").spec.maxUnavailable }}`)),
			schemas: []string{mcpStub, workerPool},
			value:   "2",
		},
		{
			name:    "skipped",
			policy:  policyYAML("", configMap(`{{ skipObject true }}`)),
			skipped: true,
		},
		{
			name:    "version not served",
			policy:  lookup,
			schemas: []string{strings.Replace(mcpStub, "served: true", "served: false", 1)},
			want:    "not installed",
		},
		{
			// A cluster-scoped Route would ignore the namespace and list the Route in other.
			name:   "built-in kind wins over a CRD",
			policy: policyYAML("", configMap(`{{ len (lookup "route.openshift.io/v1" "Route" "default" "").items }}`)),
			schemas: []string{
				strings.NewReplacer("machineconfigpools.machineconfiguration", "routes.route", "machineconfiguration.openshift.io", "route.openshift.io", "MachineConfigPool", "Route").Replace(mcpStub),
				"apiVersion: route.openshift.io/v1\nkind: Route\nmetadata: {name: r, namespace: other}\n",
			},
			value: "0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			objs, failures, err := Resolve([]byte(tt.policy), "spoke", liveObjects(t, tt.schemas...)...)
			if err != nil {
				if tt.want == "" || !strings.Contains(err.Error(), tt.want) {
					t.Fatal(err)
				}
				return
			}
			if tt.want != "" {
				if len(failures) != 1 || !strings.Contains(failures[0].Err, tt.want) {
					t.Fatalf("want one failure containing %q, got %+v", tt.want, failures)
				}
				return
			}
			if len(failures) > 0 || len(objs) != 1 || objs[0].Skipped != tt.skipped {
				t.Fatalf("want one object (skipped %v) and no failure, got %+v %+v", tt.skipped, objs, failures)
			}
			if tt.skipped {
				return
			}
			var cm struct{ Data struct{ V string } }
			if err := json.Unmarshal(objs[0].Definition, &cm); err != nil {
				t.Fatal(err)
			}
			if got := cm.Data.V; got != tt.value {
				t.Fatalf("want %q, got %q", tt.value, got)
			}
		})
	}
}

// TestSeedStaysOffHub covers --objects: a CRD dumped from the managed cluster serves its kind there,
// not on the hub.
func TestSeedStaysOffHub(t *testing.T) {
	seed := liveObjects(t, widgetStub)
	managed := policyYAML("", configMap(`{{ len (lookup "example.com/v1" "Widget" "policy" "").items }}`))
	if objs, failures, err := ResolveWithObjects([]byte(managed), "spoke", nil, seed); err != nil || len(failures) > 0 || len(objs) != 1 {
		t.Fatalf("managed lookup: want one object, got %+v %+v %v", objs, failures, err)
	}
	hub := policyYAML("", configMap(`{{hub len (lookup "example.com/v1" "Widget" "policy" "").items hub}}`))
	_, failures, err := ResolveWithObjects([]byte(hub), "spoke", nil, seed)
	if err != nil || len(failures) != 1 || !failures[0].Hub || !strings.Contains(failures[0].Err, "not installed") {
		t.Fatalf("hub lookup: want one hub failure, got %+v %v", failures, err)
	}
}

func TestConfigPolicies(t *testing.T) {
	disabled := strings.Replace(policyYAML("", configMap("x")), "  namespace: policy\n", "  namespace: policy\n  annotations: {"+disableTemplates+": \"true\"}\n", 1)
	rendered := policyYAML("", configMap("x")) + "---\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: cp-not}\n---\n" +
		strings.Replace(disabled, "name: cp\n", "name: cp-disabled\n", 1) + "---\n" +
		strings.Replace(policyYAML("", configMap("x")), "kind: ConfigurationPolicy", "kind: CertificatePolicy", 1)
	got, err := ConfigPolicies([]byte(rendered))
	if err != nil || strings.Join(got, ",") != "cp" {
		t.Fatalf("want [cp], got %v %v", got, err)
	}
	if _, err := ConfigPolicies([]byte("kind: [")); err == nil {
		t.Fatal("bad YAML: want an error")
	}
}

func TestSchemasInvalid(t *testing.T) {
	for name, crd := range map[string]string{
		"no scope": strings.Replace(mcpStub, "  scope: Cluster\n", "", 1),
		"no group": strings.Replace(mcpStub, "  group: machineconfiguration.openshift.io\n", "", 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := Resolve([]byte(policyYAML("", configMap("x"))), "spoke", liveObjects(t, crd)...)
			if err == nil || !strings.Contains(err.Error(), "needs spec.group") {
				t.Fatalf("want a spec error, got %v", err)
			}
		})
	}
}

func TestLoadObjects(t *testing.T) {
	dir := t.TempDir()
	if objs, err := LoadObjects(filepath.Join(dir, "absent")); err != nil || len(objs) != 0 {
		t.Fatalf("missing dir: want none, got %v %v", objs, err)
	}
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("pool.yaml", mcpStub+"---\n"+workerPool+"---\n")
	write("list.yaml", "apiVersion: v1\nkind: List\nitems:\n  - {apiVersion: v1, kind: ConfigMap, metadata: {name: a, namespace: default}}\n")
	write("notes.txt", "not yaml: [")
	objs, err := LoadObjects(dir)
	if err != nil || len(objs) != 3 {
		t.Fatalf("want 3 objects, a List's item included, got %d %v", len(objs), err)
	}
	if objs, err := LoadObjects(filepath.Join(dir, "list.yaml")); err != nil || len(objs) != 1 {
		t.Fatalf("one file: want its List item, got %v %v", objs, err)
	}
	if _, err := LoadSchemas(dir); err == nil || !strings.Contains(err.Error(), "not an apiextensions.k8s.io/v1 CustomResourceDefinition") {
		t.Fatalf("schemas/ with a MachineConfigPool: want a not-a-CRD error, got %v", err)
	}
	for name, bad := range map[string]string{
		"no name":           "apiVersion: v1\nkind: ConfigMap\n",
		"invalid version":   "apiVersion: a/b/c\nkind: Foo\nmetadata: {name: x}\n",
		"duplicate":         workerPool + "---\n" + workerPool,
		"v1beta1 CRD":       strings.Replace(mcpStub, "apiextensions.k8s.io/v1", "apiextensions.k8s.io/v1beta1", 1),
		"CRD without scope": strings.Replace(mcpStub, "  scope: Cluster\n", "", 1),
	} {
		t.Run(name, func(t *testing.T) {
			schemas := t.TempDir()
			if err := os.WriteFile(filepath.Join(schemas, "bad.yaml"), []byte(bad), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadSchemas(schemas); err == nil {
				t.Fatal("want an error")
			}
		})
	}
	if objs, err := LoadSchemas(filepath.Join(dir, "absent")); err != nil || len(objs) != 0 {
		t.Fatalf("missing schemas/: want none, got %v %v", objs, err)
	}
	// Merge keeps one copy of a CRD both schemas/ and --objects hold.
	if _, _, err := Resolve([]byte(policyYAML("", configMap("x"))), "spoke", Merge(liveObjects(t, mcpStub), liveObjects(t, mcpStub, workerPool))...); err != nil {
		t.Fatalf("merged: %v", err)
	}
	// Two sources seeding one object fail cleanly, not with the fake cluster's panic.
	if _, _, err := Resolve([]byte(policyYAML("", configMap("x"))), "spoke", liveObjects(t, mcpStub, mcpStub)...); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("duplicate live objects: want an error, got %v", err)
	}
}

// TestKinds guards the table: plurals the fake cluster files objects by, no duplicates, and every
// kind of a group client-go knows is one it recognizes.
func TestKinds(t *testing.T) {
	seen := map[schema.GroupVersionKind]bool{}
	for _, k := range kinds {
		gv, err := schema.ParseGroupVersion(k.gv)
		if err != nil {
			t.Fatal(err)
		}
		gvk := gv.WithKind(k.kind)
		if seen[gvk] {
			t.Errorf("%s listed twice", gvk)
		}
		seen[gvk] = true
		if plural, _ := meta.UnsafeGuessKindToResource(gvk); plural.Resource != k.plural {
			t.Errorf("%s: plural %q, the fake cluster uses %q", gvk, k.plural, plural.Resource)
		}
		if scheme.Scheme.IsVersionRegistered(gv) && !scheme.Scheme.Recognizes(gvk) {
			t.Errorf("%s: client-go does not know this kind", gvk)
		}
	}
}
