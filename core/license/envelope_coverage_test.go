// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package license

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEditionCoversMatrixCoverage(t *testing.T) {
	editions := []string{EditionCommunity, EditionEngineer, EditionBusiness, EditionEnterprise}
	for i, have := range editions {
		for j, want := range editions {
			expected := i >= j
			if got := EditionCovers(have, want); got != expected {
				t.Errorf("EditionCovers(%q, %q) = %v, want %v", have, want, got, expected)
			}
		}
	}

	// Unknown have behaves as Community; unknown want is covered by nothing.
	if !EditionCovers("unknown", EditionCommunity) {
		t.Error("unknown have must cover community")
	}
	if EditionCovers("unknown", EditionEngineer) {
		t.Error("unknown have must not cover engineer")
	}
	if EditionCovers(EditionEnterprise, "unknown") {
		t.Error("enterprise must not cover unknown want")
	}
	if EditionCovers("", "") {
		t.Error("empty have/want must return false")
	}
}

func TestVerifiedAccessorsAndEditionCoverage(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	issued := now.Add(-24 * time.Hour)
	paidThrough := now.Add(30 * 24 * time.Hour)
	graceEnds := paidThrough.Add(72 * time.Hour)
	leaseUntil := now.Add(48 * time.Hour)

	t.Run("flat container accessors and editions", func(t *testing.T) {
		v := Verified{
			Container: ContainerFlat,
			Claims: Claims{
				Licensee:    "Acme Corp",
				Serial:      "flat-001",
				Plan:        "  Enterprise ",
				SupportTier: "enterprise",
				Profile:     "airgapped",
				Features:    []string{"sso", "audit"},
				MaxUsers:    0,
				IssuedAt:    issued,
				ExpiresAt:   paidThrough,
				GraceUntil:  graceEnds,
			},
		}
		if v.IsCredentialV3() {
			t.Fatal("expected flat container")
		}
		if v.Licensee() != "Acme Corp" || v.Serial() != "flat-001" || v.Plan() != "  Enterprise " {
			t.Errorf("identity fields mismatch: %q %q %q", v.Licensee(), v.Serial(), v.Plan())
		}
		if v.SupportTier() != "enterprise" || v.SupportProfile() != "" || v.Profile() != "airgapped" {
			t.Errorf("support/profile mismatch: tier=%q profile=%q env=%q", v.SupportTier(), v.SupportProfile(), v.Profile())
		}
		if v.MaxUsers() != 0 || len(v.Features()) != 2 || v.Grants() != nil {
			t.Errorf("maxUsers/features/grants mismatch: %d %v %v", v.MaxUsers(), v.Features(), v.Grants())
		}
		if !v.IssuedAt().Equal(issued) || !v.Term().Equal(paidThrough) || !v.RightEnds().Equal(graceEnds) {
			t.Errorf("times mismatch: issued=%v term=%v rightEnds=%v", v.IssuedAt(), v.Term(), v.RightEnds())
		}
		if v.Edition(StatusValid) != EditionEnterprise || v.NamedEdition() != EditionEnterprise {
			t.Errorf("enterprise plan edition = %q / %q", v.Edition(StatusValid), v.NamedEdition())
		}
		if v.Edition(StatusExpired) != EditionCommunity || v.Edition(StatusRevoked) != EditionCommunity {
			t.Errorf("non-live flat edition must be community")
		}
		if v.Status(now) != StatusValid || v.Status(paidThrough.Add(time.Hour)) != StatusGrace {
			t.Errorf("flat status unexpected")
		}
		rev := Revocation{Serials: []string{"flat-001"}}
		if !v.RevokedBy(rev) || v.StatusWithRevocation(now, rev) != StatusRevoked {
			t.Errorf("flat revocation unexpected")
		}

		// Non-enterprise flat plan defaults to Business when live.
		vBiz := Verified{Container: ContainerFlat, Claims: Claims{Plan: "commercial"}}
		if vBiz.Edition(StatusGrace) != EditionBusiness || !vBiz.RightEnds().IsZero() {
			t.Errorf("flat business edition=%q rightEnds=%v", vBiz.Edition(StatusGrace), vBiz.RightEnds())
		}
	})

	t.Run("v3 container accessors editions and term boundaries", func(t *testing.T) {
		v := Verified{
			Container: ContainerCredentialV3,
			Credential: Credential{
				Schema:         CredentialSchemaV3,
				Serial:         "v3-001",
				IssuedAt:       issued,
				NotBefore:      issued,
				Licensee:       "Beta Ltd",
				SupportProfile: "business",
				MaxUsers:       0,
				Grants: []Grant{
					{
						GrantID:     "g-base",
						ProductID:   "self_hosted.engineer",
						Kind:        GrantKindBase,
						PaidThrough: paidThrough,
						ExpiresAt:   paidThrough,
						Phase:       PhaseRefundWindow,
						LeaseUntil:  leaseUntil,
					},
					{
						GrantID:     "g-addon",
						ProductID:   "addon.siem",
						Kind:        GrantKindAddon,
						PaidThrough: paidThrough,
						ExpiresAt:   paidThrough,
						Phase:       PhaseTerm,
					},
				},
			},
		}
		if !v.IsCredentialV3() {
			t.Fatal("expected v3 container")
		}
		if v.Licensee() != "Beta Ltd" || v.Serial() != "v3-001" || v.Plan() != "" {
			t.Errorf("v3 identity mismatch: %q %q %q", v.Licensee(), v.Serial(), v.Plan())
		}
		if v.SupportTier() != "" || v.SupportProfile() != "business" || v.Profile() != "" {
			t.Errorf("v3 support/profile mismatch: tier=%q profile=%q env=%q", v.SupportTier(), v.SupportProfile(), v.Profile())
		}
		if v.MaxUsers() != 0 || v.Features() != nil || len(v.Grants()) != 2 {
			t.Errorf("v3 maxUsers/features/grants mismatch")
		}
		if !v.IssuedAt().Equal(issued) || !v.Term().Equal(leaseUntil) || !v.RightEnds().Equal(leaseUntil) {
			t.Errorf("v3 provisional times mismatch: term=%v rightEnds=%v want=%v", v.Term(), v.RightEnds(), leaseUntil)
		}
		if v.Edition(StatusValid) != EditionEngineer || v.NamedEdition() != EditionEngineer {
			t.Errorf("v3 engineer edition = %q / %q", v.Edition(StatusValid), v.NamedEdition())
		}
		if v.Edition(StatusExpired) != EditionCommunity {
			t.Errorf("expired v3 edition = %q, want community", v.Edition(StatusExpired))
		}
		if v.Status(now) != StatusValid {
			t.Errorf("v3 status = %q, want valid", v.Status(now))
		}
		rev := Revocation{Serials: []string{"v3-001"}}
		if !v.RevokedBy(rev) || v.StatusWithRevocation(now, rev) != StatusRevoked {
			t.Errorf("v3 revocation unexpected")
		}

		// Renewal grace: Term returns PaidThrough while RightEnds returns GraceEndsAt.
		vGrace := v
		vGrace.Credential.Grants = []Grant{{
			GrantID:     "g-base",
			ProductID:   "self_hosted.business",
			Kind:        GrantKindBase,
			PaidThrough: paidThrough,
			Phase:       PhaseRenewalGrace,
			GraceReason: GraceReasonRenewalFailure,
			GraceEndsAt: graceEnds,
		}}
		if !vGrace.Term().Equal(paidThrough) || !vGrace.RightEnds().Equal(graceEnds) {
			t.Errorf("v3 renewal grace: term=%v rightEnds=%v", vGrace.Term(), vGrace.RightEnds())
		}
		if vGrace.Edition(StatusGrace) != EditionBusiness {
			t.Errorf("v3 business edition = %q", vGrace.Edition(StatusGrace))
		}

		// Unknown product id returns "" (inert); zero container returns community.
		vUnknown := Verified{
			Container:  ContainerCredentialV3,
			Credential: Credential{Grants: []Grant{{Kind: GrantKindBase, ProductID: "self_hosted.future"}}},
		}
		if got := vUnknown.Edition(StatusValid); got != "" {
			t.Errorf("unknown product edition = %q, want empty", got)
		}
		if got := (Verified{}).Edition(StatusValid); got != EditionCommunity {
			t.Errorf("zero verified edition = %q, want community", got)
		}
		vNoBase := Verified{Container: ContainerCredentialV3}
		if !vNoBase.Term().IsZero() || !vNoBase.RightEnds().IsZero() {
			t.Errorf("v3 without base grant must have zero Term and RightEnds")
		}
	})
}

