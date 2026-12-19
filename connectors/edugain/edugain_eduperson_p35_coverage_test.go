// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package edugain

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p35EduSink struct {
	obs []model.Observation
}

func (s *p35EduSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func p35SelfSignedCertPEM(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "p35-edugain-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestEduPersonMappingAndCategoriesP35(t *testing.T) {
	t.Run("MapEduPerson and FederatedSubject.Ref precedence", func(t *testing.T) {
		sub := MapEduPerson(map[string][]string{
			attrEPPN:              {" alice@uni.example "},
			attrSubjectID:         {" sub-123@uni.example "},
			attrPairwiseID:        {" pw-999@uni.example "},
			attrScopedAffiliation: {" staff@uni.example ", "  ", "member@uni.example"},
			attrEntitlement:       {" urn:mace:dir:entitlement:common-lib-terms "},
			attrMail:              {" alice@uni.example "},
			attrDisplayName:       {" Alice Researcher "},
			attrAssurance:         {" https://refeds.org/assurance/IAP/high "},
			"urn:oid:ignored":     {"ignored-secret"},
		})
		if sub.Ref() != "sub-123@uni.example" {
			t.Fatalf("Ref() = %q, want subject-id", sub.Ref())
		}
		if len(sub.ScopedAffiliations) != 2 || sub.ScopedAffiliations[0] != "staff@uni.example" {
			t.Fatalf("unexpected ScopedAffiliations: %v", sub.ScopedAffiliations)
		}
		if len(sub.Entitlements) != 1 || len(sub.AssuranceValues) != 1 || sub.DisplayName != "Alice Researcher" {
			t.Fatalf("unexpected subject: %+v", sub)
		}

		// Precedence fallbacks.
		if got := (FederatedSubject{PrincipalName: " eppn@uni ", PairwiseID: "pw"}).Ref(); got != "eppn@uni" {
			t.Fatalf("Ref() fallback to ePPN = %q", got)
		}
		if got := (FederatedSubject{PairwiseID: " pw@uni "}).Ref(); got != "pw@uni" {
			t.Fatalf("Ref() fallback to PairwiseID = %q", got)
		}
		if got := (FederatedSubject{}).Ref(); got != "" {
			t.Fatalf("Ref() empty = %q", got)
		}
	})

	t.Run("classifyCategories version precedence", func(t *testing.T) {
		cases := []struct {
			name     string
			vals     []string
			wantSirt bool
			wantVer  string
			wantRS   bool
		}{
			{name: "none", vals: []string{"https://example.org/other"}, wantSirt: false, wantVer: "", wantRS: false},
			{name: "v1 only", vals: []string{" " + catSirtfi + " "}, wantSirt: true, wantVer: "1", wantRS: false},
			{name: "v2 overrides v1", vals: []string{catSirtfi, catSirtfi2}, wantSirt: true, wantVer: "2", wantRS: false},
			{name: "v1 after v2 keeps v2", vals: []string{catSirtfi2, catSirtfi, catResearchScholarship}, wantSirt: true, wantVer: "2", wantRS: true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := classifyCategories(tc.vals)
				if got.Sirtfi != tc.wantSirt || got.SirtfiVersion != tc.wantVer || got.ResearchScholarship != tc.wantRS {
					t.Fatalf("classifyCategories = %+v, want sirtfi=%v ver=%q rs=%v", got, tc.wantSirt, tc.wantVer, tc.wantRS)
				}
			})
		}
	})

	t.Run("trimAll and firstNonEmptyStr", func(t *testing.T) {
		if got := trimAll(nil); got != nil {
			t.Fatalf("trimAll(nil) = %v", got)
		}
		if got := trimAll([]string{" ", "\t"}); got != nil {
			t.Fatalf("trimAll(blanks) = %v", got)
		}
		if got := firstNonEmptyStr("", "   ", " ok ", "later"); got != "ok" {
			t.Fatalf("firstNonEmptyStr = %q, want ok", got)
		}
		if got := firstNonEmptyStr("", " "); got != "" {
			t.Fatalf("firstNonEmptyStr empty = %q", got)
		}
	})
}

