// Package render renders an element chart for a resolved values cascade in process, with the Helm
// SDK go.mod pins, as `helm template` does. Values files merge in cascade order, as the
// ApplicationSet passes them. `helm dependency update` still runs the helm binary, once per chart:
// Helm's downloader does not build against this module's Kubernetes libraries.
package render

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/lint"
	"helm.sh/helm/v3/pkg/lint/support"
	"helm.sh/helm/v3/pkg/releaseutil"
	"helm.sh/helm/v3/pkg/strvals"
	sigsyaml "sigs.k8s.io/yaml"
)

// namespace is the release namespace `helm template` uses without a kubeconfig, as in CI. No chart
// reads it.
const namespace = "default"

// apiVersions is .Capabilities.APIVersions of the helm 3.18.4 release binary, in its order. The
// SDK's own list comes from the client-go this module links, not the one Helm released with.
// Regenerate with that binary: a template `# {{ range .Capabilities.APIVersions }}{{ . }} {{ end }}`.
//
//go:embed apiversions.txt
var apiVersions string

// kubeVersion is the Kubernetes version the helm 3.18.4 release binary renders and lints for: its
// build sets it from the client-go it links, 0.33.
var kubeVersion = chartutil.KubeVersion{Version: "v1.33.0", Major: "1", Minor: "33"}

// logMu lets renders run concurrently, Helm logging to nowhere, or one render or lint run alone
// with Helm's log captured. Helm logs through the standard logger what the helm binary printed on
// stderr: coalescing warnings, and in lint mode the fail and required messages.
var logMu sync.RWMutex

// init gives the Helm SDK what the helm 3.18.4 release build sets with -ldflags and in main, so
// renders and lint see the Capabilities and log format the helm binary had.
func init() {
	caps := chartutil.DefaultCapabilities
	caps.KubeVersion = kubeVersion
	caps.APIVersions = strings.Fields(apiVersions)
	chartutil.DefaultVersionSet = caps.APIVersions
	caps.HelmVersion.Version, caps.HelmVersion.GitCommit = "v3.18.4", "d80839cf37d860c8aa9a0503fe463278f26cd5e2"
	caps.HelmVersion.GitTreeState, caps.HelmVersion.GoVersion = "clean", "go1.24.4"
	log.SetFlags(log.Lshortfile)
	log.SetOutput(io.Discard)
}

// captureLog runs f alone and returns what Helm logged meanwhile.
func captureLog(f func() error) (string, error) {
	logMu.Lock()
	defer logMu.Unlock()
	var b bytes.Buffer
	log.SetOutput(&b)
	defer log.SetOutput(io.Discard)
	err := f()
	return b.String(), err
}

// Runner caches `helm dependency update` per element and renders as `helm template` does.
type Runner struct {
	HelmBin string

	depOnce sync.Map // map[elementDir]*sync.Once
	depErr  sync.Map // map[elementDir]error
}

// New returns a Runner; helmBin, for dependency updates, defaults to "helm" if empty.
func New(helmBin string) *Runner {
	if helmBin == "" {
		helmBin = "helm"
	}
	return &Runner{HelmBin: helmBin}
}

// EnsureDeps runs `helm dependency update` on elementDir at most once per process, and not at all
// when upToDate. Later calls return the first call's error. --skip-refresh only when every
// dependency is file://, which needs no repository index. A remote one, as in every revision before
// lib/ that Render Diff renders, needs its index fetched: a fresh Helm cache has none. helm still
// opens the cached index of every repository in the user's repositories.yaml, so one never fetched
// would fail every chart: a local update reads no repository configuration.
func (r *Runner) EnsureDeps(ctx context.Context, elementDir string) error {
	v, _ := r.depOnce.LoadOrStore(elementDir, &sync.Once{})
	once := v.(*sync.Once)
	once.Do(func() {
		deps, ok := readDeps(elementDir)
		local := ok && !slices.ContainsFunc(deps, func(d dependency) bool { return !strings.HasPrefix(d.Repository, "file://") })
		if local && upToDate(elementDir, deps) {
			return
		}
		args := []string{"dependency", "update"}
		if local {
			args = append(args, "--skip-refresh")
		}
		cmd := exec.CommandContext(ctx, r.HelmBin, append(args, elementDir)...) //nolint:gosec // G204: no shell; the binary is HelmBin
		if local {
			cmd.Env = append(os.Environ(), "HELM_REPOSITORY_CONFIG="+os.DevNull)
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			r.depErr.Store(elementDir, fmt.Errorf("helm dependency update %s: %w: %s", elementDir, err, strings.TrimSpace(stderr.String())))
		}
	})
	if v, ok := r.depErr.Load(elementDir); ok {
		return v.(error)
	}
	return nil
}

type dependency struct{ Name, Repository string }

