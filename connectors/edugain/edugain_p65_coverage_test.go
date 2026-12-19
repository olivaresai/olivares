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
	"errors"
	"io"
	"math/big"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p65EduDoer struct {
	fn func(*http.Request) (*http.Response, error)
}

func (d *p65EduDoer) Do(req *http.Request) (*http.Response, error) {
	return d.fn(req)
}

type p65EduSink struct {
	obs []model.Observation
}

func (s *p65EduSink) Emit(_ context.Context, o model.Observation) error {
	s.obs = append(s.obs, o)
	return nil
}

func p65SelfSignedPEM(t *testing.T, cn string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:     time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func TestParseCertsAndNewConsumerValidationP65(t *testing.T) {
	if _, err := NewConsumer(""); err == nil {
		t.Fatalf("expected error for empty trust cert PEM")
	}

	nonCertPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("not-a-cert")}))
	if _, err := NewConsumer(nonCertPEM); err == nil {
		t.Fatalf("expected error when PEM has no CERTIFICATE blocks")
	}

	badCertPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("corrupt-der")}))
	if _, err := NewConsumer(badCertPEM); err == nil {
		t.Fatalf("expected error for malformed CERTIFICATE DER")
	}

	combined := nonCertPEM + "\n" + p65SelfSignedPEM(t, "fed-a") + "\n" + p65SelfSignedPEM(t, "fed-b")
	c, err := NewConsumer(combined)
	if err != nil {
		t.Fatalf("NewConsumer with two valid certs failed: %v", err)
	}
	if len(c.trustCerts) != 2 {
		t.Errorf("expected 2 parsed trust certs, got %d", len(c.trustCerts))
	}
}

func TestParseAggregateEntitiesAndCountsP65(t *testing.T) {
	if _, err := parseAggregate([]byte("<EntitiesDescriptor")); err == nil {
		t.Fatalf("expected error for malformed XML")
	}

	raw := `<EntitiesDescriptor validUntil="2026-12-31T23:59:59Z">
		<EntityDescriptor entityID="   ">
			<IDPSSODescriptor/>
		</EntityDescriptor>
		<EntityDescriptor entityID="https://idp.example.edu/shibboleth">
			<Extensions>
				<RegistrationInfo registrationAuthority="https://incommon.org"/>
				<UIInfo><DisplayName>   </DisplayName><DisplayName>Example Univ</DisplayName></UIInfo>
				<EntityAttributes>
					<Attribute Name="urn:oasis:names:tc:SAML:attribute:assurance-certification">
						<AttributeValue>https://refeds.org/sirtfi</AttributeValue>
					</Attribute>
				</EntityAttributes>
			</Extensions>
			<IDPSSODescriptor/>
		</EntityDescriptor>
		<EntityDescriptor entityID="https://dual.example.edu/entity">
			<Extensions>
				<RegistrationInfo registrationAuthority="https://other.fed"/>
				<EntityAttributes>
					<Attribute Name="http://macedir.org/entity-category">
						<AttributeValue>http://refeds.org/category/research-and-scholarship</AttributeValue>
						<AttributeValue>https://refeds.org/sirtfi2</AttributeValue>
					</Attribute>
				</EntityAttributes>
			</Extensions>
			<IDPSSODescriptor/>
			<SPSSODescriptor/>
		</EntityDescriptor>
	</EntitiesDescriptor>`

	agg, err := parseAggregate([]byte(raw))
	if err != nil {
		t.Fatalf("parseAggregate failed: %v", err)
	}
	if agg.Authority != "https://incommon.org" {
		t.Errorf("Authority = %q, want https://incommon.org", agg.Authority)
	}
	if agg.ValidUntil.Year() != 2026 || agg.ValidUntil.Month() != 12 {
		t.Errorf("unexpected ValidUntil: %v", agg.ValidUntil)
	}
	if len(agg.Entities) != 2 {
		t.Fatalf("expected 2 entities (blank entityID skipped), got %d", len(agg.Entities))
	}
	if agg.Entities[0].DisplayName != "Example Univ" {
		t.Errorf("DisplayName = %q, want Example Univ", agg.Entities[0].DisplayName)
	}
	idps, sps, sirtfi, rs := agg.Counts()
	if idps != 2 || sps != 1 || sirtfi != 2 || rs != 1 {
		t.Errorf("Counts() = (%d,%d,%d,%d), want (2,1,2,1)", idps, sps, sirtfi, rs)
	}

	// Aggregate without registrationAuthority falls back to "edugain".
	noAuth, err := parseAggregate([]byte(`<EntitiesDescriptor><EntityDescriptor entityID="https://sp.example.edu"><SPSSODescriptor/></EntityDescriptor></EntitiesDescriptor>`))
	if err != nil {
		t.Fatalf("parseAggregate noAuth failed: %v", err)
	}
	if noAuth.Authority != "edugain" {
		t.Errorf("default Authority = %q, want edugain", noAuth.Authority)
	}
}

