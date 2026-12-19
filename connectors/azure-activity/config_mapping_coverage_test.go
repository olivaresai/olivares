// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package azureactivity

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/olivaresai/olivares/connectors/internal/identity"
	"github.com/olivaresai/olivares/connectors/internal/redact"
	"github.com/olivaresai/olivares/sdk"
	"github.com/olivaresai/olivares/sdk/model"
)

func TestLoadConfigDefaultsAndClamping(t *testing.T) {
	client := &http.Client{}

	t.Run("defaults_offline", func(t *testing.T) {
		cfg, err := loadConfig(sdk.Config{}, client)
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if cfg.tokens != nil {
			t.Fatalf("expected nil tokenSource when offline, got %T", cfg.tokens)
		}
		if !cfg.enableInventory || !cfg.enableActivity || cfg.enableRAI {
			t.Fatalf("flags = inv:%v act:%v rai:%v, want true/true/false", cfg.enableInventory, cfg.enableActivity, cfg.enableRAI)
		}
		if cfg.raiAPIVersion != defaultRAIAPIVersion {
			t.Fatalf("raiAPIVersion = %q, want %q", cfg.raiAPIVersion, defaultRAIAPIVersion)
		}
		if cfg.managementEndpoint != defaultManagementEndpoint {
			t.Fatalf("managementEndpoint = %q, want %q", cfg.managementEndpoint, defaultManagementEndpoint)
		}
		if cfg.lookback != defaultLookback || cfg.maxEvents != defaultMaxEvents || cfg.maxPages != defaultMaxPages || cfg.timeout != defaultTimeout {
			t.Fatalf("unexpected defaults: lookback=%v maxEvents=%d maxPages=%d timeout=%v", cfg.lookback, cfg.maxEvents, cfg.maxPages, cfg.timeout)
		}
	})

	t.Run("clamps_and_non_positive_fallbacks", func(t *testing.T) {
		cfg, err := loadConfig(sdk.Config{Settings: map[string]string{
			cfgLookback:           "-5m",
			cfgMaxEvents:          "0",
			cfgMaxPages:           "999",
			cfgTimeout:            "0s",
			cfgEnableRAI:          "true",
			cfgRAIAPIVersion:      " 2025-01-01 ",
			cfgManagementEndpoint: " https://arm.local ",
			cfgSubscriptions:      " sub-a , , sub-b ",
		}}, client)
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if cfg.lookback != defaultLookback {
			t.Fatalf("lookback = %v, want default %v", cfg.lookback, defaultLookback)
		}
		if cfg.maxEvents != defaultMaxEvents {
			t.Fatalf("maxEvents = %d, want default %d", cfg.maxEvents, defaultMaxEvents)
		}
		if cfg.maxPages != maximumPages {
			t.Fatalf("maxPages = %d, want clamped %d", cfg.maxPages, maximumPages)
		}
		if cfg.timeout != defaultTimeout {
			t.Fatalf("timeout = %v, want default %v", cfg.timeout, defaultTimeout)
		}
		if !cfg.enableRAI || cfg.raiAPIVersion != "2025-01-01" || cfg.managementEndpoint != "https://arm.local" {
			t.Fatalf("overrides not applied: rai=%v ver=%q ep=%q", cfg.enableRAI, cfg.raiAPIVersion, cfg.managementEndpoint)
		}
		wantSubs := []string{"sub-a", "sub-b"}
		if !reflect.DeepEqual(cfg.subscriptions, wantSubs) {
			t.Fatalf("subscriptions = %v, want %v", cfg.subscriptions, wantSubs)
		}
	})

	t.Run("non_positive_max_pages_falls_back", func(t *testing.T) {
		cfg, err := loadConfig(sdk.Config{Settings: map[string]string{cfgMaxPages: "-3"}}, client)
		if err != nil {
			t.Fatalf("loadConfig: %v", err)
		}
		if cfg.maxPages != defaultMaxPages {
			t.Fatalf("maxPages = %d, want default %d", cfg.maxPages, defaultMaxPages)
		}
	})
}

