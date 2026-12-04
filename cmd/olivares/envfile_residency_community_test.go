// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

//go:build !enterprise

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/olivaresai/olivares/core/residency"
)

// Data residency is Olivares AI Business (EDITIONS A11), and the Community engine refuses
// to start with --region or --known-regions. Its installer refuses them up front, with the
// engine's own sentence, and writes no config the engine could not start with.
func TestCommunityInstallerRefusesRegion(t *testing.T) {
	t.Parallel()
	base := installPlan{Profile: profileSingleNode, Listen: "127.0.0.1:8443", GRPCListen: "127.0.0.1:8444", Engine: "sqlite"}
	for _, tc := range []struct {
		name  string
		known []string
	}{{"home region", nil}, {"home and known regions", []string{"eu", "us"}}} {
		p := base
		p.Region, p.KnownRegions = "eu", tc.known
		if err := p.validate(); !errors.Is(err, residency.ErrResidencyRequiresBusiness) {
			t.Errorf("%s: validate = %v; want the engine's refusal naming Business", tc.name, err)
		}
	}
	if err := base.validate(); err != nil {
		t.Fatalf("a plan with no region = %v; want valid", err)
	}

	out := filepath.Join(t.TempDir(), "olivares.env")
	cmd := configGenerateCmd()
	cmd.SetArgs([]string{"--profile", profileSingleNode, "--region", "eu", "--out", out})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); !errors.Is(err, residency.ErrResidencyRequiresBusiness) {
		t.Fatalf("config generate --region eu = %v; want the engine's refusal naming Business", err)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config generate --region eu left %s behind (stat err=%v)", out, err)
	}
}

// The Community setup wizard does not offer data residency: the engine it configures refuses
// any region, so the question is not asked, the answers meant for it are never read, and
// the plan carries no region and validates.
func TestCommunitySetupDoesNotAskResidency(t *testing.T) {
	t.Parallel()
	p, out := scriptedPrompter([]string{
		"4",                    // profile: k8s
		"",                     // Postgres? (yes)
		"file:/secrets/db.dsn", // mounted app DSN
		"",                     // owner DSN
		"",                     // admin DSN
		"",                     // HTTP bind
		"",                     // gRPC bind
		"y",                    // residency? (yes), where it is asked
		"eu",                   // home region
		"",                     // other regions (none)
	})
	plan, err := buildPlanInteractive(dummyCmd(), p, t.TempDir())
	if err != nil || p.err != nil {
		t.Fatalf("buildPlanInteractive: %v, prompter: %v", err, p.err)
	}
	if strings.Contains(out.String(), "data-residency") || plan.Region != "" || plan.KnownRegions != nil {
		t.Fatalf("the Community wizard asked for residency (region %q, known %v):\n%s", plan.Region, plan.KnownRegions, out)
	}
	if err := plan.validate(); err != nil {
		t.Fatalf("the Community wizard's plan is invalid: %v", err)
	}
}
