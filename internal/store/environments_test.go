package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/store"
)

func TestEnvironmentsPutReplaceDeleteAndActive(t *testing.T) {
	ctx := context.Background()
	memory, err := store.OpenMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = memory.Close() })

	for name, st := range map[string]*store.Store{"file": openStore(t, filepath.Join(t.TempDir(), "rio.db")), "memory": memory} {
		t.Run(name, func(t *testing.T) { checkEnvironmentStore(t, st) })
	}
}

func checkEnvironmentStore(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
			dev := env.Environment{Name: "dev", Vars: []env.Var{{Key: "z", Value: "1"}, {Key: "token", Value: "s", Secret: true}}}
			empty := env.Environment{Name: "empty"}
			for _, e := range []env.Environment{empty, {Name: "dev", Vars: []env.Var{{Key: "old"}}}, dev} {
				if err := st.PutEnvironment(ctx, "/p", e); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := st.Environments(ctx, "/p"); err != nil || !reflect.DeepEqual(got, []env.Environment{dev, empty}) {
				t.Fatalf("Environments = %+v, %v", got, err)
			}
			if other, err := st.Environments(ctx, "/other"); err != nil || len(other) != 0 {
				t.Fatalf("other project = %v, %v", other, err)
			}

			if active, err := st.ActiveEnvironment(ctx, "/p"); err != nil || active != "" {
				t.Fatalf("active before set = %q, %v", active, err)
			}
			if err := st.SetActiveEnvironment(ctx, "/p", "dev"); err != nil {
				t.Fatal(err)
			}
			if active, err := st.ActiveEnvironment(ctx, "/p"); err != nil || active != "dev" {
				t.Fatalf("active = %q, %v", active, err)
			}

			if err := st.DeleteEnvironment(ctx, "/p", "dev"); err != nil {
				t.Fatal(err)
			}
			if err := st.PutEnvironment(ctx, "/p", env.Environment{Name: "dev"}); err != nil {
				t.Fatal(err)
			}
			got, err := st.Environments(ctx, "/p")
			if err != nil || len(got) != 2 || len(got[0].Vars) != 0 {
				t.Fatalf("variables survived delete: %+v, %v", got, err)
			}
}

func TestMigratesVersionOneDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "rio.db")
	first := openStore(t, path)
	if err := first.PutDocServer(ctx, "/p", "a.yaml", "http://localhost:1"); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	downgradeToVersionOne(t, path)

	st := openStore(t, path)
	if err := st.PutEnvironment(ctx, "/p", env.Environment{Name: "dev"}); err != nil {
		t.Fatal(err)
	}
	if servers, err := st.DocServers(ctx, "/p"); err != nil || servers["a.yaml"] == "" {
		t.Fatalf("version 1 data lost: %v, %v", servers, err)
	}
}

func downgradeToVersionOne(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("DROP TABLE env_vars; DROP TABLE environments; DROP TABLE settings; PRAGMA user_version = 1;"); err != nil {
		t.Fatal(err)
	}
}
