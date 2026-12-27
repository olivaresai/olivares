// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"

	coreconfine "github.com/olivaresai/olivares/core/runtime/confine"
)

// engineStartRecordName is the data directory's record of the binary the engine's last start ran
// (engineUpdateWindow).
const engineStartRecordName = "engine-start.json"

// engineStartRecord names a binary by what an update changes: the file (device, inode, size and
// change time) and the version it reports. Server is the host that ran it: servers that share the
// data directory share the record.
type engineStartRecord struct {
	Version string `json:"version"`
	Dev     uint64 `json:"dev"`
	Ino     uint64 `json:"ino"`
	Size    int64  `json:"size"`
	Ctime   int64  `json:"ctime_ns"`
	Server  string `json:"server,omitempty"`
}

// engineUpdateWindow is the span in which an engine an update outlived ran on while the new
// binary was at its path: from the moment the update put that file there (its change time) to
// now, this engine's start. It is given only when this start follows an update: the binary the
// previous start recorded in dataDir is not this one (or none is recorded, as after a release
// that kept no record). It then records this binary. A record that cannot be read or written is
// logged; the window stays as the record says. The record of another server says nothing of an
// update here, so it gives no window.
func engineUpdateWindow(dataDir string, now time.Time, log *slog.Logger) (from, to time.Time) {
	self, err := coreconfine.SelfImage()
	if err != nil {
		return time.Time{}, time.Time{}
	}
	image, err := os.Stat(self)
	if err != nil {
		return time.Time{}, time.Time{}
	}
	st, ok := image.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, time.Time{}
	}
	current := engineStartRecord{Version: version, Dev: uint64(st.Dev), Ino: st.Ino, Size: st.Size, Ctime: st.Ctim.Nano()}
	current.Server, _ = os.Hostname()
	path := filepath.Join(dataDir, engineStartRecordName)
	var previous engineStartRecord
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		from = time.Unix(0, current.Ctime)
	case err != nil:
		log.Warn("the record of the engine's previous start cannot be read; launches that failed during an update are not asked again", "path", path, "err", err)
		return time.Time{}, time.Time{}
	default:
		unread := json.Unmarshal(raw, &previous) != nil
		here := previous
		here.Server = current.Server // an engine before the record named its server wrote it here
		if unread || here != current && (previous.Server == "" || previous.Server == current.Server) {
			from = time.Unix(0, current.Ctime)
		}
	}
	if previous != current {
		body, _ := json.Marshal(current)
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, append(body, '\n'), 0o600); err != nil {
			log.Warn("the record of this engine's start cannot be written; the next start takes it for one after an update", "path", path, "err", err)
		} else if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			log.Warn("the record of this engine's start cannot be written; the next start takes it for one after an update", "path", path, "err", err)
		}
	}
	if from.IsZero() || !now.After(from) {
		return time.Time{}, time.Time{}
	}
	return from, now
}