// readDeps returns the dependencies in dir/Chart.yaml. An unreadable Chart.yaml is !ok, leaving the
// error to helm.
func readDeps(dir string) (deps []dependency, ok bool) {
	data, err := os.ReadFile(filepath.Join(dir, "Chart.yaml"))
	var c struct{ Dependencies []dependency }
	if err != nil || yaml.Unmarshal(data, &c) != nil {
		return nil, false
	}
	return c.Dependencies, true
}

// upToDate reports whether charts/ holds exactly one archive per file:// dependency, newer than
// every file under its source directory, so an update would rewrite nothing. Skipping it keeps
// parallel renders of the same chart, as in concurrent test packages, from rewriting charts/ under
// each other. A git checkout sets mtimes to checkout time, so a changed lib/ is never missed.
func upToDate(dir string, deps []dependency) bool {
	for _, d := range deps {
		archives, _ := filepath.Glob(filepath.Join(dir, "charts", d.Name+"-*.tgz"))
		if len(archives) != 1 {
			return false
		}
		built, err := os.Stat(archives[0])
		if err != nil {
			return false
		}
		src := filepath.Join(dir, strings.TrimPrefix(d.Repository, "file://"))
		errStale := errors.New("stale")
		err = filepath.WalkDir(src, func(_ string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if info, err := e.Info(); err != nil || info.ModTime().After(built.ModTime()) {
				return errStale
			}
			return nil
		})
		if err != nil {
			return false
		}
	}
	return true
}

// TemplateResult is the outcome of one render.
type TemplateResult struct {
	Stdout  []byte // what `helm template` prints
	Err     error
	Stderr  string // what `helm template` prints on failure: Helm's log, then "Error: " and Err
	ErrFile string // file extracted from "Error: ... in \"<file>\" line N"
	ErrLine int
}

// Template renders as `helm template <release> <element> -f <values...> --set-string <setString...>`.
// setString entries are key=value and rank above every values file, as valuesObject does.
func (r *Runner) Template(ctx context.Context, elementDir, releaseName string, valueFiles, setString []string) TemplateResult {
	logMu.RLock()
	out, err := template(ctx, elementDir, releaseName, valueFiles, setString)
	logMu.RUnlock()
	if err == nil {
		return TemplateResult{Stdout: out}
	}
	// A failure renders again alone, for what Helm logs on the way.
	logs, _ := captureLog(func() error {
		_, err := template(ctx, elementDir, releaseName, valueFiles, setString)
		return err
	})
	res := TemplateResult{Err: err, Stderr: strings.TrimSpace(logs + "Error: " + err.Error())}
	res.ErrFile, res.ErrLine = parseHelmError(res.Stderr)
	return res
}

// template is Helm 3's `helm template` (cmd/helm/template.go, runInstall and the client-only path
// of action.Install with renderResources) for the flags the validator passes. Helm's action
// package does not build against this module's Kubernetes libraries, so the steps are spelled out.
// A panic, which failed only its helm process, fails only this render.
func template(ctx context.Context, dir, releaseName string, valueFiles, setString []string) (out []byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			out, err = nil, fmt.Errorf("panic: %v", p)
		}
	}()
	vals, err := mergeValues(valueFiles, setString)
	if err != nil {
		return nil, err
	}
	ch, err := loader.Load(dir)
	if err != nil {
		return nil, err
	}
	if t := ch.Metadata.Type; t != "" && t != "application" {
		return nil, fmt.Errorf("%s charts are not installable", t)
	}
	if ch.Metadata.Deprecated {
		_, _ = fmt.Fprintln(log.Writer(), "WARNING: This chart is deprecated")
	}
	if err := checkDependencies(ch); err != nil {
		return nil, fmt.Errorf("An error occurred while checking for chart dependencies. You may need to run `helm dependency build` to fetch missing dependencies: %w", err) //nolint:staticcheck // ST1005: helm's message
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := chartutil.ValidateReleaseName(releaseName); err != nil {
		return nil, fmt.Errorf("release name %q: %w", releaseName, err)
	}
	if err := chartutil.ProcessDependenciesWithMerge(ch, vals); err != nil {
		return nil, err
	}
	caps := chartutil.DefaultCapabilities.Copy()
	opts := chartutil.ReleaseOptions{Name: releaseName, Namespace: namespace, Revision: 1, IsInstall: true}
	toRender, err := chartutil.ToRenderValuesWithSchemaValidation(ch, vals, opts, caps, false)
	if err != nil {
		return nil, err
	}
	if out, err = renderResources(ch, toRender, caps); err != nil {
		return nil, fmt.Errorf("%w\n\nUse --debug flag to render out invalid YAML", err)
	}
	return out, nil
}

