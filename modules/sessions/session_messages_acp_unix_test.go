// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestAgentSummaryAndMessagesWorkForStoppedOpenCodeExportAndRefuseSecrets(t *testing.T) {
	f, runner := openCodeExportFixture(t, 0)
	ctx := t.Context()

	authr := auth.NewAuthenticator(f.h.st, nil)
	adminP, err := authr.Authenticate(ctx, f.admin)
	if err != nil {
		t.Fatal(err)
	}

	// Stop the OpenCode run and drop its live handle so agentRunMessages must use openCodeHistory.
	f.stop(t)
	f.m.rt.dropLive(f.tenant, f.runRef)

	rec, err := f.m.loadRun(ctx, f.tenant, f.runRef)
	if err != nil {
		t.Fatal(err)
	}
	sid := rec.String(colRunClaimSID)
	fence := rec.Int(colClaimFence)
	if sid == "" {
		sid = "osn_" + model.NewID().String()
		fence = 1
		setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{colRunClaimSID: sid, colClaimFence: fence})
		rec, err = f.m.loadRun(ctx, f.tenant, f.runRef)
		if err != nil {
			t.Fatal(err)
		}
	}
	if rec.String(colRunLauncherUserID) == "" {
		setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{colRunLauncherUserID: adminP.UserID.String()})
		rec, err = f.m.loadRun(ctx, f.tenant, f.runRef)
		if err != nil {
			t.Fatal(err)
		}
	}

	issuer := auth.NewSessionCredentials(authr, func(context.Context, auth.SessionScope) error { return nil })
	bearer, err := issuer.Mint(ctx, adminP, auth.SessionScope{
		TenantID: f.tenant, WorkspaceID: model.NewID(), FolderRef: "test-folder",
		SessionRef: sid, RunRef: f.runRef, Fence: fence,
	})
	if err != nil {
		t.Fatal(err)
	}
	callerSession, err := issuer.Authenticate(ctx, bearer)
	if err != nil {
		t.Fatal(err)
	}

	// 1. agentSummary reads the stopped OpenCode export and returns the final assistant reply.
	if sum := f.m.agentSummary(ctx, f.tenant, rec); sum != "ok, done" {
		t.Fatalf("agentSummary(stopped opencode) = %q, want %q", sum, "ok, done")
	}

	// 2. AgentMessages reads the stopped OpenCode export and returns user + assistant messages.
	raw, err := f.m.AgentMessages(ctx, f.tenant, callerSession, adminP, f.runRef, 10, 0, 0)
	if err != nil {
		t.Fatalf("AgentMessages(stopped opencode) = %v", err)
	}
	dto, ok := raw.(messagesDTO)
	if !ok {
		t.Fatalf("AgentMessages returned %T, want messagesDTO", raw)
	}
	if dto.Driver != providerDriverOpenCode || dto.Transcript != activityTranscriptRead || len(dto.Items) != 2 {
		t.Fatalf("stopped opencode dto = %+v, want driver=opencode transcript=read 2 items", dto)
	}
	if dto.Items[0].Role != messageRoleUser || dto.Items[0].Text != "please list the directory" ||
		dto.Items[1].Role != messageRoleAssistant || dto.Items[1].Text != "ok, done" {
		t.Fatalf("stopped opencode items = %+v", dto.Items)
	}
	if len(runner.specs) != 2 {
		t.Fatalf("export launches = %d, want 2 (agentSummary + AgentMessages)", len(runner.specs))
	}

	// 3. A secret-bearing stopped OpenCode run is refused with 409 BEFORE spawning opencode export.
	setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{colRunGitRead: "binding:owner/repo"})
	if _, err := f.m.AgentMessages(ctx, f.tenant, callerSession, adminP, f.runRef, 10, 0, 0); !errors.Is(err, errActivitySecretBearing) || agentStatus(err) != http.StatusConflict {
		t.Fatalf("AgentMessages(secret-bearing stopped opencode) = %v (status %d), want 409 errActivitySecretBearing", err, agentStatus(err))
	}
	if len(runner.specs) != 2 {
		t.Fatalf("secret-bearing refusal must not spawn opencode export: launches = %d, want 2", len(runner.specs))
	}
	rec, err = f.m.loadRun(ctx, f.tenant, f.runRef)
	if err != nil {
		t.Fatal(err)
	}
	if sum := f.m.agentSummary(ctx, f.tenant, rec); sum != "" {
		t.Fatalf("agentSummary(secret-bearing stopped opencode) = %q, want empty", sum)
	}
	if len(runner.specs) != 2 {
		t.Fatalf("secret-bearing agentSummary must not spawn opencode export: launches = %d, want 2", len(runner.specs))
	}

	// 4. A stopped OpenCode run that used a package registry token is also refused with 409 BEFORE export.
	setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{
		colRunGitRead:         "",
		colRunRegistrySecrets: `[{"env":"NPM_TOKEN","secret":"npm-tok"}]`,
	})
	if _, err := f.m.AgentMessages(ctx, f.tenant, callerSession, adminP, f.runRef, 10, 0, 0); !errors.Is(err, errActivityRegistryToken) || agentStatus(err) != http.StatusConflict {
		t.Fatalf("AgentMessages(registry-token stopped opencode) = %v (status %d), want 409 errActivityRegistryToken", err, agentStatus(err))
	}
	if len(runner.specs) != 2 {
		t.Fatalf("registry-token refusal must not spawn opencode export: launches = %d, want 2", len(runner.specs))
	}
}

