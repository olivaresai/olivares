// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package natsbus

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestConfigValidateCoverage(t *testing.T) {
	t.Run("defaults applied", func(t *testing.T) {
		cfg := Config{
			Backend: "nats",
			URL:     "nats://127.0.0.1:4222",
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if cfg.Name != DefaultName {
			t.Errorf("Name = %q, want %q", cfg.Name, DefaultName)
		}
		if cfg.SubjectPrefix != DefaultSubjectPrefix {
			t.Errorf("SubjectPrefix = %q, want %q", cfg.SubjectPrefix, DefaultSubjectPrefix)
		}
	})

	t.Run("explicit fields preserved", func(t *testing.T) {
		cfg := Config{
			Backend:         "nats",
			URL:             "tls://nats1.example:4222,tls://nats2.example:4222",
			Name:            "node-a",
			SubjectPrefix:   "prod.eu.bus",
			CredentialsFile: "/etc/olivares/nats.creds",
			TLSCAFile:       "/etc/olivares/ca.pem",
			TLSCertFile:     "/etc/olivares/client.crt",
			TLSKeyFile:      "/etc/olivares/client.key",
			Buffer:          512,
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if cfg.Name != "node-a" {
			t.Errorf("Name = %q, want %q", cfg.Name, "node-a")
		}
		if cfg.SubjectPrefix != "prod.eu.bus" {
			t.Errorf("SubjectPrefix = %q, want %q", cfg.SubjectPrefix, "prod.eu.bus")
		}
	})

	invalid := []struct {
		name string
		cfg  Config
		want string
	}{
		{
			name: "empty backend",
			cfg:  Config{URL: "nats://127.0.0.1:4222"},
			want: "unknown backend",
		},
		{
			name: "unsupported backend",
			cfg:  Config{Backend: "redis", URL: "redis://127.0.0.1:6379"},
			want: "unknown backend",
		},
		{
			name: "uppercase backend rejected",
			cfg:  Config{Backend: "NATS", URL: "nats://127.0.0.1:4222"},
			want: "unknown backend",
		},
		{
			name: "empty url",
			cfg:  Config{Backend: "nats"},
			want: "url is required",
		},
		{
			name: "whitespace url",
			cfg:  Config{Backend: "nats", URL: "  \t\n "},
			want: "url is required",
		},
		{
			name: "subject prefix with wildcard",
			cfg:  Config{Backend: "nats", URL: "nats://127.0.0.1:4222", SubjectPrefix: "olivares.*"},
			want: "subject_prefix",
		},
		{
			name: "subject prefix with trailing dot",
			cfg:  Config{Backend: "nats", URL: "nats://127.0.0.1:4222", SubjectPrefix: "olivares.bus."},
			want: "subject_prefix",
		},
		{
			name: "tls cert without key",
			cfg:  Config{Backend: "nats", URL: "nats://127.0.0.1:4222", TLSCertFile: "/etc/olivares/client.crt"},
			want: "tls_cert_file and tls_key_file",
		},
		{
			name: "tls key without cert",
			cfg:  Config{Backend: "nats", URL: "nats://127.0.0.1:4222", TLSKeyFile: "/etc/olivares/client.key"},
			want: "tls_cert_file and tls_key_file",
		},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.cfg
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("Validate(%+v) succeeded, want error containing %q", tc.cfg, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestValidSubjectTokensCoverage(t *testing.T) {
	cases := []struct {
		name    string
		subject string
		wantErr bool
	}{
		{"single token", "olivares", false},
		{"multi token", "olivares.bus.v1", false},
		{"hyphens and underscores", "env-prod.tenant_1.events", false},
		{"empty", "", true},
		{"leading dot", ".olivares", true},
		{"trailing dot", "olivares.", true},
		{"consecutive dots", "olivares..bus", true},
		{"space", "olivares bus", true},
		{"tab", "olivares\tbus", true},
		{"carriage return", "olivares\rbus", true},
		{"newline", "olivares\nbus", true},
		{"star wildcard", "olivares.*.bus", true},
		{"gt wildcard", "olivares.>", true},
		{"nul byte", "olivares\x00bus", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidSubjectTokens(tc.subject)
			if (err != nil) != tc.wantErr {
				t.Errorf("ValidSubjectTokens(%q) err=%v, wantErr=%t", tc.subject, err, tc.wantErr)
			}
		})
	}
}

func TestConfigJSONRoundTripCoverage(t *testing.T) {
	raw := `{
		"backend": "nats",
		"url": "nats://127.0.0.1:4222",
		"name": "edge-1",
		"subject_prefix": "site.bus",
		"credentials_file": "/run/nats.creds",
		"tls_ca_file": "/run/ca.pem",
		"tls_cert_file": "/run/cert.pem",
		"tls_key_file": "/run/key.pem",
		"buffer": 1024
	}`
	var cfg Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if cfg.Backend != "nats" || cfg.URL != "nats://127.0.0.1:4222" || cfg.Name != "edge-1" ||
		cfg.SubjectPrefix != "site.bus" || cfg.CredentialsFile != "/run/nats.creds" ||
		cfg.TLSCAFile != "/run/ca.pem" || cfg.TLSCertFile != "/run/cert.pem" ||
		cfg.TLSKeyFile != "/run/key.pem" || cfg.Buffer != 1024 {
		t.Fatalf("unexpected decoded config: %+v", cfg)
	}
}
