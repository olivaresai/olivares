// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package identitysource

import (
	"errors"
	"strings"
	"testing"
)

func TestFindCapabilityCoverage(t *testing.T) {
	caps := []ActuatorCapability{
		{Op: OpDisable, TargetKind: "api_key", Detail: "disables api key"},
		{Op: OpDisable, TargetKind: "", Detail: "disables any identity"},
		{Op: OpRotate, TargetKind: "approle", Detail: "rotates secret id", RequiresTargetRef: true},
		{Op: OpRetire, TargetKind: "approle", Detail: "destroys old accessors"},
		{Op: OpRestore, TargetKind: "", Detail: "restores disabled identity"},
	}

	tests := []struct {
		name       string
		caps       []ActuatorCapability
		op         LifecycleOp
		kind       string
		wantOK     bool
		wantDetail string
		wantReqRef bool
	}{
		{
			name:       "exact op and target kind match",
			caps:       caps,
			op:         OpDisable,
			kind:       "api_key",
			wantOK:     true,
			wantDetail: "disables api key",
		},
		{
			name:       "wildcard empty target kind fallback",
			caps:       caps,
			op:         OpDisable,
			kind:       "service_account",
			wantOK:     true,
			wantDetail: "disables any identity",
		},
		{
			name:       "rotate requires target ref",
			caps:       caps,
			op:         OpRotate,
			kind:       "approle",
			wantOK:     true,
			wantDetail: "rotates secret id",
			wantReqRef: true,
		},
		{
			name:   "op present but kind does not match",
			caps:   caps,
			op:     OpRotate,
			kind:   "api_key",
			wantOK: false,
		},
		{
			name:   "op absent from capability slice",
			caps:   caps,
			op:     OpFinalize,
			kind:   "api_key",
			wantOK: false,
		},
		{
			name:   "nil capability slice",
			caps:   nil,
			op:     OpDisable,
			kind:   "api_key",
			wantOK: false,
		},
		{
			name:       "wildcard matches empty kind",
			caps:       caps,
			op:         OpRestore,
			kind:       "",
			wantOK:     true,
			wantDetail: "restores disabled identity",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FindCapability(tc.caps, tc.op, tc.kind)
			if ok != tc.wantOK {
				t.Fatalf("FindCapability(%q, %q) ok = %v, want %v", tc.op, tc.kind, ok, tc.wantOK)
			}
			if !tc.wantOK {
				return
			}
			if got.Detail != tc.wantDetail {
				t.Errorf("Detail = %q, want %q", got.Detail, tc.wantDetail)
			}
			if got.RequiresTargetRef != tc.wantReqRef {
				t.Errorf("RequiresTargetRef = %v, want %v", got.RequiresTargetRef, tc.wantReqRef)
			}
		})
	}
}

func TestRejectEchoedSecretBoundaryCoverage(t *testing.T) {
	tests := []struct {
		name    string
		secret  string
		sent    []string
		wantErr bool
	}{
		{
			name:    "no sent credentials passes",
			secret:  "fresh-secret-value",
			sent:    nil,
			wantErr: false,
		},
		{
			name:    "7-char needle substring is below floor and passes",
			secret:  "prefix-" + "1234567-suffix",
			sent:    []string{"1234567"},
			wantErr: false,
		},
		{
			name:    "7-char exact match refuses",
			secret:  "1234567",
			sent:    []string{"1234567"},
			wantErr: true,
		},
		{
			name:    "8-char needle substring meets floor and refuses",
			secret:  "prefix-" + "12345678-suffix",
			sent:    []string{"12345678"},
			wantErr: true,
		},
		{
			name:    "only empty sent credentials passes",
			secret:  "any-secret",
			sent:    []string{"", ""},
			wantErr: false,
		},
		{
			name:    "match on second credential after empty first refuses",
			secret:  "wrap-" + "abcdefgh-wrap",
			sent:    []string{"", "abcdefgh"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := RejectEchoedSecret(tc.secret, tc.sent...)
			if tc.wantErr {
				if !errors.Is(err, ErrCredentialEcho) {
					t.Fatalf("err = %v, want ErrCredentialEcho", err)
				}
				for _, cred := range tc.sent {
					if cred != "" && strings.Contains(err.Error(), cred) {
						t.Fatalf("error leaked credential %q: %v", cred, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestScrubCredentialsEdgeCasesCoverage(t *testing.T) {
	tests := []struct {
		name        string
		excerpt     string
		sent        []string
		wantText    string
		wantRemoved bool
	}{
		{
			name:        "empty excerpt unchanged",
			excerpt:     "",
			sent:        []string{"secret-token"},
			wantText:    "",
			wantRemoved: false,
		},
		{
			name:        "no credentials unchanged",
			excerpt:     "upstream error 502",
			sent:        nil,
			wantText:    "upstream error 502",
			wantRemoved: false,
		},
		{
			name:        "duplicate credentials scrubbed once cleanly",
			excerpt:     "bad token=tok12345",
			sent:        []string{"tok12345", "tok12345"},
			wantText:    "bad token=" + removedCredentialMarker,
			wantRemoved: true,
		},
		{
			name:        "single char credential scrubbed",
			excerpt:     "err: x",
			sent:        []string{"x"},
			wantText:    "err: " + removedCredentialMarker,
			wantRemoved: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, removed := ScrubCredentials(tc.excerpt, tc.sent...)
			if removed != tc.wantRemoved {
				t.Errorf("removed = %v, want %v", removed, tc.wantRemoved)
			}
			if got != tc.wantText {
				t.Errorf("scrubbed = %q, want %q", got, tc.wantText)
			}
		})
	}
}

func TestGraphFindIdentityAndConstantsCoverage(t *testing.T) {
	var empty Graph
	if _, ok := empty.FindIdentity("any"); ok {
		t.Fatal("empty graph should not find identity")
	}

	g := Graph{
		Source: SourceOkta,
		Identities: []Identity{
			{Ref: "dup", Type: PrincipalHuman, DisplayName: "first"},
			{Ref: "dup", Type: PrincipalNHI, DisplayName: "second"},
		},
	}
	got, ok := g.FindIdentity("dup")
	if !ok || got.DisplayName != "first" || got.Type != PrincipalHuman {
		t.Fatalf("FindIdentity(dup) = (%+v, %v), want first human entry", got, ok)
	}

	for _, op := range []LifecycleOp{OpDisable, OpRestore, OpFinalize, OpRotate, OpRetire} {
		if op == "" {
			t.Fatal("empty LifecycleOp constant")
		}
	}
	for _, ck := range []CollectionKind{KindGroup, KindRole, KindPolicy} {
		if ck == "" {
			t.Fatal("empty CollectionKind constant")
		}
	}
	for _, mk := range []MemberKind{MemberIdentity, MemberCollection} {
		if mk == "" {
			t.Fatal("empty MemberKind constant")
		}
	}
	if ErrUnsupportedOperation == nil || ErrTargetRefRequired == nil || ErrCredentialEcho == nil {
		t.Fatal("sentinel lifecycle errors must be non-nil")
	}
}
