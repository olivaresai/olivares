// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/dr"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// electedByTest is a store's elector that leads when the test says so.
type electedByTest struct {
	store.LeaderElector
	leads bool
}

func (e *electedByTest) Active() bool                                  { return e.leads }
func (e *electedByTest) WatchLeadership(func(store.Leadership)) func() { return func() {} }

// The servers of one database are meant to share one data directory. One that has another says so,
// whether it stands by or leads, and one that shares it says nothing.
func TestAServerSaysThatItsDataDirectoryIsNotTheOneOfTheServerThatLeads(t *testing.T) {
	eng, settings := bootForSettings(t)
	if _, err := settings.SaveSessionIdleSettings(t.Context(), operator(t), api.SessionIdleSettings{IdleStopMinutes: 6}); err != nil {
		t.Fatal(err)
	}
	var said bytes.Buffer
	log := slog.New(slog.NewTextHandler(&said, nil))
	server := func(name, dir string, leads bool) *dataDirectoryWatch {
		t.Helper()
		w := newDataDirectoryWatch(newProductSettings(eng.store, dir), &electedByTest{eng.store.Leader(), leads}, nil, log)
		if w == nil {
			t.Fatal("a server whose store elects compares nothing")
		}
		w.server = name
		return w
	}
	check := func(when string, w *dataDirectoryWatch, want api.DataDirectoryNotice, logged ...string) {
		t.Helper()
		said.Reset()
		if err := w.look(t.Context()); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if got := w.notice(); got != want {
			t.Errorf("%s: notice %q, want %q", when, got, want)
		}
		if len(logged) == 0 && said.Len() != 0 {
			t.Errorf("%s: logged %s", when, said.String())
		}
		for _, text := range logged {
			if !strings.Contains(said.String(), text) {
				t.Errorf("%s: the log does not say %q: %s", when, text, said.String())
			}
		}
	}
	lead := func(w *dataDirectoryWatch, leads bool) { w.leader.(*electedByTest).leads = leads }

	one, two := t.TempDir(), t.TempDir()
	a, b := server("a", one, true), server("b", two, false)
	check("the first server that leads", a, "")
	check("a server that stands by on the same directory", server("c", one, false), "")
	check("a server that stands by on another directory", b, api.DataDirectoryApart, "stands by", "recorded_by=a", "/#the-data-directory")
	check("the same server at its next look", b, api.DataDirectoryApart)

	lead(a, false)
	lead(b, true)
	check("a failover to another directory", b, api.DataDirectoryApart, "led before it", "recorded_by=a")
	check("the server that led before", a, api.DataDirectoryApart, "stands by", "recorded_by=b")
	check("the server that leads, later", b, api.DataDirectoryApart)

	check("the server that leads, started again", server("b", two, true), "")
	check("the other one, moved to that directory", server("a", two, true), "")

	// A restore brings the files, and the identity is new.
	restored := t.TempDir()
	if err := dr.MarkRestoredSessions(restored); err != nil {
		t.Fatal(err)
	}
	check("the first start after a restore", server("a", restored, true), "")
	check("a server that stands by on the restored directory", server("b", restored, false), "")
	check("a server that stands by on the directory from before", server("b", two, false), api.DataDirectoryApart, "recorded_by=a")

	if idle, err := settings.SessionIdleSettings(t.Context()); err != nil || idle.IdleStopMinutes != 6 {
		t.Errorf("the record lost another setting: session idle is %+v, %v; want 6 minutes", idle, err)
	}
}

