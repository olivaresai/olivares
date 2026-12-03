// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	"github.com/olivaresai/olivares/modules/sessions/egress"
)

// Launch acceptance: a profile BOUND to a provider record resolves its
// credential from that record, and every way that resolution can fail DENIES the
// launch instead of quietly running it on the host-wide credential.

// boundHarness builds a module with a vault, a probe, a capturing runner and a
// host-wide credential source, plus one anthropic record and one claude profile
// bound to it under managed injection.
func boundHarness(t *testing.T) (*Module, model.TenantID, *fakeRunner, *countingCredentialSource, *fakeVault, ProviderRecord, ProviderProfile) {
	t.Helper()
	runner := &fakeRunner{}
	host := &countingCredentialSource{}
	vault := newFakeVault()
	probe := &fakeProbe{}
	m, _, tenant, _ := newRuntimeHarness(t,
		WithRunner(runner), WithCredentialSource(host),
		WithProviderSecretVault(vault), WithProviderProbe(probe))
	m.UseExecutionEnvironmentRef(testEnvRef)
	rec := mustCreateRecord(t, m, tenant, anthropicInput("Anthropic (prod)"))
	// An organization key shared with everyone (Engineer): these tests are about how a bound
	// key runs, not about who may use it.
	shared := true
	rec, err := m.PatchProviderRecord(context.Background(), tenant, rec.Ref, ProviderRecordPatch{Shared: &shared, Actor: testActor()})
	if err != nil {
		t.Fatal(err)
	}
	configHome, userHome, _, _ := twoHomes(t)
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: configHome, UserHome: userHome, DisplayName: "bound",
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref,
	})
	return m, tenant, runner, host, vault, rec, prof
}

func launchBound(m *Module, tenant model.TenantID, prof ProviderProfile) (runDTO, error) {
	return m.createRun(context.Background(), tenant, CreateRunParams{
		Transport: TransportStreamJSON, Isolation: IsolationNative,
		Actor: "user:d19", ActorKind: model.ActorUser, ProviderProfileRef: prof.Ref,
	})
}

// The whole point of provider records, in one test: the operator registered a credential,
// bound it to a profile, and the session runs on exactly that credential — with no host
// environment variable involved. The child holds a session token where its tool reads the
// key; the session proxy holds the key itself (provider_key_held.go).
func TestBoundRecord_LaunchInjectsTheRegisteredCredential(t *testing.T) {
	t.Parallel()
	m, tenant, runner, host, _, rec, prof := boundHarness(t)

	dto, err := launchBound(m, tenant, prof)
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	spec := runner.lastSpec()
	if v, ok := envValue(spec, "ANTHROPIC_API_KEY"); !ok || !strings.HasPrefix(v, sessionTokenPrefix) {
		t.Fatalf("ANTHROPIC_API_KEY holds a session token = %v, present = %v", strings.HasPrefix(v, sessionTokenPrefix), ok)
	}
	if spec.NetworkPolicy == nil || string(spec.NetworkPolicy.ProviderKey) != testProviderKey {
		t.Fatal("the session proxy does not hold the bound record's key")
	}
	// The HOST-wide source was never consulted: a bound record is the answer, not a
	// preference applied on top of one.
	host.mu.Lock()
	calls := host.calls
	host.mu.Unlock()
	if calls != 0 {
		t.Fatalf("the host-wide credential source was minted %d times for a launch with a bound record", calls)
	}
	if _, ok := envValue(spec, "ANTHROPIC_AUTH_TOKEN"); ok {
		t.Fatal("a record-backed launch must not also carry the host bearer")
	}
	// The run DTO names the record and carries no credential.
	raw, _ := json.Marshal(dto)
	if bytes.Contains(raw, []byte(testProviderKey)) {
		t.Fatalf("the run DTO leaks the credential: %s", raw)
	}
	// The snapshot persisted with the run names the record, which is how "which
	// credential authorized this session" stays answerable afterwards.
	stored, err := m.loadRun(context.Background(), tenant, dto.RunRef)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored.String(colRunProviderRecordRef); got != rec.Ref {
		t.Fatalf("the run row records provider %q, want %q", got, rec.Ref)
	}
}

