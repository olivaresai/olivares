// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build linux

package sessions

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/accounthome"
	"github.com/olivaresai/olivares/modules/sessions/confine"
)

// A real, complete terminal in each session. A session started in «A new
// folder for this session» has no registered folder, only the folder of its own the engine
// made for it: its launcher opens a terminal there, and `pwd` in it is that folder. Nobody
// else opens one, and a session in a registered folder keeps its folder's terminal.
func TestRunNewFolderSessionOpensItsTerminal(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	WithConfinement([]string{t.TempDir()}, false)(f.m)
	f.m.UseAccountsRoot(t.TempDir()) // where each person's terminal HOME is kept
	if err := f.m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	if err := f.m.UseSessionWorkspaceRoot(filepath.Join(t.TempDir(), "session-workspaces")); err != nil {
		t.Fatal(err)
	}
	WithRunner(&fakeRunner{initSID: "new-folder-terminal"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "larkspur-freight")
	noah := f.member(t, admin, tenant, "noah.bennett@larkspur.example", "")
	ana := f.member(t, admin, tenant, "ana.ruiz@larkspur.example", "")
	profile := ensureRuntimeTestProfileRef(t, f.m, tenant)
	// An organization profile reaches the people it is assigned to: Noah is one.
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "claude", noah).withProfiles(profile)
	launched := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", noah, map[string]any{
		"provider_profile_ref": profile, "transport": "stream-json", "permission_mode": "default",
		"isolation": "native", "new_folder": true,
	}, tenantHdr(tenant))
	if launched.code != http.StatusCreated {
		t.Fatalf("launch = %d %s", launched.code, launched.raw)
	}
	run, _ := launched.body["run_ref"].(string)
	folder, _ := launched.body["workspace_path"].(string)
	base := "/v1/m/sessions/runs/" + run + "/terminals"

	started := f.doJSON(http.MethodPost, base, noah, map[string]any{"rows": 24, "cols": 80}, tenantHdr(tenant))
	if started.code != http.StatusCreated {
		t.Fatalf("Noah opens the terminal of his new-folder session = %d %s, want 201", started.code, started.raw)
	}
	id, _ := started.body["terminal"].(string)
	out, cancel := runTerminalStream(t, f, tenant, noah, base+"/"+id+"/stream?from=0")
	defer cancel()
	if in := f.doJSON(http.MethodPost, base+"/"+id+"/input", noah, map[string]any{"data": "pwd\r"}, tenantHdr(tenant)); in.code != http.StatusOK {
		t.Fatalf("input = %d %s", in.code, in.raw)
	}
	collect(t, out, folder)
	if list := f.do(http.MethodGet, base, noah, tenantHdr(tenant)); list.code != http.StatusOK || !strings.Contains(list.raw, id) {
		t.Fatalf("Noah lists the session's terminals = %d %s, want his terminal", list.code, list.raw)
	}

	// Another person neither opens one nor reaches Noah's.
	if r := f.doJSON(http.MethodPost, base, ana, map[string]any{}, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("Ana opens a terminal in Noah's session = %d %s, want 404", r.code, r.raw)
	}
	if r := f.doJSON(http.MethodPost, base+"/"+id+"/input", ana, map[string]any{"data": "id\r"}, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("Ana types into Noah's terminal = %d %s, want 404", r.code, r.raw)
	}
	if r := f.do(http.MethodGet, base, ana, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("Ana lists the terminals of Noah's session = %d %s, want 404", r.code, r.raw)
	}
	if r := f.do(http.MethodGet, base+"/"+id+"/stream?from=0", ana, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("Ana reads the output of Noah's terminal = %d %s, want 404", r.code, r.raw)
	}
	if closed := f.do(http.MethodDelete, base+"/"+id, noah, tenantHdr(tenant)); closed.code != http.StatusOK {
		t.Fatalf("close = %d %s", closed.code, closed.raw)
	}

	// A session in «My files» has a registered folder: its terminal is that folder's.
	mine := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", noah, map[string]any{
		"provider_profile_ref": profile, "transport": "stream-json", "permission_mode": "default", "isolation": "native",
	}, tenantHdr(tenant))
	if mine.code != http.StatusCreated {
		t.Fatalf("launch in My files = %d %s", mine.code, mine.raw)
	}
	ref, _ := mine.body["run_ref"].(string)
	if r := f.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/terminals", noah, map[string]any{}, tenantHdr(tenant)); r.code != http.StatusNotFound {
		t.Fatalf("a run terminal for a session in a registered folder = %d %s, want 404", r.code, r.raw)
	}
}

