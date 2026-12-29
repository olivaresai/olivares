// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

// A workspace-confined editor on Business must be able to read their own session's
// saved conversation (/attach history, /messages, /activity) without hitting
// 403 workspace_confined when proving the shared provider profile home, while
// every other person (same department, other department, unconfined editor,
// organization administrator under Business oversight, or removed) stays refused.
func TestConfinedMemberReadsOwnConversationAndRefusesOthers(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	f.m.WorkAuthorizer = f.authz
	f.gov.UseStanding(f.authr)
	f.m.UseExecutionEnvironmentRef("confined-conv-env")
	f.m.rt.SteerOthers = func() error { return nil }

	admin := f.adminLogin()
	tenant := f.createOrg(admin, "confined-conv-org")
	hdr := tenantHdr(tenant)
	ctx := context.Background()

	var deptA, deptB model.ID
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		for slug, dst := range map[string]*model.ID{"engineering": &deptA, "finance": &deptB} {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive})
			if err != nil {
				return err
			}
			*dst = ws.ID
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Confined editor A (deptA), confined colleague B (deptA), confined C (deptB),
	// unconfined editor (reaches both deptA and deptB), and a leaver removed from deptA.
	editorA := f.memberAs(t, admin, tenant, "noah@confined.test", deptA, auth.RoleEditor)
	peerSameDept := f.memberAs(t, admin, tenant, "liam@confined.test", deptA, auth.RoleEditor)
	otherDept := f.memberAs(t, admin, tenant, "olivia@confined.test", deptB, auth.RoleEditor)
	unconfined := f.memberAs(t, admin, tenant, "nodept@confined.test", "", auth.RoleEditor)
	removedTok := f.memberAs(t, admin, tenant, "leaver@confined.test", deptA, auth.RoleEditor)

	editorAP, err := f.authr.Authenticate(ctx, editorA)
	if err != nil {
		t.Fatal(err)
	}
	removedP, err := f.authr.Authenticate(ctx, removedTok)
	if err != nil {
		t.Fatal(err)
	}
	adminP, err := f.authr.Authenticate(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.authr.RemoveMember(ctx, adminP, tenant, removedP.UserID); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}

	// Create a shared organization provider profile (tenant-wide, no workspace_id)
	// with recognizable sentinels in its home paths to verify zero profile leak.
	baseTmp := t.TempDir()
	configHome := filepath.Join(baseTmp, "SECRET_PROFILE_DIR_SENTINEL")
	userHome := filepath.Join(baseTmp, "SECRET_USER_HOME_SENTINEL")
	for _, dir := range []string{configHome, userHome} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	profResp := f.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver":      "claude",
		"auth_source": "provider_account_home",
		"config_home": configHome,
		"user_home":   userHome,
	}, hdr)
	if profResp.code != http.StatusCreated {
		t.Fatalf("create profile = %d %s", profResp.code, profResp.raw)
	}
	profRef, _ := profResp.body["profile_ref"].(string)

	// Prepare the launcher's per-person home under the shared profile (shared_profile_home.go)
	// or use the profile's own home when no personal root is set.
	// Seed a multi-turn Claude transcript in configHome.
	prof, err := f.m.GetProfile(ctx, tenant, profRef)
	if err != nil {
		t.Fatal(err)
	}
	sid := "5b0c1a6e-8427-4a2b-9c3d-000000000001"
	runConfigHome := prof.ConfigHome
	runUserHome := prof.UserHome
	proj := filepath.Join(runConfigHome, "projects", "-srv-eng")
	if err := os.MkdirAll(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	transcript := `{"type":"user","uuid":"u-1","sessionId":"` + sid + `","message":{"role":"user","content":"Turn one question"}}` + "\n" +
		`{"type":"assistant","uuid":"a-1","sessionId":"` + sid + `","message":{"model":"claude-sonnet-4-5","content":[{"type":"text","text":"Turn one answer"}]}}` + "\n" +
		`{"type":"user","uuid":"u-2","sessionId":"` + sid + `","message":{"role":"user","content":"Turn two follow-up"}}` + "\n" +
		`{"type":"assistant","uuid":"a-2","sessionId":"` + sid + `","message":{"model":"claude-sonnet-4-5","content":[{"type":"text","text":"Turn two answer"}]}}` + "\n"
	if err := os.WriteFile(filepath.Join(proj, sid+".jsonl"), []byte(transcript), 0o600); err != nil {
		t.Fatal(err)
	}

	// Cover both explicit empty-array registry secrets ("[]") and legacy empty
	// colRunRegistrySecrets ("") so usedRegistryTokens exercises GetProfile(launchConfig(ctx)).
	for _, variant := range []struct {
		name            string
		runRef          string
		registrySecrets string
	}{
		{"recorded_empty_registry_secrets", "run-confined-noah", "[]"},
		{"legacy_unset_registry_secrets", "run-confined-noah-legacy", ""},
	} {
		t.Run(variant.name, func(t *testing.T) {
			runRef := variant.runRef
			if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
				runs, err := sc.Ext(runKind)
				if err != nil {
					return err
				}
				rec := model.Record{
					colRunRef:               runRef,
					colRunName:              "Noah confined multi-turn",
					colTransport:            string(TransportStreamJSON),
					colPermissionMode:       "default",
					colIsolation:            string(IsolationNative),
					colState:                stateStopped,
					colLastEventSeq:         int64(0),
					colClaudeSessionID:      sid,
					colRunLauncherUserID:    editorAP.UserID.String(),
					colRunAuthzWorkspaceID:  deptA.String(),
					colRunProfileID:         profRef,
					colRunProfileDriver:     "claude",
					colRunProfileEnvRef:     "confined-conv-env",
					colRunProfileConfigHome: runConfigHome,
					colRunProfileUserHome:   runUserHome,
				}
				if variant.registrySecrets != "" {
					rec[colRunRegistrySecrets] = variant.registrySecrets
				}
				_, err = runs.Create(ctx, rec)
				return err
			}); err != nil {
				t.Fatal(err)
			}

			// 1. Confined editor A MUST read their own /activity, /messages, /attach, and /events
			// without leaking profile home paths.
			act := f.doJSON(http.MethodGet, "/v1/m/sessions/runs/"+runRef+"/activity", editorA, nil, hdr)
			if act.code != http.StatusOK {
				t.Fatalf("confined editor GET /activity = %d %s, want 200", act.code, act.raw)
			}
			var actDTO activityDTO
			if err := json.Unmarshal([]byte(act.raw), &actDTO); err != nil {
				t.Fatalf("decode activity: %v", err)
			}
			if actDTO.Model != "claude-sonnet-4-5" {
				t.Errorf("activity model = %q, want claude-sonnet-4-5", actDTO.Model)
			}

			msgs := f.doJSON(http.MethodGet, "/v1/m/sessions/runs/"+runRef+"/messages?text=1", editorA, nil, hdr)
			if msgs.code != http.StatusOK {
				t.Fatalf("confined editor GET /messages = %d %s, want 200", msgs.code, msgs.raw)
			}
			if !strings.Contains(msgs.raw, "Turn two follow-up") {
				t.Errorf("messages missing turn two: %s", msgs.raw)
			}

			attach := f.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef+"/attach?history=1", editorA, hdr)
			if attach.code != http.StatusOK {
				t.Fatalf("confined editor GET /attach = %d %s, want 200", attach.code, attach.raw)
			}
			if strings.Contains(attach.raw, "the saved conversation could not be read") {
				t.Errorf("attach emitted unreadable notice for confined editor: %s", attach.raw)
			}
			if !strings.Contains(attach.raw, "Turn two answer") {
				t.Errorf("attach missing saved conversation history: %s", attach.raw)
			}

			events := f.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef+"/events", editorA, hdr)
			if events.code != http.StatusOK {
				t.Fatalf("confined editor GET /events = %d %s, want 200", events.code, events.raw)
			}

			for _, body := range []string{act.raw, msgs.raw, attach.raw, events.raw} {
				if strings.Contains(body, "SECRET_PROFILE_DIR_SENTINEL") || strings.Contains(body, "SECRET_USER_HOME_SENTINEL") {
					t.Errorf("owner response leaked profile path sentinel: %s", body)
				}
			}

			// 2. Refusals: no other caller may read editor A's conversation or activity,
			// including an administrator who reaches the run under Business oversight.
			// The removed sole-org person's session was revoked at removal and is refused with 401.
			for _, tc := range []struct {
				name string
				tok  string
				want int
			}{
				{"same department peer B", peerSameDept, http.StatusNotFound},
				{"other department C", otherDept, http.StatusNotFound},
				{"unconfined editor across departments", unconfined, http.StatusNotFound},
				{"organization administrator under oversight", admin, http.StatusNotFound},
				{"removed person", removedTok, http.StatusUnauthorized},
			} {
				for _, ep := range []string{"/activity", "/messages", "/attach?history=1", "/events"} {
					r := f.do(http.MethodGet, "/v1/m/sessions/runs/"+runRef+ep, tc.tok, hdr)
					if r.code != tc.want {
						t.Errorf("%s GET %s = %d %s, want %d", tc.name, ep, r.code, r.raw, tc.want)
					}
					if strings.Contains(r.raw, "Turn two") || strings.Contains(r.raw, "Turn one") ||
						strings.Contains(r.raw, "SECRET_PROFILE_DIR_SENTINEL") || strings.Contains(r.raw, "SECRET_USER_HOME_SENTINEL") {
						t.Errorf("%s GET %s leaked content or profile path: %s", tc.name, ep, r.raw)
					}
				}
			}
		})
	}
}