// The session proxy forwards only the session's own credential, its token, with the record's
// key in its place: the launch pins the token's SHA-256 in the network policy and reports a
// refused key as a finding on the run's core Session.
func TestBoundRecord_LaunchPinsTheRegisteredKeyInTheProxyPolicy(t *testing.T) {
	t.Parallel()
	m, tenant, runner, _, _, _, prof := boundHarness(t)
	dto, err := launchBound(m, tenant, prof)
	if err != nil {
		t.Fatalf("createRun: %v", err)
	}
	spec := runner.lastSpec()
	token, _ := envValue(spec, "ANTHROPIC_API_KEY")
	policy := spec.NetworkPolicy
	if policy == nil || token == "" || policy.CredentialSHA256 != sha256.Sum256([]byte(token)) || string(policy.ProviderKey) != testProviderKey {
		t.Fatal("the launch's network policy does not pin the session's token with the record's key behind it")
	}
	if policy.OnRefusal == nil {
		t.Fatal("a refused key is not reported: the launch set no refusal callback")
	}
	if err := policy.OnRefusal(egress.Refusal{Host: "api.anthropic.com", Header: "X-Api-Key"}); err != nil {
		t.Fatal(err)
	}
	var found []model.Finding
	if err := m.Data.View(context.Background(), tenant, func(sc store.Scope) error {
		var err error
		found, _, err = sc.Findings().List(context.Background(), model.Query{Filters: []model.Filter{eq("subject_kind", "session"), eq("subject_id", dto.CoreSessionID)}, Limit: 10})
		return err
	}); err != nil || len(found) != 1 {
		t.Fatalf("findings on the session = %d (%v), want 1", len(found), err)
	}
}