// renderResources is action.Configuration.renderResources, then what `helm template` prints: the
// manifests in install order, then the hooks.
func renderResources(ch *chart.Chart, vals chartutil.Values, caps *chartutil.Capabilities) ([]byte, error) {
	if ch.Metadata.KubeVersion != "" && !chartutil.IsCompatibleRange(ch.Metadata.KubeVersion, caps.KubeVersion.String()) {
		return nil, fmt.Errorf("chart requires kubeVersion: %s which is incompatible with Kubernetes %s", ch.Metadata.KubeVersion, caps.KubeVersion.String())
	}
	files, err := new(engine.Engine).Render(ch, vals)
	if err != nil {
		return nil, err
	}
	for k := range files {
		if strings.HasSuffix(k, "NOTES.txt") {
			delete(files, k)
		}
	}
	hooks, manifests, err := releaseutil.SortManifests(files, nil, releaseutil.InstallOrder)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	for _, m := range manifests {
		fmt.Fprintf(&b, "---\n# Source: %s\n%s\n", m.Name, m.Content)
	}
	out := bytes.NewBufferString(strings.TrimSpace(b.String()) + "\n")
	for _, h := range hooks {
		fmt.Fprintf(out, "---\n# Source: %s\n%s\n", h.Path, h.Manifest)
	}
	return out.Bytes(), nil
}

// checkDependencies is action.CheckDependencies: every dependency in Chart.yaml is in charts/.
func checkDependencies(ch *chart.Chart) error {
	var missing []string
	for _, r := range ch.Metadata.Dependencies {
		if !slices.ContainsFunc(ch.Dependencies(), func(d *chart.Chart) bool { return d.Name() == r.Name }) {
			missing = append(missing, r.Name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("found in Chart.yaml, but missing in charts/ directory: %s", strings.Join(missing, ", "))
	}
	return nil
}

// mergeValues is values.Options.MergeValues for local -f files and --set-string.
func mergeValues(valueFiles, setString []string) (map[string]any, error) {
	base := map[string]any{}
	for _, f := range valueFiles {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		m := map[string]any{}
		if err := sigsyaml.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("failed to parse %s: %w", f, err)
		}
		base = mergeMaps(base, m)
	}
	for _, kv := range setString {
		if err := strvals.ParseIntoString(kv, base); err != nil {
			return nil, fmt.Errorf("failed parsing --set-string data: %w", err)
		}
	}
	return base, nil
}

// mergeMaps is Helm's: b's keys win, maps on both sides merge.
func mergeMaps(a, b map[string]any) map[string]any {
	out := maps.Clone(a)
	for k, v := range b {
		if v, ok := v.(map[string]any); ok {
			if bv, ok := out[k].(map[string]any); ok {
				out[k] = mergeMaps(bv, v)
				continue
			}
		}
		out[k] = v
	}
	return out
}

// Lint is `helm lint <element> --set-string <setString...>` and returns what it prints, Helm's log
// first. Returns non-nil err on lint failure.
func (r *Runner) Lint(elementDir string, setString []string) (string, error) {
	var b strings.Builder
	logs, err := captureLog(func() error { return lintChart(&b, elementDir, setString) })
	return strings.TrimSpace(logs + b.String()), err
}

// lintChart is cmd/helm/lint.go and action.Lint for one chart directory, writing what helm prints
// on stdout to b. A panic, which failed only its helm process, fails only this lint.
func lintChart(b *strings.Builder, dir string, setString []string) (err error) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(b, "panic: %v", p)
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	vals, err := mergeValues(nil, setString)
	if err != nil {
		b.WriteString("Error: " + err.Error())
		return err
	}
	fmt.Fprintf(b, "==> Linting %s\n", dir)
	failed := 0
	if _, err := os.Stat(filepath.Join(dir, "Chart.yaml")); err != nil {
		fmt.Fprintf(b, "Error unable to check Chart.yaml file in chart: %s\n", err)
		failed = 1
	} else {
		for _, m := range lint.AllWithKubeVersionAndSchemaValidation(dir, vals, namespace, &kubeVersion, false).Messages {
			fmt.Fprintf(b, "%s\n", m)
			if m.Severity >= support.ErrorSev {
				failed = 1
			}
		}
	}
	summary := fmt.Sprintf("1 chart(s) linted, %d chart(s) failed", failed)
	if failed > 0 {
		b.WriteString("\nError: " + summary)
		return errors.New(summary)
	}
	b.WriteString("\n" + summary)
	return nil
}

var helmErrFileLine = regexp.MustCompile(`in "([^"]+)" line (\d+)`)

func parseHelmError(stderr string) (string, int) {
	m := helmErrFileLine.FindStringSubmatch(stderr)
	if m == nil {
		return "", 0
	}
	line, _ := strconv.Atoi(m[2])
	return m[1], line
}

// HelmAvailable returns nil if `helm` is found on PATH.
func HelmAvailable(helmBin string) error {
	if helmBin == "" {
		helmBin = "helm"
	}
	if _, err := exec.LookPath(helmBin); err != nil {
		return fmt.Errorf("%s not found on PATH: %w", helmBin, err)
	}
	return nil
}

// FileExists reports whether p exists.
func FileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
