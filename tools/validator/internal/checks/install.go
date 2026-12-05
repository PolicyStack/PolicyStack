package checks

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/cascade"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/chart"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/fixtures"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/render"
)

// InstallCheck (POLICY071) checks install/: the pointer ApplicationSet policystack-install that the
// bootstrap command applies, and the chart that the Application policystack it generates syncs on
// every hub. Nothing else renders install/. It evaluates the pointer for every hub file, and the
// policystack and policystack-lifecycle ApplicationSets over the fleet files, against what the
// validator renders. Runner and Root are set by run.buildRegistry; the check does nothing without
// them.
type InstallCheck struct {
	Runner *render.Runner
	Root   string
}

func (InstallCheck) ID() string   { return "POLICY071" }
func (InstallCheck) Phase() Phase { return PhaseRepo }

const (
	// backupLabel keeps an object out of ACM backup. Restored on a passive hub, an ApplicationSet
	// would rebuild the old hub's clusters there (docs/guides/lifecycle.md#hub-disaster-recovery).
	backupLabel = "velero.io/exclude-from-backup"
	// operatorKinds is what install/operators renders from the acm and gitops values, sorted.
	operatorKinds = "MultiClusterHub,Namespace,Namespace,OperatorGroup,OperatorGroup,Subscription,Subscription"
	// syncOptions is the annotation that keeps the Application policystack from pruning or deleting
	// an install object.
	syncOptions = "argocd.argoproj.io/sync-options"
	// pointer is the ApplicationSet the bootstrap command applies, and pointerApp the Application it
	// generates. Neither name ever changes (docs/reference/compatibility.md).
	pointer, pointerApp = "policystack-install", "policystack"
	// ciRepo is the gitRepo install/ is rendered with.
	ciRepo = "https://example.invalid/r.git"
)

// backupExcluded are the install kinds ACM backup would restore.
var backupExcluded = []string{"ApplicationSet", "GitOpsCluster", "Placement"}

func (c *InstallCheck) Run(ctx Context) []Finding {
	dir := filepath.Join(c.Root, "install")
	if c.Runner == nil || !render.FileExists(filepath.Join(dir, "Chart.yaml")) {
		return nil
	}
	bg, values := context.Background(), filepath.Join(dir, "values.yaml")
	var out []Finding
	report := func(file, msg string) {
		out = append(out, Finding{RuleID: c.ID(), Severity: SevError, Message: msg, File: file})
	}
	// A real hub file's name, so the hub's Applications evaluate for it.
	hub := "ci"
	if i := slices.IndexFunc(ctx.Clusters, func(cl *fixtures.Cluster) bool { return cl.IsHub }); i >= 0 {
		hub = ctx.Clusters[i].Name
	}
	required := []string{"hubName=" + hub, "gitRepo=" + ciRepo}

	if msg, err := c.Runner.Lint(bg, dir, "--set-string", required[0], "--set-string", required[1]); err != nil {
		report(dir, "helm lint failed: "+truncate(msg, 800))
	}
	for _, kv := range required {
		key, _, _ := strings.Cut(kv, "=")
		if tr := c.Runner.Template(bg, dir, "ci", nil, append(slices.Clone(required), key+"=")); !strings.Contains(tr.Stderr, key+" must be set") {
			report(values, key+" is not required: an install without it must fail")
		}
	}
	ns, _ := chart.LoadPolicyNamespace(values)
	if root, _ := chart.LoadPolicyNamespace(filepath.Join(c.Root, "values.yaml")); ns == "" || ns != root {
		report(values, fmt.Sprintf("policyNamespace %q must equal %q in values.yaml, which the elements read", ns, root))
	}

	if tr := c.Runner.Template(bg, dir, "ci", nil, required); tr.Err != nil {
		report(dir, "helm template failed: "+truncate(tr.Stderr, 800))
	} else {
		objs := objects(tr.Stdout)
		for _, o := range objs {
			where := o.Kind + " " + o.Metadata.Name
			if opts := strings.Split(o.Metadata.Annotations[syncOptions], ","); !slices.Contains(opts, "Prune=false") || !slices.Contains(opts, "Delete=false") {
				report(dir, fmt.Sprintf("%s has no %s: Prune=false,Delete=false annotation, so the Application %s could prune or delete it", where, syncOptions, pointerApp))
			}
			if !slices.Contains(backupExcluded, o.Kind) {
				continue
			}
			if o.Metadata.Labels[backupLabel] != "true" {
				report(dir, fmt.Sprintf("%s has no %s: \"true\" label, so ACM backup restores it on a passive hub", where, backupLabel))
			}
			if o.Kind == "ApplicationSet" && o.Spec.Template.Metadata.Labels[backupLabel] != "true" {
				report(dir, fmt.Sprintf("%s template has no %s: \"true\" label, so ACM backup restores its Applications on a passive hub", where, backupLabel))
			}
		}
		for _, msg := range c.evaluateAll(ctx, objs, hub) {
			report(dir, msg)
		}
	}

	ops := filepath.Join(dir, "operators")
	tr := c.Runner.Template(bg, ops, "ci", []string{
		filepath.Join(c.Root, "stack", "acm", "values.yaml"), filepath.Join(c.Root, "stack", "gitops", "values.yaml"),
	}, nil)
	var kinds []string
	for _, o := range objects(tr.Stdout) {
		kinds = append(kinds, o.Kind)
	}
	slices.Sort(kinds)
	if got := strings.Join(kinds, ","); tr.Err != nil || got != operatorKinds {
		report(ops, fmt.Sprintf("renders %q from the acm and gitops values, want %q: %s", got, operatorKinds, truncate(tr.Stderr, 800)))
	}
	return out
}

