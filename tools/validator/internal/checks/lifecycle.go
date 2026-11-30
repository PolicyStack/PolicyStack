package checks

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/fixtures"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/revision"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/sourceloc"
)

// LifecycleChangeCheck (POLICY055) compares each cluster a hub builds, as Argo CD renders it from
// the default branch, with the working tree, and warns on an edit that abandons, duplicates or
// destroys what the hub built: a fleet file deleted or its hub removed, a hub changed, the engine's root
// object renamed (engine, HostedCluster namespace, or a metadata override), state: absent, and a
// NodePool dropped or removed. Each side reads its layers at
// the commit its revision resolves to, as Argo CD does. Fields are set by run.buildRegistry.
type LifecycleChangeCheck struct {
	// Root, Branch, DefaultBranch and Fleet are as in PromotionCheck. Lifecycle and Values are the
	// lifecycle chart and the values directory.
	Root, Branch, DefaultBranch, Fleet, Lifecycle, Values string
}

func (LifecycleChangeCheck) ID() string   { return "POLICY055" }
func (LifecycleChangeCheck) Phase() Phase { return PhaseRepo }

// built is what lifecycle manages for one cluster on one side of the comparison.
type built struct {
	file       string // fleet file as the working tree names it
	data       []byte
	cl         *fixtures.Cluster
	keys       map[string]setting // rootKeys, by path under install
	pools      map[string]setting
	removed    map[string]bool // pools with remove: true
	poolsOrder []string
	canRemove  bool // the revision's lifecycle/ reads nodePools.<pool>.remove
}

// rootKeys are the install keys that name the engine's root object, the engine first. Changing one
// leaves the object the hub built and makes it build or look for another.
var rootKeys = []string{"engine", "namespace", "hostedCluster.metadata.name", "hostedCluster.metadata.namespace",
	"hive.clusterDeployment.metadata.name", "hive.clusterDeployment.metadata.namespace"}

// setting is a value and the file and line that set it last.
type setting struct {
	value, file string
	line        int
}

func (c *LifecycleChangeCheck) Run(_ Context) []Finding {
	ctx := context.Background()
	head, err := revision.Resolve(ctx, c.Root, "HEAD", "", "HEAD")
	if err != nil {
		return nil // not a repository, which POLICY052 reports
	}
	base := revision.Base(ctx, c.Root, cmp.Or(c.DefaultBranch, c.Branch))
	fleet, err := c.rel(c.Fleet)
	if err != nil {
		return nil
	}
	names, err := revision.List(ctx, c.Root, base, fleet)
	if err != nil {
		return nil
	}
	// The working tree, read as Argo CD reads the repository: nothing outside it.
	tree, err := os.OpenRoot(c.Root)
	if err != nil {
		return nil
	}
	defer func() { _ = tree.Close() }()
	var out []Finding
	for _, name := range names {
		if path.Ext(name) != ".yaml" {
			continue
		}
		file := filepath.Join(c.Fleet, name)
		data, err := revision.Show(ctx, c.Root, base, path.Join(fleet, name))
		if err != nil {
			continue
		}
		// A revision naming the PR's branch renders that branch's tip today, not the default branch's
		// fork point.
		at := base
		if rev := fixtures.Parse(data).Revision; c.Branch != "" && rev == c.Branch {
			at = revision.Base(ctx, c.Root, c.Branch)
		}
		was := c.load(ctx, file, data, at, func(p string) ([]byte, error) { return revision.Show(ctx, c.Root, at, p) })
		if was.cl.Hub == "" {
			continue // the hub builds nothing
		}
		out = append(out, c.compare(ctx, was, head, tree)...)
	}
	return out
}

