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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

type p28Sink struct {
	obs []model.Observation
	err error
}

func (s *p28Sink) Emit(_ context.Context, obs model.Observation) error {
	if s.err != nil {
		return s.err
	}
	s.obs = append(s.obs, obs)
	return nil
}

func p28ValidRecord(name, version string) Record {
	return Record{
		Authors:       []string{"Olivares AI"},
		CreatedAt:     "2026-06-11T12:00:00Z",
		Description:   "Test OASF agent",
		Name:          name,
		SchemaVersion: SchemaVersion,
		Skills:        []Skill{{ID: 1, Name: "triage"}},
		Version:       version,
	}
}

func p28SignJOSEBadge(t *testing.T, priv *ecdsa.PrivateKey, kid, name, version string) string {
	t.Helper()
	opts := (&jose.SignerOptions{}).WithHeader(jose.HeaderKey("kid"), kid)
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: priv}, opts)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	vc := map[string]any{
		"credentialSubject": map[string]any{
			"badge": map[string]any{
				"name":    name,
				"version": version,
			},
		},
	}
	payload, err := json.Marshal(vc)
	if err != nil {
		t.Fatalf("marshal vc: %v", err)
	}
	jws, err := signer.Sign(payload)
	if err != nil {
		t.Fatalf("sign jws: %v", err)
	}
	compact, err := jws.CompactSerialize()
	if err != nil {
		t.Fatalf("compact serialize: %v", err)
	}
	env, err := json.Marshal(map[string]any{
		"envelope_type": "JOSE",
		"value":         compact,
	})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	return string(env)
}

func TestSourceOpenAndOfflineP28(t *testing.T) {
	s := New()
	if d := s.Descriptor(); d.Name != Name || d.Type != sdk.TypeSource {
		t.Fatalf("unexpected descriptor: %+v", d)
	}

	// Mutually exclusive JWKS options.
	err := New().Open(context.Background(), sdk.Config{Settings: map[string]string{
		"issuer_jwks":     `{"keys":[]}`,
		"issuer_jwks_url": "https://issuer.example/jwks.json",
	}})
	if err == nil || !strings.Contains(err.Error(), "mutually exclusive") {
		t.Fatalf("expected mutually exclusive error, got %v", err)
	}

	// Invalid inline JWKS JSON.
	err = New().Open(context.Background(), sdk.Config{Settings: map[string]string{
		"issuer_jwks": `{invalid`,
	}})
	if err == nil || !strings.Contains(err.Error(), "parse issuer_jwks") {
		t.Fatalf("expected parse error, got %v", err)
	}

	// Offline mode: Gather emits nothing and returns nil.
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{}}); err != nil {
		t.Fatalf("Open offline: %v", err)
	}
	if !s.offline() {
		t.Fatalf("expected offline() == true")
	}
	sink := &p28Sink{}
	if err := s.Gather(context.Background(), sink); err != nil || len(sink.obs) != 0 {
		t.Fatalf("Gather offline = (err=%v, obs=%d)", err, len(sink.obs))
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestGatherAndEvaluateRecordsAndBadgesP28(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	jwksBytes, err := json.Marshal(jose.JSONWebKeySet{
		Keys: []jose.JSONWebKey{{Key: &priv.PublicKey, KeyID: "k1", Algorithm: string(jose.ES256), Use: "sig"}},
	})
	if err != nil {
		t.Fatalf("marshal jwks: %v", err)
	}

	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(jwksBytes)
	}))
	defer jwksSrv.Close()

	dir := t.TempDir()
	recDir := filepath.Join(dir, "records")
	badgeDir := filepath.Join(dir, "badges")
	if err := os.MkdirAll(recDir, 0o750); err != nil {
		t.Fatalf("mkdir records: %v", err)
	}
	if err := os.MkdirAll(badgeDir, 0o750); err != nil {
		t.Fatalf("mkdir badges: %v", err)
	}

	// Array file with 2 valid records (plus 1 duplicate) and 1 invalid record.
	rec1 := p28ValidRecord("agent-verified", "1.0.0")
	rec2 := p28ValidRecord("agent-unbadged", "2.0.0")
	arrBytes, err := json.Marshal([]any{
		rec1,
		rec1, // duplicate name@version should be deduplicated
		rec2,
		map[string]any{"name": "broken-agent", "version": "0.1.0"}, // missing required fields
	})
	if err != nil {
		t.Fatalf("marshal records array: %v", err)
	}
	if err := os.WriteFile(filepath.Join(recDir, "01-batch.json"), arrBytes, 0o600); err != nil {
		t.Fatalf("write batch: %v", err)
	}
	if err := os.WriteFile(filepath.Join(recDir, "02-corrupt.json"), []byte("not json"), 0o600); err != nil {
		t.Fatalf("write corrupt: %v", err)
	}

	// One valid JOSE badge for agent-verified, one corrupt badge.
	if err := os.WriteFile(filepath.Join(badgeDir, "01-valid.json"), []byte(p28SignJOSEBadge(t, priv, "k1", "agent-verified", "1.0.0")), 0o600); err != nil {
		t.Fatalf("write valid badge: %v", err)
	}
	if err := os.WriteFile(filepath.Join(badgeDir, "02-bad.jws"), []byte("not.a.validjws"), 0o600); err != nil {
		t.Fatalf("write bad badge: %v", err)
	}

	fixedNow := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	s := New()
	s.now = func() time.Time { return fixedNow }
	s.doer = jwksSrv.Client()
	if err := s.Open(context.Background(), sdk.Config{Settings: map[string]string{
		"records_dir":     recDir,
		"badges_dir":      badgeDir,
		"issuer_jwks_url": jwksSrv.URL,
		"require_badge":   "true",
	}}); err != nil {
		t.Fatalf("Open: %v", err)
	}

	ev, err := s.evaluate(context.Background())
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(ev.rostered) != 1 || ev.rostered[0].rec.Ref() != "oasf:agent-verified@1.0.0" || ev.rostered[0].status != badgeVerified {
		t.Fatalf("unexpected rostered: %+v", ev.rostered)
	}

	sink := &p28Sink{}
	if err := s.Gather(context.Background(), sink); err != nil {
		t.Fatalf("Gather: %v", err)
	}
	counts := map[string]int{}
	for _, obs := range sink.obs {
		if f, ok := obs.(model.FindingReport); ok {
			counts[f.Kind]++
		}
	}
	if counts[FindingDescriptorInvalid] != 2 || counts[FindingBadgeInvalid] != 1 || counts[FindingBadgeRequired] != 1 {
		t.Fatalf("unexpected finding counts: %+v", counts)
	}

	// Sink error propagation.
	errSink := &p28Sink{err: errors.New("sink full")}
	if err := s.Gather(context.Background(), errSink); err == nil {
		t.Fatalf("expected sink error propagation")
	}
}

