// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance/testsupport"
)

type sessionResourcePolicyKind string

const (
	resRunCollection   sessionResourcePolicyKind = "run_collection"
	resRunMetadata     sessionResourcePolicyKind = "run_metadata"
	resRunPreviewRead  sessionResourcePolicyKind = "run_preview_read"
	resRunContent      sessionResourcePolicyKind = "run_content"
	resRunStop         sessionResourcePolicyKind = "run_stop"
	resRunWriteAct     sessionResourcePolicyKind = "run_write_act"
	resRunLauncherOnly sessionResourcePolicyKind = "run_launcher_only"
	resRunGitWrite     sessionResourcePolicyKind = "run_git_write"
	resRunOwnTerminal  sessionResourcePolicyKind = "run_own_terminal"

	resLiveCollection sessionResourcePolicyKind = "live_collection"
	resLiveMetadata   sessionResourcePolicyKind = "live_metadata"
	resLiveContent    sessionResourcePolicyKind = "live_content"
	resLiveStream     sessionResourcePolicyKind = "live_stream"

	resWsCollection  sessionResourcePolicyKind = "ws_collection"
	resWsMetadata    sessionResourcePolicyKind = "ws_metadata"
	resWsContentRead sessionResourcePolicyKind = "ws_content_read"
	resWsWrite       sessionResourcePolicyKind = "ws_write"
	resWsTerminal    sessionResourcePolicyKind = "ws_terminal"
	resWsAdmin       sessionResourcePolicyKind = "ws_admin"
	resWsRemoteWrite sessionResourcePolicyKind = "ws_remote_write"
)