// object is the part of a rendered install object POLICY071 reads. raw is the whole object as JSON.
type object struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name        string            `json:"name"`
		Labels      map[string]any    `json:"labels"`
		Annotations map[string]string `json:"annotations"`
	} `json:"metadata"`
	Spec struct {
		Template struct {
			Metadata struct {
				Labels map[string]any `json:"labels"`
			} `json:"metadata"`
		} `json:"template"`
		SyncPolicy struct {
			PreserveResourcesOnDeletion bool `json:"preserveResourcesOnDeletion"`
		} `json:"syncPolicy"`
		Generators []struct {
			Git *struct {
				RepoURL  string `json:"repoURL"`
				Revision string `json:"revision"`
				Files    []struct {
					Path string `json:"path"`
				} `json:"files"`
			} `json:"git"`
		} `json:"generators"`
	} `json:"spec"`
	raw json.RawMessage
}

// objects decodes a render, skipping empty documents.
func objects(rendered []byte) []object {
	var out []object
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(rendered), 4096)
	for {
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return out
		}
		o := object{raw: raw}
		if json.Unmarshal(raw, &o) == nil && o.Kind != "" {
			out = append(out, o)
		}
	}
}

// application is the part of an evaluated Application POLICY071 compares.
type application struct {
	Metadata struct {
		Name       string   `json:"name"`
		Finalizers []string `json:"finalizers"`
	} `json:"metadata"`
	Spec struct {
		Source struct {
			RepoURL        string `json:"repoURL"`
			Path           string `json:"path"`
			TargetRevision string `json:"targetRevision"`
			Helm           struct {
				ReleaseName  string         `json:"releaseName"`
				ValuesObject map[string]any `json:"valuesObject"`
			} `json:"helm"`
		} `json:"source"`
		SyncPolicy struct {
			Automated   *automated `json:"automated"`
			SyncOptions []string   `json:"syncOptions"`
			Retry       *struct {
				Limit int `json:"limit"`
			} `json:"retry"`
		} `json:"syncPolicy"`
	} `json:"spec"`
}

type automated struct {
	Prune    bool `json:"prune"`
	SelfHeal bool `json:"selfHeal"`
}

// field is one evaluated value and the value it must have.
type field struct {
	name      string
	got, want any
	why       string
}

