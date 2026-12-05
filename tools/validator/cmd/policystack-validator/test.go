package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/PolicyStack/PolicyStack/tools/validator/internal/checks"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/reporter"
	"github.com/PolicyStack/PolicyStack/tools/validator/internal/run"
)

// runTests runs the element test cases in stack/<element>/tests.yaml (docs/develop/elements.md#tests)
// and prints each result. Exit 1 when a case fails, a tests.yaml doesn't load, or --element or --case
// matches no case; 2 on bad usage.
func runTests(args []string) int {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	repoRoot := fs.String("repo-root", ".", "path to repo root")
	element := fs.String("element", "", "run only this element's cases")
	only := fs.String("case", "", "run only the cases of this name")
	printRender := fs.Bool("print", false, "also print each case's evaluated render: the objects ACM applies")
	github := fs.Bool("github", false, "emit GitHub Actions ::error annotations")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: policystack-validator test [flags]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	root, err := filepath.Abs(*repoRoot)
	if err == nil {
		err = testCases(os.Stdout, root, *element, *only, *printRender, *github)
	}
	if errors.Is(err, errFailed) {
		return 1
	} else if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 2
	}
	return 0
}

var errFailed = errors.New("a test case failed")

// testCases runs the cases runTests selects and writes the results to w.
func testCases(w io.Writer, root, element, only string, printRender, github bool) error {
	files, err := filepath.Glob(filepath.Join(root, "stack", cmp.Or(element, "*"), "tests.yaml"))
	if err != nil {
		return err
	}
	// Each case renders for fleet file test, with no values/ layers.
	tmp, err := os.MkdirTemp("", "element-tests-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := os.Mkdir(filepath.Join(tmp, "values"), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(filepath.Join(tmp, "fleet"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, "fleet", "test.yaml"), []byte("revision: main\n"), 0o644); err != nil {
		return err
	}
	report := func(findings []checks.Finding) {
		reporter.SortFindings(findings)
		if github {
			_ = (reporter.GitHub{RepoRoot: root}).Write(w, findings)
		} else {
			_ = (reporter.Pretty{}).Write(w, findings)
		}
	}
	passed, failed := 0, 0
	for _, file := range files {
		el := filepath.Base(filepath.Dir(file))
		cases, err := checks.LoadTestCases(file)
		if err != nil {
			_, _ = fmt.Fprintf(w, "FAIL %s\n", el)
			report([]checks.Finding{{RuleID: "TEST", Severity: checks.SevError, Element: el, Message: err.Error(), File: file}})
			failed++
			continue
		}
		for _, c := range cases {
			if only != "" && c.Name != only {
				continue
			}
			findings, evaluated, err := testCase(root, tmp, el, &c, printRender)
			if err != nil {
				return fmt.Errorf("%s/%s: %w", el, c.Name, err)
			}
			if len(findings) == 0 {
				_, _ = fmt.Fprintf(w, "ok   %s/%s\n", el, c.Name)
				passed++
			} else {
				_, _ = fmt.Fprintf(w, "FAIL %s/%s\n", el, c.Name)
				failed++
			}
			_, _ = w.Write(evaluated)
			if len(findings) > 0 {
				report(findings)
			}
		}
	}
	if passed+failed == 0 && element+only != "" {
		_, _ = fmt.Fprintf(w, "no test case %s in stack/%s/tests.yaml\n", cmp.Or(only, "*"), cmp.Or(element, "*"))
		return errFailed
	}
	_, _ = fmt.Fprintf(w, "%d passed, %d failed\n", passed, failed)
	if failed > 0 {
		return errFailed
	}
	return nil
}

// testCase renders el alone, turned on, over c's values, for fleet file test on a cluster holding
// c's objects, and compares the render with c. Every finding fails the case, POLICY081 warnings
// included, and points at c. With printRender, it also returns the evaluated render. The error is
// only for temporary files.
func testCase(root, tmp, el string, c *checks.TestCase, printRender bool) ([]checks.Finding, []byte, error) {
	opts := run.Options{
		RepoRoot:     root,
		StackDir:     filepath.Join(root, "stack"),
		LifecycleDir: filepath.Join(root, "lifecycle"),
		ValuesDir:    filepath.Join(tmp, "values"),
		FixturesDir:  filepath.Join(tmp, "fleet"),
		HelmBin:      "helm",
		Enable:       []string{el},
		Element:      el,
		Only:         []string{"RENDER000", "POLICY081"},
		Case:         c,
		Logger:       slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})),
	}
	// JSON is YAML, and keeps the values as the case decoded them.
	if len(c.Values) > 0 {
		opts.ExtraValues = []string{filepath.Join(tmp, "values.yaml")}
		if err := writeJSON(opts.ExtraValues[0], c.Values); err != nil {
			return nil, nil, err
		}
	}
	if len(c.Cluster) > 0 {
		opts.Objects = filepath.Join(tmp, "cluster.yaml")
		if err := writeJSON(opts.Objects, map[string]any{"apiVersion": "v1", "kind": "List", "items": c.Cluster}); err != nil {
			return nil, nil, err
		}
	}
	if printRender {
		opts.RenderDir, opts.Evaluate = filepath.Join(tmp, "render"), true
		if err := os.RemoveAll(opts.RenderDir); err != nil {
			return nil, nil, err
		}
	}
	res, err := run.Run(context.Background(), opts)
	if err != nil {
		// A case the validator can't run, such as one with a malformed cluster object, fails alone.
		res.Findings = []checks.Finding{{RuleID: "TEST", Message: strings.ReplaceAll(err.Error(), tmp+string(filepath.Separator), "")}}
	}
	for i, f := range res.Findings {
		if f.File == "" || strings.HasPrefix(f.File, tmp) {
			f.File, f.Line = c.File, c.Line
		}
		f.Severity, f.Element, f.Cluster = checks.SevError, el, c.Name
		res.Findings[i] = f
	}
	var evaluated []byte
	if printRender {
		evaluated, _ = os.ReadFile(filepath.Join(opts.RenderDir, "test", el+".evaluated.yaml"))
	}
	return res.Findings, evaluated, nil
}

func writeJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
