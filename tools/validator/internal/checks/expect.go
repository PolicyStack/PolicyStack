package checks

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"regexp"
	"slices"

	"gopkg.in/yaml.v3"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/acmtemplates"
)

// TestCase is one case of an element's tests.yaml (docs/develop/elements.md#tests): the element
// alone, turned on, rendered over Values on a cluster holding Cluster. Compare checks the objects
// the render applies against Expected and Absent.
type TestCase struct {
	Name, File       string
	Line             int
	Values           map[string]any
	Cluster          []any
	Expected, Absent []expectEntry
}

// expectEntry is one expected or absent entry, with its line, or an applied object. template is a
// ConfigurationPolicy name.
type expectEntry struct {
	line           int
	template       string
	complianceType string
	object         map[string]any
}

// caseName is a DNS label: a case name is printed as <element>/<name> and passed as --case.
var caseName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

// LoadTestCases reads tests.yaml at path: one YAML list of cases. Anchors and aliases are resolved
// first, then each case decodes as Helm decodes values (sigs.k8s.io/yaml), so 2026-01-01 stays a
// string and the values reach Helm unchanged.
func LoadTestCases(path string) ([]TestCase, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc, next yaml.Node
	if err := dec.Decode(&doc); err != nil && err != io.EOF {
		return nil, err
	}
	if err := dec.Decode(&next); err != io.EOF {
		return nil, errors.New("want one YAML document")
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.SequenceNode {
		return nil, errors.New("want a YAML list of cases")
	}
	var out []TestCase
	for _, n := range expand(doc.Content[0]).Content {
		text, err := yaml.Marshal(n)
		if err != nil {
			return nil, err
		}
		var c struct {
			Name     string            `json:"name"`
			Values   map[string]any    `json:"values"`
			Cluster  []any             `json:"cluster"`
			Expected []json.RawMessage `json:"expected"`
			Absent   []json.RawMessage `json:"absent"`
		}
		// Strict, so a misspelt key such as expect is an error, not a dropped list.
		if err := sigsyaml.UnmarshalStrict(text, &c); err != nil {
			return nil, fmt.Errorf("line %d: %w", n.Line, err)
		}
		switch {
		case !caseName.MatchString(c.Name):
			return nil, fmt.Errorf("line %d: name %q: want lowercase letters, digits and -", n.Line, c.Name)
		case slices.ContainsFunc(out, func(o TestCase) bool { return o.Name == c.Name }):
			return nil, fmt.Errorf("line %d: case %s twice", n.Line, c.Name)
		}
		tc := TestCase{Name: c.Name, File: path, Line: n.Line, Values: c.Values, Cluster: c.Cluster}
		if tc.Expected, err = readEntries(c.Expected, value(n, "expected"), n.Line, true); err == nil {
			tc.Absent, err = readEntries(c.Absent, value(n, "absent"), n.Line, false)
		}
		if err != nil {
			return nil, err
		}
		out = append(out, tc)
	}
	return out, nil
}

// expand returns a copy of n with every alias replaced by a copy of its anchor's node, at the
// alias's line, and no anchors, so it marshals to plain YAML.
func expand(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		c := expand(n.Alias)
		c.Line = n.Line
		return c
	}
	c := *n
	c.Anchor, c.Content = "", make([]*yaml.Node, len(n.Content))
	for i, m := range n.Content {
		c.Content[i] = expand(m)
	}
	return &c
}

// value returns the node of key in mapping n, or nil.
func value(n *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}

// readEntries decodes expected (or absent) entries, each {template, complianceType,
// objectDefinition}, at the lines of list's items. An absent entry has no complianceType: any
// complianceType fails it. A list merged in with << has no node in the case: its entries take the
// case's line.
func readEntries(raw []json.RawMessage, list *yaml.Node, caseLine int, expected bool) ([]expectEntry, error) {
	var out []expectEntry
	for i, r := range raw {
		line := caseLine
		if list != nil && i < len(list.Content) {
			line = list.Content[i].Line
		}
		var e struct {
			Template         string         `json:"template"`
			ComplianceType   string         `json:"complianceType"`
			ObjectDefinition map[string]any `json:"objectDefinition"`
		}
		// Strict, so a misspelt key such as templte is an error, not a dropped filter.
		dec := json.NewDecoder(bytes.NewReader(r))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&e); err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		switch o := e.ObjectDefinition; {
		case o["apiVersion"] == nil || o["kind"] == nil || name(o) == "":
			return nil, fmt.Errorf("line %d: an entry without objectDefinition apiVersion, kind or metadata.name", line)
		case !expected && e.ComplianceType != "":
			return nil, fmt.Errorf("line %d: an absent entry with a complianceType: absent fails on any", line)
		}
		out = append(out, expectEntry{line: line, template: e.Template, complianceType: cmp.Or(e.ComplianceType, "musthave"), object: e.ObjectDefinition})
	}
	return out, nil
}

