package acmtemplates

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stolostron/go-template-utils/v7/pkg/templates"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/render"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/testenv"
)

var quayDir = filepath.Join(repoRoot, "stack/quay")

// quaySecret is a live Secret in quay-enterprise with data base64-encoded.
func quaySecret(name string, data map[string]string) string {
	enc := map[string]string{}
	for k, v := range data {
		enc[k] = base64.StdEncoding.EncodeToString([]byte(v))
	}
	out, _ := json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "Secret",
		"metadata": map[string]string{"name": name, "namespace": "quay-enterprise"},
		"data":     enc,
	})
	return string(out)
}

// quayConfig resolves deploy-bundle for config (a YAML flow map) with live objects and returns
// config.yaml as written and parsed.
func quayConfig(t *testing.T, config string, live ...string) (string, map[string]any) {
	t.Helper()
	o := find(t, resolveTemplate(t, quayDir, "quay", quayOn(t, ", config: "+config), "deploy-bundle", live...), "Secret", "quay-registry-config-bundle")
	raw := field(o, "stringData", "config.yaml")
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("config.yaml: %v\n%s", err, raw)
	}
	return raw, parsed
}

// TestQuayExternalDefault: managed components leave config.yaml exactly as before the database and
// storage keys existed, and the operator gets none of the fields it rejects for a managed component.
func TestQuayExternalDefault(t *testing.T) {
	const want = `FEATURE_USER_INITIALIZE: false
BROWSER_API_CALLS_XHR_ONLY: false
FEATURE_USER_CREATION: false
SUPER_USERS:
  - quayadmin
`
	for name, config := range map[string]string{
		"defaults":              "{}",
		"managed with keys set": `{database: {secret: db}, storage: {type: s3, bucket: b, secret: s}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if got, _ := quayConfig(t, config); got != want {
				t.Errorf("config.yaml\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// TestQuayExternalDatabase: DB_URI is the Secret's uri verbatim, characters YAML gives meaning to
// included, and a missing Secret fails the bundle instead of writing an empty DB_URI.
func TestQuayExternalDatabase(t *testing.T) {
	const config = `{components: {postgres: false}, database: {secret: quay-db-app}}`
	const uri = `postgresql://quay:p@ss: #"x'@quay-db-rw.quay-enterprise.svc:5432/quay`
	_, got := quayConfig(t, config, quaySecret("quay-db-app", map[string]string{"uri": uri}))
	if got["DB_URI"] != uri {
		t.Errorf("DB_URI %q, want %q", got["DB_URI"], uri)
	}
	for k := range got {
		if strings.HasPrefix(k, "DISTRIBUTED_STORAGE") {
			t.Errorf("%s set with objectstorage managed", k)
		}
	}

	files := quayOn(t, ", config: "+config)
	r, err := NewResolver(templates.Config{})
	if err != nil {
		t.Fatal(err)
	}
	od := objectDefinition(t, quayDir, "Secret", "quay-registry-config-bundle", files[len(files)-1])
	if _, err := r.ResolveTemplate(od, nil, &templates.ResolveOptions{}); !apierrors.IsNotFound(err) {
		t.Errorf("resolve without the database Secret: %v, want NotFound", err)
	}
}

// TestQuayExternalStorage: each type renders its driver with the field names Quay reads, the
// credentials from the Secret, and the single default location.
func TestQuayExternalStorage(t *testing.T) {
	creds := quaySecret("quay-bucket", map[string]string{"AWS_ACCESS_KEY_ID": "AKIA", "AWS_SECRET_ACCESS_KEY": `s3cr3t: #"x'`})
	for _, tt := range []struct{ name, storage, want string }{
		{"s3 minimal", `{type: s3, bucket: quay, secret: quay-bucket}`,
			`default: [S3Storage, {s3_bucket: quay, storage_path: /datastorage/registry, s3_access_key: AKIA, s3_secret_key: "s3cr3t: #\"x'"}]`},
		// Both keys pass through; Quay then connects to s3.<region>.amazonaws.com and ignores host.
		{"s3 host and region", `{type: s3, host: s3.eu-west-1.amazonaws.com, region: eu-west-1, bucket: quay, path: /quay, secret: quay-bucket}`,
			`default: [S3Storage, {s3_bucket: quay, host: s3.eu-west-1.amazonaws.com, s3_region: eu-west-1, storage_path: /quay,
			  s3_access_key: AKIA, s3_secret_key: "s3cr3t: #\"x'"}]`},
		{"radosgw", `{type: radosgw, host: minio.example.com, port: 9000, secure: false, bucket: quay, secret: quay-bucket}`,
			`default: [RadosGWStorage, {hostname: minio.example.com, port: 9000, is_secure: false, bucket_name: quay,
			  storage_path: /datastorage/registry, access_key: AKIA, secret_key: "s3cr3t: #\"x'"}]`},
		{"radosgw defaults", `{type: radosgw, host: rgw.example.com, bucket: quay, secret: quay-bucket, region: ignored}`,
			`default: [RadosGWStorage, {hostname: rgw.example.com, port: 443, is_secure: true, bucket_name: quay,
			  storage_path: /datastorage/registry, access_key: AKIA, secret_key: "s3cr3t: #\"x'"}]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, got := quayConfig(t, `{components: {objectstorage: false}, storage: `+tt.storage+`}`, creds)
			wantYAML(t, got["DISTRIBUTED_STORAGE_CONFIG"], tt.want)
			wantYAML(t, got["DISTRIBUTED_STORAGE_DEFAULT_LOCATIONS"], `[]`)
			wantYAML(t, got["DISTRIBUTED_STORAGE_PREFERENCE"], `[default]`)
			if _, ok := got["DB_URI"]; ok {
				t.Error("DB_URI set with postgres managed")
			}
		})
	}
}

// TestQuayExternalRejected: an unmanaged component without the settings it needs fails the render,
// instead of a bundle the operator blocks the rollout on.
func TestQuayExternalRejected(t *testing.T) {
	runner := render.New(testenv.Helm(t))
	if err := runner.EnsureDeps(t.Context(), quayDir); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, config, want string }{
		{"postgres without secret", `{components: {postgres: false}}`, "config.database.secret is required"},
		{"objectstorage without type", `{components: {objectstorage: false}, storage: {bucket: b, secret: s}}`, `must be s3 or radosgw with components.objectstorage: false, not ""`},
		{"unknown type", `{components: {objectstorage: false}, storage: {type: rhocs, bucket: b, secret: s}}`, `not "rhocs"`},
		{"no bucket", `{components: {objectstorage: false}, storage: {type: s3, secret: s}}`, "config.storage.bucket is required"},
		{"no secret", `{components: {objectstorage: false}, storage: {type: s3, bucket: b}}`, "config.storage.secret is required"},
		{"radosgw without host", `{components: {objectstorage: false}, storage: {type: radosgw, bucket: b, secret: s}}`, "config.storage.host is required with storage.type: radosgw"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := runner.Template(t.Context(), quayDir, "quay", quayOn(t, ", config: "+tt.config), nil)
			if res.Err == nil || !strings.Contains(res.Stderr, tt.want) {
				t.Fatalf("want %q, got err %v: %s", tt.want, res.Err, res.Stderr)
			}
		})
	}
}

// TestQuayReady: deploy reports the operator's rollout, which is where a bundle missing a field an
// unmanaged component needs shows up (RolloutBlocked=True).
func TestQuayReady(t *testing.T) {
	files := quayOn(t, "")
	rendered := helmTemplate(t, quayDir, "quay", files)
	if got := remediationActions(t, rendered)["deploy-ready"]; got != "InformOnly" {
		t.Errorf("deploy-ready remediationAction %q, want InformOnly", got)
	}
	// Waiting for deploy-registry keeps the check Pending, not NonCompliant on a missing CRD,
	// until the operator is installed.
	var deps []map[string]string
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(rendered), 4096)
	for {
		var doc struct {
			Spec struct {
				PolicyTemplates []struct {
					ExtraDependencies []map[string]string `json:"extraDependencies"`
					ObjectDefinition  struct {
						Metadata struct {
							Name string `json:"name"`
						} `json:"metadata"`
					} `json:"objectDefinition"`
				} `json:"policy-templates"`
			} `json:"spec"`
		}
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		for _, pt := range doc.Spec.PolicyTemplates {
			if pt.ObjectDefinition.Metadata.Name == "deploy-ready" {
				deps = append(deps, pt.ExtraDependencies...)
			}
		}
	}
	want := []map[string]string{{
		"apiVersion": "policy.open-cluster-management.io/v1", "kind": "ConfigurationPolicy",
		"name": "deploy-registry", "compliance": "Compliant",
	}}
	if !reflect.DeepEqual(deps, want) {
		t.Errorf("deploy-ready extraDependencies %v, want %v", deps, want)
	}

	o := find(t, resolveTemplate(t, quayDir, "quay", files, "deploy-ready"), "QuayRegistry", "registry")
	if o.ComplianceType != "musthave" {
		t.Errorf("complianceType %q, want musthave", o.ComplianceType)
	}
	wantYAML(t, nested(o, "status"), `conditions:
  - {type: Available, status: "True"}
  - {type: ComponentsCreated, status: "True"}
  - {type: RolloutBlocked, status: "False"}`)
}
