package checks

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// csvName matches a DNS-1123 subdomain, the format of a ClusterServiceVersion name.
var csvName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

// CSVNameCheck (POLICY030) reports a rendered OperatorPolicy versions entry or
// subscription.startingCSV that is not a valid CSV name, at the values file that set it: the
// element's values.yaml or a values layer. The chart's schema and POLICY080 cover the other fields.
type CSVNameCheck struct{}

func (CSVNameCheck) ID() string   { return "POLICY030" }
func (CSVNameCheck) Phase() Phase { return PhaseCluster }

func (c *CSVNameCheck) Run(ctx Context) []Finding {
	if len(ctx.Rendered) == 0 || ctx.Element == nil || ctx.Cluster == nil {
		return nil
	}
	pols, bad := policies(ctx, c.ID())
	if bad != nil {
		return bad
	}
	var out []Finding
	for _, p := range pols {
		for _, t := range p.Spec.PolicyTemplates {
			od := t.ObjectDefinition
			if od.Kind != "OperatorPolicy" {
				continue
			}
			csv := func(v, label string, field ...string) {
				if v == "" || len(v) <= 253 && csvName.MatchString(v) {
					return
				}
				where, file, loc := origin(ctx, od.Kind, od.Metadata.Name, field...)
				out = append(out, Finding{RuleID: c.ID(), Severity: SevError, Element: ctx.Element.ChartName,
					Message: fmt.Sprintf("%s: %s %q is not a valid CSV name (DNS-1123 subdomain)", where, label, v),
					File:    file, Line: loc.Line, Col: loc.Col})
			}
			// versions entries may be comma-separated (ACM 2.14+) or templated (2.13+); startingCSV is
			// one name. Helm renders startingCSV unquoted, so a name YAML reads as a number is skipped.
			for i, e := range od.Spec.Versions {
				if s, _ := e.(string); !strings.Contains(s, "{{") {
					for v := range strings.SplitSeq(s, ",") {
						csv(strings.TrimSpace(v), "versions["+strconv.Itoa(i)+"]", "versions", strconv.Itoa(i))
					}
				}
			}
			if s, _ := od.Spec.Subscription.StartingCSV.(string); !strings.Contains(s, "{{") {
				csv(s, "subscription.startingCSV", "subscription", "startingCSV")
			}
		}
	}
	return out
}
