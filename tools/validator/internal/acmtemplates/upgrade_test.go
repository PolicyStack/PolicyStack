package acmtemplates

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"text/template"

	"github.com/Masterminds/sprig/v3"
	"github.com/stolostron/go-template-utils/v7/pkg/templates"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

const osus = "https://osus.example.com/api/upgrades_info/v1/graph"

var upgradeDir = filepath.Join(repoRoot, "stack/upgrade")

// upgradeRaw renders the upgrade element with the all-on profile and setString.
func upgradeRaw(t *testing.T, setString ...string) map[string]string {
	t.Helper()
	return renderRaw(t, upgradeDir, "upgrade", allOn, setString...)
}

// clusterVersion is a ClusterVersion that completed 4.18.3, with desiredUpdate, Progressing and extra
// status fields filled in.
func clusterVersion(desiredUpdate, progressing, extraStatus string) string {
	return fmt.Sprintf(`apiVersion: config.openshift.io/v1
kind: ClusterVersion
metadata: {name: version}
spec:
  clusterID: x
  desiredUpdate: %s
status:
  desired: {version: 4.18.3, image: "quay.io/r@sha256:A"}
  history: [{state: Completed, version: 4.18.3, image: "quay.io/r@sha256:A"}]
  conditions:
  - {type: Progressing, status: "%s", message: "Working towards 4.19.2"}
  - {type: Failing, status: "False", message: "not failing"}
  - {type: Invalid, status: "True", message: "spec.channel is invalid"}
  - {type: Upgradeable, status: "False", message: "admin ack required"}
  - {type: RetrievedUpdates, status: "False", reason: RemoteFailed, message: "Unable to retrieve available updates"}
  - {type: ReleaseAccepted, status: "False", reason: VerifyPayloadVersion, message: "Verifying payload failed"}
%s`, desiredUpdate, progressing, extraStatus)
}

// brownfield is what oc adm upgrade --force leaves: the running image, forced.
const brownfield = `{version: 4.18.3, image: "quay.io/r@sha256:A", force: true}`

// reachable lists 4.19.2 in availableUpdates.
const reachable = `  availableUpdates: [{version: 4.19.2, image: "quay.io/r@sha256:B"}]`

const hostedGuest = `apiVersion: config.openshift.io/v1
kind: Infrastructure
metadata: {name: cluster}
status: {controlPlaneTopology: External}
`

// TestUpgradeTrigger: the trigger clears a leftover image and force so the CVO reads version, leaves
// architecture and upstream alone, and renders nothing mid-upgrade, once done, or on an HCP guest.
func TestUpgradeTrigger(t *testing.T) {
	raw := upgradeRaw(t, "version=4.19.2", "stack.upgrade.config.upstream="+osus)["upgrade-trigger"]
	for _, tt := range []struct {
		name string
		live []string
		want bool
	}{
		{"brownfield", []string{clusterVersion(brownfield, "False", reachable)}, true},
		{"multi-arch", []string{clusterVersion(`{version: 4.18.3, image: "quay.io/r@sha256:A", architecture: Multi}`, "False", reachable)}, true},
		{"progressing", []string{clusterVersion(brownfield, "True", reachable)}, false},
		{"done", []string{strings.ReplaceAll(clusterVersion("{}", "False", ""), "4.18.3", "4.19.2")}, false},
		{"hosted guest", []string{clusterVersion(brownfield, "False", reachable), hostedGuest}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			objs := resolve(t, raw, tt.live...)
			if !tt.want {
				if objs != nil {
					t.Fatalf("resolved %+v, want nothing", objs)
				}
				return
			}
			o := find(t, objs, "ClusterVersion", "version")
			want := map[string]any{"version": "4.19.2", "image": "", "force": false}
			if got := nested(o, "spec", "desiredUpdate"); !reflect.DeepEqual(got, want) {
				t.Errorf("desiredUpdate %v, want %v", got, want)
			}
			if got := nested(o, "spec", "upstream"); got != nil {
				t.Errorf("trigger writes upstream %v", got)
			}
		})
	}
}

