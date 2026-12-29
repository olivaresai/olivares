// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/audit"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/secure"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/governance"
	"github.com/olivaresai/olivares/sdk"
)

const permTenantAdmin = auth.Permission("tenant:admin")

// answeredYes is a caller who is both a run and a tenant administrator.
var answeredYes = callerAsks{
	runUnrestricted: func() bool { return true },
	secretEnv:       func() bool { return true },
	secretStepUp:    func() error { return nil },
}

// B4.10c: a launch or a resume asks the authorizer "is this caller a run
// administrator?" and "may this caller give vault secrets?" only when its effective
// terms make the answer decide something: the full preset, or secret_env/git_read.
// Every question asked is recorded as an authorization decision, so a default launch
// must write neither record.

// questionedAuthorizer answers from allow and keeps what it was asked.
type questionedAuthorizer struct {
	mu    sync.Mutex
	allow map[auth.Permission]bool
	asked []auth.Permission
}

func (a *questionedAuthorizer) Authorize(_ context.Context, req auth.Request) auth.Decision {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, req.Permission)
	return auth.Decision{Allow: a.allow[req.Permission]}
}

func (a *questionedAuthorizer) count(p auth.Permission) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	n := 0
	for _, got := range a.asked {
		if got == p {
			n++
		}
	}
	return n
}

func (a *questionedAuthorizer) reset() { //nolint:unused // used by modules/sessions/templates_launch_caller_questions_test.go (//go:build enterprise)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = nil
}

// unrestrictedProfileAccess isolates caller-question tests from profile/tool assignment gating
// so the questioned authorizer sees only the run/tenant administration questions under test.
type unrestrictedProfileAccess struct{}

func (unrestrictedProfileAccess) MayUse(context.Context, model.TenantID, auth.Principal, string, string) (bool, error) {
	return true, nil
}

func (unrestrictedProfileAccess) Limited(context.Context, model.TenantID, auth.Principal, string, string) (bool, error) {
	return false, nil
}

func (unrestrictedProfileAccess) Forbidden(context.Context, model.TenantID, auth.Principal, string) (bool, error) {
	return false, nil
}

func (unrestrictedProfileAccess) Assigned(context.Context, model.TenantID, auth.Principal, string) (bool, error) {
	return true, nil
}

func (unrestrictedProfileAccess) AssignedTool(context.Context, model.TenantID, auth.Principal, string) (bool, error) {
	return true, nil
}

var callerQuestionServers sync.Map // *Module -> *callerQuestionServer

type callerQuestionServer struct {
	srv   *api.Server
	authr *auth.Authenticator
	admin auth.Principal
}

// bindCallerQuestionServer attaches an ungated api.Server to m so direct handler calls
// carry a served ModuleContext where GatedRouteEdition does not reject templates as
// Community; these tests isolate the caller-question authorizer, not edition gating.
func bindCallerQuestionServer(t *testing.T, m *Module, st store.Store, tenant model.TenantID) *callerQuestionServer {
	t.Helper()
	auth.SetTestHashParams(auth.TestArgonMemKiB, auth.TestArgonTime, auth.TestArgonThreads)
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := audit.NewSigner(priv)
	if err != nil {
		t.Fatal(err)
	}
	authr := auth.NewAuthenticator(st, nil)
	srv, err := api.New(api.Options{
		Store:         st,
		Authenticator: authr,
		Authorizer:    auth.NewAuthorizer(nil),
		Signer:        signer,
		SetupToken:    secure.NewSetupToken(filepath.Join(t.TempDir(), "setup.token")),
		Version:       "test",
		Modules:       []api.Module{m},
	})
	if err != nil {
		t.Fatal(err)
	}
	const pw = "fixture-password-2026!"
	const adminEmail = "caller-admin@example.invalid"
	if _, _, err := authr.BootstrapSuperadminOwning(t.Context(), adminEmail, pw, tenant); err != nil {
		t.Fatal(err)
	}
	adminTok, _, err := authr.Login(t.Context(), adminEmail, pw, "test")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := authr.Authenticate(t.Context(), adminTok)
	if err != nil {
		t.Fatal(err)
	}
	s := &callerQuestionServer{srv: srv, authr: authr, admin: admin}
	callerQuestionServers.Store(m, s)
	t.Cleanup(func() { callerQuestionServers.Delete(m) })
	return s
}