// sessionsResourceRoutePolicy classifies EVERY route registered by Module.APIRoutes under
// /runs, /live, /stream, and /workspaces (excluding edition-refusal stubs in sharingRefusals).
// Each route's permission is read directly from APIRoutes; adding a new route in any of these
// resource families without declaring its policy kind fails the census immediately.
var sessionsResourceRoutePolicy = map[string]sessionResourcePolicyKind{
	// Run collection and single-run routes.
	"POST /runs":                                     resRunCollection,
	"GET /runs":                                      resRunCollection,
	"GET /runs/{ref}":                                resRunMetadata,
	"GET /runs/{ref}/preview":                        resRunPreviewRead,
	"POST /runs/{ref}/pin":                           resRunMetadata,
	"DELETE /runs/{ref}/pin":                         resRunMetadata,
	"POST /runs/{ref}/snooze":                        resRunMetadata,
	"DELETE /runs/{ref}/snooze":                      resRunMetadata,
	"POST /runs/{ref}/done":                          resRunMetadata,
	"DELETE /runs/{ref}/done":                        resRunMetadata,
	"POST /runs/{ref}/unread":                        resRunMetadata,
	"DELETE /runs/{ref}/unread":                      resRunMetadata,
	"GET /runs/{ref}/events":                         resRunContent,
	"GET /runs/{ref}/attach":                         resRunContent,
	"GET /runs/{ref}/changes":                        resRunContent,
	"GET /runs/{ref}/changes/file":                   resRunContent,
	"GET /runs/{ref}/outputs":                        resRunContent,
	"GET /runs/{ref}/outputs/file":                   resRunContent,
	"GET /runs/{ref}/checkpoints":                    resRunContent,
	"GET /runs/{ref}/git":                            resRunContent,
	"GET /runs/{ref}/diff":                           resRunContent,
	"GET /runs/{ref}/diff/file":                      resRunContent,
	"GET /runs/{ref}/handoff":                        resRunContent,
	"GET /runs/{ref}/activity":                       resRunContent,
	"GET /runs/{ref}/activity/agents/{agent}":        resRunContent,
	"GET /runs/{ref}/activity/agents/{agent}/lines":  resRunContent,
	"GET /runs/{ref}/activity/agents/{agent}/stream": resRunContent,
	"GET /runs/{ref}/activity/calls/{call}":          resRunContent,
	"GET /runs/{ref}/messages":                       resRunContent,
	"GET /runs/{ref}/queue":                          resRunContent,
	"GET /runs/{ref}/attachments/{id}":               resRunContent,
	"POST /runs/{ref}/title":                         resRunContent,
	"POST /runs/{ref}/stop":                          resRunStop,
	"POST /runs/{ref}/handoff":                       resRunLauncherOnly,
	"POST /runs/{ref}/move":                          resRunLauncherOnly,
	"POST /runs/{ref}/switch":                        resRunLauncherOnly,
	"GET /runs/{ref}/commands":                       resRunWriteAct,
	"POST /runs/{ref}/input":                         resRunWriteAct,
	"POST /runs/{ref}/queue":                         resRunWriteAct,
	"PUT /runs/{ref}/queue":                          resRunWriteAct,
	"PATCH /runs/{ref}/queue/{id}":                   resRunWriteAct,
	"DELETE /runs/{ref}/queue/{id}":                  resRunWriteAct,
	"POST /runs/{ref}/queue/{id}/steer":              resRunWriteAct,
	"POST /runs/{ref}/attachments":                   resRunWriteAct,
	"POST /runs/{ref}/interrupt":                     resRunWriteAct,
	"POST /runs/{ref}/tasks/{task}/stop":             resRunWriteAct,
	"POST /runs/{ref}/resume":                        resRunWriteAct,
	"PUT /runs/{ref}/peers":                          resRunWriteAct,
	"PUT /runs/{ref}/name":                           resRunWriteAct,
	"POST /runs/{ref}/archive":                       resRunWriteAct,
	"DELETE /runs/{ref}/archive":                     resRunWriteAct,
	"POST /runs/{ref}/preview":                       resRunWriteAct,
	"POST /runs/{ref}/cleanup":                       resRunWriteAct,
	"DELETE /runs/{ref}":                             resRunWriteAct,
	"POST /runs/{ref}/checkpoints/{seq}/rewind":      resRunGitWrite,
	"POST /runs/{ref}/git/stage":                     resRunGitWrite,
	"POST /runs/{ref}/git/unstage":                   resRunGitWrite,
	"POST /runs/{ref}/git/commit":                    resRunGitWrite,
	"POST /runs/{ref}/git/merge":                     resRunGitWrite,
	"POST /runs/{ref}/git/branch":                    resRunGitWrite,
	"POST /runs/{ref}/git/init":                      resRunGitWrite,
	"POST /runs/{ref}/git/resolve":                   resRunGitWrite,
	"POST /runs/{ref}/git/continue":                  resRunGitWrite,
	"POST /runs/{ref}/git/abort":                     resRunGitWrite,
	"POST /runs/{ref}/git/resolve-with-agent":        resRunGitWrite,
	"GET /runs/{ref}/terminals":                      resRunOwnTerminal,
	"POST /runs/{ref}/terminals":                     resRunOwnTerminal,
	"GET /runs/{ref}/terminals/{tid}/stream":         resRunOwnTerminal,
	"POST /runs/{ref}/terminals/{tid}/input":         resRunOwnTerminal,
	"POST /runs/{ref}/terminals/{tid}/size":          resRunOwnTerminal,
	"DELETE /runs/{ref}/terminals/{tid}":             resRunOwnTerminal,
	"GET /runs/{ref}/git-trust":                      resRunOwnTerminal,
	"POST /runs/{ref}/git-trust":                     resRunOwnTerminal,
	"DELETE /runs/{ref}/git-trust":                   resRunOwnTerminal,

	// Live observation and stream routes.
	"GET /live":                           resLiveCollection,
	"GET /live/by-id/{live_ref}":          resLiveMetadata,
	"POST /live/by-id/{live_ref}/pin":     resLiveMetadata,
	"DELETE /live/by-id/{live_ref}/pin":   resLiveMetadata,
	"GET /live/{ref}":                     resLiveMetadata,
	"GET /live/by-id/{live_ref}/timeline": resLiveContent,
	"GET /live/{ref}/timeline":            resLiveContent,
	"GET /stream":                         resLiveStream,

	// Workspace and folder file routes.
	"POST /workspaces":                              resWsCollection,
	"GET /workspaces":                               resWsCollection,
	"GET /workspaces/{ref}":                         resWsMetadata,
	"GET /workspaces/{ref}/files":                   resWsMetadata,
	"GET /workspaces/{ref}/files/stat":              resWsMetadata,
	"GET /workspaces/{ref}/files/search":            resWsMetadata,
	"GET /workspaces/{ref}/remote":                  resWsMetadata,
	"PUT /workspaces/{ref}/remote":                  resWsRemoteWrite,
	"DELETE /workspaces/{ref}/remote":               resWsRemoteWrite,
	"GET /workspaces/{ref}/backups":                 resWsMetadata,
	"POST /workspaces/{ref}/restore":                resWsWrite,
	"GET /workspaces/{ref}/quick-commands":          resWsMetadata,
	"POST /workspaces/{ref}/quick-commands":         resWsWrite,
	"PATCH /workspaces/{ref}/quick-commands/{id}":   resWsWrite,
	"DELETE /workspaces/{ref}/quick-commands/{id}":  resWsWrite,
	"GET /workspaces/{ref}/files/raw":               resWsContentRead,
	"GET /workspaces/{ref}/files/archive":           resWsContentRead,
	"PUT /workspaces/{ref}/files/raw":               resWsWrite,
	"POST /workspaces/{ref}/files/dir":              resWsWrite,
	"POST /workspaces/{ref}/files/move":             resWsWrite,
	"DELETE /workspaces/{ref}/files":                resWsWrite,
	"GET /workspaces/{ref}/sftp":                    resWsTerminal,
	"POST /workspaces/{ref}/sftp":                   resWsTerminal,
	"GET /workspaces/{ref}/terminals":               resWsTerminal,
	"POST /workspaces/{ref}/terminals":              resWsTerminal,
	"GET /workspaces/{ref}/terminals/{tid}/stream":  resWsTerminal,
	"POST /workspaces/{ref}/terminals/{tid}/input":  resWsTerminal,
	"POST /workspaces/{ref}/terminals/{tid}/size":   resWsTerminal,
	"DELETE /workspaces/{ref}/terminals/{tid}":      resWsTerminal,
	"GET /workspaces/{ref}/git-trust":               resWsTerminal,
	"POST /workspaces/{ref}/git-trust":              resWsTerminal,
	"DELETE /workspaces/{ref}/git-trust":            resWsTerminal,
	"PATCH /workspaces/{ref}":                       resWsAdmin,
	"DELETE /workspaces/{ref}":                      resWsAdmin,
	"PUT /workspaces/{ref}/setup-command":           resWsAdmin,
	"POST /workspaces/{ref}/setup-command/approve":  resWsAdmin,
	"POST /workspaces/{ref}/wiki":                   resWsAdmin,
	"GET /workspaces/{ref}/project-config":          resWsAdmin,
	"POST /workspaces/{ref}/project-config/approve": resWsAdmin,
}

