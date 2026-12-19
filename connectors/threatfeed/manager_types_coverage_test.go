// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package threatfeed

import (
	"crypto/ed25519"
	"crypto/rand"
	"reflect"
	"testing"
	"time"
)

func TestChannelsAndCrosswalkRowMappedCoverage(t *testing.T) {
	wantChannels := []string{
		ChannelAgenticSignatures,
		ChannelMCPReputation,
		ChannelModelCalendar,
		ChannelControlDeltas,
	}
	if got := Channels(); !reflect.DeepEqual(got, wantChannels) {
		t.Errorf("Channels() = %v, want %v", got, wantChannels)
	}

	unmapped := CrosswalkRow{ID: "row-gap", Policy: PolicyUsage, GapNote: "no classifier"}
	if unmapped.Mapped() {
		t.Errorf("unmapped.Mapped() = true, want false")
	}
	mapped := CrosswalkRow{
		ID:           "row-ok",
		Policy:       PolicyModelDeprecation,
		Capabilities: []CapabilityEvidence{{Capability: "model catalog", Entrypoint: "connectors/azure-openai/catalog.go:1", How: "tracks retirement"}},
	}
	if !mapped.Mapped() {
		t.Errorf("mapped.Mapped() = false, want true")
	}
}

func TestRulePackValidateAndExpiredAtCoverage(t *testing.T) {
	basePack := func() RulePack {
		return RulePack{
			Schema:     RulePackSchema,
			Version:    1,
			IssuedAt:   "2026-07-01T00:00:00Z",
			ExpiresAt:  "2026-08-01T00:00:00Z",
			Indicators: []Indicator{{Type: IndicatorDomain, Value: "bad.example.test"}},
			Patterns:   []Pattern{{ID: "sig-1", Match: "ignore previous instructions"}},
		}
	}

	tests := []struct {
		name    string
		mutate  func(*RulePack)
		wantErr bool
	}{
		{name: "valid pack", mutate: func(*RulePack) {}, wantErr: false},
		{name: "unknown schema", mutate: func(p *RulePack) { p.Schema = 99 }, wantErr: true},
		{name: "zero version", mutate: func(p *RulePack) { p.Version = 0 }, wantErr: true},
		{name: "bad issued_at", mutate: func(p *RulePack) { p.IssuedAt = "not-rfc3339" }, wantErr: true},
		{name: "bad expires_at", mutate: func(p *RulePack) { p.ExpiresAt = "not-rfc3339" }, wantErr: true},
		{name: "indicator missing type", mutate: func(p *RulePack) { p.Indicators = []Indicator{{Type: " ", Value: "x"}} }, wantErr: true},
		{name: "indicator missing value", mutate: func(p *RulePack) { p.Indicators = []Indicator{{Type: IndicatorIP, Value: ""}} }, wantErr: true},
		{name: "pattern missing id", mutate: func(p *RulePack) { p.Patterns = []Pattern{{ID: "", Match: "abc"}} }, wantErr: true},
		{name: "pattern missing match", mutate: func(p *RulePack) { p.Patterns = []Pattern{{ID: "p1", Match: " "}} }, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := basePack()
			tc.mutate(&p)
			err := p.Validate()
			if tc.wantErr && err == nil {
				t.Errorf("Validate() expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Errorf("Validate() unexpected error: %v", err)
			}
		})
	}

	t.Run("ExpiredAt", func(t *testing.T) {
		now := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)
		noExp := RulePack{ExpiresAt: ""}
		if noExp.ExpiredAt(now) {
			t.Errorf("empty ExpiresAt should not be expired")
		}
		future := RulePack{ExpiresAt: "2026-08-01T00:00:00Z"}
		if future.ExpiredAt(now) {
			t.Errorf("future ExpiresAt should not be expired")
		}
		past := RulePack{ExpiresAt: "2026-07-01T00:00:00Z"}
		if !past.ExpiredAt(now) {
			t.Errorf("past ExpiresAt should be expired")
		}
		malformed := RulePack{ExpiresAt: "garbage"}
		if !malformed.ExpiredAt(now) {
			t.Errorf("malformed ExpiresAt should fail-safe as expired")
		}
	})
}

