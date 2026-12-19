// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package threatfeed

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func keyPairP60(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	return pub, priv
}

func signedPackP60(t *testing.T, p RulePack, priv ed25519.PrivateKey) ([]byte, []byte) {
	t.Helper()
	raw, err := MarshalRulePack(p)
	if err != nil {
		t.Fatalf("MarshalRulePack: %v", err)
	}
	return raw, SignRulePack(raw, priv)
}

func TestRulePackValidateAndExpiredAtP60(t *testing.T) {
	valid := RulePack{
		Schema:    RulePackSchema,
		Version:   1,
		IssuedAt:  "2026-01-01T00:00:00Z",
		ExpiresAt: "2026-06-01T00:00:00Z",
		Indicators: []Indicator{
			{Type: IndicatorDomain, Value: "evil.example"},
		},
		Patterns: []Pattern{
			{ID: "p1", Match: "ignore previous instructions"},
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid pack failed: %v", err)
	}

	invalidCases := []struct {
		name string
		mod  func(*RulePack)
	}{
		{"bad schema", func(p *RulePack) { p.Schema = 99 }},
		{"zero version", func(p *RulePack) { p.Version = 0 }},
		{"bad issued_at", func(p *RulePack) { p.IssuedAt = "not-a-date" }},
		{"bad expires_at", func(p *RulePack) { p.ExpiresAt = "not-a-date" }},
		{"empty indicator type", func(p *RulePack) { p.Indicators = []Indicator{{Type: " ", Value: "x"}} }},
		{"empty indicator value", func(p *RulePack) { p.Indicators = []Indicator{{Type: IndicatorIP, Value: ""}} }},
		{"empty pattern id", func(p *RulePack) { p.Patterns = []Pattern{{ID: "", Match: "x"}} }},
		{"empty pattern match", func(p *RulePack) { p.Patterns = []Pattern{{ID: "p1", Match: "  "}} }},
	}
	for _, tc := range invalidCases {
		p := valid
		tc.mod(&p)
		if err := p.Validate(); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
		}
	}

	before := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	after := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	if valid.ExpiredAt(before) {
		t.Error("pack should not be expired before ExpiresAt")
	}
	if !valid.ExpiredAt(after) {
		t.Error("pack should be expired after ExpiresAt")
	}
	noExpiry := valid
	noExpiry.ExpiresAt = ""
	if noExpiry.ExpiredAt(after) {
		t.Error("pack without ExpiresAt must not expire")
	}
	badExpiry := valid
	badExpiry.ExpiresAt = "garbage"
	if !badExpiry.ExpiredAt(before) {
		t.Error("unparseable ExpiresAt must fail-safe as expired")
	}
}

func TestSignVerifyRulePackAndMultiKeyP60(t *testing.T) {
	pub1, priv1 := keyPairP60(t)
	pub2, priv2 := keyPairP60(t)

	pack := RulePack{Version: 1, IssuedAt: "2026-02-01T00:00:00Z"}
	raw, sig := signedPackP60(t, pack, priv2)

	if !strings.HasPrefix(string(RulePackSigningInput(raw)), "olivares.threatfeed.rulepack.v1\n") {
		t.Fatal("signing input missing domain tag")
	}
	if _, err := VerifyRulePack(raw, sig, nil); err == nil {
		t.Fatal("zero trusted keys must fail deny-closed")
	}
	if _, err := VerifyRulePack(raw, sig, []ed25519.PublicKey{pub1}); err == nil {
		t.Fatal("wrong key must fail verification")
	}
	// Invalid-length key is skipped and second valid key succeeds.
	got, err := VerifyRulePack(raw, sig, []ed25519.PublicKey{[]byte("short"), pub1, pub2})
	if err != nil || got.Version != 1 {
		t.Fatalf("multi-key verify = (%+v, %v), want v1", got, err)
	}
	// Valid signature over malformed JSON fails parse.
	badJSON := []byte("{not json")
	if _, err := VerifyRulePack(badJSON, SignRulePack(badJSON, priv1), []ed25519.PublicKey{pub1}); err == nil {
		t.Fatal("signed invalid JSON must fail")
	}
}

