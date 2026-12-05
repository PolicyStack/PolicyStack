package checks

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/chart"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/sourceloc"
)

var (
	// csvName matches a DNS-1123 subdomain, the format of a ClusterServiceVersion name.
	csvName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)

	allowedSeverity   = []string{"low", "medium", "high", "critical"}
	allowedCompliance = []string{"musthave", "mustnothave", "mustonlyhave"}
	allowedUpgrade    = []string{"None", "Automatic"}
)

// CSVNameCheck (POLICY030) reports an operatorPolicies versions entry or subscription.startingCSV in
// the element's values.yaml that is not a valid CSV name. The chart's schema and POLICY080 cover the
// other fields.
type CSVNameCheck struct{}

func (CSVNameCheck) ID() string   { return "POLICY030" }
func (CSVNameCheck) Phase() Phase { return PhaseChart }

func (c *CSVNameCheck) Run(ctx Context) []Finding {
	if ctx.Element == nil || ctx.Element.Values == nil || ctx.Element.Values.Component == nil {
		return nil
	}
	var out []Finding
	for k, op := range ctx.Element.Values.Component.OperatorPolicies.Sorted() {
		out = append(out, csvFindings(c.ID(), ctx.Element, ctx.Element.ValuesFile, ctx.Element.ValuesDoc, k, op)...)
	}
	return out
}

// operatorFinding is a finding at operatorPolicies.<key>.<sub...> of doc, the parsed file.
func operatorFinding(rule string, sev Severity, el *chart.Element, file string, doc *yaml.Node, key, msg string, sub ...string) Finding {
	loc := sourceloc.Find(doc, append([]string{"stack", el.StackKey, "operatorPolicies", key}, sub...)...)
	return Finding{
		RuleID: rule, Severity: sev,
		Element: el.ChartName,
		Message: "operatorPolicies." + key + msg,
		File:    file, Line: loc.Line, Col: loc.Col,
	}
}

// csvFindings reports the versions entries and subscription.startingCSV of operatorPolicies.<key>
// that are not valid CSV names. file is the element's values.yaml or a values layer, and doc is its
// parsed tree.
func csvFindings(rule string, el *chart.Element, file string, doc *yaml.Node, key string, op chart.OperatorPolicy) []Finding {
	var out []Finding
	csv := func(field, v string, sub ...string) {
		if v != "" && (len(v) > 253 || !csvName.MatchString(v)) {
			out = append(out, operatorFinding(rule, SevError, el, file, doc, key, fmt.Sprintf(".%s: %q is not a valid CSV name (DNS-1123 subdomain)", field, v), sub...))
		}
	}
	// versions entries may be comma-separated (ACM 2.14+) or templated (2.13+); startingCSV is one name.
	for i, value := range op.Versions {
		if strings.Contains(value, "{{") {
			continue
		}
		for v := range strings.SplitSeq(value, ",") {
			csv("versions["+strconv.Itoa(i)+"]", strings.TrimSpace(v), "versions", strconv.Itoa(i))
		}
	}
	if !strings.Contains(op.Subscription.StartingCSV, "{{") {
		csv("subscription.startingCSV", op.Subscription.StartingCSV, "subscription", "startingCSV")
	}
	return out
}

// operatorFindings checks the fields of operatorPolicies.<key> in a values layer that ACM rejects or
// policy-library ignores, for POLICY032.
func operatorFindings(rule string, el *chart.Element, file string, doc *yaml.Node, key string, op chart.OperatorPolicy) []Finding {
	var out []Finding
	add := func(sev Severity, msg string, sub ...string) {
		out = append(out, operatorFinding(rule, sev, el, file, doc, key, msg, sub...))
	}
	enum := func(field, v string, allowed []string) {
		if v != "" && !slices.Contains(allowed, v) {
			add(SevError, fmt.Sprintf(".%s = %q; allowed: %v", field, v, allowed), field)
		}
	}

	if op.HasName {
		add(SevWarning, ".name is ignored; the map key is the name", "name")
	}
	enum("severity", op.Severity, allowedSeverity)
	enum("complianceType", op.ComplianceType, allowedCompliance)
	enum("upgradeApproval", op.UpgradeApproval, allowedUpgrade)
	if op.Subscription.InstallPlanApproval != "" {
		add(SevError, ".subscription.installPlanApproval: ACM rejects it; use upgradeApproval and versions", "subscription", "installPlanApproval")
	}
	return append(out, csvFindings(rule, el, file, doc, key, op)...)
}
