// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store/storetest"
)

// One person's slow file operation stops nobody else's: while a write stands between its
// legal-hold check and its bytes, another person's save, move and delete in the same
// organization finish. What waits for the slow one is only a hold (or a retention period)
// being placed, which hold_window_test.go proves.
func TestASlowFileOperationDoesNotStopTheOthers(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		env := newEnv()
		root := t.TempDir()
		for _, name := range []string{"slow.md", "save.md", "move.md", "delete.md"} {
			if err := os.WriteFile(filepath.Join(root, name), []byte("page"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		r := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin, map[string]any{"root_path": root}, tenantHdr(env.tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("register the folder = %d %s", r.code, r.raw)
		}
		base := "/v1/m/sessions/workspaces/" + r.body["workspace_ref"].(string)

		stopped, release := make(chan struct{}), make(chan struct{})
		var taken atomic.Bool // the first write stops here; sync.Once would stop the second too
		hook := func(op, point string) {
			if op == "folder-write" && point == "destroy" && taken.CompareAndSwap(false, true) {
				close(stopped)
				<-release
			}
		}
		holdWindowTestHook.Store(&hook)
		t.Cleanup(func() { holdWindowTestHook.Store(nil) })
		slow := make(chan resp, 1)
		go func() {
			slow <- env.h.do("PUT", base+"/files/raw?path=slow.md", env.admin, tenantHdr(env.tenant))
		}()
		<-stopped

		others := make(chan string, 1)
		start := time.Now()
		go func() {
			for _, act := range []struct {
				name string
				run  func() resp
			}{
				{"save", func() resp { return env.h.do("PUT", base+"/files/raw?path=save.md", env.admin, tenantHdr(env.tenant)) }},
				{"move", func() resp {
					return env.h.doJSON("POST", base+"/files/move", env.admin, map[string]string{"from": "move.md", "to": "moved.md"}, tenantHdr(env.tenant))
				}},
				{"delete", func() resp { return env.h.do("DELETE", base+"/files?path=delete.md", env.admin, tenantHdr(env.tenant)) }},
			} {
				if r := act.run(); r.code != http.StatusOK {
					others <- act.name + " = " + r.raw
					return
				}
				t.Logf("%s answered after %s with the slow write still running", act.name, time.Since(start).Round(time.Millisecond))
			}
			others <- ""
		}()
		var failed string
		select {
		case failed = <-others:
		case <-time.After(20 * time.Second):
			failed = "nothing answered in 20s: the slow write holds everybody's file operations"
		}
		close(release)
		if r := <-slow; r.code != http.StatusOK {
			t.Fatalf("the slow write = %d %s", r.code, r.raw)
		}
		if failed != "" {
			t.Fatal(failed)
		}
	})
}

// A retention period is changed as a hold is placed: a delete that stands between its check
// and its unlink ends first, and the change is answered after it.
func TestARetentionPeriodIsAnsweredAfterTheActRunning(t *testing.T) {
	holdWindowBackends(t, func(t *testing.T, newEnv func() *holdWindowEnv) {
		env := newEnv()
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "a.md"), []byte("page"), 0o644); err != nil {
			t.Fatal(err)
		}
		r := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin, map[string]any{"root_path": root}, tenantHdr(env.tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("register the folder = %d %s", r.code, r.raw)
		}
		base := "/v1/m/sessions/workspaces/" + r.body["workspace_ref"].(string)

		waits := make(chan struct{})
		var once sync.Once
		t.Cleanup(storetest.SetDispositionWaitTestHook(func(tenant model.TenantID) {
			if tenant == env.tenant {
				once.Do(func() { close(waits) })
			}
		}))
		patched := make(chan resp, 1)
		stopAt(t, "folder-delete", "destroy", func() {
			go func() {
				patched <- env.h.doJSON("PATCH", base, env.admin, map[string]any{"retention_days": 30}, tenantHdr(env.tenant))
			}()
			select {
			case <-waits:
			case r := <-patched:
				t.Errorf("the retention period was answered %d %s while a delete stood after its check", r.code, r.raw)
				patched <- r
			}
		})
		if r := env.h.do("DELETE", base+"/files?path=a.md", env.admin, tenantHdr(env.tenant)); r.code != http.StatusOK {
			t.Fatalf("the delete = %d %s", r.code, r.raw)
		}
		if r := <-patched; r.code != http.StatusOK {
			t.Fatalf("the retention period = %d %s", r.code, r.raw)
		}
	})
}