// TestUpgradeDisconnected: with no availableUpdates the guard blocks, and channel-pin still writes
// the OSUS upstream (without a channel when none is set) so the CVO can fill them. channel-pin
// renders only for a channel or upstream, and policies.channel.enabled gates both.
func TestUpgradeDisconnected(t *testing.T) {
	raws := upgradeRaw(t, "version=4.19.2", "stack.upgrade.config.upstream="+osus)
	live := clusterVersion("{}", "False", "")
	if objs := resolve(t, raws["upgrade-guard"], live); len(objs) != 1 || objs[0].ComplianceType != "mustnothave" {
		t.Errorf("guard resolved %+v, want one mustnothave", objs)
	}
	o := find(t, resolve(t, raws["channel-pin"], live), "ClusterVersion", "version")
	if got := field(o, "spec", "upstream"); got != osus {
		t.Errorf("channel-pin upstream %q, want %q", got, osus)
	}
	if got := nested(o, "spec", "channel"); got != nil {
		t.Errorf("channel-pin writes channel %v with none set", got)
	}
	if _, ok := upgradeRaw(t, "version=4.19.2")["channel-pin"]; ok {
		t.Error("channel-pin rendered with neither channel nor upstream")
	}
	off := filepath.Join(t.TempDir(), "off.yaml")
	if err := os.WriteFile(off, []byte("stack: {upgrade: {policies: {channel: {enabled: false}}}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := renderRaw(t, upgradeDir, "upgrade", append(allOn, off), "version=4.19.2", "channel=stable-4.19",
		"stack.upgrade.config.upstream="+osus)["channel-pin"]; ok {
		t.Error("channel-pin rendered with policies.channel off")
	}
}

// TestUpgradeReason: the guard and progress customMessage, run as the config-policy-controller does
// with ACM's sprig functions, append the ClusterVersion conditions that explain a hold, and fall back
// to the default message when related objects carry no status.
func TestUpgradeReason(t *testing.T) {
	all, fm := sprig.TxtFuncMap(), template.FuncMap{}
	for _, f := range templates.AvailableSprigFunctions() {
		fm[f] = all[f]
	}
	var cv map[string]any
	if err := yaml.Unmarshal([]byte(clusterVersion("{}", "True", "")), &cv); err != nil {
		t.Fatal(err)
	}
	msgs := customMessages(t, upgradeDir, "upgrade", allOn, "version=4.19.2")
	for _, name := range []string{"upgrade-guard", "upgrade-progress"} {
		t.Run(name, func(t *testing.T) {
			tmpl, err := template.New(name).Funcs(fm).Parse(msgs[name])
			if err != nil {
				t.Fatal(err)
			}
			run := func(object map[string]any) string {
				var b strings.Builder
				policy := map[string]any{"status": map[string]any{"relatedObjects": []any{map[string]any{"object": object}}}}
				if err := tmpl.Execute(&b, map[string]any{"DefaultMessage": "D", "Policy": policy}); err != nil {
					t.Fatal(err)
				}
				return b.String()
			}
			got := run(cv)
			for _, want := range []string{"D; ", "Progressing: Working towards 4.19.2", "Invalid: spec.channel is invalid",
				"RetrievedUpdates: Unable to retrieve available updates", "ReleaseAccepted: Verifying payload failed"} {
				if !strings.Contains(got, want) {
					t.Errorf("message %q lacks %q", got, want)
				}
			}
			for _, unwanted := range []string{"Upgradeable", "Failing"} {
				if strings.Contains(got, unwanted) {
					t.Errorf("message %q has %q", got, unwanted)
				}
			}
			if got := run(map[string]any{"kind": "ClusterVersion"}); got != "D" {
				t.Errorf("message without status %q, want the default", got)
			}
			var b strings.Builder
			if err := tmpl.Execute(&b, map[string]any{"DefaultMessage": "failed to resolve the template {{- fail }}\n: executing at <fail>: error calling fail: R"}); err != nil {
				t.Fatal(err)
			}
			if b.String() != "R" {
				t.Errorf("message from a failed check %q, want only its reason", b.String())
			}
		})
	}
}

// signatures is a labelled signature ConfigMap in openshift-config-managed holding binaryData keys.
func signatures(labelled bool, keys ...string) string {
	labels := ""
	if labelled {
		labels = "\n  labels: {release.openshift.io/verification-signatures: \"\"}"
	}
	data := ""
	for _, k := range keys {
		data += "\n  " + k + ": c2ln"
	}
	return "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: mirrored-release-signatures\n  namespace: openshift-config-managed" +
		labels + "\nbinaryData:" + data + "\n"
}

// TestUpgradeSignature: the signature check fails, naming the target's digest, unless a labelled
// ConfigMap in openshift-config-managed holds a signature for it, and is quiet when the target is not
// offered, already desired, reached, or the cluster is an HCP guest.
func TestUpgradeSignature(t *testing.T) {
	raw := upgradeRaw(t, "version=4.19.2")["upgrade-signature"]
	if raw == "" {
		t.Fatal("upgrade-signature not rendered in the all-on profile")
	}
	desired := strings.Replace(clusterVersion("{}", "False", reachable), "desired: {version: 4.18.3", "desired: {version: 4.19.2", 1)
	done := strings.ReplaceAll(clusterVersion("{}", "False", reachable), "4.18.3", "4.19.2")
	tag := strings.Replace(clusterVersion("{}", "False", reachable), "quay.io/r@sha256:B", "quay.io/r:4.19.2", 1)
	for _, tt := range []struct {
		name    string
		live    []string
		wantErr bool
	}{
		{"signed", []string{clusterVersion("{}", "False", reachable), signatures(true, "sha256-B-1")}, false},
		{"second of several", []string{clusterVersion("{}", "False", reachable), signatures(true, "sha256-A-1", "sha256-B-2")}, false},
		{"no ConfigMap", []string{clusterVersion("{}", "False", reachable)}, true},
		{"other release only", []string{clusterVersion("{}", "False", reachable), signatures(true, "sha256-A-1")}, true},
		{"prefix is not a match", []string{clusterVersion("{}", "False", reachable), signatures(true, "sha256-BC-1")}, true},
		{"unlabelled", []string{clusterVersion("{}", "False", reachable), signatures(false, "sha256-B-1")}, true},
		{"not offered", []string{clusterVersion("{}", "False", "")}, false},
		{"tag, not digest", []string{tag}, false},
		{"already desired", []string{desired}, false},
		{"done", []string{done}, false},
		{"hosted guest", []string{clusterVersion("{}", "False", reachable), hostedGuest}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			objs, err := tryResolve(t, raw, tt.live...)
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "4.19.2 (quay.io/r@sha256:B)") {
					t.Fatalf("err %v, want one naming the target and its image", err)
				}
				return
			}
			if err != nil || objs != nil {
				t.Fatalf("resolved %+v, %v; want nothing", objs, err)
			}
		})
	}
}

