// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package oasf

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p62StubDoer struct {
	status int
	body   string
	err    error
	calls  int
}

func (d *p62StubDoer) Do(req *http.Request) (*http.Response, error) {
	d.calls++
	if d.err != nil {
		return nil, d.err
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	return &http.Response{
		StatusCode: d.status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(d.body)),
		Request:    req,
	}, nil
}

type p62Sink struct {
	findings []model.FindingReport
}

func (s *p62Sink) Emit(_ context.Context, obs model.Observation) error {
	if f, ok := obs.(model.FindingReport); ok {
		s.findings = append(s.findings, f)
	}
	return nil
}

func p62NewES256KeyAndJWKS(t *testing.T, kid string) (*ecdsa.PrivateKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	ks := jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
		{Key: key.Public(), KeyID: kid, Algorithm: "ES256", Use: "sig"},
	}}
	b, err := json.Marshal(ks)
	if err != nil {
		t.Fatalf("marshal jwks: %v", err)
	}
	return key, string(b)
}

func p62SignCompact(t *testing.T, key *ecdsa.PrivateKey, kid, payload string) string {
	t.Helper()
	opts := &jose.SignerOptions{}
	if kid != "" {
		opts.WithHeader("kid", kid)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, opts)
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	obj, err := signer.Sign([]byte(payload))
	if err != nil {
		t.Fatalf("Sign: %v", err)
	}
	tok, err := obj.CompactSerialize()
	if err != nil {
		t.Fatalf("CompactSerialize: %v", err)
	}
	return tok
}

func TestRecordValidateAndParseP62(t *testing.T) {
	base := Record{
		Authors:       []string{"Olivares AI"},
		CreatedAt:     "2026-06-01T10:00:00Z",
		Description:   "agent desc",
		Name:          "planner",
		SchemaVersion: SchemaVersion,
		Skills:        []Skill{{ID: 1, Name: "plan"}},
		Version:       "1.0.0",
	}
	if r := base.validateReason(); r != "" {
		t.Fatalf("valid record got reason %q", r)
	}
	if base.Ref() != "oasf:planner@1.0.0" {
		t.Fatalf("Ref() = %q", base.Ref())
	}

	cases := []struct {
		name string
		mod  func(*Record)
		want string
	}{
		{"missing_name", func(r *Record) { r.Name = "  " }, "missing_name"},
		{"missing_version", func(r *Record) { r.Version = "" }, "missing_version"},
		{"missing_schema_version", func(r *Record) { r.SchemaVersion = "" }, "missing_schema_version"},
		{"missing_description", func(r *Record) { r.Description = "" }, "missing_description"},
		{"missing_authors", func(r *Record) { r.Authors = nil }, "missing_authors"},
		{"missing_created_at", func(r *Record) { r.CreatedAt = "" }, "missing_created_at"},
		{"missing_skills", func(r *Record) { r.Skills = nil }, "missing_skills"},
		{"bad_created_at", func(r *Record) { r.CreatedAt = "not-a-timestamp" }, "created_at_not_rfc3339"},
	}
	for _, tc := range cases {
		rec := base
		tc.mod(&rec)
		if got := rec.validateReason(); got != tc.want {
			t.Errorf("%s: validateReason() = %q, want %q", tc.name, got, tc.want)
		}
	}

	// parseRecord: not_json vs wrong_field_type with name/version salvage.
	if _, reason := parseRecord(json.RawMessage(`not json`)); reason != "not_json" {
		t.Errorf("parseRecord(not json) reason = %q, want not_json", reason)
	}
	rec, reason := parseRecord(json.RawMessage(`{"name":"salvaged","version":"2.0","skills":"not-array"}`))
	if reason != "wrong_field_type" {
		t.Errorf("parseRecord(wrong type) reason = %q, want wrong_field_type", reason)
	}
	if rec.Name != "salvaged" || rec.Version != "2.0" {
		t.Errorf("salvaged rec = %+v, want name=salvaged version=2.0", rec)
	}
	if got := recordFindingRef(rec, "/tmp/a.json"); got != "oasf:salvaged@2.0" {
		t.Errorf("recordFindingRef with name = %q", got)
	}
	if got := recordFindingRef(Record{}, "/tmp/a.json"); got != "oasf:file:a.json" {
		t.Errorf("recordFindingRef without name = %q", got)
	}
}