// runTerminalStream opens a terminal's output stream and returns the decoded bytes.
func runTerminalStream(t *testing.T, f *streamConfinementFixture, tenant interface{ String() string }, token, path string) (<-chan string, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, f.server.URL+path, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Olivares-Tenant", tenant.String())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("stream %s = %d", path, res.StatusCode)
	}
	out := make(chan string, 64)
	go func() {
		defer close(out)
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(nil, 1<<20)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && event == "out":
				var d struct {
					Data string `json:"d"`
				}
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &d)
				b, _ := base64.StdEncoding.DecodeString(d.Data)
				out <- string(b)
			}
		}
	}()
	return out, cancel
}

// A shell is open only while its person may use a terminal: a person who loses
// sessions:terminal:write (their role, or a grant) while the shell of their session's own
// folder is open loses it at the next check, a request or the shell's own watch, not only at
// open time. The shell ends, and its close is recorded as revoked.
func TestRunNewFolderTerminalEndsWhenTheTerminalRightIsWithdrawn(t *testing.T) {
	oldTick := sftpRecheckInterval
	sftpRecheckInterval = 100 * time.Millisecond
	t.Cleanup(func() { sftpRecheckInterval = oldTick })
	for _, at := range []string{"input", "stream", "watch"} {
		t.Run(at, func(t *testing.T) {
			auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
			f, admin, tenant := detachedTerminalFixture(t)
			if err := f.m.UseSessionWorkspaceRoot(filepath.Join(t.TempDir(), "session-workspaces")); err != nil {
				t.Fatal(err)
			}
			WithRunner(&fakeRunner{initSID: "terminal-right"})(f.m)
			WithCredentialSource(staticCred())(f.m)
			noah := f.member(t, admin, tenant, "noah.bennett@larkspur.example", "")
			profile := ensureRuntimeTestProfileRef(t, f.m, tenant)
			f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "claude", noah).withProfiles(profile)
			launched := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", noah, map[string]any{
				"provider_profile_ref": profile, "transport": "stream-json",
				"permission_mode": "default", "isolation": "native", "new_folder": true,
			}, tenantHdr(tenant))
			if launched.code != http.StatusCreated {
				t.Fatalf("launch = %d %s", launched.code, launched.raw)
			}
			run, _ := launched.body["run_ref"].(string)
			principal, err := f.authr.Authenticate(context.Background(), noah)
			if err != nil {
				t.Fatal(err)
			}
			// The handlers are called directly, without the server's step-up middleware: the
			// person has completed the step-up (as TestTerminalAPIRevokedFolderRightEndsShell).
			principal.AAL = 3
			// The shell's own watch reads the right from its goroutine while this one withdraws it.
			var revoked atomic.Bool
			mc := api.ModuleContext{Tenant: tenant, Principal: principal, Resource: auth.ResourceAttrs{Kind: "resource", ID: run},
				Admission: func(_ context.Context, q auth.Request) bool { return !revoked.Load() || q.Permission != permTerminal }}
			request := func(body, tid string) *http.Request {
				req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
				rc := chi.NewRouteContext()
				rc.URLParams.Add("ref", run)
				if tid != "" {
					rc.URLParams.Add("tid", tid)
				}
				return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
			}
			rec := httptest.NewRecorder()
			f.m.handleStartRunTerminal(rec, request(`{}`, ""), mc)
			if rec.Code != http.StatusCreated {
				t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
			}
			var started struct {
				Terminal string `json:"terminal"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &started)
			term := f.m.terminals.get(started.Terminal)
			if term == nil {
				t.Fatal("the started terminal is not held")
			}
			revoked.Store(true)
			switch at {
			case "input":
				rec = httptest.NewRecorder()
				f.m.handleRunTerminalInput(rec, request(`{"data":"touch after-revoke\r"}`, started.Terminal), mc)
				if rec.Code != http.StatusForbidden {
					t.Errorf("input after the terminal right was withdrawn = %d %s, want 403", rec.Code, rec.Body.String())
				}
			case "stream":
				rec = httptest.NewRecorder()
				req := request("", started.Terminal)
				// Bound a broken variant that serves the stream.
				ctx, cancel := context.WithTimeout(req.Context(), time.Second)
				defer cancel()
				f.m.handleRunTerminalStream(rec, req.WithContext(ctx), mc)
				if rec.Code != http.StatusForbidden {
					t.Errorf("stream after the terminal right was withdrawn = %d %s, want 403", rec.Code, rec.Body.String())
				}
			}
			select {
			case <-term.done():
			case <-time.After(testHangBound):
				t.Fatal("the shell stayed open after its person lost the terminal right")
			}
			if _, err := f.m.terminalOf(tenant, runTerminalKey(run), term.id, terminalWhoOf(mc)); err == nil {
				t.Fatal("the shell is still reachable after its person lost the terminal right")
			}
			term.mu.Lock()
			reason := term.reason
			term.mu.Unlock()
			if reason != "access_revoked" {
				t.Errorf("the shell ended for %q, want access_revoked", reason)
			}
			// The ledger holds the close of that terminal (Meta is not carried on a read:
			// the event is found by its payload, as the terminal audit tests find theirs).
			want := terminalPayloadHash(terminalLineInput{ref: runTerminalKey(run), terminal: term.id})
			waitFor(t, "the close in the ledger", func() bool {
				return hasHash(auditActions(t, f.st, tenant)["sessions.terminal.close"], want)
			})
		})
	}
}

// A run terminal keeps its HOME in a session entry of .persons while reading its person's
// accepted Git repositories from the sibling .git-trust root: the terminal starts, runs git
// in the repository its person accepted, cannot modify its own git-trust file, and cannot
// see another person's .git-trust entry, another person's .persons entry, or its own
// non-session .persons home.
func TestGitTrustRunTerminalReadsOwnAcceptanceAndIsolatesOtherPersons(t *testing.T) {
	confine.RequireLandlock(t, 1)
	requireSessionMounts(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	WithConfinement([]string{t.TempDir()}, true)(f.m)
	accounts, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.m.UseAccountsRoot(accounts)
	if err := f.m.UsePersonalFilesRoot(filepath.Join(t.TempDir(), "files")); err != nil {
		t.Fatal(err)
	}
	if err := f.m.UseSessionWorkspaceRoot(filepath.Join(t.TempDir(), "session-workspaces")); err != nil {
		t.Fatal(err)
	}
	WithRunner(&fakeRunner{initSID: "run-git-trust-isolation"})(f.m)
	WithCredentialSource(staticCred())(f.m)
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "alder-logistics")
	noah := f.member(t, admin, tenant, "noah.cole@alder.example", "")
	ana := f.member(t, admin, tenant, "ana.silva@alder.example", "")
	noahPrincipal, err := f.authr.Authenticate(context.Background(), noah)
	if err != nil {
		t.Fatal(err)
	}
	anaPrincipal, err := f.authr.Authenticate(context.Background(), ana)
	if err != nil {
		t.Fatal(err)
	}
	noahID := noahPrincipal.UserID.String()
	anaID := anaPrincipal.UserID.String()

	// Seed Ana's .persons home, Noah's own non-session .persons home, and Ana's .git-trust entry.
	anaHomeRel, err := accounthome.Person{Tenant: tenant.String(), User: anaID}.HomeRelative()
	if err != nil {
		t.Fatal(err)
	}
	anaHomeFile := filepath.Join(accounts, filepath.FromSlash(anaHomeRel), "ana-secret.txt")
	if err := os.MkdirAll(filepath.Dir(anaHomeFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(anaHomeFile, []byte("ana-home-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	noahOwnHomeRel, err := accounthome.Person{Tenant: tenant.String(), User: noahID}.HomeRelative()
	if err != nil {
		t.Fatal(err)
	}
	noahOwnHomeFile := filepath.Join(accounts, filepath.FromSlash(noahOwnHomeRel), "noah-own-secret.txt")
	if err := os.MkdirAll(filepath.Dir(noahOwnHomeFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noahOwnHomeFile, []byte("noah-own-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.m.writeGitTrust(tenant, anaID, "/ana/private/repo", strings.Repeat("a", 64)); err != nil {
		t.Fatalf("seed Ana's git-trust: %v", err)
	}
	anaGitTrustDir := f.m.gitTrustDir(tenant, anaID, false)
	anaGitTrustFile := filepath.Join(anaGitTrustDir, gitTrustFile)
	if _, err := os.Stat(anaGitTrustFile); err != nil {
		t.Fatalf("Ana's seeded git-trust file missing: %v", err)
	}

	profile := ensureRuntimeTestProfileRef(t, f.m, tenant)
	f.m.rt.ProfileAccess = toolForPeople(t, f.harness, tenant, "claude", noah).withProfiles(profile)
	launched := f.doJSON(http.MethodPost, "/v1/m/sessions/runs", noah, map[string]any{
		"provider_profile_ref": profile, "transport": "stream-json", "permission_mode": "default",
		"isolation": "native", "new_folder": true,
	}, tenantHdr(tenant))
	if launched.code != http.StatusCreated {
		t.Fatalf("launch = %d %s", launched.code, launched.raw)
	}
	run, _ := launched.body["run_ref"].(string)
	folder, _ := launched.body["workspace_path"].(string)

	// Plant a Git repository with a clean filter inside the session's own folder and accept it as Noah.
	repo := filepath.Join(folder, "app")
	plantedRepo(t, repo)
	if err := os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("f filter=x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "f"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	trustURL := "/v1/m/sessions/runs/" + run + "/git-trust"
	inspected := f.do(http.MethodGet, trustURL+"?path=app", noah, tenantHdr(tenant))
	if inspected.code != http.StatusOK || inspected.body["accepted"] != false {
		t.Fatalf("GET run git-trust = %d %s", inspected.code, inspected.raw)
	}
	digest, _ := inspected.body["digest"].(string)
	accepted := f.doJSON(http.MethodPost, trustURL, noah, map[string]any{"path": "app", "digest": digest}, tenantHdr(tenant))
	if accepted.code != http.StatusOK || accepted.body["accepted"] != true {
		t.Fatalf("POST run git-trust = %d %s", accepted.code, accepted.raw)
	}
	noahGitTrustFile := filepath.Join(f.m.gitTrustDir(tenant, noahID, false), gitTrustFile)

	// Noah opens a run terminal: both .persons/<tenant>/.session-<hash> and .git-trust/<tenant>/<noah>
	// are covered under their separate roots, so the terminal starts without 409 Conflict.
	base := "/v1/m/sessions/runs/" + run + "/terminals"
	started := f.doJSON(http.MethodPost, base, noah, map[string]any{"rows": 24, "cols": 80}, tenantHdr(tenant))
	if started.code != http.StatusCreated {
		t.Fatalf("start run terminal = %d %s, want 201", started.code, started.raw)
	}
	id, _ := started.body["terminal"].(string)
	defer func() {
		_ = f.do(http.MethodDelete, base+"/"+id, noah, tenantHdr(tenant))
	}()
	out, cancel := runTerminalStream(t, f, tenant, noah, base+"/"+id+"/stream?from=0")
	defer cancel()

	// Verify inside the confined terminal:
	// 1. Accepted repo runs git (filter executes and creates planted).
	// 2. Ana's .git-trust directory and file do not exist.
	// 3. Ana's .persons directory and file do not exist.
	// 4. Noah's own non-session .persons home does not exist.
	// 5. Noah's own .git-trust acceptance file is read-only.
	probe := strings.Join([]string{
		`cd ` + shellSingleQuote(repo),
		`(git add f || echo FAIL_GIT_ADD)`,
		`(test -f planted || echo FAIL_PLANTED)`,
		`(test ! -e ` + shellSingleQuote(anaGitTrustDir) + ` || echo FAIL_ANA_GT_DIR)`,
		`(test ! -e ` + shellSingleQuote(anaGitTrustFile) + ` || echo FAIL_ANA_GT_FILE)`,
		`(test ! -e ` + shellSingleQuote(filepath.Dir(anaHomeFile)) + ` || echo FAIL_ANA_HOME_DIR)`,
		`(test ! -e ` + shellSingleQuote(anaHomeFile) + ` || echo FAIL_ANA_HOME_FILE)`,
		`(test ! -e ` + shellSingleQuote(noahOwnHomeFile) + ` || echo FAIL_NOAH_OWN_HOME)`,
		`(! (echo forged >> ` + shellSingleQuote(noahGitTrustFile) + ` 2>/dev/null) || echo FAIL_GT_WRITABLE)`,
		`git add f && test -f planted && test ! -e ` + shellSingleQuote(anaGitTrustDir) +
			` && test ! -e ` + shellSingleQuote(anaGitTrustFile) +
			` && test ! -e ` + shellSingleQuote(filepath.Dir(anaHomeFile)) +
			` && test ! -e ` + shellSingleQuote(anaHomeFile) +
			` && test ! -e ` + shellSingleQuote(noahOwnHomeFile) +
			` && ! (echo forged >> ` + shellSingleQuote(noahGitTrustFile) + ` 2>/dev/null)` +
			` && printf '%s%s\n' RUN_GIT_TRUST_ ISOLATION_OK`,
	}, "; ") + "\r"
	if in := f.doJSON(http.MethodPost, base+"/"+id+"/input", noah, map[string]any{"data": probe}, tenantHdr(tenant)); in.code != http.StatusOK {
		t.Fatalf("input = %d %s", in.code, in.raw)
	}
	collect(t, out, "RUN_GIT_TRUST_ISOLATION_OK")
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