func TestManagerApplyAntiRollbackExpiryAndInvalidRegexP60(t *testing.T) {
	pub, priv := keyPairP60(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

	var events []RuleApplyEvent
	m := NewManager(
		[]ed25519.PublicKey{pub},
		WithAuditSink(func(ev RuleApplyEvent) { events = append(events, ev) }),
		WithClock(func() time.Time { return now }),
	)

	if _, ok := m.Active(); ok {
		t.Fatal("new manager must have no active pack")
	}
	if st := m.Status(); st.Loaded || st.TrustedKeys != 1 || st.CanRollback {
		t.Fatalf("initial status wrong: %+v", st)
	}

	p2 := RulePack{
		Version:    2,
		IssuedAt:   "2026-02-01T00:00:00Z",
		ExpiresAt:  "2026-04-01T00:00:00Z",
		BlockedMCP: []string{"Bad-MCP"},
		Indicators: []Indicator{{Type: IndicatorDomain, Value: "Malware.Example"}},
		Patterns:   []Pattern{{ID: "sub1", Match: "exfil"}},
	}
	raw2, sig2 := signedPackP60(t, p2, priv)
	res, err := m.Apply(raw2, sig2)
	if err != nil || !res.Applied || res.Version != 2 || res.PreviousVersion != 0 || res.BlockedMCP != 1 {
		t.Fatalf("Apply v2 = (%+v, %v)", res, err)
	}
	if len(events) != 1 || events[0].Action != "rulepack.applied" || events[0].Version != 2 {
		t.Fatalf("audit events = %+v", events)
	}

	// Anti-rollback: equal or lower version refused.
	if _, err := m.Apply(raw2, sig2); err == nil || !strings.Contains(err.Error(), "anti-rollback") {
		t.Fatalf("equal version err = %v, want anti-rollback", err)
	}
	raw1, sig1 := signedPackP60(t, RulePack{Version: 1, IssuedAt: "2026-02-01T00:00:00Z"}, priv)
	if _, err := m.Apply(raw1, sig1); err == nil || !strings.Contains(err.Error(), "anti-rollback") {
		t.Fatalf("lower version err = %v, want anti-rollback", err)
	}

	// Already expired pack refused.
	rawExp, sigExp := signedPackP60(t, RulePack{Version: 3, IssuedAt: "2026-01-01T00:00:00Z", ExpiresAt: "2026-02-01T00:00:00Z"}, priv)
	if _, err := m.Apply(rawExp, sigExp); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired pack err = %v, want expired", err)
	}

	// Invalid regexp refused.
	rawBadRe, sigBadRe := signedPackP60(t, RulePack{
		Version:  3,
		IssuedAt: "2026-02-01T00:00:00Z",
		Patterns: []Pattern{{ID: "badre", Match: "[unclosed", Regex: true}},
	}, priv)
	if _, err := m.Apply(rawBadRe, sigBadRe); err == nil || !strings.Contains(err.Error(), "regexp") {
		t.Fatalf("bad regex err = %v, want regexp error", err)
	}
}