func TestSplitJSONDocsAndGatherFilesP62(t *testing.T) {
	if _, ok := splitJSONDocs([]byte("   ")); ok {
		t.Error("empty input should return !ok")
	}
	if _, ok := splitJSONDocs([]byte("123")); ok {
		t.Error("scalar should return !ok")
	}
	if _, ok := splitJSONDocs([]byte("{broken")); ok {
		t.Error("broken object should return !ok")
	}
	if _, ok := splitJSONDocs([]byte("[broken")); ok {
		t.Error("broken array should return !ok")
	}
	raws, ok := splitJSONDocs([]byte(`{"name":"a"}`))
	if !ok || len(raws) != 1 {
		t.Fatalf("object split = (%d, %v), want (1, true)", len(raws), ok)
	}
	raws, ok = splitJSONDocs([]byte(`[{"name":"a"},{"name":"b"}]`))
	if !ok || len(raws) != 2 {
		t.Fatalf("array split = (%d, %v), want (2, true)", len(raws), ok)
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "subdir.json"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	for _, n := range []string{"b.json", "a.json", "ignore.txt"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("{}"), 0o600); err != nil {
			t.Fatalf("write %s: %v", n, err)
		}
	}
	single := filepath.Join(t.TempDir(), "single.json")
	files, err := gatherFiles(single, dir, []string{".json"})
	if err != nil {
		t.Fatalf("gatherFiles: %v", err)
	}
	if len(files) != 3 || files[0] != single || filepath.Base(files[1]) != "a.json" || filepath.Base(files[2]) != "b.json" {
		t.Fatalf("unexpected gatherFiles order: %v", files)
	}
	if _, err := gatherFiles("", filepath.Join(dir, "does-not-exist"), []string{".json"}); err == nil {
		t.Error("expected error for missing directory")
	}
}