func TestRecordAndFileHelpersP28(t *testing.T) {
	splitCases := []struct {
		name    string
		in      string
		wantOK  bool
		wantLen int
	}{
		{"empty", "   ", false, 0},
		{"object", `{"name":"a"}`, true, 1},
		{"array", `[{"name":"a"},{"name":"b"}]`, true, 2},
		{"bad object", `{broken`, false, 0},
		{"bad array", `[broken`, false, 0},
		{"primitive", `"str"`, false, 0},
	}
	for _, tc := range splitCases {
		raws, ok := splitJSONDocs([]byte(tc.in))
		if ok != tc.wantOK || len(raws) != tc.wantLen {
			t.Errorf("splitJSONDocs(%s) = (len=%d, ok=%v), want (len=%d, ok=%v)", tc.name, len(raws), ok, tc.wantLen, tc.wantOK)
		}
	}

	rec := p28ValidRecord("roundtrip", "1.2.3")
	rec.SchemaVersion = ""
	exported, err := Export(rec)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	imported, err := Import(exported)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if imported.SchemaVersion != SchemaVersion || imported.Ref() != "oasf:roundtrip@1.2.3" {
		t.Fatalf("unexpected roundtrip record: %+v", imported)
	}

	if _, err := Export(Record{Name: "incomplete"}); err == nil {
		t.Fatalf("expected Export error on invalid record")
	}
	if _, err := Import([]byte(`{"name":"a","version":"1","schema_version":"1.0.0","description":"d","authors":["x"],"created_at":"not-rfc3339","skills":[{"name":"s"}]}`)); err == nil {
		t.Fatalf("expected Import error on bad created_at")
	}

	salvaged, reason := parseRecord(json.RawMessage(`{"name":"salv","version":"2","skills":"not-an-array"}`))
	if reason != "wrong_field_type" || recordFindingRef(salvaged, "/tmp/f.json") != "oasf:salv@2" {
		t.Fatalf("parseRecord salvage = (%+v, %q)", salvaged, reason)
	}
	if got := recordFindingRef(Record{}, "/tmp/unknown.json"); got != "oasf:file:unknown.json" {
		t.Fatalf("recordFindingRef fallback = %q", got)
	}

	dir := t.TempDir()
	_ = os.Mkdir(filepath.Join(dir, "subdir"), 0o750)
	_ = os.WriteFile(filepath.Join(dir, "b.json"), []byte("{}"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "a.json"), []byte("{}"), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "ignore.txt"), []byte("x"), 0o600)
	files, err := gatherFiles("/explicit.json", dir, []string{".json"})
	if err != nil {
		t.Fatalf("gatherFiles: %v", err)
	}
	if len(files) != 3 || files[0] != "/explicit.json" || filepath.Base(files[1]) != "a.json" || filepath.Base(files[2]) != "b.json" {
		t.Fatalf("unexpected gatherFiles: %v", files)
	}
	if _, err := gatherFiles("", filepath.Join(dir, "missing"), []string{".json"}); err == nil {
		t.Fatalf("expected error for missing dir")
	}
}