func TestLegacySeamClaimsCoverage(t *testing.T) {
	issued := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	paidThrough := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	graceEnds := paidThrough.Add(72 * time.Hour)

	if _, ok := (Verified{}).LegacySeamClaims(); ok {
		t.Error("zero Verified must return ok=false")
	}
	if _, ok := (Verified{Container: ContainerCredentialV3}).LegacySeamClaims(); ok {
		t.Error("v3 without base grant must return ok=false")
	}

	flat := Verified{
		Container: ContainerFlat,
		Claims:    Claims{Licensee: "FlatCo", Serial: "f-1", Plan: "enterprise", ExpiresAt: paidThrough},
	}
	if c, ok := flat.LegacySeamClaims(); !ok || c.Licensee != "FlatCo" || c.Plan != "enterprise" {
		t.Fatalf("flat LegacySeamClaims = (%+v, %v)", c, ok)
	}

	v3Grace := Verified{
		Container: ContainerCredentialV3,
		Credential: Credential{
			Licensee: "GraceCo",
			Serial:   "v3-g1",
			IssuedAt: issued,
			Grants: []Grant{{
				Kind:        GrantKindBase,
				PaidThrough: paidThrough,
				Phase:       PhaseRenewalGrace,
				GraceReason: GraceReasonRenewalFailure,
				GraceEndsAt: graceEnds,
			}},
		},
	}
	c, ok := v3Grace.LegacySeamClaims()
	if !ok || c.Licensee != "GraceCo" || c.Serial != "v3-g1" || !c.ExpiresAt.Equal(paidThrough) || !c.GraceUntil.Equal(graceEnds) || c.Plan != "" {
		t.Fatalf("v3 renewal_failure LegacySeamClaims = (%+v, %v)", c, ok)
	}

	v3Pending := v3Grace
	v3Pending.Credential.Grants = []Grant{{
		Kind:        GrantKindBase,
		PaidThrough: paidThrough,
		Phase:       PhaseRenewalGrace,
		GraceReason: GraceReasonRenewalPending,
		GraceEndsAt: graceEnds,
	}}
	c2, ok := v3Pending.LegacySeamClaims()
	if !ok || !c2.ExpiresAt.Equal(graceEnds) || !c2.GraceUntil.IsZero() {
		t.Fatalf("v3 renewal_pending LegacySeamClaims = (%+v, %v)", c2, ok)
	}
}

