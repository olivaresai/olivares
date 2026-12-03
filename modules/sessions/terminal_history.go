// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// terminal_history.go keeps a terminal's output history at rest, so the person finds it again
// after the engine restarts; the shell does not survive the restart. It is kept the way the
// engine keeps what it holds for a session outside its folder (run_attachment.go,
// run_checkpoints.go): a plain file only the engine's user reads, under the data directory, per
// tenant, at <root>/<tenant>/<terminal>, unencrypted as a session's transcript is.
//
// Writes are batched: a terminal that printed something is written every terminalFlushInterval
// and once more when the engine stops cleanly, so a kill -9 may lose the last seconds of output.
// The file goes when its terminal ends any other way: closed, exited, its folder removed, its
// person's access revoked. At the next start every file is a terminal that ended with the restart:
// listed as ended, read only by its person through the same check as a live one, and removed when
// they close it, its folder is removed, a request of theirs proves their access gone, or seven
// days after it ended.
//
// ponytail: each write replaces the whole history (up to 9 MiB) and the files are bounded per
// terminal, not by the host-wide memory budget; ended terminals of repeated restarts add up for
// seven days. Upgrade trigger: a host whose terminals keep printing at full history, or whose
// disk the histories fill: append to the file between compactions, and a disk budget.
const (
	terminalFlushInterval = 5 * time.Second
	// terminalRestoredFor is how long a terminal that ended with a restart is kept.
	terminalRestoredFor = 7 * 24 * time.Hour
	// terminalRestartReason is what the stream and the list say ended a restored terminal.
	terminalRestartReason = "the server restarted"
	// terminalHistoryHeaderBytes bounds the first line of a history file.
	terminalHistoryHeaderBytes = 4 << 10
)

// WithTerminalHistoryRoot sets where terminal histories are kept across a restart. Unset, a
// terminal's history lives only as long as the engine process.
func WithTerminalHistoryRoot(dir string) Option {
	return func(m *Module) {
		if filepath.IsAbs(dir) {
			m.terminals.root = filepath.Clean(dir)
		}
	}
}

// terminalHistoryHeader is the first line of a history file: who the terminal is, the rest of
// the file is its output from Base on.
type terminalHistoryHeader struct {
	FolderID    model.ID  `json:"folder_id"`
	FolderRef   string    `json:"folder_ref"`
	Session     string    `json:"session,omitempty"`
	Actor       string    `json:"actor"`
	Kind        string    `json:"kind"`
	Started     time.Time `json:"started"`
	Shell       string    `json:"shell"`
	Confinement string    `json:"confinement"`
	// ConfinementReason is the confinement's reason; a history kept before it was recorded has none.
	ConfinementReason string `json:"confinement_reason,omitempty"`
	Base              uint64 `json:"base"`
}

// flushEvery writes the history of t every d while output arrives; stop ends it and returns
// when no write is under way, so nothing writes the file after the caller removes it.
func (t *terminal) flushEvery(d time.Duration) (stop func()) {
	if t.m.terminals.root == "" {
		return func() {}
	}
	quit, exited := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(exited)
		tick := time.NewTicker(d)
		defer tick.Stop()
		for {
			select {
			case <-quit:
				return
			case <-tick.C:
				t.persist(false)
			}
		}
	}()
	return func() { close(quit); <-exited }
}

// persist writes the history of t when output arrived since the last write, or always when
// force is set. A failure is logged: the live terminal does not depend on it.
func (t *terminal) persist(force bool) {
	root := t.m.terminals.root
	if root == "" {
		return
	}
	t.mu.Lock()
	if !t.dirty && !force {
		t.mu.Unlock()
		return
	}
	t.dirty = false
	hdr := terminalHistoryHeader{FolderID: t.folderID, FolderRef: t.folderRef, Session: t.session, Actor: t.who.Actor, Kind: t.who.Kind,
		Started: t.started, Shell: t.shell, Confinement: string(t.confinement.Mode), ConfinementReason: t.confinement.Reason, Base: t.base}
	data := bytes.Clone(t.buf)
	t.mu.Unlock()
	if err := writeTerminalHistory(root, t.tenant, t.id, hdr, data); err != nil {
		t.m.warnf("sessions: a terminal's history could not be kept for a restart", "terminal", t.id, "err", redactErr(err))
	}
}