func TestResolveTokenSourceModes(t *testing.T) {
	client := &http.Client{}

	t.Run("static_token_takes_precedence", func(t *testing.T) {
		ts := resolveTokenSource(sdk.Config{Settings: map[string]string{
			cfgAccessToken:  "  static-tok  ",
			cfgTenantID:     "t1",
			cfgClientID:     "c1",
			cfgClientSecret: "s1",
		}}, client)
		if _, ok := ts.(staticTokenSource); !ok {
			t.Fatalf("got %T, want staticTokenSource", ts)
		}
		tok, err := ts.token(context.Background())
		if err != nil || tok != "static-tok" {
			t.Fatalf("token = %q, err = %v; want static-tok", tok, err)
		}
	})

	t.Run("client_credentials_with_tenant", func(t *testing.T) {
		ts := resolveTokenSource(sdk.Config{Settings: map[string]string{
			cfgTenantID:     "tenant-1",
			cfgClientID:     "client-1",
			cfgClientSecret: "secret-1",
		}}, client)
		if _, ok := ts.(*ccTokenSource); !ok {
			t.Fatalf("got %T, want *ccTokenSource", ts)
		}
	})

	t.Run("client_credentials_with_token_url_override", func(t *testing.T) {
		ts := resolveTokenSource(sdk.Config{Settings: map[string]string{
			cfgOAuthTokenURL: "https://auth.example.test/token",
			cfgClientID:      "client-1",
			cfgClientSecret:  "secret-1",
		}}, client)
		if _, ok := ts.(*ccTokenSource); !ok {
			t.Fatalf("got %T, want *ccTokenSource", ts)
		}
	})

	t.Run("partial_credentials_offline", func(t *testing.T) {
		cases := []map[string]string{
			{cfgTenantID: "t1", cfgClientID: "c1"},
			{cfgClientID: "c1", cfgClientSecret: "s1"},
			{cfgTenantID: "t1", cfgClientSecret: "s1"},
		}
		for i, settings := range cases {
			if ts := resolveTokenSource(sdk.Config{Settings: settings}, client); ts != nil {
				t.Fatalf("case %d: got %T, want nil", i, ts)
			}
		}
	})
}