func TestContainerOfAndVerifyEnvelopeAttacksCoverage(t *testing.T) {
	cases := []struct {
		name     string
		payload  string
		wantKind Container
		wantErr  error
		noSchema bool
	}{
		{
			name:     "flat object without schema",
			payload:  `{"licensee":"Acme","issued_at":"2026-01-01T00:00:00Z"}`,
			wantKind: ContainerFlat,
			noSchema: true,
		},
		{
			name:     "nested schema key ignored at top level",
			payload:  `{"licensee":{"schema":"olivares.commercial.credential.v3"},"grants":[{"schema":"other"}]}`,
			wantKind: ContainerFlat,
			noSchema: true,
		},
		{
			name:     "valid v3 schema",
			payload:  `{"schema":"olivares.commercial.credential.v3","serial":"s1"}`,
			wantKind: ContainerCredentialV3,
		},
		{
			name:     "truncated payload after v3 schema stays v3",
			payload:  `{"schema":"olivares.commercial.credential.v3","grants":[{"id":`,
			wantKind: ContainerCredentialV3,
		},
		{
			name:    "empty string schema refused as unknown container",
			payload: `{"schema":"","licensee":"Acme"}`,
			wantErr: ErrUnknownContainer,
		},
		{
			name:    "future v4 schema refused as unknown container",
			payload: `{"schema":"olivares.commercial.credential.v4"}`,
			wantErr: ErrUnknownContainer,
		},
		{
			name:    "duplicate schema key refused as malformed",
			payload: `{"schema":"olivares.commercial.credential.v3","schema":"olivares.commercial.credential.v3"}`,
			wantErr: ErrMalformed,
		},
		{
			name:    "array schema refused as malformed",
			payload: `{"schema":["olivares.commercial.credential.v3"]}`,
			wantErr: ErrMalformed,
		},
		{
			name:    "object schema refused as malformed",
			payload: `{"schema":{"v":3}}`,
			wantErr: ErrMalformed,
		},
		{
			name:    "numeric schema refused as malformed",
			payload: `{"schema":3}`,
			wantErr: ErrMalformed,
		},
		{
			name:    "null schema refused as malformed",
			payload: `{"schema":null}`,
			wantErr: ErrMalformed,
		},
		{
			name:    "non-object JSON array refused",
			payload: `["not","an","object"]`,
			wantErr: ErrMalformed,
		},
		{
			name:    "empty payload refused",
			payload: ``,
			wantErr: ErrMalformed,
		},
		{
			name:    "truncated payload without schema refused",
			payload: `{"licensee":"Acme"`,
			wantErr: ErrMalformed,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := containerOf([]byte(tc.payload))
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("containerOf(%s) err = %v, want %v", tc.payload, err, tc.wantErr)
				}
			} else {
				if err != nil || got != tc.wantKind {
					t.Errorf("containerOf(%s) = (%q, %v), want (%q, nil)", tc.payload, got, err, tc.wantKind)
				}
			}
			if gotNoSchema := declaresNoSchema([]byte(tc.payload)); gotNoSchema != tc.noSchema {
				t.Errorf("declaresNoSchema(%s) = %v, want %v", tc.payload, gotNoSchema, tc.noSchema)
			}
		})
	}

	// VerifyEnvelope checks key size before touching the blob.
	if _, err := VerifyEnvelope("a.b", ed25519.PublicKey("short")); err == nil || !strings.Contains(err.Error(), "bad public key size") {
		t.Errorf("VerifyEnvelope with short key = %v, want bad public key size", err)
	}

	// Signed unknown container returns ErrUnknownContainer after signature verification.
	pub, priv := keyFromSeed(0x42)
	v4Blob := signPayload(priv, []byte(`{"schema":"olivares.commercial.credential.v4"}`))
	if _, err := VerifyEnvelope(v4Blob, pub); !errors.Is(err, ErrUnknownContainer) {
		t.Errorf("VerifyEnvelope(v4) = %v, want ErrUnknownContainer", err)
	}
}

