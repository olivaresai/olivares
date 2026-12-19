// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package openidfed

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestAssuranceHasAnyAndMapAssuranceTable(t *testing.T) {
	cases := []struct {
		name     string
		declared []string
		wantIAL  string
		wantAAL  string
		wantFAL  string
		wantRaw  []string
		wantAny  bool
	}{
		{
			name:     "empty-input",
			declared: nil,
			wantAny:  false,
		},
		{
			name:     "whitespace-only",
			declared: []string{"", "   ", "\t"},
			wantAny:  false,
		},
		{
			name:     "highest-level-wins-per-family",
			declared: []string{"ial1", "IAL3", "ial-2", "aal_1", "AAL 2", "fal1", "FAL-3"},
			wantIAL:  "IAL3",
			wantAAL:  "AAL2",
			wantFAL:  "FAL3",
			wantAny:  true,
		},
		{
			name:     "multiple-levels-in-one-token",
			declared: []string{"urn:example:ial2:aal3:fal1"},
			wantIAL:  "IAL2",
			wantAAL:  "AAL3",
			wantFAL:  "FAL1",
			wantAny:  true,
		},
		{
			name:     "unmapped-raw-only",
			declared: []string{"https://refeds.org/assurance/profile/cappuccino", "urn:custom:level4"},
			wantRaw:  []string{"https://refeds.org/assurance/profile/cappuccino", "urn:custom:level4"},
			wantAny:  false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MapAssurance(tc.declared)
			if got.IAL != tc.wantIAL || got.AAL != tc.wantAAL || got.FAL != tc.wantFAL {
				t.Errorf("MapAssurance levels = (%q,%q,%q), want (%q,%q,%q)",
					got.IAL, got.AAL, got.FAL, tc.wantIAL, tc.wantAAL, tc.wantFAL)
			}
			if !reflect.DeepEqual(got.RawAssurance, tc.wantRaw) {
				t.Errorf("RawAssurance = %v, want %v", got.RawAssurance, tc.wantRaw)
			}
			if got.HasAny() != tc.wantAny {
				t.Errorf("HasAny() = %v, want %v", got.HasAny(), tc.wantAny)
			}
		})
	}
}