// Round 4, R2: a tool home a session's start keeps busy is one answer on every route that
// reads it: never a 4xx; over HTTP a 503 with Retry-After 10 and the module's code; the
// sentence that a session is starting in this account home only to the person whose own
// start holds it, the server's busy sentence to anyone else. The routes: the model list, the
// handoff preview, the handoff itself (after it stopped the session: still the busy answer,
// saying the session was stopped), the agents' read of another session's messages (the
// session MCP tool; it answered 422 «another tool» before), and the attach stream's history
// (a history_wait per wait, then the sentence when the home stays busy).
func TestABusyToolHomeIsOneAnswerOnEveryRoute(t *testing.T) {
	bothStores(t, func(t *testing.T) {
		for _, holder := range []struct {
			name string
			own  bool
		}{{"another person's start holds it", false}, {"the reader's own start holds it", true}} {
			t.Run(holder.name, func(t *testing.T) {
				f, _ := openCodeExportFixture(t, 0)
				f.m.rt.starts.readWait = 100 * time.Millisecond
				ctx := t.Context()
				authr := auth.NewAuthenticator(f.h.st, nil)
				adminP, err := authr.Authenticate(ctx, f.admin)
				if err != nil {
					t.Fatal(err)
				}
				rec, err := f.m.loadRun(ctx, f.tenant, f.runRef)
				if err != nil {
					t.Fatal(err)
				}
				key := startGateKey(providerDriverOpenCode, LaunchSpec{Env: storedReaderEnv(storedProfileSnapshot(rec))})
				person, want := queuePersonOf(f.tenant, "user:someone-else"), "the server is busy starting sessions; try again in a moment"
				if holder.own {
					person, want = queuePersonOf(f.tenant, adminP.Actor()), "OpenCode is starting a session in this account home; try again in a moment"
				}
				held, err := f.m.rt.starts.waitAs(context.Background(), "hold|busy", person, key, 0, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer held.release()
				busy := func(route string, code int, header http.Header, body map[string]any, raw string) {
					t.Helper()
					msg := ""
					if e, ok := body["error"].(map[string]any); ok {
						msg, _ = e["message"].(string)
						if e["code"] != "module_error" {
							t.Errorf("%s: code %v, want module_error: %s", route, e["code"], raw)
						}
					}
					if code != http.StatusServiceUnavailable || header.Get("Retry-After") != "10" || !strings.Contains(msg, want) {
						t.Errorf("%s answered %d Retry-After %q %s; want 503, Retry-After 10, %q", route, code, header.Get("Retry-After"), raw, want)
					}
					if !holder.own && strings.Contains(raw, "OpenCode is starting") {
						t.Errorf("%s names another person's start: %s", route, raw)
					}
				}
				base := "/v1/m/sessions"
				// The model list of the session's own (OpenCode) profile, whose home the start holds.
				r := f.h.doJSON("GET", base+"/provider-profiles/"+rec.String(colRunProfileID)+"/models?refresh=true", f.admin, nil, f.hdr)
				busy("GET /provider-profiles/{ref}/models", r.code, r.header, r.body, r.raw)
				r = f.h.doJSON("GET", base+"/runs/"+f.runRef+"/handoff", f.admin, nil, f.hdr)
				busy("GET /runs/{ref}/handoff", r.code, r.header, r.body, r.raw)
				r = f.post(t, "handoff", map[string]any{"provider_profile_ref": f.b})
				busy("POST /runs/{ref}/handoff", r.code, r.header, r.body, r.raw)
				if !strings.Contains(r.raw, "the session was stopped and can be resumed") {
					t.Errorf("POST /runs/{ref}/handoff does not say the session was stopped: %s", r.raw)
				}

				// The session MCP tool reads another session's messages through AgentMessages.
				f.m.rt.dropLive(f.tenant, f.runRef)
				rec, err = f.m.loadRun(ctx, f.tenant, f.runRef)
				if err != nil {
					t.Fatal(err)
				}
				sid, fence := rec.String(colRunClaimSID), rec.Int(colClaimFence)
				if sid == "" {
					sid, fence = "osn_"+model.NewID().String(), 1
					setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{colRunClaimSID: sid, colClaimFence: fence})
				}
				if rec.String(colRunLauncherUserID) == "" {
					setRunColumns(t, f.m, f.tenant, f.runRef, model.Record{colRunLauncherUserID: adminP.UserID.String()})
				}
				issuer := auth.NewSessionCredentials(authr, func(context.Context, auth.SessionScope) error { return nil })
				bearer, err := issuer.Mint(ctx, adminP, auth.SessionScope{
					TenantID: f.tenant, WorkspaceID: model.NewID(), FolderRef: "test-folder",
					SessionRef: sid, RunRef: f.runRef, Fence: fence,
				})
				if err != nil {
					t.Fatal(err)
				}
				callerSession, err := issuer.Authenticate(ctx, bearer)
				if err != nil {
					t.Fatal(err)
				}
				_, err = f.m.AgentMessages(ctx, f.tenant, callerSession, adminP, f.runRef, 10, 0, 0)
				if status, msg := AgentStatusCode(err); status != http.StatusServiceUnavailable || !strings.Contains(msg, want) {
					t.Errorf("the agents' read of the messages answered %d %q (%v); want 503 %q", status, msg, err, want)
				}
				if seconds, ok := RetryAfter(err); !ok || seconds != 10 {
					t.Errorf("the agents' read of the messages carries no Retry-After 10 (%d, %v)", seconds, ok)
				}
				w := httptest.NewRecorder()
				writeRunErr(w, httptest.NewRequest(http.MethodGet, "/", nil), err)
				if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "10" {
					t.Errorf("the agents' refusal is written %d Retry-After %q", w.Code, w.Header().Get("Retry-After"))
				}

				// The attach stream's history waits, says each wait, then says the home stays busy.
				r = f.h.doJSON("GET", base+"/runs/"+f.runRef+"/attach?history=1", f.admin, nil, f.hdr)
				if n := strings.Count(r.raw, "event: history_wait"); n != historyBusyTries-1 || !strings.Contains(r.raw, `"retry_after":10`) {
					t.Errorf("the attach history said %d waits, want %d with retry_after 10: %s", n, historyBusyTries-1, r.raw)
				}
				if !strings.Contains(r.raw, "event: history") || !strings.Contains(r.raw, want) {
					t.Errorf("the attach history does not end with the busy sentence %q: %s", want, r.raw)
				}
			})
		}
	})
}

