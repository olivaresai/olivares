// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package interop

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestRequiresConformanceJobAllLevelsAndEdgeInputsP67(t *testing.T) {
	cases := []struct {
		level string
		want  bool
	}{
		{level: VerificationFixtureOnly, want: false},
		{level: VerificationConformanceDefined, want: true},
		{level: VerificationContinuouslyVerified, want: true},
		{level: "", want: false},
		{level: " " + VerificationConformanceDefined, want: false},
		{level: VerificationContinuouslyVerified + " ", want: false},
		{level: strings.ToUpper(VerificationConformanceDefined), want: false},
		{level: "unknown-level", want: false},
	}

	for _, tc := range cases {
		if got := RequiresConformanceJob(tc.level); got != tc.want {
			t.Errorf("RequiresConformanceJob(%q) = %v, want %v", tc.level, got, tc.want)
		}
	}
}

func TestLoadReturnsFreshCopyPreventingMutationLeakP67(t *testing.T) {
	first, err := Load()
	if err != nil {
		t.Fatalf("first Load: %v", err)
	}
	if len(first.Entries) == 0 {
		t.Fatal("expected at least one matrix entry")
	}

	origNote := first.Note
	origSLA := first.Policy.DeprecationSLADays
	origConnector := first.Entries[0].Connector

	first.Note = "mutated-note"
	first.Policy.DeprecationSLADays = -1
	first.Policy.Badges["injected"] = "should-not-persist"
	first.Entries[0].Connector = "mutated-connector"
	if len(first.Entries[0].AuthModes) > 0 {
		first.Entries[0].AuthModes[0] = "mutated-auth"
	}

	second, err := Load()
	if err != nil {
		t.Fatalf("second Load: %v", err)
	}
	if second.Note != origNote {
		t.Errorf("Load note leaked mutation: got %q, want %q", second.Note, origNote)
	}
	if second.Policy.DeprecationSLADays != origSLA {
		t.Errorf("Load SLA leaked mutation: got %d, want %d", second.Policy.DeprecationSLADays, origSLA)
	}
	if _, exists := second.Policy.Badges["injected"]; exists {
		t.Error("Load badges map leaked mutation")
	}
	if second.Entries[0].Connector != origConnector {
		t.Errorf("Load entries leaked mutation: got %q, want %q", second.Entries[0].Connector, origConnector)
	}
}

func TestLoadEmbeddedEntriesMatchDeclaredBadgesAndConformanceP67(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(m.Entries) == 0 {
		t.Fatal("matrix entries must not be empty")
	}

	for _, e := range m.Entries {
		if _, ok := m.Policy.Badges[e.Verification]; !ok {
			t.Errorf("entry %q verification %q not defined in policy.badges", e.Connector, e.Verification)
		}
		if RequiresConformanceJob(e.Verification) {
			if e.Conformance == nil {
				t.Errorf("entry %q with verification %q must have conformance metadata", e.Connector, e.Verification)
				continue
			}
			if strings.TrimSpace(e.Conformance.Type) == "" {
				t.Errorf("entry %q conformance.type must not be empty", e.Connector)
			}
			if strings.TrimSpace(e.Conformance.Job) == "" {
				t.Errorf("entry %q conformance.job must not be empty", e.Connector)
			}
		} else {
			if e.Conformance != nil {
				t.Errorf("entry %q with verification %q must not declare conformance metadata", e.Connector, e.Verification)
			}
			if e.LastVerified != nil {
				t.Errorf("entry %q with verification %q must not declare last_verified", e.Connector, e.Verification)
			}
		}
	}
}

func TestMatrixJSONRoundTripPreservesAllFieldsP67(t *testing.T) {
	verifiedDate := "2026-11-18"
	want := Matrix{
		Note: "Qualification matrix round-trip fixture",
		Policy: Policy{
			DeprecationSLADays: 90,
			Breakage:           "Downgrade on failure",
			Badges: map[string]string{
				VerificationFixtureOnly:          "fixtures only",
				VerificationConformanceDefined:   "job defined",
				VerificationContinuouslyVerified: "verified live",
			},
		},
		Entries: []Entry{
			{
				Connector:    "example-live",
				Surface:      "HTTP discovery",
				Vendor:       "Example Vendor",
				APIVersion:   "v1",
				AuthModes:    []string{"bearer", "mtls"},
				CloudLimits:  "none",
				Tier:         "tier1",
				Verification: VerificationContinuouslyVerified,
				Conformance: &Conformance{
					Type: "reference-server",
					Env:  []string{"EXAMPLE_CONFORMANCE_URL"},
					Job:  "go test -tags integration -run TestConformanceExample ./connectors/example",
				},
				LastVerified: &verifiedDate,
			},
			{
				Connector:    "example-fixture",
				Surface:      "Webhook output",
				Vendor:       "Example Vendor",
				APIVersion:   "v2",
				AuthModes:    []string{"webhook"},
				CloudLimits:  "example.invalid",
				Tier:         "tier2",
				Verification: VerificationFixtureOnly,
			},
		},
	}

	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var got Matrix
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round-trip mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestLoadConcurrentCallsDeterministicP67(t *testing.T) {
	baseline, err := Load()
	if err != nil {
		t.Fatalf("baseline Load: %v", err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				got, err := Load()
				if err != nil {
					t.Errorf("concurrent Load failed: %v", err)
					return
				}
				if !reflect.DeepEqual(got, baseline) {
					t.Errorf("concurrent Load diverged from baseline")
					return
				}
			}
		}()
	}
	wg.Wait()
}