func TestManagerRollbackAndLookupsP60(t *testing.T) {
	pub, priv := keyPairP60(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

	var events []RuleApplyEvent
	m := NewManager(
		[]ed25519.PublicKey{pub},
		WithAuditSink(func(ev RuleApplyEvent) { events = append(events, ev) }),
		WithClock(func() time.Time { return now }),
	)

	if err := m.Rollback(); err == nil {
		t.Fatal("rollback with no previous pack must fail")
	}
	if m.IsBlockedMCP("anything") || len(m.MatchPatterns("anything")) != 0 {
		t.Fatal("empty manager lookups must not match")
	}
	if _, ok := m.MatchIndicator(IndicatorDomain, "a.example"); ok {
		t.Fatal("empty manager indicator lookup must not match")
	}

	raw1, sig1 := signedPackP60(t, RulePack{
		Version:    1,
		IssuedAt:   "2026-02-01T00:00:00Z",
		ExpiresAt:  "2026-04-01T00:00:00Z",
		BlockedMCP: []string{"  Rogue-Server  "},
		Indicators: []Indicator{{Type: IndicatorIP, Value: "198.51.100.7", Severity: "high"}},
		Patterns: []Pattern{
			{ID: "p-sub", Match: "Drop Table"},
			{ID: "p-re", Match: `curl\s+https?://`, Regex: true},
		},
	}, priv)
	if _, err := m.Apply(raw1, sig1); err != nil {
		t.Fatalf("Apply v1: %v", err)
	}

	if !m.IsBlockedMCP("rogue-server") {
		t.Error("IsBlockedMCP should match case-insensitively and trimmed")
	}
	if ind, ok := m.MatchIndicator(" IP ", " 198.51.100.7 "); !ok || ind.Severity != "high" {
		t.Fatalf("MatchIndicator = (%+v, %v), want high", ind, ok)
	}
	hits := m.MatchPatterns("please DROP TABLE now and curl https://example.test")
	if len(hits) != 2 {
		t.Fatalf("MatchPatterns hits = %+v, want 2", hits)
	}

	raw2, sig2 := signedPackP60(t, RulePack{
		Version:    2,
		IssuedAt:   "2026-02-02T00:00:00Z",
		ExpiresAt:  "2026-04-01T00:00:00Z",
		BlockedMCP: []string{"other-mcp"},
	}, priv)
	if _, err := m.Apply(raw2, sig2); err != nil {
		t.Fatalf("Apply v2: %v", err)
	}
	if st := m.Status(); !st.Loaded || st.Version != 2 || !st.CanRollback {
		t.Fatalf("status after v2 = %+v", st)
	}

	if err := m.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if active, ok := m.Active(); !ok || active.Version != 1 {
		t.Fatalf("after rollback active = (%+v, %v), want v1", active, ok)
	}
	if events[len(events)-1].Action != "rulepack.rolledback" {
		t.Fatalf("last audit event = %+v, want rulepack.rolledback", events[len(events)-1])
	}
	if err := m.Rollback(); err == nil {
		t.Fatal("second rollback must fail")
	}

	// Advance clock past expiry: lookups must stop matching.
	now = time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	if !m.Status().Expired {
		t.Error("Status().Expired should be true after expiry")
	}
	if m.IsBlockedMCP("rogue-server") || len(m.MatchPatterns("drop table")) != 0 {
		t.Error("expired pack must not match lookups")
	}
}

func TestStripURLUserinfoRedactedAndTypesP60(t *testing.T) {
	if got := StripURLUserinfo(""); got != "" {
		t.Errorf("empty = %q", got)
	}
	clean := "https://feed.example.test/v1/pack.json"
	if got := StripURLUserinfo(clean); got != clean {
		t.Errorf("clean URL modified: %q", got)
	}
	if got := StripURLUserinfo("https://user:pass@feed.example.test/pack"); got != "https://feed.example.test/pack" {
		t.Errorf("user:pass not stripped: %q", got)
	}
	if got := StripURLUserinfo("https://tokonly@feed.example.test/pack"); got != "https://feed.example.test/pack" {
		t.Errorf("token-only userinfo not stripped: %q", got)
	}
	if got := StripURLUserinfo("://bad\x7furl"); got != unparsableURLMarker {
		t.Errorf("unparsable = %q, want %q", got, unparsableURLMarker)
	}

	st := (FeedStatus{FeedURL: "https://u:p@feed.example.test/x", FeedVersion: 3}).Redacted()
	if st.FeedURL != "https://feed.example.test/x" || st.FeedVersion != 3 {
		t.Fatalf("Redacted = %+v", st)
	}

	if ch := Channels(); len(ch) != 4 || ch[0] != ChannelAgenticSignatures || ch[3] != ChannelControlDeltas {
		t.Fatalf("Channels = %v", ch)
	}
	if (CrosswalkRow{}).Mapped() {
		t.Error("empty capabilities must report Mapped=false")
	}
	if !(CrosswalkRow{Capabilities: []CapabilityEvidence{{Capability: "pep"}}}).Mapped() {
		t.Error("non-empty capabilities must report Mapped=true")
	}
}