// The routes that run a tool to read its home (the model list, a handoff, the agents' read of a
// session's messages, the attach stream's history) answer for the server and not for the tool while
// this server has not taken over yet: 503 with Retry-After, and the stream waits and reads again. On a
// server that does not lead they answer that it does not. The tool runs on neither.
func TestAServerThatMayNotRunAToolSaysSoOnEveryRouteThatReadsItsHome(t *testing.T) {
	const busy = "this server has just taken over; try again in a moment"
	for _, tc := range []struct {
		name             string
		why              error
		code, retryAfter string
		waits            int
		shown            string // what the stream says at its end
	}{
		{"it has not taken over yet", takingOver(busy), "module_error", "10", historyBusyTries - 1, busy},
		{"another server leads", store.ErrNotLeader, "not_leader", "", 0, "is read on the server that leads"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, runner := openCodeExportFixture(t, 0)
			rec, err := f.m.loadRun(t.Context(), f.tenant, f.runRef)
			if err != nil {
				t.Fatal(err)
			}
			f.m.rt.leads.wait = 20 * time.Millisecond
			f.m.rt.leads.set(tc.why, tc.retryAfter != "")
			refused := func(route string, code int, header http.Header, raw string, words ...string) {
				t.Helper()
				if code != http.StatusServiceUnavailable || header.Get("Retry-After") != tc.retryAfter || !strings.Contains(raw, `"`+tc.code+`"`) {
					t.Errorf("%s answered %d Retry-After %q %s; want 503, Retry-After %q, %s", route, code, header.Get("Retry-After"), raw, tc.retryAfter, tc.code)
				}
				for _, w := range words {
					if !strings.Contains(raw, w) {
						t.Errorf("%s does not say %q: %s", route, w, raw)
					}
				}
			}
			base := "/v1/m/sessions"
			r := f.h.doJSON("GET", base+"/provider-profiles/"+rec.String(colRunProfileID)+"/models?refresh=true", f.admin, nil, f.hdr)
			refused("the model list", r.code, r.header, r.raw)
			r = f.h.doJSON("GET", base+"/runs/"+f.runRef+"/handoff", f.admin, nil, f.hdr)
			refused("the handoff's preview", r.code, r.header, r.raw)
			var words []string
			if tc.retryAfter != "" {
				words = []string{busy}
			}
			r = f.post(t, "handoff", map[string]any{"provider_profile_ref": f.b})
			refused("the handoff", r.code, r.header, r.raw, words...)
			// This server may not start the new session, so it does not stop the source for it.
			if state := f.stateOf(t); state != stateRunning || strings.Contains(r.raw, "was stopped") {
				t.Errorf("the refused handoff left the session %s and answered %s, want it running", state, r.raw)
			}

			f.m.rt.dropLive(f.tenant, f.runRef)
			if rec, err = f.m.loadRun(t.Context(), f.tenant, f.runRef); err != nil {
				t.Fatal(err)
			}
			_, err = f.m.agentRunMessages(t.Context(), f.tenant, rec, messageQuery{all: true, text: true, limit: messagesTextPageMax})
			w := httptest.NewRecorder()
			writeRunErr(w, httptest.NewRequest(http.MethodGet, "/", nil), err)
			refused("the agents' read", w.Code, w.Header(), w.Body.String())

			r = f.h.doJSON("GET", base+"/runs/"+f.runRef+"/attach?history=1", f.admin, nil, f.hdr)
			if n := strings.Count(r.raw, "event: history_wait"); n != tc.waits || !strings.Contains(r.raw, tc.shown) {
				t.Errorf("the stream waited %d times, want %d, and must end with %q: %s", n, tc.waits, tc.shown, r.raw)
			}
			if len(runner.specs) != 0 {
				t.Errorf("the tool ran %d times", len(runner.specs))
			}
		})
	}
}