// compare reports what changes for the cluster built as was once the working tree merges.
func (c *LifecycleChangeCheck) compare(ctx context.Context, was *built, head string, tree *os.Root) []Finding {
	name, hub := was.cl.Name, was.cl.Hub
	warn := func(file string, line int, format string, args ...any) Finding {
		return Finding{RuleID: c.ID(), Severity: SevWarning, Element: "lifecycle", Cluster: name, File: file, Line: line,
			Message: fmt.Sprintf(format, args...)}
	}
	data, err := os.ReadFile(was.file)
	if was.cl.State == "absent" {
		// Being destroyed: deleting the file or its keys is the last step of a destroy, so only an
		// install the absent Policy can no longer find the cluster with is reported.
		if err != nil {
			return nil
		}
		now := c.load(ctx, was.file, data, head, tree.ReadFile)
		if f, ok := moved(was, now); ok && now.cl.Hub == hub && now.cl.State == "absent" {
			return []Finding{warn(f.file, f.line, "the absent Policy looks for %s, but hub %s built %s: it no longer destroys cluster %s. Destroy with the install it was built with", root(now), hub, root(was), name)}
		}
		return nil
	}
	if err != nil {
		return []Finding{warn(was.file, 0, "deleting the fleet file abandons cluster %s: hub %s stops managing it, it keeps running, and its Day-2 Applications are deleted. To destroy it, set state: absent first and delete the file once absent-lifecycle-%s is Compliant", name, hub, name)}
	}
	now := c.load(ctx, was.file, data, head, tree.ReadFile)
	at := func(key ...string) int { return line(now.data, key...) }
	switch {
	case now.cl.Hub == "":
		return []Finding{warn(was.file, 0, "removing hub abandons cluster %s: hub %s stops managing it and it keeps running. To destroy it, set state: absent instead", name, hub)}
	case now.cl.Hub != hub:
		return []Finding{warn(was.file, at("hub"), "changing hub from %s to %s abandons cluster %s on %s, which keeps running it, and %s builds a second cluster named %s unless the root object was restored or migrated there with its lifecycle.policystk.io/hub annotation. Destroy it on %s first", hub, now.cl.Hub, name, hub, now.cl.Hub, name, hub)}
	}
	absent := now.cl.State == "absent"
	var out []Finding
	if absent {
		out = append(out, warn(was.file, at("state"), "state: absent destroys cluster %s: hub %s deletes its %s", name, hub, root(was)))
	}
	if f, ok := moved(was, now); ok {
		if absent {
			return append(out, warn(f.file, f.line, "the absent Policy looks for %s, but hub %s built %s: it detaches cluster %s and leaves it running. Destroy with the install it was built with", root(now), hub, root(was), name))
		}
		return append(out, warn(f.file, f.line, "hub %s built cluster %s as %s; it now builds %s next to it, or refuses while the old object stands. Destroy with the old install first, then change it", hub, name, root(was), root(now)))
	}
	if absent || was.keys == nil || now.keys["engine"].value != "hypershift" {
		return out
	}
	for _, pool := range was.poolsOrder {
		np := name + "-" + pool
		switch p, ok := now.pools[pool]; {
		case was.removed[pool]: // deleted already, or being deleted
			if ok && !now.removed[pool] {
				out = append(out, warn(p.file, p.line, "NodePool %s was removed with remove: true; without it hub %s creates it again, as the layer that sets the pool asks", np, hub))
			}
		case !ok:
			out = append(out, warn(was.file, 0, "NodePool %s is no longer in install.nodePools: hub %s stops managing it and its nodes keep running. To delete it, keep the entry and set remove: true", np, hub))
		case now.removed[pool] && !now.canRemove:
			out = append(out, warn(p.file, p.line, "revision %q predates nodePools.<pool>.remove: it keeps NodePool %s and passes remove into its spec. Move revision to a release that has it", now.cl.Revision, np))
		case now.removed[pool]:
			out = append(out, warn(p.file, p.line, "remove: true deletes NodePool %s and, except on platform None, its nodes", np))
		}
	}
	return out
}

// load reads the fleet file data, as of commit at, with the layers its revision resolves to there:
// through working when the revision follows the branch, or else at the commit it names. Without hub,
// or when the revision does not resolve (POLICY052), keys is nil: only hub and state compare.
func (c *LifecycleChangeCheck) load(ctx context.Context, file string, data []byte, at string, working func(string) ([]byte, error)) *built {
	cl := fixtures.Parse(data)
	cl.Name = strings.TrimSuffix(filepath.Base(file), ".yaml")
	if cl.Hub == "" {
		return &built{file: file, data: data, cl: cl}
	}
	commit, err := revision.Resolve(ctx, c.Root, cl.Revision, c.Branch, at)
	if err != nil {
		return &built{file: file, data: data, cl: cl}
	}
	// A revision naming the branch follows it, so it reads what the branch holds at at: the working
	// tree for HEAD. Any other revision reads its own commit, even one equal to at.
	read := working
	if cl.Revision != "HEAD" && cl.Revision != c.Branch {
		read = func(p string) ([]byte, error) { return revision.Show(ctx, c.Root, commit, p) }
	}
	lifecycle, err1 := c.rel(c.Lifecycle)
	values, err2 := c.rel(c.Values)
	if err1 != nil || err2 != nil {
		return &built{file: file, data: data, cl: cl}
	}
	b := &built{file: file, data: data, cl: cl, keys: map[string]setting{}, pools: map[string]setting{}, removed: map[string]bool{}}
	// The chart's defaults name no file: a finding on one points at the fleet file.
	if d, err := read(path.Join(lifecycle, "values.yaml")); err == nil {
		b.merge("", d, true)
	}
	if d, err := read(path.Join(lifecycle, "values.schema.json")); err == nil {
		var s any
		_ = json.Unmarshal(d, &s)
		for _, k := range []string{"properties", "install", "properties", "nodePools", "additionalProperties", "properties", "remove"} {
			m, _ := s.(map[string]any)
			s = m[k]
		}
		b.canRemove = s != nil
	}
	layers := []string{"values.yaml"}
	for _, f := range cl.ValueFiles {
		layers = append(layers, path.Join(values, f))
	}
	for _, f := range append(layers, path.Join(values, "clusters", cl.Name+".yaml")) {
		if d, err := read(f); err == nil {
			b.merge(filepath.Join(c.Root, f), d, true)
		}
	}
	b.merge(file, data, false) // the ApplicationSet's valuesObject ranks above every layer
	return b
}