// ⛔ THE NO-FALLBACK TEST. A vault that cannot open the bound credential DENIES the
// launch. It does not reach for the host-wide credential, which would run the
// session on an account the operator did not select for it.
func TestBoundRecord_VaultFailureDeniesAndNeverFallsBack(t *testing.T) {
	t.Parallel()
	m, tenant, runner, host, vault, _, prof := boundHarness(t)
	vault.openErr = errors.New("sealer offline")

	_, err := launchBound(m, tenant, prof)
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusServiceUnavailable {
		t.Fatalf("launch with an unopenable bound credential = %v, want 503", err)
	}
	if !strings.Contains(re.msg, "does not fall back") {
		t.Fatalf("the refusal must say it is not falling back, got %q", re.msg)
	}
	if launchCount(runner) != 0 {
		t.Fatal("a denied launch started a child")
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.calls != 0 {
		t.Fatal("the launch fell back to the host-wide credential")
	}
}

// A revoked record refuses the launch BY NAME. The binding is deliberately not
// rewritten by the revocation, so this is the answer an operator gets — and it is
// actionable, unlike a profile that silently stopped naming anything.
func TestBoundRecord_RevokedRefusesTheLaunch(t *testing.T) {
	t.Parallel()
	m, tenant, runner, _, _, rec, prof := boundHarness(t)
	if _, err := m.RevokeProviderRecord(context.Background(), testActor(), tenant, rec.Ref); err != nil {
		t.Fatal(err)
	}
	_, err := launchBound(m, tenant, prof)
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusConflict {
		t.Fatalf("launch under a revoked provider = %v, want 409", err)
	}
	if !strings.Contains(re.msg, "revoked") {
		t.Fatalf("the refusal must name the cause, got %q", re.msg)
	}
	if launchCount(runner) != 0 {
		t.Fatal("a denied launch started a child")
	}
}

// A disabled record refuses every use and says so, keeps its binding, comes back with one
// action, and leaves the record's other changes open. Revoked stays final.
func TestBoundRecord_DisabledRefusesUntilEnabled(t *testing.T) {
	t.Parallel()
	m, tenant, runner, _, _, rec, prof := boundHarness(t)
	ctx := context.Background()
	operator := testActor()
	access := &fakeProfileAccess{}
	access.grant(tenant, operator.UserID, prof.Ref)
	m.rt.ProfileAccess = access
	patchState := func(want int, state string, holds auth.Permission) string {
		t.Helper()
		route := chi.NewRouteContext()
		route.URLParams.Add("ref", rec.Ref)
		r := httptest.NewRequest(http.MethodPatch, "/v1/m/sessions/providers/"+rec.Ref, strings.NewReader(`{"state":"`+state+`"}`))
		w := httptest.NewRecorder()
		m.handlePatchProviderRecord(w, r.WithContext(context.WithValue(r.Context(), chi.RouteCtxKey, route)),
			api.ModuleContext{Tenant: tenant, Principal: operator, Admission: func(_ context.Context, q auth.Request) bool {
				return q.Permission == holds
			}})
		if w.Code != want {
			t.Fatalf("PATCH state %q = %d, want %d: %s", state, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	setState := func(want int, state string) string { return patchState(want, state, permProviderAdmin) }

	// A writer who may rename or rotate may not switch the provider off or back on.
	patchState(http.StatusForbidden, ProviderRecordDisabled, permProviderWrite)
	setState(http.StatusBadRequest, "paused")
	if body := setState(http.StatusOK, ProviderRecordDisabled); !strings.Contains(body, `"state":"disabled"`) {
		t.Fatalf("the record must show its state: %s", body)
	}
	_, err := launchBound(m, tenant, prof)
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusConflict || !strings.Contains(re.msg, "disabled") {
		t.Fatalf("launch under a disabled provider = %v, want 409 naming the cause", err)
	}
	if launchCount(runner) != 0 {
		t.Fatal("a refused launch started a child")
	}
	if _, err := m.TestProviderRecord(ctx, tenant, rec.Ref, false); !errors.Is(err, ErrProviderRecordDisabled) {
		t.Fatalf("testing a disabled provider = %v, want ErrProviderRecordDisabled", err)
	}
	key := "sk-" + "synthetic-key-rotated-while-disabled"
	if _, err := m.PatchProviderRecord(ctx, tenant, rec.Ref, ProviderRecordPatch{APIKey: &key, Actor: testActor()}); err != nil {
		t.Fatalf("a disabled provider's key can still be replaced: %v", err)
	}

	setState(http.StatusOK, ProviderRecordActive)
	if _, err := launchBound(m, tenant, prof); err != nil {
		t.Fatalf("launch after enabling: %v", err)
	}
	for _, verb := range []string{"disable", "enable"} {
		if got := acctAuditsOf(t, m, tenant, "sessions.provider_record."+verb); len(got) != 1 {
			t.Fatalf("%s audited %d times, want once", verb, len(got))
		}
	}

	if _, err := m.RevokeProviderRecord(ctx, testActor(), tenant, rec.Ref); err != nil {
		t.Fatal(err)
	}
	setState(http.StatusConflict, ProviderRecordActive)
}

// Two endpoints for one launch is a conflict, not an ordering. Choosing silently
// would route a session through a gateway the operator thought they had bypassed,
// or the reverse, and neither is discoverable from the outside.
func TestBoundRecord_TwoEndpointsAreRefusedRatherThanOrdered(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{}
	vault := newFakeVault()
	m, _, tenant, _ := newRuntimeHarness(t,
		WithRunner(runner), WithCredentialSource(&countingCredentialSource{}),
		WithProviderSecretVault(vault), WithInferenceBaseURL("https://gateway.example.com"))
	m.UseExecutionEnvironmentRef(testEnvRef)
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "Anthropic", APIKey: testProviderKey,
		BaseURL: "https://api.anthropic.example",
	})
	configHome, userHome, _, _ := twoHomes(t)
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: configHome, UserHome: userHome, DisplayName: "bound",
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref,
	})
	_, err := launchBound(m, tenant, prof)
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusConflict {
		t.Fatalf("launch with two endpoints = %v, want 409", err)
	}
	if launchCount(runner) != 0 {
		t.Fatal("a denied launch started a child")
	}
}

