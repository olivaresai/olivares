// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// keptPins is a verifier that pins nothing itself and only keeps the pins an organization
// stored under a build that pins, with the refusal its caller must read in full.
type keptPins struct {
	fakePinVerifier
	stored    map[string]bool
	storedErr error
	verified  []string
}

const keptPinsRefusal = "This tool's definition no longer matches the definition this organization pinned."

func (k *keptPins) PinStored(_ context.Context, _, tool string) (bool, error) {
	return k.stored[tool], k.storedErr
}

func (k *keptPins) Verify(ctx context.Context, server, tool, fingerprint string) (bool, string, error) {
	k.verified = append(k.verified, tool)
	return k.fakePinVerifier.Verify(ctx, server, tool, fingerprint)
}

func (k *keptPins) PinRefusalMessage() string { return keptPinsRefusal }

// A tool whose stored pin no longer matches is refused, 403, with the verifier's own refusal.
func TestRSKeptPinsRefuseAChangedToolWithTheirRefusal(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	pv := &keptPins{fakePinVerifier: fakePinVerifier{allowed: false, reason: "definition changed"}, stored: map[string]bool{"search": true}}
	rs := newRSWithPin(t, jwks, pv)
	w := httptest.NewRecorder()
	rs.ServeHTTP(w, toolsCallReq(token, "search", `{"q":"test"}`))
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), keptPinsRefusal) {
		t.Fatalf("a changed tool with a stored pin = %d %s; want 403 with the kept pins' refusal", w.Code, w.Body.String())
	}
}

// A tool with no stored pin is called as without a verifier: nothing is verified.
func TestRSKeptPinsCallAToolWithoutAStoredPinUnverified(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	pv := &keptPins{fakePinVerifier: fakePinVerifier{allowed: false, reason: "never asked"}, stored: map[string]bool{}}
	rs := newRSWithPin(t, jwks, pv)
	w := httptest.NewRecorder()
	rs.ServeHTTP(w, toolsCallReq(token, "search", `{"q":"test"}`))
	if w.Code != http.StatusOK {
		t.Fatalf("a tool with no stored pin = %d %s; want 200", w.Code, w.Body.String())
	}
	if len(pv.verified) != 0 {
		t.Fatalf("a tool with no stored pin was verified: %v", pv.verified)
	}
}

// Pins that cannot be read refuse the call: an unreadable restriction never opens.
func TestRSKeptPinsThatCannotBeReadRefuse(t *testing.T) {
	token, jwks := mintAccessToken(t, "k1", rsResource, "tools:read", validExp())
	pv := &keptPins{fakePinVerifier: fakePinVerifier{allowed: true}, storedErr: errors.New("store unavailable")}
	rs := newRSWithPin(t, jwks, pv)
	w := httptest.NewRecorder()
	rs.ServeHTTP(w, toolsCallReq(token, "search", `{"q":"test"}`))
	if w.Code != http.StatusForbidden {
		t.Fatalf("unreadable stored pins = %d %s; want 403", w.Code, w.Body.String())
	}
}
