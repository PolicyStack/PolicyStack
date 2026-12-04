package checks

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"gopkg.in/yaml.v3"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/acmtemplates"
)

// ExpectCheck (POLICY084) compares an element test case (docs/develop/elements.md#tests) with the
// objects its render applies (Context.Evaluation). Each expected.yaml entry must match an applied
// object of the same complianceType, apiVersion, kind, name and namespace, its fields a subset of
// the object's. No object in absent.yaml may be applied. An entry's optional template limits it to
// the objects of the ConfigurationPolicy of that name. Case is the case directory, from --expect.
type ExpectCheck struct {
	Case string
}

func (ExpectCheck) ID() string   { return "POLICY084" }
func (ExpectCheck) Phase() Phase { return PhaseCluster }

// expectEntry is one list item of expected.yaml or absent.yaml, with its line, or an applied object.
// template is a ConfigurationPolicy name.
type expectEntry struct {
	line           int
	template       string
	complianceType string
	object         map[string]any
}

func (c *ExpectCheck) Run(ctx Context) []Finding {
	if c.Case == "" || ctx.Element == nil {
		return nil
	}
	finding := func(file string, line int, format string, args ...any) Finding {
		return Finding{RuleID: c.ID(), Severity: SevWarning, Element: ctx.Element.ChartName,
			Message: fmt.Sprintf(format, args...), File: file, Line: line}
	}
	expectedFile, absentFile := filepath.Join(c.Case, "expected.yaml"), filepath.Join(c.Case, "absent.yaml")
	expected, err := readEntries(expectedFile, true)
	if err != nil {
		return []Finding{finding(expectedFile, 0, "%v", err)}
	}
	absent, err := readEntries(absentFile, false)
	if err != nil {
		return []Finding{finding(absentFile, 0, "%v", err)}
	}
	switch ev := ctx.Evaluation; {
	case len(expected)+len(absent) == 0:
		return []Finding{finding(c.Case, 0, "test case without expected.yaml or absent.yaml")}
	case ev == nil:
		return []Finding{finding(c.Case, 0, "test case did not render")}
	case ev.Err != nil:
		return []Finding{finding(c.Case, 0, "test case: %v", ev.Err)}
	}
	// A misspelt template would otherwise let an absent.yaml entry pass whatever the render holds.
	templates, err := acmtemplates.ConfigPolicies(ctx.Rendered)
	if err != nil {
		return []Finding{finding(c.Case, 0, "test case: %v", err)}
	}
	var out []Finding
	for file, entries := range map[string][]expectEntry{expectedFile: expected, absentFile: absent} {
		for _, e := range entries {
			if e.template != "" && !slices.Contains(templates, e.template) {
				out = append(out, finding(file, e.line, "no template %s in the render", e.template))
			}
		}
	}
	if out != nil {
		slices.SortFunc(out, func(a, b Finding) int { return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line)) })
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
	for _, e := range expected {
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
			out = append(out, finding(expectedFile, e.line, "%s (%s): %s", identity(e), e.complianceType, diff))
		case other != "":
			out = append(out, finding(expectedFile, e.line, "%s: applied as %s, want %s", identity(e), other, e.complianceType))
		default:
			out = append(out, finding(expectedFile, e.line, "%s (%s): not applied", identity(e), e.complianceType))
		}
	}
	for _, e := range absent {
		for _, a := range applied {
			if sameObject(e, a) {
				out = append(out, finding(absentFile, e.line, "%s: applied as %s, want absent", identity(e), a.complianceType))
				break
			}
		}
	}
	return out
}

// readEntries reads a YAML list: of {template, complianceType, objectDefinition} when templates, else
// of objects, each with an optional template. A missing file holds none.
func readEntries(path string, templates bool) ([]expectEntry, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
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
		return nil, errors.New("want a YAML list")
	}
	var out []expectEntry
	for _, n := range doc.Content[0].Content {
		// Through sigs.k8s.io/yaml, so values decode as the rendered objects do: 2026-01-01 stays a
		// string.
		text, err := yaml.Marshal(n)
		if err != nil {
			return nil, err
		}
		raw, err := sigsyaml.YAMLToJSON(text)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n.Line, err)
		}
		e := expectEntry{line: n.Line}
		if templates {
			var t struct {
				Template         string         `json:"template"`
				ComplianceType   string         `json:"complianceType"`
				ObjectDefinition map[string]any `json:"objectDefinition"`
			}
			// Strict, so a misspelt key such as templte is an error, not a dropped filter.
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&t); err != nil {
				return nil, fmt.Errorf("line %d: %w", n.Line, err)
			}
			e.template, e.complianceType, e.object = t.Template, cmp.Or(t.ComplianceType, "musthave"), t.ObjectDefinition
		} else {
			// An absent.yaml entry is the object itself, a string template beside its fields. Any
			// other template is the object's own field, as in a PodTemplate.
			if err := json.Unmarshal(raw, &e.object); err != nil {
				return nil, fmt.Errorf("line %d: %w", n.Line, err)
			}
			if s, ok := e.object["template"].(string); ok {
				e.template = s
				delete(e.object, "template")
			}
		}
		if e.object["apiVersion"] == nil || e.object["kind"] == nil || name(e.object) == "" {
			return nil, fmt.Errorf("line %d: an entry without apiVersion, kind or metadata.name", n.Line)
		}
		out = append(out, e)
	}
	return out, nil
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