// policyFacts reads the organization's policies for every answer, as FinOps does for the
// budgets: they carry no department.
type policyFacts struct{ data api.ModuleData }

func (f policyFacts) read(ctx context.Context, tenant model.TenantID) error {
	return f.data.View(ctx, tenant, func(sc store.Scope) error {
		_, _, err := sc.Policies().List(ctx, model.Query{Limit: 1})
		return err
	})
}

func (policyFacts) UserNames(context.Context, model.TenantID, []string) (map[string]string, error) {
	return nil, nil
}

func (f policyFacts) ApprovedActions(ctx context.Context, tenant model.TenantID, _ []string) (map[string]int64, error) {
	return nil, f.read(ctx, tenant)
}

func (f policyFacts) BudgetLimits(ctx context.Context, tenant model.TenantID, subjects []SessionBudgetSubject) (map[string]SessionBudgetLimit, error) {
	if err := f.read(ctx, tenant); err != nil {
		return nil, err
	}
	out := map[string]SessionBudgetLimit{}
	for _, s := range subjects {
		out[s.Key] = SessionBudgetLimit{LimitMicroUSD: 7_000_000, Period: "month"}
	}
	return out, nil
}

// Regression test: a workspace-confined editor on Business reads their own
// live run across GET /runs/{ref}, /activity, /messages, /queue, /changes, and /git even
// when Claude's on-disk <sid>.jsonl transcript has not yet flushed (falling back to the
// redacted live output ring), receives resolved provider/proof facts without spurious
// missing-profile or unreadable-ledger errors, keeps "transcript":"pending" when the live
// ring holds only an init frame, and refuses every other caller with 404.
func TestConfinedEditorReadsAllFiveRunEndpointsAndLiveRing(t *testing.T) {
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	f := newStreamConfinementFixture(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:", Debug: true})
	f.m.WorkAuthorizer = f.authz
	f.gov.UseStanding(f.authr)
	f.m.UseExecutionEnvironmentRef("confined-live-env")
	f.m.rt.SteerOthers = func() error { return nil }
	f.m.rt.SessionFacts = policyFacts{f.m.Data}
	var log bytes.Buffer
	f.m.log = slog.New(slog.NewTextHandler(&log, nil))

	admin := f.adminLogin()
	tenant := f.createOrg(admin, "confined-live-org")
	hdr := tenantHdr(tenant)
	ctx := context.Background()

	var deptA, deptB model.ID
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		for slug, dst := range map[string]*model.ID{"engineering": &deptA, "finance": &deptB} {
			ws, err := sc.Workspaces().Create(ctx, model.Workspace{Name: slug, Slug: slug, Status: model.StatusActive})
			if err != nil {
				return err
			}
			*dst = ws.ID
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	editorA := f.memberAs(t, admin, tenant, "noah-live@confined.test", deptA, auth.RoleEditor)
	peerSameDept := f.memberAs(t, admin, tenant, "liam-live@confined.test", deptA, auth.RoleEditor)
	otherDept := f.memberAs(t, admin, tenant, "olivia-live@confined.test", deptB, auth.RoleEditor)
	unconfined := f.memberAs(t, admin, tenant, "nodept-live@confined.test", "", auth.RoleEditor)

	editorAP, err := f.authr.Authenticate(ctx, editorA)
	if err != nil {
		t.Fatal(err)
	}

	baseTmp := t.TempDir()
	configHome := filepath.Join(baseTmp, "config-home")
	userHome := filepath.Join(baseTmp, "user-home")
	runFolder := filepath.Join(baseTmp, "work-folder")
	for _, dir := range []string{configHome, userHome, runFolder} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	profResp := f.doJSON(http.MethodPost, "/v1/m/sessions/provider-profiles", admin, map[string]any{
		"driver":      "claude",
		"auth_source": "provider_account_home",
		"config_home": configHome,
		"user_home":   userHome,
	}, hdr)
	if profResp.code != http.StatusCreated {
		t.Fatalf("create profile = %d %s", profResp.code, profResp.raw)
	}
	profRef, _ := profResp.body["profile_ref"].(string)

	// Stub runGitStatusRead so /git exercises full authz, confinement, and openRunGitRead
	// without invoking an external git binary.
	prevGitRead := runGitStatusRead
	var gitCheckedDir string
	runGitStatusRead = func(g sessionGit, _ context.Context) (runGitStatus, error) {
		gitCheckedDir = g.dir
		return runGitStatus{Repository: false}, errFolderNotGit
	}
	t.Cleanup(func() { runGitStatusRead = prevGitRead })

	// 1. Live Claude run with 4 completed turns in lr.ring and NO <sid>.jsonl on disk yet.
	const liveRef = "run-confined-live-ring"
	const liveSID = "5b0c1a6e-8427-4a2b-9c3d-000000000247"
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = runs.Create(ctx, model.Record{
			colRunRef:               liveRef,
			colRunName:              "Noah live four turns",
			colTransport:            string(TransportStreamJSON),
			colPermissionMode:       "default",
			colIsolation:            string(IsolationNative),
			colState:                stateRunning,
			colLastEventSeq:         int64(0),
			colClaudeSessionID:      liveSID,
			colRunWorkspacePath:     runFolder,
			colRunLauncherUserID:    editorAP.UserID.String(),
			colRunAuthzWorkspaceID:  deptA.String(),
			colRunProfileID:         profRef,
			colRunProfileDriver:     "claude",
			colRunProfileEnvRef:     "confined-live-env",
			colRunProfileConfigHome: configHome,
			colRunProfileUserHome:   userHome,
			colRunRegistrySecrets:   "[]",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}

	ring := newOutputRing(64, 1<<20)
	now := time.Now().UTC()
	ring.append(streamStdout, []byte(`{"type":"system","subtype":"init","session_id":"`+liveSID+`","model":"claude-sonnet-4-5"}`), now)
	for i, word := range []string{"one", "two", "three", "four"} {
		ring.append(streamStdout, []byte(`{"type":"user","uuid":"u-`+word+`","sessionId":"`+liveSID+`","message":{"role":"user","content":"Turn `+word+` question"}}`), now.Add(time.Duration(i*2+1)*time.Second))
		ring.append(streamStdout, []byte(`{"type":"assistant","uuid":"a-`+word+`","sessionId":"`+liveSID+`","message":{"model":"claude-sonnet-4-5","content":[{"type":"text","text":"Turn `+word+` answer"}],"usage":{"input_tokens":120,"output_tokens":30}}}`), now.Add(time.Duration(i*2+2)*time.Second))
	}
	f.m.rt.putLive(&liveRun{
		tenant:    tenant,
		runRef:    liveRef,
		transport: TransportStreamJSON,
		ring:      ring,
	})
	t.Cleanup(func() { f.m.rt.dropLive(tenant, liveRef) })

	// GET /runs/{ref} returns 200 with resolved provider/proof facts (no missing-profile or ledger-unreadable noise).
	detail := f.doJSON(http.MethodGet, "/v1/m/sessions/runs/"+liveRef, editorA, nil, hdr)
	if detail.code != http.StatusOK {
		t.Fatalf("confined editor GET /runs/%s = %d %s, want 200", liveRef, detail.code, detail.raw)
	}
	if strings.Contains(detail.raw, "the provider profile no longer exists") || strings.Contains(detail.raw, "the ledger could not be read") {
		t.Fatalf("confined editor GET /runs/%s carried spurious confinement fact errors: %s", liveRef, detail.raw)
	}
	// Nor is the budget that applies to the run missing, or the log told of a read that was answered.
	if cost, _ := detail.body["cost"].(map[string]any); cost["limit_micro_usd"] != float64(7_000_000) {
		t.Errorf("confined editor's cost = %v, want the budget that applies", cost)
	}
	if strings.Contains(log.String(), "could not be read") {
		t.Errorf("an answered read warned: %s", &log)
	}

	// A switch of the run is held by that same budget, which it reads for them too.
	spend := func(microUSD int64) {
		t.Helper()
		if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
			runs, err := sc.Ext(runKind)
			if err != nil {
				return err
			}
			recs, _, err := runs.List(ctx, model.Query{Limit: 1, Filters: []model.Filter{{Column: colRunRef, Op: model.OpEq, Value: liveRef}}})
			if err != nil || len(recs) != 1 {
				return fmt.Errorf("the live run: %d rows, %w", len(recs), err)
			}
			recs[0][colRunCostMicroUSD] = microUSD
			_, err = runs.Update(ctx, recs[0])
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	for spent, over := range map[int64]bool{1_200: false, 7_000_000: true} {
		spend(spent)
		sw := f.doJSON(http.MethodPost, "/v1/m/sessions/runs/"+liveRef+"/switch", editorA, map[string]any{"model": "opus", "dry_run": true}, hdr)
		// Under the budget another rule may still refuse it: this profile is one person's seat.
		if sw.code != http.StatusOK || strings.Contains(sw.raw, "session budget limit reached") != over || strings.Contains(sw.raw, "could not be read") {
			t.Errorf("confined editor's switch after %d spent of 7000000 = %d %s, want refused by the budget: %v", spent, sw.code, sw.raw, over)
		}
	}

	// GET /activity falls back to lr.ring and reports transcript=read + model + context tokens.
	act := f.doJSON(http.MethodGet, "/v1/m/sessions/runs/"+liveRef+"/activity", editorA, nil, hdr)
	if act.code != http.StatusOK {
		t.Fatalf("confined editor GET /activity = %d %s, want 200", act.code, act.raw)
	}
	var actDTO activityDTO
	if err := json.Unmarshal([]byte(act.raw), &actDTO); err != nil {
		t.Fatalf("decode activity: %v", err)
	}
	if actDTO.Transcript != activityTranscriptRead || actDTO.Model != "claude-sonnet-4-5" || actDTO.ContextTokens != 120 {
		t.Fatalf("live-ring activity = %+v, want transcript=read model=claude-sonnet-4-5 context_tokens=120", actDTO)
	}

	// GET /messages falls back to lr.ring and returns all 8 messages (4 turns).
	msgs := f.doJSON(http.MethodGet, "/v1/m/sessions/runs/"+liveRef+"/messages?role=all&text=1", editorA, nil, hdr)
	if msgs.code != http.StatusOK {
		t.Fatalf("confined editor GET /messages = %d %s, want 200", msgs.code, msgs.raw)
	}
	var msgDTO messagesDTO
	if err := json.Unmarshal([]byte(msgs.raw), &msgDTO); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if msgDTO.Transcript != activityTranscriptRead || msgDTO.Total != 8 || !strings.Contains(msgs.raw, "Turn four answer") {
		t.Fatalf("live-ring messages = %+v (raw %s), want transcript=read total=8 with Turn four answer", msgDTO, msgs.raw)
	}

	// GET /queue, /changes, and /git all succeed for the confined editor.
	for _, ep := range []string{"/queue", "/changes", "/git"} {
		r := f.do(http.MethodGet, "/v1/m/sessions/runs/"+liveRef+ep, editorA, hdr)
		if r.code != http.StatusOK {
			t.Fatalf("confined editor GET %s = %d %s, want 200", ep, r.code, r.raw)
		}
	}
	if gitCheckedDir != runFolder {
		t.Fatalf("GET /git resolved folder %q, want %q", gitCheckedDir, runFolder)
	}

	// 2. A live Claude run whose ring holds ONLY an init frame still reports transcript=pending.
	const initOnlyRef = "run-confined-init-only"
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		runs, err := sc.Ext(runKind)
		if err != nil {
			return err
		}
		_, err = runs.Create(ctx, model.Record{
			colRunRef:               initOnlyRef,
			colRunName:              "Noah init only",
			colTransport:            string(TransportStreamJSON),
			colPermissionMode:       "default",
			colIsolation:            string(IsolationNative),
			colState:                stateRunning,
			colLastEventSeq:         int64(0),
			colRunLauncherUserID:    editorAP.UserID.String(),
			colRunAuthzWorkspaceID:  deptA.String(),
			colRunProfileID:         profRef,
			colRunProfileDriver:     "claude",
			colRunProfileEnvRef:     "confined-live-env",
			colRunProfileConfigHome: configHome,
			colRunProfileUserHome:   userHome,
			colRunRegistrySecrets:   "[]",
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	initRing := newOutputRing(8, 65536)
	initRing.append(streamStdout, []byte(`{"type":"system","subtype":"init","session_id":"init-only-sid"}`), now)
	f.m.rt.putLive(&liveRun{
		tenant:    tenant,
		runRef:    initOnlyRef,
		transport: TransportStreamJSON,
		ring:      initRing,
	})
	t.Cleanup(func() { f.m.rt.dropLive(tenant, initOnlyRef) })

	for _, ep := range []string{"/activity", "/messages"} {
		r := f.doJSON(http.MethodGet, "/v1/m/sessions/runs/"+initOnlyRef+ep, editorA, nil, hdr)
		if r.code != http.StatusOK || r.body["transcript"] != activityTranscriptPending {
			t.Fatalf("init-only live run GET %s = %d %s, want 200 transcript=pending", ep, r.code, r.raw)
		}
	}

	// 3. Refusals: peer, other department, unconfined editor, and administrator stay refused on all five endpoints.
	for _, tc := range []struct {
		name string
		tok  string
	}{
		{"same department peer", peerSameDept},
		{"other department", otherDept},
		{"unconfined editor", unconfined},
		{"organization administrator", admin},
	} {
		for _, ep := range []string{"/activity", "/messages", "/queue", "/changes", "/git"} {
			r := f.do(http.MethodGet, "/v1/m/sessions/runs/"+liveRef+ep, tc.tok, hdr)
			if r.code != http.StatusNotFound {
				t.Errorf("%s GET %s = %d %s, want 404", tc.name, ep, r.code, r.raw)
			}
			if strings.Contains(r.raw, "Turn four") {
				t.Errorf("%s GET %s leaked live-ring content: %s", tc.name, ep, r.raw)
			}
		}
	}
}
