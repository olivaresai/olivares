// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package governance

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

type freshnessNoClockScope struct {
	store.Scope
}

type freshnessClockScope struct {
	store.Scope
	now   model.Timestamp
	err   error
	calls int
}

func (s *freshnessClockScope) TransactionNow(_ context.Context) (model.Timestamp, error) {
	s.calls++
	return s.now, s.err
}

var _ store.TransactionClock = (*freshnessClockScope)(nil)

func TestPolicyContentRevisionCoverage(t *testing.T) {
	revA := policyContentRevision([]byte("permit(principal, action, resource);"))
	revB := policyContentRevision([]byte("permit(principal, action, resource);"))
	revC := policyContentRevision([]byte("forbid(principal, action, resource);"))
	revEmpty := policyContentRevision(nil)

	if !strings.HasPrefix(revA, "sha256:") || len(revA) != len("sha256:")+64 {
		t.Fatalf("unexpected revision format: %q", revA)
	}
	if revA != revB {
		t.Fatalf("identical content produced different revisions: %q vs %q", revA, revB)
	}
	if revA == revC || revA == revEmpty {
		t.Fatalf("distinct content collided: revA=%q revC=%q revEmpty=%q", revA, revC, revEmpty)
	}
}

func TestParseFreshnessTimeCoverage(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		field   string
		wantUTC time.Time
		wantErr string
	}{
		{
			name:    "empty string returns zero time",
			raw:     "",
			field:   colFreshRefreshedAt,
			wantUTC: time.Time{},
		},
		{
			name:    "valid UTC RFC3339Nano",
			raw:     "2026-06-15T10:30:45.123456789Z",
			field:   colFreshRefreshedAt,
			wantUTC: time.Date(2026, 6, 15, 10, 30, 45, 123456789, time.UTC),
		},
		{
			name:    "non-UTC offset normalized to UTC",
			raw:     "2026-06-15T12:30:45+02:00",
			field:   colFreshAdoptedCreated,
			wantUTC: time.Date(2026, 6, 15, 10, 30, 45, 0, time.UTC),
		},
		{
			name:    "malformed timestamp includes field name",
			raw:     "not-a-timestamp",
			field:   colFreshAdoptedCreated,
			wantErr: colFreshAdoptedCreated,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseFreshnessTime(tc.raw, tc.field)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("parseFreshnessTime(%q) = %v, want error containing %q", tc.raw, got, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %q does not mention %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseFreshnessTime(%q) unexpected error: %v", tc.raw, err)
			}
			if !got.Equal(tc.wantUTC) {
				t.Fatalf("parseFreshnessTime(%q) = %v, want %v", tc.raw, got, tc.wantUTC)
			}
			if !got.IsZero() && got.Location() != time.UTC {
				t.Fatalf("location = %v, want UTC", got.Location())
			}
		})
	}
}

