// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import (
	"testing"

	"github.com/olivaresai/olivares/cmd/olivares/internal/tui"
)

func TestValueOrTable(t *testing.T) {
	cases := []struct {
		in       string
		fallback string
		want     string
	}{
		{in: "", fallback: "none", want: "none"},
		{in: "local", fallback: "none", want: "local"},
		{in: " ", fallback: "none", want: " "},
	}
	for _, tc := range cases {
		if got := valueOr(tc.in, tc.fallback); got != tc.want {
			t.Errorf("valueOr(%q, %q) = %q, want %q", tc.in, tc.fallback, got, tc.want)
		}
	}
}

func TestWireSessionAndSettingsScreens(t *testing.T) {
	t.Run("nil tools leaves Sessions unwired", func(t *testing.T) {
		frame := tui.Frame{
			Items: []tui.MenuItem{
				{Label: "Sessions"},
				{Label: "Settings"},
			},
		}
		wireSessionScreens(&frame, nil)
		if frame.Items[0].Open != nil {
			t.Fatal("expected Sessions Open to stay nil when tools is nil")
		}
	})

	t.Run("wires matching menu rows only", func(t *testing.T) {
		frame := tui.Frame{
			Items: []tui.MenuItem{
				{Label: "Tools"},
				{Label: "Sessions"},
				{Label: "Settings"},
			},
		}
		wireSessionScreens(&frame, &uiTools{})
		wireSettingsScreen(&frame, rootStatusReport{Context: "dev", Engine: "https://127.0.0.1:8443"})
		if frame.Items[0].Open != nil {
			t.Error("Tools row should remain unwired")
		}
		if frame.Items[1].Open == nil {
			t.Error("Sessions row should be wired")
		}
		if frame.Items[2].Open == nil {
			t.Error("Settings row should be wired")
		}
	})
}

func TestSessionsFrameTable(t *testing.T) {
	const (
		validUUID1 = "11111111-2222-3333-4444-555555555555"
		validUUID2 = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	)

	cases := []struct {
		name        string
		runs        []map[string]any
		wantCount   int
		wantFooter  string
		wantSecond  string
		wantDetail  string
		wantCommand string
	}{
		{
			name:       "empty runs still offers New session",
			runs:       nil,
			wantCount:  1,
			wantFooter: "0 sessions on this engine",
		},
		{
			name: "filters non-UUID run_ref and formats named session",
			runs: []map[string]any{
				{"run_ref": "not-a-uuid", "name": "skip-me", "state": "running"},
				{"run_ref": validUUID1, "name": "fix auth", "state": "pending", "provider_driver": "codex"},
				{"run_ref": validUUID2, "state": "running"},
			},
			wantCount:   3,
			wantFooter:  "2 sessions on this engine",
			wantSecond:  "fix auth",
			wantDetail:  "Starting · codex",
			wantCommand: "olivares ui session 'fix auth'",
		},
	}

	u := &uiTools{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frame := u.sessionsFrame(tc.runs)
			if frame.Heading != "Sessions" {
				t.Errorf("Heading = %q, want Sessions", frame.Heading)
			}
			if frame.Footer != tc.wantFooter {
				t.Errorf("Footer = %q, want %q", frame.Footer, tc.wantFooter)
			}
			if len(frame.Items) != tc.wantCount {
				t.Fatalf("len(Items) = %d, want %d", len(frame.Items), tc.wantCount)
			}
			if frame.Items[0].Label != "New session" || frame.Items[0].Open == nil {
				t.Errorf("first item = %+v, want New session with Open", frame.Items[0])
			}
			if tc.wantCount > 1 {
				got := frame.Items[1]
				if got.Label != tc.wantSecond {
					t.Errorf("Items[1].Label = %q, want %q", got.Label, tc.wantSecond)
				}
				if got.Detail != tc.wantDetail {
					t.Errorf("Items[1].Detail = %q, want %q", got.Detail, tc.wantDetail)
				}
				if got.Command != tc.wantCommand {
					t.Errorf("Items[1].Command = %q, want %q", got.Command, tc.wantCommand)
				}
				if got.Open == nil {
					t.Error("Items[1].Open should be non-nil")
				}
			}
		})
	}
}
