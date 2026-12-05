package checks

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/fixtures"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/revision"
)

// FleetPinCheck (POLICY052) resolves each fleet file's revision in git as Argo CD does and checks
// that the commit has what the file uses. Argo CD skips a valueFiles entry missing at the revision,
// so the cluster silently loses it. It also resolves each hub file's installRevision, which must
// have the install pointer.
//
// In a copier copy (a root .copier-answers.yml), it checks the framework release each revision
// records against the install chart that renders it. Each hub runs install/ at its hub file's
// installRevision, or HEAD when that is unset. A revision must be on a framework release no newer
// than that install and no more than one major older. A hub file renders on its own hub, a fleet
// file with hub on that hub, and an import-only file on any hub: the validator cannot tell which
// hub imports it, so it fails only when no hub's install can render it. A revision without the
// answers file predates the copy and is not checked. Root and Branch are set by run.buildRegistry.
type FleetPinCheck struct {
	// Root is the repository. Branch is the branch HEAD lands on, a PR's base branch: a revision
	// naming it resolves to HEAD, the merge commit, which is what it resolves to once merged.
	Root, Branch string
}

func (FleetPinCheck) ID() string   { return "POLICY052" }
func (FleetPinCheck) Phase() Phase { return PhaseRepo }

// upgradeHelpers are what a fleet file that sets version or channel needs, one of them: an upgrade
// element under its current or former name.
var upgradeHelpers = []string{"stack/upgrade/templates/_helpers.tpl", "stack/openshift-upgrade/templates/_helpers.tpl"}

// pointerFile is the install pointer, which reads installRevision.
const pointerFile = "install/templates/install.yaml"

// install is the install chart a hub runs: install/ at rev, the hub file's installRevision, empty
// for HEAD. hub is empty for HEAD in a fleet without hub files. v is its framework release, nil when
// unknown: not a copier copy, no answers file at rev, or a rev that does not resolve.
type install struct {
	hub, rev, tag string
	v             *semver.Version
}

func (i install) String() string {
	switch {
	case i.hub == "":
		return i.tag + ", the install chart at HEAD"
	case i.rev == "":
		return fmt.Sprintf("%s, the install chart hub %s runs (HEAD)", i.tag, i.hub)
	}
	return fmt.Sprintf("%s, the install chart hub %s runs (installRevision %q)", i.tag, i.hub, i.rev)
}

// skew describes how framework release v, tagged tag, falls outside what i renders: a release no
// newer than i, on its major or the one before. Empty when it is inside, or i's release is unknown.
func (i install) skew(tag string, v *semver.Version) string {
	switch {
	case i.v == nil:
		return ""
	case v.GreaterThan(i.v):
		fix := "merge the framework update first"
		if i.rev != "" {
			fix = "move hub " + i.hub + "'s installRevision forward first"
		}
		return fmt.Sprintf("is framework %s, newer than %s, which cannot render it: %s", tag, i, fix)
	case v.Major()+1 < i.v.Major():
		return fmt.Sprintf("is framework %s, more than one major behind %s: hubs render this major and the one before only. "+
			"Move the revision forward", tag, i)
	}
	return ""
}

func (c *FleetPinCheck) Run(ctx Context) []Finding {
	bg := context.Background()
	var out []Finding
	report := func(file, cluster string, sev Severity, msg string) {
		out = append(out, Finding{RuleID: c.ID(), Severity: sev, Cluster: cluster, Message: msg, File: file})
	}
	// Not a copier copy, or its framework release is unreadable, which POLICY061 reports: no skew check.
	data, _ := os.ReadFile(filepath.Join(c.Root, answersFile))
	headTag, headV, copied := frameworkRelease(data)
	head := install{tag: headTag, v: headV}
	hubs := c.installs(bg, ctx.Clusters, head, copied, report)
	for _, cl := range ctx.Clusters {
		if cl.Revision == "" {
			continue // POLICY050
		}
		at, err := revision.Resolve(bg, c.Root, cl.Revision, c.Branch, "HEAD")
		if err != nil {
			report(cl.SourceFile, cl.Name, SevError, err.Error()+" of this repository")
			continue
		}
		has := func(paths ...string) bool {
			return slices.ContainsFunc(paths, func(p string) bool { return revision.Has(bg, c.Root, at, p) })
		}
		var needs, skipped []string
		if !has("stack") {
			needs = append(needs, "stack/")
		}
		if cl.Hub != "" && !has("lifecycle/converters/_hypershift", "lifecycle/converters/hypershift") {
			needs = append(needs, "lifecycle/converters/_hypershift/, which hub needs")
		}
		if (cl.Version != "" || cl.Channel != "") && !has(upgradeHelpers...) {
			needs = append(needs, "an upgrade element reading version and channel")
		}
		for _, f := range cl.ValueFiles {
			if !has("values/" + f) {
				skipped = append(skipped, "values/"+f)
			}
		}
		if copied {
			if msg := c.skew(bg, at, rendering(cl, hubs, head)); msg != "" {
				report(cl.SourceFile, cl.Name, SevError, fmt.Sprintf("revision %q %s", cl.Revision, msg))
			}
		}
		if len(needs) > 0 {
			report(cl.SourceFile, cl.Name, SevError, fmt.Sprintf("revision %q has no %s", cl.Revision, strings.Join(needs, "; ")))
		}
		if len(skipped) > 0 {
			report(cl.SourceFile, cl.Name, SevError, fmt.Sprintf("revision %q has no %s, which Argo CD skips", cl.Revision, strings.Join(skipped, ", ")))
		}
	}
	// A cluster file is read by fleet file name, so a misnamed one is skipped. Only a warning: a
	// tag-pinned cluster's file is committed before its fleet file
	// (docs/start/first-cluster.md#onboard-the-cluster).
	if len(ctx.Clusters) == 0 {
		return out
	}
	files, _ := filepath.Glob(filepath.Join(c.Root, "values", "clusters", "*.yaml"))
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		if !slices.ContainsFunc(ctx.Clusters, func(cl *fixtures.Cluster) bool { return cl.Name == name }) {
			report(f, "", SevWarning, "no fleet file reads this cluster file: fleet/"+name+".yaml or fleet/hubs/"+name+".yaml")
		}
	}
	return out
}

