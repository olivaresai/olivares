// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package edugain

import (
	"context"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestFederatedSubjectRefCoverage(t *testing.T) {
	tests := []struct {
		name string
		subj FederatedSubject
		want string
	}{
		{
			name: "subject_id_preferred",
			subj: FederatedSubject{SubjectID: " sid@uni ", PrincipalName: "eppn@uni", PairwiseID: "pw@uni"},
			want: "sid@uni",
		},
		{
			name: "eppn_fallback",
			subj: FederatedSubject{SubjectID: "  ", PrincipalName: " eppn@uni ", PairwiseID: "pw@uni"},
			want: "eppn@uni",
		},
		{
			name: "pairwise_id_fallback",
			subj: FederatedSubject{PairwiseID: " pw@uni "},
			want: "pw@uni",
		},
		{
			name: "all_empty",
			subj: FederatedSubject{SubjectID: " ", PrincipalName: "\t"},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.subj.Ref(); got != tc.want {
				t.Errorf("Ref() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMapEduPersonCoverage(t *testing.T) {
	attrs := map[string][]string{
		attrPairwiseID:        {"  pw-123@uni.example  "},
		attrDisplayName:       {"  Dr. Ada Lovelace  "},
		attrScopedAffiliation: {" ", "faculty@uni.example", "\t", "member@uni.example "},
		attrEntitlement:       {"  "},
		"urn:oid:9.9.9.9":     {"ignored-attribute"},
	}
	got := MapEduPerson(attrs)
	if got.PairwiseID != "pw-123@uni.example" || got.DisplayName != "Dr. Ada Lovelace" {
		t.Errorf("pairwise/displayName = %+v", got)
	}
	if got.Ref() != "pw-123@uni.example" {
		t.Errorf("Ref() = %q, want pw-123@uni.example", got.Ref())
	}
	if len(got.ScopedAffiliations) != 2 || got.ScopedAffiliations[0] != "faculty@uni.example" || got.ScopedAffiliations[1] != "member@uni.example" {
		t.Errorf("ScopedAffiliations = %v", got.ScopedAffiliations)
	}
	if got.Entitlements != nil {
		t.Errorf("blank-only Entitlements should be nil, got %v", got.Entitlements)
	}
}

func TestClassifyCategoriesAndTrimAllCoverage(t *testing.T) {
	t.Run("classifyCategories", func(t *testing.T) {
		tests := []struct {
			name       string
			vals       []string
			wantSirtfi bool
			wantVer    string
			wantRS     bool
		}{
			{"empty", nil, false, "", false},
			{"rs_only", []string{" " + catResearchScholarship + " "}, false, "", true},
			{"sirtfi_v1", []string{catSirtfi}, true, "1", false},
			{"sirtfi_v2", []string{catSirtfi2}, true, "2", false},
			{"v1_then_v2_upgrades_to_v2", []string{catSirtfi, catSirtfi2}, true, "2", false},
			{"v2_then_v1_preserves_v2", []string{catSirtfi2, catSirtfi}, true, "2", false},
			{"unknown_ignored", []string{"https://example.org/other"}, false, "", false},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				got := classifyCategories(tc.vals)
				if got.Sirtfi != tc.wantSirtfi || got.SirtfiVersion != tc.wantVer || got.ResearchScholarship != tc.wantRS {
					t.Errorf("classifyCategories(%v) = %+v", tc.vals, got)
				}
			})
		}
	})

	t.Run("trimAll", func(t *testing.T) {
		if got := trimAll(nil); got != nil {
			t.Errorf("trimAll(nil) = %v, want nil", got)
		}
		if got := trimAll([]string{"", "  ", "\t"}); got != nil {
			t.Errorf("trimAll(blanks) = %v, want nil", got)
		}
		got := trimAll([]string{" a ", "", "b"})
		if len(got) != 2 || got[0] != "a" || got[1] != "b" {
			t.Errorf("trimAll = %v, want [a b]", got)
		}
	})
}

func TestParseCertsAndFirstNonEmptyStrCoverage(t *testing.T) {
	_, _, certPEM1 := makeKeyCert(t)
	_, _, certPEM2 := makeKeyCert(t)
	otherBlock := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("ignored")}))
	badCert := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("not-der")}))

	t.Run("parseCerts", func(t *testing.T) {
		certs, err := parseCerts(otherBlock + certPEM1 + certPEM2)
		if err != nil || len(certs) != 2 {
			t.Fatalf("parseCerts(2 valid + 1 other) = (%d, %v), want (2, nil)", len(certs), err)
		}
		if _, err := parseCerts(badCert); err == nil {
			t.Fatal("expected error for malformed CERTIFICATE DER")
		}
	})

	t.Run("firstNonEmptyStr", func(t *testing.T) {
		if got := firstNonEmptyStr("", " ", "  alpha ", "beta"); got != "alpha" {
			t.Errorf("firstNonEmptyStr = %q, want alpha", got)
		}
		if got := firstNonEmptyStr("", "  "); got != "" {
			t.Errorf("firstNonEmptyStr(empty) = %q, want empty", got)
		}
	})
}