// A profile whose auth source is the account HOME is not affected by a bound
// record: nothing is injected, because the authorized home IS the credential.
// acceptance (037483f8f7, from 779c3b8d1b) refuses new own-login + key bindings.
// Existing pre-acceptance rows keep their own-login behavior, so the fixture writes
// that legacy binding directly instead of creating it through today's API.
func TestBoundRecord_AccountHomeStillInjectsNothing(t *testing.T) {
	t.Parallel()
	m, tenant, runner, host, vault, rec, _ := boundHarness(t)
	configHome, userHome, _, _ := twoHomes(t)
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: configHome, UserHome: userHome, DisplayName: "home-auth",
		AuthSource: AuthSourceAccountHome,
	})
	if err := m.Data.Mutate(context.Background(), tenant, func(sc store.Scope) error {
		repo, err := sc.Ext(providerProfileKind)
		if err != nil {
			return err
		}
		legacy, err := findProfileRec(context.Background(), sc, prof.Ref)
		if err != nil {
			return err
		}
		legacy[colPPProviderRecordRef] = rec.Ref
		_, err = repo.Update(context.Background(), legacy)
		return err
	}); err != nil {
		t.Fatalf("persist pre-acceptance profile: %v", err)
	}
	vault.openErr = errors.New("an own-login launch must not open a provider key")
	if _, err := launchBound(m, tenant, prof); err != nil {
		t.Fatalf("createRun: %v", err)
	}
	spec := runner.lastSpec()
	if _, ok := envValue(spec, "ANTHROPIC_API_KEY"); ok {
		t.Fatal("an account-home launch must receive no injected credential")
	}
	if _, ok := envValue(spec, "ANTHROPIC_AUTH_TOKEN"); ok {
		t.Fatal("an account-home launch must receive no host bearer")
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	if host.calls != 0 {
		t.Fatal("an account-home launch consulted the host-wide credential source")
	}
}

// The binding is validated when it is WRITTEN: an unknown record, a revoked one
// and a kind this driver cannot read are all refused before the column changes.
func TestRecordBinding_ValidatedOnWrite(t *testing.T) {
	t.Parallel()
	m, _, tenant, _, _ := providerHarness(t)
	ctx := context.Background()
	openai := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindOpenAI, DisplayName: "OpenAI", APIKey: testProviderKey,
	})
	revoked := mustCreateRecord(t, m, tenant, anthropicInput("Retired"))
	if _, err := m.RevokeProviderRecord(ctx, testActor(), tenant, revoked.Ref); err != nil {
		t.Fatal(err)
	}
	configHome, userHome, otherConfig, otherUser := twoHomes(t)
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: configHome, UserHome: userHome, DisplayName: "p",
	})

	bind := func(ref string) error {
		_, err := m.PatchProfile(ctx, tenant, prof.Ref, ProfilePatch{ProviderRecordRef: &ref})
		return err
	}
	if err := bind("prv_notareal"); !errors.Is(err, ErrProviderRecordNotFound) {
		t.Fatalf("binding an unknown record = %v", err)
	}
	if err := bind(revoked.Ref); !errors.Is(err, ErrProviderRecordRevoked) {
		t.Fatalf("binding a revoked record = %v", err)
	}
	err := bind(openai.Ref)
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity {
		t.Fatalf("binding an openai credential to a claude profile = %v, want 422", err)
	}
	// The one sentence names the tool as a person knows it.
	if !strings.Contains(re.msg, ProviderKindOpenAI) || !strings.Contains(re.msg, "Claude Code") {
		t.Fatalf("the refusal must name both the kind and the driver, got %q", re.msg)
	}
	// None of the refusals changed the row.
	after, err := m.GetProfile(ctx, tenant, prof.Ref)
	if err != nil || after.ProviderRecordRef != "" {
		t.Fatalf("a refused binding changed the profile: %+v %v", after, err)
	}

	// The same checks run at CREATE, so a profile cannot be born with a binding the
	// patch route would refuse.
	_, err = m.CreateProfile(ctx, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: otherConfig, UserHome: otherUser, DisplayName: "q",
		ProviderRecordRef: openai.Ref,
	})
	if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity {
		t.Fatalf("creating a profile with an incompatible binding = %v, want 422", err)
	}
}

// Binding and unbinding keep the profile id and its homes: it is an authorization,
// not identity.
func TestRecordBinding_IsAuthorizationNotIdentity(t *testing.T) {
	t.Parallel()
	m, _, tenant, _, _ := providerHarness(t)
	ctx := context.Background()
	rec := mustCreateRecord(t, m, tenant, anthropicInput("A"))
	configHome, userHome, _, _ := twoHomes(t)
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: configHome, UserHome: userHome, DisplayName: "p",
	})
	bind := rec.Ref
	bound, err := m.PatchProfile(ctx, tenant, prof.Ref, ProfilePatch{ProviderRecordRef: &bind})
	if err != nil || bound.Ref != prof.Ref || bound.ConfigHome != prof.ConfigHome {
		t.Fatalf("binding changed the identity: %+v %v", bound, err)
	}
	if bound.ProviderRecordRef != rec.Ref {
		t.Fatalf("provider_record_ref = %q, want %q", bound.ProviderRecordRef, rec.Ref)
	}
	none := ""
	unbound, err := m.PatchProfile(ctx, tenant, prof.Ref, ProfilePatch{ProviderRecordRef: &none})
	if err != nil || unbound.Ref != prof.Ref || unbound.ProviderRecordRef != "" {
		t.Fatalf("unbinding = %+v %v", unbound, err)
	}
}

