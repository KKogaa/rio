package cmd_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/KKogaa/rio/cmd"
)

func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "rio-cmd-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := runIsolated(m, home)
	if err := os.RemoveAll(home); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

func runIsolated(m *testing.M, home string) int {
	env := map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config")}
	for key, value := range env {
		if err := os.Setenv(key, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	return m.Run()
}

type hookEnv struct {
	home      string
	configDir string
}

func (e hookEnv) skillPath() string {
	return filepath.Join(e.home, ".claude", "skills", "rio", "SKILL.md")
}

func (e hookEnv) statePath() string {
	return filepath.Join(e.configDir, "rio", "skills-state.json")
}

func newHookEnv(t *testing.T) hookEnv {
	t.Helper()
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatalf("mkdir harness: %v", err)
	}
	env := hookEnv{home: home, configDir: filepath.Join(home, ".config")}
	t.Setenv("HOME", env.home)
	t.Setenv("XDG_CONFIG_HOME", env.configDir)
	t.Setenv("RIO_NO_AUTO_SKILLS", "")
	t.Chdir(t.TempDir())
	return env
}

func runRoot(t *testing.T, interactive bool, args ...string) (string, string) {
	t.Helper()
	root := cmd.NewRootCmd(func() bool { return interactive }, func() error { return nil })
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatalf("Execute %v: %v (stderr %q)", args, err, stderr.String())
	}
	return stdout.String(), stderr.String()
}

func assertNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %s to be absent, stat err=%v", path, err)
	}
}

func TestFirstLaunchListJSONKeepsStdoutPureJSON(t *testing.T) {
	for _, interactive := range []bool{false, true} {
		t.Run(fmt.Sprintf("interactive=%v", interactive), func(t *testing.T) {
			env := newHookEnv(t)

			stdout, stderr := runRoot(t, interactive, "list", "--json")

			var specs []json.RawMessage
			if err := json.Unmarshal([]byte(stdout), &specs); err != nil {
				t.Fatalf("stdout is not pure JSON: %v (%q)", err, stdout)
			}
			if _, err := os.Stat(env.skillPath()); err != nil {
				t.Fatalf("expected skills auto-installed: %v", err)
			}
			if _, err := os.Stat(env.statePath()); err != nil {
				t.Fatalf("expected state marker: %v", err)
			}
			hasNotice := strings.Contains(stderr, "installed skills for claude")
			if hasNotice != interactive {
				t.Fatalf("notice on stderr = %v, want %v (%q)", hasNotice, interactive, stderr)
			}
		})
	}
}

func TestTUILaunchAutoInstallsSkills(t *testing.T) {
	env := newHookEnv(t)

	runRoot(t, true)

	if _, err := os.Stat(env.skillPath()); err != nil {
		t.Fatalf("expected skills auto-installed before TUI: %v", err)
	}
}

func TestAutoInstallDisabledTouchesNoSkillDirectories(t *testing.T) {
	cases := map[string]func(t *testing.T, env hookEnv){
		"env": func(t *testing.T, _ hookEnv) {
			t.Setenv("RIO_NO_AUTO_SKILLS", "1")
		},
		"config": func(t *testing.T, env hookEnv) {
			cfgPath := filepath.Join(env.configDir, "rio", "config.json")
			if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
				t.Fatalf("mkdir config: %v", err)
			}
			if err := os.WriteFile(cfgPath, []byte(`{"auto_install_skills": false}`), 0o644); err != nil {
				t.Fatalf("write config: %v", err)
			}
		},
	}
	for name, disable := range cases {
		t.Run(name, func(t *testing.T) {
			env := newHookEnv(t)
			disable(t, env)

			_, stderr := runRoot(t, true, "list", "--json")

			assertNotExist(t, filepath.Join(env.home, ".claude", "skills"))
			assertNotExist(t, env.statePath())
			if stderr != "" {
				t.Fatalf("expected no notice, got %q", stderr)
			}
		})
	}
}

func TestSkillsUninstallNeverAutoInstalls(t *testing.T) {
	env := newHookEnv(t)

	runRoot(t, true, "skills", "uninstall")

	assertNotExist(t, filepath.Join(env.home, ".claude", "skills"))
	assertNotExist(t, env.statePath())
}

func TestUnwritableHomeWarnsWithoutFailingCommand(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	env := newHookEnv(t)
	claudeDir := filepath.Join(env.home, ".claude")
	if err := os.Chmod(claudeDir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(claudeDir, 0o755); err != nil {
			t.Errorf("restore permissions: %v", err)
		}
	})

	stdout, stderr := runRoot(t, false, "list", "--json")

	if !json.Valid([]byte(stdout)) {
		t.Fatalf("stdout is not pure JSON: %q", stdout)
	}
	if !strings.Contains(stderr, "warning: skill auto-install skipped") {
		t.Fatalf("expected warning on stderr, got %q", stderr)
	}
}
