//go:build !enterprise

// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
	schemarecording "github.com/olivaresai/olivares/modules/schema/recording"
	schemasourcescope "github.com/olivaresai/olivares/modules/schema/sourcescope"
)

// The two documented ways a store that Olivares AI Business wrote reaches the Community build:
// the package of another edition installed over it (docs-site how-to/install-a-license.md, the
// package-update box) and `olivares dr restore` of its backup. Both walk the same store: a
// deployment that ran an enforcing build and stored a login posture, an organization with a
// managed SCIM target, a tool pin, an approval policy assigned to one person, required
// recording of the sessions surface, and the deployment's decoy configuration. The Community
// build serves it and refuses, to everyone but the administrators, what it cannot enforce; each
// refusal says what is stored, why, and the two ways out; an administrator lifts each one, and
// the audit log records it. Nothing stored is lost.

const (
	walkRootEmail    = "root@conservas.test"
	walkRootPassword = "walk-root-password-2026"
	walkAdminEmail   = "ana@conservas.test"
	walkMemberEmail  = "eve@conservas.test"
	walkPassword     = "walk-person-password-2026"
)

// paidEstate is a data directory as Olivares AI Business left it.
type paidEstate struct {
	dir, tenant, memberID string
}

// walkServer is one Community engine serving a data directory.
type walkServer struct {
	t      *testing.T
	eng    *engine
	tenant string
	logs   *syncBuffer
}

func (w walkServer) do(method, path, token string, body any) (int, map[string]any, string) {
	w.t.Helper()
	return doDemoViewJSON(w.t, w.eng.api.Handler(), method, path, token, w.tenant, body)
}

func (w walkServer) login(email, password string) (int, string, string) {
	w.t.Helper()
	code, body, raw := doDemoViewJSON(w.t, w.eng.api.Handler(), "POST", "/v1/auth/login", "", "", map[string]any{"email": email, "password": password})
	token, _ := body["token"].(string)
	return code, token, raw
}

func walkErrorCode(body map[string]any) (string, string) {
	e, _ := body["error"].(map[string]any)
	code, _ := e["code"].(string)
	msg, _ := e["message"].(string)
	return code, msg
}

// walkSetupOrg sets up eng's first superadmin and organization and creates people (email to
// role) there, each with walkPassword. It answers the superadmin's token, the organization and
// each person's user id.
func walkSetupOrg(t *testing.T, eng *engine, people map[string]string) (string, model.TenantID, map[string]string) {
	t.Helper()
	setup, _, err := eng.setupTok.Ensure()
	if err != nil {
		t.Fatal(err)
	}
	h := eng.api.Handler()
	code, created, raw := doDemoViewJSON(t, h, "POST", "/v1/setup", "", "", map[string]any{"token": setup, "email": walkRootEmail, "password": walkRootPassword, "organization": "Conservas"})
	if code != http.StatusCreated {
		t.Fatalf("setup = %d %s", code, raw)
	}
	org, _ := created["organization"].(map[string]any)
	tid, _ := org["tenant_id"].(string)
	code, login, raw := doDemoViewJSON(t, h, "POST", "/v1/auth/login", "", "", map[string]any{"email": walkRootEmail, "password": walkRootPassword})
	root, _ := login["token"].(string)
	if code != http.StatusOK || root == "" || tid == "" {
		t.Fatalf("root login = %d %s", code, raw)
	}
	ids := map[string]string{}
	for email, role := range people {
		code, body, raw := doDemoViewJSON(t, h, "POST", "/v1/users", root, "", map[string]any{"email": email, "password": walkPassword, "tenant": tid, "role": role})
		if code != http.StatusCreated {
			t.Fatalf("create %s = %d %s", email, code, raw)
		}
		ids[email], _ = body["id"].(string)
		// Each person signs in as one who already chose their own password.
		chosenOwnPassword(t, eng.store, ids[email])
	}
	tenant, err := model.ParseTenantID(tid)
	if err != nil {
		t.Fatal(err)
	}
	return root, tenant, ids
}

