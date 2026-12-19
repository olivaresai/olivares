// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/olivaresai/olivares/core/auth"
)

func TestAddLocalActorFlagsCoverage(t *testing.T) {
	var actor, reason string
	cmd := &cobra.Command{Use: "rotate"}
	addLocalActorFlags(cmd, &actor, &reason)

	actorFlag := cmd.Flags().Lookup("actor")
	if actorFlag == nil {
		t.Fatal("missing --actor flag")
	}
	if actorFlag.DefValue != "" {
		t.Fatalf("--actor default = %q, want empty", actorFlag.DefValue)
	}

	reasonFlag := cmd.Flags().Lookup("reason")
	if reasonFlag == nil {
		t.Fatal("missing --reason flag")
	}
	if reasonFlag.DefValue != "" {
		t.Fatalf("--reason default = %q, want empty", reasonFlag.DefValue)
	}

	if err := cmd.Flags().Set("actor", "ops-admin"); err != nil {
		t.Fatalf("Set --actor: %v", err)
	}
	if err := cmd.Flags().Set("reason", "scheduled key rotation"); err != nil {
		t.Fatalf("Set --reason: %v", err)
	}
	if actor != "ops-admin" || reason != "scheduled key rotation" {
		t.Fatalf("bound values = (%q, %q), want (%q, %q)", actor, reason, "ops-admin", "scheduled key rotation")
	}
}

func TestRequireLocalActorCoverage(t *testing.T) {
	tests := []struct {
		name      string
		via       string
		actor     string
		reason    string
		wantErrIs error
		wantActor string
	}{
		{
			name:      "valid attribution succeeds",
			via:       viaCLISecrets,
			actor:     "alice",
			reason:    "rotate sealing key",
			wantActor: "local:cli:secrets:alice",
		},
		{
			name:      "trims surrounding whitespace",
			via:       viaCLIKeys,
			actor:     "  bob  ",
			reason:    "  emergency recovery  ",
			wantActor: "local:cli:keys:bob",
		},
		{
			name:      "missing actor fails closed",
			via:       viaCLISecrets,
			actor:     "",
			reason:    "valid reason",
			wantErrIs: auth.ErrActorRequired,
		},
		{
			name:      "whitespace-only actor fails closed",
			via:       viaCLISecrets,
			actor:     "   \t  ",
			reason:    "valid reason",
			wantErrIs: auth.ErrActorRequired,
		},
		{
			name:      "missing reason fails closed",
			via:       viaCLISecrets,
			actor:     "alice",
			reason:    "",
			wantErrIs: auth.ErrReasonRequired,
		},
		{
			name:      "missing via fails closed",
			via:       "",
			actor:     "alice",
			reason:    "valid reason",
			wantErrIs: auth.ErrUnattributable,
		},
		{
			name:      "colon in actor fails closed",
			via:       viaCLISecrets,
			actor:     "alice:spoof",
			reason:    "valid reason",
			wantErrIs: auth.ErrUnattributable,
		},
		{
			name:      "newline in via fails closed",
			via:       "cli:secrets\nfake",
			actor:     "alice",
			reason:    "valid reason",
			wantErrIs: auth.ErrUnattributable,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p, err := requireLocalActor(tc.via, tc.actor, tc.reason)
			if tc.wantErrIs != nil {
				if err == nil {
					t.Fatalf("requireLocalActor(%q, %q, %q) = nil, want error %v", tc.via, tc.actor, tc.reason, tc.wantErrIs)
				}
				if !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("error %v does not wrap %v", err, tc.wantErrIs)
				}
				if !strings.Contains(err.Error(), "--actor, --reason") {
					t.Fatalf("error %q missing CLI hint '--actor, --reason'", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("requireLocalActor unexpected error: %v", err)
			}
			if !p.IsLocalOperator() {
				t.Fatal("principal.IsLocalOperator() = false, want true")
			}
			if !p.Superadmin {
				t.Fatal("principal.Superadmin = false, want true")
			}
			if p.Actor() != tc.wantActor {
				t.Fatalf("principal.Actor() = %q, want %q", p.Actor(), tc.wantActor)
			}
			meta := p.AuditMeta()
			if meta["actor_via"] != strings.TrimSpace(tc.via) {
				t.Fatalf("AuditMeta[actor_via] = %v, want %q", meta["actor_via"], strings.TrimSpace(tc.via))
			}
		})
	}
}

func TestLocalPathsDistinctAttributionCoverage(t *testing.T) {
	if len(localPaths) == 0 {
		t.Fatal("localPaths must not be empty")
	}
	seenPaths := make(map[string]struct{}, len(localPaths))
	seenActors := make(map[string]struct{}, len(localPaths))
	for _, via := range localPaths {
		if _, dup := seenPaths[via]; dup {
			t.Fatalf("duplicate path in localPaths: %q", via)
		}
		seenPaths[via] = struct{}{}

		p, err := localOperator(via, "operator", "audit verification")
		if err != nil {
			t.Fatalf("localOperator(%q) failed: %v", via, err)
		}
		actor := p.Actor()
		if _, dup := seenActors[actor]; dup {
			t.Fatalf("duplicate actor string %q produced by path %q", actor, via)
		}
		seenActors[actor] = struct{}{}
	}
}
