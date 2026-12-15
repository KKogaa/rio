package store_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/KKogaa/rio/internal/store"
)

func openStore(t *testing.T, path string) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("mode of %s = %o, want %o", path, got, want)
	}
}

func TestDefaultPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	fallback := filepath.Join(home, ".local", "share", "rio", "rio.db")
	cases := map[string]struct{ xdg, want string }{
		"xdg":          {xdg: "/data", want: "/data/rio/rio.db"},
		"unset":        {xdg: "", want: fallback},
		"relative xdg": {xdg: "data", want: fallback},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", tc.xdg)
			got, err := store.DefaultPath()
			if err != nil || got != tc.want {
				t.Fatalf("DefaultPath() = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestOpenCreatesPrivateDatabaseAndReopens(t *testing.T) {
	// URI metacharacters in the path must not leak into the DSN options.
	path := filepath.Join(t.TempDir(), "a?b#c%20d", "rio.db")
	first := openStore(t, path)
	if err := first.PutDocServer(context.Background(), "/p", "a.yaml", "http://localhost:1"); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	assertMode(t, filepath.Dir(path), 0o700)
	assertMode(t, path, 0o600)

	servers, err := openStore(t, path).DocServers(context.Background(), "/p")
	if err != nil || servers["a.yaml"] != "http://localhost:1" {
		t.Fatalf("servers after reopen = %v, %v", servers, err)
	}
}

func TestOverrideRoundTripReplaceAndDelete(t *testing.T) {
	ctx := context.Background()
	st := openStore(t, filepath.Join(t.TempDir(), "rio.db"))
	bodies := map[string]any{
		"none": nil,
		"json": json.RawMessage("{\n  \"b\": 1.50,\n  \"a\": {\"c\": [null]}\n}"),
		"text": "\"not json\"",
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			want := store.Override{
				OpKey: "a.yaml::POST /x", Case: name, Server: "http://localhost:2",
				Params: map[string]string{"q": "1"}, Headers: map[string]string{"X-A": "b"},
				Body: body, HasBody: true,
			}
			if err := st.PutOverride(ctx, name, want); err != nil {
				t.Fatal(err)
			}
			if err := st.PutOverride(ctx, name, want); err != nil {
				t.Fatal(err)
			}
			got, err := st.Overrides(ctx, name)
			if err != nil || len(got) != 1 {
				t.Fatalf("Overrides = %v, %v", got, err)
			}
			want.UpdatedAt = got[0].UpdatedAt
			if !reflect.DeepEqual(got[0], want) {
				t.Fatalf("got %#v, want %#v", got[0], want)
			}
			if err := st.DeleteOverride(ctx, name, want.OpKey, want.Case); err != nil {
				t.Fatal(err)
			}
			if left, err := st.Overrides(ctx, name); err != nil || len(left) != 0 {
				t.Fatalf("after delete = %v, %v", left, err)
			}
		})
	}
}

func TestOpenOrMemoryFallsBack(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", filepath.Join(blocker, "rio.db")} {
		st, err := store.OpenOrMemory(context.Background(), path)
		if err == nil || st == nil {
			t.Fatalf("OpenOrMemory(%q) = %v, %v; want a memory store and an error", path, st, err)
		}
		if err := st.PutDocServer(context.Background(), "/p", "a", "http://localhost:3"); err != nil {
			t.Fatal(err)
		}
		_ = st.Close()
	}
}