func (s *callerQuestionServer) moduleContext(t *testing.T, tenant model.TenantID, superadmin bool) api.ModuleContext {
	t.Helper()
	ctx := t.Context()
	p := s.admin
	if !superadmin {
		email := fmt.Sprintf("caller-%s@example.invalid", model.NewID().String())
		const pw = "fixture-password-2026!"
		if _, _, err := s.authr.CreateUserWithMembership(ctx, s.admin, auth.NewUser{
			Email: email, Password: pw, Tenant: tenant, Role: "viewer",
		}); err != nil {
			t.Fatal(err)
		}
		tok, _, err := s.authr.Login(ctx, email, pw, "test")
		if err != nil {
			t.Fatal(err)
		}
		p, err = s.authr.Authenticate(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
	}
	ref, ok := p.Ref()
	if !ok {
		t.Fatal("authenticated caller has no principal ref")
	}
	_, mc, err := s.srv.ModuleOperationContext(ctx, ref, tenant, "sessions")
	if err != nil {
		t.Fatalf("ModuleOperationContext: %v", err)
	}
	mc.Admission = nil
	return mc
}

func callerQuestionsHarness(t *testing.T, allow map[auth.Permission]bool, opts ...Option) (*Module, model.TenantID, *fakeRunner, *questionedAuthorizer) {
	t.Helper()
	fr := &fakeRunner{initSID: "sess-questions"}
	m, st, tenant, _ := newRuntimeHarness(t, append([]Option{WithRunner(fr), WithCredentialSource(staticCred())}, opts...)...)
	az := &questionedAuthorizer{allow: allow}
	WithWorkAuthorizer(az)(m)
	if m.rt.ProfileAccess == nil {
		m.rt.ProfileAccess = unrestrictedProfileAccess{}
	}
	// callerContext is a new account on every call, so a resume here is always another
	// person's. These tests measure the questions a launch or resume asks, not the edition
	// of steering (edition_steering_test.go), so the Business seam is open.
	m.rt.SteerOthers = steerOthersLicensed
	bindCallerQuestionServer(t, m, st, tenant)
	return m, tenant, fr, az
}

func callerContext(tenant model.TenantID) api.ModuleContext {
	return api.ModuleContext{Tenant: tenant, Principal: auth.Principal{UserID: model.NewID()}}
}

func callerContextFor(t *testing.T, m *Module, tenant model.TenantID) api.ModuleContext {
	t.Helper()
	if raw, ok := callerQuestionServers.Load(m); ok {
		return raw.(*callerQuestionServer).moduleContext(t, tenant, false)
	}
	return callerContext(tenant)
}

// servedContext is the context the server's own chain hands a handler these tests call
// themselves: it carries the deployment's administrative step-up, none saved here.
func servedContext(ctx context.Context) context.Context {
	return auth.WithStepUpSource(ctx, func(context.Context) (string, error) { return auth.StepUpNone, nil })
}

func postRun(t *testing.T, m *Module, tenant model.TenantID, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	body["transport"], body["isolation"] = "stream-json", "native"
	body["provider_profile_ref"] = ensureRuntimeTestProfileRef(t, m, tenant)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/v1/m/sessions/runs", bytes.NewReader(raw))
	m.handleCreateRun(w, r.WithContext(servedContext(r.Context())), callerContextFor(t, m, tenant))
	return w
}

func postResume(t *testing.T, m *Module, tenant model.TenantID, runRef string) *httptest.ResponseRecorder {
	t.Helper()
	route := chi.NewRouteContext()
	route.URLParams.Add("ref", runRef)
	r := httptest.NewRequest(http.MethodPost, "/v1/m/sessions/runs/"+runRef+"/resume", nil)
	r = r.WithContext(context.WithValue(servedContext(r.Context()), chi.RouteCtxKey, route))
	w := httptest.NewRecorder()
	m.handleResumeRun(w, r, callerContextFor(t, m, tenant))
	return w
}

func requireStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status = %d, want %d: %s", w.Code, want, w.Body.String())
	}
}

// A default launch, whatever the non-full preset, writes no question record.
func TestCreateAsksNoCallerQuestionForALaunchThatNeedsNone(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"", "default", "plan", "acceptEdits"} {
		t.Run("mode="+mode, func(t *testing.T) {
			m, tenant, fr, az := callerQuestionsHarness(t, nil)
			requireStatus(t, postRun(t, m, tenant, map[string]any{"permission_mode": mode}), http.StatusCreated)
			if n := az.count(permRunAdmin) + az.count(permTenantAdmin); n != 0 {
				t.Fatalf("a launch in mode %q asked %d caller questions (%v), want none", mode, n, az.asked)
			}
			if launchCount(fr) != 1 {
				t.Fatalf("launches = %d, want 1", launchCount(fr))
			}
		})
	}
}