func TestVerifyRulePackAndManagerEdgeCasesCoverage(t *testing.T) {
	pub1, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub2, priv2, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	packV1 := RulePack{
		Version:    1,
		IssuedAt:   "2026-07-01T00:00:00Z",
		ExpiresAt:  "2026-09-01T00:00:00Z",
		BlockedMCP: []string{" Evil-MCP "},
		Indicators: []Indicator{{Type: IndicatorDomain, Value: "Drop.Example.Test", Severity: "high"}},
		Patterns: []Pattern{
			{ID: "sub-1", Match: "exfiltrate", Regex: false},
			{ID: "re-1", Match: `sk-[0-9]{4}`, Regex: true},
		},
	}
	rawV1, err := MarshalRulePack(packV1)
	if err != nil {
		t.Fatal(err)
	}
	sigV1 := SignRulePack(rawV1, priv2)

	t.Run("VerifyRulePack deny-closed and multi-key", func(t *testing.T) {
		if _, err := VerifyRulePack(rawV1, sigV1, nil); err == nil {
			t.Errorf("VerifyRulePack with zero keys should fail deny-closed")
		}
		// Malformed short key + unrelated key + matching key should succeed.
		got, err := VerifyRulePack(rawV1, sigV1, []ed25519.PublicKey{[]byte("short"), pub1, pub2})
		if err != nil {
			t.Fatalf("VerifyRulePack with matching second key failed: %v", err)
		}
		if got.Version != 1 {
			t.Errorf("verified version = %d, want 1", got.Version)
		}

		// Valid signature over invalid JSON should fail parsing.
		badJSON := []byte("{not-json")
		badSig := SignRulePack(badJSON, priv2)
		if _, err := VerifyRulePack(badJSON, badSig, []ed25519.PublicKey{pub2}); err == nil {
			t.Errorf("VerifyRulePack with signed invalid JSON should fail")
		}
	})

	t.Run("Manager empty state, invalid regex, audit events, and lookups", func(t *testing.T) {
		var events []RuleApplyEvent
		fixedNow := time.Date(2026, 7, 15, 0, 0, 0, 0, time.UTC)
		mgr := NewManager(
			[]ed25519.PublicKey{pub2},
			WithAuditSink(func(ev RuleApplyEvent) { events = append(events, ev) }),
			WithClock(func() time.Time { return fixedNow }),
		)

		if _, ok := mgr.Active(); ok {
			t.Errorf("empty manager Active() = true, want false")
		}
		if mgr.IsBlockedMCP("evil-mcp") {
			t.Errorf("empty manager IsBlockedMCP() = true, want false")
		}
		if _, ok := mgr.MatchIndicator(IndicatorDomain, "drop.example.test"); ok {
			t.Errorf("empty manager MatchIndicator() = true, want false")
		}
		if hits := mgr.MatchPatterns("exfiltrate"); len(hits) != 0 {
			t.Errorf("empty manager MatchPatterns() = %d, want 0", len(hits))
		}
		if err := mgr.Rollback(); err == nil {
			t.Errorf("Rollback() with no previous pack should fail")
		}

		st0 := mgr.Status()
		if st0.Loaded || st0.TrustedKeys != 1 || st0.CanRollback {
			t.Errorf("empty Status() = %+v", st0)
		}

		// Invalid regex pack is rejected before swap.
		badRegexPack := RulePack{
			Version:  1,
			IssuedAt: "2026-07-01T00:00:00Z",
			Patterns: []Pattern{{ID: "bad-re", Match: "[unclosed", Regex: true}},
		}
		rawBad, err := MarshalRulePack(badRegexPack)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.Apply(rawBad, SignRulePack(rawBad, priv2)); err == nil {
			t.Errorf("Apply() with invalid regex should fail")
		}

		res1, err := mgr.Apply(rawV1, sigV1)
		if err != nil {
			t.Fatalf("Apply(v1) error: %v", err)
		}
		if !res1.Applied || res1.Version != 1 || res1.PreviousVersion != 0 {
			t.Errorf("Apply(v1) result = %+v", res1)
		}
		if !mgr.IsBlockedMCP("evil-mcp") {
			t.Errorf("expected evil-mcp to be blocked case-insensitively")
		}
		if _, ok := mgr.MatchIndicator(" DOMAIN ", "drop.example.test"); !ok {
			t.Errorf("expected indicator match case-insensitively")
		}
		hits := mgr.MatchPatterns("attempt to EXFILTRATE key sk-1234")
		if len(hits) != 2 {
			t.Errorf("MatchPatterns() = %d hits, want 2", len(hits))
		}

		// Apply v2 then roll back to v1 and verify audit events.
		packV2 := packV1
		packV2.Version = 2
		rawV2, err := MarshalRulePack(packV2)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.Apply(rawV2, SignRulePack(rawV2, priv2)); err != nil {
			t.Fatalf("Apply(v2) error: %v", err)
		}
		if !mgr.Status().CanRollback {
			t.Errorf("Status().CanRollback = false after v2 apply")
		}
		if err := mgr.Rollback(); err != nil {
			t.Fatalf("Rollback() error: %v", err)
		}
		if len(events) != 3 || events[2].Action != "rulepack.rolledback" || events[2].Version != 1 || events[2].PreviousVersion != 2 {
			t.Errorf("audit events = %+v", events)
		}
	})
}