func TestVCRecordRefAndSchemaToleratedP62(t *testing.T) {
	// Object badge form.
	vcObj, ok := parseVC([]byte(`{"credentialSubject":{"badge":{"name":"bot","version":"1.0"}}}`))
	if !ok {
		t.Fatal("parseVC object failed")
	}
	if ref, ok := vcObj.recordRef(); !ok || ref != "oasf:bot@1.0" {
		t.Errorf("recordRef object = (%q, %v)", ref, ok)
	}

	// JSON-encoded string badge form.
	vcStr, ok := parseVC([]byte(`{"credentialSubject":{"badge":"{\"name\":\"bot2\",\"version\":\"2.0\"}"}}`))
	if !ok {
		t.Fatal("parseVC string badge failed")
	}
	if ref, ok := vcStr.recordRef(); !ok || ref != "oasf:bot2@2.0" {
		t.Errorf("recordRef string = (%q, %v)", ref, ok)
	}

	// Missing fields / empty badge.
	vcMissing, _ := parseVC([]byte(`{"credentialSubject":{"badge":{"name":"bot-only"}}}`))
	if _, ok := vcMissing.recordRef(); ok {
		t.Error("recordRef should fail when version is missing")
	}
	if _, ok := (verifiableCredential{}).recordRef(); ok {
		t.Error("empty VC recordRef should fail")
	}

	// schemaTolerated cases.
	schemaCases := []struct {
		name string
		raw  string
		want bool
	}{
		{"absent", `{}`, true},
		{"null", `{"credentialSchema":null}`, true},
		{"obj_current", `{"credentialSchema":{"id":"https://schema.oasf.outshift.com/1.0/record"}}`, true},
		{"obj_legacy", `{"credentialSchema":{"id":"https://schema.oasf.agntcy.org/record"}}`, true},
		{"obj_alien", `{"credentialSchema":{"id":"https://example.invalid/other"}}`, false},
		{"arr_current", `{"credentialSchema":[{"id":"https://schema.oasf.outshift.com/1.0/record"}]}`, true},
		{"arr_alien", `{"credentialSchema":[{"id":"https://example.invalid/other"}]}`, false},
		{"malformed", `{"credentialSchema":"not-an-object"}`, false},
	}
	for _, tc := range schemaCases {
		vc, ok := parseVC([]byte(tc.raw))
		if !ok {
			t.Fatalf("%s: parseVC failed", tc.name)
		}
		if got := vc.schemaTolerated(); got != tc.want {
			t.Errorf("%s: schemaTolerated() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestParseBadgeEnvelopesAndJOSEP62(t *testing.T) {
	ctx := context.Background()
	key, jwks := p62NewES256KeyAndJWKS(t, "k-p62")
	otherKey, _ := p62NewES256KeyAndJWKS(t, "k-other")

	s := New()
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{"issuer_jwks": jwks}}); err != nil {
		t.Fatalf("Open: %v", err)
	}
	r := s.newKeyResolver()

	// Empty badge -> invalid.
	out, err := parseBadge(ctx, r, []byte("   "), "oasf:badge:empty.json")
	if err != nil || out.status != badgeInvalid || out.ref != "oasf:badge:empty.json" {
		t.Errorf("empty badge = (%+v, %v)", out, err)
	}

	// EMBEDDED_PROOF with proof -> unverified; without proof -> invalid.
	embWithProof := `{"envelope_type":"EMBEDDED_PROOF","value":{"credentialSubject":{"badge":{"name":"a","version":"1"}},"proof":{"type":"DataIntegrityProof"}}}`
	out, err = parseBadge(ctx, r, []byte(embWithProof), "oasf:badge:emb.json")
	if err != nil || out.status != badgeUnverified || out.ref != "oasf:a@1" {
		t.Errorf("embedded with proof = (%+v, %v)", out, err)
	}
	embNoProof := `{"envelope_type":"EMBEDDED_PROOF","value":{"credentialSubject":{"badge":{"name":"a","version":"1"}}}}`
	out, err = parseBadge(ctx, r, []byte(embNoProof), "oasf:badge:noproof.json")
	if err != nil || out.status != badgeInvalid || out.ref != "oasf:a@1" {
		t.Errorf("embedded without proof = (%+v, %v)", out, err)
	}

	// Unknown envelope_type -> invalid.
	out, err = parseBadge(ctx, r, []byte(`{"envelope_type":"UNKNOWN","value":{}}`), "oasf:badge:unk.json")
	if err != nil || out.status != badgeInvalid {
		t.Errorf("unknown envelope = (%+v, %v)", out, err)
	}

	// Valid JOSE envelope -> verified.
	vcPayload := `{"credentialSubject":{"badge":{"name":"signed-bot","version":"3.0"}},"credentialSchema":{"id":"https://schema.oasf.outshift.com/1.0/record"}}`
	tok := p62SignCompact(t, key, "k-p62", vcPayload)
	envBytes, _ := json.Marshal(map[string]any{"envelope_type": "JOSE", "value": tok})
	out, err = parseBadge(ctx, r, envBytes, "oasf:badge:ok.json")
	if err != nil || out.status != badgeVerified || out.ref != "oasf:signed-bot@3.0" {
		t.Errorf("valid JOSE = (%+v, %v)", out, err)
	}

	// JSON-quoted compact JWS with wrong key -> invalid, preserves claimed ref.
	badTok := p62SignCompact(t, otherKey, "k-p62", vcPayload)
	quoted, _ := json.Marshal(badTok)
	out, err = parseBadge(ctx, r, quoted, "oasf:badge:badkey.json")
	if err != nil || out.status != badgeInvalid || out.ref != "oasf:signed-bot@3.0" {
		t.Errorf("wrong key JWS = (%+v, %v)", out, err)
	}

	// Single-key JWKS fallback when kid is omitted.
	noKidTok := p62SignCompact(t, key, "", vcPayload)
	out, err = parseBadge(ctx, r, []byte(noKidTok), "oasf:badge:nokid.jws")
	if err != nil || out.status != badgeVerified || out.ref != "oasf:signed-bot@3.0" {
		t.Errorf("no-kid single-key fallback = (%+v, %v)", out, err)
	}
}

func TestEvaluateAndKeyResolverJWKSP62(t *testing.T) {
	ctx := context.Background()
	key, jwks := p62NewES256KeyAndJWKS(t, "k-url")

	dir := t.TempDir()
	recFile := filepath.Join(dir, "records.json")
	// Include one valid record (duplicated to verify dedupe), one unbadged record, and one invalid record.
	recsJSON := `[
		{"authors":["A"],"created_at":"2026-06-01T10:00:00Z","description":"d","name":"alpha","schema_version":"1.0.0","skills":[{"id":1}],"version":"1.0"},
		{"authors":["A"],"created_at":"2026-06-01T10:00:00Z","description":"d","name":"alpha","schema_version":"1.0.0","skills":[{"id":1}],"version":"1.0"},
		{"authors":["A"],"created_at":"2026-06-01T10:00:00Z","description":"d","name":"beta","schema_version":"1.0.0","skills":[{"id":1}],"version":"1.0"},
		{"name":"broken","version":"0.1"}
	]`
	if err := os.WriteFile(recFile, []byte(recsJSON), 0o600); err != nil {
		t.Fatalf("write records: %v", err)
	}

	badgesDir := filepath.Join(dir, "badges")
	if err := os.Mkdir(badgesDir, 0o750); err != nil {
		t.Fatalf("mkdir badges: %v", err)
	}
	vcAlpha := `{"credentialSubject":{"badge":{"name":"alpha","version":"1.0"}}}`
	tokAlpha := p62SignCompact(t, key, "k-url", vcAlpha)
	if err := os.WriteFile(filepath.Join(badgesDir, "01-alpha.jws"), []byte(tokAlpha), 0o600); err != nil {
		t.Fatalf("write badge 1: %v", err)
	}
	// Second badge with unknown kid should NOT trigger a second JWKS fetch.
	tokMiss := p62SignCompact(t, key, "k-missing", vcAlpha)
	if err := os.WriteFile(filepath.Join(badgesDir, "02-miss.jws"), []byte(tokMiss), 0o600); err != nil {
		t.Fatalf("write badge 2: %v", err)
	}

	doer := &p62StubDoer{status: http.StatusOK, body: jwks}
	s := New()
	s.doer = doer
	s.now = func() time.Time { return time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC) }
	if err := s.Open(ctx, sdk.Config{Settings: map[string]string{
		"records_file":    recFile,
		"badges_dir":      badgesDir,
		"issuer_jwks_url": "https://issuer.example.test/jwks.json",
		"require_badge":   "true",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	ev, err := s.evaluate(ctx)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if doer.calls != 1 {
		t.Errorf("JWKS fetch calls = %d, want 1 per pass", doer.calls)
	}
	// alpha is verified (verified outranks invalid from 02-miss), beta denied by require_badge.
	if len(ev.rostered) != 1 || ev.rostered[0].rec.Ref() != "oasf:alpha@1.0" || ev.rostered[0].status != badgeVerified {
		t.Errorf("rostered = %+v, want only verified alpha", ev.rostered)
	}

	sink := &p62Sink{}
	if err := s.Gather(ctx, sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(sink.findings) != 3 {
		t.Errorf("findings count = %d, want 3 (1 invalid descriptor + 1 invalid badge + 1 badge required)", len(sink.findings))
	}

	// JWKS fetch error surfaces as a hard error.
	s.doer = &p62StubDoer{err: errors.New("network down")}
	if _, err := s.evaluate(ctx); err == nil {
		t.Error("expected hard error on JWKS fetch failure")
	}

	// Offline Gather and Close are no-ops.
	off := New()
	if err := off.Gather(ctx, &p62Sink{}); err != nil {
		t.Errorf("offline Gather: %v", err)
	}
	if err := off.Close(ctx); err != nil {
		t.Errorf("Close: %v", err)
	}
}