// The full preset still asks for run administration, once, and the answer still decides.
func TestCreateFullStillAsksRunAdministrationOnce(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		allow  bool
		status int
		starts int
	}{
		"administrator": {true, http.StatusCreated, 1},
		"not":           {false, http.StatusForbidden, 0},
	} {
		t.Run(name, func(t *testing.T) {
			m, tenant, fr, az := callerQuestionsHarness(t, map[auth.Permission]bool{permRunAdmin: tc.allow})
			requireStatus(t, postRun(t, m, tenant, map[string]any{"permission_mode": permModeBypass}), tc.status)
			if got := az.count(permRunAdmin); got != 1 {
				t.Fatalf("run administration asked %d times, want once", got)
			}
			if got := az.count(permTenantAdmin); got != 0 {
				t.Fatalf("tenant administration asked %d times for a launch with no secrets", got)
			}
			if launchCount(fr) != tc.starts {
				t.Fatalf("launches = %d, want %d", launchCount(fr), tc.starts)
			}
		})
	}
}

// secret_env and git_read ask tenant administration, once, and a refusal stands; a
// launch that names neither never asks it.
func TestCreateAsksTenantAdministrationOnlyForSecretsOrGitRead(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]map[string]any{
		"secret_env": {"permission_mode": "default", "secret_env": []SecretEnvRef{{Env: "GITHUB_TOKEN", Secret: "env/github"}}},
		"git_read":   {"permission_mode": "default", "git_read": "binding-1:acme/repo"},
	} {
		t.Run(name, func(t *testing.T) {
			m, tenant, fr, az := callerQuestionsHarness(t, map[auth.Permission]bool{permRunAdmin: true})
			requireStatus(t, postRun(t, m, tenant, body), http.StatusForbidden)
			if got := az.count(permTenantAdmin); got != 1 {
				t.Fatalf("tenant administration asked %d times, want once", got)
			}
			if got := az.count(permRunAdmin); got != 0 {
				t.Fatalf("run administration asked %d times for a non-full launch", got)
			}
			if launchCount(fr) != 0 {
				t.Fatal("a refused secret launch started a child")
			}
		})
	}
}

// A tenant administrator's secret launch is allowed: the one question, answered yes,
// gives the child its secret.
func TestCreateSecretEnvAllowedForATenantAdministrator(t *testing.T) {
	t.Parallel()
	vault := newFakeVault()
	m, tenant, fr, az := callerQuestionsHarness(t, map[auth.Permission]bool{permTenantAdmin: true}, WithProviderSecretVault(vault))
	vault.values[tenant.String()+"|env/github"] = secretCanary

	requireStatus(t, postRun(t, m, tenant, map[string]any{
		"permission_mode": "default", "secret_env": githubSecretEnv,
	}), http.StatusCreated)
	if got, other := az.count(permTenantAdmin), az.count(permRunAdmin); got != 1 || other != 0 {
		t.Fatalf("asked tenant administration %d and run administration %d times, want 1 and 0", got, other)
	}
	if got, _ := specEnvValue(fr.lastSpec(), "GITHUB_TOKEN"); got != secretCanary {
		t.Fatal("an allowed secret launch did not give the child its secret")
	}
}

func stoppedRun(t *testing.T, m *Module, tenant model.TenantID, p CreateRunParams) string {
	t.Helper()
	ctx := context.Background()
	p.Transport, p.Isolation, p.Actor, p.ActorKind = TransportStreamJSON, IsolationNative, actorU, actorKindU
	dto, err := createProfiledTestRun(t, m, ctx, tenant, p)
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	waitFor(t, "the session id", func() bool {
		rec, lerr := m.loadRun(ctx, tenant, dto.RunRef)
		return lerr == nil && rec.String(colClaudeSessionID) != ""
	})
	if _, err := m.stopRun(ctx, tenant, dto.RunRef, actorU, actorKindU); err != nil {
		t.Fatalf("stopRun: %v", err)
	}
	return dto.RunRef
}