func isResourceRoutePattern(pattern string) bool {
	return pattern == "/runs" || strings.HasPrefix(pattern, "/runs/") ||
		pattern == "/live" || strings.HasPrefix(pattern, "/live/") ||
		pattern == "/stream" ||
		pattern == "/workspaces" || strings.HasPrefix(pattern, "/workspaces/")
}

// TestSessionsResourceRouteRoleAuthorizationCensus walks every route registered under /runs,
// /live, /stream, and /workspaces across every built-in role (auth.BuiltinRoles) plus custom
// deny/oversight role shapes. Any newly registered route without an explicit entry in
// sessionsResourceRoutePolicy fails immediately.
func TestSessionsResourceRouteRoleAuthorizationCensus(t *testing.T) {
	ctx := context.Background()
	f := newStreamConfinementFixtureScoped(t, store.Config{Engine: store.EngineSQLite, DSN: ":memory:"}, nil, nil)
	// Enable the member role so every role in auth.BuiltinRoles can be provisioned and exercised.
	f.authr.SetMemberRoleGate(func() error { return nil })
	admin := f.adminLogin()
	tenant := f.createOrg(admin, "role-route-census")
	hdr := tenantHdr(tenant)

	// 1. Census completeness check: EVERY route registered by Module.APIRoutes must declare a
	// non-empty permission present in Module.Permissions() that obeys built-in role verb-tier
	// invariants, and every route in the resource families (/runs, /live, /stream, /workspaces)
	// must also have an explicit authorization policy kind in sessionsResourceRoutePolicy.
	declaredPerms := map[auth.Permission]bool{}
	for _, p := range f.m.Permissions() {
		declaredPerms[p] = true
	}
	census := sessionRouteCensus{}
	f.m.APIRoutes(census)
	stubs := sharingRefusals(f.m)
	seen := map[string]bool{}
	var runAndLiveSingleRoutes, wsSingleRoutes []string
	for route, info := range census {
		if info.perm == "" {
			t.Errorf("route %s declares no permission", route)
		} else if !declaredPerms[info.perm] {
			t.Errorf("route %s uses undeclared permission %q (missing from Module.Permissions())", route, info.perm)
		}
		// Verify built-in role verb-tier invariants across EVERY route of the module.
		permStr := string(info.perm)
		isWrite := strings.HasSuffix(permStr, ":write")
		isAdmin := strings.HasSuffix(permStr, ":admin")
		for _, role := range auth.BuiltinRoles {
			granted := auth.RoleGrants(role, info.perm)
			switch {
			case role == auth.RoleViewer && (isWrite || isAdmin || info.perm == permRunOutput || info.perm == permTerminal):
				if granted {
					t.Errorf("%s: viewer unexpectedly holds %q", route, info.perm)
				}
			case role == auth.RoleMember && (isAdmin || info.perm == permTerminal || info.perm == permRunGit):
				if granted {
					t.Errorf("%s: member unexpectedly holds %q", route, info.perm)
				}
			case role == auth.RoleEditor && isAdmin:
				if granted {
					t.Errorf("%s: editor unexpectedly holds %q", route, info.perm)
				}
			}
		}
		_, pattern, _ := strings.Cut(route, " ")
		if !isResourceRoutePattern(pattern) || stubs[route] {
			continue
		}
		seen[route] = true
		kind, ok := sessionsResourceRoutePolicy[route]
		if !ok {
			t.Errorf("unclassified route %s (perm=%q): add an authorization decision to sessionsResourceRoutePolicy", route, info.perm)
			continue
		}
		if strings.HasPrefix(pattern, "/runs/") && !info.run {
			t.Errorf("route %s is under /runs/ but is not registered as a run entity", route)
		}
		switch kind {
		case resRunMetadata, resRunPreviewRead, resRunContent, resRunStop, resRunWriteAct, resRunLauncherOnly, resRunGitWrite, resRunOwnTerminal, resLiveMetadata, resLiveContent:
			runAndLiveSingleRoutes = append(runAndLiveSingleRoutes, route)
		case resWsMetadata, resWsContentRead, resWsWrite, resWsTerminal, resWsAdmin, resWsRemoteWrite:
			wsSingleRoutes = append(wsSingleRoutes, route)
		}
	}
	for route := range sessionsResourceRoutePolicy {
		if !seen[route] {
			t.Errorf("sessionsResourceRoutePolicy names stale route %s not registered by APIRoutes", route)
		}
	}
	sort.Strings(runAndLiveSingleRoutes)
	sort.Strings(wsSingleRoutes)

	// 2. Provision a folder, a run owned by a separate launcher, and tokens for every built-in
	// role plus custom policy shapes (content-denied editor, oversight+stop viewer, stop-only viewer).
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), []byte("census-folder-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wsCreated := f.doJSON("POST", "/v1/m/sessions/workspaces", admin, map[string]any{"root_path": root, "name": "census-ws"}, hdr)
	if wsCreated.code != http.StatusCreated {
		t.Fatalf("create workspace = %d %s", wsCreated.code, wsCreated.raw)
	}
	wsRef, _ := wsCreated.body["workspace_ref"].(string)
	wsID, _ := launchTargetWorkspaces(t, f.m, tenant)

	launcherTok := f.memberAs(t, admin, tenant, "launcher@census.test", "", auth.RoleEditor)
	userOf := func(tok string) string {
		t.Helper()
		p, err := f.authr.Authenticate(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		return p.UserID.String()
	}
	launcherID := userOf(launcherTok)
	const targetRun, targetLegacySession = "run-census-target", "legacy-census-session"
	seedLaunchTargetRun(t, f.m, tenant, wsID, targetRun, nil, func(rec model.Record) {
		rec[colRunLauncherUserID] = launcherID
		rec[colRunName] = "launcher-private-run"
		rec[colRunTitle] = "secret first message title"
		rec[colWorkspaceRef] = wsRef
		rec[colRunWorkspacePath] = root
	})
	var targetScopedLive, targetLegacyLive string
	if err := f.st.Mutate(ctx, tenant, func(sc store.Scope) error {
		liveRepo, err := sc.Ext(liveKind)
		if err != nil {
			return err
		}
		tlRepo, err := sc.Ext(timelineKind)
		if err != nil {
			return err
		}
		at := model.NewTimestamp(time.Now()).String()
		mkLive := func(sid, obsScope string) (string, error) {
			rec := model.Record{
				colSessionRef: sid, colLiveRunRef: targetRun,
				colInputTokens: int64(5), colOutputTokens: int64(2), colCostMicroUSD: int64(0),
				colEventCount: int64(1), colToolCalls: int64(1),
				colFirstEventAt: at, colLastEventAt: at,
				colCurrentTool: "Read", colCurrentRes: "/secret/file.txt",
			}
			if obsScope != "" {
				rec[colObservationScope] = obsScope
			}
			created, err := liveRepo.Create(ctx, rec)
			if err != nil {
				return "", err
			}
			id := created.String(model.ColID)
			tl := model.Record{
				colTLSessionRef: sid, colTLAt: at, colTLKind: tlTool,
				colTLToolRef: "Read", colTLResource: "/secret/file.txt", colTLTitle: "secret timeline title",
			}
			if obsScope != "" {
				tl[colTLLiveRef] = id
			}
			_, err = tlRepo.Create(ctx, tl)
			return id, err
		}
		if targetScopedLive, err = mkLive("scoped-census-sid", "managed:census"); err != nil {
			return err
		}
		targetLegacyLive, err = mkLive(targetLegacySession, "")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_ = targetLegacyLive

	type censusCaller struct {
		name          string
		role          string
		token         string
		hasOversight  bool
		hasStop       bool
		contentDenied bool
		isAdmin       bool
	}
	var callers []censusCaller
	for _, role := range auth.BuiltinRoles {
		tok := f.memberAs(t, admin, tenant, "builtin-"+role+"@census.test", "", role)
		callers = append(callers, censusCaller{
			name:         role,
			role:         role,
			token:        tok,
			hasOversight: auth.RoleGrants(role, permOversightRead),
			hasStop:      auth.RoleGrants(role, permRunStop),
			isAdmin:      auth.RoleGrants(role, permRunAdmin),
		})
	}
	// Custom role 1: editor with sessions:workspace-content:read denied.
	contentDeniedTok := f.memberAs(t, admin, tenant, "content-denied@census.test", "", auth.RoleEditor)
	contentDeniedUID := userOf(contentDeniedTok)
	// Custom role 2: viewer with sessions:oversight:read + sessions:stop:write + deny workspace-content:read.
	overseerTok := f.memberAs(t, admin, tenant, "overseer-stop@census.test", "", auth.RoleViewer)
	overseerUID := userOf(overseerTok)
	// Custom role 3: viewer with sessions:stop:write ONLY (no oversight:read).
	stopOnlyTok := f.memberAs(t, admin, tenant, "stop-only@census.test", "", auth.RoleViewer)
	stopOnlyUID := userOf(stopOnlyTok)

	testsupport.SeedCedar(t, f.st, tenant, strings.Join([]string{
		`forbid(principal in User::"` + contentDeniedUID + `", action == Action::"sessions:workspace-content:read", resource);`,
		`permit(principal in User::"` + overseerUID + `", action == Action::"sessions:oversight:read", resource);`,
		`permit(principal in User::"` + overseerUID + `", action == Action::"sessions:stop:write", resource);`,
		`forbid(principal in User::"` + overseerUID + `", action == Action::"sessions:workspace-content:read", resource);`,
		`permit(principal in User::"` + stopOnlyUID + `", action == Action::"sessions:stop:write", resource);`,
	}, "\n")+"\n", f.gov)

	callers = append(callers,
		censusCaller{name: "editor_content_denied", role: auth.RoleEditor, token: contentDeniedTok, hasStop: true, contentDenied: true},
		censusCaller{name: "viewer_oversight_stop_content_denied", role: auth.RoleViewer, token: overseerTok, hasOversight: true, hasStop: true, contentDenied: true},
		censusCaller{name: "viewer_stop_only", role: auth.RoleViewer, token: stopOnlyTok, hasStop: true},
	)

	expandRunPath := func(pattern string) string {
		return routeParam.ReplaceAllStringFunc(pattern, func(param string) string {
			switch {
			case param == "{live_ref}":
				return targetScopedLive
			case param == "{ref}" && strings.HasPrefix(pattern, "/live/"):
				return targetLegacySession
			case param == "{ref}":
				return targetRun
			case param == "{seq}":
				return "1"
			default:
				return "x1"
			}
		})
	}

	// 3. Verify the launcher keeps honest read access to their own session and live timelines.
	t.Run("launcher_reads_own_session", func(t *testing.T) {
		for _, p := range []string{
			"/v1/m/sessions/runs/" + targetRun,
			"/v1/m/sessions/runs/" + targetRun + "/queue",
			"/v1/m/sessions/live/by-id/" + targetScopedLive + "/timeline",
			"/v1/m/sessions/live/" + targetLegacySession + "/timeline",
		} {
			got := f.do("GET", p, launcherTok, hdr)
			if got.code != http.StatusOK {
				t.Errorf("launcher GET %s = %d %s, want 200", p, got.code, got.raw)
			}
		}
	})

	// 4. Walk EVERY single-session / live route across EVERY role under oversight OFF and ON.
	for _, mode := range []struct {
		name      string
		oversight bool
	}{
		{"oversight_off", false},
		{"oversight_on", true},
	} {
		t.Run("sessions_"+mode.name, func(t *testing.T) {
			if mode.oversight {
				f.m.rt.SteerOthers = steerOthersLicensed
			} else {
				f.m.rt.SteerOthers = nil
			}
			for _, c := range callers {
				t.Run(c.name, func(t *testing.T) {
					for _, route := range runAndLiveSingleRoutes {
						method, pattern, _ := strings.Cut(route, " ")
						kind := sessionsResourceRoutePolicy[route]
						// Avoid mutating or deleting the shared target run when an admin under oversight
						// is allowed to reach write/git acts; those positive oversight acts are covered
						// by dedicated tests. Here we verify every refused/concealed route returns 404.
						mustBeConcealed := !mode.oversight ||
							kind == resRunContent ||
							kind == resLiveContent ||
							kind == resRunLauncherOnly ||
							kind == resRunOwnTerminal ||
							(!c.isAdmin && (!c.hasOversight || (kind != resRunMetadata && kind != resLiveMetadata && (kind != resRunStop || !c.hasStop))))
						if !mustBeConcealed {
							continue
						}
						got := f.doJSON(method, "/v1/m/sessions"+expandRunPath(pattern), c.token, map[string]any{}, hdr)
						if got.code != http.StatusNotFound {
							t.Errorf("%s %s (role=%s oversight=%v) = %d %s, want 404", method, pattern, c.name, mode.oversight, got.code, got.raw)
						}
						for _, leaked := range []string{"secret first message title", "secret timeline title", "/secret/file.txt"} {
							if strings.Contains(got.raw, leaked) {
								t.Errorf("%s %s disclosed %q to %s: %s", method, pattern, leaked, c.name, got.raw)
							}
						}
					}
					// GET /cockpit lists only the caller's own sessions in work, even under oversight.
					cockpit := f.do("GET", "/v1/m/sessions/cockpit", c.token, hdr)
					if cockpit.code != http.StatusOK {
						t.Errorf("GET /cockpit (role=%s oversight=%v) = %d %s, want 200", c.name, mode.oversight, cockpit.code, cockpit.raw)
					}
					for _, leaked := range []string{targetRun, "launcher-private-run", "secret first message title"} {
						if strings.Contains(cockpit.raw, leaked) {
							t.Errorf("GET /cockpit disclosed %q to %s (oversight=%v): %s", leaked, c.name, mode.oversight, cockpit.raw)
						}
					}
				})
			}
		})
	}

	// 5. Walk workspace / folder file routes across every built-in role + content-denied roles,
	// checking both refusals and honest 200 reads.
	t.Run("workspaces", func(t *testing.T) {
		for _, c := range callers {
			t.Run(c.name, func(t *testing.T) {
				for _, route := range wsSingleRoutes {
					method, pattern, _ := strings.Cut(route, " ")
					kind := sessionsResourceRoutePolicy[route]
					perm := census[route].perm
					// Skip destructive workspace deletion and streaming terminal endpoints in this matrix loop.
					if route == "DELETE /workspaces/{ref}" || strings.HasSuffix(pattern, "/stream") {
						continue
					}
					path := strings.ReplaceAll(pattern, "{ref}", wsRef)
					path = strings.ReplaceAll(path, "{tid}", "missing-tid")
					query := ""
					switch {
					case method == http.MethodPut && pattern == "/workspaces/{ref}/files/raw":
						query = "?path=write-probe.txt"
					case method == http.MethodDelete && pattern == "/workspaces/{ref}/files":
						query = "?path=delete-probe.txt"
					case pattern == "/workspaces/{ref}/files/raw", pattern == "/workspaces/{ref}/files/stat", pattern == "/workspaces/{ref}/files/archive":
						query = "?path=secret.txt"
					case pattern == "/workspaces/{ref}/files/search":
						query = "?in=content&q=census-folder-secret"
					}
					got := f.doJSON(method, "/v1/m/sessions"+path+query, c.token, map[string]any{}, hdr)
					if c.contentDenied && (kind == resWsContentRead || kind == resWsTerminal) {
						hasMissingTID := strings.Contains(pattern, "{tid}")
						refused := got.code == http.StatusForbidden || (hasMissingTID && got.code == http.StatusNotFound)
						if !refused {
							t.Errorf("content-denied %s %s = %d %s, want 403 (or 404 for unknown {tid})", c.name, route, got.code, got.raw)
						}
						if strings.Contains(got.raw, "census-folder-secret") {
							t.Errorf("content-denied %s %s disclosed folder content: %s", c.name, route, got.raw)
						}
					}
					if c.contentDenied && pattern == "/workspaces/{ref}/files/search" {
						if got.code == http.StatusOK || strings.Contains(got.raw, "census-folder-secret") {
							t.Errorf("content-denied %s content search = %d %s, want refusal without content", c.name, got.code, got.raw)
						}
					}
					if !c.contentDenied && auth.RoleGrants(c.role, perm) {
						if route == "GET /workspaces/{ref}/files" && got.code != http.StatusOK {
							t.Errorf("allowed %s %s = %d %s, want 200", c.name, route, got.code, got.raw)
						}
						if route == "GET /workspaces/{ref}/files/raw" {
							if got.code != http.StatusOK || !strings.Contains(got.raw, "census-folder-secret") {
								t.Errorf("allowed %s %s = %d %s, want 200 with file bytes", c.name, route, got.code, got.raw)
							}
						}
					}
					if !auth.RoleGrants(c.role, perm) {
						if got.code != http.StatusForbidden && got.code != http.StatusNotFound {
							t.Errorf("role %s without %q on %s = %d %s, want 403 or 404", c.name, perm, route, got.code, got.raw)
						}
					}
				}
			})
		}
	})
}
