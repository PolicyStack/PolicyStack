package cascade

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"text/template"

	"github.com/Masterminds/sprig/v3"
	"gopkg.in/yaml.v3"
)

// funcs is what the evaluated templates may call. Argo CD offers sprig plus a few of its own
// (toYaml, fromYaml, normalize), which install/ does not use.
var funcs = sprig.TxtFuncMap()

// Evaluate returns, as JSON, the Application that the rendered ApplicationSet appset (JSON)
// generates for params, as Argo CD's goTemplate does with missingkey=error: every string in
// spec.template is executed as a template, then spec.templatePatch is executed and merged over the
// result. The merge is a simple deep merge, maps merged and lists and scalars replaced, which is
// how Argo CD's patch treats the fields install/ patches. A patch with a duplicate key fails.
func Evaluate(appset []byte, params map[string]any) ([]byte, error) {
	var a struct {
		Spec struct {
			Template      any    `json:"template"`
			TemplatePatch string `json:"templatePatch"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(appset, &a); err != nil {
		return nil, err
	}
	app, err := executeAll(a.Spec.Template, params)
	if err != nil {
		return nil, err
	}
	if a.Spec.TemplatePatch != "" {
		p, err := execute(a.Spec.TemplatePatch, params)
		if err != nil {
			return nil, fmt.Errorf("templatePatch: %w", err)
		}
		var patch map[string]any
		if err := yaml.Unmarshal([]byte(p), &patch); err != nil {
			return nil, fmt.Errorf("templatePatch: %w\n%s", err, p)
		}
		app = merge(app, patch)
	}
	return json.Marshal(app)
}

func execute(text string, params map[string]any) (string, error) {
	t, err := template.New("").Option("missingkey=error").Funcs(funcs).Parse(text)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	err = t.Execute(&b, params)
	return b.String(), err
}

// executeAll executes every string in v.
func executeAll(v any, params map[string]any) (any, error) {
	switch v := v.(type) {
	case string:
		return execute(v, params)
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			s, err := executeAll(e, params)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = s
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			s, err := executeAll(e, params)
			if err != nil {
				return nil, err
			}
			out[i] = s
		}
		return out, nil
	}
	return v, nil
}

// merge returns patch merged over base.
func merge(base, patch any) any {
	b, ok := base.(map[string]any)
	p, ok2 := patch.(map[string]any)
	if !ok || !ok2 {
		return patch
	}
	out := maps.Clone(b)
	for k, v := range p {
		out[k] = merge(b[k], v)
	}
	return out
}
