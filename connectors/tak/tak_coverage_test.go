// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package tak

import (
	"errors"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func TestLoadConfigDefaultsAndHelpersCoverage(t *testing.T) {
	cfg, err := loadConfig(sdk.Config{})
	if err != nil {
		t.Fatalf("loadConfig(empty): %v", err)
	}
	if cfg.feedRef != defaultFeedRef || cfg.versionPath != defaultVersionPath || cfg.uidMode != uidModeHash {
		t.Errorf("unexpected string defaults: %+v", cfg)
	}
	if !cfg.posture || cfg.requestTimeout != defaultRequestTimeout || cfg.rateLimitEPS != defaultRateLimitEPS || cfg.maxTCPConns != defaultMaxTCPConns {
		t.Errorf("unexpected numeric/bool defaults: %+v", cfg)
	}
	if cfg.postureEnabled() || cfg.probeEnabled() || cfg.ingestEnabled() {
		t.Errorf("empty config should have posture/probe/ingest disabled: %+v", cfg)
	}

	cfg.coreConfigPath = "/opt/tak/CoreConfig.xml"
	if !cfg.postureEnabled() || cfg.probeEnabled() {
		t.Error("coreConfigPath alone should enable posture but not probe")
	}
	cfg.serverURL = "https://tak.example.invalid:8443"
	if !cfg.probeEnabled() {
		t.Error("serverURL with posture=true should enable probe")
	}
	cfg.posture = false
	if cfg.postureEnabled() || cfg.probeEnabled() {
		t.Error("posture=false must disable both posture and probe")
	}
	cfg.udpListen = "127.0.0.1:6969"
	if !cfg.ingestEnabled() {
		t.Error("udpListen should enable ingest")
	}
}

func TestLoadConfigValidationErrorsCoverage(t *testing.T) {
	cases := []struct {
		name     string
		settings map[string]string
		wantIs   error
	}{
		{
			name:     "relative_version_path",
			settings: map[string]string{cfgVersionPath: "Marti/api/version"},
		},
		{
			name:     "invalid_uid_mode",
			settings: map[string]string{cfgCoTUIDMode: "encrypted"},
		},
		{
			name:     "zero_rate_limit",
			settings: map[string]string{cfgCoTRateLimit: "0"},
		},
		{
			name:     "zero_max_tcp_conns",
			settings: map[string]string{cfgCoTMaxTCPConns: "0"},
		},
		{
			name:     "plaintext_server_url",
			settings: map[string]string{cfgServerURL: "http://tak.example.invalid:8080"},
		},
		{
			name:     "server_url_missing_host",
			settings: map[string]string{cfgServerURL: "https://"},
		},
		{
			name:     "server_url_unauthenticated",
			settings: map[string]string{cfgServerURL: "https://tak.example.invalid:8443"},
			wantIs:   ErrPostureUnauthenticated,
		},
		{
			name:     "bad_udp_listen",
			settings: map[string]string{cfgCoTUDPListen: "not-host-port"},
		},
		{
			name:     "bad_tcp_listen",
			settings: map[string]string{cfgCoTTCPListen: "not-host-port"},
		},
		{
			name:     "multicast_without_udp",
			settings: map[string]string{cfgCoTMulticast: "239.2.3.1", cfgAllowPublicBind: "true"},
		},
		{
			name:     "multicast_non_multicast_ip",
			settings: map[string]string{cfgCoTUDPListen: "127.0.0.1:6969", cfgCoTMulticast: "127.0.0.1", cfgAllowPublicBind: "true"},
		},
		{
			name:     "multicast_without_public_bind",
			settings: map[string]string{cfgCoTUDPListen: "127.0.0.1:6969", cfgCoTMulticast: "239.2.3.1"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadConfig(sdk.Config{Settings: tc.settings})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Fatalf("err = %v, want errors.Is(_, %v)", err, tc.wantIs)
			}
		})
	}
}

func TestLoadConfigValidFullAndBindPolicyCoverage(t *testing.T) {
	cfg, err := loadConfig(sdk.Config{Settings: map[string]string{
		cfgServerURL:       "https://tak.example.invalid:8443",
		cfgPosture:         "false",
		cfgRequestTimeout:  "-5s",
		cfgFeedRef:         "tak-alpha",
		cfgCoTUIDMode:      uidModeRaw,
		cfgCoTUDPListen:    "127.0.0.1:6969",
		cfgCoTTCPListen:    "127.0.0.1:8087",
		cfgCoTMulticast:    "239.2.3.1",
		cfgAllowPublicBind: "true",
	}})
	if err != nil {
		t.Fatalf("loadConfig(valid): %v", err)
	}
	if cfg.requestTimeout != defaultRequestTimeout {
		t.Errorf("non-positive timeout should degrade to default %v, got %v", defaultRequestTimeout, cfg.requestTimeout)
	}
	if cfg.feedRef != "tak-alpha" || cfg.uidMode != uidModeRaw {
		t.Errorf("unexpected overrides: feedRef=%q uidMode=%q", cfg.feedRef, cfg.uidMode)
	}

	udpPol := cfg.bindPolicy(cfgCoTUDPListen)
	if udpPol.Component != "tak" || udpPol.Purpose != "CoT UDP bearer" || !udpPol.AllowPublic {
		t.Errorf("unexpected UDP bindPolicy: %+v", udpPol)
	}
	tcpPol := cfg.bindPolicy(cfgCoTTCPListen)
	if tcpPol.Purpose != "CoT TCP bearer" || tcpPol.OptIn != cfgAllowPublicBind {
		t.Errorf("unexpected TCP bindPolicy: %+v", tcpPol)
	}
}

func TestLimitsWithDefaultsCoverage(t *testing.T) {
	def := (Limits{}).withDefaults()
	if def.MaxEventBytes != DefaultMaxEventBytes || def.MaxDetailBytes != DefaultMaxDetailBytes {
		t.Errorf("zero Limits.withDefaults() = %+v", def)
	}

	clamped := (Limits{MaxEventBytes: 1024, MaxDetailBytes: 4096}).withDefaults()
	if clamped.MaxEventBytes != 1024 || clamped.MaxDetailBytes != 1024 {
		t.Errorf("clamped Limits = %+v, want detail clamped to 1024", clamped)
	}

	custom := (Limits{MaxEventBytes: 8192, MaxDetailBytes: 2048}).withDefaults()
	if custom.MaxEventBytes != 8192 || custom.MaxDetailBytes != 2048 {
		t.Errorf("custom Limits = %+v", custom)
	}
}
