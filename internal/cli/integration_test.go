package cli_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd/send"
	"github.com/KKogaa/rio/internal/cli"
)

func TestBinaryCLIEndToEnd(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "rio")
	build := exec.Command("go", "build", "-o", binPath, "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"internal"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()

	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	unreachableURL := closedSrv.URL
	closedSrv.Close()

	workDir := t.TempDir()
	writeFile(t, filepath.Join(workDir, "nested", "create_user.json"), fmt.Sprintf(
		`{"name":"Create User","method":"POST","url":%q,"headers":{"Content-Type":"application/json"},"body":{"name":"Ada"}}`,
		srv.URL+"/users",
	))
	writeFile(t, filepath.Join(workDir, "fail.json"), fmt.Sprintf(
		`{"name":"Fail Spec","method":"GET","url":%q}`,
		srv.URL+"/fail",
	))
	writeFile(t, filepath.Join(workDir, "broken.json"), `{not-json`)
	writeFile(t, filepath.Join(workDir, "unreachable.json"), fmt.Sprintf(
		`{"name":"Unreachable","method":"GET","url":%q}`,
		unreachableURL,
	))

	t.Run("list --json", func(t *testing.T) {
		stdout, stderr, code := runRio(t, binPath, workDir, "list", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("expected exit 0 and empty stderr, got code=%d stderr=%q", code, stderr)
		}
		if strings.Contains(stdout, "\x1b") {
			t.Fatalf("unexpected ANSI in stdout: %q", stdout)
		}
		var specs []cli.SpecSummary
		if err := json.Unmarshal([]byte(stdout), &specs); err != nil {
			t.Fatalf("invalid json: %v\nstdout: %s", err, stdout)
		}
		if len(specs) != 3 {
			t.Fatalf("expected 3 valid specs, got %d: %+v", len(specs), specs)
		}
	})

	t.Run("send --json by name and path", func(t *testing.T) {
		for _, args := range [][]string{
			{"send", "Create User", "--json"},
			{"send", "--name", "Create User", "--json"},
			{"send", "nested/create_user.json", "--json"},
		} {
			stdout, stderr, code := runRio(t, binPath, workDir, args...)
			if code != 0 || stderr != "" {
				t.Fatalf("args %v: expected exit 0 and empty stderr, got code=%d stderr=%q", args, code, stderr)
			}
			var got send.SendOutput
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("args %v: invalid json: %v\nstdout: %s", args, err, stdout)
			}
			if got.Request.Name != "Create User" || got.Response.StatusCode != http.StatusOK {
				t.Fatalf("args %v: unexpected output: %+v", args, got)
			}
		}
	})

	t.Run("send --json structured errors on stderr with non-zero exit", func(t *testing.T) {
		cases := []struct {
			args []string
			kind string
		}{
			{args: []string{"send", "missing.json", "--json"}, kind: cli.ErrKindSpecNotFound},
			{args: []string{"send", "--name", "NoSuchSpec", "--json"}, kind: cli.ErrKindSpecNotFound},
			{args: []string{"send", "broken.json", "--json"}, kind: cli.ErrKindInvalidSpec},
			{args: []string{"send", "unreachable.json", "--json"}, kind: "network"},
		}
		for _, tc := range cases {
			stdout, stderr, code := runRio(t, binPath, workDir, tc.args...)
			if code == 0 {
				t.Fatalf("args %v: expected non-zero exit code", tc.args)
			}
			if stdout != "" {
				t.Fatalf("args %v: expected empty stdout, got %q", tc.args, stdout)
			}
			var payload cli.ErrorPayload
			if err := json.Unmarshal([]byte(stderr), &payload); err != nil {
				t.Fatalf("args %v: stderr is not valid JSON: %v\nstderr: %q", tc.args, err, stderr)
			}
			if payload.Error.Kind != tc.kind {
				t.Fatalf("args %v: expected kind %q, got %q", tc.args, tc.kind, payload.Error.Kind)
			}
		}
	})

	t.Run("send --json --fail outputs response payload and exits non-zero", func(t *testing.T) {
		stdout, stderr, code := runRio(t, binPath, workDir, "send", "Fail Spec", "--json", "--fail")
		if code == 0 {
			t.Fatal("expected non-zero exit code for 500 with --fail")
		}
		var got send.SendOutput
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("expected valid JSON response on stdout: %v\nstdout: %q", err, stdout)
		}
		if got.Response.StatusCode != http.StatusInternalServerError {
			t.Fatalf("expected 500, got %d", got.Response.StatusCode)
		}
		var errPayload cli.ErrorPayload
		if err := json.Unmarshal([]byte(stderr), &errPayload); err != nil {
			t.Fatalf("expected structured JSON error on stderr: %v\nstderr: %q", err, stderr)
		}
		if errPayload.Error.Kind != cli.ErrKindHTTPStatus || errPayload.Error.StatusCode != http.StatusInternalServerError {
			t.Fatalf("unexpected error payload: %+v", errPayload)
		}
	})

	t.Run("non-TTY without --json disables ANSI", func(t *testing.T) {
		for _, args := range [][]string{
			{"list"},
			{"send", "Create User"},
			{"create", "created.json", "-r", "Created", "-m", "GET", "-u", srv.URL},
		} {
			stdout, stderr, code := runRio(t, binPath, workDir, args...)
			if code != 0 || stderr != "" {
				t.Fatalf("args %v: expected exit 0 and empty stderr, got code=%d stderr=%q", args, code, stderr)
			}
			if strings.Contains(stdout, "\x1b") {
				t.Fatalf("args %v: expected zero ANSI codes on non-TTY, got %q", args, stdout)
			}
		}
	})

	t.Run("completion bash zsh fish", func(t *testing.T) {
		for _, shell := range []string{"bash", "zsh", "fish"} {
			stdout, stderr, code := runRio(t, binPath, workDir, "completion", shell)
			if code != 0 || stderr != "" {
				t.Fatalf("completion %s: expected exit 0 and empty stderr, got code=%d stderr=%q", shell, code, stderr)
			}
			if len(stdout) == 0 {
				t.Fatalf("completion %s: expected non-empty completion script", shell)
			}
		}
	})
}

func runRio(t *testing.T, binPath, dir string, args ...string) (string, string, int) {
	t.Helper()
	return runRioInHome(t, binPath, dir, t.TempDir(), args...)
}

func runRioInHome(t *testing.T, binPath, dir, home string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"HOME="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"RIO_NO_AUTO_SKILLS=",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("failed to run %v: %v", args, err)
		}
	}
	return stdout.String(), stderr.String(), code
}

func TestBinaryFirstLaunchAutoInstallStaysInIsolatedHome(t *testing.T) {
	binPath := filepath.Join(t.TempDir(), "rio")
	build := exec.Command("go", "build", "-o", binPath, "../..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatalf("mkdir harness: %v", err)
	}

	stdout, stderr, code := runRioInHome(t, binPath, t.TempDir(), home, "list", "--json")

	if code != 0 {
		t.Fatalf("list --json exited %d: %s", code, stderr)
	}
	if !json.Valid([]byte(stdout)) {
		t.Fatalf("stdout is not pure JSON: %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude", "skills", "rio", "SKILL.md")); err != nil {
		t.Fatalf("expected auto-install inside the isolated home: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "rio", "skills-state.json")); err != nil {
		t.Fatalf("expected state marker inside the isolated home: %v", err)
	}
}
