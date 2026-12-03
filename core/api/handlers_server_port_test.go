// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
)

// Changing the console port is the same exposure as changing the certificate: it needs a
// configured administrative step-up, satisfied by the session. A password-only
// administrator is refused before anything is saved ( row 1).
func TestServerPortChangeNeedsAConfiguredStepUp(t *testing.T) {
	h := newHarness(t)
	h.srv.SetListenPort(&api.ListenPortControl{Port: 8443, DefaultPort: 8443, Probe: func(int) error { return nil }})
	root := h.adminLogin()
	body := map[string]any{"port": 9443}

	if r := h.do("PUT", "/v1/server/port", root, body, nil); r.code != http.StatusConflict || errorCodeOf(r) != "exposure_requires_step_up" {
		t.Fatalf("PUT with no step-up policy = %d %s, want 409 exposure_requires_step_up", r.code, r.raw)
	}
	if r := h.do("GET", "/v1/server/address", root, nil, nil); r.code != http.StatusOK || r.body["saved_port"] != float64(0) {
		t.Fatalf("after the refusal GET = %d %s, want nothing saved", r.code, r.raw)
	}
	h.requireStepUp(auth.StepUpTOTP)
	if r := h.do("PUT", "/v1/server/port", root, body, nil); r.code != http.StatusForbidden || errorCodeOf(r) != "step_up_required" {
		t.Fatalf("PUT at AAL1 = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	h.elevate(root)
	if r := h.do("PUT", "/v1/server/port", root, body, nil); r.code != http.StatusOK || r.body["saved_port"] != float64(9443) {
		t.Fatalf("PUT past the step-up = %d %s, want 200 and port 9443 saved", r.code, r.raw)
	}
}

// Settings › Server address › Port is gated as the certificate is (the Community source row 1):
// with no administrative step-up configured nobody moves the listener, a password-only
// session is refused once one is, and an organization's owner is never the server's
// administrator. Only the administrator past the step-up saves a port.
func TestServerPortChangesNeedAnAdministratorPastTheStepUp(t *testing.T) {
	h := newHarnessOpts(t, nil)
	probed := 0
	var recorded []int
	h.srv.SetListenPort(&api.ListenPortControl{Port: 8443, DefaultPort: 8443, Probe: func(int) error { probed++; return nil },
		Saved: func(port int) error { recorded = append(recorded, port); return nil }})
	root := h.adminLogin()
	body := map[string]any{"port": 9443}
	saved := func(token string) any {
		t.Helper()
		r := h.do("GET", "/v1/server/address", token, nil, nil)
		if r.code != http.StatusOK {
			t.Fatalf("GET /v1/server/address = %d %s", r.code, r.raw)
		}
		return r.body["saved_port"]
	}

	// No step-up configured: a password alone is refused before anything is probed or saved.
	if r := h.do("PUT", "/v1/server/port", root, body, nil); r.code != http.StatusConflict || errorCodeOf(r) != "exposure_requires_step_up" {
		t.Errorf("PUT with no step-up policy = %d %s, want 409 exposure_requires_step_up", r.code, r.raw)
	}
	tenant := h.createOrg(root, "corp")
	owner := h.mkMember(root, "owner@corp.invalid", "owner-password", auth.RoleOwner, tenant)
	h.requireStepUp(auth.StepUpTOTP)
	// The administrator's own session before the second factor.
	if r := h.do("PUT", "/v1/server/port", root, body, nil); r.code != http.StatusForbidden || errorCodeOf(r) != "step_up_required" {
		t.Errorf("PUT at AAL1 = %d %s, want 403 step_up_required", r.code, r.raw)
	}
	// An organization's owner, even past the step-up, is not the server's administrator.
	h.elevate(owner)
	if r := h.do("PUT", "/v1/server/port", owner, body, tenantHdr(tenant)); r.code != http.StatusForbidden {
		t.Errorf("PUT by an organization owner = %d %s, want 403", r.code, r.raw)
	}
	if probed != 0 || saved(root) != float64(0) || len(recorded) != 0 {
		t.Fatalf("a refused caller reached the listener: probed %d, saved_port %v, recorded for the host %v", probed, saved(root), recorded)
	}

	// The administrator past the step-up saves the port.
	h.elevate(root)
	if r := h.do("PUT", "/v1/server/port", root, body, nil); r.code != http.StatusOK || r.body["saved_port"] != float64(9443) {
		t.Fatalf("PUT past the step-up = %d %s, want 200 with saved_port 9443", r.code, r.raw)
	}
	// The saved port is recorded where the Server image's root step reads it, once it is in the store.
	if len(recorded) != 1 || recorded[0] != 9443 {
		t.Fatalf("recorded for the host %v, want [9443]", recorded)
	}
	if r := h.do("PUT", "/v1/server/port", root, map[string]any{"port": 9556}, nil); r.code != http.StatusOK ||
		r.body["port_pending"] != true || r.body["port"] != float64(8443) || r.body["restarting"] != false ||
		r.body["saved_port"] != float64(9556) || len(recorded) != 2 || recorded[1] != 9556 {
		t.Fatalf("replacing the pending request = %d %s, records %v", r.code, r.raw, recorded)
	}

}

func TestServerPortFailedImageHandoffKeepsPreviousRequest(t *testing.T) {
	h := newHarnessOpts(t, nil)
	var hostRequest int
	h.srv.SetListenPort(&api.ListenPortControl{Port: 8443, DefaultPort: 8443,
		Probe: func(int) error { return nil },
		Saved: func(port int) error {
			hostRequest = port
			if port == 9557 {
				return errors.New("handoff directory sync failed")
			}
			return nil
		},
	})
	root := h.adminLogin()
	h.requireStepUp(auth.StepUpTOTP)
	h.elevate(root)
	if r := h.do("PUT", "/v1/server/port", root, map[string]any{"port": 9556}, nil); r.code != http.StatusOK {
		t.Fatalf("initial request: %d", r.code)
	}
	if r := h.do("PUT", "/v1/server/port", root, map[string]any{"port": 9557}, nil); r.code == http.StatusOK {
		t.Fatal("failed handoff reported success")
	}
	state := h.do("GET", "/v1/server/address", root, nil, nil)
	if state.code != http.StatusOK || state.body["saved_port"] != float64(9556) || hostRequest != 9556 {
		t.Fatalf("previous pending request lost: status %d saved=%v host=%d", state.code, state.body["saved_port"], hostRequest)
	}
}

func TestServerPortOnlyConfirmedImagePortMovesTheSavedOrigin(t *testing.T) {
	for _, tc := range []struct{ name, initial, want string }{
		{"direct", "https://console.example:8443", "https://console.example:9556"},
		{"proxy", "https://console.example", "https://console.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessOpts(t, nil)
			h.srv.SetListenPort(&api.ListenPortControl{Port: 8443, DefaultPort: 8443,
				Probe: func(int) error { return nil }, Saved: func(int) error { return nil }})
			root := h.adminLogin()
			h.requireStepUp(auth.StepUpTOTP)
			h.elevate(root)
			if r := h.do("PUT", "/v1/server/address", root, map[string]any{"public_url": tc.initial}, nil); r.code != http.StatusOK {
				t.Fatalf("set address: %d %s", r.code, r.raw)
			}
			if r := h.do("PUT", "/v1/server/port", root, map[string]any{"port": 9556}, nil); r.code != http.StatusOK || r.body["saved_public_url"] != tc.initial {
				t.Fatalf("pending request moved the origin: %d %s", r.code, r.raw)
			}
			for _, ports := range [][2]int{{9556, 8443}, {9557, 9557}, {9556, 9556}, {9556, 9556}} {
				_, err := h.authr.ConfirmImageConsolePort(t.Context(), ports[0], ports[1], 8443)
				if err != nil {
					t.Fatal(err)
				}
				want := tc.initial
				if ports == [2]int{9556, 9556} {
					want = tc.want
				}
				r := h.do("GET", "/v1/server/address", root, nil, nil)
				if r.code != http.StatusOK || r.body["saved_public_url"] != want || r.body["saved_port"] != float64(9556) {
					t.Fatalf("request/served %v: %d %s, want %s", ports, r.code, r.raw, want)
				}
			}
		})
	}
}

func TestServerPortRetryAfterAnImageRefusalIsPending(t *testing.T) {
	h := newHarnessOpts(t, nil)
	h.srv.SetListenPort(&api.ListenPortControl{Port: 8443, DefaultPort: 8443,
		StartError: "previous restart refused 9556", RefusedPort: 9556,
		Probe: func(int) error { return nil }, Saved: func(int) error { return nil }})
	root := h.adminLogin()
	h.requireStepUp(auth.StepUpTOTP)
	h.elevate(root)
	r := h.do("PUT", "/v1/server/port", root, map[string]any{"port": 9556}, nil)
	if r.code != http.StatusOK || r.body["port_pending"] != true || r.body["port_error"] != nil || r.body["port"] != float64(8443) {
		t.Fatalf("retry of a refused port = %d %s", r.code, r.raw)
	}
}