// A resume of a default session asks nothing; a resume of a full one asks run
// administration once, though the handler judges the stored mode first and the
// launch judges the effective one.
func TestResumeAsksOnlyTheQuestionsTheSessionNeeds(t *testing.T) {
	t.Parallel()
	m, tenant, fr, az := callerQuestionsHarness(t, map[auth.Permission]bool{permRunAdmin: true})
	plain := stoppedRun(t, m, tenant, CreateRunParams{PermissionMode: "default"})
	// Separate runs under one profile must have distinct provider session IDs.
	fr.initSID = "sess-full"
	full := stoppedRun(t, m, tenant, CreateRunParams{PermissionMode: permModeBypass, MayRunUnrestricted: true})

	fr.initSID = "sess-questions"
	requireStatus(t, postResume(t, m, tenant, plain), http.StatusOK)
	if n := az.count(permRunAdmin) + az.count(permTenantAdmin); n != 0 {
		t.Fatalf("resuming a default session asked %d caller questions (%v), want none", n, az.asked)
	}
	fr.initSID = "sess-full"
	requireStatus(t, postResume(t, m, tenant, full), http.StatusOK)
	if got, other := az.count(permRunAdmin), az.count(permTenantAdmin); got != 1 || other != 0 {
		t.Fatalf("resuming a full session asked run administration %d and tenant administration %d times, want 1 and 0", got, other)
	}
}

// A session that was given vault secrets asks tenant administration on resume; a
// session that was not never does.
func TestResumeAsksTenantAdministrationOnlyForASessionWithSecrets(t *testing.T) {
	t.Parallel()
	vault := newFakeVault()
	m, tenant, fr, az := callerQuestionsHarness(t, nil, WithProviderSecretVault(vault))
	vault.values[tenant.String()+"|env/github"] = secretCanary
	withSecrets := stoppedRun(t, m, tenant, CreateRunParams{PermissionMode: "default", SecretEnv: githubSecretEnv, MayUseSecretEnv: true, asks: stepUpMet})
	fr.initSID = "sess-plain"
	plain := stoppedRun(t, m, tenant, CreateRunParams{PermissionMode: "default"})
	before := launchCount(fr)

	requireStatus(t, postResume(t, m, tenant, plain), http.StatusOK)
	if got := az.count(permTenantAdmin); got != 0 {
		t.Fatalf("resuming a session with no secrets asked tenant administration %d times", got)
	}
	requireStatus(t, postResume(t, m, tenant, withSecrets), http.StatusForbidden)
	if got := az.count(permTenantAdmin); got != 1 {
		t.Fatalf("resuming a session with secrets asked tenant administration %d times, want once", got)
	}
	if launchCount(fr) != before+1 {
		t.Fatalf("launches = %d, want only the plain resume (%d)", launchCount(fr), before+1)
	}
}