// Compare checks tc against the objects ctx's render applies (Context.Evaluation). Each expected
// entry must match an applied object of the same complianceType, apiVersion, kind, name and
// namespace, its fields a subset of the object's. No absent entry's object may be applied. An
// entry's template limits it to the objects of the ConfigurationPolicy of that name. A render that
// failed has no Evaluation and is RENDER000's to report.
func (tc *TestCase) Compare(ctx Context) []Finding {
	finding := func(line int, format string, args ...any) Finding {
		return Finding{RuleID: "TEST", Severity: SevError, Element: ctx.Element.ChartName,
			Message: fmt.Sprintf(format, args...), File: tc.File, Line: line}
	}
	switch ev := ctx.Evaluation; {
	case len(tc.Expected)+len(tc.Absent) == 0:
		return []Finding{finding(tc.Line, "a case without expected or absent")}
	case ev == nil:
		return nil
	case ev.Err != nil:
		return []Finding{finding(tc.Line, "%v", ev.Err)}
	}
	// A misspelt template would otherwise let an absent entry pass whatever the render holds.
	templates, err := acmtemplates.ConfigPolicies(ctx.Rendered)
	if err != nil {
		return []Finding{finding(tc.Line, "%v", err)}
	}
	var out []Finding
	for _, e := range slices.Concat(tc.Expected, tc.Absent) {
		if e.template != "" && !slices.Contains(templates, e.template) {
			out = append(out, finding(e.line, "no template %s in the render", e.template))
		}
	}
	if out != nil {
		return out
	}

	var applied []expectEntry
	for _, o := range ctx.Evaluation.Objects {
		var obj map[string]any
		if o.Missing || o.Skipped || json.Unmarshal(o.Definition, &obj) != nil {
			continue
		}
		applied = append(applied, expectEntry{template: o.ConfigPolicy, complianceType: o.ComplianceType, object: obj})
	}
	for _, e := range tc.Expected {
		var diff, other string
		found := false
		for _, a := range applied {
			if !sameObject(e, a) {
				continue
			}
			if a.complianceType != e.complianceType {
				other = a.complianceType
				continue
			}
			if diff = subset(e.object, a.object, ""); diff == "" {
				found = true
				break
			}
		}
		switch {
		case found:
		case diff != "":
			out = append(out, finding(e.line, "%s (%s): %s", identity(e), e.complianceType, diff))
		case other != "":
			out = append(out, finding(e.line, "%s: applied as %s, want %s", identity(e), other, e.complianceType))
		default:
			out = append(out, finding(e.line, "%s (%s): not applied", identity(e), e.complianceType))
		}
	}
	for _, e := range tc.Absent {
		for _, a := range applied {
			if sameObject(e, a) {
				out = append(out, finding(e.line, "%s: applied as %s, want absent", identity(e), a.complianceType))
				break
			}
		}
	}
	return out
}

// sameObject reports whether got is want's object: same apiVersion, kind and name, and namespace and
// template when want sets them.
func sameObject(want, got expectEntry) bool {
	w, g := want.object, got.object
	ns := namespace(w)
	return w["apiVersion"] == g["apiVersion"] && w["kind"] == g["kind"] && name(w) == name(g) &&
		(ns == "" || ns == namespace(g)) && (want.template == "" || want.template == got.template)
}

func name(o map[string]any) string {
	m, _ := o["metadata"].(map[string]any)
	s, _ := m["name"].(string)
	return s
}

func namespace(o map[string]any) string {
	m, _ := o["metadata"].(map[string]any)
	s, _ := m["namespace"].(string)
	return s
}

func identity(e expectEntry) string {
	id := name(e.object)
	if ns := namespace(e.object); ns != "" {
		id = ns + "/" + id
	}
	id = fmt.Sprintf("%v %s", e.object["kind"], id)
	if e.template != "" {
		id += " in " + e.template
	}
	return id
}

// subset returns where got lacks want, "" when it doesn't: maps by key, lists by an item of got
// matching each item of want in any order, other values equal and of the same type.
func subset(want, got any, path string) string {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: got %s, want a map", cmp.Or(path, "."), show(got))
		}
		for _, k := range slices.Sorted(maps.Keys(w)) {
			gv, ok := g[k]
			if !ok {
				return fmt.Sprintf("%s.%s: missing", path, k)
			}
			if d := subset(w[k], gv, path+"."+k); d != "" {
				return d
			}
		}
	case []any:
		g, ok := got.([]any)
		if !ok {
			return fmt.Sprintf("%s: got %s, want a list", path, show(got))
		}
		for i, wi := range w {
			if !slices.ContainsFunc(g, func(gi any) bool { return subset(wi, gi, "") == "" }) {
				return fmt.Sprintf("%s[%d]: no item matches %s", path, i, show(wi))
			}
		}
	default:
		if !reflect.DeepEqual(want, got) {
			return fmt.Sprintf("%s: got %s, want %s", path, show(got), show(want))
		}
	}
	return ""
}

func show(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