// evaluateAll evaluates the ApplicationSets in objs, rendered for hub, as Argo CD does, and returns
// the first mismatch of each: the pointer for every hub file (a stand-in without keys when there is
// none), policystack for every element under stack/ and every fleet file its hub reads, and
// policystack-lifecycle for every fleet file with hub. A fleet file with an issue is POLICY050's.
func (c *InstallCheck) evaluateAll(ctx Context, objs []object, hub string) []string {
	sets := map[string]object{}
	for _, o := range objs {
		if o.Kind == "ApplicationSet" {
			sets[o.Metadata.Name] = o
		}
	}
	p, ok := sets[pointer]
	if !ok {
		return []string{"renders no ApplicationSet " + pointer + ": the bootstrap command would apply nothing"}
	}
	var out []string
	for _, set := range []string{"policystack", "policystack-lifecycle"} {
		if _, ok := sets[set]; !ok {
			out = append(out, "renders no ApplicationSet "+set+": its name never changes (docs/reference/compatibility.md)")
		}
	}
	if !p.Spec.SyncPolicy.PreserveResourcesOnDeletion {
		out = append(out, fmt.Sprintf("ApplicationSet %s must set syncPolicy.preserveResourcesOnDeletion: true, or deleting it deletes the Application %s and its objects", pointer, pointerApp))
	}
	file := "fleet/hubs/" + hub + ".yaml"
	if g := p.Spec.Generators; len(g) != 1 || g[0].Git == nil || len(g[0].Git.Files) != 1 ||
		g[0].Git.Files[0].Path != file || g[0].Git.Revision != "HEAD" || g[0].Git.RepoURL != ciRepo {
		out = append(out, fmt.Sprintf("ApplicationSet %s must have one git files generator reading %s at revision HEAD of gitRepo: "+
			"otherwise it generates no Application, and nothing recovers the hub but the bootstrap command", pointer, file))
	}

	var hubs, files []*fixtures.Cluster
	for _, cl := range ctx.Clusters {
		switch {
		case len(cl.Issues) > 0: // POLICY050's
		case cl.IsHub:
			hubs = append(hubs, cl)
		default:
			files = append(files, cl)
		}
	}
	if len(hubs) == 0 {
		hubs = []*fixtures.Cluster{{Name: hub, IsHub: true}}
	}
	values := map[string]any{"gitRepo": ciRepo, "hubName": hub}
	evaluate := func(set string, cl *fixtures.Cluster, params map[string]any, want func(application) []field) bool {
		where := cmp.Or(cl.SourceFile, "a hub file without keys")
		if rel, err := filepath.Rel(c.Root, cl.SourceFile); err == nil && cl.SourceFile != "" && !strings.HasPrefix(rel, "..") {
			where = filepath.ToSlash(rel)
		}
		o, ok := sets[set]
		if !ok {
			return false // reported above
		}
		data, err := cascade.Evaluate(o.raw, params)
		var app application
		if err == nil {
			err = json.Unmarshal(data, &app)
		}
		if err != nil {
			out = append(out, fmt.Sprintf("ApplicationSet %s cannot be evaluated for %s: %v", set, where, err))
			return false
		}
		for _, f := range want(app) {
			if !reflect.DeepEqual(f.got, f.want) {
				got, _ := json.Marshal(f.got)
				w, _ := json.Marshal(f.want)
				out = append(out, fmt.Sprintf("Application %s from ApplicationSet %s for %s: %s is %s, want %s%s", app.Metadata.Name, set, where, f.name, got, w, f.why))
				return false
			}
		}
		return true
	}

	for _, h := range hubs {
		params, err := fileParams(h, "fleet/hubs")
		if err != nil {
			out = append(out, err.Error())
			continue
		}
		ok := evaluate(pointer, h, params, func(a application) []field {
			sp := a.Spec.SyncPolicy
			return []field{
				{"metadata.name", a.Metadata.Name, pointerApp, ": bootstrap, docs and upgrades name it"},
				{"spec.source.targetRevision", a.Spec.Source.TargetRevision, cmp.Or(h.InstallRevision, "HEAD"), ": it must follow installRevision, else HEAD"},
				{"spec.source.path", a.Spec.Source.Path, "install", ""},
				{"spec.source.repoURL", a.Spec.Source.RepoURL, ciRepo, ": it must be gitRepo"},
				{"spec.source.helm.releaseName", a.Spec.Source.Helm.ReleaseName, pointerApp, ""},
				{"spec.syncPolicy.automated", sp.Automated, &automated{SelfHeal: true}, ": it must heal drift and never prune an install object"},
				{"metadata.finalizers", a.Metadata.Finalizers, []string(nil), ": deleting the Application must leave the install running"},
				{"ServerSideApply=true in spec.syncPolicy.syncOptions", slices.Contains(sp.SyncOptions, "ServerSideApply=true"), false,
					": a server-side dry run sends the ManagedClusterSetBinding to ACM's bind check before the ClusterRole that grants bind exists"},
				{"a positive spec.syncPolicy.retry.limit", sp.Retry != nil && sp.Retry.Limit > 0, true,
					": the first sync waits for RBAC, and an unbounded retry blocks the next commit"},
				{"spec.source.helm.valuesObject", a.Spec.Source.Helm.ValuesObject, values,
					": only the values the bootstrap command sets, so every other default follows install/values.yaml at installRevision"},
			}
		})
		if !ok {
			break
		}
	}

	var elements []*chart.Element
	for _, el := range ctx.AllElements {
		if rel, err := filepath.Rel(c.Root, el.Dir); err == nil && filepath.Dir(rel) == "stack" {
			elements = append(elements, el)
		}
	}
	// The hub's Applications read its hub file; every other cluster its own fleet file.
	readers := slices.Clone(files)
	for _, h := range hubs {
		if h.Name == hub && h.SourceFile != "" {
			readers = append(readers, h)
		}
	}
day2:
	for _, cl := range readers {
		dir := "fleet"
		if cl.IsHub {
			dir = "fleet/hubs"
		}
		params, err := fileParams(cl, dir)
		if err != nil {
			out = append(out, err.Error())
			break
		}
		// The git files generator sets fleet.path (pathParamPrefix: fleet), the clusters generator
		// name and metadata.labels.
		labels := map[string]any{"clusterID": "id"}
		params["fleet"], params["name"] = map[string]any{"path": params["path"]}, cl.Name
		if cl.IsHub {
			labels["local-cluster"], params["name"] = "true", "local-cluster"
		}
		params["metadata"] = map[string]any{"labels": labels}
		for _, el := range elements {
			rel, _ := filepath.Rel(c.Root, el.Dir)
			params["path"] = map[string]any{"path": filepath.ToSlash(rel), "basenameNormalized": filepath.Base(el.Dir)}
			release := cascade.Resolve(cl, el.Dir, el.ChartName, c.Root, filepath.Join(c.Root, "values")).ReleaseName
			if !evaluate("policystack", cl, params, func(a application) []field {
				return append([]field{{"metadata.name", a.Metadata.Name, release, ": the validator renders that release name"}}, upgradeFields(a, cl)...)
			}) {
				break day2
			}
		}
	}
	for _, cl := range files {
		if cl.Hub == "" {
			continue
		}
		params, err := fileParams(cl, "fleet")
		if err != nil {
			out = append(out, err.Error())
			break
		}
		params["name"] = "local-cluster"
		params["metadata"] = map[string]any{"labels": map[string]any{"local-cluster": "true"}}
		release := cascade.Resolve(cl, filepath.Join(c.Root, "lifecycle"), "lifecycle", c.Root, filepath.Join(c.Root, "values")).ReleaseName
		in, ok := params["install"].(map[string]any)
		if !ok {
			in = map[string]any{} // the ApplicationSet's dig "install" dict
		}
		if !evaluate("policystack-lifecycle", cl, params, func(a application) []field {
			vo := a.Spec.Source.Helm.ValuesObject
			return append([]field{
				{"metadata.name", a.Metadata.Name, release, ": the validator renders that release name"},
				{"valuesObject.hub", vo["hub"], cl.Hub, ""},
				{"valuesObject.state", vo["state"], cmp.Or(cl.State, "present"), ""},
				{"valuesObject.install", vo["install"], in, ": the validator renders the fleet file's install map"},
			}, upgradeFields(a, cl)...)
		}) {
			break
		}
	}
	return out
}

