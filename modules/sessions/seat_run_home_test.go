// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build unix

package sessions

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
)

// The homes a run was proven against move with it.
//
// A run stores the homes it ran in, and a resume, a move and a handoff continue only on those
// (provenRunHomes). Two things move a home the product made: a claimed seat's home goes into its
// owner's private custody at the next start (retireSeatSharing), and a restore puts the data
// directory back at another path (RelocateRestoredHomes). Measured before (the first-release leg
// of community-contracts, SQLite and PostgreSQL): the session on the restored server answered
// «HTTP 409: the run's persisted home does not match its profile».

// seatRunFixture is a server of two people where the administrator registered a tool login they
// signed in elsewhere (its homes outside the accounts root, as scripts/userspace/upgrade.py seeds
// one), named it as an account and claimed it as their own.
type seatRunFixture struct {
	m              *Module
	h              *harness
	fr             *fakeRunner
	tenant         model.TenantID
	hdr            map[string]string
	data           string
	owner, other   string
	ownerID        string
	otherID        string
	ref, workspace string
	config, user   string
}

func newSeatRunFixture(t *testing.T) *seatRunFixture {
	t.Helper()
	ctx := context.Background()
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fr := &fakeRunner{initSID: moveTestSID}
	m := New(WithSessionWorkspaceRoot(t.TempDir()), WithConfinement([]string{data}, false), WithRunner(fr),
		WithCredentialSource(staticCred()))
	m.UseExecutionEnvironmentRef(testEnvRef)
	m.UseProfileHomesRoot(filepath.Join(data, "profile-homes"))
	m.UseAccountsRoot(filepath.Join(data, "accounts"))
	m.ProfileLogin = func(context.Context, model.TenantID, string, string) (bool, bool, error) { return true, true, nil }
	h := newHarness(t, m)
	root := h.adminLogin()
	tenant := h.createOrg(root, "larkspur-seat")
	m.rt.ApprovalRecoveryTenants = func(context.Context) ([]model.TenantID, error) { return []model.TenantID{tenant}, nil }
	adopted, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &seatRunFixture{m: m, h: h, fr: fr, tenant: tenant, hdr: tenantHdr(tenant), data: data,
		owner:  h.userToken(root, tenant, "holder@larkspur.invalid", auth.RoleAdmin),
		other:  h.userToken(root, tenant, "viewer@larkspur.invalid", auth.RoleEditor),
		config: filepath.Join(adopted, "config"), user: filepath.Join(adopted, "user")}
	for _, dir := range []string{f.config, f.user} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(f.config, ".credentials.json"), []byte(`{"loggedIn":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	other, err := auth.NewAuthenticator(h.st, nil).Authenticate(ctx, f.other)
	if err != nil {
		t.Fatal(err)
	}
	f.otherID = other.UserID.String()
	prof, err := m.CreateProfile(ctx, tenant, CreateProfileInput{Driver: providerDriverClaude, ConfigHome: f.config, UserHome: f.user,
		DisplayName: "Holder's login", AuthSource: AuthSourceAccountHome})
	if err != nil {
		t.Fatal(err)
	}
	f.ref = prof.Ref
	account := "/v1/m/sessions/provider-accounts/" + prof.Ref
	if r := h.doJSON("POST", account+"/adopt", f.owner, map[string]any{}, f.hdr); r.code != http.StatusOK {
		t.Fatalf("adopt the login = %d %s", r.code, r.raw)
	}
	r := h.doJSON("POST", account+"/claim", f.owner, map[string]any{}, f.hdr)
	if f.ownerID, _ = r.body["owner_id"].(string); r.code != http.StatusOK || f.ownerID == "" {
		t.Fatalf("claim the login = %d %s", r.code, r.raw)
	}
	f.workspace = registerTestWorkspace(t, m, tenant, t.TempDir())
	return f
}

// start launches and stops a session on the seat as token, and returns its run and its spec.
func (f *seatRunFixture) start(t *testing.T, token string) (string, LaunchSpec) {
	t.Helper()
	before := launchCount(f.fr)
	r := f.h.doJSON("POST", "/v1/m/sessions/runs", token, map[string]any{
		"provider_profile_ref": f.ref, "workspace_ref": f.workspace, "transport": "stream-json",
		"isolation": "native", "permission_mode": "default",
	}, f.hdr)
	ref, _ := r.body["run_ref"].(string)
	if r.code != http.StatusCreated || ref == "" || launchCount(f.fr) != before+1 {
		t.Fatalf("launch on the seat = %d %s", r.code, r.raw)
	}
	spec := f.fr.lastSpec()
	if r := f.h.doJSON("POST", "/v1/m/sessions/runs/"+ref+"/stop", token, nil, f.hdr); r.code != http.StatusOK {
		t.Fatalf("stop = %d %s", r.code, r.raw)
	}
	return ref, spec
}

// storedHomes are the homes stored on run.
func storedHomes(t *testing.T, m *Module, tenant model.TenantID, run string) ProviderHomeSnapshot {
	t.Helper()
	rec, err := m.loadRun(context.Background(), tenant, run)
	if err != nil {
		t.Fatal(err)
	}
	return storedProfileSnapshot(rec)
}

// refusedAsUnproven resumes run as token and requires the unproven-home 409, with nothing launched.
func refusedAsUnproven(t *testing.T, h *harness, fr *fakeRunner, hdr map[string]string, token, run, what string) {
	t.Helper()
	launches := launchCount(fr)
	r := h.doJSON("POST", "/v1/m/sessions/runs/"+run+"/resume", token, nil, hdr)
	if r.code != http.StatusConflict || !strings.Contains(r.raw, "unproven home") {
		t.Fatalf("resume of %s = %d %s, want 409 refusing an unproven home", what, r.code, r.raw)
	}
	if launchCount(fr) != launches {
		t.Fatalf("the refused resume of %s launched a child", what)
	}
}

// The administrator claims the login, runs a session on it and restarts the server: at the
// start the seat's home moves into their private custody, and the session they ran resumes
// there, on the copy of what the tool wrote, with one audit record counting the run it moved.
func TestClaimedSeatCarriesItsOwnersSessionsIntoItsPrivateHome(t *testing.T) {
	f := newSeatRunFixture(t)
	run, spec := f.start(t, f.owner)
	if got := envMap(spec.Env)[envClaudeConfigDir]; got != f.config {
		t.Fatalf("the session ran with %s=%q, want the registered %q", envClaudeConfigDir, got, f.config)
	}
	transcript := filepath.Join("projects", "fixture", moveTestSID+".jsonl")
	if err := os.MkdirAll(filepath.Join(f.config, filepath.Dir(transcript)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.config, transcript), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	f.m.retireSharedSeats(context.Background()) // the next start

	prof, err := f.m.GetProfile(context.Background(), f.tenant, f.ref)
	if err != nil {
		t.Fatal(err)
	}
	custody := filepath.Join(f.data, "accounts", f.tenant.String(), testEnvRef, f.ref)
	if !within(custody, prof.ConfigHome) || !within(custody, prof.UserHome) {
		t.Fatalf("the claimed seat's homes are (%q, %q), want them in its owner's custody %q", prof.ConfigHome, prof.UserHome, custody)
	}
	if got := storedHomes(t, f.m, f.tenant, run); got.ConfigHome != prof.ConfigHome || got.UserHome != prof.UserHome {
		t.Fatalf("the owner's session names (%q, %q), want the seat's new homes (%q, %q)", got.ConfigHome, got.UserHome, prof.ConfigHome, prof.UserHome)
	}
	if r := f.h.doJSON("POST", "/v1/m/sessions/runs/"+run+"/resume", f.owner, nil, f.hdr); r.code != http.StatusOK {
		t.Fatalf("resume after the claimed seat's home moved = %d %s, want 200", r.code, r.raw)
	}
	resumed := envMap(f.fr.lastSpec().Env)
	if resumed[envClaudeConfigDir] != prof.ConfigHome || resumed[envUserHome] != prof.UserHome {
		t.Fatalf("the resume runs with %s=%q HOME=%q, want the private home (%q, %q)",
			envClaudeConfigDir, resumed[envClaudeConfigDir], resumed[envUserHome], prof.ConfigHome, prof.UserHome)
	}
	if _, err := os.Stat(filepath.Join(prof.ConfigHome, transcript)); err != nil {
		t.Fatalf("the conversation the tool wrote is not in the private home: %v", err)
	}
	var carried []any
	for _, ev := range acctAuditsOf(t, f.m, f.tenant, auditSeatAssignmentsRetired) {
		if ev.meta["profile_ref"] == f.ref {
			carried = append(carried, ev.meta["runs_carried"])
		}
	}
	if len(carried) != 1 || carried[0] != float64(1) {
		t.Fatalf("the seat's move records runs_carried %v, want one record of 1", carried)
	}
}

// Only the owner's sessions that ran in the seat's own homes move with it: another person's
// session on the seat keeps the homes it ran in, so nothing of anyone else names the owner's
// private home, and a session whose stored homes were not the seat's, or that names another
// person's directory after the move, is still refused as an unproven home.
func TestClaimedSeatMovesNoOtherSessionAndStillRefusesAnUnprovenHome(t *testing.T) {
	f := newSeatRunFixture(t)
	mine, _ := f.start(t, f.owner)
	foreign, _ := f.start(t, f.owner)
	tampered, _ := f.start(t, f.owner)
	setRunColumns(t, f.m, f.tenant, foreign, model.Record{colRunLauncherUserID: f.otherID, colClaimHolder: "user:" + f.otherID})
	elsewhere := t.TempDir()
	setRunColumns(t, f.m, f.tenant, tampered, model.Record{
		colRunProfileConfigHome: filepath.Join(elsewhere, ".claude"), colRunProfileUserHome: elsewhere,
	})

	f.m.retireSharedSeats(context.Background())

	prof, err := f.m.GetProfile(context.Background(), f.tenant, f.ref)
	if err != nil {
		t.Fatal(err)
	}
	if prof.ConfigHome == f.config {
		t.Fatal("the claimed seat's home did not move")
	}
	if got := storedHomes(t, f.m, f.tenant, foreign); got.ConfigHome != f.config || got.UserHome != f.user {
		t.Fatalf("another person's session on the seat now names (%q, %q), want the homes it ran in (%q, %q)",
			got.ConfigHome, got.UserHome, f.config, f.user)
	}
	if got := storedHomes(t, f.m, f.tenant, tampered); got.UserHome != elsewhere {
		t.Fatalf("a session stored on another directory now names %q, want it left on %q", got.UserHome, elsewhere)
	}
	refusedAsUnproven(t, f.h, f.fr, f.hdr, f.owner, tampered, "a session stored on another directory")

	if got := storedHomes(t, f.m, f.tenant, mine); got.ConfigHome != prof.ConfigHome {
		t.Fatalf("the owner's session names %q, want the seat's new %q", got.ConfigHome, prof.ConfigHome)
	}
	others := filepath.Join(f.data, "accounts", ".persons", f.tenant.String(), f.otherID, "profiles", f.ref)
	setRunColumns(t, f.m, f.tenant, mine, model.Record{
		colRunProfileConfigHome: filepath.Join(others, ".claude"), colRunProfileUserHome: others,
	})
	refusedAsUnproven(t, f.h, f.fr, f.hdr, f.owner, mine, "a session naming another person's directory")
}
