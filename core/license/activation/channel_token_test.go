// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package activation

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func signTestChannelToken(t *testing.T, priv ed25519.PrivateKey, claims ChannelTokenClaims) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, payload)
	return ChannelTokenPrefix + base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestVerifyChannelTokenAndBounds(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	validClaims := ChannelTokenClaims{
		Version:   2,
		Subject:   "inst_" + strings.Repeat("a", 32),
		LicenseID: "lic_test_1",
		Set:       "biz+reg",
		IssuedAt:  now.Unix(),
		ExpiresAt: now.Add(24 * time.Hour).Unix(),
	}
	tok := signTestChannelToken(t, priv, validClaims)
	if len(tok) >= 350 {
		t.Fatalf("expected compact token < 350 bytes, got %d", len(tok))
	}

	got, err := VerifyChannelToken(tok, []ed25519.PublicKey{pub}, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("VerifyChannelToken failed: %v", err)
	}
	if got != validClaims {
		t.Fatalf("claims mismatch: got %+v want %+v", got, validClaims)
	}
	if !SetMatchesEdition(got.Set, "business") || SetMatchesEdition(got.Set, "engineer") {
		t.Fatalf("unexpected SetMatchesEdition for %q", got.Set)
	}

	// Wrong key -> ErrChannelTokenUntrusted.
	if _, err := VerifyChannelToken(tok, []ed25519.PublicKey{otherPub}, now.Add(time.Hour)); !errors.Is(err, ErrChannelTokenUntrusted) {
		t.Fatalf("expected ErrChannelTokenUntrusted, got %v", err)
	}
	// Expired -> ErrChannelTokenExpired.
	if _, err := VerifyChannelToken(tok, []ed25519.PublicKey{pub}, now.Add(24*time.Hour)); !errors.Is(err, ErrChannelTokenExpired) {
		t.Fatalf("expected ErrChannelTokenExpired at exp boundary, got %v", err)
	}
	// Before iat -> ErrChannelTokenExpired.
	if _, err := VerifyChannelToken(tok, []ed25519.PublicKey{pub}, now.Add(-ClockSkew-time.Second)); !errors.Is(err, ErrChannelTokenExpired) {
		t.Fatalf("expected ErrChannelTokenExpired before iat, got %v", err)
	}
	// A clock a minute behind the service's still holds the token it just received.
	if _, err := VerifyChannelToken(tok, []ed25519.PublicKey{pub}, now.Add(-time.Minute)); err != nil {
		t.Fatalf("token read one minute before its iat = %v, want accepted within ClockSkew", err)
	}
}

func TestRefreshStateRefusesRawActivationKeyAndStatusDoesNotCreatePublicDir(t *testing.T) {
	dir := t.TempDir()
	// Refusing a raw OAI- key in activation-refresh.json.
	err := WriteRefreshState(dir, &RefreshState{
		InstanceID:   "inst_" + strings.Repeat("b", 32),
		RefreshToken: "OAI-AAAAA-BBBBB-CCCCC-DDDDD-EEEEE",
		Edition:      "business",
		State:        StateActive,
	})
	if err == nil {
		t.Fatal("expected WriteRefreshState to refuse OAI- activation key")
	}

	// Valid server-scoped ort_ refresh token succeeds and leaves zero OAI- bytes on disk.
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	want := &RefreshState{
		InstanceID:   "inst_" + strings.Repeat("b", 32),
		RefreshToken: "ort_" + strings.Repeat("1", 64),
		RefreshAfter: now.Add(12 * time.Hour),
		Edition:      "engineer",
		State:        StateActive,
		ActivatedAt:  now,
	}
	if err := WriteRefreshState(dir, want); err != nil {
		t.Fatalf("WriteRefreshState: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, RefreshStateFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "OAI-") {
		t.Fatal("activation-refresh.json must never contain OAI-")
	}
	got, ok, err := ReadRefreshState(dir)
	if err != nil || !ok || got.InstanceID != want.InstanceID || got.RefreshToken != want.RefreshToken {
		t.Fatalf("ReadRefreshState mismatch: ok=%v err=%v got=%+v", ok, err, got)
	}

	// WriteEditionSwitchStatus must refuse if <dataDir>/public does not already exist!
	if err := WriteEditionSwitchStatus(dir, EditionSwitchStatus{Phase: SwitchPhaseChecking, UpdatedAt: now}); err == nil {
		t.Fatal("expected WriteEditionSwitchStatus to refuse when public/ does not exist")
	}
	if _, err := os.Stat(filepath.Join(dir, PublicSubdir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("WriteEditionSwitchStatus must NOT create public/: err=%v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, PublicSubdir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteEditionSwitchStatus(dir, EditionSwitchStatus{Phase: SwitchPhaseInstalling, Edition: "business", UpdatedAt: now, Message: "Installing"}); err != nil {
		t.Fatalf("WriteEditionSwitchStatus after mkdir: %v", err)
	}
	st := ReadEditionSwitchStatus(dir)
	if st == nil || st.Phase != SwitchPhaseInstalling || st.Edition != "business" {
		t.Fatalf("ReadEditionSwitchStatus mismatch: %+v", st)
	}
}
