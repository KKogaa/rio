package workflow_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/workflow"
)

func TestLookup(t *testing.T) {
	var body any
	raw := `{"a":{"b":[{"c":"deep"}]},"a.b":1,"we ird":true,"n":null,"big":9007199254740991}`
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		body          any
		path, want    string
		wantErrorPart string
	}{
		"nested":            {body: body, path: "$.a.b[0].c", want: "deep"},
		"root array":        {body: []any{"x"}, path: "$[0]", want: "x"},
		"single quoted":     {body: body, path: "$['a.b']", want: "1"},
		"double quoted":     {body: body, path: `$["we ird"]`, want: "true"},
		"null":              {body: body, path: "$.n", want: "null"},
		"big integer":       {body: body, path: "$.big", want: "9007199254740991"},
		"object":            {body: body, path: "$.a.b[0]", want: `{"c":"deep"}`},
		"missing key":       {body: body, path: "$.a.missing.c", wantErrorPart: "$.a.missing: missing key"},
		"out of range":      {body: body, path: "$.a.b[3]", wantErrorPart: "$.a.b[3]: index out of range"},
		"not an array":      {body: body, path: "$.a[0]", wantErrorPart: "$.a[0]: not an array"},
		"non JSON body":     {body: "<html>fake-value</html>", path: "$.a", wantErrorPart: "$.a: not an object"},
		"no body":           {body: nil, path: "$.a", wantErrorPart: "not an object"},
		"no dollar":         {body: body, path: "a.b", wantErrorPart: "must start with $"},
		"wildcard":          {body: body, path: "$.*", wantErrorPart: "unsupported syntax"},
		"filter":            {body: body, path: "$.a[?(@.c)]", wantErrorPart: "unsupported syntax"},
		"recursive descent": {body: body, path: "$..c", wantErrorPart: "unsupported syntax"},
		"negative index":    {body: body, path: "$.a.b[-1]", wantErrorPart: "unsupported syntax"},
		"huge index":        {body: body, path: "$[99999999999999999999]", wantErrorPart: "index"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := workflow.Lookup(tc.body, tc.path)
			if tc.wantErrorPart != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrorPart) || strings.Contains(err.Error(), "fake-value") {
					t.Fatalf("err = %v, want %q", err, tc.wantErrorPart)
				}
				return
			}
			if err != nil || workflow.Render(got) != tc.want {
				t.Fatalf("Lookup = %q, %v; want %q", workflow.Render(got), err, tc.want)
			}
		})
	}
}
