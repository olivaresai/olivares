// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package tak

import (
	"errors"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/sdk"
)

func TestParseCoreConfigWireP40(t *testing.T) {
	t.Run("empty and whitespace rejected", func(t *testing.T) {
		for _, raw := range []string{"", "   \n\t  "} {
			_, err := parseCoreConfig([]byte(raw))
			if !errors.Is(err, ErrConfigEmpty) {
				t.Errorf("parseCoreConfig(%q) err = %v, want ErrConfigEmpty", raw, err)
			}
		}
	})

	t.Run("DOCTYPE directive rejected", func(t *testing.T) {
		xmlDoc := `<?xml version="1.0"?><!DOCTYPE Configuration [<!ENTITY x "y">]><Configuration/>`
		_, err := parseCoreConfig([]byte(xmlDoc))
		if !errors.Is(err, ErrConfigDoctype) {
			t.Fatalf("err = %v, want ErrConfigDoctype", err)
		}
	})

	t.Run("wrong root or prolog only rejected", func(t *testing.T) {
		if _, err := parseCoreConfig([]byte(`<?xml version="1.0"?>`)); !errors.Is(err, ErrConfigRoot) {
			t.Errorf("prolog-only err = %v, want ErrConfigRoot", err)
		}
		if _, err := parseCoreConfig([]byte(`<NotConfiguration/>`)); !errors.Is(err, ErrConfigRoot) {
			t.Errorf("wrong root err = %v, want ErrConfigRoot", err)
		}
	})

	t.Run("malformed XML rejected", func(t *testing.T) {
		if _, err := parseCoreConfig([]byte(`<Configuration><network></Configuration>`)); err == nil {
			t.Fatal("expected error for malformed XML")
		}
	})

	t.Run("full namespaced CoreConfig decoded cleanly", func(t *testing.T) {
		doc := `<?xml version="1.0" encoding="UTF-8"?>
<Configuration xmlns="http://bbn.com/marti/xml/config">
  <network>
    <input _name="stdssl" protocol="tls" port="8089" auth="x509"/>
    <input _name="stdudp" protocol="udp" port="8087"><filtergroup>ALPHA</filtergroup><filtergroup>BRAVO</filtergroup></input>
    <announce enable="true" uid="Marti1" group="239.2.3.1" port="6969" interval="1" ip="127.0.0.1"/>
  </network>
  <auth/>
  <security>
    <tls context="TLSv1.3" keymanager="SunX509" keystore="JKS" keystoreFile="certs/tak.jks" keystorePass="custom" truststore="JKS" truststoreFile="certs/trust.jks" truststorePass="custom">
      <crl _name="Marti CA" crlFile="certs/ca.crl"/>
    </tls>
  </security>
  <certificateSigning CA="TAKServer">
    <TAKServerCAConfig keystorePass="custom" validityDays="30" signatureAlg="SHA256WithRSA"/>
    <MicrosoftCAConfig username="svc" password="pw" truststorePass="tp" svcUrl="https://ca.example.local"/>
  </certificateSigning>
</Configuration>`
		cfg, err := parseCoreConfig([]byte(doc))
		if err != nil {
			t.Fatalf("parseCoreConfig: %v", err)
		}
		if cfg.Network == nil || len(cfg.Network.Inputs) != 2 {
			t.Fatalf("inputs = %+v, want 2", cfg.Network)
		}
		if cfg.Network.Inputs[0].Name != "stdssl" || cfg.Network.Inputs[0].Auth != "x509" {
			t.Errorf("input[0] = %+v", cfg.Network.Inputs[0])
		}
		if len(cfg.Network.Inputs[1].FilterGroups) != 2 || cfg.Network.Inputs[1].FilterGroups[0] != "ALPHA" {
			t.Errorf("input[1].FilterGroups = %v", cfg.Network.Inputs[1].FilterGroups)
		}
		if cfg.Network.Announce == nil || cfg.Network.Announce.UID != "Marti1" {
			t.Errorf("announce = %+v", cfg.Network.Announce)
		}
		if cfg.Auth == nil {
			t.Error("expected Auth to be non-nil")
		}
		if cfg.Security == nil || cfg.Security.TLS == nil || cfg.Security.TLS.CRL == nil || cfg.Security.TLS.CRL.CRLFile != "certs/ca.crl" {
			t.Errorf("security.tls = %+v", cfg.Security)
		}
		if cfg.CertificateSigning == nil || cfg.CertificateSigning.TAKServerCAConfig == nil || cfg.CertificateSigning.MicrosoftCAConfig == nil {
			t.Errorf("certificateSigning = %+v", cfg.CertificateSigning)
		}
	})

	t.Run("versionResponse helper", func(t *testing.T) {
		var vr versionResponse
		if vr.version() != "" {
			t.Errorf("empty versionResponse = %q", vr.version())
		}
		vr.Data.Version = "5.2.0"
		if vr.version() != "5.2.0" {
			t.Errorf("data version = %q, want 5.2.0", vr.version())
		}
		vr.Version = "5.3.0"
		if vr.version() != "5.3.0" {
			t.Errorf("top-level version should win, got %q", vr.version())
		}
	})
}