func TestDecodePolicyFreshnessCoverage(t *testing.T) {
	refreshed := time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)
	adoptedAt := time.Date(2026, 7, 1, 8, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		rec     model.Record
		want    FreshnessRecord
		wantErr string
	}{
		{
			name: "empty record yields zero FreshnessRecord",
			rec:  model.Record{},
			want: FreshnessRecord{},
		},
		{
			name: "full valid record decodes all fields",
			rec: model.Record{
				colFreshRefreshedAt:     refreshed.Format(time.RFC3339Nano),
				colFreshMaxStaleness:    "45m",
				colFreshAdoptedRevision: "sha256:abcd",
				colFreshAdoptedCreated:  adoptedAt.Format(time.RFC3339Nano),
			},
			want: FreshnessRecord{
				RefreshedAt:      refreshed,
				MaxStaleness:     45 * time.Minute,
				AdoptedRevision:  "sha256:abcd",
				AdoptedCreatedAt: adoptedAt,
			},
		},
		{
			name: "invalid refreshed_at fails",
			rec: model.Record{
				colFreshRefreshedAt: "bad-time",
			},
			wantErr: colFreshRefreshedAt,
		},
		{
			name: "invalid adopted_created_at fails",
			rec: model.Record{
				colFreshAdoptedCreated: "2026/07/01",
			},
			wantErr: colFreshAdoptedCreated,
		},
		{
			name: "invalid max_staleness syntax fails",
			rec: model.Record{
				colFreshMaxStaleness: "forever",
			},
			wantErr: colFreshMaxStaleness,
		},
		{
			name: "zero max_staleness fails",
			rec: model.Record{
				colFreshMaxStaleness: "0s",
			},
			wantErr: colFreshMaxStaleness,
		},
		{
			name: "negative max_staleness fails",
			rec: model.Record{
				colFreshMaxStaleness: "-5m",
			},
			wantErr: colFreshMaxStaleness,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodePolicyFreshness(tc.rec)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("decodePolicyFreshness() = %+v, want error containing %q", got, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %q does not mention %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodePolicyFreshness() unexpected error: %v", err)
			}
			if got.MaxStaleness != tc.want.MaxStaleness ||
				got.AdoptedRevision != tc.want.AdoptedRevision ||
				!got.RefreshedAt.Equal(tc.want.RefreshedAt) ||
				!got.AdoptedCreatedAt.Equal(tc.want.AdoptedCreatedAt) {
				t.Fatalf("decodePolicyFreshness() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestValidatePolicyFreshnessAuthorityCoverage(t *testing.T) {
	adoptedPolicy := "permit(principal, action, resource);"
	rev := policyContentRevision([]byte(adoptedPolicy))
	anchorTime := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		current      FreshnessRecord
		found        bool
		adopted      string
		adoptedFound bool
		wantSigned   bool
		wantErr      string
	}{
		{
			name:         "unsigned absent record is valid",
			current:      FreshnessRecord{},
			found:        false,
			adoptedFound: false,
			wantSigned:   false,
		},
		{
			name:         "unsigned local record without staleness bound is valid",
			current:      FreshnessRecord{RefreshedAt: anchorTime},
			found:        true,
			adoptedFound: false,
			wantSigned:   false,
		},
		{
			name:         "unsigned record with staleness bound is rejected",
			current:      FreshnessRecord{RefreshedAt: anchorTime, MaxStaleness: time.Hour},
			found:        true,
			adoptedFound: false,
			wantErr:      "signed staleness bound has no adopted policy anchors",
		},
		{
			name: "complete signed adoption tuple is valid",
			current: FreshnessRecord{
				RefreshedAt:      anchorTime,
				MaxStaleness:     2 * time.Hour,
				AdoptedRevision:  rev,
				AdoptedCreatedAt: anchorTime,
			},
			found:        true,
			adopted:      adoptedPolicy,
			adoptedFound: true,
			wantSigned:   true,
		},
		{
			name:         "adopted policy without freshness row is rejected",
			current:      FreshnessRecord{},
			found:        false,
			adopted:      adoptedPolicy,
			adoptedFound: true,
			wantErr:      "adopted policy and replay anchors must be present together",
		},
		{
			name: "revision anchor without adopted policy is rejected",
			current: FreshnessRecord{
				RefreshedAt:      anchorTime,
				AdoptedRevision:  rev,
				AdoptedCreatedAt: anchorTime,
			},
			found:        true,
			adoptedFound: false,
			wantErr:      "adopted policy and replay anchors must be present together",
		},
		{
			name: "missing revision anchor is rejected",
			current: FreshnessRecord{
				RefreshedAt:      anchorTime,
				AdoptedCreatedAt: anchorTime,
			},
			found:        true,
			adopted:      adoptedPolicy,
			adoptedFound: true,
			wantErr:      "adopted policy and replay anchors must be present together",
		},
		{
			name: "missing created_at anchor is rejected",
			current: FreshnessRecord{
				RefreshedAt:     anchorTime,
				AdoptedRevision: rev,
			},
			found:        true,
			adopted:      adoptedPolicy,
			adoptedFound: true,
			wantErr:      "adopted policy and replay anchors must be present together",
		},
		{
			name: "zero refreshed_at on signed tuple is rejected",
			current: FreshnessRecord{
				AdoptedRevision:  rev,
				AdoptedCreatedAt: anchorTime,
			},
			found:        true,
			adopted:      adoptedPolicy,
			adoptedFound: true,
			wantErr:      "signed freshness clock does not equal adopted created_at",
		},
		{
			name: "mismatched refreshed_at and adopted_created_at is rejected",
			current: FreshnessRecord{
				RefreshedAt:      anchorTime.Add(time.Minute),
				AdoptedRevision:  rev,
				AdoptedCreatedAt: anchorTime,
			},
			found:        true,
			adopted:      adoptedPolicy,
			adoptedFound: true,
			wantErr:      "signed freshness clock does not equal adopted created_at",
		},
		{
			name: "tampered adopted policy content fails revision check",
			current: FreshnessRecord{
				RefreshedAt:      anchorTime,
				AdoptedRevision:  rev,
				AdoptedCreatedAt: anchorTime,
			},
			found:        true,
			adopted:      "forbid(principal, action, resource);",
			adoptedFound: true,
			wantErr:      "active adopted policy does not match its revision anchor",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			signed, err := validatePolicyFreshnessAuthority(tc.current, tc.found, tc.adopted, tc.adoptedFound)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("validatePolicyFreshnessAuthority() signed=%v err=nil, want error containing %q", signed, tc.wantErr)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %q does not contain %q", err.Error(), tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("validatePolicyFreshnessAuthority() unexpected error: %v", err)
			}
			if signed != tc.wantSigned {
				t.Fatalf("signed = %v, want %v", signed, tc.wantSigned)
			}
		})
	}
}

