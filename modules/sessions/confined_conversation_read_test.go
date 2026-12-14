// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
