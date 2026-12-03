// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package api_test

import (
	"net/http"
	"testing"

	"github.com/olivaresai/olivares/core/api"
	"github.com/olivaresai/olivares/core/auth"
	"github.com/olivaresai/olivares/core/webaddr"
)

// The address an appliance installed from an older ISO declares once the package upgrade has
// rewritten the old kickstart default (appliance/layer/base MigrateConsoleAddress writes
// OLIVARES_PUBLIC_URL=https://olivares.example.test:8443 for the host olivares.example.test),
// and the default it replaced.
const (
	applianceConsoleAddress   = "https://olivares.example.test:8443"
	oldInstallerConsoleOrigin = "https://olivares.example.test:9443"
)

// A passkey registers and steps up at https://<host>:8443 when the engine takes its relying party
// from the rewritten address, as the engine's start does with a declared OLIVARES_PUBLIC_URL and no
// explicit pair (cmd/olivares resolveWebAuthnRP, case 2). The same ceremony from the old default's
// origin is refused, which is why an appliance left on :9443 could not use passkeys.
func TestPasskeyCeremonySucceedsAtTheApplianceAddressAfterTheUpgrade(t *testing.T) {
	addr, err := webaddr.Parse("OLIVARES_PUBLIC_URL", applianceConsoleAddress)
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := auth.WebAuthnRPFromAddress(addr)
	if !ok {
		t.Fatalf("%s cannot be a relying party", applianceConsoleAddress)
	}
	if rp.ID != "olivares.example.test" || len(rp.Origins) != 1 || rp.Origins[0] != applianceConsoleAddress {
		t.Fatalf("relying party = %+v, want olivares.example.test at %s", rp, applianceConsoleAddress)
	}
	onEachEngine(t, func(o *api.Options) { o.WebAuthn = rp }, func(t *testing.T, h *harness) {
		token := h.adminLogin()
		h.confirmPassword(token) // a passkey set up in this session counts for it with the password proven
		soft := newSoftAuthenticator(t)
		soft.rpID = rp.ID

		opts := h.do("POST", "/v1/auth/webauthn/register/options", token, nil, nil)
		if opts.code != http.StatusOK {
			t.Fatalf("register options = %d %s", opts.code, opts.raw)
		}
		if pk := opts.body["publicKey"].(map[string]any); pk["rp"].(map[string]any)["id"] != rp.ID {
			t.Fatalf("registration relying party = %v, want %s", pk["rp"], rp.ID)
		}
		r := h.do("POST", "/v1/auth/webauthn/register", token,
			map[string]any{"credential": soft.register(t, opts, flagUP|flagUV|flagAT, applianceConsoleAddress)}, nil)
		if r.code != http.StatusOK || r.body["ok"] != true {
			t.Fatalf("register at %s = %d %s", applianceConsoleAddress, r.code, r.raw)
		}

		old := h.do("POST", "/v1/auth/webauthn/authenticate/options", token, nil, nil)
		if old.code != http.StatusOK {
			t.Fatalf("auth options = %d %s", old.code, old.raw)
		}
		if r := h.do("POST", "/v1/auth/webauthn/authenticate", token,
			map[string]any{"credential": soft.assert(t, old, flagUP|flagUV, oldInstallerConsoleOrigin, false)}, nil); r.code != http.StatusForbidden {
			t.Fatalf("step-up from %s = %d %s, want 403", oldInstallerConsoleOrigin, r.code, r.raw)
		}

		aopts := h.do("POST", "/v1/auth/webauthn/authenticate/options", token, nil, nil)
		if aopts.code != http.StatusOK {
			t.Fatalf("auth options = %d %s", aopts.code, aopts.raw)
		}
		r = h.do("POST", "/v1/auth/webauthn/authenticate", token,
			map[string]any{"credential": soft.assert(t, aopts, flagUP|flagUV, applianceConsoleAddress, false)}, nil)
		if r.code != http.StatusOK || r.body["aal"] != float64(3) {
			t.Fatalf("step-up at %s = %d %s", applianceConsoleAddress, r.code, r.raw)
		}
		if aal, _ := whoamiAAL(t, h, token); aal != 3 {
			t.Fatalf("aal after the step-up = %d, want 3", aal)
		}
	})
}