type covLogEntry struct {
	level slog.Level
	msg   string
}

type covLogHandler struct {
	mu      sync.Mutex
	entries []covLogEntry
}

func (h *covLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *covLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.entries = append(h.entries, covLogEntry{level: r.Level, msg: r.Message})
	h.mu.Unlock()
	return nil
}
func (h *covLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *covLogHandler) WithGroup(string) slog.Handler      { return h }

func TestLapseLogStateTransitionsCoverage(t *testing.T) {
	t.Run("held to refused to held logs transitions once each", func(t *testing.T) {
		h := &covLogHandler{}
		log := slog.New(h)
		var ll LapseLog
		lapseErr := errors.New("expired")

		if !ll.Note(log, "pump", nil) {
			t.Fatal("first Note(nil) must report first=true")
		}
		if ll.Note(log, "pump", nil) {
			t.Fatal("second Note(nil) must report first=false")
		}
		if len(h.entries) != 0 {
			t.Fatalf("expected 0 logs while held, got %+v", h.entries)
		}

		if ll.Note(log, "pump", lapseErr) {
			t.Fatal("refusal after held must report first=false")
		}
		if ll.Note(log, "pump", lapseErr) {
			t.Fatal("repeated refusal must report first=false")
		}
		if len(h.entries) != 1 || h.entries[0].level != slog.LevelWarn {
			t.Fatalf("expected exactly 1 Warn log on lapse, got %+v", h.entries)
		}

		if ll.Note(log, "pump", nil) {
			t.Fatal("resume must report first=false")
		}
		if ll.Note(log, "pump", nil) {
			t.Fatal("steady held after resume must report first=false")
		}
		if len(h.entries) != 2 || h.entries[1].level != slog.LevelInfo {
			t.Fatalf("expected 1 Info log on resume, got %+v", h.entries)
		}
	})

	t.Run("refused at boot logs nothing until held then refused", func(t *testing.T) {
		h := &covLogHandler{}
		log := slog.New(h)
		var ll LapseLog
		lapseErr := errors.New("no license")

		if !ll.Note(log, "forwarder", lapseErr) {
			t.Fatal("first Note(err) at boot must report first=true")
		}
		if ll.Note(log, "forwarder", lapseErr) {
			t.Fatal("second Note(err) at boot must report first=false")
		}
		if ll.Note(log, "forwarder", nil) {
			t.Fatal("first held after refused-at-boot must report first=false")
		}
		if len(h.entries) != 0 {
			t.Fatalf("refused-at-boot then held must log nothing, got %+v", h.entries)
		}

		// Now that it has held once, a subsequent refusal logs Warn.
		if ll.Note(log, "forwarder", lapseErr) {
			t.Fatal("subsequent refusal must report first=false")
		}
		if len(h.entries) != 1 || h.entries[0].level != slog.LevelWarn {
			t.Fatalf("expected 1 Warn after held->refused, got %+v", h.entries)
		}
	})

	t.Run("nil logger and concurrent calls are safe", func(t *testing.T) {
		var ll LapseLog
		if !ll.Note(nil, "delivery", nil) {
			t.Fatal("first Note with nil logger must report first=true")
		}
		h := &covLogHandler{}
		log := slog.New(h)
		var wg sync.WaitGroup
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 20 {
					ll.Note(log, "delivery", errors.New("expired"))
					ll.Note(log, "delivery", nil)
				}
			}()
		}
		wg.Wait()
	})
}

