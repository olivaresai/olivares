// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package sessions

import (
	"testing"

	"github.com/olivaresai/olivares/modules/sessions/egress"
)

func TestTerminalNetworkName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		policy *egress.Policy
		want   string
	}{
		{name: "legacy nil policy", policy: nil, want: "host"},
		{name: "offline", policy: &egress.Policy{Offline: true}, want: "none"},
		{name: "offline overrides open", policy: &egress.Policy{Offline: true, Open: true}, want: "none"},
		{name: "open", policy: &egress.Policy{Open: true}, want: "organization"},
		{name: "provider-bound opens network", policy: &egress.Policy{Providers: []string{"https://api.example.test/"}}, want: "organization"},
		{name: "listed only", policy: &egress.Policy{ListedOnly: true}, want: "session"},
	}
	for _, tc := range tests {
		if got := terminalNetworkName(tc.policy); got != tc.want {
			t.Errorf("%s: terminalNetworkName(%+v) = %q, want %q", tc.name, tc.policy, got, tc.want)
		}
	}
}
