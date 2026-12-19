// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package admission_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/admission"
	"github.com/olivaresai/olivares/core/model"
	"github.com/olivaresai/olivares/core/store"
)

func TestParseUnreachablePosture(t *testing.T) {
	cases := []struct {
		in   string
		want admission.UnreachablePosture
	}{
		{in: "", want: admission.UnreachableDeny},
		{in: "   ", want: admission.UnreachableDeny},
		{in: "deny", want: admission.UnreachableDeny},
		{in: "DENY", want: admission.UnreachableDeny},
		{in: "  Deny\t", want: admission.UnreachableDeny},
		{in: "allow", want: admission.UnreachableAllow},
		{in: "ALLOW", want: admission.UnreachableAllow},
		{in: "  Allow\n", want: admission.UnreachableAllow},
		// Unknown or mistyped values must fail closed to deny.
		{in: "open", want: admission.UnreachableDeny},
		{in: "fail-open", want: admission.UnreachableDeny},
		{in: "yes", want: admission.UnreachableDeny},
		{in: "allow_all", want: admission.UnreachableDeny},
	}
	for _, tc := range cases {
		if got := admission.ParseUnreachablePosture(tc.in); got != tc.want {
			t.Errorf("ParseUnreachablePosture(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseSpendLimitID(t *testing.T) {
	cases := []struct {
		name    string
		wire    string
		wantID  model.ID
		wantErr error
	}{
		{
			name:   "valid lowercase uuid",
			wire:   "spl_11111111-2222-3333-4444-555555555555",
			wantID: model.ID("11111111-2222-3333-4444-555555555555"),
		},
		{
			name:   "valid uppercase uuid canonicalized",
			wire:   "spl_11111111-2222-3333-4444-55555555555A",
			wantID: model.ID("11111111-2222-3333-4444-55555555555a"),
		},
		{
			name:    "empty string",
			wire:    "",
			wantErr: store.ErrNotFound,
		},
		{
			name:    "prefix only",
			wire:    "spl_",
			wantErr: store.ErrNotFound,
		},
		{
			name:    "missing prefix",
			wire:    "11111111-2222-3333-4444-555555555555",
			wantErr: store.ErrNotFound,
		},
		{
			name:    "wrong prefix",
			wire:    "sl_11111111-2222-3333-4444-555555555555",
			wantErr: store.ErrNotFound,
		},
		{
			name:    "leading whitespace",
			wire:    " spl_11111111-2222-3333-4444-555555555555",
			wantErr: store.ErrNotFound,
		},
		{
			name:    "malformed uuid",
			wire:    "spl_not-a-valid-uuid",
			wantErr: store.ErrNotFound,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := admission.ParseSpendLimitID(tc.wire)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("ParseSpendLimitID(%q) err = %v, want %v", tc.wire, err, tc.wantErr)
				}
				if got != "" {
					t.Fatalf("ParseSpendLimitID(%q) id = %q, want empty", tc.wire, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseSpendLimitID(%q) unexpected err = %v", tc.wire, err)
			}
			if got != tc.wantID {
				t.Fatalf("ParseSpendLimitID(%q) = %q, want %q", tc.wire, got, tc.wantID)
			}
		})
	}
}

func TestNormalizeEffectivePeriods(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{name: "nil defaults to all three", in: nil, want: []string{"daily", "weekly", "monthly"}},
		{name: "empty defaults to all three", in: []string{}, want: []string{"daily", "weekly", "monthly"}},
		{name: "single daily", in: []string{"daily"}, want: []string{"daily"}},
		{name: "single weekly", in: []string{"weekly"}, want: []string{"weekly"}},
		{name: "single monthly", in: []string{"monthly"}, want: []string{"monthly"}},
		{
			name: "deduplicates preserving first-seen order",
			in:   []string{"monthly", "daily", "monthly", "weekly", "daily"},
			want: []string{"monthly", "daily", "weekly"},
		},
		{name: "rejects empty element", in: []string{""}, wantErr: true},
		{name: "rejects unknown period", in: []string{"hourly"}, wantErr: true},
		{name: "rejects uppercase period", in: []string{"DAILY"}, wantErr: true},
		{name: "rejects whitespace-padded period", in: []string{" daily "}, wantErr: true},
		{name: "rejects mixed valid and invalid", in: []string{"daily", "quarterly"}, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := admission.NormalizeEffectivePeriods(tc.in)
			if tc.wantErr {
				if !errors.Is(err, admission.ErrInvalidSpendLimit) {
					t.Fatalf("err = %v, want wrapping ErrInvalidSpendLimit", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err = %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestEncodeAndDecodeSpendPage(t *testing.T) {
	if got, err := admission.DecodeSpendPage(""); err != nil || got != 0 {
		t.Fatalf("DecodeSpendPage(\"\") = %d, %v; want 0, nil", got, err)
	}

	for _, idx := range []int{0, 1, 7, 50, 1000, 999999} {
		tok := admission.EncodeSpendPage(idx)
		if tok == "" {
			t.Fatalf("EncodeSpendPage(%d) returned empty token", idx)
		}
		got, err := admission.DecodeSpendPage(tok)
		if err != nil {
			t.Fatalf("DecodeSpendPage(%q) for %d: %v", tok, idx, err)
		}
		if got != idx {
			t.Fatalf("round-trip %d -> %q -> %d", idx, tok, got)
		}
	}

	badTokens := []struct {
		name  string
		token string
	}{
		{name: "invalid base64", token: "!!!not-base64!!!"},
		{name: "padded base64 rejected by RawURL", token: base64.URLEncoding.EncodeToString([]byte("1"))},
		{name: "non-numeric payload", token: base64.RawURLEncoding.EncodeToString([]byte("abc"))},
		{name: "float payload", token: base64.RawURLEncoding.EncodeToString([]byte("1.5"))},
		{name: "negative offset -1", token: base64.RawURLEncoding.EncodeToString([]byte("-1"))},
		{name: "negative offset -42", token: base64.RawURLEncoding.EncodeToString([]byte("-42"))},
	}
	for _, tc := range badTokens {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := admission.DecodeSpendPage(tc.token); err == nil {
				t.Fatalf("DecodeSpendPage(%q) succeeded, want error", tc.token)
			}
		})
	}
}

func TestValidateEffectiveOptions(t *testing.T) {
	cases := []struct {
		name    string
		opts    admission.SpendLimitEffectiveOptions
		want    []string
		wantErr bool
	}{
		{
			name: "default periods with min limit",
			opts: admission.SpendLimitEffectiveOptions{Limit: 1},
			want: []string{"daily", "weekly", "monthly"},
		},
		{
			name: "default periods with max limit",
			opts: admission.SpendLimitEffectiveOptions{Limit: 1000},
			want: []string{"daily", "weekly", "monthly"},
		},
		{
			name: "spend_desc with single period",
			opts: admission.SpendLimitEffectiveOptions{Periods: []string{"weekly"}, Sort: "spend_desc", Limit: 25},
			want: []string{"weekly"},
		},
		{
			name: "spend_desc with duplicated single period",
			opts: admission.SpendLimitEffectiveOptions{Periods: []string{"daily", "daily"}, Sort: "spend_desc", Limit: 10},
			want: []string{"daily"},
		},
		{
			name:    "limit zero rejected",
			opts:    admission.SpendLimitEffectiveOptions{Limit: 0},
			wantErr: true,
		},
		{
			name:    "negative limit rejected",
			opts:    admission.SpendLimitEffectiveOptions{Limit: -5},
			wantErr: true,
		},
		{
			name:    "limit above 1000 rejected",
			opts:    admission.SpendLimitEffectiveOptions{Limit: 1001},
			wantErr: true,
		},
		{
			name:    "unknown sort rejected",
			opts:    admission.SpendLimitEffectiveOptions{Periods: []string{"daily"}, Sort: "spend_asc", Limit: 10},
			wantErr: true,
		},
		{
			name:    "spend_desc with omitted periods rejected",
			opts:    admission.SpendLimitEffectiveOptions{Sort: "spend_desc", Limit: 10},
			wantErr: true,
		},
		{
			name:    "spend_desc with two periods rejected",
			opts:    admission.SpendLimitEffectiveOptions{Periods: []string{"daily", "monthly"}, Sort: "spend_desc", Limit: 10},
			wantErr: true,
		},
		{
			name:    "invalid period rejected",
			opts:    admission.SpendLimitEffectiveOptions{Periods: []string{"yearly"}, Limit: 10},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := admission.ValidateEffectiveOptions(tc.opts)
			if tc.wantErr {
				if !errors.Is(err, admission.ErrInvalidSpendLimit) {
					t.Fatalf("err = %v, want ErrInvalidSpendLimit", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err = %v", err)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("periods = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSpendLimitPageSizeError(t *testing.T) {
	err := admission.SpendLimitPageSizeError()
	if !errors.Is(err, admission.ErrInvalidSpendLimit) {
		t.Fatalf("SpendLimitPageSizeError = %v, want wrapping ErrInvalidSpendLimit", err)
	}
	if !strings.Contains(err.Error(), "1000") {
		t.Fatalf("unexpected message: %q", err.Error())
	}
}

func TestPageSpendPrincipals(t *testing.T) {
	t.Run("empty list", func(t *testing.T) {
		got, next, err := admission.PageSpendPrincipals(nil, "", 10)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if len(got) != 0 || next != "" {
			t.Fatalf("got = %v, next = %q; want empty, \"\"", got, next)
		}
	})

	t.Run("single exact page", func(t *testing.T) {
		actors := []string{"u1", "u2", "u3"}
		got, next, err := admission.PageSpendPrincipals(actors, "", 3)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !slices.Equal(got, actors) || next != "" {
			t.Fatalf("got = %v, next = %q; want %v, \"\"", got, next, actors)
		}
	})

	t.Run("full multi-page traversal", func(t *testing.T) {
		actors := []string{"u1", "u2", "u3", "u4", "u5"}
		var collected []string
		page := ""
		pages := 0
		for {
			chunk, next, err := admission.PageSpendPrincipals(actors, page, 2)
			if err != nil {
				t.Fatalf("page %d (%q): %v", pages, page, err)
			}
			collected = append(collected, chunk...)
			pages++
			if next == "" {
				break
			}
			page = next
			if pages > len(actors)+1 {
				t.Fatal("pagination did not terminate")
			}
		}
		if pages != 3 {
			t.Fatalf("pages = %d, want 3", pages)
		}
		if !slices.Equal(collected, actors) {
			t.Fatalf("collected = %v, want %v", collected, actors)
		}
	})

	t.Run("start equal to length returns empty terminal page", func(t *testing.T) {
		actors := []string{"u1", "u2"}
		got, next, err := admission.PageSpendPrincipals(actors, admission.EncodeSpendPage(2), 5)
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if len(got) != 0 || next != "" {
			t.Fatalf("got = %v, next = %q; want empty, \"\"", got, next)
		}
	})

	t.Run("invalid and out-of-range tokens rejected", func(t *testing.T) {
		actors := []string{"u1", "u2"}
		for _, bad := range []string{
			admission.EncodeSpendPage(3),
			admission.EncodeSpendPage(100),
			"not-valid-base64!",
			base64.RawURLEncoding.EncodeToString([]byte("-1")),
		} {
			if _, _, err := admission.PageSpendPrincipals(actors, bad, 2); !errors.Is(err, admission.ErrInvalidSpendLimit) {
				t.Errorf("PageSpendPrincipals(%q) err = %v, want ErrInvalidSpendLimit", bad, err)
			}
		}
	})
}

func TestWireContractsAndJSONTags(t *testing.T) {
	if admission.AdmissionScopeSessionLaunch != "session_launch" ||
		admission.AdmissionScopeModelGateway != "model_gateway" ||
		admission.AdmissionScopeScheduledJob != "scheduled_job" {
		t.Fatal("unexpected admission scope constants")
	}
	if admission.PermBudgetAdmin != "finops:budget:admin" {
		t.Fatalf("PermBudgetAdmin = %q", admission.PermBudgetAdmin)
	}
	if !strings.Contains(admission.ErrNotInEdition.Error(), "Olivares AI Business") {
		t.Fatalf("ErrNotInEdition = %q, must name Olivares AI Business", admission.ErrNotInEdition.Error())
	}

	dims := admission.SpendDims{
		ProviderRef:    "openai",
		ModelRef:       "gpt-5",
		AgentRef:       "agent-1",
		SessionRef:     "sess-1",
		Team:           "platform",
		Project:        "core",
		WorkspaceRef:   "ws-1",
		APIKeyRef:      "key-1",
		ServiceTier:    "priority",
		ContextWindow:  "128k",
		InferenceGeo:   "eu",
		Gateway:        "apps",
		CostType:       "tokens",
		IdentityRef:    "spiffe://org/agent-1",
		RoutineRef:     "routine-1",
		CostCenterRef:  "cc-42",
		UserGroupRefs:  []string{"grp-eng"},
		AgentGroupRefs: []string{"ag-ci"},
	}
	raw, err := json.Marshal(dims)
	if err != nil {
		t.Fatalf("marshal SpendDims: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal SpendDims map: %v", err)
	}
	for _, key := range []string{
		"provider_ref", "model_ref", "agent_ref", "session_ref", "team", "project",
		"workspace_ref", "api_key_ref", "service_tier", "context_window", "inference_geo",
		"gateway", "cost_type", "identity_ref", "routine_ref", "cost_center_ref",
		"user_group_refs", "agent_group_refs",
	} {
		if _, ok := m[key]; !ok {
			t.Errorf("SpendDims JSON missing snake_case key %q", key)
		}
	}
	var roundTrip admission.SpendDims
	if err := json.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("unmarshal SpendDims: %v", err)
	}
	if !reflect.DeepEqual(roundTrip, dims) {
		t.Fatalf("SpendDims round-trip mismatch:\n got: %#v\nwant: %#v", roundTrip, dims)
	}

	amt := "5000"
	spec := admission.SpendLimitSpec{
		Scope:    admission.SpendLimitScope{Type: "user", UserID: "u-1"},
		Amount:   &amt,
		Currency: "USD",
		Period:   "monthly",
	}
	specRaw, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal SpendLimitSpec: %v", err)
	}
	var specOut admission.SpendLimitSpec
	if err := json.Unmarshal(specRaw, &specOut); err != nil {
		t.Fatalf("unmarshal SpendLimitSpec: %v", err)
	}
	if specOut.Amount == nil || *specOut.Amount != "5000" || specOut.Scope.UserID != "u-1" {
		t.Fatalf("SpendLimitSpec round-trip mismatch: %#v", specOut)
	}

	unlimited := admission.SpendLimitSpec{
		Scope:  admission.SpendLimitScope{Type: "org"},
		Amount: nil,
		Period: "daily",
	}
	unlimRaw, err := json.Marshal(unlimited)
	if err != nil {
		t.Fatalf("marshal unlimited SpendLimitSpec: %v", err)
	}
	if !strings.Contains(string(unlimRaw), `"amount":null`) {
		t.Fatalf("unlimited spec JSON = %s, want explicit null amount", unlimRaw)
	}
}