// A start may restart itself before it serves, once it has stopped the sessions a restore brought back
// and removed the restore's marker. The person who restored must not read then that the files are gone,
// and a server whose files are really missing must still say so.
func TestAStartThatRestartsItselfAfterARestoreDoesNotSayThatFilesAreMissing(t *testing.T) {
	eng, _ := bootForSettings(t)
	var said bytes.Buffer
	log := slog.New(slog.NewTextHandler(&said, nil))
	start := func(name, dir string, leads bool) *dataDirectoryWatch {
		t.Helper()
		w := newDataDirectoryWatch(newProductSettings(eng.store, dir), &electedByTest{eng.store.Leader(), leads}, nil, log)
		if w == nil {
			t.Fatal("a server whose store elects compares nothing")
		}
		w.server = name
		return w
	}
	look := func(when string, w *dataDirectoryWatch, want api.DataDirectoryNotice, logged string) {
		t.Helper()
		said.Reset()
		if err := w.look(t.Context()); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if got := w.notice(); got != want {
			t.Errorf("%s: notice %q, want %q", when, got, want)
		}
		if (logged == "" && said.Len() != 0) || !strings.Contains(said.String(), logged) {
			t.Errorf("%s: want %q in the log, which says %q", when, logged, said.String())
		}
	}
	restore := func() (dir, marker string) {
		t.Helper()
		dir = t.TempDir()
		if err := dr.MarkRestoredSessions(dir); err != nil {
			t.Fatal(err)
		}
		return dir, filepath.Join(dir, dr.RestoredSessionsMarker)
	}
	const missing = "led before it"

	before := t.TempDir()
	look("the server that was backed up", start("a", before, true), "", "")

	dir, marker := restore()
	start("a", dir, true).restoredRunsStopped(t.Context(), marker, log) // and restarts itself before its first look
	if _, err := os.Lstat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the restore's marker is still there: %v", err)
	}
	look("the restored server, after it restarted itself", start("a", dir, true), "", "")
	look("the restored server, started again", start("a", dir, true), "", "")
	look("a server that stands by on the directory from before", start("b", before, false), api.DataDirectoryApart, "stands by")
	look("the same server, started again", start("b", before, false), api.DataDirectoryApart, "stands by")

	// Without a restart of its own, the sessions may be stopped before the first look.
	dir, marker = restore()
	restored := start("a", dir, true)
	restored.restoredRunsStopped(t.Context(), marker, log)
	look("the restored server, without a restart of its own", restored, "", "")

	// The restore excuses one directory, once. No other server's files are here.
	look("a server that leads with an empty directory", start("b", t.TempDir(), true), api.DataDirectoryApart, missing)
	restored.leader.(*electedByTest).leads = false
	look("the restored server, which stands by now", restored, api.DataDirectoryApart, "stands by")
	restored.leader.(*electedByTest).leads = true
	look("the restored server, which leads again after another directory", restored, api.DataDirectoryApart, missing)

	// A start that restarts itself before it serves, and restored nothing, says it once it serves.
	empty := t.TempDir()
	start("a", empty, true)
	look("a server without the files, after it restarted itself", start("a", empty, true), api.DataDirectoryApart, missing)
}

// waitsForDirectory is a sessions module that leads and has not the lock of the data directory yet.
type waitsForDirectory struct{ why error }

func (w waitsForDirectory) WaitsForDataDirectory() (string, error) { return "", w.why }

// A server that waits for the data directory blames another server only when one holds its lock: while
// the storage does not answer, or the lock cannot be taken, there may be none.
func TestAServerThatWaitsForItsDataDirectorySaysForWhat(t *testing.T) {
	for _, tc := range []struct {
		why  error
		want api.DataDirectoryNotice
	}{
		{confine.ErrChildTempHeld, api.DataDirectoryInUse},
		{sessions.ErrStorageSilent, api.DataDirectorySilent},
		{fs.ErrPermission, api.DataDirectoryUnlocked},
		{nil, api.DataDirectoryApart},
	} {
		w := &dataDirectoryWatch{sessions: waitsForDirectory{tc.why}}
		w.apart.Store(true) // the wait is what keeps sessions from starting
		if got := w.notice(); got != tc.want {
			t.Errorf("a wait because of %v: notice %q, want %q", tc.why, got, tc.want)
		}
	}
}

// ownDataEntries are the names in the data directory of which every server has its own when several
// servers share the rest: a local volume may cover them. What is there serves one process of one
// server and is worth nothing once that process has ended.
var ownDataEntries = []string{"tmp", "tool-tmp"}

// sharedDataEntries are the names every server must find as the one before it left them. That a backup
// leaves a name out says nothing here: it does not carry run, and the next server reads there which
// values the sessions of the one before it were given, to remove them from the tools' files.
var sharedDataEntries = []string{
	"profile-homes", toolLoginsDir, "tools", "tools.jobs", "session-skill-homes", drAccountsTree, "gitpublish", "skills",
	drActivationConfigTree, sessionCheckpointDirName, store.OutsideStoreDir, "session-cockpit", "model-servers", "ollama",
	"run", sessionWorkspaceDirName, sessionWorktreeDirName, sessionAttachmentDirName, sessionTerminalHistoryDirName,
	"backups", "ota", "connect", "public", "quickstart", "home", "claude-home", "podman-client",
}