func TestClassifyCategoriesAndTrimAllP65(t *testing.T) {
	// v2 before v1 keeps version "2".
	c1 := classifyCategories([]string{"  https://refeds.org/sirtfi2  ", "https://refeds.org/sirtfi"})
	if !c1.Sirtfi || c1.SirtfiVersion != "2" || c1.ResearchScholarship {
		t.Errorf("v2-then-v1 got %+v", c1)
	}

	// v1 before v2 upgrades to version "2".
	c2 := classifyCategories([]string{"https://refeds.org/sirtfi", "https://refeds.org/sirtfi2", " http://refeds.org/category/research-and-scholarship "})
	if !c2.Sirtfi || c2.SirtfiVersion != "2" || !c2.ResearchScholarship {
		t.Errorf("v1-then-v2+RS got %+v", c2)
	}

	// Unknown categories leave flags false.
	c3 := classifyCategories([]string{"https://example.org/other", ""})
	if c3.Sirtfi || c3.SirtfiVersion != "" || c3.ResearchScholarship {
		t.Errorf("unknown categories got %+v", c3)
	}

	if got := trimAll(nil); got != nil {
		t.Errorf("trimAll(nil) = %v, want nil", got)
	}
	if got := trimAll([]string{"  ", "\t"}); got != nil {
		t.Errorf("trimAll(whitespace) = %v, want nil", got)
	}
	got := trimAll([]string{" a ", "", " b\t"})
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Errorf("trimAll mixed = %v, want [a b]", got)
	}
}

func TestFederatedSubjectRefAndMapEduPersonP65(t *testing.T) {
	if ref := (FederatedSubject{}).Ref(); ref != "" {
		t.Errorf("empty Ref() = %q, want empty", ref)
	}
	if ref := (FederatedSubject{PairwiseID: "  pw@uni.edu  "}).Ref(); ref != "pw@uni.edu" {
		t.Errorf("pairwise Ref() = %q", ref)
	}
	if ref := (FederatedSubject{PrincipalName: "user@uni.edu", PairwiseID: "pw@uni.edu"}).Ref(); ref != "user@uni.edu" {
		t.Errorf("eppn Ref() = %q", ref)
	}
	if ref := (FederatedSubject{SubjectID: "subj@uni.edu", PrincipalName: "user@uni.edu", PairwiseID: "pw@uni.edu"}).Ref(); ref != "subj@uni.edu" {
		t.Errorf("subject-id Ref() = %q", ref)
	}

	sub := MapEduPerson(map[string][]string{
		attrEPPN:              {"  alice@uni.edu  "},
		attrSubjectID:         {"  sub-123@uni.edu  "},
		attrPairwiseID:        {"pw-456@uni.edu"},
		attrScopedAffiliation: {" faculty@uni.edu ", " ", "member@uni.edu"},
		attrEntitlement:       {"urn:mace:dir:entitlement:common-lib-terms"},
		attrMail:              {"alice@uni.edu"},
		attrDisplayName:       {"Alice Researcher"},
		attrAssurance:         {"https://refeds.org/assurance/IAP/medium"},
		attrTargetedID:        {"deprecated-ignored"},
		"urn:oid:9.9.9.9":     {"secret-ignored"},
	})
	if sub.PrincipalName != "alice@uni.edu" || sub.SubjectID != "sub-123@uni.edu" || sub.PairwiseID != "pw-456@uni.edu" {
		t.Errorf("unexpected identity fields: %+v", sub)
	}
	if len(sub.ScopedAffiliations) != 2 || len(sub.Entitlements) != 1 || len(sub.AssuranceValues) != 1 {
		t.Errorf("unexpected multi-valued fields: %+v", sub)
	}
	if sub.Mail != "alice@uni.edu" || sub.DisplayName != "Alice Researcher" {
		t.Errorf("unexpected mail/display: %+v", sub)
	}
}