// TestUpgradeSignatureDependency: the trigger waits for upgrade-signature only while it is enabled,
// and the default render has no upgrade-signature at all.
func TestUpgradeSignatureDependency(t *testing.T) {
	deps := func(valueFiles []string) (map[string][]string, bool) {
		out, sig := map[string][]string{}, false
		dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(helmTemplate(t, upgradeDir, "upgrade", valueFiles, "version=4.19.2")), 4096)
		for {
			var doc struct {
				Spec struct {
					PolicyTemplates []struct {
						ExtraDependencies []struct {
							Name string `json:"name"`
						} `json:"extraDependencies"`
						ObjectDefinition struct {
							Metadata struct {
								Name string `json:"name"`
							} `json:"metadata"`
						} `json:"objectDefinition"`
					} `json:"policy-templates"`
				} `json:"spec"`
			}
			if err := dec.Decode(&doc); err == io.EOF {
				break
			} else if err != nil {
				t.Fatal(err)
			}
			for _, pt := range doc.Spec.PolicyTemplates {
				name := pt.ObjectDefinition.Metadata.Name
				sig = sig || name == "upgrade-signature"
				for _, d := range pt.ExtraDependencies {
					out[name] = append(out[name], d.Name)
				}
			}
		}
		return out, sig
	}
	if got, sig := deps(allOn); !sig || !reflect.DeepEqual(got["upgrade-trigger"], []string{"upgrade-guard", "upgrade-signature"}) {
		t.Errorf("enabled: signature rendered %v, trigger waits for %v", sig, got["upgrade-trigger"])
	}
	defaults := []string{allOn[0], filepath.Join(repoRoot, "values.yaml")}
	if got, sig := deps(defaults); sig || !reflect.DeepEqual(got["upgrade-trigger"], []string{"upgrade-guard"}) {
		t.Errorf("default: signature rendered %v, trigger waits for %v", sig, got["upgrade-trigger"])
	}
}

// conditionalUpdate lists 4.19.2 only under conditionalUpdates with Recommended status and the named
// risks, as the CVO does when a risk matches (False) or cannot be evaluated (Unknown).
func conditionalUpdate(recommended string, risks ...string) string {
	out := "  conditionalUpdates:\n  - release: {version: 4.19.2, image: \"quay.io/r@sha256:B\"}\n    risks:"
	for _, r := range risks {
		out += fmt.Sprintf("\n    - {name: %s, url: \"https://issues.redhat.com/browse/%s\", message: m, matchingRules: [{type: Always}]}", r, r)
	}
	return out + fmt.Sprintf("\n    conditions: [{type: Recommended, status: \"%s\", reason: r, message: m}]", recommended)
}

