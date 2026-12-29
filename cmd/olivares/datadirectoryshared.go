// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// The servers of one database share one data directory: it holds what the database does not, such as
// people's files, transcripts, the tools' sign-ins and keys. The deployment settings record names the
// data directory of the server that leads, by an identity kept in that directory, so a server that has
// another one says so: in its log, its public status and olivares doctor. Nothing is refused for it.

// dataDirectoryIDFile holds the identity of a data directory, made once.
const dataDirectoryIDFile = "data-directory-id"

// dataDirectoryGuide is where the shared data directory is explained.
const dataDirectoryGuide = "https://docs.olivares.ai/how-to/high-availability/#the-data-directory"

// dataDirectoryRecord names the data directory of the server that leads, or led last.
type dataDirectoryRecord struct {
	ID     string `json:"id"`
	Server string `json:"server,omitempty"` // the server that recorded it: another one may lead with it now
}

// dataDirectoryLook is how often a server compares its data directory with the record: one that stands
// by is not told that another server took over from a third.
const dataDirectoryLook = 10 * time.Minute

// dataDirectoryWaiter is what the sessions module says of the lock of the data directory.
type dataDirectoryWaiter interface {
	WaitsForDataDirectory() (server string, why error)
}

// dataDirectoryWatch compares this server's data directory with the record's.
type dataDirectoryWatch struct {
	settings *productSettings
	leader   store.LeaderElector
	sessions dataDirectoryWaiter // nil when it does not run
	server   string
	// restored: this start follows a restore, which brings the files and no identity.
	restored bool
	log      *slog.Logger
	apart    atomic.Bool
	led      bool // whether it led at the last look
	told     bool // whether the log has said it since then
}

// newDataDirectoryWatch is nil where the store elects nobody: that server is on its own.
func newDataDirectoryWatch(settings *productSettings, leader store.LeaderElector, mod *sessions.Module, log *slog.Logger) *dataDirectoryWatch {
	if _, elects := leader.(store.LeadershipWatcher); !elects || strings.TrimSpace(settings.dataDir) == "" {
		return nil
	}
	server, _ := os.Hostname()
	_, err := os.Lstat(filepath.Join(settings.dataDir, dr.RestoredSessionsMarker))
	w := &dataDirectoryWatch{settings: settings, leader: leader, server: server, restored: err == nil, log: log}
	if mod != nil {
		w.sessions = mod
	}
	return w
}

// notice is api.Options.DataDirectory.
func (w *dataDirectoryWatch) notice() api.DataDirectoryNotice {
	if w == nil {
		return ""
	}
	if w.sessions != nil {
		switch _, why := w.sessions.WaitsForDataDirectory(); {
		case errors.Is(why, confine.ErrChildTempHeld):
			return api.DataDirectoryInUse
		case errors.Is(why, sessions.ErrStorageSilent):
			return api.DataDirectorySilent
		case why != nil:
			return api.DataDirectoryUnlocked
		}
	}
	if w.apart.Load() {
		return api.DataDirectoryApart
	}
	return ""
}