// writeTerminalHistory replaces the file whole: synced before the rename, so a crash leaves the
// last history or the new one, never a torn file.
func writeTerminalHistory(root string, tenant model.TenantID, id string, hdr terminalHistoryHeader, data []byte) error {
	path, err := runDirUnder(root, tenant, id)
	if err != nil {
		return err
	}
	head, err := json.Marshal(hdr)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	_, _ = w.Write(head)
	_ = w.WriteByte('\n')
	_, _ = w.Write(data)
	if err = w.Flush(); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

// forget removes the history of t at rest.
func (h *terminalHub) forget(t *terminal) {
	if h.root == "" {
		return
	}
	path, err := runDirUnder(h.root, t.tenant, t.id)
	if err == nil {
		err = os.Remove(path)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.m.warnf("sessions: a terminal's history could not be removed", "terminal", t.id, "err", redactErr(err))
	}
}

// restoreTerminals reads back the histories a stopped engine kept, each as a terminal that
// ended with the restart, and removes those that ended seven days ago or more.
func (m *Module) restoreTerminals() {
	root := m.terminals.root
	if root == "" {
		return
	}
	tenants, err := os.ReadDir(root)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			m.warnf("sessions: terminal histories could not be read", "err", redactErr(err))
		}
		return
	}
	// Collect what is on disk first, without reading any history: a file that ended seven
	// days ago or more goes, the rest are restored newest first, one at a time.
	type kept struct {
		path, id string
		tenant   model.TenantID
		ended    time.Time
	}
	var all []kept
	for _, td := range tenants {
		if !td.IsDir() {
			continue
		}
		dir := filepath.Join(root, td.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			m.warnf("sessions: terminal histories could not be read", "err", redactErr(err))
			continue
		}
		for _, f := range files {
			path := filepath.Join(dir, f.Name())
			if id, err := hex.DecodeString(f.Name()); err != nil || len(id) != 16 || !f.Type().IsRegular() {
				if strings.HasSuffix(f.Name(), ".tmp") {
					_ = os.Remove(path) // a write a crash interrupted
				}
				continue
			}
			info, err := f.Info()
			if err != nil {
				continue
			}
			// The file's last write is when the terminal ended; nothing changes it after the restart.
			if terminalRestoredFor-time.Since(info.ModTime()) <= 0 {
				_ = os.Remove(path)
				continue
			}
			all = append(all, kept{path: path, id: f.Name(), tenant: model.TenantID(td.Name()), ended: info.ModTime()})
		}
	}
	slices.SortFunc(all, func(a, b kept) int { return b.ended.Compare(a.ended) })
	for i, k := range all {
		t, ended, err := m.loadTerminal(k.path, k.tenant, k.id)
		if err != nil {
			m.warnf("sessions: a terminal history could not be read; it is removed", "terminal", k.id, "err", redactErr(err))
			_ = os.Remove(k.path)
			continue
		}
		if !m.terminals.restore(t) {
			continue
		}
		// The budget holds while restoring, not after: the histories already restored are cut
		// to their tails before the next file is read, so the peak is the budget and one file.
		// What does not fit even as tails is left on disk, not restored; the next start, or the
		// seven days, decide it.
		m.terminals.trim()
		if m.terminals.used.Load() > m.terminals.budgetBytes() {
			m.terminals.remove(t)
			m.warnf("sessions: terminal histories past the host budget were left at rest", "left", len(all)-i)
			return
		}
		t.mu.Lock()
		t.expiry = time.AfterFunc(terminalRestoredFor-time.Since(ended), func() { t.close("expired") })
		t.mu.Unlock()
	}
}

// loadTerminal is the terminal a history file keeps, ended, and when it ended: the file's last
// write, which nothing changes after the restart.
func (m *Module) loadTerminal(path string, tenant model.TenantID, id string) (*terminal, time.Time, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	r := bufio.NewReaderSize(io.LimitReader(f, terminalHistoryHeaderBytes+terminalReplayBytes+terminalReplaySlackBytes+terminalChunkBytes), terminalHistoryHeaderBytes)
	head, err := r.ReadSlice('\n')
	if err != nil {
		return nil, time.Time{}, errors.New("no header line: " + err.Error())
	}
	var hdr terminalHistoryHeader
	if err := json.Unmarshal(head, &hdr); err != nil {
		return nil, time.Time{}, err
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, time.Time{}, err
	}
	t := &terminal{
		m: m, id: id, tenant: tenant, folderID: hdr.FolderID, folderRef: hdr.FolderRef, session: hdr.Session,
		who: terminalWho{Actor: hdr.Actor, Kind: hdr.Kind}, started: hdr.Started, shell: hdr.Shell,
		confinement: confine.State{Mode: confine.Mode(hdr.Confinement), Reason: hdr.ConfinementReason}, restored: true,
		buf: data, base: hdr.Base, lines: bytes.Count(data, []byte{'\n'}),
		exited: true, exitCode: -1, changed: make(chan struct{}), doneCh: make(chan struct{}),
		release: func() {},
	}
	var once sync.Once
	t.cancel = func() { once.Do(t.endRestored) }
	if len(t.buf) > terminalReplayBytes || t.lines > terminalReplayLines {
		t.compactTo(terminalReplayBytes, terminalReplayLines)
	}
	return t, info.ModTime(), nil
}

// endRestored removes a terminal that ended with a restart. A clean stop keeps its history at
// rest for the next start; any other end removes it.
func (t *terminal) endRestored() {
	t.m.terminals.remove(t)
	// The expiry closure holds the terminal and its history; an ended terminal does not wait for it.
	t.mu.Lock()
	if t.expiry != nil {
		t.expiry.Stop()
	}
	t.mu.Unlock()
	if t.closeReason() != "shutdown" {
		t.m.terminals.forget(t)
	}
	close(t.doneCh)
}