// remote-control relays the session through the operator's own subscription login,
// which this module does not issue. A profile bound to a registered credential
// cannot launch under it — refused with both halves named, rather than injecting a
// key that would change the session's identity or skipping quietly and leaving the
// operator with a binding that did nothing.
func TestBoundRecord_RemoteControlIsRefusedRatherThanInjectedOrSkipped(t *testing.T) {
	t.Parallel()
	m, tenant, runner, _, _, _, prof := boundHarness(t)
	_, err := m.createRun(context.Background(), tenant, CreateRunParams{
		Transport: TransportRemoteControl, Isolation: IsolationNative,
		Actor: "user:d19", ActorKind: model.ActorUser, ProviderProfileRef: prof.Ref,
	})
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusUnprocessableEntity {
		t.Fatalf("remote-control under a bound provider = %v, want 422", err)
	}
	if !strings.Contains(re.msg, "remote-control") || !strings.Contains(re.msg, "unbind") {
		t.Fatalf("the refusal must name the transport and a remedy, got %q", re.msg)
	}
	if launchCount(runner) != 0 {
		t.Fatal("a denied launch started a child")
	}
}

// The two-endpoint conflict is scoped to the driver the deployment gateway actually
// reaches. OLIVARES_SESSION_RUNTIME_BASE_URL is injected as ANTHROPIC_BASE_URL by the
// frame-driven bridge and reaches no other driver, so refusing a codex launch for a
// collision that cannot occur would be a rule that over-blocks.
func TestBoundRecord_TwoEndpointConflictDoesNotOverBlockAnotherDriver(t *testing.T) {
	t.Parallel()
	vault := newFakeVault()
	m, _, tenant, _ := newRuntimeHarness(t,
		WithRunner(&fakeRunner{}), WithCredentialSource(&countingCredentialSource{}),
		WithProviderSecretVault(vault), WithInferenceBaseURL("https://gateway.example.com"))
	m.UseExecutionEnvironmentRef(testEnvRef)
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindOpenAI, DisplayName: "OpenAI", APIKey: testProviderKey,
		BaseURL: "https://api.openai.example",
	})
	// The mint is exercised directly: launching a codex profile end to end needs a
	// registered codex driver, and what is under test here is the refusal's SCOPE,
	// not the driver registry.
	_, env, err := m.mintFromProviderRecord(context.Background(), tenant, providerDriverCodex, rec.Ref)
	if err != nil {
		t.Fatalf("a codex launch must not be refused for an Anthropic gateway: %v", err)
	}
	if v, ok := envByName(env, "OPENAI_BASE_URL"); !ok || v != "https://api.openai.example" {
		t.Fatalf("OPENAI_BASE_URL = %q,%v", v, ok)
	}
	// And the Claude driver still refuses, so the scoping did not delete the rule.
	claudeRec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{
		Kind: ProviderKindAnthropic, DisplayName: "Anthropic", APIKey: testProviderKey,
		BaseURL: "https://api.anthropic.example",
	})
	_, _, err = m.mintFromProviderRecord(context.Background(), tenant, providerDriverClaude, claudeRec.Ref)
	var re *runErr
	if !errors.As(err, &re) || re.status != http.StatusConflict {
		t.Fatalf("claude with two endpoints = %v, want 409", err)
	}
}

// envByName is the launch-spec lookup for a raw []EnvVar (envValue takes a LaunchSpec).
func envByName(env []EnvVar, name string) (string, bool) {
	for _, item := range env {
		if item.Name == name {
			return item.Value, true
		}
	}
	return "", false
}

// chatTool is a session's fake tool: started, it sends the model one chat request at the
// endpoint and with the credential its environment names, as Claude Code does on the
// first turn of «Hola». Each request's outcome goes to sent.
type chatTool struct {
	fakeRunner
	sent chan error
}