// run looks when this server takes over or loses the lead, and now and then.
func (w *dataDirectoryWatch) run(ctx context.Context) {
	if w == nil {
		return
	}
	changes, stop := leadershipChanges(w.leader)
	defer stop()
	for {
		if err := w.look(ctx); err != nil && ctx.Err() == nil {
			w.log.Debug("data directory: this server could not compare its data directory with the deployment settings", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-changes:
		case <-time.After(dataDirectoryLook):
		}
	}
}

// look compares the two. The server that leads then puts its own in the record, and goes on saying
// that the server before it had another until it starts again.
func (w *dataDirectoryWatch) look(ctx context.Context) error {
	id, err := dataDirectoryID(w.settings.dataDir)
	if err != nil {
		return err
	}
	leads := w.leader.Active()
	if leads {
		drainActivationAuditJournal(ctx, w.settings.st, w.settings.dataDir, w.log)
	}
	if leads != w.led {
		w.led, w.told = leads, false
	}
	doc, _, err := w.settings.load(ctx)
	if err != nil {
		return err
	}
	known := doc.DataDirectory
	if known != nil && known.ID == id {
		w.restored = false // the record names the restored directory: what another server does later is no restore
		if known.Server != w.server {
			w.apart.Store(false)
		}
		return nil
	}
	if leads {
		if err := w.record(ctx, id, known); err != nil {
			return err
		}
		if w.restored {
			w.restored = false
			return nil
		}
	}
	if known == nil {
		return nil
	}
	w.apart.Store(true)
	if w.told {
		return nil
	}
	w.told = true
	if leads {
		w.log.Warn("data directory: this server leads, and its data directory is not the one of the server that led before it: files, transcripts, tool sign-ins and keys kept there are missing here. The servers of one database share one data directory.",
			"recorded_by", known.Server, "guide", dataDirectoryGuide)
	} else {
		w.log.Warn("data directory: this server stands by, and its data directory is not the one of the server that leads: after a failover, files, transcripts, tool sign-ins and keys kept there are missing here. The servers of one database share one data directory.",
			"recorded_by", known.Server, "guide", dataDirectoryGuide)
	}
	return nil
}

// restoredRunsStopped removes the marker of a restore, when no session it brought back is open. It puts this
// data directory in the record first: a start that restarts itself before it serves finds no marker the
// second time, and would say that the files the restore brought are missing.
func (w *dataDirectoryWatch) restoredRunsStopped(ctx context.Context, marker string, log *slog.Logger) {
	if err := w.recordRestored(ctx); err != nil && log != nil {
		log.Warn("data directory: the deployment settings do not name the restored data directory yet; until the next start this server may say that files are missing here", "err", err)
	}
	if err := os.Remove(marker); err != nil && !errors.Is(err, fs.ErrNotExist) && log != nil {
		log.Warn("dr: the restored sessions are stopped but the restore's marker could not be removed; the next start stops what is open again", "err", err)
	}
}

func (w *dataDirectoryWatch) recordRestored(ctx context.Context) error {
	if w == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	id, err := dataDirectoryID(w.settings.dataDir)
	if err != nil {
		return err
	}
	doc, _, err := w.settings.load(ctx)
	if err != nil || (doc.DataDirectory != nil && doc.DataDirectory.ID == id) {
		return err
	}
	return w.record(ctx, id, doc.DataDirectory)
}

func (w *dataDirectoryWatch) record(ctx context.Context, id string, known *dataDirectoryRecord) error {
	actor, err := auth.NewSystemOperator("boot/data-directory", "record which data directory the server that leads has")
	if err != nil {
		return err
	}
	meta := map[string]any{"server": w.server}
	if known != nil {
		meta["previous_server"] = known.Server
	}
	return w.settings.update(ctx, actor, "deployment.settings.data_directory", meta, func(doc *productSettingsDoc) {
		doc.DataDirectory = &dataDirectoryRecord{ID: id, Server: w.server}
	})
}

// dataDirectoryID is the identity of dataDir, made on the first call. Servers that start together on
// one data directory keep the same one: the file is linked into place, which one of them does.
func dataDirectoryID(dataDir string) (string, error) {
	path := filepath.Join(dataDir, dataDirectoryIDFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := createDataDirectoryID(path); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(raw))
	if _, err := model.ParseID(id); err != nil {
		return "", fmt.Errorf("%s holds no identity; remove it, and the engine makes another", path)
	}
	return id, nil
}

func createDataDirectoryID(path string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+dataDirectoryIDFile+".*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // best-effort cleanup of the staging file
	_, err = tmp.WriteString(model.NewID().String() + "\n")
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Link(tmp.Name(), path)
}

// leadershipChanges says on its channel that this server may have begun or ceased to lead. The channel
// never says it where the store elects nobody.
func leadershipChanges(leader store.LeaderElector) (<-chan struct{}, func()) {
	changes := make(chan struct{}, 1)
	watcher, ok := leader.(store.LeadershipWatcher)
	if !ok {
		return changes, func() {}
	}
	return changes, watcher.WatchLeadership(func(store.Leadership) {
		select {
		case changes <- struct{}{}:
		default:
		}
	})
}