// merge applies the install keys file sets over b, as Helm merges values files. In a values layer, a
// null install or nodePools drops the pools lower files set. The fleet file reaches Helm through the
// ApplicationSet's templatePatch, a strategic merge that strips nulls, so a null there changes nothing.
func (b *built) merge(file string, data []byte, layer bool) {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil {
		return
	}
	null := func(n *yaml.Node) bool { return n != nil && n.Tag == "!!null" }
	in := sourceloc.FindNode(&doc, "install")
	for _, k := range rootKeys {
		if n := sourceloc.FindNode(in, strings.Split(k, ".")...); n != nil && n.Kind == yaml.ScalarNode && !null(n) {
			b.keys[k] = setting{n.Value, file, n.Line}
		}
	}
	pools := sourceloc.FindNode(in, "nodePools")
	if layer && (null(in) || null(pools)) {
		b.pools, b.removed, b.poolsOrder = map[string]setting{}, map[string]bool{}, nil
	}
	if pools == nil || pools.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(pools.Content); i += 2 {
		k, v := pools.Content[i], pools.Content[i+1]
		if _, ok := b.pools[k.Value]; !ok {
			b.poolsOrder = append(b.poolsOrder, k.Value)
		}
		b.pools[k.Value] = setting{file: file, line: k.Line}
		if r := sourceloc.FindNode(v, "remove"); r != nil {
			var remove bool
			_ = r.Decode(&remove)
			b.removed[k.Value], b.pools[k.Value] = remove, setting{file: file, line: r.Line}
		}
	}
}

// root names the engine's root object, the one whose deletion destroys the cluster, as the
// engine's converter names it: hypershift and hive merge an override's metadata over the default.
func root(b *built) string {
	or := func(k, def string) string { return cmp.Or(b.keys[k].value, def) }
	switch engine := b.keys["engine"].value; engine {
	case "hypershift":
		return fmt.Sprintf("HostedCluster %s/%s", or("hostedCluster.metadata.namespace", or("namespace", "")), or("hostedCluster.metadata.name", b.cl.Name))
	case "hive":
		return fmt.Sprintf("ClusterDeployment %s/%s", or("hive.clusterDeployment.metadata.namespace", b.cl.Name), or("hive.clusterDeployment.metadata.name", b.cl.Name))
	case "siteconfig":
		return fmt.Sprintf("ClusterInstance %s/%s", b.cl.Name, b.cl.Name)
	default:
		return fmt.Sprintf("engine %q's %s", engine, b.cl.Name)
	}
}

// moved returns the setting that renames the root object between was and now, false when it stays or
// either side's install is unknown.
func moved(was, now *built) (setting, bool) {
	if was.keys == nil || now.keys == nil || root(was) == root(now) {
		return setting{}, false
	}
	i := slices.IndexFunc(rootKeys, func(k string) bool { return was.keys[k].value != now.keys[k].value })
	f := now.keys[rootKeys[i]]
	if f.file == "" {
		f = setting{file: was.file}
	}
	return f, true
}

// line is the line of the key at path in data, or 0.
func line(data []byte, path ...string) int {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil {
		return 0
	}
	return sourceloc.Find(&doc, path...).Line
}

// rel returns dir relative to Root, slash-separated, as git names paths.
func (c *LifecycleChangeCheck) rel(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	root, err := filepath.Abs(c.Root)
	if err != nil {
		return "", err
	}
	r, err := filepath.Rel(root, abs)
	if err != nil || r == ".." || strings.HasPrefix(r, "../") {
		return "", fmt.Errorf("%s is outside %s", dir, c.Root)
	}
	return filepath.ToSlash(r), nil
}