func TestSampleAndPersistLocalPolicyFreshnessCoverage(t *testing.T) {
	baseTime := time.Date(2026, 9, 1, 9, 15, 0, 0, time.UTC)
	dbTime := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)

	t.Run("signed authority returns verbatim without calling transaction clock or persisting", func(t *testing.T) {
		sc := &freshnessClockScope{now: model.NewTimestamp(dbTime)}
		in := FreshnessRecord{
			RefreshedAt:      baseTime,
			MaxStaleness:     time.Hour,
			AdoptedRevision:  "sha256:1234",
			AdoptedCreatedAt: baseTime,
		}
		got, err := sampleLocalPolicyFreshness(context.Background(), sc, in, true)
		if err != nil {
			t.Fatalf("sampleLocalPolicyFreshness() unexpected error: %v", err)
		}
		if !got.RefreshedAt.Equal(baseTime) || got.AdoptedRevision != in.AdoptedRevision {
			t.Fatalf("got = %+v, want verbatim %+v", got, in)
		}
		if sc.calls != 0 {
			t.Fatalf("TransactionNow calls = %d, want 0 for signed authority", sc.calls)
		}
		if err := persistSampledLocalPolicyFreshness(context.Background(), sc, got, true); err != nil {
			t.Fatalf("persistSampledLocalPolicyFreshness(signed=true) unexpected error: %v", err)
		}
	})

	t.Run("unsigned scope without TransactionClock fails closed", func(t *testing.T) {
		_, err := sampleLocalPolicyFreshness(context.Background(), freshnessNoClockScope{}, FreshnessRecord{}, false)
		if err == nil || !strings.Contains(err.Error(), "authoritative transaction clock") {
			t.Fatalf("err = %v, want missing transaction clock error", err)
		}
	})

	t.Run("unsigned transaction clock error propagates", func(t *testing.T) {
		clockErr := errors.New("db clock unavailable")
		sc := &freshnessClockScope{err: clockErr}
		_, err := sampleLocalPolicyFreshness(context.Background(), sc, FreshnessRecord{}, false)
		if !errors.Is(err, clockErr) {
			t.Fatalf("err = %v, want wrapped %v", err, clockErr)
		}
	})

	t.Run("unsigned zero transaction clock timestamp fails closed", func(t *testing.T) {
		sc := &freshnessClockScope{now: model.Timestamp{}}
		_, err := sampleLocalPolicyFreshness(context.Background(), sc, FreshnessRecord{}, false)
		if err == nil || !strings.Contains(err.Error(), "returned zero") {
			t.Fatalf("err = %v, want zero timestamp error", err)
		}
	})

	t.Run("unsigned valid transaction clock updates RefreshedAt", func(t *testing.T) {
		sc := &freshnessClockScope{now: model.NewTimestamp(dbTime)}
		got, err := sampleLocalPolicyFreshness(context.Background(), sc, FreshnessRecord{RefreshedAt: baseTime}, false)
		if err != nil {
			t.Fatalf("sampleLocalPolicyFreshness() unexpected error: %v", err)
		}
		if !got.RefreshedAt.Equal(dbTime) {
			t.Fatalf("RefreshedAt = %v, want %v", got.RefreshedAt, dbTime)
		}
		if sc.calls != 1 {
			t.Fatalf("TransactionNow calls = %d, want 1", sc.calls)
		}
	})
}