func TestLoadConfigAndDescriptorP40(t *testing.T) {
	desc := descriptor()
	if desc.Name != Name || desc.Type != sdk.TypeSource || desc.APIVersion != sdk.APIVersion {
		t.Fatalf("unexpected descriptor: %+v", desc)
	}

	t.Run("defaults and helper flags", func(t *testing.T) {
		cfg, err := loadConfig(sdk.Config{Settings: map[string]string{
			cfgRequestTimeout: "-1s",
		}})
		if err != nil {
			t.Fatalf("loadConfig(default): %v", err)
		}
		if cfg.feedRef != defaultFeedRef || cfg.versionPath != defaultVersionPath || cfg.uidMode != uidModeHash {
			t.Errorf("defaults mismatch: %+v", cfg)
		}
		if cfg.requestTimeout != defaultRequestTimeout {
			t.Errorf("requestTimeout = %v, want %v", cfg.requestTimeout, defaultRequestTimeout)
		}
		if cfg.postureEnabled() || cfg.probeEnabled() || cfg.ingestEnabled() {
			t.Errorf("empty config should have posture/probe/ingest disabled: %+v", cfg)
		}
		if p := cfg.bindPolicy(cfgCoTUDPListen); p.Purpose != "CoT UDP bearer" || p.AllowPublic {
			t.Errorf("UDP bindPolicy = %+v", p)
		}
		if p := cfg.bindPolicy(cfgCoTTCPListen); p.Purpose != "CoT TCP bearer" {
			t.Errorf("TCP bindPolicy = %+v", p)
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		cases := []struct {
			name     string
			settings map[string]string
			wantErr  string
			wantIs   error
		}{
			{
				name:     "relative version path",
				settings: map[string]string{cfgVersionPath: "Marti/api/version"},
				wantErr:  "must be an absolute path",
			},
			{
				name:     "invalid uid mode",
				settings: map[string]string{cfgCoTUIDMode: "plain"},
				wantErr:  `must be "hash" or "raw"`,
			},
			{
				name:     "non-positive rate limit",
				settings: map[string]string{cfgCoTRateLimit: "0"},
				wantErr:  "must be > 0",
			},
			{
				name:     "non-positive max tcp conns",
				settings: map[string]string{cfgCoTMaxTCPConns: "-2"},
				wantErr:  "must be > 0",
			},
			{
				name:     "plaintext http server_url rejected",
				settings: map[string]string{cfgServerURL: "http://tak.example.local:8080"},
				wantErr:  "must be https",
			},
			{
				name:     "https server_url without host rejected",
				settings: map[string]string{cfgServerURL: "https:///path"},
				wantErr:  "has no host",
			},
			{
				name:     "https server_url without mTLS credentials rejected",
				settings: map[string]string{cfgServerURL: "https://tak.example.local:8443"},
				wantIs:   ErrPostureUnauthenticated,
			},
			{
				name:     "bad udp listen host:port",
				settings: map[string]string{cfgCoTUDPListen: "not-a-host-port"},
				wantErr:  "not a host:port",
			},
			{
				name:     "public tcp bind refused without opt-in",
				settings: map[string]string{cfgCoTTCPListen: "0.0.0.0:8087"},
				wantErr:  cfgAllowPublicBind,
			},
			{
				name:     "multicast without udp listen",
				settings: map[string]string{cfgCoTMulticast: "239.2.3.1"},
				wantErr:  "requires cot_udp_listen",
			},
			{
				name:     "multicast non-multicast ip",
				settings: map[string]string{cfgCoTUDPListen: "127.0.0.1:6969", cfgCoTMulticast: "127.0.0.1"},
				wantErr:  "not a multicast IP",
			},
			{
				name:     "multicast without allow_public_bind",
				settings: map[string]string{cfgCoTUDPListen: "127.0.0.1:6969", cfgCoTMulticast: "239.2.3.1"},
				wantErr:  cfgAllowPublicBind,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := loadConfig(sdk.Config{Settings: tc.settings})
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
					t.Errorf("err = %v, want errors.Is(%v)", err, tc.wantIs)
				}
				if tc.wantErr != "" && !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("err = %q, want substring %q", err.Error(), tc.wantErr)
				}
			})
		}
	})

	t.Run("valid full config with mTLS and opted-in multicast", func(t *testing.T) {
		cfg, err := loadConfig(sdk.Config{Settings: map[string]string{
			cfgCoreConfigPath:  "/opt/tak/CoreConfig.xml",
			cfgServerURL:       "https://tak.example.local:8443",
			cfgClientCert:      "CERT",
			cfgClientKey:       "KEY",
			cfgCoTUDPListen:    "127.0.0.1:6969",
			cfgCoTTCPListen:    "127.0.0.1:8087",
			cfgCoTMulticast:    "239.2.3.1",
			cfgAllowPublicBind: "true",
			cfgCoTUIDMode:      uidModeRaw,
		}})
		if err != nil {
			t.Fatalf("loadConfig(full): %v", err)
		}
		if !cfg.postureEnabled() || !cfg.probeEnabled() || !cfg.ingestEnabled() {
			t.Errorf("expected posture, probe, and ingest enabled: %+v", cfg)
		}
		if cfg.uidMode != uidModeRaw {
			t.Errorf("uidMode = %q, want %q", cfg.uidMode, uidModeRaw)
		}
	})
}
