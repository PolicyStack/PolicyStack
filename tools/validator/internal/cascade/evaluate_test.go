package cascade

import (
	"strings"
	"testing"
)

func TestEvaluate(t *testing.T) {
	params := map[string]any{"name": "c1", "labels": map[string]any{"env": "prod"}}
	for _, tc := range []struct {
		name, appset string
		want         string // JSON, or the error substring when err is set
		err          bool
	}{
		{
			name:   "every string in the template is executed",
			appset: `{"spec":{"template":{"metadata":{"name":"app-{{ .name }}"},"spec":{"source":{"helm":{"valuesObject":{"env":"{{ .labels.env }}","n":2,"list":["{{ .name }}"]}}}}}}}`,
			want:   `{"metadata":{"name":"app-c1"},"spec":{"source":{"helm":{"valuesObject":{"env":"prod","list":["c1"],"n":2}}}}}`,
		},
		{
			name:   "a missing key fails",
			appset: `{"spec":{"template":{"metadata":{"name":"{{ .missing }}"}}}}`,
			want:   `map has no entry for key "missing"`,
			err:    true,
		},
		{
			name: "templatePatch overrides scalars, merges maps and replaces lists",
			appset: `{"spec":{"template":{"metadata":{"name":"a","annotations":{"x":"1"}},"spec":{"list":["a","b"]}},` +
				`"templatePatch":"metadata:\n  name: '{{ .name }}'\n  annotations:\n    y: '2'\nspec:\n  list: [c]\n"}}`,
			want: `{"metadata":{"annotations":{"x":"1","y":"2"},"name":"c1"},"spec":{"list":["c"]}}`,
		},
		{
			name:   "templatePatch with a duplicate key fails",
			appset: `{"spec":{"template":{},"templatePatch":"metadata: {}\nmetadata: {}\n"}}`,
			want:   `already defined`,
			err:    true,
		},
		{
			name:   "sprig functions",
			appset: `{"spec":{"template":{"rev":"{{ dig \"rev\" \"HEAD\" . }}"}}}`,
			want:   `{"rev":"HEAD"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Evaluate([]byte(tc.appset), params)
			if tc.err {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got error %v, want one containing %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}
