package checks

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/chart"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/sourceloc"
)

// MaxPolicyNameLen is the k8s DNS-1123 label limit applied to
// `<policyNamespace>.<policy-name>`. ACM rejects anything longer.
const MaxPolicyNameLen = 63

// NameLengthCheck (POLICY001) enforces the 63-char limit on every name policy-library rendered,
// layer overrides included:
//
//	Policy, PolicySet   <ns>.<name>-<release>, the name ACM replicates it under
//	policy-templates    metadata.name, <parent>-<sub>
//
// ACM enforces the DNS-1123 label limit on the replicated name on each managed cluster, and on the
// templates it creates there.
type NameLengthCheck struct{}

func (NameLengthCheck) ID() string   { return "POLICY001" }
func (NameLengthCheck) Phase() Phase { return PhaseCluster }

func (c *NameLengthCheck) Run(ctx Context) []Finding {
	if len(ctx.Rendered) == 0 || ctx.Element == nil || ctx.Cluster == nil {
		return nil
	}
	pols, bad := policies(ctx, c.ID())
	if bad != nil {
		return bad
	}
	var out []Finding
	// check reports name, which kind/obj is created under, over the limit.
	check := func(kind, obj, label, name string) {
		if len(name) <= MaxPolicyNameLen {
			return
		}
		where, file, loc := origin(ctx, kind, obj, "name")
		out = append(out, Finding{
			RuleID: c.ID(), Severity: SevError,
			Element: ctx.Element.ChartName, Cluster: ctx.Cluster.ClusterName,
			Message: fmt.Sprintf("%s: %s %s %q is %d chars > %d", where, kind, label, name, len(name), MaxPolicyNameLen),
			File:    file, Line: loc.Line, Col: loc.Col,
		})
	}
	for _, p := range pols {
		check(p.Kind, p.Metadata.Name, "replicated name", p.Metadata.Namespace+"."+p.Metadata.Name)
		for _, t := range p.Spec.PolicyTemplates {
			od := t.ObjectDefinition
			check(od.Kind, od.Metadata.Name, "metadata.name", od.Metadata.Name)
		}
	}
	return out
}

// DuplicateNameCheck (POLICY002) reports names that render twice on one cluster, from every
// element's values.yaml and converters/, disabled entries included, since a values layer may turn
// them on:
//
//   - a policy-template name twice in one component, such as template b-c of policy a and template c
//     of policy a-b;
//   - a policy-template name in two charts. A sub-policy name is <policy>-<template>, with no element
//     or cluster in it, and ACM requires it unique across every Policy on a cluster: it rejects the
//     second with "Template name must be unique" and the whole Policy stops processing;
//   - a Policy name in two charts: policy x-a of element b and policy x of element a-b both render
//     x-a-b-<cluster>, which POLICY091 doesn't catch.
//
// The lifecycle chart's engines count as one chart, never compared with each other. A Policy name
// shared with a lifecycle engine is a warning: lifecycle renders one engine per fleet file.
type DuplicateNameCheck struct{}

func (DuplicateNameCheck) ID() string   { return "POLICY002" }
func (DuplicateNameCheck) Phase() Phase { return PhaseRepo }

// owner is a values entry that renders a name.
type owner struct {
	el    *chart.Element
	where string   // policies.<p>, policies.<p>.templates.<t> or operatorPolicies.<key>
	path  []string // under stack.<key>
}

func (c *DuplicateNameCheck) Run(ctx Context) []Finding {
	var out []Finding
	templates, policies := map[string][]owner{}, map[string][]owner{}
	for _, el := range ctx.AllElements {
		if el.Values == nil || el.Values.Component == nil {
			continue
		}
		seen := map[string]string{}
		for _, s := range el.Values.Component.SubPolicies() {
			templates[s.Name] = append(templates[s.Name], owner{el, s.Where(), s.Path})
			prior, ok := seen[s.Name]
			if !ok {
				seen[s.Name] = s.Where()
				continue
			}
			file, loc := el.ValuesFile, sourceloc.Find(el.ValuesDoc, append([]string{"stack", el.StackKey}, s.Path...)...)
			if loc.Line == 0 && len(s.Files) > 0 { // discovered from converters/, absent from values.yaml
				file, loc = filepath.Join(el.ConvertersDir, s.Files[0]+".yaml"), sourceloc.Loc{Line: 1}
			}
			out = append(out, Finding{
				RuleID: c.ID(), Severity: SevError, Element: el.ChartName,
				Message: fmt.Sprintf("rendered name %q from %s collides with prior %s in same element", s.Name, s.Where(), prior),
				File:    file, Line: loc.Line, Col: loc.Col,
			})
		}
		for name, p := range el.Values.Component.Policies.Sorted() {
			key := name + "-" + el.ChartName
			policies[key] = append(policies[key], owner{el, "policies." + name, p.Path})
		}
	}
	out = append(out, c.acrossCharts(templates, func(o owner, name string, others []string) (Severity, string) {
		return SevError, fmt.Sprintf(
			"%s renders policy-template %q, which %v also render. ACM requires template names to be unique across every Policy on a cluster - give the template an element-specific name",
			o.where, name, others)
	})...)
	out = append(out, c.acrossCharts(policies, func(o owner, name string, others []string) (Severity, string) {
		sev := SevError
		if slices.ContainsFunc(policies[name], func(x owner) bool { return x.el.Engines != nil }) {
			sev = SevWarning
		}
		return sev, fmt.Sprintf("%s renders Policy %q, which %v also render - rename one policy", o.where, name+"-<cluster>", others)
	})...)
	return out
}

// acrossCharts returns a finding at each owner of a name that more than one chart renders, in name
// order. msg gives its severity and message.
func (c *DuplicateNameCheck) acrossCharts(owners map[string][]owner, msg func(o owner, name string, others []string) (Severity, string)) []Finding {
	var out []Finding
	for _, name := range slices.Sorted(maps.Keys(owners)) {
		charts := map[string]bool{}
		for _, o := range owners[name] {
			charts[o.el.ChartName] = true
		}
		if len(charts) < 2 {
			continue
		}
		for _, o := range owners[name] {
			others := slices.Sorted(maps.Keys(charts))
			sev, m := msg(o, name, slices.DeleteFunc(others, func(ch string) bool { return ch == o.el.ChartName }))
			loc := sourceloc.Find(o.el.ValuesDoc, append([]string{"stack", o.el.StackKey}, o.path...)...)
			out = append(out, Finding{
				RuleID: c.ID(), Severity: sev, Element: o.el.ChartName, Message: m,
				File: o.el.ValuesFile, Line: loc.Line, Col: loc.Col,
			})
		}
	}
	return out
}
