// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package natsbus

import (
	"strings"
	"testing"
)

func TestConfigValidateP18(t *testing.T) {
	t.Parallel()

	t.Run("applies defaults when valid", func(t *testing.T) {
		t.Parallel()
		cfg := Config{
			Backend: "nats",
			URL:     "nats://127.0.0.1:4222",
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if cfg.Name != DefaultName {
			t.Fatalf("Name = %q, want %q", cfg.Name, DefaultName)
		}
		if cfg.SubjectPrefix != DefaultSubjectPrefix {
			t.Fatalf("SubjectPrefix = %q, want %q", cfg.SubjectPrefix, DefaultSubjectPrefix)
		}
	})

	t.Run("preserves explicit values and mTLS pair", func(t *testing.T) {
		t.Parallel()
		cfg := Config{
			Backend:       "nats",
			URL:           "tls://nats.internal:4222",
			Name:          "engine-node-1",
			SubjectPrefix: "prod.olivares.bus",
			TLSCertFile:   "/etc/olivares/client.crt",
			TLSKeyFile:    "/etc/olivares/client.key",
			Buffer:        512,
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if cfg.Name != "engine-node-1" || cfg.SubjectPrefix != "prod.olivares.bus" {
			t.Fatalf("explicit fields were overwritten: %+v", cfg)
		}
	})

	cases := []struct {
		name    string
		cfg     Config
		wantSub string
	}{
		{
			name:    "unknown backend",
			cfg:     Config{Backend: "kafka", URL: "nats://localhost:4222"},
			wantSub: "unknown backend",
		},
		{
			name:    "empty backend",
			cfg:     Config{URL: "nats://localhost:4222"},
			wantSub: "unknown backend",
		},
		{
			name:    "empty url",
			cfg:     Config{Backend: "nats", URL: "   \t "},
			wantSub: "url is required",
		},
		{
			name:    "invalid subject prefix wildcard",
			cfg:     Config{Backend: "nats", URL: "nats://localhost:4222", SubjectPrefix: "olivares.*"},
			wantSub: "subject_prefix",
		},
		{
			name:    "invalid subject prefix trailing dot",
			cfg:     Config{Backend: "nats", URL: "nats://localhost:4222", SubjectPrefix: "olivares.bus."},
			wantSub: "subject_prefix",
		},
		{
			name:    "tls cert without key",
			cfg:     Config{Backend: "nats", URL: "tls://localhost:4222", TLSCertFile: "/etc/cert.pem"},
			wantSub: "tls_cert_file and tls_key_file",
		},
		{
			name:    "tls key without cert",
			cfg:     Config{Backend: "nats", URL: "tls://localhost:4222", TLSKeyFile: "/etc/key.pem"},
			wantSub: "tls_cert_file and tls_key_file",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := tc.cfg
			err := c.Validate()
			if err == nil {
				t.Fatalf("expected Validate error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}

func TestValidSubjectTokensP18(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "single token", input: "olivares", wantErr: false},
		{name: "multi token", input: "olivares.bus.v1", wantErr: false},
		{name: "hyphens and underscores", input: "env_prod.node-01", wantErr: false},
		{name: "empty string", input: "", wantErr: true},
		{name: "leading dot", input: ".olivares", wantErr: true},
		{name: "trailing dot", input: "olivares.", wantErr: true},
		{name: "consecutive dots", input: "olivares..bus", wantErr: true},
		{name: "space in token", input: "olivares.bus name", wantErr: true},
		{name: "tab in token", input: "olivares.\tbus", wantErr: true},
		{name: "newline in token", input: "olivares.\nbus", wantErr: true},
		{name: "carriage return in token", input: "olivares.\rbus", wantErr: true},
		{name: "star wildcard", input: "olivares.*", wantErr: true},
		{name: "gt wildcard", input: "olivares.>", wantErr: true},
		{name: "nul byte", input: "olivares.bus\x00x", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidSubjectTokens(tc.input)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidSubjectTokens(%q) err = %v, wantErr = %v", tc.input, err, tc.wantErr)
			}
		})
	}
}