// installs returns the install chart each hub file's hub runs, by hub name, and reports an
// installRevision that does not resolve or has no pointer. The framework release is read only when
// copied.
func (c *FleetPinCheck) installs(ctx context.Context, clusters []*fixtures.Cluster, head install, copied bool,
	report func(file, cluster string, sev Severity, msg string),
) map[string]install {
	hubs := map[string]install{}
	for _, cl := range clusters {
		if !cl.IsHub {
			continue
		}
		i := head
		i.hub = cl.Name
		if cl.InstallRevision != "" {
			i = install{hub: cl.Name, rev: cl.InstallRevision}
			at, err := revision.Resolve(ctx, c.Root, cl.InstallRevision, c.Branch, "HEAD")
			switch {
			case err != nil:
				report(cl.SourceFile, cl.Name, SevError, fmt.Sprintf("installRevision %q is not a tag, branch or commit SHA of this repository", cl.InstallRevision))
			case !revision.Has(ctx, c.Root, at, pointerFile):
				report(cl.SourceFile, cl.Name, SevError, fmt.Sprintf("installRevision %q has no %s: it predates ApplicationSet policystack-install, "+
					"so the hub would sync an install/ without that ApplicationSet or the RBAC it needs. Pin framework 2.0.0 or later", cl.InstallRevision, pointerFile))
			case copied:
				if data, err := revision.Show(ctx, c.Root, at, answersFile); err == nil {
					i.tag, i.v, _ = frameworkRelease(data)
				}
			}
		}
		hubs[cl.Name] = i
	}
	return hubs
}

// rendering returns the install charts that can render cl: its own hub's for a hub file, its hub's
// for a file with hub, otherwise every hub's, newest first. Without hub files, that is HEAD's.
// Known gap: a Global Hub default-mode managed hub's files render on its parent hub
// (docs/guides/global-hub.md), and are checked against the managed hub's own install.
func rendering(cl *fixtures.Cluster, hubs map[string]install, head install) []install {
	if i, ok := hubs[cl.Name]; ok && cl.IsHub {
		return []install{i}
	}
	if i, ok := hubs[cl.Hub]; ok {
		return []install{i}
	}
	if len(hubs) == 0 {
		return []install{head}
	}
	all := slices.Collect(maps.Values(hubs))
	slices.SortFunc(all, func(a, b install) int {
		switch {
		case a.v == nil && b.v == nil:
		case a.v == nil:
			return 1
		case b.v == nil:
			return -1
		default:
			if n := b.v.Compare(a.v); n != 0 {
				return n
			}
		}
		return cmp.Compare(a.hub, b.hub)
	})
	return all
}

// skew describes how the framework release at commit falls outside what every install chart in runs
// renders, in runs[0]'s words. Empty when one of them renders it, or when commit has no answers file.
func (c *FleetPinCheck) skew(ctx context.Context, commit string, runs []install) string {
	data, err := revision.Show(ctx, c.Root, commit, answersFile)
	if err != nil {
		return ""
	}
	tag, v, ok := frameworkRelease(data)
	if !ok {
		return fmt.Sprintf("has no framework release tag in /%s (_commit %q)", answersFile, tag)
	}
	msg := runs[0].skew(tag, v)
	if msg == "" || slices.ContainsFunc(runs[1:], func(i install) bool { return i.skew(tag, v) == "" }) {
		return ""
	}
	return msg
}