func TestParseAggregateAndCountsCoverage(t *testing.T) {
	t.Run("invalid_xml_errors", func(t *testing.T) {
		if _, err := parseAggregate([]byte("<EntitiesDescriptor><broken")); err == nil {
			t.Fatal("expected XML parse error")
		}
	})

	t.Run("skips_blank_entityID_and_defaults_authority", func(t *testing.T) {
		raw := `<EntitiesDescriptor validUntil="not-a-date">
			<EntityDescriptor entityID="   "><IDPSSODescriptor/></EntityDescriptor>
			<EntityDescriptor entityID="https://dual.example/entity">
				<IDPSSODescriptor/><SPSSODescriptor/>
			</EntityDescriptor>
		</EntitiesDescriptor>`
		agg, err := parseAggregate([]byte(raw))
		if err != nil {
			t.Fatalf("parseAggregate: %v", err)
		}
		if agg.Authority != "edugain" || !agg.ValidUntil.IsZero() {
			t.Errorf("authority=%q validUntil=%v", agg.Authority, agg.ValidUntil)
		}
		idps, sps, sirtfi, rs := agg.Counts()
		if len(agg.Entities) != 1 || idps != 1 || sps != 1 || sirtfi != 0 || rs != 0 {
			t.Errorf("unexpected aggregate counts: entities=%d (%d,%d,%d,%d)", len(agg.Entities), idps, sps, sirtfi, rs)
		}
	})
}

type funcHTTPDoer func(*http.Request) (*http.Response, error)

func (f funcHTTPDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestSourceDescriptorOpenCloseAndURLFetchCoverage(t *testing.T) {
	s := New()
	d := s.Descriptor()
	if d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) == 0 {
		t.Fatalf("unexpected Descriptor: %+v", d)
	}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"trust_cert_pem": "not-a-pem",
	}}); err == nil {
		t.Fatal("Open with invalid trust_cert_pem should fail")
	}
	if err := s.Close(context.Background()); err != nil {
		t.Errorf("Close: %v", err)
	}

	priv, cert, certPEM := makeKeyCert(t)
	signed := signAggregate(t, priv, cert, unsignedAggregate)

	s2 := New()
	s2.now = func() time.Time { return time.Date(2026, 6, 6, 12, 0, 0, 0, time.UTC) }
	s2.doer = funcHTTPDoer(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Body:       io.NopCloser(strings.NewReader(string(signed))),
			Header:     make(http.Header),
		}, nil
	})
	if err := s2.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"metadata_url":   "https://mds.edugain.example/aggregate.xml",
		"trust_cert_pem": certPEM,
	}}); err != nil {
		t.Fatalf("Open URL mode: %v", err)
	}
	sink := &captureSink{}
	if err := s2.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather URL mode: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("expected 1 finding from URL gather, got %d", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.Kind != "edugain_federation_posture" {
		t.Fatalf("unexpected observation: %+v", sink.obs[0])
	}
}
