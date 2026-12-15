package tui

import (
	"context"
	"path/filepath"

	"github.com/KKogaa/rio/internal/env"
	"github.com/KKogaa/rio/internal/store"
	tea "github.com/charmbracelet/bubbletea"
)

// WithStore persists request edits and server overrides. A non-nil openErr means
// the store cannot persist, and the workbench says so.
func WithStore(st *store.Store, openErr error) Option {
	return func(m *Model) {
		m.store = st
		if openErr != nil {
			m.unsaved = true
			m.setStatus("edits won't persist: "+openErr.Error(), true)
		}
	}
}

type storeLoadedMsg struct {
	overrides []store.Override
	servers   map[string]string
	envs      []env.Environment
	activeEnv string
	err       error
}

type storeFailedMsg struct {
	err error
}

// storeProject scopes saved overlays to one specs directory.
func storeProject(specsDir string) string {
	abs, err := filepath.Abs(specsDir)
	if err != nil {
		return filepath.Clean(specsDir)
	}
	return abs
}

func (m Model) loadStoreCmd() tea.Cmd {
	if m.store == nil {
		return nil
	}
	st, project, timeout := m.store, storeProject(m.specsDir), m.timeout
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		overrides, err := st.Overrides(ctx, project)
		if err != nil {
			return storeLoadedMsg{err: err}
		}
		servers, err := st.DocServers(ctx, project)
		if err != nil {
			return storeLoadedMsg{err: err}
		}
		envs, err := st.Environments(ctx, project)
		if err != nil {
			return storeLoadedMsg{err: err}
		}
		active, err := st.ActiveEnvironment(ctx, project)
		return storeLoadedMsg{overrides: overrides, servers: servers, envs: envs, activeEnv: active, err: err}
	}
}

func (m Model) writeStoreCmd(write func(ctx context.Context, st *store.Store, project string) error) tea.Cmd {
	if m.store == nil {
		return nil
	}
	st, project, timeout := m.store, storeProject(m.specsDir), m.timeout
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := write(ctx, st, project); err != nil {
			return storeFailedMsg{err: err}
		}
		return nil
	}
}

func (m Model) saveOverrideCmd(o store.Override) tea.Cmd {
	return m.writeStoreCmd(func(ctx context.Context, st *store.Store, project string) error {
		return st.PutOverride(ctx, project, o)
	})
}

func (m Model) deleteOverrideCmd(opKey, caseName string) tea.Cmd {
	return m.writeStoreCmd(func(ctx context.Context, st *store.Store, project string) error {
		return st.DeleteOverride(ctx, project, opKey, caseName)
	})
}

func (m Model) deleteServerCmd(docLabel string) tea.Cmd {
	return m.writeStoreCmd(func(ctx context.Context, st *store.Store, project string) error {
		return st.DeleteDocServer(ctx, project, docLabel)
	})
}

func (m Model) saveServerCmd(docLabel, server string) tea.Cmd {
	return m.writeStoreCmd(func(ctx context.Context, st *store.Store, project string) error {
		return st.PutDocServer(ctx, project, docLabel, server)
	})
}

// handleStoreLoaded merges saved overlays without replacing edits made since startup.
func (m Model) handleStoreLoaded(msg storeLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.setStatus("could not load saved edits: "+msg.err.Error(), true)
		return m, nil
	}
	m.restoreOverrides(msg.overrides)
	m.restoreServers(msg.servers)
	m = m.restoreEnvironments(msg.envs, msg.activeEnv)
	m.syncSelectedContent(false)
	return m, nil
}

func (m Model) restoreOverrides(saved []store.Override) {
	for _, o := range saved {
		k := overrideKey(o.OpKey, o.Case)
		if _, ok := m.overrides[k]; !ok {
			m.overrides[k] = o
		}
	}
}

func (m Model) restoreServers(saved map[string]string) {
	for docLabel, server := range saved {
		if _, ok := m.sessionServers[docLabel]; !ok {
			m.sessionServers[docLabel] = server
		}
	}
}