// seedPaidEstate writes, through a running engine, what an Olivares AI Business server stores.
func seedPaidEstate(t *testing.T) paidEstate {
	t.Helper()
	ctx := context.Background()
	decoys := filepath.Join(t.TempDir(), "decoys.json")
	if err := os.WriteFile(decoys, []byte(`{"decoys":[{"kind":"aws","name":"billing"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(envDecoyCredentialsConfig, decoys)
	e := paidEstate{dir: t.TempDir()}
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: e.dir, Engine: "sqlite", Version: "test", Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("seed boot: %v", err)
	}
	defer func() { _ = eng.Close() }()
	var ids map[string]string
	var tenant model.TenantID
	_, tenant, ids = walkSetupOrg(t, eng, map[string]string{walkAdminEmail: "admin", walkMemberEmail: "editor"})
	e.tenant, e.memberID = tenant.String(), ids[walkMemberEmail]
	now := model.NewTimestamp(time.Now()).String()
	// The binding names the member, so the write pins their authority as the console's does.
	mutate := func(fn func(store.Scope) error) error { return eng.store.Mutate(ctx, tenant, fn) }
	member, err := model.ParseID(e.memberID)
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.RestrictingWrite(ctx, eng.authr, tenant, []model.ID{member}, auth.FenceDirectory, mutate, func(sc store.Scope, _ bool) error {
		o, err := sc.Org(ctx)
		if err != nil {
			return err
		}
		settings := map[string]any{}
		for k, v := range o.Settings {
			settings[k] = v
		}
		settings["managed_scim"] = map[string]any{"endpoint": "https://scim.conservas.test/v2", "secret_name": "scim-token"}
		if _, err := sc.SetOrgSettings(ctx, settings); err != nil {
			return err
		}
		pins, err := sc.Ext(toolPinKind)
		if err != nil {
			return err
		}
		if _, err := pins.Create(ctx, model.Record{colTPTool: "github__create_issue", colTPFingerprint: "fp-pinned-under-business", colTPPinnedAt: now, colTPPinCount: 1}); err != nil {
			return err
		}
		bindings, err := sc.Ext(schemasourcescope.BindingKind)
		if err != nil {
			return err
		}
		if _, err := bindings.Create(ctx, model.Record{
			schemasourcescope.ColSourceType: schemasourcescope.SourceApprovalPolicy, schemasourcescope.ColSourceRef: "pol-two-approvers",
			schemasourcescope.ColScopeTree: schemasourcescope.ScopeUser, schemasourcescope.ColScopeRef: e.memberID,
			schemasourcescope.ColEnabled: true, schemasourcescope.ColCreatedBy: "user:" + e.memberID,
		}); err != nil {
			return err
		}
		rec, err := sc.Ext(schemarecording.ConfigKind)
		if err != nil {
			return err
		}
		_, err = rec.Create(ctx, model.Record{
			schemarecording.ColCfgKey: schemarecording.CfgKey, schemarecording.ColCfgNS: `["sessions"]`,
			schemarecording.ColCfgConsent: "required", schemarecording.ColCfgIdleSecs: 900, schemarecording.ColCfgRetention: 365,
			schemarecording.ColCfgAI: false, schemarecording.ColCfgUpdatedBy: "user:" + e.memberID,
		})
		return err
	}); err != nil {
		t.Fatalf("store what Olivares AI Business stores: %v", err)
	}
	// Last: once the posture is stored, sign-in is open only to administrators.
	recordPresentComponent(t, eng.store, "1.0.1-business")
	setGlobalDemand(t, eng.store, true)
	return e
}

// serveWalk starts the Community build on dir, as the service does.
func serveWalk(t *testing.T, dir, tenant string) walkServer {
	t.Helper()
	logs := &syncBuffer{}
	prepareCompositionTestBoot(t)
	eng, err := boot(context.Background(), bootConfig{
		DataDir: dir, Engine: "sqlite", Version: "test", ServeMode: true,
		Logger: slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	if err != nil || eng == nil {
		t.Fatalf("the Community build did not start on a store Olivares AI Business wrote: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return walkServer{t: t, eng: eng, tenant: tenant, logs: logs}
}

// assertPaidEstateRefuses: at start, at sign-in and on the restrictions list, every stored
// control this build cannot enforce refuses, says what is stored and the two ways out.
func assertPaidEstateRefuses(t *testing.T, w walkServer) (root, admin string) {
	t.Helper()
	for _, want := range []string{"sign-in is open only to administrators", "this build plants none and watches for none"} {
		if !strings.Contains(w.logs.String(), want) {
			t.Errorf("the start did not say %q; log:\n%s", want, w.logs.String())
		}
	}
	code, _, raw := w.login(walkMemberEmail, walkPassword)
	if code != http.StatusServiceUnavailable || !strings.Contains(raw, "login_enforcement_unavailable") ||
		!strings.Contains(raw, "open only to administrators") || !strings.Contains(raw, "Olivares AI Business") || !strings.Contains(raw, "lift") {
		t.Errorf("a member's sign-in over the stored posture = %d %s; want 503 login_enforcement_unavailable with the two ways out", code, raw)
	}
	code, admin, raw = w.login(walkAdminEmail, walkPassword)
	if code != http.StatusOK || admin == "" {
		t.Fatalf("an organization's administrator signs in = %d %s; want 200", code, raw)
	}
	code, root, raw = w.login(walkRootEmail, walkRootPassword)
	if code != http.StatusOK || root == "" {
		t.Fatalf("the superadmin signs in = %d %s; want 200", code, raw)
	}
	code, body, raw := w.do("GET", "/v1/m/sessions/restrictions", root, nil)
	if code != http.StatusOK {
		t.Fatalf("GET the restrictions = %d %s", code, raw)
	}
	seen := map[string]map[string]any{}
	list, _ := body["restrictions"].([]any)
	for _, item := range list {
		v, _ := item.(map[string]any)
		name, _ := v["restriction"].(string)
		seen[name] = v
	}
	for _, key := range []string{"login-posture", "managed-scim", "tool-pins", "department-policies", "recording", "decoys"} {
		v := seen[key]
		refusal, _ := v["refusal"].(string)
		if v["in_force"] != true || !strings.Contains(refusal, "Install Olivares AI Business") || !strings.Contains(refusal, "lift") {
			t.Errorf("%s is not in force with its refusal: %v", key, v)
		}
		if stored, _ := v["stored"].([]any); len(stored) == 0 {
			t.Errorf("%s does not say what is stored: %v", key, v)
		}
	}
	return root, admin
}

// TestCommunityOverAPaidStoreRefusesWhatItCannotEnforce is the package-update case: the
// Community package installed over a server Olivares AI Business ran.
func TestCommunityOverAPaidStoreRefusesWhatItCannotEnforce(t *testing.T) {
	saved := recordingGateTTL
	recordingGateTTL = 0
	t.Cleanup(func() { recordingGateTTL = saved })
	ctx := context.Background()
	e := seedPaidEstate(t)
	if c := doctorDecoysCheck(ctx, doctorOptions{dataDir: e.dir}); c.Status != "warn" || !strings.Contains(c.Remediation, "lift decoys") {
		t.Errorf("doctor before the lift = %+v; want a warning naming the lift", c)
	}
	w := serveWalk(t, e.dir, e.tenant)
	root, admin := assertPaidEstateRefuses(t, w)

	// Row 1: the superadmin lifts the posture, audited; everyone signs in again.
	if code, _, raw := w.do("POST", "/v1/m/sessions/restrictions/login-posture/lift", admin, map[string]any{"confirm": true}); code != http.StatusForbidden {
		t.Errorf("an organization's administrator lifts the deployment's posture = %d %s; want 403", code, raw)
	}
	if code, _, raw := w.do("POST", "/v1/m/sessions/restrictions/login-posture/lift", root, map[string]any{"confirm": true}); code != http.StatusOK {
		t.Fatalf("the superadmin lifts the login posture = %d %s", code, raw)
	}
	code, member, raw := w.login(walkMemberEmail, walkPassword)
	if code != http.StatusOK || member == "" {
		t.Fatalf("a member's sign-in after the lift = %d %s; want 200", code, raw)
	}

	// Row 11: the recorded surface refuses the member, not the administrator, until lifted.
	code, body, raw := w.do("GET", "/v1/m/sessions/live", member, nil)
	if got, msg := walkErrorCode(body); code != http.StatusForbidden || got != "stored_restriction" || !strings.Contains(msg, "requires recording") {
		t.Errorf("a member on the recorded surface = %d %s; want 403 stored_restriction naming the recording", code, raw)
	}
	if code, body, raw := w.do("GET", "/v1/m/sessions/live", admin, nil); func() bool { c, _ := walkErrorCode(body); return c == "stored_restriction" }() {
		t.Errorf("an administrator on the recorded surface = %d %s; want past the stored recording", code, raw)
	}
	if code, _, raw := w.do("POST", "/v1/m/sessions/restrictions/recording/lift", admin, map[string]any{"confirm": true}); code != http.StatusOK {
		t.Fatalf("lift the required recording = %d %s", code, raw)
	}
	if code, body, raw := w.do("GET", "/v1/m/sessions/live", member, nil); func() bool { c, _ := walkErrorCode(body); return c == "stored_restriction" }() {
		t.Errorf("a member on the surface after the lift = %d %s; want past the stored recording", code, raw)
	}

	// Rows 6 and 7: lifted by the organization's administrator, audited (their refusals are
	// tested where they are decided: storedToolPins, departmentPolicyRefusal).
	for _, key := range []string{"tool-pins", "department-policies"} {
		if code, _, raw := w.do("POST", "/v1/m/sessions/restrictions/"+key+"/lift", admin, map[string]any{"confirm": true}); code != http.StatusOK {
			t.Errorf("lift %s = %d %s", key, code, raw)
		}
	}

	// Row 4: removing a member is refused while the target would keep their access.
	code, issued, raw := w.do("POST", "/v1/tokens", root, map[string]any{"name": "walk", "tenant": e.tenant, "role": "admin"})
	token, _ := issued["token"].(string)
	if code != http.StatusCreated && code != http.StatusOK || token == "" {
		t.Fatalf("issue an administrator's token = %d %s", code, raw)
	}
	code, body, raw = w.do("DELETE", "/v1/members/"+e.memberID, token, nil)
	if got, msg := walkErrorCode(body); code != http.StatusForbidden || got != "stored_restriction" || !strings.Contains(msg, "managed SCIM target") {
		t.Errorf("remove a member under a stored managed SCIM target = %d %s; want 403 stored_restriction", code, raw)
	}
	if code, _, raw := w.do("POST", "/v1/m/sessions/restrictions/managed-scim/lift", admin, map[string]any{"confirm": true}); code != http.StatusOK {
		t.Fatalf("lift the managed SCIM target = %d %s", code, raw)
	}
	if code, _, raw := w.do("DELETE", "/v1/members/"+e.memberID, token, nil); code != http.StatusNoContent {
		t.Errorf("remove the member after the lift = %d %s; want 204", code, raw)
	}

	// Row 9: the superadmin lifts the decoys; doctor says so.
	if code, _, raw := w.do("POST", "/v1/m/sessions/restrictions/decoys/lift", root, map[string]any{"confirm": true}); code != http.StatusOK {
		t.Fatalf("lift the decoys = %d %s", code, raw)
	}
	code, body, raw = w.do("GET", "/v1/m/sessions/restrictions", root, nil)
	if code != http.StatusOK || strings.Contains(raw, `"in_force":true`) {
		t.Errorf("after every lift the restrictions = %d %s; want none in force", code, raw)
	}
	_ = body

	// Every lift is in the audit log, and nothing stored was lost.
	tenant, _ := model.ParseTenantID(e.tenant)
	lifts := map[string]int{}
	for _, at := range []model.TenantID{tenant, model.SystemTenantID} {
		if err := w.eng.store.View(ctx, at, func(sc store.Scope) error {
			// A walked event carries no metadata: the stored canonical string is read here.
			walker, ok := sc.Audit().(store.CanonicalWalker)
			if !ok {
				return errors.New("the canonical audit read is unavailable")
			}
			return walker.WalkCanonical(ctx, 0, func(ev model.AuditEvent, meta string, _ []byte) error {
				if ev.Action != "sessions.restrictions.lifted" && ev.Action != "auth.login_policy.lifted" {
					return nil
				}
				if err := json.Unmarshal([]byte(meta), &ev.Meta); err != nil {
					return err
				}
				r, _ := ev.Meta["restriction"].(string)
				lifts[ev.Action+":"+r]++
				return nil
			})
		}); err != nil {
			t.Fatalf("read the audit log of %s: %v", at, err)
		}
	}
	for _, want := range []string{"auth.login_policy.lifted:", "sessions.restrictions.lifted:recording", "sessions.restrictions.lifted:tool-pins",
		"sessions.restrictions.lifted:department-policies", "sessions.restrictions.lifted:managed-scim", "sessions.restrictions.lifted:decoys"} {
		if lifts[want] != 1 {
			t.Errorf("audit %s recorded %d times; want once (all: %v)", want, lifts[want], lifts)
		}
	}
	if items, err := storedToolPinItems(ctx, w.eng.store, tenant); err != nil || len(items) != 1 {
		t.Errorf("the stored tool pin after its lift = %v (%v); want it kept", items, err)
	}
	if ns, err := recordedNamespaces(ctx, w.eng.store, tenant); err != nil || len(ns) != 1 {
		t.Errorf("the stored recording after its lift = %v (%v); want it kept", ns, err)
	}
	if err := w.eng.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if c := doctorDecoysCheck(ctx, doctorOptions{dataDir: e.dir}); c.Status != "pass" {
		t.Errorf("doctor after the lift = %+v; want pass", c)
	}
}

// TestCommunityRestoredFromAPaidBackupRefuses is the `olivares dr restore` case: the backup of
// a server Olivares AI Business ran, restored as the how-to says onto the new, empty server a
// Community package install started.
func TestCommunityRestoredFromAPaidBackupRefuses(t *testing.T) {
	prevVersion := version
	version = "1.9.0" // the manifest takes it; an unstamped binary's bundle is refused
	t.Cleanup(func() { version = prevVersion })
	e := seedPaidEstate(t)
	r := restoreEstate{
		bundle: filepath.Join(t.TempDir(), "olivares-dr.drbundle"),
		pass:   filepath.Join(t.TempDir(), "pass"),
		target: t.TempDir(),
	}
	if err := os.WriteFile(r.pass, []byte("a strong DR passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runDR(t, "backup", "--data-dir", e.dir, "--engine", "sqlite", "--out", r.bundle, "--passphrase-file", r.pass); err != nil {
		t.Fatalf("backup: %v\n%s", err, out)
	}
	prepareCompositionTestBoot(t)
	fresh, err := boot(context.Background(), bootConfig{DataDir: r.target, Engine: "sqlite", Version: "test"})
	if err != nil {
		t.Fatalf("boot the new server: %v", err)
	}
	if err := fresh.Close(); err != nil {
		t.Fatalf("close the new server: %v", err)
	}
	if out, err := runDR(t, r.howToRestore(t)...); err != nil {
		t.Fatalf("the how-to's restore: %v\n%s", err, out)
	}
	assertPaidEstateRefuses(t, serveWalk(t, r.target, e.tenant))
}

// TestAnAdministratorWhoSignsInOnlyThroughSSOGetsInFromTheHost: the stored posture admits
// administrators only, and the only superadmin signs in through single sign-on, which this
// build does not carry. The host operator gives that superadmin a one-time password
// (`olivares admin password`), who signs in, changes it, and lifts the posture.
func TestAnAdministratorWhoSignsInOnlyThroughSSOGetsInFromTheHost(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	prepareCompositionTestBoot(t)
	eng, err := boot(ctx, bootConfig{DataDir: dir, Engine: "sqlite", Version: "test", Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("boot: %v", err)
	}
	var tenant model.TenantID
	if err := eng.store.System(ctx, func(sys store.SystemScope) error {
		o, err := sys.CreateOrg(ctx, model.Org{Name: "Conservas", Slug: "conservas", Status: model.StatusActive})
		tenant = o.TenantID
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := eng.store.AuthMutate(ctx, func(as store.AuthScope) error {
		_, err := as.Users().Create(ctx, model.User{Email: "ops@conservas.test", DisplayName: "Signs in through SSO",
			Status: model.StatusActive, IsSuperadmin: true, SsoSubject: "https://idp.conservas.test\x1fops"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	recordPresentComponent(t, eng.store, "1.0.1-business")
	setGlobalDemand(t, eng.store, true)
	_ = eng.Close()

	cmd := newRootCmd()
	var out, errOut strings.Builder
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetContext(ctx)
	cmd.SetArgs([]string{"admin", "password", "--email", "ops@conservas.test", "--actor", "host-operator", "--reason", "signs in only through SSO", "--yes", "-o", "json", "--data-dir", dir})
	prepareCompositionTestBoot(t)
	if err := cmd.Execute(); err != nil {
		t.Fatalf("olivares admin password on the host: %v\n%s", err, errOut.String())
	}
	var set adminPasswordResult
	if err := json.Unmarshal([]byte(out.String()), &set); err != nil || set.Password == "" {
		t.Fatalf("admin password = %s (%v)", out.String(), err)
	}

	w := serveWalk(t, dir, tenant.String())
	code, oneTime, raw := w.login("ops@conservas.test", set.Password)
	if code != http.StatusOK || oneTime == "" {
		t.Fatalf("the superadmin signs in with the one-time password over the stored posture = %d %s; want 200", code, raw)
	}
	p, err := w.eng.authr.Authenticate(ctx, oneTime)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.eng.authr.ChangeOwnPassword(ctx, p, set.Password, "a-new-walk-password-2026", "10.0.0.1", nil); err != nil {
		t.Fatalf("change the one-time password: %v", err)
	}
	code, token, raw := w.login("ops@conservas.test", "a-new-walk-password-2026")
	if code != http.StatusOK || token == "" {
		t.Fatalf("sign in with the new password = %d %s", code, raw)
	}
	if code, _, raw := w.do("POST", "/v1/m/sessions/restrictions/login-posture/lift", token, map[string]any{"confirm": true}); code != http.StatusOK {
		t.Fatalf("the superadmin lifts the posture = %d %s", code, raw)
	}
}
