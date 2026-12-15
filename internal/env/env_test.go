package env_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/openapi"
)

var vars = map[string]string{"host": "localhost", "id": "7", "nested": "{{id}}", "quote": `a"<b`, "name": "a b"}

func TestExpand(t *testing.T) {
	tests := []struct {
		name, in, want string
		unknown        []string
	}{
		{"simple", "http://{{host}}", "http://localhost", nil},
		{"multiple and spaces", "{{ host }}/{{id}}", "localhost/7", nil},
		{"unknown sorted once", "{{z}} {{a}} {{z}}", "{{z}} {{a}} {{z}}", []string{"a", "z"}},
		{"values are not re-expanded", "{{nested}}", "{{id}}", nil},
		{"not a name", "{{ a b }}", "{{ a b }}", nil},
	}
	for _, tt := range tests {
		got, unknown := env.Expand(tt.in, vars)
		if got != tt.want || !reflect.DeepEqual(unknown, tt.unknown) {
			t.Errorf("%s: Expand(%q) = %q, %v; want %q, %v", tt.name, tt.in, got, unknown, tt.want, tt.unknown)
		}
	}
}

func TestExpandURLMatchesPercentEncodedPlaceholders(t *testing.T) {
	got, unknown := env.ExpandURL("http://{{host}}/a/%7B%7Bid%7D%7D?q=%7b%7b+name+%7d%7d&x=%7B%7Bnope%7D%7D", vars)
	if want := "http://localhost/a/7?q=a+b&x=%7B%7Bnope%7D%7D"; got != want || !reflect.DeepEqual(unknown, []string{"nope"}) {
		t.Fatalf("got %q %v, want %q", got, unknown, want)
	}
}

func TestExpandAnyCopiesNestedValuesAndKeepsRawJSON(t *testing.T) {
	in := map[string]any{"a": []any{"{{id}}", 1}, "b": map[string]any{"c": "{{host}}"}}
	got, unknown := env.ExpandAny(in, vars)
	want := map[string]any{"a": []any{"7", 1}, "b": map[string]any{"c": "localhost"}}
	if !reflect.DeepEqual(got, want) || unknown != nil {
		t.Fatalf("got %v %v", got, unknown)
	}
	if in["a"].([]any)[0] != "{{id}}" {
		t.Fatal("input was modified")
	}

	raw, _ := env.ExpandAny(json.RawMessage(`{"z": 1.50, "a": "{{quote}}"}`), vars)
	if got, want := string(raw.(json.RawMessage)), `{"z": 1.50, "a": "a\"<b"}`; got != want {
		t.Fatalf("raw = %s, want %s", got, want)
	}
}

func TestExpandOptionsUsesTemplatedSpecServer(t *testing.T) {
	opts, unknown := env.ExpandOptions(openapi.ResolveOptions{
		Params:  map[string]string{"id": "{{id}}"},
		Headers: map[string]string{"X": "{{nope}}"},
	}, []string{"http://{{host}}"}, vars)
	if opts.Server != "http://localhost" || opts.Params["id"] != "7" || !reflect.DeepEqual(unknown, []string{"nope"}) {
		t.Fatalf("got %+v %v", opts, unknown)
	}
}

func TestParseVarLines(t *testing.T) {
	got, err := env.ParseVarLines("# comment\n\nbase.url = http://x?a=b\napi_token=fake\nempty=")
	want := []env.Var{
		{Key: "base.url", Value: "http://x?a=b"},
		{Key: "api_token", Value: "fake", Secret: true},
		{Key: "empty"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v %v", got, err)
	}

	bad := map[string]string{
		"a=1\nnoequals": "line 2",
		"1a=x":          "line 1: invalid variable name",
		"a=1\n\na=2":    "line 3: duplicate",
		"a=1\nb={{a}}":  "line 2",
	}
	for in, wantErr := range bad {
		if _, err := env.ParseVarLines(in); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("ParseVarLines(%q) error = %v, want %q", in, err, wantErr)
		}
	}
}

func TestLooksSecret(t *testing.T) {
	for _, key := range []string{"token", "API_KEY", "client_secret", "Password", "authHeader", "session_cookie"} {
		if !env.LooksSecret(key) {
			t.Errorf("%s should look secret", key)
		}
	}
	for _, key := range []string{"baseUrl", "userId"} {
		if env.LooksSecret(key) {
			t.Errorf("%s should not look secret", key)
		}
	}
}