func TestParseCertsAggregateAndCountsP35(t *testing.T) {
	t.Run("parseCerts and NewConsumer errors", func(t *testing.T) {
		if _, err := NewConsumer(""); err == nil {
			t.Fatal("expected error for empty trust cert PEM")
		}
		nonCertPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("abc")}))
		if _, err := NewConsumer(nonCertPEM); err == nil {
			t.Fatal("expected error when no CERTIFICATE block is present")
		}
		badCertPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("corrupt-der")}))
		if _, err := NewConsumer(badCertPEM); err == nil {
			t.Fatal("expected error for corrupt certificate DER")
		}
	})

	t.Run("parseAggregate and Counts", func(t *testing.T) {
		raw := []byte(`<EntitiesDescriptor validUntil="2026-12-31T00:00:00Z">
			<EntityDescriptor entityID="">
				<IDPSSODescriptor/>
			</EntityDescriptor>
			<EntityDescriptor entityID="https://idp.uni.example">
				<IDPSSODescriptor/>
				<Extensions>
					<RegistrationInfo registrationAuthority="https://incommon.org"/>
					<UIInfo><DisplayName> </DisplayName><DisplayName>Uni Example</DisplayName></UIInfo>
					<EntityAttributes>
						<Attribute Name="cat">
							<AttributeValue>https://refeds.org/sirtfi2</AttributeValue>
							<AttributeValue>http://refeds.org/category/research-and-scholarship</AttributeValue>
						</Attribute>
					</EntityAttributes>
				</Extensions>
			</EntityDescriptor>
			<EntityDescriptor entityID="https://sp.lab.example">
				<SPSSODescriptor/>
			</EntityDescriptor>
		</EntitiesDescriptor>`)

		agg, err := parseAggregate(raw)
		if err != nil {
			t.Fatalf("parseAggregate: %v", err)
		}
		if agg.Authority != "https://incommon.org" || agg.ValidUntil.IsZero() || len(agg.Entities) != 2 {
			t.Fatalf("unexpected aggregate: %+v", agg)
		}
		if agg.Entities[0].DisplayName != "Uni Example" || agg.Entities[0].Categories.SirtfiVersion != "2" {
			t.Fatalf("unexpected first entity: %+v", agg.Entities[0])
		}
		idps, sps, sirtfi, rs := agg.Counts()
		if idps != 1 || sps != 1 || sirtfi != 1 || rs != 1 {
			t.Fatalf("Counts = (%d,%d,%d,%d), want (1,1,1,1)", idps, sps, sirtfi, rs)
		}

		if _, err := parseAggregate([]byte("<broken")); err == nil {
			t.Fatal("expected XML parse error")
		}
	})
}

func TestSourceLifecycleAndUnverifiedGatherP35(t *testing.T) {
	certPEM := p35SelfSignedCertPEM(t)

	t.Run("descriptor, offline open, close, and invalid cert open", func(t *testing.T) {
		s := New()
		if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeSource || len(d.ConfigFields) != 3 {
			t.Fatalf("unexpected descriptor: %+v", d)
		}
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
			t.Fatalf("offline Open: %v", err)
		}
		sink := &p35EduSink{}
		if err := s.Gather(context.Background(), sink); err != nil || len(sink.obs) != 0 {
			t.Fatalf("offline Gather: obs=%d err=%v", len(sink.obs), err)
		}
		if err := s.Close(context.Background()); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"trust_cert_pem": "not-a-cert"}}); err == nil {
			t.Fatal("expected error for invalid trust_cert_pem")
		}
	})

	t.Run("Gather unsigned metadata via file and HTTP URL emits High unverified finding", func(t *testing.T) {
		unsignedXML := `<EntitiesDescriptor validUntil="2027-01-01T00:00:00Z"><EntityDescriptor entityID="https://idp.example"><IDPSSODescriptor/></EntityDescriptor></EntitiesDescriptor>`
		metaFile := filepath.Join(t.TempDir(), "agg.xml")
		if err := os.WriteFile(metaFile, []byte(unsignedXML), 0o600); err != nil {
			t.Fatalf("write metaFile: %v", err)
		}

		s := New()
		s.now = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
		if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"trust_cert_pem": certPEM,
			"metadata_file":  metaFile,
		}}); err != nil {
			t.Fatalf("Open: %v", err)
		}
		sink := &p35EduSink{}
		if err := s.Gather(context.Background(), sink); err != nil {
			t.Fatalf("Gather file: %v", err)
		}
		if len(sink.obs) != 1 {
			t.Fatalf("expected 1 finding, got %d", len(sink.obs))
		}
		fr, ok := sink.obs[0].(model.FindingReport)
		if !ok || fr.Kind != "edugain_unverified_aggregate" || fr.Severity != model.SeverityHigh {
			t.Fatalf("unexpected finding: %#v", sink.obs[0])
		}

		// Via metadata_url using httptest.NewServer.
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(unsignedXML))
		}))
		defer srv.Close()

		sURL := New()
		if err := sURL.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"trust_cert_pem": certPEM,
			"metadata_url":   srv.URL,
		}}); err != nil {
			t.Fatalf("Open URL: %v", err)
		}
		sinkURL := &p35EduSink{}
		if err := sURL.Gather(context.Background(), sinkURL); err != nil {
			t.Fatalf("Gather URL: %v", err)
		}
		if len(sinkURL.obs) != 1 {
			t.Fatalf("expected 1 finding from URL, got %d", len(sinkURL.obs))
		}

		// Missing metadata_file returns read error.
		sMissing := New()
		if err := sMissing.Open(context.Background(), sdk.Config{Settings: map[string]string{
			"trust_cert_pem": certPEM,
			"metadata_file":  filepath.Join(t.TempDir(), "missing.xml"),
		}}); err != nil {
			t.Fatalf("Open missing file: %v", err)
		}
		if err := sMissing.Gather(context.Background(), &p35EduSink{}); err == nil {
			t.Fatal("expected error reading missing metadata_file")
		}
	})
}
