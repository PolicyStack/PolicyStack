package checks

import (
	"fmt"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

// DuplicateKeyCheck (POLICY054) reports a key set twice in one mapping of a values layer or a fleet
// file. Helm reads values files and Argo CD's git files generator reads fleet files with
// sigs.k8s.io/yaml's Unmarshal, which keeps the last occurrence and drops the earlier ones, with
// everything under them, without an error. A second top-level stack: block thus discards
// everything the first one set. Each later occurrence is reported at its line. A fleet file's
// top-level duplicates are left to POLICY050, which reports them as an error.
type DuplicateKeyCheck struct{}

func (DuplicateKeyCheck) ID() string   { return "POLICY054" }
func (DuplicateKeyCheck) Phase() Phase { return PhaseRepo }

func (c *DuplicateKeyCheck) Run(ctx Context) []Finding {
	var out []Finding
	check := func(file, reader string, minDepth int) {
		// An unreadable or invalid file fails the render or POLICY050, which report it.
		data, err := os.ReadFile(file)
		if err != nil {
			return
		}
		var doc yaml.Node
		if yaml.Unmarshal(data, &doc) != nil {
			return
		}
		duplicateKeys(&doc, "", 0, func(k *yaml.Node, path string, first, depth int) {
			if depth < minDepth {
				return
			}
			out = append(out, Finding{
				RuleID: c.ID(), Severity: SevWarning,
				Message: fmt.Sprintf("%s is already set at line %d: %s keeps only the last occurrence and drops the others with everything under them; merge them into one",
					path, first, reader),
				File: file, Line: k.Line, Col: k.Column,
			})
		})
	}
	for _, file := range ctx.Layers {
		check(file, "Helm", 0)
	}
	for _, cl := range ctx.Clusters {
		check(cl.SourceFile, "Argo CD", 1)
	}
	return out
}

// duplicateKeys calls fn for every mapping key under n, through mappings and sequences, that repeats
// an earlier key of the same mapping, with its dotted path, the line of the first occurrence and the
// mapping's depth (0 at the top).
func duplicateKeys(n *yaml.Node, path string, depth int, fn func(key *yaml.Node, path string, first, depth int)) {
	switch n.Kind {
	case yaml.DocumentNode:
		for _, d := range n.Content {
			duplicateKeys(d, path, depth, fn)
		}
	case yaml.SequenceNode:
		for i, item := range n.Content {
			duplicateKeys(item, path+"["+strconv.Itoa(i)+"]", depth+1, fn)
		}
	case yaml.MappingNode:
		seen := map[string]int{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, p := n.Content[i], n.Content[i].Value
			if path != "" {
				p = path + "." + p
			}
			switch first, ok := seen[k.Value]; {
			case k.Tag == "!!merge": // Helm and Argo CD apply every << merge key, not only the last
			case ok:
				fn(k, p, first, depth)
			default:
				seen[k.Value] = k.Line
			}
			duplicateKeys(n.Content[i+1], p, depth+1, fn)
		}
	}
}
