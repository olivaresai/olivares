// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package identitysource

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestScrubCredentialsP30(t *testing.T) {
	cases := []struct {
		name        string
		excerpt     string
		creds       []string
		wantText    string
		wantRemoved bool
	}{
		{
			name:        "empty excerpt and no credentials",
			excerpt:     "",
			creds:       nil,
			wantText:    "",
			wantRemoved: false,
		},
		{
			name:        "empty credential ignored",
			excerpt:     "upstream error: unauthorized",
			creds:       []string{""},
			wantText:    "upstream error: unauthorized",
			wantRemoved: false,
		},
		{
			name:        "clean excerpt unchanged",
			excerpt:     "HTTP 403 forbidden: insufficient scope",
			creds:       []string{"super-secret-token-12345"},
			wantText:    "HTTP 403 forbidden: insufficient scope",
			wantRemoved: false,
		},
		{
			name:        "short credential scrubbed completely",
			excerpt:     "invalid token root rejected by vault",
			creds:       []string{"root"},
			wantText:    "invalid token " + removedCredentialMarker + " rejected by vault",
			wantRemoved: true,
		},
		{
			name:        "multiple occurrences of same credential scrubbed",
			excerpt:     "tok=abc12345678 retry tok=abc12345678",
			creds:       []string{"abc12345678"},
			wantText:    "tok=" + removedCredentialMarker + " retry tok=" + removedCredentialMarker,
			wantRemoved: true,
		},
		{
			name:        "multiple distinct credentials scrubbed",
			excerpt:     "user=svc-key-9999 pass=pass-val-8888",
			creds:       []string{"", "svc-key-9999", "pass-val-8888"},
			wantText:    "user=" + removedCredentialMarker + " pass=" + removedCredentialMarker,
			wantRemoved: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, removed := ScrubCredentials(tc.excerpt, tc.creds...)
			if removed != tc.wantRemoved {
				t.Fatalf("ScrubCredentials removed = %v, want %v", removed, tc.wantRemoved)
			}
			if got != tc.wantText {
				t.Fatalf("ScrubCredentials text = %q, want %q", got, tc.wantText)
			}
			for _, cred := range tc.creds {
				if cred != "" && strings.Contains(got, cred) {
					t.Errorf("scrubbed excerpt still contains credential %q: %q", cred, got)
				}
			}
		})
	}
}

func TestRejectEchoedSecretP30(t *testing.T) {
	cases := []struct {
		name    string
		secret  string
		creds   []string
		wantErr bool
	}{
		{
			name:    "empty secret allowed",
			secret:  "",
			creds:   []string{"root", "long-credential-value"},
			wantErr: false,
		},
		{
			name:    "empty credential skipped",
			secret:  "freshly-" + "minted-secret",
			creds:   []string{""},
			wantErr: false,
		},
		{
			name:    "independent secret allowed",
			secret:  "newly-" + "rotated-secret-value-xyz",
			creds:   []string{"operator-auth-token-abc"},
			wantErr: false,
		},
		{
			name:    "short credential exact match rejected",
			secret:  "root",
			creds:   []string{"root"},
			wantErr: true,
		},
		{
			name:    "short credential substring allowed below floor",
			secret:  "prefix-root-suffix",
			creds:   []string{"root"},
			wantErr: false,
		},
		{
			name:    "seven-char credential substring allowed below floor",
			secret:  "minted-" + "1234567-extra",
			creds:   []string{"1234567"},
			wantErr: false,
		},
		{
			name:    "eight-char credential exact match rejected",
			secret:  "12345678",
			creds:   []string{"12345678"},
			wantErr: true,
		},
		{
			name:    "eight-char credential substring rejected",
			secret:  "prefix-" + "12345678-suffix",
			creds:   []string{"12345678"},
			wantErr: true,
		},
		{
			name:    "second credential in list triggers rejection",
			secret:  "wrapped-" + "operator-secret-token-end",
			creds:   []string{"unrelated-cred-1", "operator-secret-token"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := RejectEchoedSecret(tc.secret, tc.creds...)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("RejectEchoedSecret(%q) = nil, want ErrCredentialEcho", tc.secret)
				}
				if !errors.Is(err, ErrCredentialEcho) {
					t.Fatalf("error %v does not wrap ErrCredentialEcho", err)
				}
				if strings.Contains(err.Error(), tc.secret) {
					t.Errorf("error string leaked secret material: %q", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("RejectEchoedSecret(%q) = %v, want nil", tc.secret, err)
			}
		})
	}
}

func TestPrincipalTypeValidP30(t *testing.T) {
	cases := []struct {
		pt   PrincipalType
		want bool
	}{
		{PrincipalUnknown, true},
		{PrincipalHuman, true},
		{PrincipalNHI, true},
		{"", false},
		{"HUMAN", false},
		{"service_account", false},
	}

	for _, tc := range cases {
		if got := tc.pt.Valid(); got != tc.want {
			t.Errorf("PrincipalType(%q).Valid() = %v, want %v", tc.pt, got, tc.want)
		}
	}
}

func TestGraphFindIdentityP30(t *testing.T) {
	captured := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	g := Graph{
		Source:     SourceVault,
		CapturedAt: captured,
		Identities: []Identity{
			{
				Ref:         "entity-1",
				Type:        PrincipalHuman,
				Kind:        "user",
				DisplayName: "Alice",
				Source:      SourceVault,
				Attributes:  map[string]string{"email": "alice@example.com"},
			},
			{
				Ref:         "entity-2",
				Type:        PrincipalNHI,
				Kind:        KindAgentIdentity,
				DisplayName: "Build Agent",
				Source:      SourceVault,
				Disabled:    true,
			},
		},
		Collections: []Collection{
			{Ref: "pol-admin", Kind: KindPolicy, DisplayName: "Admin Policy", Source: SourceVault},
		},
		Memberships: []Membership{
			{MemberRef: "entity-2", MemberKind: MemberIdentity, CollectionRef: "pol-admin", Source: SourceVault},
		},
	}

	id, ok := g.FindIdentity("entity-2")
	if !ok {
		t.Fatal("FindIdentity(entity-2) = false, want true")
	}
	if id.DisplayName != "Build Agent" || id.Type != PrincipalNHI || !id.Disabled {
		t.Errorf("unexpected identity returned: %+v", id)
	}

	if _, ok := g.FindIdentity("missing"); ok {
		t.Error("FindIdentity(missing) = true, want false")
	}

	var empty Graph
	if _, ok := empty.FindIdentity("entity-1"); ok {
		t.Error("empty.FindIdentity(entity-1) = true, want false")
	}
}
