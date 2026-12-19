// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: Apache-2.0

package plugin

import "testing"

func TestHandshakeConstantsAndConfigCoverage(t *testing.T) {
	if ProtocolVersion != 2 {
		t.Fatalf("ProtocolVersion = %d, want 2", ProtocolVersion)
	}
	if Handshake.ProtocolVersion != ProtocolVersion {
		t.Fatalf("Handshake.ProtocolVersion = %d, want %d", Handshake.ProtocolVersion, ProtocolVersion)
	}
	if Handshake.MagicCookieKey != magicCookieKey || magicCookieKey != "OLIVARES_PLUGIN" {
		t.Fatalf("Handshake.MagicCookieKey = %q, want %q", Handshake.MagicCookieKey, "OLIVARES_PLUGIN")
	}
	if Handshake.MagicCookieValue != magicCookieValue || magicCookieValue != "olivares-ai-control-plane" {
		t.Fatalf("Handshake.MagicCookieValue = %q, want %q", Handshake.MagicCookieValue, "olivares-ai-control-plane")
	}

	cases := []struct {
		name string
		got  string
		want string
	}{
		{name: "source plugin key", got: SourcePluginName, want: "source"},
		{name: "output plugin key", got: OutputPluginName, want: "output"},
		{name: "content source plugin key", got: ContentSourcePluginName, want: "content_source"},
		{name: "deprecated module plugin key", got: ModulePluginName, want: "module"},
	}

	seen := make(map[string]string, len(cases))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got == "" {
				t.Fatal("dispense key must not be empty")
			}
			if tc.got != tc.want {
				t.Fatalf("got %q, want %q", tc.got, tc.want)
			}
			if prev, dup := seen[tc.got]; dup {
				t.Fatalf("duplicate dispense key %q shared by %q and %q", tc.got, prev, tc.name)
			}
			seen[tc.got] = tc.name
		})
	}
}
