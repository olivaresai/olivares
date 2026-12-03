// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package agenttoolsapi

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// trackGroup records a process group this module started (a model server, native Ollama), by
// the name its row shows, until its watcher has killed the whole group.
func (m *Module) trackGroup(pgid int, name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.groups == nil {
		m.groups = map[int]string{}
	}
	m.groups[pgid] = name
}

// untrackGroup forgets a group its watcher has killed.
func (m *Module) untrackGroup(pgid int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.groups, pgid)
}

// CloseWithin is Close bounded by ctx. A model server is given ollamaStopGrace after SIGTERM
// before its watcher kills its group, which can be longer than the caller's bound; the watcher
// would then die with the engine and leave the group running wherever the service manager does
// not end the leftovers (OpenRC, launchd, a shell). So when ctx ends first, CloseWithin sends
// SIGKILL to every process group the module still tracks and returns an error naming each one.
func (m *Module) CloseWithin(ctx context.Context) error {
	closed := make(chan struct{})
	go func() {
		m.Close()
		close(closed)
	}()
	select {
	case <-closed:
		return nil
	case <-ctx.Done():
	}
	select {
	case <-closed:
		return nil
	default:
	}
	killed := m.killGroups()
	if len(killed) == 0 {
		return fmt.Errorf("the agent tools did not stop within the stop bound: %w", ctx.Err())
	}
	return fmt.Errorf("the agent tools did not stop within the stop bound: %w; killed the process groups still running: %s",
		ctx.Err(), strings.Join(killed, ", "))
}

// killGroups sends SIGKILL to every tracked process group, and names each one it reached.
func (m *Module) killGroups() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var killed []string
	for pgid, name := range m.groups {
		if err := syscall.Kill(-pgid, syscall.SIGKILL); err == nil {
			killed = append(killed, name+" (process group "+strconv.Itoa(pgid)+")")
		}
	}
	slices.Sort(killed)
	return killed
}