// Exercise the real PDP and its recording context, then flush through the same
// governance writer as the API after the handler's store callbacks have returned.
// Counting a test authorizer's calls alone cannot catch a lost recording context.
func TestLaunchCallerQuestionsRetainTheirAnswers(t *testing.T) {
	for _, resume := range []bool{false, true} {
		for _, allow := range []bool{false, true} {
			for _, kind := range []string{"plain", "full", "secret", "template-full", "template-secret"} {
				name := fmt.Sprintf("resume=%t/allow=%t/%s", resume, allow, kind)
				t.Run(name, func(t *testing.T) {
					vault := newFakeVault()
					fr := &fakeRunner{initSID: "sess-retained"}
					m, st, tenant, _ := newRuntimeHarness(t, WithRunner(fr), WithCredentialSource(staticCred()), WithProviderSecretVault(vault))
					WithWorkAuthorizer(auth.NewAuthorizer(nil))(m)
					// The run is launched as a fixed actor and resumed by another account; this
					// test measures the questions asked, not the edition of steering.
					m.rt.SteerOthers = steerOthersLicensed
					vault.values[tenant.String()+"|env/github"] = secretCanary
					mc := bindCallerQuestionServer(t, m, st, tenant).moduleContext(t, tenant, allow)
					principal := mc.Principal
					ref := ensureRuntimeTestProfileRef(t, m, tenant)
					m.rt.ProfileAccess = fixtureToolAssignment{tenant: tenant, drivers: []string{"claude"}, profiles: []string{ref}, users: []model.ID{principal.UserID}}
					p := CreateRunParams{PermissionMode: "default", MayRunUnrestricted: true, MayUseSecretEnv: true, asks: stepUpMet}
					body := map[string]any{"transport": "stream-json", "isolation": "native", "permission_mode": "default", "provider_profile_ref": ref}
					var permission auth.Permission
					switch kind {
					case "full":
						p.PermissionMode, body["permission_mode"], permission = permModeBypass, permModeBypass, permRunAdmin
					case "secret":
						p.SecretEnv, body["secret_env"], permission = githubSecretEnv, githubSecretEnv, permTenantAdmin
					case "template-full":
						if !templatesHeld {
							t.Skip("session templates are part of Olivares AI Engineer; this build does not carry them")
						}
						p.TemplateID = seedTemplate(t, m, tenant, "Full", tplBody{Settings: &tplSettings{PermissionMode: permModeBypass}})
						p.PermissionMode = ""
						body["permission_mode"], body["template_id"], permission = "", p.TemplateID, permRunAdmin
					case "template-secret":
						if !templatesHeld {
							t.Skip("session templates are part of Olivares AI Engineer; this build does not carry them")
						}
						p.TemplateID = seedTemplate(t, m, tenant, "Secret", tplBody{Settings: &tplSettings{SecretEnv: githubSecretEnv}})
						body["template_id"], permission = p.TemplateID, permTenantAdmin
					}
					var records []auth.AuthorizationRecord
					ctx := auth.WithAuthorizationRecording(servedContext(t.Context()), func(record auth.AuthorizationRecord) { records = append(records, record) })
					w := httptest.NewRecorder()
					wantStatus := http.StatusCreated
					if resume {
						ref := stoppedRun(t, m, tenant, p)
						route := chi.NewRouteContext()
						route.URLParams.Add("ref", ref)
						ctx = context.WithValue(ctx, chi.RouteCtxKey, route)
						m.handleResumeRun(w, httptest.NewRequest(http.MethodPost, "/v1/m/sessions/runs/"+ref+"/resume", nil).WithContext(ctx), mc)
						wantStatus = http.StatusOK
					} else {
						raw, err := json.Marshal(body)
						if err != nil {
							t.Fatal(err)
						}
						m.handleCreateRun(w, httptest.NewRequest(http.MethodPost, "/v1/m/sessions/runs", bytes.NewReader(raw)).WithContext(ctx), mc)
					}
					if permission != "" && !allow {
						wantStatus = http.StatusForbidden
					}
					requireStatus(t, w, wantStatus)
					wantRecords := 1
					if permission == "" {
						wantRecords = 0
					}
					if len(records) != wantRecords {
						t.Fatalf("retained %d answers, want %d", len(records), wantRecords)
					}
					writer := governance.New()
					writer.UseData(api.NewModuleData(st))
					for _, record := range records {
						wantOutcome := auth.EvidenceDeny
						if allow {
							wantOutcome = auth.EvidenceAllow
						}
						if record.Snapshot.Permission != permission || record.Snapshot.Tenant != tenant || record.Snapshot.UserID != principal.UserID || record.PrincipalRef != principal.UserID.String() || record.Outcome != wantOutcome {
							t.Fatalf("record lost permission, tenant, caller or outcome: %+v", record)
						}
						if err := writer.RecordAuthorization(t.Context(), record); err != nil {
							t.Fatal(err)
						}
					}
					for _, perm := range []auth.Permission{permRunAdmin, permTenantAdmin} {
						question := governance.QuestionForReplay(principal.UserID.String(), "olivares", perm.Resource(), "", string(perm), "olivares.permission.v1")
						digest, err := question.Digest()
						if err != nil {
							t.Fatal(err)
						}
						if err := st.View(t.Context(), tenant, func(sc store.Scope) error {
							rows, err := sc.AccessEvidence().AuthorizationDecisionsForQuestion(t.Context(), digest)
							if err != nil {
								return err
							}
							want := 0
							if perm == permission {
								want = 1
							}
							if len(rows) != want {
								t.Fatalf("persisted %d %s answers, want %d", len(rows), perm, want)
							}
							if want == 1 {
								outcome := sdk.AccessOutcomeDeny
								if allow {
									outcome = sdk.AccessOutcomeAllow
								}
								if rows[0].Decision.Outcome != outcome {
									t.Fatalf("persisted outcome = %s, want %s", rows[0].Decision.Outcome, outcome)
								}
							}
							return nil
						}); err != nil {
							t.Fatal(err)
						}
					}
				})
			}
		}
	}
}

// fakeModelAccess answers from the models the caller was assigned; governed false is a tenant
// with no model grants at all.
type fakeModelAccess struct {
	mu       sync.Mutex
	governed bool
	assigned map[string]bool
	asked    []string
}

func (f *fakeModelAccess) MayRunModel(_ context.Context, _ model.TenantID, _ auth.Principal, modelRef string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, modelRef)
	return !f.governed || f.assigned[modelRef], nil
}