func TestEntityStatementFetchEndpointTable(t *testing.T) {
	cases := []struct {
		name string
		meta string
		want string
	}{
		{"empty-metadata", "", ""},
		{"invalid-json", "{bad", ""},
		{"missing-federation-entity", `{"openid_provider":{}}`, ""},
		{"valid-with-whitespace", `{"federation_entity":{"federation_fetch_endpoint":"  https://ta.example/fetch  "}}`, "https://ta.example/fetch"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := entityStatement{Metadata: []byte(tc.meta)}
			if got := st.fetchEndpoint(); got != tc.want {
				t.Errorf("fetchEndpoint() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPeekStatementErrors(t *testing.T) {
	badJSON := "hdr." + base64.RawURLEncoding.EncodeToString([]byte("{not-json")) + ".sig"
	cases := []struct {
		name    string
		in      string
		wantErr string
	}{
		{"not-three-parts", "only.two", "not a compact JWS"},
		{"bad-base64", "hdr.!!!.sig", "decode payload"},
		{"bad-json", badJSON, "decode payload claims"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := peekStatement(tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("peekStatement err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestLookupKeyTable(t *testing.T) {
	k1 := jose.JSONWebKey{KeyID: "k1"}
	k2 := jose.JSONWebKey{KeyID: "k2"}

	cases := []struct {
		name   string
		ks     *jose.JSONWebKeySet
		kid    string
		wantID string
		wantOK bool
	}{
		{"nil-set", nil, "k1", "", false},
		{"matching-kid", &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{k1, k2}}, "k2", "k2", true},
		{"missing-kid", &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{k1}}, "missing", "", false},
		{"empty-kid-single-key", &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{k1}}, "", "k1", true},
		{"empty-kid-multiple-keys", &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{k1, k2}}, "", "", false},
		{"empty-kid-empty-set", &jose.JSONWebKeySet{}, "", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := lookupKey(tc.ks, tc.kid)
			if tc.wantOK {
				if got == nil || got.KeyID != tc.wantID {
					t.Fatalf("lookupKey = %+v, want kid %q", got, tc.wantID)
				}
				return
			}
			if got != nil {
				t.Fatalf("lookupKey = %+v, want nil", got)
			}
		})
	}
}

func TestSplitListTable(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"commas-and-spaces", " https://a.example, https://b.example\thttps://c.example\n ", []string{"https://a.example", "https://b.example", "https://c.example"}},
		{"delimiters-only", " , \t\n ", nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := splitList(tc.in)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("splitList(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestResolverEdgeCases(t *testing.T) {
	t.Run("no-trust-anchors", func(t *testing.T) {
		r := NewResolver([]string{"", "  "}, mockFetcher{})
		if _, err := r.Resolve(context.Background(), leafID); err == nil || !strings.Contains(err.Error(), "no trust anchors") {
			t.Fatalf("expected no trust anchors error, got %v", err)
		}
	})

	t.Run("direct-trust-anchor", func(t *testing.T) {
		f, _, _, _ := buildFederation(t)
		r := NewResolver([]string{anchorID}, f)
		r.now = fixedClock
		chain, err := r.Resolve(context.Background(), anchorID)
		if err != nil {
			t.Fatalf("Resolve(anchor): %v", err)
		}
		if chain.TrustAnchor != anchorID || len(chain.Statements) != 1 {
			t.Fatalf("unexpected direct anchor chain: %+v", chain)
		}
	})

	t.Run("cycle-rejected", func(t *testing.T) {
		a := newEntity(t, "https://a.example", "a-k")
		b := newEntity(t, "https://b.example", "b-k")
		f := mockFetcher{
			configs: map[string]string{
				a.id: a.sign(t, config(a, []string{b.id}, "https://a.example/fetch")),
				b.id: b.sign(t, config(b, []string{a.id}, "https://b.example/fetch")),
			},
			statements: map[string]string{},
		}
		r := NewResolver([]string{anchorID}, f)
		r.now = fixedClock
		if _, err := r.Resolve(context.Background(), a.id); err == nil {
			t.Fatal("expected cycle to fail resolution")
		}
	})

	t.Run("max-depth-exceeded", func(t *testing.T) {
		f, _, _, _ := buildFederation(t)
		r := NewResolver([]string{anchorID}, f)
		r.now = fixedClock
		r.maxDepth = 1
		if _, err := r.Resolve(context.Background(), leafID); err == nil {
			t.Fatal("expected maxDepth=1 to reject 2-hop chain")
		}
	})

	t.Run("expired-statement-rejected", func(t *testing.T) {
		f, _, _, _ := buildFederation(t)
		r := NewResolver([]string{anchorID}, f)
		r.now = func() time.Time { return time.Unix(1790000000, 0).UTC() }
		if _, err := r.Resolve(context.Background(), leafID); err == nil || !strings.Contains(err.Error(), "expired") {
			t.Fatalf("expected expired error, got %v", err)
		}
	})

	t.Run("fallback-to-second-authority-hint", func(t *testing.T) {
		leaf := newEntity(t, leafID, "leaf-k")
		badIm := newEntity(t, "https://bad-im.example", "bad-k")
		ta := newEntity(t, anchorID, "ta-k")

		f := mockFetcher{configs: map[string]string{}, statements: map[string]string{}}
		f.configs[leafID] = leaf.sign(t, config(leaf, []string{badIm.id, anchorID}, ""))
		// badIm has no fetchEndpoint so it must be skipped in favor of anchorID.
		f.configs[badIm.id] = badIm.sign(t, config(badIm, []string{anchorID}, ""))
		f.configs[anchorID] = ta.sign(t, config(ta, nil, taFetch))
		f.statements[taFetch+"|"+anchorID+"|"+leafID] = ta.sign(t, subStatement(ta, leaf))

		r := NewResolver([]string{anchorID}, f)
		r.now = fixedClock
		chain, err := r.Resolve(context.Background(), leafID)
		if err != nil {
			t.Fatalf("expected fallback to second authority hint to succeed, got %v", err)
		}
		if chain.TrustAnchor != anchorID {
			t.Fatalf("TrustAnchor = %q, want %q", chain.TrustAnchor, anchorID)
		}
	})

	t.Run("mismatched-subordinate-subject-rejected", func(t *testing.T) {
		leaf := newEntity(t, leafID, "leaf-k")
		other := newEntity(t, "https://other.example", "other-k")
		ta := newEntity(t, anchorID, "ta-k")

		f := mockFetcher{configs: map[string]string{}, statements: map[string]string{}}
		f.configs[leafID] = leaf.sign(t, config(leaf, []string{anchorID}, ""))
		f.configs[anchorID] = ta.sign(t, config(ta, nil, taFetch))
		f.statements[taFetch+"|"+anchorID+"|"+leafID] = ta.sign(t, subStatement(ta, other))

		r := NewResolver([]string{anchorID}, f)
		r.now = fixedClock
		if _, err := r.Resolve(context.Background(), leafID); err == nil {
			t.Fatal("expected mismatched subordinate subject to fail resolution")
		}
	})
}

type failingSink struct{ err error }

func (f failingSink) Emit(_ context.Context, _ model.Observation) error { return f.err }

func TestSourceDescriptorCloseAndGatherPaths(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 2 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// No-op when entities or trust_anchors is empty.
	sink := &capture{}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"entities": leafID}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather(no anchors): %v", err)
	}
	if len(sink.obs) != 0 {
		t.Fatalf("expected 0 observations with no trust anchors, got %d", len(sink.obs))
	}

	// Emits unresolved finding when entity cannot reach trust anchor.
	s.doer = doerStub{fetcher: mockFetcher{configs: map[string]string{}, statements: map[string]string{}}}
	s.now = fixedClock
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"entities": leafID, "trust_anchors": anchorID,
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather(unresolved): %v", err)
	}
	fs := sink.findings()
	if len(fs) != 1 || fs[0].Kind != "openid_federation_unresolved" || fs[0].Severity != model.SeverityMedium {
		t.Fatalf("expected unresolved Medium finding, got %+v", fs)
	}

	// Propagates sink Emit errors.
	wantErr := errors.New("sink unavailable")
	if err := s.Gather(context.Background(), failingSink{err: wantErr}); !errors.Is(err, wantErr) {
		t.Fatalf("Gather error = %v, want %v", err, wantErr)
	}
}
