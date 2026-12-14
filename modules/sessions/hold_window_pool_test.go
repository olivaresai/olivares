// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Folder overwrites and deletes each run under the tenant's disposition barrier. Many more of
// them at once than the store's pool has connections, as several sessions whose agents write
// files do, all end: at the pool's size, at twice and at ten times.
func TestFolderEditsPastThePoolSizeAllEnd(t *testing.T) {
	const pool = 4
	holdWindowBackends(t, func(t *testing.T, _ func() *holdWindowEnv) {
		postgres := t.Name() == "TestFolderEditsPastThePoolSizeAllEnd/postgres"
		env := newHoldWindowEnvPool(t, postgres, pool)
		root := t.TempDir()
		r := env.h.doJSON("POST", "/v1/m/sessions/workspaces", env.admin, map[string]any{"root_path": root}, tenantHdr(env.tenant))
		if r.code != http.StatusCreated {
			t.Fatalf("register the folder = %d %s", r.code, r.raw)
		}
		ref := r.body["workspace_ref"].(string)
		for _, times := range []int{1, 2, 10} {
			n := times * pool
			for i := range n {
				for _, name := range []string{fmt.Sprintf("d%d-%d.md", times, i), fmt.Sprintf("w%d-%d.md", times, i)} {
					if err := os.WriteFile(filepath.Join(root, name), []byte("page"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			start := make(chan struct{})
			answers := make(chan resp, 2*n)
			var wg sync.WaitGroup
			for i := range n {
				wg.Add(2)
				go func() {
					defer wg.Done()
					<-start
					answers <- env.h.do("PUT", fmt.Sprintf("/v1/m/sessions/workspaces/%s/files/raw?path=w%d-%d.md", ref, times, i), env.admin, tenantHdr(env.tenant))
				}()
				go func() {
					defer wg.Done()
					<-start
					answers <- env.h.do("DELETE", fmt.Sprintf("/v1/m/sessions/workspaces/%s/files?path=d%d-%d.md", ref, times, i), env.admin, tenantHdr(env.tenant))
				}()
			}
			close(start)
			done := make(chan struct{})
			go func() { wg.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(3 * time.Minute):
				t.Fatalf("%d folder writes and %d deletes on a pool of %d: %d of %d answered after three minutes", n, n, pool, len(answers), 2*n)
			}
			close(answers)
			for a := range answers {
				if a.code >= 300 {
					t.Fatalf("%dx the pool: an edit answered %d %s", times, a.code, a.raw)
				}
			}
		}
	})
}