func TestSourceOfflineOpenErrorsAndFetchErrorP65(t *testing.T) {
	s := New()
	desc := s.Descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || len(desc.ConfigFields) != 3 {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	// Offline mode when trust_cert_pem is empty.
	if err := s.Open(context.Background(), sdk.Config{}); err != nil {
		t.Fatalf("offline Open failed: %v", err)
	}
	sink := &p65EduSink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("offline Gather failed: %v", err)
	}
	if len(sink.obs) != 0 {
		t.Errorf("expected 0 obs offline, got %d", len(sink.obs))
	}

	// Invalid trust_cert_pem returns error from Open.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"trust_cert_pem": "not-a-pem"}}); err == nil {
		t.Fatalf("expected error for invalid trust_cert_pem")
	}

	certPEM := p65SelfSignedPEM(t, "edu-test")

	// Valid cert but no metadata source => no-op Gather.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"trust_cert_pem": certPEM}}); err != nil {
		t.Fatalf("Open with valid cert failed: %v", err)
	}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather without source failed: %v", err)
	}
	if len(sink.obs) != 0 {
		t.Errorf("expected 0 obs without metadata source, got %d", len(sink.obs))
	}

	// Missing metadata_file returns read error.
	missingPath := filepath.Join(t.TempDir(), "does-not-exist.xml")
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"trust_cert_pem": certPEM, "metadata_file": missingPath}}); err != nil {
		t.Fatalf("Open with metadata_file failed: %v", err)
	}
	if err := s.Gather(context.Background(), sink); err == nil {
		t.Fatalf("expected error reading missing metadata_file")
	}

	// metadata_url transport error propagates; unsigned XML emits High finding.
	netErr := errors.New("upstream unreachable")
	s.now = func() time.Time { return time.Date(2026, 6, 20, 10, 0, 0, 0, time.UTC) }
	s.doer = &p65EduDoer{fn: func(*http.Request) (*http.Response, error) {
		return nil, netErr
	}}
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{"trust_cert_pem": certPEM, "metadata_url": "https://md.example.edu/agg.xml"}}); err != nil {
		t.Fatalf("Open with metadata_url failed: %v", err)
	}
	if err := s.Gather(context.Background(), sink); !errors.Is(err, netErr) {
		t.Errorf("expected transport error, got %v", err)
	}

	s.doer = &p65EduDoer{fn: func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`<EntitiesDescriptor/>`)),
			Header:     make(http.Header),
		}, nil
	}}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather with unsigned XML returned error: %v", err)
	}
	if len(sink.obs) != 1 {
		t.Fatalf("expected 1 finding for unsigned XML, got %d", len(sink.obs))
	}
	f, ok := sink.obs[0].(model.FindingReport)
	if !ok || f.Kind != "edugain_unverified_aggregate" || f.Severity != model.SeverityHigh {
		t.Errorf("unexpected finding: %+v", sink.obs[0])
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}