// fileParams returns what Argo CD's git files generator passes for fleet file cl, in dir: its keys,
// read as YAML 1.1, and path. A stand-in without a file has only path.
func fileParams(cl *fixtures.Cluster, dir string) (map[string]any, error) {
	params := map[string]any{}
	if cl.SourceFile != "" {
		data, err := os.ReadFile(cl.SourceFile)
		if err != nil {
			return nil, err
		}
		if err := sigsyaml.Unmarshal(data, &params); err != nil {
			return nil, fmt.Errorf("%s: %w", cl.SourceFile, err)
		}
	}
	if params == nil {
		params = map[string]any{} // an empty file
	}
	params["path"] = map[string]any{"path": dir, "filename": cl.Name + ".yaml"}
	return params, nil
}

// upgradeFields are the version and channel an Application must inject: the fleet file's, as the
// validator passes them, and none when unset.
func upgradeFields(a application, cl *fixtures.Cluster) []field {
	var out []field
	for _, kv := range [][2]string{{"version", cl.Version}, {"channel", cl.Channel}} {
		var want any
		if kv[1] != "" {
			want = kv[1]
		}
		out = append(out, field{"valuesObject." + kv[0], a.Spec.Source.Helm.ValuesObject[kv[0]], want, ": the validator renders the fleet file's"})
	}
	return out
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