func TestTrustDocumentHelpersCoverage(t *testing.T) {
	stateCases := []struct {
		in      string
		want    KeyState
		wantErr bool
	}{
		{"current", KeyStateCurrent, false},
		{"verify_only", KeyStateVerifyOnly, false},
		{"revoked", KeyStateRevoked, false},
		{" current ", "", true},
		{"active", "", true},
		{"", "", true},
	}
	for _, tc := range stateCases {
		got, err := ParseKeyState(tc.in)
		if tc.wantErr {
			if !errors.Is(err, ErrKeyringInvalid) {
				t.Errorf("ParseKeyState(%q) err = %v, want ErrKeyringInvalid", tc.in, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ParseKeyState(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}

	if got := (TrustDocumentKey{PublicKey: []byte("short")}).KID(); got != "" {
		t.Errorf("malformed TrustDocumentKey.KID() = %q, want empty", got)
	}
	if _, err := (TrustDocument{Keys: []TrustDocumentKey{{PublicKey: []byte("short"), State: KeyStateCurrent}}}).Apply(nil); !errors.Is(err, ErrKeyringInvalid) {
		t.Errorf("Apply with bad doc key err = %v, want ErrKeyringInvalid", err)
	}
	if _, err := (TrustDocument{}).Apply([]TrustedKey{{PublicKey: []byte("short"), State: KeyStateCurrent}}); !errors.Is(err, ErrKeyringInvalid) {
		t.Errorf("Apply with bad base key err = %v, want ErrKeyringInvalid", err)
	}

	// VerifyUntil round-trips through EncodeTrustDocument and DecodeTrustDocument.
	pub, _ := keyFromSeed(0x77)
	retired := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	until := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	doc := TrustDocument{
		MinKeyEpoch: 2,
		Keys: []TrustDocumentKey{{
			PublicKey:   pub,
			State:       KeyStateVerifyOnly,
			Epoch:       2,
			RetiredAt:   retired,
			VerifyUntil: until,
		}},
	}
	enc, err := EncodeTrustDocument(doc)
	if err != nil {
		t.Fatalf("EncodeTrustDocument: %v", err)
	}
	dec, err := DecodeTrustDocument(enc)
	if err != nil {
		t.Fatalf("DecodeTrustDocument: %v", err)
	}
	if len(dec.Keys) != 1 || !dec.Keys[0].RetiredAt.Equal(retired) || !dec.Keys[0].VerifyUntil.Equal(until) {
		t.Fatalf("decoded verify_until mismatch: %+v", dec.Keys)
	}

	// Invalid VerifyUntil RFC3339 format is refused on decode.
	badDoc := `{"schema":"olivares.license.trust.v1","keys":[{"kid":"` + mustKID(t, pub) + `","public_key":"` +
		base64.StdEncoding.EncodeToString(pub) + `","state":"verify_only","retired_at":"2026-09-01T00:00:00Z","verify_until":"not-a-time"}]}`
	if _, err := DecodeTrustDocument([]byte(badDoc)); !errors.Is(err, ErrKeyringInvalid) {
		t.Errorf("bad verify_until err = %v, want ErrKeyringInvalid", err)
	}
}
