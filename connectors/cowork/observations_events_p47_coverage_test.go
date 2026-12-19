// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package cowork

import (
	"math"
	"testing"
	"time"

	logspb "go.opentelemetry.io/proto/otlp/logs/v1"

	"github.com/olivaresai/olivares/sdk/model"
)

func TestCanonicalEventNameAndRecordTimeP47(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"tool_result", "tool_result"},
		{"claude_code.tool_result", "tool_result"},
		{"cowork.api_request", "api_request"},
		{"other.tool_result", "other.tool_result"},
		{"", ""},
	} {
		if got := canonicalEventName(tc.in); got != tc.want {
			t.Errorf("canonicalEventName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	ts1 := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	ts2 := time.Date(2026, 6, 10, 9, 5, 0, 0, time.UTC)

	// Prefers TimeUnixNano over ObservedTimeUnixNano.
	recBoth := &logspb.LogRecord{
		TimeUnixNano:         uint64(ts1.UnixNano()),
		ObservedTimeUnixNano: uint64(ts2.UnixNano()),
	}
	if got := recordTime(recBoth); !got.Equal(ts1) {
		t.Fatalf("recordTime(both) = %v, want %v", got, ts1)
	}

	// Falls back to ObservedTimeUnixNano when TimeUnixNano is 0.
	recObs := &logspb.LogRecord{ObservedTimeUnixNano: uint64(ts2.UnixNano())}
	if got := recordTime(recObs); !got.Equal(ts2) {
		t.Fatalf("recordTime(observed) = %v, want %v", got, ts2)
	}

	// Returns zero time when both timestamps are zero.
	if got := recordTime(&logspb.LogRecord{}); !got.IsZero() {
		t.Fatalf("recordTime(empty) = %v, want zero", got)
	}
}

func TestMicroUSDAndGatewayForModelP47(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want int64
	}{
		{0, 0},
		{-1.25, 0},
		{math.NaN(), 0},
		{math.Inf(1), 0},
		{math.Inf(-1), 0},
		{0.000001, 1},
		{1.2345678, 1_234_568},
	} {
		if got := microUSD(tc.in); got != tc.want {
			t.Errorf("microUSD(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}

	for _, id := range []string{
		"us.anthropic.claude-sonnet-4-6-v1:0",
		"eu.anthropic.claude-opus-4-6-v1:0",
		"apac.anthropic.claude-haiku-4-5-v1:0",
		"global.anthropic.claude-sonnet-4-6-v1:0",
	} {
		if !hasBedrockGeoPrefix(id) {
			t.Errorf("hasBedrockGeoPrefix(%q) = false, want true", id)
		}
		if got := gatewayForModel(model.GatewayDirect, id); got != model.GatewayBedrockLegacy {
			t.Errorf("gatewayForModel(%q) = %v, want GatewayBedrockLegacy", id, got)
		}
	}

	if hasBedrockGeoPrefix("anthropic.claude-sonnet-4-6") {
		t.Fatal("hasBedrockGeoPrefix should be false without geo prefix")
	}
	if got := gatewayForModel(model.GatewayDirect, "anthropic.claude-sonnet-4-6"); got != model.GatewayBedrockMantle {
		t.Fatalf("gatewayForModel(anthropic.*) = %v, want GatewayBedrockMantle", got)
	}
	if got := gatewayForModel(model.GatewayVertex, "claude-sonnet-4-6"); got != model.GatewayVertex {
		t.Fatalf("gatewayForModel(configured) = %v, want GatewayVertex", got)
	}
	if got := gatewayForModel("", "claude-sonnet-4-6"); got != model.GatewayDirect {
		t.Fatalf("gatewayForModel(default) = %v, want GatewayDirect", got)
	}
}

func TestGovernanceToPolicyAndUSDBoundsP47(t *testing.T) {
	emptyPol := (PluginGovernance{}).toPolicy()
	if emptyPol.AllowedMCPServers != nil || emptyPol.StrictKnownMarketplaces != nil || emptyPol.DisableSideloadFlags {
		t.Fatalf("empty PluginGovernance.toPolicy() = %+v, want unset lockdowns", emptyPol)
	}

	locked := PluginGovernance{
		KnownMarketplacesOnly:   true,
		PluginOnlyCustomization: true,
		AllowedConnectors:       []string{"github", "slack"},
		DeniedConnectors:        []string{"shell"},
		ManagedConnectorsOnly:   true,
	}.toPolicy()
	if locked.AllowedMCPServers == nil || len(*locked.AllowedMCPServers) != 2 {
		t.Fatalf("AllowedMCPServers = %v, want 2 entries", locked.AllowedMCPServers)
	}
	if len(locked.DeniedMCPServers) != 1 {
		t.Fatalf("DeniedMCPServers = %v, want 1 entry", locked.DeniedMCPServers)
	}
	if locked.StrictKnownMarketplaces == nil || len(*locked.StrictKnownMarketplaces) != 0 {
		t.Fatalf("StrictKnownMarketplaces = %v, want non-nil empty lockdown slice", locked.StrictKnownMarketplaces)
	}
	if !locked.DisableSideloadFlags || !locked.AllowManagedMCPServersOnly || !locked.StrictPluginOnlyCustomization {
		t.Fatalf("expected lockdown flags set, got %+v", locked)
	}

	if ceilUSD(5_000_000) != 5 || floorUSD(5_000_000) != 5 {
		t.Fatalf("exact dollar bounds failed: ceil=%d floor=%d", ceilUSD(5_000_000), floorUSD(5_000_000))
	}
	if ceilUSD(5_000_001) != 6 || floorUSD(5_999_999) != 5 {
		t.Fatalf("fractional dollar bounds failed: ceil=%d floor=%d", ceilUSD(5_000_001), floorUSD(5_999_999))
	}
}

func TestResourceHelpersP47(t *testing.T) {
	if got := inputString(nil, "k"); got != "" {
		t.Fatalf("inputString(nil) = %q, want empty", got)
	}
	m := map[string]any{"str": "/tmp/a.txt", "num": 42}
	if got := inputString(m, "missing"); got != "" {
		t.Fatalf("inputString(missing) = %q, want empty", got)
	}
	if got := inputString(m, "num"); got != "" {
		t.Fatalf("inputString(non-string) = %q, want empty", got)
	}
	if got := inputString(m, "str"); got != "/tmp/a.txt" {
		t.Fatalf("inputString(str) = %q, want /tmp/a.txt", got)
	}

	if !isHighRiskMode(model.ModeWrite) || !isHighRiskMode(model.ModeReadWrite) {
		t.Fatal("Write and ReadWrite must be high-risk")
	}
	if isHighRiskMode(model.ModeRead) || isHighRiskMode(model.ModeUnknown) {
		t.Fatal("Read and Unknown must not be high-risk by mode alone")
	}

	if got := sanitizePath("/workspace/docs/readme.md"); got != "/workspace/docs/readme.md" {
		t.Fatalf("sanitizePath(clean) = %q", got)
	}
}