// The appliance's default address when its host name is a single label: the name its console
// banner gives, https://<host>.local:8443, which can hold a passkey where the bare name cannot.
const applianceMDNSAddress = "https://olivares.local:8443"

// server-info names where passkeys work, and offers the passkey sign-in only there: a person who
// reached the same server at its bare host name or its LAN address is sent to the declared one
// instead of a ceremony the browser refuses. With no declared address the relying party is taken
// from each request, and server-info names no other place.
func TestServerInfoNamesWherePasskeysWorkAndOffersThemOnlyThere(t *testing.T) {
	addr, err := webaddr.Parse("OLIVARES_PUBLIC_URL", applianceMDNSAddress)
	if err != nil {
		t.Fatal(err)
	}
	rp, ok := auth.WebAuthnRPFromAddress(addr)
	if !ok {
		t.Fatalf("%s cannot be a relying party", applianceMDNSAddress)
	}
	onEachEngine(t, func(o *api.Options) { o.WebAuthn = rp }, func(t *testing.T, h *harness) {
		h.adminLogin() // setup done: before it every public route answers setup_required
		for base, offered := range map[string]bool{
			"http://olivares.local:8443": true, "http://sub.olivares.local:8443": true,
			"http://olivares:8443": false, "http://192.0.2.10:8443": false, "http://olivares.lan:8443": false,
		} {
			info := h.do("GET", base+"/v1/server-info", "", nil, nil)
			if info.code != http.StatusOK {
				t.Fatalf("server-info at %s = %d %s", base, info.code, info.raw)
			}
			if info.body["passkey_sign_in"] != offered {
				t.Errorf("server-info at %s: passkey_sign_in = %v, want %v", base, info.body["passkey_sign_in"], offered)
			}
			if info.body["passkey_origin"] != applianceMDNSAddress {
				t.Errorf("server-info at %s: passkey_origin = %v, want %s", base, info.body["passkey_origin"], applianceMDNSAddress)
			}
		}
	})

	h := newHarness(t)
	h.adminLogin()
	if info := h.do("GET", "/v1/server-info", "", nil, nil); info.body["passkey_origin"] != nil {
		t.Errorf("with no declared address server-info names %v as where passkeys work", info.body["passkey_origin"])
	}
}

// A package install declares no address before setup, and the relying party follows each
// request. /setup reached at the server's LAN address must still say where passkeys work: this
// machine's own name, which the certificate it serves names, at the port the request came to.
// A name the served certificate does not carry is never offered.
func TestServerInfoNamesTheMachinesOwnPasskeyNameWhenNoneIsDeclared(t *testing.T) {
	h, _, _ := certHarness(t, certHost, false)
	h.srv.SetMachinePasskeyName(certHost)
	want := "https://" + certHost + ":8443"
	check := func(when string) {
		t.Helper()
		for base, offered := range map[string]bool{
			"http://192.0.2.10:8443": false, "http://" + certHost + ":8443": true,
		} {
			info := h.do("GET", base+"/v1/server-info", "", nil, nil)
			if info.code != http.StatusOK {
				t.Fatalf("%s: server-info at %s = %d %s", when, base, info.code, info.raw)
			}
			if info.body["passkey_origin"] != want || info.body["passkey_sign_in"] != offered {
				t.Errorf("%s: server-info at %s: passkey_origin = %v, passkey_sign_in = %v; want %s and %v",
					when, base, info.body["passkey_origin"], info.body["passkey_sign_in"], want, offered)
			}
		}
	}
	check("before setup")
	h.adminLogin()
	check("after setup")

	h.srv.SetMachinePasskeyName("elsewhere.example")
	if info := h.do("GET", "http://192.0.2.10:8443/v1/server-info", "", nil, nil); info.body["passkey_origin"] != nil {
		t.Errorf("server-info names %v, a name the served certificate does not carry", info.body["passkey_origin"])
	}
}
