// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/olivaresai/olivares/core/model"
)

// A SESSION THAT KEEPS NO TURNS (remote control: the engine bridges no input, so it sees no
// turn) ships by the same rule as any other (run_ship_own.go), with its whole life as its
// turns: a window opens when the session goes live, with a snapshot of the folder, and closes
// at each ship (which opens the next, from the same snapshot) and when the session ends.
// What changed in a window, with no other writer of the folder in it, is the session's.
// A window a restart or a failed snapshot left without its end proves nothing: what changed
// in it is not known to be the session's. A session started before 1.0.2 has no window.

const shipWindowsFile = "windows.json"

// shipWindowCloseBound bounds the snapshot that closes a window as its session ends.
const shipWindowCloseBound = 2 * time.Minute

// shipWindow is one window of a session that keeps no turns: the folder as it opened (Start,
// at StartedAt) and as it closed (Left, at LeftAt); Ended without Left is a window that
// closed with nothing kept.
type shipWindow struct {
	Start     string `json:"start"`
	StartedAt string `json:"started_at"`
	Left      string `json:"left,omitempty"`
	LeftAt    string `json:"left_at,omitempty"`
	Ended     bool   `json:"ended,omitempty"`
}

func readShipWindows(dir string) ([]shipWindow, error) {
	raw, err := os.ReadFile(filepath.Join(dir, shipWindowsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []shipWindow
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func writeShipWindows(dir string, windows []shipWindow) error {
	raw, err := json.Marshal(windows)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, shipWindowsFile+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, shipWindowsFile))
}

// keepsNoTurns reports a session whose turns the engine does not see.
func keepsNoTurns(t Transport) bool { return t == TransportRemoteControl }

// openShipWindow opens the window of a session that keeps no turns as it goes live. A window
// still open from before (the engine stopped, or the session was resumed) is closed with
// nothing kept: what changed in it, and since, is not known. It runs inline (bounded by
// checkpointDeadline) so the start record exists before the session starts changing files.
func (m *Module) openShipWindow(lr *liveRun) {
	if lr == nil || lr.context == nil || !keepsNoTurns(lr.transport) {
		return
	}
	ctx, cancel := context.WithTimeout(lr.context, checkpointDeadline)
	defer cancel()
	if ctx.Err() != nil || m.runtimeData(ctx) == nil {
		return
	}
	dir, err := m.checkpointRunDir(lr.tenant, lr.runRef)
	if err != nil {
		return
	}
	began := m.now()
	tree, _, err := m.snapshotNow(ctx, lr.tenant, lr.runRef, dir)
	if err != nil {
		m.warnf("sessions: the folder as a remote-control session started was not kept; its changes will not be known as its own", "run_ref", lr.runRef, "error", err)
		return
	}
	err = m.updateShipWindows(ctx, lr.tenant, lr.runRef, dir, func(w []shipWindow) []shipWindow {
		if n := len(w); n > 0 && w[n-1].Left == "" {
			w[n-1].Ended = true
		}
		return append(w, shipWindow{Start: tree, StartedAt: began.UTC().Format(time.RFC3339Nano)})
	})
	if err != nil {
		m.warnf("sessions: the window of a remote-control session was not opened", "run_ref", lr.runRef, "error", err)
	}
}

// closeShipWindow closes the open window of a session that keeps no turns as it ends, with
// the folder as the session left it. It runs inline in finalize so the window is closed
// before the session reports stopped.
func (m *Module) closeShipWindow(lr *liveRun) {
	if lr == nil || !keepsNoTurns(lr.transport) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), shipWindowCloseBound)
	defer cancel()
	if m.runtimeData(ctx) == nil {
		return
	}
	dir, err := m.checkpointRunDir(lr.tenant, lr.runRef)
	if err != nil {
		return
	}
	tree, at, snapErr := m.snapshotNow(ctx, lr.tenant, lr.runRef, dir)
	err = m.updateShipWindows(ctx, lr.tenant, lr.runRef, dir, func(w []shipWindow) []shipWindow {
		if n := len(w); n > 0 && w[n-1].Left == "" && !w[n-1].Ended {
			if snapErr == nil {
				w[n-1].Left, w[n-1].LeftAt = tree, at
			}
			w[n-1].Ended = true
		}
		return w
	})
	if err != nil {
		m.warnf("sessions: the window of a remote-control session was not closed", "run_ref", lr.runRef, "error", err)
	}
}

// shipNextWindow closes the open window at the snapshot a ship judged (tree, at) and opens
// the next one from it.
func (m *Module) shipNextWindow(ctx context.Context, tenant model.TenantID, runRef, dir, tree string, at time.Time) error {
	stamp := at.UTC().Format(time.RFC3339Nano)
	return m.updateShipWindows(ctx, tenant, runRef, dir, func(w []shipWindow) []shipWindow {
		n := len(w)
		if n == 0 || w[n-1].Left != "" || w[n-1].Ended {
			return w // no open window: nothing was the session's, nothing opens
		}
		w[n-1].Left, w[n-1].LeftAt = tree, stamp
		return append(w, shipWindow{Start: tree, StartedAt: stamp})
	})
}

func (m *Module) updateShipWindows(ctx context.Context, tenant model.TenantID, runRef, dir string, change func([]shipWindow) []shipWindow) error {
	release, err := m.rt.lockRunContext(ctx, checkpointTurnsKey(tenant, runRef))
	if err != nil {
		return err
	}
	defer release()
	windows, err := readShipWindows(dir)
	if err != nil {
		return err
	}
	return writeShipWindows(dir, change(windows))
}

// windowRecords are the windows of a session that keeps no turns as the judgment reads turns:
// the open one, while the session is live, closes at now (the snapshot the judgment took, at
// nowAt).
func windowRecords(windows []shipWindow, now string, nowAt time.Time, live bool) []checkpointTurn {
	out := make([]checkpointTurn, 0, len(windows))
	for i, w := range windows {
		t := checkpointTurn{Seq: i + 1, Start: w.Start, At: w.StartedAt, StartedAt: w.StartedAt, Left: w.Left, LeftAt: w.LeftAt}
		if t.Left == "" && !w.Ended && live && i == len(windows)-1 {
			t.Left, t.LeftAt = now, nowAt.UTC().Format(time.RFC3339Nano)
		}
		out = append(out, t)
	}
	return out
}