// Every folder of the data directory a backup knows is one of the two. A new one is placed here before
// it ships: a folder every server needs, covered by a local volume, is lost at the next failover, and
// one server's temporary files, left in the shared directory, meet another server's.
func TestEveryFolderOfTheDataDirectoryIsSharedOrOfOneServer(t *testing.T) {
	known := slices.Concat(drDataTrees, slices.Collect(maps.Keys(drSkippedTreeReasons)))
	for _, l := range drDataTreesLeftOut {
		known = append(known, l.name)
	}
	for _, name := range known {
		if slices.Contains(ownDataEntries, name) == slices.Contains(sharedDataEntries, name) {
			t.Errorf("%q is a folder of the data directory: say in one of ownDataEntries and sharedDataEntries whether servers that share a data directory share it", name)
		}
	}
	for _, name := range slices.Concat(ownDataEntries, sharedDataEntries) {
		if !slices.Contains(known, name) {
			t.Errorf("%q is no folder of the data directory a backup knows", name)
		}
	}
}

// A store that elects nobody has one server: there is nothing to compare.
func TestAServerOnItsOwnComparesNoDataDirectory(t *testing.T) {
	eng, settings := bootForSettings(t)
	w := newDataDirectoryWatch(settings, eng.store.Leader(), eng.sessionsMod, slog.Default())
	if w != nil || w.notice() != "" {
		t.Fatalf("SQLite: watch %v, notice %q", w, w.notice())
	}
	w.run(t.Context())
}

func TestServersThatStartTogetherGiveTheirDataDirectoryOneIdentity(t *testing.T) {
	dir := t.TempDir()
	ids := make([]string, 16)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			id, err := dataDirectoryID(dir)
			if err != nil {
				t.Error(err)
			}
			ids[i] = id
		})
	}
	wg.Wait()
	for _, id := range ids {
		if id == "" || id != ids[0] {
			t.Fatalf("identities %q", ids)
		}
	}
}

func TestDoctorAndStatusNameTheDataDirectoryServersShare(t *testing.T) {
	answer := func(components ...statusComponent) doctorDeps {
		body, err := json.Marshal(statusResponse{Status: statusOperational, Components: components})
		if err != nil {
			t.Fatal(err)
		}
		return doctorDeps{httpGet: func(context.Context, string, string, time.Duration) (int, []byte, error) {
			return http.StatusOK, body, nil
		}}
	}
	o := doctorOptions{server: "https://engine.test", dataDir: "/data", timeout: time.Second}
	if c, ok := doctorSharedDataDirectory(t.Context(), answer(statusComponent{Name: "store", Status: statusOperational}), o, ""); ok {
		t.Errorf("a server with nothing to say: %+v", c)
	}
	apart := statusComponent{Name: "data_directory", Status: statusNotConfigured, Reason: "another one"}
	c, ok := doctorSharedDataDirectory(t.Context(), answer(apart), o, "")
	if !ok || c.Status != "warn" || c.Required || c.Detail != apart.Reason || !strings.Contains(c.Remediation, dataDirectoryGuide) {
		t.Errorf("a server with another data directory: %t, %+v", ok, c)
	}
	c, ok = doctorSharedDataDirectory(t.Context(), answer(statusComponent{Name: "data_directory", Status: "degraded", Reason: "in use"}), o, "")
	if !ok || c.Status != "warn" || !strings.Contains(c.Remediation, "/data/tool-tmp.lock") || !strings.Contains(c.Remediation, "server that led before") {
		t.Errorf("a server that waits for the data directory: %t, %+v", ok, c)
	}
	silent := statusComponent{Name: "data_directory", Status: "degraded", Reason: "the storage of the data directory does not answer; no session starts here until it does"}
	c, ok = doctorSharedDataDirectory(t.Context(), answer(silent), o, "")
	if !ok || c.Status != "warn" || !strings.Contains(c.Remediation, "mount and network of /data") {
		t.Errorf("a server whose data directory storage does not answer: %t, %+v", ok, c)
	}
	c, ok = doctorSharedDataDirectory(t.Context(), answer(statusComponent{Name: "data_directory", Status: statusOutage, Reason: "no lock"}), o, "")
	if !ok || c.Status != "warn" || strings.Contains(c.Remediation, "delete") || !strings.Contains(c.Remediation, "/data/tool-tmp.lock belongs to") {
		t.Errorf("a server that cannot lock the data directory: %t, %+v", ok, c)
	}
	if got := statusSentence(statusResponse{Status: statusNotConfigured, Components: []statusComponent{apart}}); got != "running; no data directory shared with the other servers" {
		t.Errorf("olivares status says %q", got)
	}
}