func (c *chatTool) Launch(ctx context.Context, spec LaunchSpec) (Process, error) {
	p, err := c.fakeRunner.Launch(ctx, spec)
	if err != nil {
		return p, err
	}
	base, _ := envValue(spec, "ANTHROPIC_BASE_URL")
	token, _ := envValue(spec, "ANTHROPIC_API_KEY")
	go func() {
		req, err := http.NewRequest(http.MethodPost, strings.TrimRight(base, "/")+"/v1/messages",
			strings.NewReader(`{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"Hola"}]}`))
		if err == nil {
			req.Header.Set("X-Api-Key", token)
			req.Header.Set("Content-Type", "application/json")
			var res *http.Response
			if res, err = http.DefaultClient.Do(req); err == nil {
				_ = res.Body.Close()
			}
		}
		c.sent <- err
	}()
	return p, nil
}

// TestAMembersSessionOnAnAssignedProviderReachesItsModel (P8b, row 50): an administrator
// adds a provider key and assigns its profile; a person who is not an administrator starts a
// session on it with «Hola». Within ten seconds the model receives a chat request from the
// session, carrying the session's own token and never the stored key, which stays in the
// server. The same launch by a colleague the profile was not assigned to is refused.
func TestAMembersSessionOnAnAssignedProviderReachesItsModel(t *testing.T) {
	type seen struct{ path, apiKey, body string }
	got := make(chan seen, 4)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body bytes.Buffer
		_, _ = body.ReadFrom(r.Body)
		got <- seen{path: r.URL.Path, apiKey: r.Header.Get("X-Api-Key"), body: body.String()}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"type":"message","role":"assistant","content":[{"type":"text","text":"Hola"}]}`))
	}))
	defer upstream.Close()

	tool := &chatTool{sent: make(chan error, 4)}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithRunner(tool), WithCredentialSource(&countingCredentialSource{}),
		WithProviderSecretVault(newFakeVault()), WithProviderProbe(&fakeProbe{}))
	m.UseExecutionEnvironmentRef(testEnvRef)
	h := newHarness(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "arnela")
	ana := h.userToken(root, tenant, "ana@arnela.test", auth.RoleEditor)
	luis := h.userToken(root, tenant, "luis@arnela.test", auth.RoleEditor)
	rec := mustCreateRecord(t, m, tenant, CreateProviderRecordInput{Kind: ProviderKindAnthropic, DisplayName: "Contabilidad", BaseURL: upstream.URL, APIKey: testProviderKey})
	configHome, userHome, _, _ := twoHomes(t)
	prof := mustCreateProfile(t, m, tenant, CreateProfileInput{
		Driver: "claude", ConfigHome: configHome, UserHome: userHome, DisplayName: "Contabilidad",
		AuthSource: AuthSourceManagedInjection, ProviderRecordRef: rec.Ref,
	})
	access := &fakeProfileAccess{}
	access.grantBearer(t, h, tenant, ana, prof.Ref, "tool:claude")
	access.limit(prof.Ref)
	m.rt.ProfileAccess = access
	launch := func(token string) resp {
		return h.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{"provider_profile_ref": prof.Ref, "transport": "stream-json", "permission_mode": "default", "isolation": "native"}, tenantHdr(tenant))
	}

	access.deny() // nothing denied: the profile is assigned (limited) and Ana is in its scope
	started := time.Now()
	if r := launch(ana); r.code != http.StatusCreated {
		t.Fatalf("Ana starts a session on the assigned provider = %d %s, want 201", r.code, r.raw)
	}
	select {
	case req := <-got:
		if took := time.Since(started); took > 10*time.Second {
			t.Fatalf("the model received the session's first request %s after the start, want within 10 s", took)
		}
		if req.path != "/v1/messages" || !strings.Contains(req.body, "Hola") {
			t.Fatalf("the model received %s %q, want the chat request", req.path, req.body)
		}
		if !strings.HasPrefix(req.apiKey, sessionTokenPrefix) || strings.Contains(req.apiKey+req.body, testProviderKey) {
			t.Fatal("the session's request did not carry the session's own token, or carried the stored key")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the model received no request from Ana's session within 10 s")
	}
	if err := <-tool.sent; err != nil {
		t.Fatalf("the session's request: %v", err)
	}

	access.deny(prof.Ref)
	if r := launch(luis); r.code != http.StatusForbidden {
		t.Fatalf("a colleague the provider was not assigned to starts a session on it = %d %s, want 403", r.code, r.raw)
	}
}
