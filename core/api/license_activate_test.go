// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type spyLicenseActivator struct {
	stubLicenseService
	calls    int
	lastKey  string
	lastXfer bool
	result   api.LicenseKeyActivationResult
}

func (s *spyLicenseActivator) ActivateLicenseKey(_ context.Context, key string, transfer bool) (api.LicenseKeyActivationResult, error) {
	s.calls++
	s.lastKey = key
	s.lastXfer = transfer
	return s.result, nil
}

func TestActivateLicenseKeyEnforcesAdminStepUpAndAuditsWithoutKey(t *testing.T) {
	fixture := strings.Join([]string{"OAI", "ABCDE", "FGHIJ", "KLMNP", "QRSTV", "WXYZ2"}, "-")
	const wantInstanceID = "inst_0123456789abcdef01234567"
	spy := &spyLicenseActivator{
		stubLicenseService: stubLicenseService{status: "none"},
		result: api.LicenseKeyActivationResult{
			Result:                 "activated",
			Message:                "Switching this server to Olivares AI Business.",
			Edition:                "business",
			InstanceID:             wantInstanceID,
			Finished:               false,
			Switching:              true,
			EditionSwitchAvailable: true,
		},
	}
	h := newHarnessOpts(t, func(o *api.Options) { o.License = spy })
	admin := h.adminLogin()
	tenant := h.createOrg(admin, "acme-sp5")

	// 1. Unauthenticated request is refused 401 and never invokes the activator.
	if r := h.do("POST", "/v1/console/license/activate", "", map[string]any{"key": fixture}, nil); r.code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated activate = %d %s, want 401", r.code, r.raw)
	}
	if spy.calls != 0 {
		t.Fatalf("unauthenticated request invoked activator %d times", spy.calls)
	}

	// 2. Authenticated non-admin (tenant editor/member) is refused 403 and never invokes the activator (SP-5).
	if cr := h.do("POST", "/v1/users", admin, map[string]any{"email": "member@acme.io", "password": "memberpass1", "tenant": tenant.String(), "role": auth.RoleEditor}, nil); cr.code != http.StatusCreated {
		t.Fatalf("create non-admin user = %d %s", cr.code, cr.raw)
	}
	lr := h.do("POST", "/v1/auth/login", "", map[string]any{"email": "member@acme.io", "password": "memberpass1"}, nil)
	if lr.code != http.StatusOK {
		t.Fatalf("non-admin login = %d %s", lr.code, lr.raw)
	}
	memberTok := lr.body["token"].(string)
	if r := h.do("POST", "/v1/console/license/activate", memberTok, map[string]any{"key": fixture}, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Fatalf("non-admin activate = %d %s, want 403", r.code, r.raw)
	}
	if spy.calls != 0 {
		t.Fatalf("non-admin request invoked activator %d times", spy.calls)
	}

	// 3. Superadmin with missing/stale step-up is refused 403 step_up_required (SP-5).
	h.requirePasskeyStepUp()
	if r := h.do("POST", "/v1/console/license/activate", admin, map[string]any{"key": fixture}, nil); r.code != http.StatusForbidden || errorCode(r) != "step_up_required" {
		t.Fatalf("stale step-up activate = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	if spy.calls != 0 {
		t.Fatalf("stale step-up request invoked activator %d times", spy.calls)
	}

	// 4. Fresh superadmin session succeeds, forwards transfer=true, and writes signed audit ledger entries with instance_id and ZERO key bytes (SP-5).
	h2 := newHarnessOpts(t, func(o *api.Options) { o.License = spy })
	admin2 := h2.adminLogin()
	r := h2.do("POST", "/v1/console/license/activate", admin2, map[string]any{"key": fixture, "transfer": true}, nil)
	if r.code != http.StatusOK {
		t.Fatalf("superadmin activate = %d %s, want 200", r.code, r.raw)
	}
	if spy.calls != 1 || spy.lastKey != fixture || !spy.lastXfer {
		t.Fatalf("spy state = {calls:%d key:%q xfer:%v}, want 1 / %q / true", spy.calls, spy.lastKey, spy.lastXfer, fixture)
	}
	if r.body["switching"] != true || r.body["edition"] != "business" {
		t.Fatalf("response body = %s", r.raw)
	}

	// Verify signed system audit log recorded both `license.activate` and `edition.switch.requested`
	// with instance_id and ZERO bytes of the activation key (both over HTTP and in stored canonical metadata).
	ar := h2.do("GET", "/v1/audit/system?limit=50", admin2, nil, nil)
	if ar.code != http.StatusOK {
		t.Fatalf("GET /v1/audit/system = %d %s", ar.code, ar.raw)
	}
	if strings.Contains(ar.raw, fixture) || strings.Contains(ar.raw, "OAI-ABCDE") {
		t.Fatalf("SP-5 VIOLATION: activation key leaked into audit HTTP response: %s", ar.raw)
	}
	var auditResp struct {
		Items []struct {
			Action string `json:"action"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(ar.raw), &auditResp); err != nil {
		t.Fatalf("decode audit response: %v", err)
	}
	seenActivate, seenSwitch := false, false
	for _, ev := range auditResp.Items {
		if ev.Action == "license.activate" {
			seenActivate = true
		}
		if ev.Action == "edition.switch.requested" {
			seenSwitch = true
		}
	}
	if !seenActivate || !seenSwitch {
		t.Fatalf("SP-5 audit actions missing: license.activate=%v edition.switch.requested=%v (items=%+v)", seenActivate, seenSwitch, auditResp.Items)
	}

	// Inspect the stored canonical metadata directly in the signed system ledger.
	storedActivateMeta, storedSwitchMeta := false, false
	if err := h2.st.View(context.Background(), model.SystemTenantID, func(sc store.Scope) error {
		cw, ok := sc.Audit().(store.CanonicalWalker)
		if !ok {
			t.Fatal("system audit log does not implement store.CanonicalWalker")
		}
		return cw.WalkCanonical(context.Background(), 0, func(ev model.AuditEvent, metaCanonical string, _ []byte) error {
			if strings.Contains(metaCanonical, fixture) || strings.Contains(metaCanonical, "OAI-ABCDE") {
				t.Fatalf("SP-5 VIOLATION: activation key leaked into stored canonical audit meta (%s): %s", ev.Action, metaCanonical)
			}
			if ev.Action != "license.activate" && ev.Action != "edition.switch.requested" {
				return nil
			}
			var meta map[string]any
			if err := json.Unmarshal([]byte(metaCanonical), &meta); err != nil {
				t.Fatalf("decode stored canonical meta for %s: %v (%q)", ev.Action, err, metaCanonical)
			}
			if meta["instance_id"] != wantInstanceID {
				t.Fatalf("%s stored audit meta missing instance_id %q: %+v", ev.Action, wantInstanceID, meta)
			}
			if ev.Action == "license.activate" {
				storedActivateMeta = true
			}
			if ev.Action == "edition.switch.requested" {
				storedSwitchMeta = true
			}
			return nil
		})
	}); err != nil {
		t.Fatalf("read stored system audit ledger: %v", err)
	}
	if !storedActivateMeta || !storedSwitchMeta {
		t.Fatalf("stored canonical audit metadata missing: license.activate=%v edition.switch.requested=%v", storedActivateMeta, storedSwitchMeta)
	}
}