func TestConfigStringHelpers(t *testing.T) {
	if got := firstNonEmpty("", "first", "second"); got != "first" {
		t.Fatalf("firstNonEmpty = %q, want first", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty all empty = %q, want empty", got)
	}

	gotCSV := splitCSV(" a , , b,c , ")
	wantCSV := []string{"a", "b", "c"}
	if !reflect.DeepEqual(gotCSV, wantCSV) {
		t.Fatalf("splitCSV = %v, want %v", gotCSV, wantCSV)
	}
	if got := splitCSV(" , , "); len(got) != 0 {
		t.Fatalf("splitCSV blank = %v, want empty", got)
	}
}

func TestMappingHelpers(t *testing.T) {
	t.Run("classifyOperation", func(t *testing.T) {
		cases := []struct {
			op   string
			want model.AccessMode
		}{
			{"Microsoft.Compute/virtualMachines/read", model.ModeRead},
			{"Microsoft.Compute/virtualMachines/READ ", model.ModeRead},
			{"Microsoft.Compute/virtualMachines/write", model.ModeWrite},
			{"Microsoft.Compute/virtualMachines/delete", model.ModeWrite},
			{"Microsoft.Storage/storageAccounts/listKeys/action", model.ModeUnknown},
			{"read", model.ModeRead},
			{"", model.ModeUnknown},
		}
		for _, tc := range cases {
			if got := classifyOperation(tc.op); got != tc.want {
				t.Errorf("classifyOperation(%q) = %q, want %q", tc.op, got, tc.want)
			}
		}
	})

	t.Run("providerOf", func(t *testing.T) {
		cases := []struct {
			provider string
			op       string
			want     string
		}{
			{" Microsoft.KeyVault ", "Microsoft.Compute/vm/read", "Microsoft.KeyVault"},
			{"", "Microsoft.Compute/virtualMachines/write", "Microsoft.Compute"},
			{"  ", "bareOperation", "bareOperation"},
		}
		for _, tc := range cases {
			if got := providerOf(tc.provider, tc.op); got != tc.want {
				t.Errorf("providerOf(%q, %q) = %q, want %q", tc.provider, tc.op, got, tc.want)
			}
		}
	})

	t.Run("statusSucceeded", func(t *testing.T) {
		cases := []struct {
			status string
			want   bool
		}{
			{"Succeeded", true},
			{" succeeded ", true},
			{"Started", false},
			{"Failed", false},
			{"", false},
		}
		for _, tc := range cases {
			if got := statusSucceeded(tc.status); got != tc.want {
				t.Errorf("statusSucceeded(%q) = %v, want %v", tc.status, got, tc.want)
			}
		}
	})

	t.Run("edges_and_findings", func(t *testing.T) {
		at := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
		ie := inventoryEdge(originTenant, "tenant-1", resSubscription, "sub-1", at)
		if ie.Source != signalAzure || ie.Mode != model.ModeUnknown || ie.Confidence != model.ConfidenceAttributed || !ie.ObservedAt.Equal(at) {
			t.Fatalf("unexpected inventoryEdge: %+v", ie)
		}

		shared := identity.ParseSharedAccounts("pooled@corp.test")
		ae := activityEdge("pooled@corp.test", "Microsoft.Compute/vm/write", "Microsoft.Compute", model.ModeWrite, confidenceFor(shared, "pooled@corp.test"), at)
		if ae.OriginKind != identity.OriginKind || ae.ResourceKind != resAzureAPI || ae.Source != signalAzureActivity || ae.Confidence != model.ConfidenceApproximate {
			t.Fatalf("unexpected activityEdge: %+v", ae)
		}

		hf := healthFinding(subjectActivity, "tenant-1", "activity failed", errors.New("secret-url-error"), at)
		if hf.Kind != "health" || hf.Severity != model.SeverityMedium || hf.DetailHash != redact.Hash("secret-url-error") {
			t.Fatalf("unexpected healthFinding: %+v", hf)
		}
		if strings.Contains(hf.Title, "secret-url-error") {
			t.Fatalf("healthFinding leaked error text in title: %q", hf.Title)
		}

		cf := coverageFinding(subjectInventory, "tenant-1", "partial inventory", at)
		if cf.Kind != "health" || cf.Severity != model.SeverityLow || cf.DetailHash != "" {
			t.Fatalf("unexpected coverageFinding: %+v", cf)
		}
	})
}

func TestAuditHelpersAndMapEvent(t *testing.T) {
	t.Run("callerOf_precedence", func(t *testing.T) {
		ev := activityEvent{
			Caller: "user@example.test",
			Claims: map[string]string{
				oidClaim: "oid-123",
				"appid":  "app-456",
			},
		}
		if got := callerOf(ev); got != "oid-123" {
			t.Fatalf("callerOf = %q, want oid-123", got)
		}
		delete(ev.Claims, oidClaim)
		if got := callerOf(ev); got != "app-456" {
			t.Fatalf("callerOf = %q, want app-456", got)
		}
		delete(ev.Claims, "appid")
		if got := callerOf(ev); got != "user@example.test" {
			t.Fatalf("callerOf = %q, want user@example.test", got)
		}
		ev.Caller = "   "
		if got := callerOf(ev); got != "" {
			t.Fatalf("callerOf = %q, want empty", got)
		}
	})

	t.Run("parseTime", func(t *testing.T) {
		if ts, ok := parseTime(" 2026-07-01T12:30:00.123456Z "); !ok || ts.Location() != time.UTC || ts.Nanosecond() != 123456000 {
			t.Fatalf("RFC3339Nano parse failed: ts=%v ok=%v", ts, ok)
		}
		if ts, ok := parseTime("2026-07-01T14:30:00+02:00"); !ok || ts.Hour() != 12 || ts.Location() != time.UTC {
			t.Fatalf("RFC3339 UTC conversion failed: ts=%v ok=%v", ts, ok)
		}
		if _, ok := parseTime("not-a-timestamp"); ok {
			t.Fatal("expected parseTime to fail on invalid input")
		}
	})

	t.Run("mapEvent_paths", func(t *testing.T) {
		src := &Source{cfg: config{shared: identity.ParseSharedAccounts("oid-shared")}}

		valid := activityEvent{
			EventTimestamp:       "2026-07-01T12:00:00Z",
			OperationName:        localizedValue{Value: "Microsoft.Storage/storageAccounts/write"},
			ResourceProviderName: localizedValue{Value: ""},
			Status:               localizedValue{Value: "Succeeded"},
			Claims:               map[string]string{oidClaim: "oid-shared"},
		}
		edge, ok := src.mapEvent(valid)
		if !ok {
			t.Fatal("expected valid event to map")
		}
		if edge.OriginRef != "oid-shared" || edge.ToolRef != "Microsoft.Storage" || edge.Mode != model.ModeWrite || edge.Confidence != model.ConfidenceApproximate {
			t.Fatalf("unexpected mapped edge: %+v", edge)
		}

		// Non-succeeded status skipped.
		badStatus := valid
		badStatus.Status.Value = "Failed"
		if _, ok := src.mapEvent(badStatus); ok {
			t.Fatal("expected Failed status to be skipped")
		}
		// Missing caller skipped.
		noCaller := valid
		noCaller.Claims = nil
		noCaller.Caller = ""
		if _, ok := src.mapEvent(noCaller); ok {
			t.Fatal("expected missing caller to be skipped")
		}
		// Empty operation skipped.
		noOp := valid
		noOp.OperationName.Value = " "
		if _, ok := src.mapEvent(noOp); ok {
			t.Fatal("expected empty operation to be skipped")
		}
		// Bad timestamp skipped.
		badTS := valid
		badTS.EventTimestamp = "yesterday"
		if _, ok := src.mapEvent(badTS); ok {
			t.Fatal("expected invalid timestamp to be skipped")
		}
	})
}