// TestUpgradeConditional: a conditional target holds at the guard until config.acceptRisks lists every
// risk on it. With acceptRisks set the guard names the rest; unset, it resolves the plain existence
// check as before. Once accepted, the trigger writes the conditionalUpdates image next to the version,
// as oc adm upgrade --allow-not-recommended does, because the CVO resolves a version alone only from
// availableUpdates, and clears architecture, which the API rejects next to an image.
func TestUpgradeConditional(t *testing.T) {
	both := clusterVersion("{}", "False", conditionalUpdate("False", "RiskA", "RiskB"))
	multi := clusterVersion(`{version: 4.18.3, architecture: Multi}`, "False", conditionalUpdate("False", "RiskA"))
	for _, tt := range []struct {
		name, accept, live string
		hold               bool     // guard resolves the plain mustnothave
		wantErr            []string // guard reason must contain each
		notErr             []string
		image              string // trigger desiredUpdate.image; non-empty also clears architecture
	}{
		{"unset", "", both, true, nil, nil, ""},
		{"one of two", "{RiskA}", both, false, []string{"4.19.2 is a conditional update", "RiskB (https://issues.redhat.com/browse/RiskB)"}, []string{"RiskA"}, ""},
		{"other risk", "{RiskC}", both, false, []string{"RiskA (https://issues.redhat.com/browse/RiskA)", "RiskB ("}, nil, ""},
		{"all accepted", "{RiskB,RiskA,RiskC}", both, false, nil, nil, "quay.io/r@sha256:B"},
		{"unknown, accepted", "{RiskA}", clusterVersion("{}", "False", conditionalUpdate("Unknown", "RiskA")), false, nil, nil, "quay.io/r@sha256:B"},
		{"multi-arch, accepted", "{RiskA}", multi, false, nil, nil, "quay.io/r@sha256:B"},
		{"recommended stays version-only", "{RiskA}", clusterVersion("{}", "False", reachable+"\n"+conditionalUpdate("True", "RiskA")), false, nil, nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			set := []string{"version=4.19.2"}
			if tt.accept != "" {
				set = append(set, "stack.upgrade.config.acceptRisks="+tt.accept)
			}
			raws := upgradeRaw(t, set...)
			objs, err := tryResolve(t, raws["upgrade-guard"], tt.live)
			switch {
			case tt.hold:
				if err != nil || len(objs) != 1 || objs[0].ComplianceType != "mustnothave" {
					t.Fatalf("guard resolved %+v, %v; want one mustnothave", objs, err)
				}
			case tt.wantErr != nil && err == nil:
				t.Fatalf("guard resolved %+v, want an error", objs)
			case tt.wantErr == nil && (err != nil || objs != nil):
				t.Fatalf("guard resolved %+v, %v; want Compliant", objs, err)
			}
			reason := ""
			if err != nil {
				_, reason, _ = strings.Cut(err.Error(), "error calling fail: ")
			}
			for _, w := range tt.wantErr {
				if !strings.Contains(reason, w) {
					t.Errorf("guard reason %q lacks %q", reason, w)
				}
			}
			for _, w := range tt.notErr {
				if strings.Contains(reason, w) {
					t.Errorf("guard reason %q names accepted %q", reason, w)
				}
			}
			o := find(t, resolve(t, raws["upgrade-trigger"], tt.live), "ClusterVersion", "version")
			want := map[string]any{"version": "4.19.2", "image": tt.image, "force": false}
			if tt.image != "" {
				want["architecture"] = ""
			}
			if got := nested(o, "spec", "desiredUpdate"); !reflect.DeepEqual(got, want) {
				t.Errorf("desiredUpdate %v, want %v", got, want)
			}
		})
	}
	// A plain miss (neither offered nor conditional) still holds with the existence check.
	if objs := resolve(t, upgradeRaw(t, "version=4.19.2", "stack.upgrade.config.acceptRisks={RiskA}")["upgrade-guard"],
		clusterVersion("{}", "False", "")); len(objs) != 1 || objs[0].ComplianceType != "mustnothave" {
		t.Errorf("guard resolved %+v on a plain miss, want one mustnothave", objs)
	}
}

// TestUpgradeConditionalSignature: the signature check reads an accepted conditional target's image,
// and stays quiet for one whose risks are not all accepted (the guard reports that).
func TestUpgradeConditionalSignature(t *testing.T) {
	live := clusterVersion("{}", "False", conditionalUpdate("False", "RiskA"))
	accepted := upgradeRaw(t, "version=4.19.2", "stack.upgrade.config.acceptRisks={RiskA}")["upgrade-signature"]
	if _, err := tryResolve(t, accepted, live); err == nil || !strings.Contains(err.Error(), "4.19.2 (quay.io/r@sha256:B)") {
		t.Errorf("err %v, want one naming the conditional image", err)
	}
	if objs, err := tryResolve(t, accepted, live, signatures(true, "sha256-B-1")); err != nil || objs != nil {
		t.Errorf("resolved %+v, %v with the signature present; want nothing", objs, err)
	}
	if objs, err := tryResolve(t, upgradeRaw(t, "version=4.19.2")["upgrade-signature"], live); err != nil || objs != nil {
		t.Errorf("resolved %+v, %v for an unaccepted conditional target; want nothing", objs, err)
	}
}
