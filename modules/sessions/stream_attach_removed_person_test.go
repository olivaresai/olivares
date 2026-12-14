// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A person who launched a session in a folder the organization shares and attached to its
// output stops receiving it once removed from the organization, whether they belonged to it
// alone or still belong to another; a colleague attached to their own session in the same
// folder keeps receiving. The engine asks every open connection its person's standing again
// (core/api standing_watch.go), so no stream of the product skips it.
func TestARemovedPersonsAttachToTheirSessionInASharedFolderEnds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		another bool
	}{{"sole", false}, {"also-in-another", true}} {
		t.Run(tc.name, func(t *testing.T) {
			fr := &fakeRunner{}
			m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(fr), WithCredentialSource(staticCred()))
			h := newHarness(t, m)
			admin := h.adminLogin()
			tenant := h.createOrg(admin, "attach-removed")
			other := h.createOrg(admin, "attach-removed-other")
			shared := h.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": t.TempDir(), "name": "shared"}, tenantHdr(tenant))
			if shared.code != http.StatusCreated {
				t.Fatalf("the shared folder = %d %s", shared.code, shared.raw)
			}
			folder, _ := shared.body["workspace_ref"].(string)
			profile := ensureRuntimeTestProfileRef(t, m, tenant)
			person := func(email string) (model.ID, string) {
				t.Helper()
				created := h.doJSON("POST", "/v1/users", admin, map[string]any{
					"email": email, "password": "attach-pass-123", "tenant": tenant.String(), "role": auth.RoleAdmin,
				}, nil)
				if created.code != http.StatusCreated {
					t.Fatalf("create %s = %d %s", email, created.code, created.raw)
				}
				login := h.doJSON("POST", "/v1/auth/login", "", map[string]any{"email": email, "password": "attach-pass-123"}, nil)
				if login.code != http.StatusOK {
					t.Fatalf("%s login = %d %s", email, login.code, login.raw)
				}
				id, err := model.ParseID(created.body["id"].(string))
				if err != nil {
					t.Fatal(err)
				}
				return id, login.body["token"].(string)
			}
			launch := func(token string) (string, *fakeProc) {
				t.Helper()
				r := h.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{
					"transport": "stream-json", "isolation": "native", "permission_mode": "default",
					"workspace_ref": folder, "provider_profile_ref": profile,
				}, tenantHdr(tenant))
				if r.code != http.StatusCreated {
					t.Fatalf("launch = %d %s", r.code, r.raw)
				}
				return r.body["run_ref"].(string), fr.lastProc()
			}
			attach := func(token, ref string) (<-chan string, <-chan struct{}) {
				t.Helper()
				ts := httptest.NewServer(h.srv.Handler())
				t.Cleanup(ts.Close)
				ctx, cancel := context.WithTimeout(context.Background(), testHangBound)
				t.Cleanup(cancel)
				req, err := http.NewRequestWithContext(ctx, "GET", ts.URL+"/v1/m/sessions/runs/"+ref+"/attach?from=0", nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("X-Olivares-Tenant", tenant.String())
				res, err := ts.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = res.Body.Close() })
				if res.StatusCode != http.StatusOK {
					t.Fatalf("attach = %d", res.StatusCode)
				}
				lines, done := make(chan string, 64), make(chan struct{})
				go func() {
					defer close(done)
					br := bufio.NewReader(res.Body)
					for {
						line, err := br.ReadString('\n')
						if err != nil {
							return
						}
						var f attachFrame
						if data, ok := strings.CutPrefix(strings.TrimSpace(line), "data: "); ok && json.Unmarshal([]byte(data), &f) == nil && f.Line != "" {
							select {
							case lines <- f.Line:
							default:
							}
						}
					}
				}()
				return lines, done
			}
			hears := func(lines <-chan string, who, want string) {
				t.Helper()
				deadline := time.After(testHangBound)
				for {
					select {
					case got := <-lines:
						if strings.Contains(got, want) {
							return
						}
					case <-deadline:
						t.Fatalf("%s did not hear %q", who, want)
					}
				}
			}

			leaverID, leaver := person("leaver@attach-removed.test")
			_, keeper := person("keeper@attach-removed.test")
			if tc.another {
				if err := h.st.AuthMutate(t.Context(), func(as store.AuthScope) error {
					_, err := as.Memberships().Create(t.Context(), model.Membership{UserID: leaverID, TargetTenantID: other, Role: auth.RoleEditor})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			leaverRun, leaverProc := launch(leaver)
			keeperRun, keeperProc := launch(keeper)
			leaverLines, leaverDone := attach(leaver, leaverRun)
			keeperLines, keeperDone := attach(keeper, keeperRun)
			leaverProc.out <- OutputFrame{Stream: streamStdout, Data: []byte("leaver-before")}
			keeperProc.out <- OutputFrame{Stream: streamStdout, Data: []byte("keeper-before")}
			hears(leaverLines, "the leaver", "leaver-before")
			hears(keeperLines, "the keeper", "keeper-before")

			if r := h.do(http.MethodDelete, "/v1/members/"+leaverID.String(), admin, tenantHdr(tenant)); r.code != http.StatusNoContent && r.code != http.StatusOK {
				t.Fatalf("remove the leaver = %d %s", r.code, r.raw)
			}
			// The engine asks every 5 s: within two of its questions the stream has ended, and
			// what the session writes meanwhile is not delivered once it has.
			select {
			case <-leaverDone:
			case <-time.After(12 * time.Second):
				t.Fatal("the removed person's attach still streams 12 s after the removal")
			}
			select {
			case leaverProc.out <- OutputFrame{Stream: streamStdout, Data: []byte("leaver-after")}:
			case <-time.After(time.Second):
			}
			select {
			case got := <-leaverLines:
				if strings.Contains(got, "leaver-after") {
					t.Fatalf("the removed person received %q after the removal", got)
				}
			case <-time.After(500 * time.Millisecond):
			}
			select {
			case <-keeperDone:
				t.Fatal("a colleague's attach ended with the removal")
			default:
			}
			keeperProc.out <- OutputFrame{Stream: streamStdout, Data: []byte("keeper-after")}
			hears(keeperLines, "the keeper", "keeper-after")
		})
	}
}