func (f *fakeModelAccess) withdraw(modelRef string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.assigned, modelRef)
}

func (f *fakeModelAccess) lastAsked(t *testing.T) string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) == 0 {
		t.Fatal("the launch never asked about its model")
	}
	return f.asked[len(f.asked)-1]
}

// A model assignment decides the launch and the resume, on the exact model the session
// would run. No assignment at all changes nothing.
func TestModelAssignmentDecidesTheLaunchAndTheResume(t *testing.T) {
	t.Parallel()
	const opus, sonnet = "claude-opus-5-5", "claude-sonnet-5-5"
	harness := func(t *testing.T, access *fakeModelAccess) (*Module, model.TenantID, *fakeRunner) {
		t.Helper()
		m, tenant, fr, _ := callerQuestionsHarness(t, nil)
		m.rt.ModelAccess = access
		return m, tenant, fr
	}

	t.Run("a tenant with no grants launches as before", func(t *testing.T) {
		access := &fakeModelAccess{}
		m, tenant, fr := harness(t, access)
		requireStatus(t, postRun(t, m, tenant, map[string]any{}), http.StatusCreated)
		if launchCount(fr) != 1 {
			t.Fatalf("launches = %d, want 1", launchCount(fr))
		}
	})

	t.Run("an alias is asked as the exact model, and an unassigned one is refused", func(t *testing.T) {
		access := &fakeModelAccess{governed: true, assigned: map[string]bool{sonnet: true}}
		m, tenant, fr := harness(t, access)
		w := postRun(t, m, tenant, map[string]any{"model": "opus"})
		requireStatus(t, w, http.StatusForbidden)
		if got, want := access.lastAsked(t), opus; got != want {
			t.Fatalf("asked about %q, want %q", got, want)
		}
		// Who can give access is true in every edition: departments and access requests are
		// Olivares AI Business, so the refusal sends nobody to them.
		if want := "this model is not assigned to you; choose one assigned to you or ask an administrator for access"; !bytes.Contains(w.Body.Bytes(), []byte(want)) {
			t.Fatalf("the refusal = %s, want %q", w.Body.String(), want)
		}
		if launchCount(fr) != 0 {
			t.Fatal("a refused launch started a child")
		}
	})

	t.Run("the extended-context variant of an assigned model is that model", func(t *testing.T) {
		access := &fakeModelAccess{governed: true, assigned: map[string]bool{sonnet: true}}
		m, tenant, _ := harness(t, access)
		requireStatus(t, postRun(t, m, tenant, map[string]any{"model": "sonnet[1m]"}), http.StatusCreated)
		if got := access.lastAsked(t); got != sonnet {
			t.Fatalf("asked about %q, want %q", got, sonnet)
		}
	})

	t.Run("a withdrawn assignment stops the resume", func(t *testing.T) {
		access := &fakeModelAccess{governed: true, assigned: map[string]bool{sonnet: true}}
		m, tenant, _ := harness(t, access)
		ref := stoppedRun(t, m, tenant, CreateRunParams{Model: sonnet})
		access.withdraw(sonnet)
		w := postResume(t, m, tenant, ref)
		requireStatus(t, w, http.StatusForbidden)
		if !bytes.Contains(w.Body.Bytes(), []byte("this model is not assigned to you")) {
			t.Fatalf("the refusal must say why: %s", w.Body.String())
		}
	})

	t.Run("a confined caller must name a model", func(t *testing.T) {
		access := &fakeModelAccess{governed: true, assigned: map[string]bool{sonnet: true}}
		m, tenant, runner, _, _, _, prof := boundHarness(t)
		m.rt.ProfileAccess = unrestrictedProfileAccess{}
		m.rt.ModelAccess = access
		_, err := m.createRun(t.Context(), tenant, CreateRunParams{
			Transport: TransportStreamJSON, Isolation: IsolationNative,
			Actor: "user:d19", ActorKind: model.ActorUser, ProviderProfileRef: prof.Ref,
			asks: m.principalAsks(t.Context(), tenant, auth.Principal{UserID: model.NewID()}),
		})
		var re *runErr
		if !errors.As(err, &re) || re.status != http.StatusForbidden || !strings.Contains(re.msg, "choose a model") {
			t.Fatalf("launch with no model = %v, want 403 asking for a model", err)
		}
		if launchCount(runner) != 0 {
			t.Fatal("a refused launch started a child")
		}
	})
}
